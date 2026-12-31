package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The object tree, as TradingView's: what is on the chart, by kind. The
// indicators with an eye, their settings and a delete each, those on the
// candles topmost first with the candles among them, all with a step up or
// down; the drawings,
// the topmost first, with an eye, a lock, their settings, a step up or down
// the stack and a delete, a click on one selecting it on the chart; and the
// market's alerts, with a pause and a delete. Changes to the drawings can be
// undone as on the chart. From the column of tools, the chart's menu and
// Alt+O.

func (a *application) openTree() {
	defer a.publishUI()
	a.treeOpen, a.textMenu, a.brushMenu, a.fibMenu, a.shapeMenu = true, false, false, false, false
}

func (a *application) treeDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.treeOpen {
		return
	}
	size := c.Size()
	dialogBase(&a.treeOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(560), mygostyle.Height(func() float32 { return min(640, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("对象树"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "对象树", "关闭对象树", func() { a.treeOpen = false; a.publishUI() })
			base, _ := a.names(a.symbol)
			iv, _ := intervalOf(a.interval)
			ui.Text(base+a.after(a.symbol)+" · "+iv.name()).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 24, 8, 24), mygostyle.SingleLine(true))
			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
			ui.ScrollView().Key("tree-rows").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 16, 0)).Children(func() {
					cl := a.cell
					revision := ui.NewSignal(0)
					changed := func() { revision.Set(revision.Peek() + 1) }
					ui.DynamicOn(revision.Get, func(int) {
						a.on(cl, func() {
							a.treeIndicators(t, k, changed)
							a.treeDrawings(t, k, changed)
							a.treeAlerts(t, k, changed)
						})
					})
				})
			})
		})
	}, func() { a.treeOpen = false; a.publishUI() })
}

// treeSection is a kind's heading and its count, then its rows, or what to
// do to have some.
func treeSection(t *ui.Theme, name string, n int, empty string, rows func()) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(36), mygostyle.Padding(10, 24, 0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T(name)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
		ui.Text(strconv.Itoa(n)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
	if n == 0 {
		ui.Text(lang.T(empty)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(4, 24, 8, 24))
		return
	}
	rows()
}

// treeRow is a row of the tree: its icon, its name and what it says, and
// its buttons. It reports a click on the row beside the buttons.
func treeRow(t *ui.Theme, k palette, key, label string, icon *ui.SVG, name, sub string, faint bool, buttons func()) ui.Element {
	row := ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.NoShrink(true), mygostyle.Padding(mygostyle.Pad(0, 12, 0, 24).Logical()), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Label(label)
	row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	ink, muted := t.Text, t.TextMuted
	if faint {
		ink, muted = t.TextMuted.Alpha(0.7), t.TextMuted.Alpha(0.6)
	}
	row.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(muted))
		ui.Text(name).Style(mygostyle.FontSize(13), mygostyle.FontWeight(500), mygostyle.TextColor(ink), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		ui.Text(sub).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(muted), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Grow(1))
		buttons()
	})
	return row
}

