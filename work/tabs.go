package main

import (
	"fmt"
	"slices"

	mygostyle "github.com/egoist/mygo/style"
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
// title bar's height: the window's buttons sit at its right end. A tab is
// tabHeight of it, standing on its bottom, as wide as every other: tabWidth
// unless the settings pick another, narrower as the strip fills, as a
// browser's.
const (
	tabBarHeight = 40
	tabHeight    = 34
	tabWidth     = 168
	tabMinWidth  = 96
	tabRound     = 8 // the tab shown's top corners, and the curves into the toolbar
	// trafficLightY has the 14 tall traffic lights halfway down the strip.
	trafficLightY = (tabBarHeight - 14) / 2
)

// tabLabel is what tab i is called: the name the user gave it, else its market.
func (a *application) tabLabel(i int) string {
	if name := a.tabs[i].named(); name != "" {
		return name
	}
	return a.tabMarket(i)
}

// named is the name the user gave t, "" for none.
func (t *tabSettings) named() string {
	if t.Name == nil {
		return ""
	}
	return *t.Name
}

// nameTab calls t name, "" for its market again.
func (a *application) nameTab(t *tab, name string) {
	i := slices.Index(a.tabs, t)
	if i < 0 || name == t.named() {
		return
	}
	t.Name = &name
	a.set.Tabs[i].Name = t.Name
	a.save()
}

// tabMarket is the market tab i shows, or 标签 and its number for one with no
// market at all.
func (a *application) tabMarket(i int) string {
	if sym := a.tabSymbol(i); sym != "" {
		base, _ := a.names(sym)
		return base
	}
	return lang.F("标签 %d", i+1)
}

// Tab icons and pointer handlers share the immutable layout trees.
type tabLayout struct {
	root  *split
	cells int
}

var tabLayouts = func() map[string]tabLayout {
	layouts := make(map[string]tabLayout)
	for _, kinds := range layoutKinds {
		for _, kind := range kinds {
			root, cells := layoutOf(kind.id)
			layouts[kind.id] = tabLayout{root, cells}
		}
	}
	return layouts
}()

func tabLayoutOf(id string) tabLayout {
	if layout, ok := tabLayouts[id]; ok {
		return layout
	}
	return tabLayouts["s"]
}

func layoutCells(layout string) int { return tabLayoutOf(layout).cells }

// fixTabs fits what a damaged file holds: no tab at all (the one chart area
// from before the tabs), a name empty or kept twice, charts too few for the
// layout or more than there can be, the one shown past the last, a watchlist
// that is not there.
func fixTabs(s *settings) {
	s.ActiveDeck = *s.tabDeck(&s.ActiveDeck)
	if len(s.Tabs) == 0 {
		s.Tabs = tabsOf(*s)
		s.Tab = 0
		return
	}
	s.Tab = min(max(s.Tab, 0), len(s.Tabs)-1)
	ids := map[int64]bool{0: true}
	for i := range s.Tabs {
		t := &s.Tabs[i]
		t.fix()
		if t.ID == 0 {
			t.ID = int64(i + 1)
		}
		if ids[t.ID] {
			t.ID = nextID(t.ID)
		}
		ids[t.ID] = true
		t.Deck = s.tabDeck(t.Deck)
	}
	// The fields above are the tab shown's: a file torn between the two
	// keeps the charts it has.
	s.Tabs[s.Tab].Layout, s.Tabs[s.Tab].Charts = s.Layout, s.Charts
	s.Tabs[s.Tab].Active, s.Tabs[s.Tab].Sync = s.Active, s.Sync
	s.Tabs[s.Tab].Splits = s.Splits[layoutIDOf(s.Layout)]
	s.Tabs[s.Tab].Deck = s.tabDeck(nil)
}

// fix fits t's charts to its layout, as fixTabs says.
func (t *tabSettings) fix() {
	t.Charts = t.Charts[:min(len(t.Charts), maxCells)]
	if len(t.Charts) == 0 {
		t.Charts = []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}}
	}
	for j := range t.Charts {
		t.Charts[j].fix()
	}
	n := layoutCells(t.Layout)
	if n == 1 {
		t.Layout = "" // one chart, or a name this version does not know
	}
	for len(t.Charts) < n {
		t.Charts = append(t.Charts, cloneChart(t.Charts[0]))
	}
	t.Active = min(max(t.Active, 0), n-1)
}

