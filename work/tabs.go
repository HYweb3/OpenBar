package main

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A tab is one chart area, kept while another shows: a layout with its
// charts, the one the toolbar acts on, what they sync and the splits as
// dragged. Its cells stay built and fed, so coming back to it asks for
// nothing and shows the bars that came meanwhile.
type tab struct {
	tabSettings
	cells []*cell
}

// tabBarHeight is how much the strip of tabs takes at the window's top, the
// title bar's height: the window's buttons sit at its right end.
const tabBarHeight = 32

// The price and move a tab shows live in slots of a fixed width. Together
// with tnum's equal-width digits, a tick changes a figure's digits but never
// the tab's width, so the strip never jitters as markets move.
const (
	tabPriceSlot = float32(84) // room for a price like 123,456.78
	tabMoveSlot  = float32(52) // room for a move like +12.34%
)

// tabQuote renders one figure in its slot, tabular and on one line.
func tabQuote(c *ui.Context, text string, color ui.Color, width float32) ui.Element {
	return ui.RichText(c, ui.Span{Text: text, Size: 12, Color: color, Features: "tnum"}).
		SingleLine().Shrink(0).Width(width)
}

// tabLabel is what tab i is called: the market it shows, or 标签 and its
// number for one with no market at all. Nothing of it is the user's to type.
func (a *application) tabLabel(i int) string {
	if sym := a.tabSymbol(i); sym != "" {
		base, _ := a.names(sym)
		return base
	}
	return lang.F("标签 %d", i+1)
}

// layoutCells is how many charts layout shows, one for "" or a name this
// version does not know.
func layoutCells(layout string) int {
	_, n := layoutOf(layout)
	return n
}

// fixTabs fits what a damaged file holds: no tab at all (the one chart area
// from before the tabs), a name empty or kept twice, charts too few for the
// layout or more than there can be, the one shown past the last.
func fixTabs(s *settings) {
	if len(s.Tabs) == 0 {
		s.Tabs = []tabSettings{{Layout: s.Layout, Charts: s.Charts,
			Active: s.Active, Sync: s.Sync, Splits: s.Splits[layoutIDOf(s.Layout)]}}
		s.Tab = 0
		return
	}
	s.Tab = min(max(s.Tab, 0), len(s.Tabs)-1)
	for i := range s.Tabs {
		t := &s.Tabs[i]
		t.Charts = t.Charts[:min(len(t.Charts), maxCells)]
		if len(t.Charts) == 0 {
			t.Charts = []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}}
		}
		for j := range t.Charts {
			t.Charts[j].fix()
		}
		if _, n := layoutOf(t.Layout); n == 1 {
			t.Layout = "" // one chart, or a name this version does not know
		}
		_, n := layoutOf(t.Layout)
		for len(t.Charts) < n {
			t.Charts = append(t.Charts, cloneChart(t.Charts[0]))
		}
		t.Active = min(max(t.Active, 0), n-1)
	}
	// The fields above are the tab shown's: a file torn between the two
	// keeps the charts it has.
	s.Tabs[s.Tab].Layout, s.Tabs[s.Tab].Charts = s.Layout, s.Charts
	s.Tabs[s.Tab].Active, s.Tabs[s.Tab].Sync = s.Active, s.Sync
	s.Tabs[s.Tab].Splits = s.Splits[layoutIDOf(s.Layout)]
}

// tabsOf is set's tabs, the one chart area for settings from before them.
func tabsOf(set settings) []tabSettings {
	if len(set.Tabs) > 0 {
		return set.Tabs
	}
	return []tabSettings{{Layout: set.Layout, Charts: set.Charts,
		Active: set.Active, Sync: set.Sync, Splits: set.Splits[layoutIDOf(set.Layout)]}}
}

// captureTab keeps the chart area as the tab shown has it, for the file and
// for coming back to it.
func (a *application) captureTab() {
	i := a.set.Tab
	if i < 0 || i >= len(a.tabs) {
		return
	}
	t := a.tabs[i]
	t.Layout, t.Active, t.Sync = a.set.Layout, a.active, a.set.Sync
	t.Splits = slices.Clone(a.set.Splits[a.layoutID()])
	t.Charts = make([]chartSettings, len(a.cells))
	for j, c := range a.cells {
		t.Charts[j] = c.saved()
	}
	t.cells = a.cells
	a.set.Tabs[i] = t.tabSettings
}

// showTab makes tab i the one shown: the layout, the charts and what they
// sync are its own, and its charts, kept while it was away, show again.
func (a *application) showTab(i int) {
	if i < 0 || i >= len(a.tabs) || i == a.set.Tab {
		return
	}
	a.captureTab()
	a.showCaptured(i)
}

