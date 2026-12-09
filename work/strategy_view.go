package main

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

type strategyEntry struct {
	ind  *indicator
	kind *indKind
	res  *pine.StrategyResult
}

const strategyDateLayout = "2006-01-02"

// strategyRangeState is the report's date filter. Presets resolve to dates
// from the newest loaded bar, so "last year" follows the chart's data instead
// of the wall clock. Users can also type their own dates, which switches to
// the custom preset. The result is cached because the dialog draws every
// frame and a full Pine run is far too expensive to repeat each time.
type strategyRangeState struct {
	Preset, From, To string
	seenFrom, seenTo string
	invalid          string
	cacheKey         string
	result           *pine.StrategyResult
}

// strategyRangeBounds resolves the selected range against the loaded bars.
func (a *application) strategyRangeBounds(bars []market.Bar) (time.Time, time.Time, bool) {
	r := &a.stratRange
	if len(bars) == 0 {
		return time.Time{}, time.Time{}, false
	}
	endDay, first := localDay(bars[len(bars)-1].T), localDay(bars[0].T)
	if r.Preset == "" {
		r.Preset = "1y"
	}
	days := map[string]int{"30d": 30, "60d": 60, "180d": 180, "1y": 365}[r.Preset]
	if days > 0 {
		start := endDay.AddDate(0, 0, -days)
		if start.Before(first) {
			start = first
		}
		r.From, r.To = start.Format(strategyDateLayout), endDay.Format(strategyDateLayout)
		r.seenFrom, r.seenTo = r.From, r.To
		r.invalid = ""
		return start, endDay.AddDate(0, 0, 1).Add(-time.Millisecond), true
	}
	from, e1 := time.ParseInLocation(strategyDateLayout, r.From, time.Local)
	to, e2 := time.ParseInLocation(strategyDateLayout, r.To, time.Local)
	if e1 != nil || e2 != nil || from.After(to) {
		r.invalid = lang.T("日期格式应为 YYYY-MM-DD，且开始日期不晚于结束日期")
		return time.Time{}, time.Time{}, false
	}
	r.invalid = ""
	return from, to.AddDate(0, 0, 1).Add(-time.Millisecond), true
}

