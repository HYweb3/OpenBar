package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// symbolSearch is the search over the charts, as TradingView's: opened by
// a click on the market's name in the top bar, by ⌘K, or by typing a letter
// or a digit with nothing else taking the keys, the watchlist shown or not.
// A market picked shows on the chart and the search closes, the watchlist
// left as it is; the button on its row watches it or takes it off. It edits
// the watchlist's query, which it empties as it closes.
func (a *application) symbolSearch(c *ui.Context, t *ui.Theme, k palette) {
	if !a.symSearch {
		if a.symShown { // closed by Escape or a click beside it
			a.symShown = false
			a.symSearchCompare = false
			a.clearSearch()
		}
		return
	}
	first := !a.symShown
	a.symShown = true
	compare := a.symSearchCompare
	_, wh := c.Size()
	ui.DialogBase(c.Key("symbol-search"), &a.symSearch, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panelLabel := lang.T("搜索品种")
		if compare {
			panelLabel = lang.T("对比品种")
		}
		panel.Width(620).Height(min(600, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(panelLabel)
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			closeDialog := func() { a.symSearch, a.symSearchCompare = false, false }
			if compare {
				dialogHeader(c, t, k, "对比品种", "关闭对比", closeDialog)
			} else {
				dialogHeader(c, t, k, "搜索品种", "关闭搜索", closeDialog)
			}
			ui.Box(c).FillWidth().Shrink(0).Padding(0, 20, 10, 20).Children(func() {
				if field := a.searchBox(c, t, k); first {
					field.Focus()
				}
			})
			if compare && len(a.compares) > 0 {
				ui.Row(c.Key("compare-pills")).FillWidth().Shrink(0).Wrap().Padding(0, 20, 8, 20).Gap(6).AlignItems(ui.Center).Children(func() {
					for _, cs := range a.compares {
						sym := cs.Symbol
						name := a.compareDisplayName(sym)
						col := cs.color()
						ui.Row(c.Key("cmp-pill-"+sym)).Height(26).Padding(0, 4, 0, 8).Gap(6).AlignItems(ui.Center).Radius(13).
							Background(k.field).Border(1, k.line).Children(func() {
							ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(col)
							ui.Text(c, name).FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
							x := ui.ButtonBase(c.Key("cmp-pill-del-"+sym)).Size(18, 18).Shrink(0).Center().Radius(9).Cursor(ui.CursorPointer).
								Label(lang.F("移除对比 %s", name)).Tooltip(lang.T("移除对比"))
							if x.Hovered() {
								x.Background(k.hover)
							}
							if x.Children(func() { ui.Icon(c, clearIcon).Size(10, 10).TextColor(t.TextMuted) }).Clicked() {
								a.afterBuild(func() { a.removeCompare(sym) })
							}
						})
					}
				})
			}
			if a.searchQuery() == "" {
				tip := lang.T("输入代码、拼音或中文：BTC、NQ、QQQ、600795、英伟达。点结果切到图表上，右边的 + 把它加进自选")
				if compare {
					tip = lang.T("输入代码、拼音或中文搜索并叠加对比品种，按可视起点归一化对比涨跌幅")
				}
				ui.Text(c, tip).FontSize(12).TextColor(t.TextMuted).Padding(8, 24).FillWidth()
				return
			}
			a.results(c, t, k)
		})
	})
}

// navShortcuts are the keys that go through the watchlist and open the
// symbol search, as TradingView's: Space and ↓ show the next market on the
// chart, Shift+Space and ↑ the one before; ⌘K, or a letter or 0 typed,
// opens the search with it, and a digit 1 to 9 the box switching the bar
// size (ivQuick), which hands a stock's code on to the search. None of them is taken from a dialog, from text
// being typed or from a drawing being drawn, moved or edited.
func (a *application) navShortcuts(c *ui.Context) {
	if a.modalOpen() {
		return
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyK, func() { a.openSymSearch("") })
	c.OnWindowShortcut(ui.Alt, ui.KeyA, func() { a.openAlerts(0) })
	c.OnWindowShortcut(ui.Alt, ui.KeyB, func() { a.openStrategyTester(0) })
	c.OnWindowShortcut(ui.Alt, ui.KeyD, a.toggleOrderBook)
	c.OnWindowShortcut(ui.Alt, ui.KeyG, a.openGoto)
	c.OnWindowShortcut(ui.Alt, ui.KeyN, a.openNotes)
	c.OnWindowShortcut(ui.Alt, ui.KeyO, a.openTree)
	c.OnWindowShortcut(ui.Alt, ui.KeyS, a.openScreener)
	if a.typing() || a.sel != 0 || a.creating != nil || a.drag != dragNone {
		return
	}
	for _, s := range []struct {
		mods ui.Modifiers
		key  ui.Key
		by   int
	}{{0, ui.KeySpace, 1}, {0, ui.KeyDown, 1}, {ui.Shift, ui.KeySpace, -1}, {0, ui.KeyUp, -1}} {
		c.OnWindowShortcut(s.mods, s.key, func() { a.stepWatch(s.by) })
	}
	typed := func(mods ui.Modifiers, key ui.Key, s string) {
		c.OnWindowShortcut(mods, key, func() { a.openSymSearch(s) })
	}
	for key := ui.KeyA; key <= ui.KeyZ; key++ {
		s := string(rune('a' + int(key-ui.KeyA)))
		typed(0, key, s)
		typed(ui.Shift, key, strings.ToUpper(s))
	}
	typed(0, ui.Key0, "0")
	for key := ui.Key1; key <= ui.Key9; key++ {
		d := string(rune('0' + int(key-ui.Key0)))
		c.OnWindowShortcut(0, key, func() { a.openIntervalQuick(d) })
	}
}

// modalOpen is whether a dialog takes the keys.
func (a *application) modalOpen() bool {
	return a.dialog || a.indList || a.indDialog || a.drawDialog || a.ed != nil || a.intra != nil || a.symSearch || a.ivq.open || a.alertsOpen || a.gotoOpen || a.treeOpen || a.replay.sim.ReportOpen || a.stratOpen || a.scr.Open || a.notesOpen
}

// typing is whether text is being typed outside a dialog: in the search,
// or a name for a list, a section, a template or a workspace.
func (a *application) typing() bool {
	return a.qb.focused || a.naming.what != "" || a.tplNaming || a.wsNaming
}