// showCaptured shows tab i, the one shown kept already.
func (a *application) showCaptured(i int) {
	t := a.tabs[i]
	a.set.Tab = i
	a.set.Layout, a.set.Sync, a.active = t.Layout, t.Sync, t.Active
	a.setSplitsOf(a.layoutID(), t.Splits)
	a.cells = t.cells
	a.active = min(max(a.active, 0), len(a.cells)-1)
	a.maxed, a.splitHeld = -1, ""
	a.cell = a.activeCell()
	a.keepTabFed(t)
	a.save()
}

// keepTabFed gives a tab's charts the feeds they lost while it was away: a
// tab shows no chart frozen at the market it left. The charts it has loaded
// are the ones it shows, a layout with fewer not being asked for the rest.
// A chart with no market yet, a tab just left blank, has nothing to ask for.
func (a *application) keepTabFed(t *tab) {
	for _, c := range t.cells[:min(len(t.cells), layoutCells(t.Layout))] {
		if c.share == nil && c.symbol != "" {
			a.on(c, func() { a.open(c.symbol, c.interval) })
		}
	}
}

// allCells are the charts of every tab, the tab shown's as a.cells has them:
// what stops, reloads or drops something on every chart reaches the tabs
// not shown too.
func (a *application) allCells() []*cell {
	all := slices.Clone(a.cells)
	for i, t := range a.tabs {
		if i != a.set.Tab {
			all = append(all, t.cells...)
		}
	}
	return all
}

// tabShown is the tab shown as a new one starts: its layout, the splits as
// dragged and its charts.
func (a *application) tabShown() tabSettings {
	ts := tabSettings{Layout: a.set.Layout, Active: a.active, Sync: a.set.Sync,
		Splits: slices.Clone(a.set.Splits[a.layoutID()])}
	for _, c := range a.cells {
		ts.Charts = append(ts.Charts, cloneChart(c.saved()))
	}
	return ts
}

// tabFrom is the saved layout w as a new one starts, its charts cloned.
func (a *application) tabFrom(w workspace) tabSettings {
	n := min(len(w.Charts), layoutCells(w.Layout))
	ts := tabSettings{Layout: w.Layout, Active: w.Active, Sync: w.Sync,
		Splits: slices.Clone(w.Splits), Charts: make([]chartSettings, 0, n)}
	for _, cs := range w.Charts[:n] {
		ts.Charts = append(ts.Charts, cloneChart(cs))
	}
	return ts
}

// addTab appends a tab with ts, its charts built to show, and shows it.
func (a *application) addTab(ts tabSettings) int {
	if len(ts.Charts) == 0 {
		ts.Charts = []chartSettings{{Symbol: a.symbol, Interval: a.interval}}
	}
	t := &tab{tabSettings: ts}
	for _, cs := range ts.Charts {
		t.cells = append(t.cells, newCell(cloneChart(cs), a.set.Chart))
	}
	a.tabs = append(a.tabs, t)
	a.set.Tabs = append(slices.Clone(a.set.Tabs), ts)
	a.opening = true // its charts ask for their bars: nothing new to keep yet
	a.showCaptured(len(a.tabs) - 1)
	a.opening = false
	a.save()
	return len(a.tabs) - 1
}

// closeTab drops tab i, its charts stopping their feeds unless another
// chart takes them; the last tab stays.
func (a *application) closeTab(i int) {
	if len(a.tabs) <= 1 || i < 0 || i >= len(a.tabs) {
		return
	}
	if i == a.set.Tab {
		a.captureTab()
	}
	for _, c := range a.tabs[i].cells {
		a.on(c, a.park)
	}
	a.tabs = slices.Delete(a.tabs, i, i+1)
	a.set.Tabs = slices.Delete(slices.Clone(a.set.Tabs), i, i+1)
	switch {
	case i < a.set.Tab: // the one shown moved left
		a.set.Tab--
	case i == a.set.Tab: // the next shows, or the one before the last
		a.set.Tab = -1
		a.showCaptured(min(i, len(a.tabs)-1))
		a.watchQuotes() // the closed tab's market, no longer followed
		return
	}
	a.save()
	a.watchQuotes()
}

// moveTab puts tab from where tab to is, as a tab dragged onto another
// lands: the tab shown stays shown.
func (a *application) moveTab(from, to int) {
	if from == to || min(from, to) < 0 || max(from, to) >= len(a.tabs) {
		return
	}
	shown := a.tabs[a.set.Tab]
	t, ts := a.tabs[from], a.set.Tabs[from]
	a.tabs = slices.Insert(slices.Delete(a.tabs, from, from+1), to, t)
	a.set.Tabs = slices.Insert(slices.Delete(slices.Clone(a.set.Tabs), from, from+1), to, ts)
	a.set.Tab = slices.Index(a.tabs, shown)
	a.save()
}

