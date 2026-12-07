package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The object tree, as TradingView's: what is on the chart, by kind. The
// indicators with an eye, their settings and a delete each; the drawings,
// the topmost first, with an eye, a lock, their settings, a step up or down
// the stack and a delete, a click on one selecting it on the chart; and the
// market's alerts, with a pause and a delete. Changes to the drawings can be
// undone as on the chart. From the column of tools, the chart's menu and
// Alt+O.

func (a *application) openTree() {
	a.treeOpen, a.textMenu, a.brushMenu, a.fibMenu = true, false, false, false
}

func (a *application) treeDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.treeOpen {
		return
	}
	_, wh := c.Size()
	dialogBase(c.Key("tree-dialog"), &a.treeOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(560).Height(min(640, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("对象树"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "对象树", "关闭对象树", func() { a.treeOpen = false })
			base, _ := a.names(a.symbol)
			iv, _ := intervalOf(a.interval)
			ui.Text(c, base+a.after(a.symbol)+" · "+iv.name()).FontSize(12).TextColor(t.TextMuted).Padding(0, 24, 8, 24).SingleLine()
			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)
			ui.Scroll(c.Key("tree-rows")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(4, 0, 16, 0).Children(func() {
					a.treeIndicators(c, t, k)
					a.treeDrawings(c, t, k)
					a.treeAlerts(c, t, k)
				})
			})
		})
	})
}

// treeSection is a kind's heading and its count, then its rows, or what to
// do to have some.
func treeSection(c *ui.Context, t *ui.Theme, name string, n int, empty string, rows func()) {
	ui.Row(c).FillWidth().Height(36).Padding(10, 24, 0, 24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, lang.T(name)).FontSize(13).FontWeight(600).SingleLine()
		ui.Text(c, strconv.Itoa(n)).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
	})
	if n == 0 {
		ui.Text(c, lang.T(empty)).FontSize(12).TextColor(t.TextMuted).Padding(4, 24, 8, 24)
		return
	}
	rows()
}

// treeRow is a row of the tree: its icon, its name and what it says, and
// its buttons. It reports a click on the row beside the buttons.
func treeRow(c *ui.Context, t *ui.Theme, k palette, key, label string, icon *ui.SVG, name, sub string, faint bool, buttons func()) bool {
	row := ui.Row(c.Key(key)).FillWidth().Height(40).Shrink(0).Padding(0, 12, 0, 24).Gap(10).AlignItems(ui.Center).Label(label)
	if row.Hovered() {
		row.Background(k.hover)
	}
	ink, muted := t.Text, t.TextMuted
	if faint {
		ink, muted = t.TextMuted.Alpha(0.7), t.TextMuted.Alpha(0.6)
	}
	row.Children(func() {
		ui.Icon(c, icon).Size(18, 18).TextColor(muted)
		ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(ink).SingleLine().Shrink(0)
		ui.Text(c, sub).FontSize(12).FontFeatures("tnum").TextColor(muted).SingleLine().MinWidth(0).Shrink(1).Grow(1)
		buttons()
	})
	return row.Clicked()
}

func (a *application) treeIndicators(c *ui.Context, t *ui.Theme, k palette) {
	treeSection(c, t, "指标", len(a.indicators), "还没有指标。顶栏「指标」里添加", func() {
		for i := range a.indicators {
			ind := &a.indicators[i]
			kind, ok := kindOf(ind.Kind)
			if !ok {
				continue
			}
			id := ind.ID
			name := kind.short + " " + ind.paramText()
			treeRow(c, t, k, fmt.Sprintf("tree-ind-%d", id), strings.TrimSpace(name), fxIcon, strings.TrimSpace(name), lang.T(kind.name), ind.Hidden, func() {
				label, icon := "隐藏指标", eyeIcon
				if ind.Hidden {
					label, icon = "显示指标", eyeOffIcon
				}
				if legendButton(c, t, k, fmt.Sprintf("tree-ind-eye-%d", id), label, icon).Clicked() {
					ind.Hidden = !ind.Hidden
					a.save()
				}
				if legendButton(c, t, k, fmt.Sprintf("tree-ind-gear-%d", id), "指标设置", gearIcon).Clicked() {
					a.afterBuild(func() {
						a.treeOpen = false
						a.openIndicator(id)
					})
				}
				if legendButton(c, t, k, fmt.Sprintf("tree-ind-del-%d", id), "删除指标", trashIcon).Clicked() {
					a.afterBuild(func() { a.deleteIndicator(id) })
				}
			})
		}
	})
}

// drawingSummary is what the tree says of d beside its name: its text, or
// where it is.
func (a *application) drawingSummary(d *drawing) string {
	switch {
	case d.Text != "" && hasText(d.Kind):
		return "“" + shorten(strings.ReplaceAll(d.Text, "\n", " "), 28) + "”"
	case d.Kind == "brush":
		return lang.F("%d 个点", len(d.Pts))
	case d.Kind == "vline":
		return a.set.Chart.crossTime(d.Pts[0].T, a.intervalMs())
	case d.Kind == "avwap":
		bars, _ := a.displayBars()
		if _, pts := computeAnchoredVWAP(bars, d.Pts[0].T); len(pts) > 0 {
			return "VWAP " + a.commaPrice(a.symbol, pts[len(pts)-1].VWAP)
		}
		return a.set.Chart.crossTime(d.Pts[0].T, a.intervalMs())
	}
	return a.commaPrice(a.symbol, d.Pts[0].P)
}