// localDay is the local midnight that starts the day of ms: the range's
// dates are the days the trade table's local times fall on.
func localDay(ms int64) time.Time {
	t := time.UnixMilli(ms).Local()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// strategyRangedResult reruns the strategy on just the bars in the selected
// window. The chart's own result stays untouched, so its markers and legend
// keep showing the full loaded range.
func (a *application) strategyRangedResult(e strategyEntry, from, to time.Time) *pine.StrategyResult {
	bars, _ := a.displayBars()
	if len(bars) == 0 || e.kind == nil || e.kind.script == nil {
		return nil
	}
	env, envKey := a.pineEnv()
	key := fmt.Sprintf("%s|%s|%d|%d|%d|%d|%v|%s|%s|%s", a.symbol, a.interval,
		len(bars), bars[0].T, bars[len(bars)-1].T, e.ind.ID, e.ind.Params, envKey,
		from.Format(strategyDateLayout), to.Format(strategyDateLayout))
	r := &a.stratRange
	if r.cacheKey == key {
		return r.result
	}
	subset := make([]market.Bar, 0, len(bars))
	for _, b := range bars {
		if b.T >= from.UnixMilli() && b.T <= to.UnixMilli() {
			subset = append(subset, b)
		}
	}
	var res *pine.StrategyResult
	if len(subset) > 0 {
		res = e.kind.script.Run(nil, subset, e.ind.Params, 0, env).Strategy
	}
	r.cacheKey, r.result = key, res
	return res
}

// strategyTradeTime is the entry time of a round-trip trade, in the same
// local format the other trade tables use.
func strategyTradeTime(tr pine.StrategyTrade) string {
	if tr.EntryTime <= 0 {
		return "—"
	}
	return time.UnixMilli(tr.EntryTime).Local().Format("2006-01-02 15:04")
}

func (a *application) strategyEntries() []strategyEntry {
	var out []strategyEntry
	for i := range a.indicators {
		ind := &a.indicators[i]
		kind, ok := kindOf(ind.Kind)
		if !ok || kind.script == nil || !kind.script.IsStrategy {
			continue
		}
		s := a.seriesFor(ind)
		var res *pine.StrategyResult
		if s != nil && s.vm != nil {
			res = s.vm.Strategy
		}
		out = append(out, strategyEntry{ind: ind, kind: kind, res: res})
	}
	return out
}

// strategyChoice is one selectable strategy: indID > 0 means it is already
// on the chart, 0 means selecting it adds the script to the chart first.
type strategyChoice struct {
	kind  *indKind
	indID int64
}

func strategyKindUsable(k *indKind) bool {
	return k != nil && k.script != nil && k.script.IsStrategy && k.broken == ""
}

// strategyChoices lists every runnable strategy: the ones on the chart first,
// then the inbuilt and user Pine strategies that can be added in one click.
func (a *application) strategyChoices() []strategyChoice {
	var out []strategyChoice
	onChart := map[string]bool{}
	for _, e := range a.strategyEntries() {
		if !strategyKindUsable(e.kind) {
			continue
		}
		onChart[e.kind.key] = true
		out = append(out, strategyChoice{kind: e.kind, indID: e.ind.ID})
	}
	kinds := make([]*indKind, 0, len(indKinds)+len(customs))
	for i := range indKinds {
		kinds = append(kinds, &indKinds[i])
	}
	kinds = append(kinds, customList()...)
	for _, k := range kinds {
		if !strategyKindUsable(k) || onChart[k.key] {
			continue
		}
		out = append(out, strategyChoice{kind: k})
	}
	return out
}

// strategyEntryByID is the on-chart strategy bound to id, if still there.
func (a *application) strategyEntryByID(id int64) (strategyEntry, bool) {
	if id <= 0 {
		return strategyEntry{}, false
	}
	for _, e := range a.strategyEntries() {
		if e.ind.ID == id {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// chooseStrategy binds a strategy to the backtest report and, when live is
// set, to the strategy → live bridge. A script not yet on the chart is added
// first. Changing the live strategy stops an armed session: its cursors and
// dedupe keys belong to the old script's signals.
func (a *application) chooseStrategy(ch strategyChoice, live bool) {
	id := ch.indID
	if id == 0 {
		if !strategyKindUsable(ch.kind) {
			return
		}
		a.addIndicator(ch.kind)
		if n := len(a.indicators); n > 0 {
			id = a.indicators[n-1].ID
		}
	}
	if id == 0 {
		return
	}
	a.stratID = id
	a.stratRange.cacheKey = ""
	if !live {
		a.save()
		return
	}
	a.set.AutoTrade.IndID = id
	at := a.autoState()
	if at.On {
		at.On = false
		at.LastMessage = lang.T("策略已切换，请重新启动")
	}
	at.Seen = map[string]bool{}
	at.SignalSeen = map[string]bool{}
	at.SignalT = 0
	a.save()
}

// strategyPicker is the dropdown shared by the backtest report and the live
// auto-trade dialog. It lists every strategy, not just those already on the
// chart, so neither window can show an empty list.
func (a *application) strategyPicker(c *ui.Context, t *ui.Theme, k palette, key, tip string, open *bool, currentID int64, live bool) {
	label := lang.T("选择策略")
	if e, ok := a.strategyEntryByID(currentID); ok && e.kind != nil {
		label = lang.F("策略：%s", lang.T(e.kind.name))
	}
	b := ui.ButtonBase(c.Key(key)).Height(28).PaddingX(8).Shrink(0).Center().Radius(6).
		Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	switch {
	case *open:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() {
		fixedText(c, ui.Span{Text: label, Size: 12.5, Weight: 600, Color: t.Text})
		ui.Icon(c, moreChevron).Size(11, 11).TextColor(t.TextMuted)
	})
	if b.Clicked() {
		*open = !*open
	}
	ui.Popover(c, b, open, func() {
		choices := a.strategyChoices()
		ui.Column(c).Width(300).Padding(6).Gap(2).Children(func() {
			for _, group := range []struct {
				title   string
				onChart bool
			}{{lang.T("图表上的策略"), true}, {lang.T("可添加的策略"), false}} {
				count := 0
				for _, ch := range choices {
					if (ch.indID > 0) == group.onChart {
						count++
					}
				}
				if count == 0 {
					continue
				}
				ui.Text(c, group.title).FontSize(11.5).TextColor(t.TextMuted).Padding(4, 6).Shrink(0)
				for _, ch := range choices {
					if (ch.indID > 0) != group.onChart {
						continue
					}
					name := lang.T(ch.kind.name)
					menuKey := fmt.Sprintf("%s-choice-%s-%d", key, ch.kind.key, ch.indID)
					if ch.indID == 0 {
						name = lang.T("添加") + " · " + name
					}
					if paperChoice(c, t, k, menuKey, name, ch.indID > 0 && ch.indID == currentID, false) {
						picked := ch
						*open = false
						a.afterBuild(func() { a.chooseStrategy(picked, live) })
					}
				}
			}
		})
	})
}

func (a *application) openStrategyTester(id int64) {
	a.stratOpen = true
	if id > 0 {
		a.stratID = id
		return
	}
	entries := a.strategyEntries()
	for _, e := range entries {
		if e.ind.ID == a.stratID {
			return
		}
	}
	if len(entries) > 0 {
		a.stratID = entries[0].ind.ID
	} else {
		a.stratID = 0
	}
}

func (a *application) addBuiltinStrategy(key string) {
	k, ok := kindOf(key)
	if !ok {
		return
	}
	a.addIndicator(k)
	if n := len(a.indicators); n > 0 {
		a.stratID = a.indicators[n-1].ID
	}
}

func (a *application) strategyLegendPill(c *ui.Context, t *ui.Theme, k palette, id int64, kind *indKind, res *pine.StrategyResult) {
	tint, ink := k.up, k.upInk
	if res.NetProfit < 0 {
		tint, ink = k.down, k.downInk
	} else if res.TotalTrades == 0 && res.PosSide == 0 {
		tint, ink = k.muted, t.TextMuted
	}
	pillText := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades)
	b := ui.ButtonBase(c.Key(fmt.Sprintf("strat-pill-%d", id))).Height(19).PaddingX(6).Margin(0, 4, 0, 0).Shrink(0).Center().Radius(4).
		Cursor(ui.CursorPointer).Label(lang.F("%s 策略回测", kind.short)).Tooltip(lang.T("打开策略回测报告（Alt+B）")).
		Border(1, tint.Alpha(0.45))
	bg := tint.Alpha(0.14)
	if b.Hovered() {
		bg = tint.Alpha(0.24)
	}
	b.Background(bg)
	if b.Children(func() {
		fixedText(c, ui.Span{Text: pillText, Size: 11, Weight: 600, Color: ink, Features: "tnum"})
	}).Clicked() {
		a.afterBuild(func() { a.openStrategyTester(id) })
	}
}

func strategyCommissionText(cfg pine.StrategyConfig) string {
	if cfg.CommissionValue <= 0 {
		return "0%"
	}
	switch cfg.CommissionType {
	case "cash_per_order":
		return lang.F("%s/笔", formatUSD(cfg.CommissionValue))
	case "cash_per_contract":
		return lang.F("%s/份", formatUSD(cfg.CommissionValue))
	default:
		return strconv.FormatFloat(cfg.CommissionValue, 'f', -1, 64) + "%"
	}
}

func strategySignalText(tr pine.StrategyTrade) string {
	en := lang.T(tr.EntryID)
	ex := lang.T(tr.ExitID)
	switch {
	case en != "" && ex != "" && ex != en:
		return en + " → " + ex
	case en != "":
		return en
	case ex != "":
		return ex
	default:
		return "—"
	}
}

func (a *application) jumpToStrategyBar(barIdx int) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return
	}
	i := min(max(barIdx, 0), n-1)
	if n == len(a.bars) {
		a.centerOn(i)
	} else {
		right := float32(i) + (a.plotW/2-a.view.spacing/2)/a.view.spacing
		a.view.offset = right - float32(n-1)
		a.clampView(&a.view, a.plotW, n)
	}
	a.scale = prices{}
	a.syncTime()
}

// strategyDialog renders the interactive Strategy Tester modal with KPI cards,
// native equity curve + underwater drawdown chart, and click-to-jump trade list.
func (a *application) strategyDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.stratOpen {
		return
	}
	entries := a.strategyEntries()
	ww, wh := c.Size()
	dialogBase(c.Key("strategy-dialog"), &a.stratOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(min(900, ww-32)).Height(min(680, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("策略回测"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "策略回测", "关闭策略回测", func() { a.stratOpen, a.stratMenu = false, false })
			ui.Row(c).FillWidth().Height(42).Shrink(0).Padding(0, 18).AlignItems(ui.Center).Children(func() {
				a.strategyPicker(c, t, k, "strat-picker", lang.T("选择策略回测"), &a.stratMenu, a.stratID, false)
			})
			if len(entries) == 0 {
				a.strategyEmptyState(c, t, k)
				return
			}
			active := entries[0]
			for _, e := range entries {
				if e.ind.ID == a.stratID {
					active = e
					break
				}
			}
			a.stratID = active.ind.ID

			ui.Scroll(c.Key("strat-report-body")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					if len(entries) > 1 {
						ui.Row(c.Key("strat-tabs")).FillWidth().Shrink(0).Padding(0, 24, 8, 24).Gap(6).AlignItems(ui.Center).Children(func() {
							for _, e := range entries {
								sel := e.ind.ID == active.ind.ID
								eid := e.ind.ID
								tab := ui.ButtonBase(c.Key(fmt.Sprintf("strat-tab-%d", eid))).Height(28).PaddingX(10).Radius(6).Center().
									Cursor(ui.CursorPointer).Label(lang.T(e.kind.name))
								ink := t.TextMuted
								switch {
								case sel:
									tab.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
									ink = k.accent
								case tab.Hovered():
									tab.Background(k.hover).Border(1, k.line)
									ink = t.Text
								default:
									tab.Background(k.field).Border(1, k.line)
								}
								if tab.Children(func() {
									text := lang.T(e.kind.name)
									if e.res != nil {
										text += " " + pctText(e.res.NetProfitPct, 1)
									}
									fixedText(c, ui.Span{Text: text, Size: 12, Weight: 600, Color: ink, Features: "tnum"})
								}).Clicked() {
									a.stratID = eid
								}
							}
						})
					}

					bars, _ := a.displayBars()
					from, to, ok := a.strategyRangeBounds(bars)
					res := active.res
					if ok {
						if ranged := a.strategyRangedResult(active, from, to); ranged != nil {
							res = ranged
						}
					}
					if res == nil {
						res = &pine.StrategyResult{InitialCapital: active.kind.script.Strategy.InitialCapital, Equity: active.kind.script.Strategy.InitialCapital, Cash: active.kind.script.Strategy.InitialCapital}
					}
					cfg := active.kind.script.Strategy
					base, _ := a.names(a.symbol)
					iv, _ := intervalOf(a.interval)
					sub := fmt.Sprintf("%s · %s · %s · %s",
						lang.T(active.kind.name),
						base+a.after(a.symbol),
						iv.name(),
						lang.F("初始资金 %s · 手续费 %s", formatWholeUSD(res.InitialCapital), strategyCommissionText(cfg)),
					)
					ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).Padding(0, 18, 8, 24).SingleLine()
					ui.Column(c).FillWidth().Shrink(0).Padding(0, 24, 9, 24).Gap(6).Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T("回测区间")).FontSize(12).FontWeight(600).Width(60).Shrink(0).SingleLine()
							presets := []tradeOption{
								{"30d", lang.T("最近30天")}, {"60d", lang.T("最近60天")},
								{"180d", lang.T("最近180天")}, {"1y", lang.T("最近1年")},
							}
							if p, ok := tradeSegments(c, t, k, "strat-range", presets, a.stratRange.Preset, false); ok {
								a.stratRange.Preset = p
								a.stratRange.From, a.stratRange.To = "", ""
								a.stratRange.seenFrom, a.stratRange.seenTo = "", ""
							}
							ui.Text(c, lang.T("开始日期")).FontSize(11.5).TextColor(t.TextMuted).Shrink(0).SingleLine()
							ui.TextInput(c.Key("strat-range-from"), &a.stratRange.From).Width(106).Height(30).FontSize(12).
								FontFeatures("tnum").Background(k.field).Placeholder(strategyDateLayout).Label(lang.T("开始日期"))
							ui.Text(c, lang.T("结束日期")).FontSize(11.5).TextColor(t.TextMuted).Shrink(0).SingleLine()
							ui.TextInput(c.Key("strat-range-to"), &a.stratRange.To).Width(106).Height(30).FontSize(12).
								FontFeatures("tnum").Background(k.field).Placeholder(strategyDateLayout).Label(lang.T("结束日期"))
						})
						if !ok && a.stratRange.invalid != "" {
							ui.Text(c, a.stratRange.invalid).FontSize(11.5).TextColor(k.accent).SingleLine()
						}
						if a.stratRange.From != a.stratRange.seenFrom || a.stratRange.To != a.stratRange.seenTo {
							a.stratRange.seenFrom, a.stratRange.seenTo = a.stratRange.From, a.stratRange.To
							a.stratRange.Preset = "custom"
						}
					})
					ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)

					a.strategyKPIs(c, t, k, res)

					ui.Column(c).FillWidth().Shrink(0).Padding(2, 24, 10, 24).Gap(6).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T("资金曲线与回撤")).FontSize(12.5).FontWeight(600).Grow(1).SingleLine()
							ui.Text(c, lang.F("当前权益 %s · 基准 %s", formatUSD(res.Equity), formatWholeUSD(res.InitialCapital))).
								FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
						})
						ui.Box(c.Key("strat-equity-curve")).FillWidth().Height(148).Radius(8).Background(k.field).Border(1, k.line).
							Draw(func(p *ui.Painter, r ui.Rect) {
								drawStrategyEquityCurve(p, r, res, k)
							})
					})

					ui.Row(c).FillWidth().Shrink(0).Padding(0, 24, 6, 24).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("成交明细")).FontSize(12.5).FontWeight(600).SingleLine()
						ui.Text(c, strconv.Itoa(len(res.Trades))).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
						ui.Box(c).Grow(1)
						ui.Text(c, lang.T("点击任意一笔跳转到图表对应 K 线")).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
					})
					ui.Row(c).FillWidth().Shrink(0).Height(28).Padding(0, 24).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
						ui.Text(c, lang.T("时间")).FontSize(11.5).TextColor(t.TextMuted).Width(116).Shrink(0).SingleLine()
						ui.Text(c, "#").FontSize(11.5).TextColor(t.TextMuted).Width(32).Shrink(0).SingleLine()
						ui.Text(c, lang.T("方向")).FontSize(11.5).TextColor(t.TextMuted).Width(48).Shrink(0).SingleLine()
						ui.Text(c, lang.T("信号")).FontSize(11.5).TextColor(t.TextMuted).Width(164).Shrink(0).SingleLine()
						ui.Text(c, lang.T("开仓价")).FontSize(11.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
						ui.Text(c, lang.T("平仓价")).FontSize(11.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
						ui.Text(c, lang.T("收益率")).FontSize(11.5).TextColor(t.TextMuted).Width(78).Shrink(0).TextAlign(ui.End).SingleLine()
						ui.Text(c, lang.T("净盈亏")).FontSize(11.5).TextColor(t.TextMuted).Width(98).Shrink(0).TextAlign(ui.End).SingleLine()
					})
					ui.Column(c).FillWidth().Children(func() {
						if len(res.Trades) == 0 {
							ui.Column(c).FillWidth().Padding(26, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, lang.T("当前 K 线范围内还没有产生完整平仓交易")).FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
							})
							return
						}
						ui.Column(c).FillWidth().Padding(2, 0, 10, 0).Children(func() {
							for _, tr := range res.Trades {
								trade := tr
								sideText, sideTint, sideInk := lang.T("多"), k.up, k.upInk
								if trade.Side < 0 {
									sideText, sideTint, sideInk = lang.T("空"), k.down, k.downInk
								}
								pnlCol := k.move(trade.PnL)
								row := ui.Row(c.Key(fmt.Sprintf("strat-trade-%d", trade.ID))).FillWidth().Height(32).Shrink(0).Padding(0, 24).Gap(8).
									AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.5)).
									Cursor(ui.CursorPointer).Label(lang.F("跳转到第 %d 笔交易", trade.ID))
								if row.Hovered() {
									row.Background(k.hover)
								}
								row.Children(func() {
									ui.Text(c, strategyTradeTime(trade)).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).Width(116).Shrink(0).SingleLine()
									ui.Text(c, strconv.Itoa(trade.ID)).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).Width(32).Shrink(0).SingleLine()
									ui.Row(c).Width(48).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Padding(2, 7).Radius(4).Background(sideTint.Alpha(0.16)).Children(func() {
											ui.Text(c, sideText).FontSize(11.5).FontWeight(600).TextColor(sideInk).SingleLine()
										})
									})
									ui.Text(c, strategySignalText(trade)).FontSize(12).TextColor(t.TextMuted).Width(164).Shrink(0).SingleLine()
									ui.Text(c, a.commaPrice(a.symbol, trade.Entry)).FontSize(12).FontFeatures("tnum").TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
									ui.Text(c, a.commaPrice(a.symbol, trade.Exit)).FontSize(12).FontFeatures("tnum").TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
									ui.Text(c, pctText(trade.ReturnPct, 2)).FontSize(12).FontFeatures("tnum").TextColor(pnlCol).Width(78).Shrink(0).TextAlign(ui.End).SingleLine()
									ui.Text(c, formatSignedUSD(trade.PnL)).FontSize(12).FontWeight(600).FontFeatures("tnum").TextColor(pnlCol).Width(98).Shrink(0).TextAlign(ui.End).SingleLine()
								})
								if row.Clicked() {
									barIdx := trade.EntryBar
									a.afterBuild(func() {
										a.jumpToStrategyBar(barIdx)
										a.stratOpen = false
									})
								}
							}
						})
					})
				})
			})

			ui.Row(c).FillWidth().Height(54).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				indID := active.ind.ID
				if ui.PrimaryButton(c.Key("strat-auto"), lang.T("应用到实盘")).Clicked() {
					// Go through the same binding path as the dialog's picker:
					// changing a live strategy must stop an armed run instead
					// of swapping signals under a still-running instance.
					a.chooseStrategy(strategyChoice{indID: indID}, true)
					a.autoState().Dialog = true
					a.stratOpen = false
				}
				if ui.Button(c.Key("strat-settings"), lang.T("参数设置")).Clicked() {
					a.afterBuild(func() {
						a.stratOpen = false
						a.openIndicator(indID)
					})
				}
				if ui.Button(c.Key("strat-export-excel"), lang.T("导出 Excel")).Label(lang.T("把当前回测报告导出为 Excel 文件")).Clicked() {
					a.later = append(a.later, func() { a.exportStrategyExcel() })
				}
				ui.Box(c).Grow(1)
				if ui.PrimaryButton(c.Key("strat-close"), lang.T("关闭")).Clicked() {
					a.stratOpen = false
				}
			})
		})
	})
}

