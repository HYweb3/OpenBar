package main

import (
	"sort"
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// gridTaskStateKey folds every task's identity and live state into one key so
// the retained UI tree remounts the moment a task starts, stops or is renamed.
func (a *application) gridTaskStateKey() string {
	a.gridEnsureTasks()
	parts := []string{a.activeGridTask, strconv.Itoa(len(a.gridTaskOrder))}
	for _, id := range a.gridTaskOrder {
		rt := a.gridTasks[id]
		cfg := a.gridTaskConfigs[id]
		on, leftovers, status := false, 0, ""
		if rt != nil {
			on, leftovers, status = rt.On, len(rt.Orders), rt.Status
		}
		parts = append(parts, strings.Join([]string{
			id, a.gridTaskName(id), cfg.Symbol, cfg.Interval, cfg.AccountID,
			strconv.FormatBool(on), strconv.Itoa(leftovers), status,
		}, ","))
	}
	return strings.Join(parts, "|")
}

func (a *application) gridTaskManagerView(t *ui.Theme, k palette) {
	key := modelValue(a, a.gridTaskStateKey)
	ui.Dynamic(func() {
		key.Get()
		a.buildGridTaskManager(t, k)
	})
}

// buildGridTaskManager is the grid counterpart of 运行管理: one row per task
// with its own name, account, start/stop control and jump to its own journal.
func (a *application) buildGridTaskManager(t *ui.Theme, k palette) {
	a.gridEnsureTasks()
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 18, 20, 18), mygostyle.Gap(8)).Children(func() {
		ui.Text(lang.T("每个任务独立编辑、独立运行，可同时运行在不同账户或品种上。任务的配置、挂单和审计记录互相隔离；停止后才可删除。")).
			Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			ui.Button(lang.T("新建任务")).Key("grid-task-new-copy").Style(mygostyle.Height(30), mygostyle.FontSize(12)).OnClick(func() {
				a.autoAlert = ""
				a.gridCreateTask(true)
			})
			ui.Button(lang.T("新建空白任务")).Key("grid-task-new-blank").Style(mygostyle.Height(30), mygostyle.FontSize(12)).OnClick(func() {
				a.autoAlert = ""
				a.gridCreateTask(false)
			})
			ui.Text(modelValue(a, func() string { return lang.F("共 %d 个任务", len(a.gridTaskOrder)) })).
				Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Align(mygostyle.Center))
		})
		if a.autoAlert != "" {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 8), mygostyle.Background(k.down.Alpha(0.12)), mygostyle.Radius(5)).Children(func() {
				ui.Text(modelValue(a, func() string { return a.autoAlert })).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(k.down), mygostyle.Grow(1), mygostyle.MinWidth(0))
				ui.Button(lang.T("关闭提示")).Key("grid-task-alert-close").Style(mygostyle.FontSize(11)).OnClick(func() { a.autoAlert = ""; a.publishUI() })
			})
		}
		for _, id := range a.gridTaskOrder {
			id := id
			rt := a.gridTasks[id]
			cfg := a.gridTaskConfigs[id]
			active := id == a.activeGridTask
			bg := k.field
			if active {
				bg = k.sel
			}
			ui.Column().Key("grid-task-row-"+id).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(8, 10), mygostyle.Background(bg), mygostyle.Radius(7), mygostyle.Gap(6)).Children(func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
					name := ui.NewSignal(a.gridTaskName(id))
					ui.TextInput(name).Key("grid-task-name-"+id).OnChange(func() {
						for i := range a.set.GridTasks {
							if a.set.GridTasks[i].ID == id {
								a.set.GridTasks[i].Name = name.Peek()
								break
							}
						}
						a.gridSyncTasks()
						a.save()
					}).Style(mygostyle.Width(180), mygostyle.Height(28), mygostyle.FontSize(12), mygostyle.Background(k.bg)).Label(lang.T("任务名称"))
					ui.Text(lang.F("%s · %s · %s", cfg.Symbol, cfg.Interval, a.autoAccountLabelForID(cfg.AccountID))).
						Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					status, ink := lang.T("已停止"), t.TextMuted
					if rt != nil && rt.On {
						status, ink = lang.T("运行中"), k.up
					} else if rt != nil && len(rt.Orders) > 0 {
						status, ink = lang.T("待清理"), k.down
					}
					ui.Text(status).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.NoShrink(true))
				})
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
					taskStatus := modelValue(a, func() string {
						if rt == nil {
							return ""
						}
						return rt.Status
					})
					ui.Text(taskStatus).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true)).Tooltip(taskStatus)
					ui.Button(lang.T("编辑")).Key("grid-task-edit-"+id).Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
						a.gridSelectTask(id)
						a.gridSubTab = 0
						a.publishUI()
					})
					if rt != nil && rt.On {
						ui.Button(lang.T("停止")).Key("grid-task-stop-"+id).Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
							a.autoAlert = ""
							a.gridManualStopTask(id)
							a.publishUI()
						})
					} else {
						ui.Button(lang.T("启动")).Key("grid-task-start-"+id).Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
							a.autoAlert = ""
							if reason := a.gridStartTask(id); reason != "" {
								a.autoAlert = reason
							}
							a.publishUI()
						})
					}
					ui.Button(lang.T("记录")).Key("grid-task-journal-"+id).Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
						a.gridOpenTaskJournal(id)
					})
					ui.Button(lang.T("删除任务")).Key("grid-task-delete-"+id).Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
						a.autoAlert = a.gridDeleteTask(id)
						a.publishUI()
					})
				})
			})
		}
	})
}

