package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

// TestTabsFromTheMenu adds a tab from the layout menu: the strip on the
// window's top takes it, read by the market it shows, not by a number.
func TestTabsFromTheMenu(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if len(a.tabs) != 1 {
		t.Fatalf("a fresh chart area has %d tabs, want 1", len(a.tabs))
	}
	if r, ok := tt.Find("新建标签"); !ok || r.Y+r.H > tabBarHeight {
		t.Fatalf("the strip's + is not at the window's top: %+v", r)
	}
	click(t, tt, "选择布局")
	click(t, tt, "新标签页")
	if len(a.tabs) != 2 || a.set.Tab != 1 {
		t.Fatalf("after 新建标签: %d tabs, showing %d", len(a.tabs), a.set.Tab)
	}
	// The new tab asks for its market: what it shows is picked in the search.
	if !a.symSearch || a.symTab != 1 {
		t.Fatalf("the new tab: search %v, for tab %d", a.symSearch, a.symTab)
	}
	a.choose("ETHUSDT")
	tt.Frame()
	tt.Frame()
	if a.symbol != "ETHUSDT" || a.tabs[1].cells[0].symbol != "ETHUSDT" {
		t.Fatalf("the market picked: %s, the tab's %s", a.symbol, a.tabs[1].cells[0].symbol)
	}
	if !tt.HasText("BTC") || !tt.HasText("ETH") {
		t.Fatal("the strip does not show both markets")
	}
	if r, ok := tt.Find("关闭标签 ETH"); !ok || r.Y+r.H > tabBarHeight {
		t.Fatalf("the strip's × is not at the window's top: %+v", r)
	}
	shot(t, tt, "tabs")
}

// TestTabStripClicks shows another tab from the strip and closes it there:
// the × closes the tab, not the one beside it.
func TestTabStripClicks(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.setLayout("2h")
	a.newTab()
	a.setLayout("4")
	a.on(a.activeCell(), func() { a.open("ETHUSDT", "1h") })
	tt.Frame()
	tt.Frame()
	click(t, tt, "显示标签 BTC")
	if a.set.Tab != 0 || a.set.Layout != "2h" {
		t.Fatalf("clicking the first tab: showing %d in %q", a.set.Tab, a.set.Layout)
	}
	click(t, tt, "显示标签 ETH")
	if a.set.Tab != 1 || a.set.Layout != "4" {
		t.Fatalf("clicking the second tab: showing %d in %q", a.set.Tab, a.set.Layout)
	}
	click(t, tt, "关闭标签 ETH")
	if len(a.tabs) != 1 || a.set.Tab != 0 || a.set.Layout != "2h" {
		t.Fatalf("after the ×: %d tabs, showing %d in %q", len(a.tabs), a.set.Tab, a.set.Layout)
	}
}

// TestTabsShareFeeds keeps the tab not shown fed: its chart is on the same
// market and bars as the one shown, so the one feed brings both.
func TestTabsShareFeeds(t *testing.T) {
	a := testApp()
	a.newTab()
	a.showTab(0)
	shown := a.activeCell()
	hidden := a.tabs[1].cells[0]
	if hidden == shown || len(hidden.bars) == 0 {
		t.Fatalf("the tab not shown: chart %v, %d bars", hidden == shown, len(hidden.bars))
	}
	f := a.feeds[a.feedKey("BTCUSDT", "1h")]
	if f == nil || !slices.Contains(f.cells, hidden) {
		t.Fatalf("the feed of BTCUSDT 1h feeds %d charts, the tab not shown not among them", len(f.cells))
	}
	n := len(hidden.bars)
	last := hidden.bars[n-1].T
	a.each(f, func() {
		a.addBars([]market.Bar{{T: last + 3_600_000, O: 1, H: 1, L: 1, C: 1, V: 1}})
	})
	if len(hidden.bars) != n+1 {
		t.Fatalf("a bar came: the tab not shown has %d bars, want %d", len(hidden.bars), n+1)
	}
}