func (a *application) strategyEmptyState(c *ui.Context, t *ui.Theme, k palette) {
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)
	ui.Column(c).Grow(1).FillWidth().Padding(32, 48).Gap(16).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Text(c, lang.T("当前图表还没有回测策略")).FontSize(16).FontWeight(600).TextColor(t.Text)
		ui.Text(c, lang.T("原生支持 Pine Script v5/v6 strategy() 脚本：无未来函数逐根撮合、手续费与滑点计算、图表开平仓标记与绩效报告。你可以一键添加内置策略，或在「指标」里导入自己的 Pine 策略代码。")).
			FontSize(13).TextColor(t.TextMuted).MaxWidth(520).TextAlign(ui.Center)
		ui.Row(c).Gap(10).Padding(8, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if ui.PrimaryButton(c.Key("strat-add-ma"), lang.T("添加双均线交叉策略")).Clicked() {
				a.afterBuild(func() { a.addBuiltinStrategy("strat_ma_cross") })
			}
			if ui.Button(c.Key("strat-add-st"), lang.T("添加超级趋势策略")).Clicked() {
				a.afterBuild(func() { a.addBuiltinStrategy("strat_supertrend") })
			}
		})
	})
	ui.Row(c).FillWidth().Height(54).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
		if ui.Button(c.Key("strat-open-ind"), lang.T("打开指标列表")).Clicked() {
			a.afterBuild(func() {
				a.stratOpen = false
				a.indList, a.indFocus, a.indQuery = true, true, ""
			})
		}
		ui.Box(c).Grow(1)
		if ui.Button(c.Key("strat-empty-close"), lang.T("关闭")).Clicked() {
			a.stratOpen = false
		}
	})
}