// fixWindows fits what a damaged file holds of the other windows: a key
// missing or kept twice drops one, as their places on the screen go by it.
func fixWindows(s *settings) {
	seen := map[string]bool{"": true}
	s.Windows = slices.DeleteFunc(s.Windows, func(w windowSettings) bool {
		again := seen[w.Key]
		seen[w.Key] = true
		return again
	})
	for i := range s.Windows {
		s.Windows[i].fix()
		s.Windows[i].Deck = s.tabDeck(s.Windows[i].Deck)
	}
}

// tabsOf is set's tabs, the one chart area for settings from before them.
func tabsOf(set settings) []tabSettings {
	if len(set.Tabs) > 0 {
		return set.Tabs
	}
	return []tabSettings{{ID: 1, Layout: set.Layout, Charts: set.Charts,
		Active: set.Active, Sync: set.Sync, Splits: set.Splits[layoutIDOf(set.Layout)], Deck: &set.ActiveDeck}}
}

// captureTab keeps the chart area as the tab shown has it, for the file and
// for coming back to it.
func (a *application) captureTab() {
	if a.chartWindow != a.mainWindow() {
		a.in(a.mainWindow(), a.captureTab)
		return
	}
	i := a.set.Tab
	if i < 0 || i >= len(a.tabs) {
		return
	}
	t := a.tabs[i]
	deck := a.set.ActiveDeck
	t.Layout, t.Active, t.Sync, t.Deck = a.set.Layout, a.active, a.set.Sync, &deck
	t.Splits = slices.Clone(a.set.Splits[a.layoutID()])
	t.Charts = make([]chartSettings, len(a.cells))
	for j, c := range a.cells {
		t.Charts[j] = c.saved()
	}
	t.cells = a.cells
	a.set.Tabs[i] = t.tabSettings
}

// showTab makes tab i the one shown: the layout, the charts, what they sync
// and the watchlist are its own, and its charts, kept while it was away, show
// again.
func (a *application) showTab(i int) {
	if i < 0 || i >= len(a.tabs) || i == a.set.Tab {
		return
	}
	a.captureTab()
	a.showCaptured(i)
}

// stepTab shows the tab by places along the strip, around from its end to its
// start: -1 for the one before.
func (a *application) stepTab(by int) {
	a.showTab((a.set.Tab + by + len(a.tabs)) % len(a.tabs))
}