// tabDrag is tab i being dragged to another place in the strip.
type tabDrag struct{ i int }

// openSymbolForTab has the symbol search pick the market tab i shows: a click
// on the tab shown, or the + of a new one.
func (a *application) openSymbolForTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	if i != a.set.Tab {
		a.showTab(i)
	}
	a.symTab = i
	a.openSymSearch("")
}

// tabAddBlank asks for the market a blank tab shows: the tab comes once one
// is picked.
func (a *application) tabAddBlank() {
	a.captureTab()
	a.tabAdds(tabSettings{Sync: a.set.Sync, Charts: []chartSettings{{Interval: a.interval}}})
}

// tabAdd asks for the market a tab as the one shown shows: 快速创建, the quick
// way, its charts made once one is picked.
func (a *application) tabAdd() {
	a.captureTab()
	a.tabAdds(a.tabShown())
}

// tabAddAs asks for the market a tab made from the saved layout w shows.
func (a *application) tabAddAs(w workspace) {
	a.captureTab()
	a.tabAdds(a.tabFrom(w))
}

// tabAdds asks for the market the new tab ts shows, and makes the tab once one
// is picked: a search left before that makes none.
func (a *application) tabAdds(ts tabSettings) {
	a.pendTab, a.symTab = &ts, -1
	a.openSymSearch("")
}

var closeIcon = svg("<path d='M4 4l8 8M12 4l-8 8'/>")

// tabBar is the strip on the window's top, over the toolbar: a click shows a
// tab, × closes it, and + adds one. It stays clear of the window's buttons,
// and drags the window past its tabs.
func (a *application) tabBar(c *ui.Context, t *ui.Theme, k palette) {
	bar := c.TitleBar()
	left := float32(6)
	if bar.Left > 0 { // past the traffic lights by the room between two of them
		left = bar.Left + 10
	}
	ui.Row(c.Key("tab-bar")).FillWidth().Height(max(bar.Height, tabBarHeight)).Shrink(0).
		Padding(0, bar.Right, 0, left).Gap(4).AlignItems(ui.Center).
		Background(k.bg).BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
		for i := range a.tabs {
			a.tabButton(c, t, k, i)
		}
		a.tabAddButton(c, t, k)
		// Left over: the room to drag the window by.
		ui.Box(c).Grow(1).FillHeight().DragWindow()
	})
}

// tabSymbol is the market tab i shows: the one its active chart has.
func (a *application) tabSymbol(i int) string {
	if i < 0 || i >= len(a.tabs) {
		return ""
	}
	cs := a.tabs[i].Charts
	if len(cs) == 0 {
		return ""
	}
	return cs[min(max(a.tabs[i].Active, 0), len(cs)-1)].Symbol
}

// tabMove is what tab i's market last traded at, as the toolbar's headline
// shows it for the tab shown, and the move the tab's strip writes beside it.
// The move is the one since the day began; until that open is in, the 24
// hours', so a tab never loses the number between two opens.
func (a *application) tabMove(i int) (last, chg float64, ok, moved bool) {
	sym := a.symbol
	if i == a.set.Tab {
		last, _, chg, ok, moved = a.lastPrice()
	} else {
		sym = a.tabSymbol(i)
		q, hasQ := a.quotes[sym]
		if sym == "" || !hasQ {
			return 0, 0, false, false
		}
		last, ok = q.Last, true
		chg, moved = a.change(sym, q)
	}
	if ok && !moved {
		if q, hasQ := a.quotes[sym]; hasQ && q.Open > 0 {
			chg, moved = q.Change(), true
		}
	}
	return last, chg, ok, moved
}

// tabSymbols are the markets the tabs show, the ones hidden too: their
// quotes and day's opens are followed, so a tab coming up has its price and
// move at once.
func (a *application) tabSymbols() []string {
	syms := make([]string, 0, len(a.tabs))
	for i := range a.tabs {
		if sym := a.tabSymbol(i); sym != "" {
			syms = append(syms, sym)
		}
	}
	return syms
}