// TestTabsKeepTheirOwnCharts switches between two tabs: each keeps its
// layout and the chart the toolbar acts on, and the charts it does not
// show keep the bars they had.
func TestTabsKeepTheirOwnCharts(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.setLayout("2h")
	first := a.activeCell()
	a.newTab()
	if len(a.tabs) != 2 || a.set.Tab != 1 {
		t.Fatalf("after newTab: %d tabs, showing %d", len(a.tabs), a.set.Tab)
	}
	second := a.activeCell()
	// A new tab comes with the layout of the one shown, its charts its own.
	if first == second || a.set.Layout != "2h" || a.symbol != "BTCUSDT" || len(a.cells) != 2 {
		t.Fatalf("the new tab: layout %q, %s, %d charts, same chart %v", a.set.Layout, a.symbol, len(a.cells), first == second)
	}
	if a.tabs[0].cells[0] == a.tabs[1].cells[0] {
		t.Fatal("the new tab shares the charts of the one shown")
	}
	a.setLayout("4") // the second tab shows four charts
	a.on(a.activeCell(), func() { a.open("ETHUSDT", "4h") })
	if a.symbol != "ETHUSDT" || a.set.Layout != "4" {
		t.Fatalf("the second tab: %s in %q", a.symbol, a.set.Layout)
	}

	a.showTab(0)
	if a.set.Layout != "2h" || a.symbol != "BTCUSDT" || a.activeCell() != first {
		t.Fatalf("back on the first tab: %q, %s, chart %v", a.set.Layout, a.symbol, a.activeCell() == first)
	}
	if n := len(a.bars); n != 600 {
		t.Fatalf("the first tab's chart has %d bars, want the 600 it had", n)
	}

	a.showTab(1)
	if a.set.Layout != "4" || a.symbol != "ETHUSDT" || a.activeCell() != second {
		t.Fatalf("back on the second tab: %q, %s, chart %v", a.set.Layout, a.symbol, a.activeCell() == second)
	}
	tt.Frame()

	a.closeTab(1)
	if len(a.tabs) != 1 || a.set.Tab != 0 || a.activeCell() != first || a.set.Layout != "2h" {
		t.Fatalf("after closing the second: %d tabs, showing %d, %q", len(a.tabs), a.set.Tab, a.set.Layout)
	}
	tt.Frame()
	if tt.HasText(lang.T("关闭标签 BTC")) || tt.HasText(lang.T("关闭标签 ETH")) {
		t.Fatal("a tab with the one tab left shows its ×")
	}
}

// TestTabsComeBack loads the settings with two tabs: both are there, the
// one shown was the second, and its name and charts kept.
func TestTabsComeBack(t *testing.T) {
	a := testApp()
	file := filepath.Join(t.TempDir(), "settings.json")
	a.file = file
	a.setLayout("2h")
	a.newTab()
	a.setLayout("4") // the second tab shows four charts
	a.on(a.activeCell(), func() { a.open("ETHUSDT", "4h") })
	a.save()

	set := loadSettings(file)
	if len(set.Tabs) != 2 || set.Tab != 1 {
		t.Fatalf("the file has %d tabs, showing %d", len(set.Tabs), set.Tab)
	}
	if set.Tabs[1].Charts[0].Symbol != "ETHUSDT" || set.Tabs[0].Layout != "2h" {
		t.Fatalf("the tabs saved: %+v", set.Tabs)
	}
	b := newApplication(set, "", market.Binance{}, func(f func()) { f() })
	if len(b.tabs) != 2 || b.set.Tab != 1 || b.symbol != "ETHUSDT" || b.set.Layout != "4" {
		t.Fatalf("back from the file: %d tabs, showing %d, %s in %q", len(b.tabs), b.set.Tab, b.symbol, b.set.Layout)
	}
	if b.tabs[0].cells[0].bars != nil {
		t.Fatal("a tab not shown keeps bars before it asked for them")
	}
}

// TestTabsFromBeforeThem reads a file from before the tabs: its charts are
// the one tab.
func TestTabsFromBeforeThem(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	old := `{"Layout":"2h","Charts":[{"Symbol":"ETHUSDT","Interval":"4h"},{"Symbol":"SOLUSDT","Interval":"1h"}],"Active":1}`
	if err := os.WriteFile(file, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loadSettings(file)
	if len(set.Tabs) != 1 || set.Tab != 0 || set.Tabs[0].Layout != "2h" || len(set.Tabs[0].Charts) != 2 {
		t.Fatalf("the old file reads as %+v", set.Tabs)
	}
	if set.Tabs[0].Active != 1 || set.Layout != "2h" || len(set.Charts) != 2 {
		t.Fatalf("the one tab holds %+v, the chart area %q with %d charts", set.Tabs[0], set.Layout, len(set.Charts))
	}
}

// TestTabsEnglish names the tabs in English too.
func TestTabsEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	tt := newTester(a, true)
	a.newTab()
	tt.Frame()
	tt.Frame()
	for _, s := range tt.Texts() {
		if han(s) {
			t.Fatalf("the tabs show %q in English", s)
		}
	}
}