func (a *application) strategyKPIs(c *ui.Context, t *ui.Theme, k palette, res *pine.StrategyResult) {
	winRateText := "—"
	if res.TotalTrades > 0 {
		winRateText = fmt.Sprintf("%.1f%%", res.WinRate)
	}
	pfText, pfSub := "—", ""
	switch {
	case res.TotalTrades == 0:
		pfText = "—"
	case math.IsInf(res.ProfitFactor, 1):
		pfText = "∞"
		pfSub = lang.T("无亏损")
	default:
		pfText = fmt.Sprintf("%.2f", res.ProfitFactor)
	}
	ddText, ddSub := "0.00%", "$0.00"
	ddCol := t.Text
	if res.MaxDrawdownPct >= 0.005 {
		ddText = fmt.Sprintf("-%.2f%%", res.MaxDrawdownPct)
		ddSub = "-" + formatUSD(res.MaxDrawdown)
		ddCol = k.downInk
	}
	sharpeText := "—"
	sharpeCol := t.Text
	if res.TotalTrades > 0 || res.PosSide != 0 {
		sharpeText = fmt.Sprintf("%.2f", res.SharpeRatio)
		if res.SharpeRatio > 0 {
			sharpeCol = k.upInk
		} else if res.SharpeRatio < 0 {
			sharpeCol = k.downInk
		}
	}
	tradesSub := lang.T("空仓")
	if res.PosSide != 0 {
		tradesSub = lang.T("持仓中")
	}
	avgWinText := "—"
	avgWinCol := t.TextMuted
	if res.WinningTrades > 0 {
		avgWinText = formatSignedUSD(res.AvgWin)
		avgWinCol = k.upInk
	}
	avgLossText := "—"
	avgLossCol := t.TextMuted
	if res.LosingTrades > 0 {
		avgLossText = formatSignedUSD(res.AvgLoss)
		avgLossCol = k.downInk
	}

	kpiCard := func(title, value, note string, valCol, noteCol ui.Color) {
		ui.Column(c).Grow(1).MinWidth(0).Height(68).Padding(8, 12).Gap(2).Radius(8).Background(k.field).Border(1, k.line).Children(func() {
			ui.Text(c, title).FontSize(11).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, value).FontSize(15).FontWeight(700).FontFeatures("tnum").TextColor(valCol).SingleLine()
			if note != "" {
				ui.Text(c, note).FontSize(11).FontFeatures("tnum").TextColor(noteCol).SingleLine()
			}
		})
	}
	ui.Column(c).FillWidth().Shrink(0).Padding(12, 24, 8, 24).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			kpiCard(lang.T("净利润"), formatSignedUSD(res.NetProfit), pctText(res.NetProfitPct, 2), k.move(res.NetProfit), k.move(res.NetProfit))
			kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", res.WinningTrades, res.LosingTrades), t.Text, t.TextMuted)
			kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
			kpiCard(lang.T("最大回撤"), ddText, ddSub, ddCol, t.TextMuted)
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			kpiCard(lang.T("夏普比率"), sharpeText, lang.T("年化"), sharpeCol, t.TextMuted)
			kpiCard(lang.T("总成交"), strconv.Itoa(res.TotalTrades), tradesSub, t.Text, t.TextMuted)
			kpiCard(lang.T("平均盈利"), avgWinText, lang.F("%d笔盈利", res.WinningTrades), avgWinCol, t.TextMuted)
			kpiCard(lang.T("平均亏损"), avgLossText, lang.F("%d笔亏损", res.LosingTrades), avgLossCol, t.TextMuted)
		})
	})
}