// showCaptured shows tab i, the one shown kept already.
func (a *application) showCaptured(i int) {
	t := a.tabs[i]
	for _, c := range a.cells {
		c.dispCache = displayBarCache{}
		if len(c.textBox) > 0 {
			c.textBox = make(map[int64]ui.Rect)
		}
		for id, pv := range c.paneViews {
			if !pv.scale.manual {
				delete(c.paneViews, id)
			}
		}
		for id, s := range c.series {
			// Shipped studies replay from bars. Keep strategy orders and custom
			// machines, which may have sampled the wall clock.
			if s.script == nil || !s.script.IsStrategy && !isScriptKey(s.kind) {
				delete(c.series, id)
			}
		}
	}
	a.set.Tab = i
	a.set.Layout, a.set.Sync, a.active = t.Layout, t.Sync, t.Active
	a.setSplitsOf(a.layoutID(), t.Splits)
	a.naming = naming{} // a name being typed was for the list or the tab left
	if t.Deck != nil && *t.Deck != a.set.ActiveDeck {
		a.set.ActiveDeck = *t.Deck
		defer a.watchQuotes()
	}
	a.cells = t.cells
	a.active = min(max(a.active, 0), len(a.cells)-1)
	a.maxed, a.splitHeld = -1, ""
	a.cell = a.activeCell()
	a.keepTabFed(t)
	a.syncReplays()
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

// allCells are the charts of every window and every tab, the tab shown's as
// a.cells has them: what stops, reloads or drops something on every chart reaches the tabs
// not shown too.
func (a *application) allCells() []*cell {
	all := slices.Clone(a.windowCells())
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

// cloneTab puts a copy of the tab shown right after it, and shows it: its
// layout, charts and watchlist, but not the name the user gave it. A key held
// makes one.
func (a *application) cloneTab() {
	if ui.Current().ShortcutRepeated() {
		return
	}
	a.setPopup(&a.tabMenu, false)
	a.captureTab()
	a.insertTab(a.set.Tab+1, a.tabShown())
	a.watchQuotes()
}

// addTab puts a tab with ts at the strip's end, as insertTab does.
func (a *application) addTab(ts tabSettings) int { return a.insertTab(len(a.tabs), ts) }

// insertTab makes a tab with ts the one at i, its charts built to show, and
// shows it. It starts with the watchlist shown now.
func (a *application) insertTab(i int, ts tabSettings) int {
	if len(ts.Charts) == 0 {
		ts.Charts = []chartSettings{{Symbol: a.symbol, Interval: a.interval}}
	}
	deck := a.set.ActiveDeck
	ts.ID, ts.Deck = nextID(0), &deck
	t := &tab{tabSettings: ts}
	for _, cs := range ts.Charts {
		t.cells = append(t.cells, newCell(cloneChart(cs), a.set.Chart))
	}
	a.tabs = slices.Insert(a.tabs, i, t)
	a.set.Tabs = slices.Insert(slices.Clone(a.set.Tabs), i, ts)
	a.opening = true // its charts ask for their bars: nothing new to keep yet
	a.showCaptured(i)
	a.opening = false
	a.save()
	return i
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
	a.dropTab(i)
	a.watchQuotes() // the closed tab's market, no longer followed
}

// dropTab takes tab i, one of several, off the strip, its charts as they are.
func (a *application) dropTab(i int) {
	a.tabs = slices.Delete(a.tabs, i, i+1)
	a.set.Tabs = slices.Delete(slices.Clone(a.set.Tabs), i, i+1)
	switch {
	case i < a.set.Tab: // the one shown moved left
		a.set.Tab--
	case i == a.set.Tab: // the next shows, or the one before the last
		a.set.Tab = -1
		a.showCaptured(min(i, len(a.tabs)-1))
		return
	}
	a.save()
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

// tabAdd copies the tab shown in one step: layout, splits, every chart's
// symbol, interval and indicators, and the strategy bound to the chart. The
// saved strategy settings are global, so they stay as they are; no second
// market pick is needed because every chart already names one. Local behavior
// kept: the saved-layout strategy must be restored immediately with the tab.
func (a *application) tabAdd() {
	a.captureTab()
	a.addTab(a.tabShown())
}

// tabAddAs opens a tab from the saved template w at once: its charts already
// name every market, so there is no second market pick, and its strategy is
// restored alongside them.
func (a *application) tabAddAs(w workspace) {
	a.captureTab()
	a.applyWorkspaceStrategy(w)
	a.addTab(a.tabFrom(w))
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
func (a *application) tabBar(t *ui.Theme, k palette, bar ui.TitleBar) {
	left := float32(tabRound + 2) // room for the first tab's foot to curve
	if bar.Left > 0 {             // past the traffic lights by the room between two of them
		left = bar.Left + 10
	}
	// Left to right in every language, as the window's own buttons.
	ui.Row().Key("tab-bar").Direction(ui.LeftToRight).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(max(bar.Height, tabBarHeight)), mygostyle.NoShrink(true), mygostyle.Padding(0, bar.Right, 0, left), mygostyle.Align(mygostyle.End), mygostyle.Background(k.strip)).Children(func() {
		lit := ui.NewSignal(false) // the tab before is shown or hovered: no line between
		for i := range a.tabs {
			lit = a.tabButton(t, k, i, lit)
		}
		a.tabAddButton(t, k)
		// Left over: the room to drag the window by.
		ui.Box().Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill)).DragWindow()
		if a.hasGoogleAccount() {
			a.accountButton(t, k)
		}
	})
}

// tabSymbol is the market tab i shows: the one its active chart has.
func (a *application) tabSymbol(i int) string {
	if i < 0 || i >= len(a.tabs) {
		return ""
	}
	if i == a.set.Tab && a.active >= 0 && a.active < len(a.cells) {
		return a.activeCell().symbol
	}
	cs := a.tabs[i].Charts
	if len(cs) == 0 {
		return ""
	}
	return cs[min(max(a.tabs[i].Active, 0), len(cs)-1)].Symbol
}

// tabSymbols are the markets the tabs show, the ones hidden and the other
// windows' too: their
// quotes and day's opens are followed, so a tab coming up has its price and
// move at once.
func (a *application) tabSymbols() []string {
	syms := make([]string, 0, len(a.tabs)+len(a.windows)-1)
	for _, w := range a.windows[1:] {
		if sym := w.cells[w.active].symbol; sym != "" {
			syms = append(syms, sym)
		}
	}
	for i := range a.tabs {
		if sym := a.tabSymbol(i); sym != "" {
			syms = append(syms, sym)
		}
	}
	return syms
}

// tabMove is what tab i's market last traded at, as the toolbar's headline
// shows it for the tab shown, and its move since the day began; until that
// open is in, the 24 hours', so the number does not come and go.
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

// tabButton is tab i, as TradingView's: the tab shown is cut out of the strip
// in the toolbar's colour, its foot curving into it; the others sit on the
// strip, a line between two of them. Every tab is as wide, so the price and
// move it shows, cut with … where they run out of room, never change its
// width.
// afterLit says the tab before is shown or hovered; it returns whether this
// one is.
func (a *application) tabButton(t *ui.Theme, k palette, i int, afterLit *ui.Signal[bool]) *ui.Signal[bool] {
	tb := a.tabs[i]
	label := a.tabLabel(i)
	root := tabLayoutOf(tb.Layout).root
	shown := i == a.set.Tab
	width := modelValue(a, func() float32 { return float32(a.set.Chart.tabWidth()) })
	slot := ui.Box().Key(fmt.Sprintf("tab-%d", i)).Style(mygostyle.Width(width.Get), mygostyle.MinWidth(tabMinWidth), mygostyle.Shrink(1), mygostyle.Height(tabHeight), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("显示标签 %s", label)).
		Tooltip(lang.T("点击换品种，拖动调整顺序，中键关闭")).Drag(tabDrag{i})
	slot.OnDrop(func(got tabDrag, _ ui.Point) { a.moveTab(got.i, i) })
	slot.ContextMenu(a.menu(func(m *ui.Menu) {
		m.Item(lang.T("重命名标签…")).ID("tab-rename").OnClick(func() {
			a.naming = naming{what: "tab", old: tb.named(), text: tb.named(), tab: tb}
			a.publishUI()
		})
		m.Item(lang.T("移到新窗口")).ID("tab-window").OnClick(func() { a.post(func() { a.openTabInWindow(i) }) })
		m.Item(lang.T("关闭标签")).ID("tab-close").Disabled(len(a.tabs) < 2).OnClick(func() { a.closeTab(i) })
	}))
	lit := ui.NewSignal(shown)
	slot.Group().OnHover(func(over bool) { lit.Set(shown || over) })
	if shown {
		slot.Style(mygostyle.Background(k.bg), mygostyle.Radius(tabRound, tabRound, 0, 0), mygostyle.ZIndex(1))
	}
	sym := a.tabSymbol(i)

	slot.Children(func() {
		if shown {
			tabFoot(k, true)
			tabFoot(k, false)
		}
		if i > 0 && !shown {
			ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Top((tabHeight-4-16)/2), mygostyle.Width(1), mygostyle.Height(16), mygostyle.Background(k.muted.Alpha(0.35)), mygostyle.Invisible(func() bool { return lit.Get() || afterLit.Get() }))
		}
		if !shown {
			// Clear of the tab shown's foot, where it curves into this one.
			l, r := float32(2), float32(2)
			if i == a.set.Tab+1 {
				l = tabRound
			}
			if i == a.set.Tab-1 {
				r = tabRound
			}
			ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(l), mygostyle.Right(r), mygostyle.Top(0), mygostyle.Bottom(4), mygostyle.Radius(6), mygostyle.GroupHover(mygostyle.Background(k.hover)))
		}
		// The tab's room above the foot the tab shown gives the toolbar: the
		// same for every tab, so the text does not move as it is shown.
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(tabHeight-4), mygostyle.Padding(mygostyle.Pad(0, 4, 0, 12).Logical()), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			if sym == "" {
				layoutIcon(root, t.TextMuted)
			} else {
				a.symIcon(sym, 18)
			}
			a.tabText(t, k, i, sym)
			if len(a.tabs) > 1 {
				legendButton(t, k, fmt.Sprintf("tab-close-%d", i), lang.F("关闭标签 %s", label), closeIcon).OnClick(func() {
					a.closeTab(i)
				})
			}
		})
		a.tabNaming(k, tb)
	})
	slot.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 2 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			a.tabMiddle = i + 1
		case ui.PointerCancel:
			a.tabMiddle = 0
		case ui.PointerRelease:
			held := a.tabMiddle == i+1
			a.tabMiddle = 0
			r := slot.Bounds()
			if held && ev.X >= 0 && ev.Y >= 0 && ev.X < r.W && ev.Y < r.H {
				a.closeTab(i)
			}
		}
	})
	slot.OnClick(func() {
		if shown {
			a.openSymbolForTab(i)
		} else {
			a.showTab(i)
		}
	})
	return lit
}