// TestTabClickAsksForItsMarket: a click on the tab shown asks for the market
// it shows, and the pick is that tab's, not the chart's; a click on a tab not
// shown only shows it.
func TestTabClickAsksForItsMarket(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.tabAdd()
	a.choose("ETHUSDT")
	tt.Frame()
	tt.Frame()
	click(t, tt, "显示标签 ETH")
	if !a.symSearch || a.symTab != 1 {
		t.Fatalf("a click on the tab shown: search %v, for tab %d", a.symSearch, a.symTab)
	}
	a.choose("SOLUSDT")
	tt.Frame()
	if a.set.Tab != 1 || a.symbol != "SOLUSDT" || a.tabs[1].cells[0].symbol != "SOLUSDT" {
		t.Fatalf("the market picked: tab %d, %s, its chart %s", a.set.Tab, a.symbol, a.tabs[1].cells[0].symbol)
	}
	if a.tabs[0].cells[0].symbol != "BTCUSDT" {
		t.Fatalf("the other tab took it too: %s", a.tabs[0].cells[0].symbol)
	}
	tt.Frame()
	tt.Frame()
	click(t, tt, "显示标签 BTC")
	if a.symSearch || a.set.Tab != 0 || a.symbol != "BTCUSDT" {
		t.Fatalf("a click on a tab not shown: search %v, tab %d, %s", a.symSearch, a.set.Tab, a.symbol)
	}
	if a.tabs[1].cells[0].symbol != "SOLUSDT" {
		t.Fatal("showing the other tab changed it")
	}
}

// TestTabsFollowTheirMarkets: the markets the tabs show are quoted whatever
// tab is shown, so a tab not shown keeps its price and move, not the ones it
// had when it was left.
func TestTabsFollowTheirMarkets(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.tabAdd()
	a.choose("ETHUSDT")
	a.tabAdd()
	a.choose("SOLUSDT")
	a.showTab(0)
	if !slices.Contains(a.quotedSymbols(), "ETHUSDT") || !slices.Contains(a.quotedSymbols(), "SOLUSDT") {
		t.Fatalf("the tabs' markets are not followed: %v", a.quotedSymbols())
	}
	// What the stream brings in while the first tab shows reaches the others.
	day := a.dayStart(time.Now())
	a.dayOpens["ETHUSDT"] = dayOpen{day: day, price: 2}
	a.dayOpens["SOLUSDT"] = dayOpen{day: day, price: 2}
	a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Open: 2, Last: 3}
	a.quotes["SOLUSDT"] = market.Ticker{Symbol: "SOLUSDT", Open: 2, Last: 4}
	tt.Frame()
	tt.Frame()
	last, chg, ok, _ := a.tabMove(1)
	if !ok || last != 3 || chg <= 0 {
		t.Fatalf("the tab not shown: %v %v %v, want 3 and a rise", last, chg, ok)
	}
	if !tt.HasText("3.0000") || !tt.HasText("4.0000") {
		t.Fatal("the strip keeps the prices the tabs were left at")
	}
	// Closing one stops following its market.
	a.closeTab(2)
	if slices.Contains(a.quotedSymbols(), "SOLUSDT") && !slices.Contains(a.watchedSymbols(), "SOLUSDT") {
		t.Fatalf("the closed tab's market is still followed: %v", a.quotedSymbols())
	}
}