// drawStrategyEquityCurve paints the mark-to-market equity curve (top) and
// underwater drawdown curve (bottom) inside r.
func drawStrategyEquityCurve(p *ui.Painter, r ui.Rect, res *pine.StrategyResult, k palette) {
	if r.W <= 32 || r.H <= 32 {
		return
	}
	curve := res.EquityCurve
	if len(curve) == 0 {
		curve = []float64{res.InitialCapital}
	}
	const padL, padR, padT, padB, gap = float32(12), float32(74), float32(10), float32(8), float32(6)
	innerW := max(r.W-padL-padR, 10)
	innerH := max(r.H-padT-padB-gap, 20)
	eqH := float32(math.Round(float64(innerH * 0.68)))
	ddH := max(innerH-eqH, 14)

	eqRect := ui.Rect{X: r.X + padL, Y: r.Y + padT, W: innerW, H: eqH}
	ddRect := ui.Rect{X: r.X + padL, Y: eqRect.Y + eqH + gap, W: innerW, H: ddH}

	// Build underwater drawdown % series and downsample when bars > canvas pixels.
	ddFull := make([]float64, len(curve))
	peak := res.InitialCapital
	maxDD := 0.0
	for i, v := range curve {
		if v > peak {
			peak = v
		}
		if peak > 0 {
			dd := (peak - v) / peak * 100.0
			ddFull[i] = dd
			if dd > maxDD {
				maxDD = dd
			}
		}
	}
	maxPts := max(int(innerW), 2)
	eqPts := curve
	ddPts := ddFull
	if len(curve) > maxPts {
		eqPts = make([]float64, maxPts)
		ddPts = make([]float64, maxPts)
		for b := range maxPts {
			i0 := b * len(curve) / maxPts
			i1 := (b + 1) * len(curve) / maxPts
			if i1 <= i0 {
				i1 = i0 + 1
			}
			eqPts[b] = curve[i1-1]
			worstDD := 0.0
			for j := i0; j < i1 && j < len(ddFull); j++ {
				if ddFull[j] > worstDD {
					worstDD = ddFull[j]
				}
			}
			ddPts[b] = worstDD
		}
	}

	lo, hi := res.InitialCapital, res.InitialCapital
	for _, v := range eqPts {
		lo, hi = min(lo, v), max(hi, v)
	}
	minSpan := max(res.InitialCapital*0.005, 10.0)
	if hi-lo < minSpan {
		midVal := (lo + hi) / 2
		lo, hi = midVal-minSpan/2, midVal+minSpan/2
	} else {
		pad := (hi - lo) * 0.12
		lo, hi = lo-pad, hi+pad
	}
	yEq := func(v float64) float32 {
		return eqRect.Y + float32((hi-v)/(hi-lo))*eqRect.H
	}
	s := p.Scale()
	px := 1 / s
	mid := func(v float32) float32 { return (float32(math.Floor(float64(v*s))) + 0.5) / s }

	col := k.up
	ink := k.upInk
	if res.NetProfit < 0 {
		col = k.down
		ink = k.downInk
	}

	// Equity pane.
	p.Clip(eqRect, 0, func() {
		initY := mid(yEq(res.InitialCapital))
		dash(p, eqRect.X, initY, eqRect.X+eqRect.W, initY, px, k.muted.Alpha(0.55), "")
		if len(eqPts) == 1 {
			y0 := mid(yEq(eqPts[0]))
			p.Line(eqRect.X, y0, eqRect.X+eqRect.W, y0, 2, col)
			return
		}
		xs := make([]float32, len(eqPts))
		ys := make([]float32, len(eqPts))
		for i, v := range eqPts {
			xs[i] = eqRect.X + eqRect.W*float32(i)/float32(len(eqPts)-1)
			ys[i] = yEq(v)
		}
		var area ui.Path
		area.MoveTo(xs[0], ys[0])
		for i := 1; i < len(eqPts); i++ {
			area.LineTo(xs[i], ys[i])
		}
		area.LineTo(xs[len(eqPts)-1], eqRect.Y+eqRect.H).LineTo(xs[0], eqRect.Y+eqRect.H).Close()
		p.FillPathGradient(&area, ui.LinearGradient{From: col.Alpha(0.24), To: col.Alpha(0.02), Angle: 180})

		line := liner{p: p, w: 1.8, c: col}
		for i := range eqPts {
			line.lineTo(xs[i], ys[i])
		}
		line.flush()
	})

	// Subtle separator between equity and drawdown panes.
	sepY := mid(eqRect.Y + eqH + gap/2)
	p.Line(r.X+padL, sepY, r.X+r.W-padR, sepY, px, k.line)

	// Underwater drawdown pane.
	ddMax := max(maxDD*1.15, 1.0)
	yDD := func(dd float64) float32 {
		return ddRect.Y + float32(dd/ddMax)*ddRect.H
	}
	p.Clip(ddRect, 0, func() {
		p.Line(ddRect.X, mid(ddRect.Y), ddRect.X+ddRect.W, mid(ddRect.Y), px, k.muted.Alpha(0.35))
		if len(ddPts) >= 2 && maxDD > 0 {
			var area ui.Path
			area.MoveTo(ddRect.X, ddRect.Y)
			line := liner{p: p, w: 1.2, c: k.down.Alpha(0.85)}
			for i, dd := range ddPts {
				x := ddRect.X + ddRect.W*float32(i)/float32(len(ddPts)-1)
				y := yDD(dd)
				area.LineTo(x, y)
				line.lineTo(x, y)
			}
			area.LineTo(ddRect.X+ddRect.W, ddRect.Y).Close()
			p.FillPath(&area, k.down.Alpha(0.22))
			line.flush()
		}
	})

	// Right-side scale annotations.
	axX := eqRect.X + eqRect.W + 8
	label(p, axX, eqRect.Y+5, span(formatWholeUSD(hi), 10, k.muted, 0), alignStart)
	lastY := min(max(yEq(res.Equity), eqRect.Y+18), eqRect.Y+eqRect.H-5)
	label(p, axX, lastY, span(formatWholeUSD(res.Equity), 10.5, ink, 600), alignStart)

	label(p, axX, ddRect.Y+5, span("0%", 9.5, k.muted, 0), alignStart)
	if maxDD >= 0.01 {
		label(p, axX, ddRect.Y+ddRect.H-4, span(fmt.Sprintf("-%.1f%%", maxDD), 9.5, k.downInk, 500), alignStart)
	}
}