// tabNaming asks for tb's name under it, the watchlist's bar being out of
// sight where the list is folded away.
func (a *application) tabNaming(k palette, tb *tab) {
	under := ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Top(0), mygostyle.Bottom(0)).PassThrough(true)
	open := modelValue(a, func() bool { return a.naming.tab == tb })
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && a.naming.tab == tb { // a press elsewhere
			a.naming = naming{}
			a.publishUI()
		}
	})
	ui.Popover(under, open, func(panel ui.Element) {
		panel.Style(mygostyle.Width(320))
		a.namingRow(k)
	})
}

// tabFoot is the curve on the left or right of the tab shown's foot, where
// the strip turns into the toolbar under it.
func tabFoot(k palette, left bool) {
	foot := ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Bottom(0), mygostyle.Width(tabRound), mygostyle.Height(tabRound), mygostyle.Background(k.bg))
	corner := [4]float32{0, 0, 0, tabRound} // the strip's, rounded off over the toolbar's
	if left {
		foot.Style(mygostyle.Left(-tabRound))
		corner = [4]float32{0, 0, tabRound, 0}
	} else {
		foot.Style(mygostyle.Right(-tabRound))
	}
	foot.Children(func() {
		ui.Box().Style(mygostyle.Width(tabRound), mygostyle.Height(tabRound), mygostyle.Background(k.strip), mygostyle.Radius(corner[0], corner[1], corner[2], corner[3]))
	})
}