// TestTabsBehindKeepTheFeed: a tab not shown keeps its charts' feeds and the
// bars they bring, so coming back to it shows the bars that came meanwhile,
// not the ones it was left at.
func TestTabsBehindKeepTheFeed(t *testing.T) {
	a := testApp()
	a.tabAdd()
	a.choose("ETHUSDT")
	behind := a.tabs[1].cells[0]
	// The bars its first page brought, as the feed's answer leaves them.
	behind.bars, behind.loading = fakeBars(300, 3_600_000), false
	a.showTab(0)
	if behind.share == nil {
		t.Fatal("the tab not shown let its chart's feed go")
	}
	// What the feed's stream does with each bar, on every cell it feeds.
	f := behind.share
	n := len(behind.bars)
	bar := market.Bar{T: behind.bars[n-1].T + 3_600_000, O: 5, H: 6, L: 4, C: 5.5, V: 9}
	a.each(f, func() { a.addBars([]market.Bar{bar}) })
	if got := len(behind.bars); got != n+1 {
		t.Fatalf("the tab not shown has %d bars, want %d", got, n+1)
	}
	if last := behind.bars[n]; last.C != 5.5 {
		t.Fatalf("the bar the feed brought is not the tab's: %+v", last)
	}
	// Coming back is showing them, not loading them again.
	a.showTab(1)
	if a.cell != behind || len(a.bars) != n+1 {
		t.Fatalf("coming back: %d bars shown, want %d", len(a.bars), n+1)
	}
	if behind.loading {
		t.Fatal("coming back reloads the chart")
	}
}

// TestNewTabKeepsTheLayout: 快速创建 comes with the layout and the charts of
// the tab shown, its charts its own, so a new chart is one click.
func TestNewTabKeepsTheLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	first := a.activeCell()
	a.newTab()
	if a.set.Layout != "2h" || len(a.cells) != 2 {
		t.Fatalf("快速创建: layout %q, %d charts", a.set.Layout, len(a.cells))
	}
	if second := a.activeCell(); second == first || len(a.tabs[1].cells) != 2 || a.tabs[1].cells[1] == a.tabs[0].cells[1] {
		t.Fatalf("the new tab: %d charts, chart %v", len(a.tabs[1].cells), second == first)
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("the new tab's second chart: %s %s", c.symbol, c.interval)
	}
}

// TestNewTabFromASavedLayout: a tab added from a saved layout comes with it,
// its charts and their markets, and the tab shown keeps its own.
func TestNewTabFromASavedLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.saveWorkspace("我的布局 1")
	a.newTabAs(a.set.Workspaces[0])
	if a.set.Layout != "2h" || len(a.cells) != 2 {
		t.Fatalf("用保存的布局: layout %q, %d charts", a.set.Layout, len(a.cells))
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("the saved chart: %s %s", c.symbol, c.interval)
	}
	if len(a.tabs) != 2 || a.tabs[0].cells[1] == a.tabs[1].cells[1] {
		t.Fatalf("the saved charts are shared with the tab shown: %d tabs", len(a.tabs))
	}
}

// TestTabAddFromSavedLayout: the + lists the saved layouts, and one of them
// starts the tab in its layout, with the charts it kept.
func TestTabAddFromSavedLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.saveWorkspace("我的布局 1")
	a.setLayout("")
	a.on(a.activeCell(), func() { a.open("BTCUSDT", "1h") })
	tt := newTester(a, true)
	click(t, tt, "新建标签")
	click(t, tt, "用布局 我的布局 1 新建")
	if len(a.tabs) != 2 || a.set.Tab != 1 || a.set.Layout != "2h" || len(a.cells) != 2 {
		t.Fatalf("用保存的布局: %d tabs, showing %d, layout %q, %d charts",
			len(a.tabs), a.set.Tab, a.set.Layout, len(a.cells))
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("the saved chart: %s %s", c.symbol, c.interval)
	}
	if !a.symSearch || a.symTab != 1 {
		t.Fatalf("the new tab: search %v, for tab %d", a.symSearch, a.symTab)
	}
}

// TestNewBlankTab: 全新空白图表 is one chart in the default layout with no
// market, no indicators and nothing drawn, and the tab shown keeps its own.
func TestNewBlankTab(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.addIndicator(&indKinds[0])
	a.newBlankTab()
	if a.set.Tab != 1 || len(a.tabs) != 2 {
		t.Fatalf("the blank tab: showing %d of %d", a.set.Tab, len(a.tabs))
	}
	if a.set.Layout != "" || len(a.cells) != 1 || a.symbol != "" {
		t.Fatalf("the blank tab: layout %q, %d charts, %q", a.set.Layout, len(a.cells), a.symbol)
	}
	if n := len(a.activeCell().indicators); n != 0 {
		t.Fatalf("the blank chart has %d indicators, want none", n)
	}
	if len(a.bars) != 0 {
		t.Fatalf("the blank chart shows %d bars", len(a.bars))
	}
	a.showTab(0)
	if a.set.Layout != "2h" || len(a.cells) != 2 || a.symbol != "BTCUSDT" {
		t.Fatalf("back on the first tab: layout %q, %d charts, %q", a.set.Layout, len(a.cells), a.symbol)
	}
}