func (a *application) treeIndicators(t *ui.Theme, k palette, changed func()) {
	stack := a.indicatorStack()
	steps := func(id int64) {
		at := slices.Index(stack, id)
		if at < 0 {
			return
		}
		legendButton(t, k, fmt.Sprintf("tree-ind-up-%d", id), "上移一层", upIcon).Disabled(at == len(stack)-1).OnClick(func() {
			a.restackIndicator(id, forward)
			changed()
		})
		legendButton(t, k, fmt.Sprintf("tree-ind-down-%d", id), "下移一层", downIcon).Disabled(at == 0).OnClick(func() {
			a.restackIndicator(id, backward)
			changed()
		})
	}
	treeSection(t, "指标", len(a.indicators), "还没有指标。顶栏「指标」里添加", func() {
		order := slices.Clone(stack)
		slices.Reverse(order)
		for i := range a.indicators {
			if !slices.Contains(stack, a.indicators[i].ID) {
				order = append(order, a.indicators[i].ID)
			}
		}
		for _, id := range order {
			if id == candlesID {
				if len(stack) > 1 {
					treeRow(t, k, "tree-candles", lang.T("K线"), candleIcon, lang.T("K线"), "", false, func() { steps(id) })
				}
				continue
			}
			ind := a.indicatorByID(id)
			kind, ok := kindOf(ind.Kind)
			if !ok {
				continue
			}
			name := kind.short + " " + ind.paramText()
			hidden := !a.indShown(ind)
			treeRow(t, k, fmt.Sprintf("tree-ind-%d", id), strings.TrimSpace(name), fxIcon, strings.TrimSpace(name), lang.T(kind.name), hidden, func() {
				steps(id)
				label, icon := "隐藏指标", eyeIcon
				if hidden {
					label, icon = "显示指标", eyeOffIcon
				}
				legendButton(t, k, fmt.Sprintf("tree-ind-eye-%d", id), label, icon).OnClick(func() {
					iv := a.currentInterval()
					switch {
					case ind.Hidden:
						ind.Hidden = false
					case ind.hiddenOnInterval(iv):
						ind.HideOn = slices.DeleteFunc(ind.HideOn, func(s string) bool { return s == iv })
						if len(ind.HideOn) == 0 {
							ind.HideOn = nil
						}
					default:
						ind.Hidden = true
					}
					a.save()
					changed()
				})
				legendButton(t, k, fmt.Sprintf("tree-ind-gear-%d", id), "指标设置", gearIcon).OnClick(func() {
					a.treeOpen = false
					a.openIndicator(id)
				})
				if kind.custom != "" {
					legendButton(t, k, fmt.Sprintf("tree-ind-edit-%d", id), "编辑代码", editIcon).OnClick(func() {
						a.treeOpen = false
						a.openEditor(kind.key, "")
					})
				}
				legendButton(t, k, fmt.Sprintf("tree-ind-del-%d", id), "删除指标", trashIcon).OnClick(func() {
					a.deleteIndicator(id)
					changed()
				})
			})
		}
	})
}

// drawingSummary is what the tree says of d beside its name: its text, or
// where it is, after its indicator's name in that one's pane.
func (a *application) drawingSummary(d *drawing) string {
	ind, k := a.drawingIndicator(d)
	if k == nil {
		return a.drawingPlace(d, a.commaPrice(a.symbol, d.Pts[0].P))
	}
	return k.short + " · " + a.drawingPlace(d, a.valueTextPrec(k, d.Pts[0].P, ind.precision(k)))
}

// drawingPlace is d's text, or where it is: at its first point's value,
// unless its kind is told by something else.
func (a *application) drawingPlace(d *drawing, value string) string {
	switch {
	case d.Text != "" && hasText(d.Kind):
		return "“" + shorten(strings.ReplaceAll(d.Text, "\n", " "), 28) + "”"
	case d.Kind == "brush":
		return lang.F("%d 个点", len(d.Pts))
	case d.Kind == "vline":
		return a.set.Chart.crossTime(d.Pts[0].T, a.intervalMs())
	case d.Kind == "cross":
		return value + " · " + a.set.Chart.crossTime(d.Pts[0].T, a.intervalMs())
	case d.Kind == "avwap":
		bars, _ := a.displayBars()
		if _, pts := computeAnchoredVWAP(bars, d.Pts[0].T); len(pts) > 0 {
			return "VWAP " + a.commaPrice(a.symbol, pts[len(pts)-1].VWAP)
		}
		return a.set.Chart.crossTime(d.Pts[0].T, a.intervalMs())
	}
	return value
}