// tabText is what tab i reads: the market's name, then its price and move
// in the move's colour, one line cut with … at the ×. The name the user gave
// the tab goes over it, both smaller to fit.
func (a *application) tabText(t *ui.Theme, k palette, i int, sym string) {
	base, _ := a.names(sym)
	if sym == "" {
		base = a.tabMarket(i)
	}
	type prices struct {
		text string
		tint mygostyle.Color
	}
	quote := modelValue(a, func() prices {
		last, chg, ok, moved := a.tabMove(i)
		if !ok {
			return prices{}
		}
		value := prices{"  " + a.commaPrice(sym, last), t.Text}
		if moved {
			value.text += fmt.Sprintf("  %+.2f%%", chg*100)
			value.tint = k.move(chg)
		}
		return value
	})
	name, weight := a.tabs[i].named(), 600
	if name != "" {
		weight = 500
	}
	spans := func() []ui.Span {
		q := quote.Get()
		return []ui.Span{{Text: base, Style: mygostyle.Of(mygostyle.FontWeight(weight), mygostyle.TextColor(t.Text))},
			{Text: q.text, Style: mygostyle.Of(mygostyle.TextColor(q.tint))}}
	}
	// Cut text takes the pointer for itself; the tab under it must, to drag.
	market := func() ui.Element {
		return ui.Spans(spans).Key(fmt.Sprintf("tab-text-%d", i)).PassThrough(true).Style(mygostyle.MaxLines(1), mygostyle.MinWidth(0))
	}
	if name == "" {
		market().Style(mygostyle.FontSize(13), mygostyle.Grow(1))
		return
	}
	// Each as wide as its text: an Arabic name starts where the market does.
	ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Align(mygostyle.Start)).PassThrough(true).Children(func() {
		ui.Text(name).PassThrough(true).Style(mygostyle.FontSize(12), mygostyle.LineHeight(1.25), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.MaxLines(1))
		market().Style(mygostyle.FontSize(11), mygostyle.LineHeight(1.25))
	})
}

// tabAddButton is the + beside the last tab: it asks what the new tab starts
// as, 全新图表 at once or one of the saved layouts, and the market comes
// after that answer.
func (a *application) tabAddButton(t *ui.Theme, k palette) {
	// Level with the tabs' text, on the room above the tab shown's foot.
	b := ui.ButtonBase().Key("tab-add").Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Margin(mygostyle.Pad(0, 0, 4+(tabHeight-4-28)/2, 6).Logical()), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("新建标签")).Tooltip(lang.T("新建标签"))
	open := a.popup(&a.tabMenu)
	b.Style(popupButtonStyle(k, open.Get))
	b.Children(func() {
		ui.Icon(plusIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(t.TextMuted))
	})
	b.OnClick(func() {
		a.setPopup(&a.tabMenu, !a.tabMenu)
	})
	a.popover(b, open, func(panel ui.Element, m *menuKeys) { a.tabAddMenu(t, k, m) })
}