func (a *application) gridTaskJournalStateKey() string {
	a.loadAutoOrders()
	rows := a.gridTaskJournalRows()
	prefix := a.gridJournalKey() + strconv.FormatBool(a.gridJournalAll) + strconv.FormatBool(a.gridJournalShowAll)
	if len(rows) == 0 {
		return prefix + "|0"
	}
	return prefix + "|" +
		strconv.Itoa(len(rows)) + "|" + rows[0].Sig + "|" + rows[0].Time
}

func (a *application) gridTaskJournalRows() []autoOrderLog {
	return a.gridTaskJournalRowsFiltered(a.gridJournalShowAll)
}

// gridTaskJournalRowsFiltered is the shared row selector used both by the
// journal table and by the "open this task's journal" fallback. showAll=true
// keeps every submitted/cancelled audit row; false keeps only exchange-confirmed
// fills, which are the rows that count towards P&L.
func (a *application) gridTaskJournalRowsFiltered(showAll bool) []autoOrderLog {
	a.loadAutoOrders()
	key := a.gridJournalKey()
	out := make([]autoOrderLog, 0, len(a.autoOrders))
	for _, o := range a.autoOrders {
		if a.gridJournalAll {
			if !strings.HasPrefix(o.Key, gridJournalKey) {
				continue
			}
		} else if o.Key != key {
			continue
		}
		if !showAll && !(gridExchangeConfirmed(o) && o.Amount > 0) {
			continue
		}
		out = append(out, o)
	}
	// Sort by the timestamp the records table actually shows: the exchange
	// fill time when present, falling back to the signal time. a.autoOrders is
	// stored by signal time, but a fill can land hours after its signal (HIP-3
	// take-profits are hosted on the venue), so sorting by the raw slice order
	// left the visible 时间 column out of order. Ties break on Sig for a stable
	// ordering across repaints.
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := gridJournalDisplayTime(out[i]), gridJournalDisplayTime(out[j])
		if ti != tj {
			return ti > tj
		}
		return out[i].Sig < out[j].Sig
	})
	if len(out) > 300 {
		out = out[:300]
	}
	return out
}

// gridJournalDisplayTime is the epoch-ms of the timestamp shown in the 时间
// column (see gridFillTimeText): the confirmed exchange fill time when it can
// be parsed, otherwise the signal time. This is the sort key for the journal
// table so the visible column is strictly newest-first.
func gridJournalDisplayTime(o autoOrderLog) int64 {
	if strings.TrimSpace(o.FillTime) != "" {
		if v := trading.OrderTimeValue(o.FillTime); v != 0 {
			return v
		}
	}
	return trading.OrderTimeValue(o.Time)
}

// gridOpenTaskJournal selects the task and opens its journal. A task that has
// not confirmed a single fill yet (for example a HIP-3 grid whose orders were
// all cancelled or rejected) would otherwise open to a blank page even though
// its audit trail has hundreds of rows, so in that case show the full trail.
func (a *application) gridOpenTaskJournal(id string) {
	a.gridSelectTask(id)
	if !a.gridJournalShowAll && len(a.gridTaskJournalRowsFiltered(true)) > 0 && len(a.gridTaskJournalRowsFiltered(false)) == 0 {
		a.gridJournalShowAll = true
	}
	a.gridSubTab = 3
	a.publishUI()
}