func (a *application) tabButton(c *ui.Context, t *ui.Theme, k palette, i int) {
	label := a.tabLabel(i)
	root, _ := layoutOf(a.tabs[i].Layout)
	shown := i == a.set.Tab
	row := ui.Row(c.Key(fmt.Sprintf("tab-%d", i))).Height(26).Padding(2, 9).Gap(6).Radius(5).
		AlignItems(ui.Center).Shrink(0).MaxWidth(460).ClipX().Cursor(ui.CursorPointer).
		Label(lang.F("显示标签 %s", label)).Tooltip(lang.T("点击换品种，拖动调整顺序")).Drag(tabDrag{i})
	if over, ok := ui.DragOver[tabDrag](row); ok && over.i != i {
		// A bar on the side the tab dragged lands on.
		if over.i < i {
			row.BorderWidth(0, 2, 0, 0)
		} else {
			row.BorderWidth(0, 0, 0, 2)
		}
		row.BorderColor(k.accent)
	}
	if got, ok := ui.Drop[tabDrag](row); ok {
		a.afterBuild(func() { a.moveTab(got.i, i) })
	}
	switch {
	case shown:
		row.Background(k.chosen)
	case row.Hovered():
		row.Background(k.hover)
	}
	sym := a.tabSymbol(i)
	closed := false
	row.Children(func() {
		// What the tab shows, as TradingView's: the market's icon and name,
		// its last price and move. The price and move sit in fixed-width
		// slots with tabular numerals, so a tick changes their digits, never
		// the tab's width. The ink is the top bar's below it: the tab shown
		// is known by its band, not by another colour.
		if sym == "" {
			layoutIcon(c, root, t.TextMuted)
		} else {
			a.symIcon(c, sym, 16)
		}
		base, _ := a.names(sym)
		fixedText(c, ui.Span{Text: base, Size: 12, Weight: 700, Color: t.Text})
		// The caret TradingView's tabs have: a click asks for another market.
		ui.Icon(c, chevronIcon).Size(9, 9).Shrink(0).Rotate(90).TextColor(t.TextMuted)
		last, chg, ok, moved := a.tabMove(i)
		if ok {
			tint := t.Text
			if moved {
				tint = k.move(chg)
			}
			// tabQuote pins each figure to a slot wide enough for the longest
			// price a tab shows; tnum keeps every digit the same width.
			tabQuote(c, a.commaPrice(sym, last), tint, tabPriceSlot)
			if moved {
				tabQuote(c, fmt.Sprintf("%+.2f%%", chg*100), tint, tabMoveSlot)
			}
		}
		if len(a.tabs) > 1 {
			if legendButton(c, t, k, fmt.Sprintf("tab-close-%d", i), lang.F("关闭标签 %s", label), closeIcon).Clicked() {
				closed = true
				a.afterBuild(func() { a.closeTab(i) })
			}
		}
	})
	if closed { // the × closed it: the row does not show it too
		return
	}
	if !row.Clicked() {
		return
	}
	// The tab shown asks for another market; one not shown comes up, and its
	// own market is what a second click changes.
	if shown {
		a.afterBuild(func() { a.openSymbolForTab(i) })
		return
	}
	a.afterBuild(func() { a.showTab(i) })
}

// tabAddButton is the + beside the last tab: it asks what the new tab starts
// as, 全新图表 at once or one of the saved layouts, and the market comes
// after that answer.
func (a *application) tabAddButton(c *ui.Context, t *ui.Theme, k palette) {
	b := ui.ButtonBase(c.Key("tab-add")).Size(24, 24).Shrink(0).Center().Radius(4).
		Cursor(ui.CursorPointer).Label(lang.T("新建标签")).Tooltip(lang.T("新建标签"))
	switch {
	case a.tabMenu:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() { ui.Icon(c, plusIcon).Size(14, 14).TextColor(t.TextMuted) })
	if b.Clicked() {
		a.tabMenu = !a.tabMenu
	}
	ui.Popover(c, b, &a.tabMenu, func() { a.tabAddMenu(c, t, k) })
}