// tabAddMenu asks what a new tab starts as: a blank chart in the default
// layout, 快速创建 with the tab shown's layout and charts, or the layout and
// charts of one the user saved. The market is asked next, either way.
func (a *application) tabAddMenu(t *ui.Theme, k palette, m *menuKeys) {
	ui.Column().Style(mygostyle.Width(286), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
		a.tabStartItem(t, k, m, "tab-blank", "全新空白图表", "默认空白图表，随后选品种", "", func() {
			a.setPopup(&a.tabMenu, false)
			a.tabAddBlank()
		})
		a.tabStartItem(t, k, m, "tab-quick", "快速创建", "沿用当前标签的布局和图表", a.set.Layout, func() {
			a.setPopup(&a.tabMenu, false)
			a.tabAdd()
		})
		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(6, 0), mygostyle.Background(k.line))
		ui.Text(lang.T("用保存的布局新建")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6, 4, 6))
		if len(a.set.Workspaces) == 0 {
			ui.Text(lang.T("还没有保存的布局")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6, 6, 6), mygostyle.MaxWidth(260))
			return
		}
		for i, w := range a.set.Workspaces {
			root := tabLayoutOf(w.Layout).root
			row := m.row(ui.Row().Key(fmt.Sprintf("tab-ws-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("用布局 %s 新建", w.Name)))
			row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			row.Children(func() {
				layoutIcon(root, t.TextMuted)
				ui.Text(w.Name).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
			})
			row.OnClick(func() {
				a.setPopup(&a.tabMenu, false)
				saved := w
				a.tabAddAs(saved)
			})
		}
	})
}

// tabStartItem is one way a new tab starts, in the strip's + and in the
// layout menu's 新标签页: the layout drawn small, its name and what it brings.
// click does the adding and closes the menu it came from.
func (a *application) tabStartItem(t *ui.Theme, k palette, m *menuKeys, key, label, sub, layout string, click func()) {
	row := m.row(ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(label)))
	row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	row.Children(func() {
		root := tabLayoutOf(layout).root
		layoutIcon(root, t.TextMuted)
		ui.Column().Style(mygostyle.Gap(1), mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
			ui.Text(lang.T(label)).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
			ui.Text(lang.T(sub)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		})
	})
	row.OnClick(func() {
		click()
	})
}

// tabsMenu is the layout menu's tabs, under the sync: 新标签页 asks first how
// the tab starts, as the strip's + does, and the tabs under it switch. With
// the one tab it is all that adds a second, the strip coming with it.
func (a *application) tabsMenu(t *ui.Theme, k palette, m *menuKeys) {
	expanded := ui.NewSignal(a.tabsSub)
	ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(6, 0), mygostyle.Background(k.line))
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 6, 4, 6), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("标签页")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1))
		ui.Button(lang.T("新标签页")).Label(lang.T("点开选空白或沿用当前标签")).OnClick(func() {
			a.tabsSub = !a.tabsSub
			expanded.Set(a.tabsSub)
		})
	})
	ui.Show(expanded, func() {
		ui.Column().Style(mygostyle.Padding(0, 10, 2, 10), mygostyle.Gap(2)).Children(func() {
			a.tabStartItem(t, k, m, "menu-tab-blank", "全新空白图表", "默认空白图表，随后选品种", "", func() {
				a.tabsSub, a.layoutMenu = false, false
				a.tabAddBlank()
			})
			a.tabStartItem(t, k, m, "menu-tab-quick", "快速创建", "沿用当前标签的布局和图表", a.set.Layout, func() {
				a.tabsSub, a.layoutMenu = false, false
				a.tabAdd()
			})
		})
	})
	a.tabsList(t, k, m)
}

// tabsList is the layout menu's line for each tab, the one shown marked.
func (a *application) tabsList(t *ui.Theme, k palette, m *menuKeys) {
	for i := range a.tabs {
		name := a.tabLabel(i)
		chosen := i == a.set.Tab
		row := m.row(ui.Row().Key(fmt.Sprintf("menu-tab-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.Padding(0, 6), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("显示标签 %s", name)))
		switch {
		case chosen:
			row.Style(mygostyle.Background(k.chosen))
		default:
			row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		}
		row.Children(func() {
			root := tabLayoutOf(a.tabs[i].Layout).root
			col := t.TextMuted
			if chosen {
				col = k.accent
			}
			layoutIcon(root, col)
			ui.Text(name).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
		})
		row.OnClick(func() {
			if !chosen {
				a.setPopup(&a.layoutMenu, false)
				a.showTab(i)
			}
		})
	}
}