func (a *application) gridTaskJournalView(t *ui.Theme, k palette) {
	key := modelValue(a, a.gridTaskJournalStateKey)
	ui.Dynamic(func() {
		key.Get()
		a.buildGridTaskJournal(t, k)
	})
}

func (a *application) buildGridTaskJournal(t *ui.Theme, k palette) {
	rows := a.gridTaskJournalRows()
	title := lang.F("任务记录 · %s", a.gridTaskName(a.activeGridTask))
	if a.gridJournalAll {
		title = lang.T("全部任务记录")
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 18, 20, 18), mygostyle.Gap(8)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(title).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Grow(1), mygostyle.MinWidth(0))
			ui.Text(lang.F("%d 条", len(rows))).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
			label := lang.T("全部任务")
			if a.gridJournalAll {
				label = lang.T("仅当前任务")
			}
			ui.Button(label).Key("grid-task-journal-scope").Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
				a.gridJournalAll = !a.gridJournalAll
				a.publishUI()
			})
			filterLabel := lang.T("显示全部")
			if a.gridJournalShowAll {
				filterLabel = lang.T("显示已成交")
			}
			ui.Button(filterLabel).Key("grid-task-journal-filter").Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
				a.gridJournalShowAll = !a.gridJournalShowAll
				a.publishUI()
			})
			ui.Button(lang.T("导出 CSV")).Key("grid-task-journal-export").Style(mygostyle.Height(27), mygostyle.FontSize(11.5)).OnClick(func() {
				a.post(func() { a.exportAutoOrdersCSV(rows) })
			})
		})
		note := lang.T("默认只显示交易所确认成交的记录；点击「显示全部」可查看提交、撤单等审计行。只有确认成交的记录才计入盈亏。")
		if a.gridJournalShowAll {
			note = lang.T("正在显示全部审计记录（含提交与撤单）；只有交易所确认成交的记录才计入盈亏。")
		}
		ui.Text(note).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))
		if len(rows) == 0 {
			if !a.gridJournalShowAll {
				if audit := a.gridTaskJournalRowsFiltered(true); len(audit) > 0 {
					ui.Text(lang.F("当前筛选下没有已成交记录；该任务有 %d 条提交/撤单审计记录，点「显示全部」查看。", len(audit))).
						Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(8, 0))
					return
				}
			}
			ui.Text(lang.T("暂无该任务的运行记录。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(8, 0))
			return
		}
		cols := []gridTableCol{
			{lang.T("时间"), 116, false}, {lang.T("档位"), 44, false}, {lang.T("方向"), 44, false},
			{lang.T("价格"), 0, true}, {lang.T("数量"), 0, true}, {lang.T("状态"), 0, false},
		}
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Padding(4, 6), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
			for _, c := range cols {
				ui.Text(c.text).Style(gridTextStyle(c, t.TextMuted, 11)...)
			}
		})
		for _, o := range rows {
			o := o
			status := o.Status
			if o.HasPnL {
				status = lang.F("%s · 盈亏 %s", status, formatGridPrice(o.PnL, 0.01))
			}
			cells := []string{
				gridFillTimeText(o), gridSlotLabel(o.Signal), o.Action,
				formatGridPrice(o.Price, 0.01), strconv.FormatFloat(o.Amount, 'f', -1, 64), status,
			}
			ink := t.Text
			if gridExchangeConfirmed(o) {
				ink = k.up
			}
			ui.Row().Key("grid-task-log-"+o.Sig+"-"+o.Time).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Padding(4, 6), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
				for i, c := range cols {
					if c.text == lang.T("方向") {
						gridSideBadge(cells[i], k, 10.5, c.width)
						continue
					}
					el := ui.Text(cells[i]).Style(gridTextStyle(c, ink, 10.5)...)
					if i == len(cols)-1 {
						// The status column is truncated to one line; hovering
						// reveals the complete status (including P&L suffix).
						el = el.Tooltip(cells[i])
					}
				}
			})
		}
	})
}

// gridTextStyle is the shared cell styling of the task journal table.
func gridTextStyle(c gridTableCol, ink mygostyle.Color, size float32) []mygostyle.Attr {
	s := []mygostyle.Attr{mygostyle.FontSize(size), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.SingleLine(true)}
	if c.width > 0 {
		s = append(s, mygostyle.Width(c.width), mygostyle.NoShrink(true))
	} else {
		s = append(s, mygostyle.Grow(1), mygostyle.MinWidth(0))
	}
	if c.end {
		s = append(s, mygostyle.TextAlign(mygostyle.End))
	}
	return s
}