// tabAddMenu asks what a new tab starts as: a blank chart in the default
// layout, 快速创建 with the tab shown's layout and charts, or the layout and
// charts of one the user saved. The market is asked next, either way.
func (a *application) tabAddMenu(c *ui.Context, t *ui.Theme, k palette) {
	ui.Column(c).Width(286).Padding(4).Gap(2).Children(func() {
		a.tabStartItem(c, t, k, "tab-blank", "全新空白图表", "默认空白图表，随后选品种", "", func() {
			a.tabMenu = false
			a.afterBuild(a.tabAddBlank)
		})
		a.tabStartItem(c, t, k, "tab-quick", "快速创建", "沿用当前标签的布局和图表", a.set.Layout, func() {
			a.tabMenu = false
			a.afterBuild(a.tabAdd)
		})
		ui.Box(c).FillWidth().Height(1).Margin(6, 0).Background(k.line)
		ui.Text(c, lang.T("用保存的布局新建")).FontSize(12).TextColor(t.TextMuted).Padding(0, 6, 4, 6)
		if len(a.set.Workspaces) == 0 {
			ui.Text(c, lang.T("还没有保存的布局")).FontSize(11).TextColor(t.TextMuted).
				Padding(0, 6, 6, 6).MaxWidth(260)
			return
		}
		for i, w := range a.set.Workspaces {
			root, _ := layoutOf(w.Layout)
			row := ui.Row(c.Key(fmt.Sprintf("tab-ws-%d", i))).FillWidth().Height(32).Padding(0, 10).Gap(10).
				AlignItems(ui.Center).Radius(4).Cursor(ui.CursorPointer).Label(lang.F("用布局 %s 新建", w.Name))
			if row.Hovered() {
				row.Background(k.hover)
			}
			row.Children(func() {
				layoutIcon(c, root, t.TextMuted)
				ui.Text(c, w.Name).FontSize(13).TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
			})
			if row.Clicked() {
				a.tabMenu = false
				saved := w
				a.afterBuild(func() { a.tabAddAs(saved) })
			}
		}
	})
}

// tabStartItem is one way a new tab starts, in the strip's + and in the
// layout menu's 新标签页: the layout drawn small, its name and what it brings.
// click does the adding and closes the menu it came from.
func (a *application) tabStartItem(c *ui.Context, t *ui.Theme, k palette, key, label, sub, layout string, click func()) {
	row := ui.Row(c.Key(key)).FillWidth().Height(40).Padding(0, 10).Gap(10).AlignItems(ui.Center).
		Radius(4).Cursor(ui.CursorPointer).Label(lang.T(label)).Tooltip(lang.T(sub))
	if row.Hovered() {
		row.Background(k.hover)
	}
	row.Children(func() {
		root, _ := layoutOf(layout)
		layoutIcon(c, root, t.TextMuted)
		ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, lang.T(label)).FontSize(13).TextColor(t.Text).SingleLine()
			ui.Text(c, lang.T(sub)).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
	})
	if row.Clicked() {
		click()
	}
}

// tabsMenu is the layout menu's tabs, under the sync: 新标签页 asks first how
// the tab starts, as the strip's + does, and the tabs under it switch. With
// the one tab it is all that adds a second, the strip coming with it.
func (a *application) tabsMenu(c *ui.Context, t *ui.Theme, k palette) {
	ui.Box(c).FillWidth().Height(1).Margin(6, 0).Background(k.line)
	ui.Row(c).FillWidth().Padding(0, 6, 4, 6).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, lang.T("标签页")).FontSize(12).TextColor(t.TextMuted).Grow(1)
		if ui.Button(c, lang.T("新标签页")).Label(lang.T("点开选空白或沿用当前标签")).Clicked() {
			a.tabsSub = !a.tabsSub
		}
	})
	if a.tabsSub {
		ui.Column(c).Padding(0, 10, 2, 10).Gap(2).Children(func() {
			a.tabStartItem(c, t, k, "menu-tab-blank", "全新空白图表", "默认空白图表，随后选品种", "", func() {
				a.tabsSub, a.layoutMenu = false, false
				a.afterBuild(a.tabAddBlank)
			})
			a.tabStartItem(c, t, k, "menu-tab-quick", "快速创建", "沿用当前标签的布局和图表", a.set.Layout, func() {
				a.tabsSub, a.layoutMenu = false, false
				a.afterBuild(a.tabAdd)
			})
		})
	}
	a.tabsList(c, t, k)
}

// tabsList is the layout menu's line for each tab, the one shown marked.
func (a *application) tabsList(c *ui.Context, t *ui.Theme, k palette) {
	for i := range a.tabs {
		name := a.tabLabel(i)
		chosen := i == a.set.Tab
		row := ui.Row(c.Key(fmt.Sprintf("menu-tab-%d", i))).FillWidth().Height(30).Padding(0, 6).Gap(8).
			AlignItems(ui.Center).Radius(4).Cursor(ui.CursorPointer).Label(lang.F("显示标签 %s", name))
		switch {
		case chosen:
			row.Background(k.chosen)
		case row.Hovered():
			row.Background(k.hover)
		}
		row.Children(func() {
			root, _ := layoutOf(a.tabs[i].Layout)
			col := t.TextMuted
			if chosen {
				col = k.accent
			}
			layoutIcon(c, root, col)
			fixedText(c, ui.Span{Text: name, Size: 13, Color: t.Text})
		})
		if row.Clicked() && !chosen {
			a.layoutMenu = false
			a.afterBuild(func() { a.showTab(i) })
		}
	}
}