func (a *application) treeDrawings(c *ui.Context, t *ui.Theme, k palette) {
	ds := a.set.Drawings[a.symbol]
	treeSection(c, t, "画线", len(ds), "还没有画线。左边工具栏里选一个工具画", func() {
		for i := len(ds) - 1; i >= 0; i-- { // the topmost first
			d := &ds[i]
			tool, _ := toolOf(d.Kind)
			id := d.ID
			key := func(s string) string { return fmt.Sprintf("tree-draw-%s-%d", s, id) }
			hidden := !a.visible(d)
			clicked := treeRow(c, t, k, key("row"), lang.F("在图表上选中%s", lang.T(tool.label)), tool.icon, lang.T(tool.label), a.drawingSummary(d), hidden, func() {
				change := func(fn func(ds []drawing) []drawing) {
					a.afterBuild(func() {
						a.remember("")
						a.setDrawings(fn(a.set.Drawings[a.symbol]))
						if d := a.selected(); d == nil || !a.visible(d) {
							a.sel = 0
						}
						a.save()
					})
				}
				at := func(ds []drawing) int { return slices.IndexFunc(ds, func(d drawing) bool { return d.ID == id }) }
				if legendButton(c, t, k, key("up"), "上移", upIcon).Disabled(i == len(ds)-1).Clicked() && i < len(ds)-1 {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j >= 0 && j < len(ds)-1 {
							ds[j], ds[j+1] = ds[j+1], ds[j]
						}
						return ds
					})
				}
				if legendButton(c, t, k, key("down"), "下移", downIcon).Disabled(i == 0).Clicked() && i > 0 {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j > 0 {
							ds[j], ds[j-1] = ds[j-1], ds[j]
						}
						return ds
					})
				}
				label, icon := "锁定画线", unlockIcon
				if d.Locked {
					label, icon = "解锁画线", lockIcon
				}
				if legendButton(c, t, k, key("lock"), label, icon).Clicked() {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j >= 0 {
							ds[j].Locked = !ds[j].Locked
						}
						return ds
					})
				}
				label, icon = "隐藏这条画线", eyeIcon
				if d.Hidden {
					label, icon = "显示这条画线", eyeOffIcon
				}
				if legendButton(c, t, k, key("eye"), label, icon).Clicked() {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j >= 0 {
							ds[j].Hidden = !ds[j].Hidden
						}
						return ds
					})
				}
				if legendButton(c, t, k, key("gear"), "画线设置", gearIcon).Clicked() {
					a.afterBuild(func() {
						a.treeOpen = false
						a.openDrawing(id)
					})
				}
				if legendButton(c, t, k, key("del"), "删除画线", trashIcon).Clicked() {
					change(func(ds []drawing) []drawing { return slices.DeleteFunc(ds, func(d drawing) bool { return d.ID == id }) })
				}
			})
			if clicked && !hidden {
				a.afterBuild(func() {
					a.treeOpen, a.sel, a.tool, a.creating = false, id, "", nil
				})
			}
		}
	})
}

func (a *application) treeAlerts(c *ui.Context, t *ui.Theme, k palette) {
	var shown []priceAlert
	for _, al := range slices.Backward(a.set.Alerts) {
		if al.Symbol == a.symbol {
			shown = append(shown, al)
		}
	}
	treeSection(c, t, "价格警报", len(shown), "这个品种还没有警报。价格轴上点 ⊕ 添加", func() {
		for _, al := range shown {
			id := al.ID
			key := func(s string) string { return fmt.Sprintf("tree-alert-%s-%d", s, id) }
			cond := lang.T(labelOf(alertConds, al.Cond)) + " " + a.commaPrice(al.Symbol, al.Price)
			state := lang.T("监控中")
			switch {
			case !al.Active && al.TriggeredAt > 0:
				state = lang.F("已触发 %s", a.alertTime(al.TriggeredAt))
			case !al.Active:
				state = lang.T("已暂停")
			}
			if al.Note != "" {
				state += " · " + al.Note
			}
			treeRow(c, t, k, key("row"), cond, alarmIcon, cond, state, !al.Active, func() {
				label, icon := "暂停这个警报", pauseIcon
				if !al.Active {
					label, icon = "恢复这个警报", playIcon
				}
				if legendButton(c, t, k, key("toggle"), label, icon).Clicked() {
					a.afterBuild(func() {
						a.changeAlerts(func(as []priceAlert) []priceAlert {
							for i := range as {
								if as[i].ID == id {
									as[i].Active = !as[i].Active
								}
							}
							return as
						})
					})
				}
				if legendButton(c, t, k, key("del"), "删除警报", trashIcon).Clicked() {
					a.afterBuild(func() {
						a.changeAlerts(func(as []priceAlert) []priceAlert {
							return slices.DeleteFunc(as, func(x priceAlert) bool { return x.ID == id })
						})
					})
				}
			})
		}
	})
}

var (
	upIcon   = svg("<path d='M8 13V3M4 7l4-4 4 4'/>")
	downIcon = svg("<path d='M8 3v10M4 9l4 4 4-4'/>")
)