// TestTabAddBlank: the + asks what the new tab starts as, and 全新空白图表
// leaves it empty, the market asked next to fill it.
func TestTabAddBlank(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	click(t, tt, "新建标签")
	click(t, tt, "全新空白图表")
	if len(a.tabs) != 2 || a.set.Layout != "" || len(a.cells) != 1 || a.symbol != "" {
		t.Fatalf("全新空白图表: %d tabs, layout %q, %d charts, %q",
			len(a.tabs), a.set.Layout, len(a.cells), a.symbol)
	}
	if !a.symSearch || a.symTab != 1 {
		t.Fatalf("the blank tab: search %v, for tab %d", a.symSearch, a.symTab)
	}
	tt.Frame() // a blank chart draws: no bars, no market, nothing to ask for
	// The market picked goes on the blank chart, which then has its bars.
	a.choose("SOLUSDT")
	if a.symbol != "SOLUSDT" || len(a.cells) != 1 {
		t.Fatalf("the market picked: %q, %d charts", a.symbol, len(a.cells))
	}
}

// TestTabAddAsksFirst: the strip's + asks what the new tab starts as, and
// the market is asked after that answer.
func TestTabAddAsksFirst(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.setLayout("2h")
	tt.Frame()
	tt.Frame()
	click(t, tt, "新建标签")
	if !a.tabMenu || len(a.tabs) != 1 {
		t.Fatalf("the +: menu %v, %d tabs, want the answer before the tab", a.tabMenu, len(a.tabs))
	}
	shot(t, tt, "tab-add-menu")
	click(t, tt, "快速创建")
	if len(a.tabs) != 2 || a.set.Layout != "2h" || len(a.cells) != 2 || a.tabMenu {
		t.Fatalf("快速创建: %d tabs, layout %q, %d charts, menu %v",
			len(a.tabs), a.set.Layout, len(a.cells), a.tabMenu)
	}
	if !a.symSearch || a.symTab != 1 {
		t.Fatalf("the new tab: search %v, for tab %d", a.symSearch, a.symTab)
	}
}

// TestTabStripShowsTheMove: the tab shows the move of its market beside the
// price, as the headline below does, from the same day's open.
func TestTabStripShowsTheMove(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	day := a.dayStart(time.Now())
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Open: 78000, Last: 79853}
	a.dayOpens["BTCUSDT"] = dayOpen{day: day, price: 78000}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("+2.38%") {
		t.Fatalf("the tab shows %q", tt.Texts())
	}
	shot(t, tt, "tab-move")
}

// TestTabStripKeepsItsMove: with the day's open not in yet, the tab shows the
// 24 hours' move, so the number beside the price does not come and go.
func TestTabStripKeepsItsMove(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Open: 78000, Last: 79853}
	delete(a.dayOpens, "BTCUSDT")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("+2.38%") {
		t.Fatalf("the tab shows %q", tt.Texts())
	}
}

// TestTabsBundleStopsTheirFeeds: a bundle taken in is the one chart area, so
// the tabs not shown stop their feeds with the rest, not left streaming.
func TestTabsBundleStopsTheirFeeds(t *testing.T) {
	a := testApp()
	a.tabAdd()
	a.choose("ETHUSDT")
	a.showTab(0)
	if a.tabs[1].cells[0].share == nil {
		t.Fatal("the tab not shown has no feed to stop")
	}
	if err := a.takeBundle(configBundle{}, defaultSettings()); err != nil {
		t.Fatal(err)
	}
	if f := a.feeds[a.feedKey("ETHUSDT", "1h")]; f != nil {
		t.Fatalf("the dropped tab's feed still feeds %d charts", len(f.cells))
	}
}

// TestTabsTakeTheTitleBar: the strip of tabs is the title bar, the window's
// buttons at its end, so the toolbar under it reaches the window's edge.
func TestTabsTakeTheTitleBar(t *testing.T) {
	tt := newTester(testApp(), true)
	if r, ok := tt.Find("图表设置"); !ok || r.X+r.W <= 1320-138 || r.Y < tabBarHeight {
		t.Fatalf("the toolbar's settings button is at %+v, kept clear of the window's buttons", r)
	}
}