func (a *application) treeDrawings(t *ui.Theme, k palette, changed func()) {
	ds := a.set.Drawings[a.symbol]
	treeSection(t, "画线", len(ds), "还没有画线。左边工具栏里选一个工具画", func() {
		for i := len(ds) - 1; i >= 0; i-- { // the topmost first
			d := &ds[i]
			tool, _ := toolOf(d.Kind)
			id := d.ID
			key := func(s string) string { return fmt.Sprintf("tree-draw-%s-%d", s, id) }
			hidden := !a.visible(d)
			clicked := treeRow(t, k, key("row"), lang.F("在图表上选中%s", lang.T(tool.label)), tool.icon, lang.T(tool.label), a.drawingSummary(d), hidden, func() {
				change := func(fn func(ds []drawing) []drawing) {
					a.remember("")
					a.setDrawings(fn(a.set.Drawings[a.symbol]))
					if d := a.selected(); d == nil || !a.visible(d) {
						a.sel = 0
					}
					a.save()
					changed()
				}
				at := func(ds []drawing) int { return slices.IndexFunc(ds, func(d drawing) bool { return d.ID == id }) }
				legendButton(t, k, key("up"), "上移", upIcon).Disabled(i == len(ds)-1).OnClick(func() {
					if i < len(ds)-1 {
						change(func(ds []drawing) []drawing {
							if j := at(ds); j >= 0 && j < len(ds)-1 {
								ds[j], ds[j+1] = ds[j+1], ds[j]
							}
							return ds
						})
					}
				})
				legendButton(t, k, key("down"), "下移", downIcon).Disabled(i == 0).OnClick(func() {
					if i > 0 {
						change(func(ds []drawing) []drawing {
							if j := at(ds); j > 0 {
								ds[j], ds[j-1] = ds[j-1], ds[j]
							}
							return ds
						})
					}
				})
				label, icon := "锁定画线", unlockIcon
				if d.Locked {
					label, icon = "解锁画线", lockIcon
				}
				legendButton(t, k, key("lock"), label, icon).OnClick(func() {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j >= 0 {
							ds[j].Locked = !ds[j].Locked
						}
						return ds
					})
				})
				label, icon = "隐藏这条画线", eyeIcon
				if d.Hidden {
					label, icon = "显示这条画线", eyeOffIcon
				}
				legendButton(t, k, key("eye"), label, icon).OnClick(func() {
					change(func(ds []drawing) []drawing {
						if j := at(ds); j >= 0 {
							ds[j].Hidden = !ds[j].Hidden
						}
						return ds
					})
				})
				legendButton(t, k, key("gear"), "画线设置", gearIcon).OnClick(func() {
					a.treeOpen = false
					a.openDrawing(id)
				})
				legendButton(t, k, key("del"), "删除画线", trashIcon).OnClick(func() {
					change(func(ds []drawing) []drawing { return slices.DeleteFunc(ds, func(d drawing) bool { return d.ID == id }) })
				})
			})
			if !hidden {
				clicked.OnClick(func() {
					a.treeOpen, a.sel, a.tool, a.creating = false, id, "", nil
					a.cell.repaintData()
					a.publishUI()
				})
			}
		}
	})
}

func (a *application) treeAlerts(t *ui.Theme, k palette, changed func()) {
	var shown []priceAlert
	for _, al := range slices.Backward(a.set.Alerts) {
		if al.Symbol == a.symbol {
			shown = append(shown, al)
		}
	}
	treeSection(t, "价格警报", len(shown), "这个品种还没有警报。价格轴上点 ⊕ 添加", func() {
		for _, al := range shown {
			id := al.ID
			key := func(s string) string { return fmt.Sprintf("tree-alert-%s-%d", s, id) }
			cond := a.alertCondsText(al)
			name := shorten(a.alertPartText(al.Symbol, al.parts()[0]), 28)
			state := lang.T("监控中")
			switch {
			case !al.Active && al.TriggeredAt > 0:
				state = lang.F("已触发 %s", a.alertTime(al.TriggeredAt))
			case !al.Active:
				state = lang.T("已暂停")
			default:
				state = cmp.Or(a.lineTrouble(&al), state)
			}
			if n := len(al.And.list()); n > 0 {
				state = lang.F("并且还有 %d 个条件", n) + " · " + state
			}
			if al.Note != "" {
				state += " · " + al.Note
			}
			treeRow(t, k, key("row"), cond, alarmIcon, name, state, !al.Active, func() {
				label, icon := "暂停这个警报", pauseIcon
				if !al.Active {
					label, icon = "恢复这个警报", playIcon
				}
				legendButton(t, k, key("toggle"), label, icon).OnClick(func() {
					a.changeAlerts(func(as []priceAlert) []priceAlert {
						for i := range as {
							if as[i].ID == id {
								as[i].Active = !as[i].Active
							}
						}
						return as
					})
					changed()
				})
				legendButton(t, k, key("del"), "删除警报", trashIcon).OnClick(func() {
					a.changeAlerts(func(as []priceAlert) []priceAlert {
						return slices.DeleteFunc(as, func(x priceAlert) bool { return x.ID == id })
					})
					changed()
				})
			})
		}
	})
}

var (
	upIcon   = svg("<path d='M8 13V3M4 7l4-4 4 4'/>")
	downIcon = svg("<path d='M8 3v10M4 9l4 4 4-4'/>")
)
