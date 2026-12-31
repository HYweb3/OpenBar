package main

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestHiddenTabRebuildsDerivedSeries(t *testing.T) {
	a := testApp()
	a.set.Chart.Type = "heikin"
	k, _ := kindOf("kc")
	a.addIndicator(k)
	tt := newTester(a, true)
	c := a.cell
	ind := &c.indicators[len(c.indicators)-1]
	last := len(c.bars) - 1
	want := a.seriesFor(ind).at(1, last)
	if math.IsNaN(want) || len(c.dispCache.bars) == 0 || c.series[ind.ID].vm == nil {
		t.Fatal("chart did not compute the requested overlays")
	}
	quickTab(a)
	tt.Frame()
	if len(c.dispCache.bars) != 0 || c.series[ind.ID] != nil {
		t.Fatal("hidden chart retained derived arrays")
	}
	a.showTab(0)
	tt.Frame()
	if got := a.seriesFor(ind).at(1, last); got != want {
		t.Fatalf("restored band %v, want %v", got, want)
	}
}

func TestCloseTabStopsDerivativeWorkers(t *testing.T) {
	a := testApp()
	quickTab(a)
	a.open("BTCUSDT.P", "1h")
	a.bars = fakeBars(10, 3_600_000)
	a.indicators = []indicator{{Kind: "liqmap"}}
	a.derivsOf = func(string) (derivSource, bool) { return market.Perp{HTTP: offlineHTTP}, true }
	a.postModel = func(func()) {}
	var workers []chan struct{}
	spawn := a.spawn
	a.spawn = func(fn func()) {
		done := make(chan struct{})
		workers = append(workers, done)
		go func() { defer close(done); fn() }()
	}
	(liqMapKind{}).rev(a)
	a.derivsFor()
	a.spawn = spawn
	c := a.cell
	if c.lmap == nil || c.deriv == nil || len(workers) == 0 {
		t.Fatal("derivative feeds did not start")
	}
	t.Cleanup(c.lmap.stop)
	t.Cleanup(c.deriv.stop)
	a.showTab(0)
	a.closeTab(1)
	if c.lmap != nil || c.deriv != nil {
		t.Fatal("closed tab retained derivative subscriptions")
	}
	for _, done := range workers {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("closed tab still has a derivative worker")
		}
	}
}

// TestTabsFromTheMenu adds a tab from the layout menu: the strip on the
// window's top takes it, read by the market it shows, not by a number. The tab
// comes once its market is picked.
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
	click(t, tt, "快速创建")
	if len(a.tabs) != 2 || a.set.Tab != 1 || a.symSearch || a.pendTab != nil {
		t.Fatalf("快速创建 did not copy at once: %d tabs, showing %d, search %v, pending %v",
			len(a.tabs), a.set.Tab, a.symSearch, a.pendTab != nil)
	}
	tt.Frame()
	tt.Frame()
	if a.symbol != "BTCUSDT" || a.tabs[1].cells[0].symbol != "BTCUSDT" {
		t.Fatalf("the copied market: %s, the tab's %s", a.symbol, a.tabs[1].cells[0].symbol)
	}
	if !tt.HasText("BTC") || !tt.HasText("ETH") {
		t.Fatal("the strip does not show both markets")
	}
	if r, ok := tt.Find("关闭标签 BTC"); !ok || r.Y+r.H > tabBarHeight {
		t.Fatalf("the strip's × is not at the window's top: %+v", r)
	}
	shot(t, tt, "tabs")
}

// TestTabsBlankFromTheMenu: the layout menu's 新标签页 asks how the tab starts,
// as the strip's + does, and 全新空白图表 leaves it blank, the market picked
// after, the tab made then.
func TestTabsBlankFromTheMenu(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	click(t, tt, "选择布局")
	click(t, tt, "新标签页")
	shot(t, tt, "layout-menu-tabs")
	click(t, tt, "全新空白图表")
	if len(a.tabs) != 1 || !a.symSearch || a.pendTab == nil {
		t.Fatalf("全新空白图表 before a pick: %d tabs, search %v, pending %v",
			len(a.tabs), a.symSearch, a.pendTab != nil)
	}
	if a.layoutMenu {
		t.Fatal("the layout menu stayed open")
	}
	a.choose("SOLUSDT")
	if len(a.tabs) != 2 || a.set.Tab != 1 || a.set.Layout != "" || len(a.cells) != 1 || a.symbol != "SOLUSDT" {
		t.Fatalf("全新空白图表 from the layout menu: %d tabs, showing %d, layout %q, %d charts, %q",
			len(a.tabs), a.set.Tab, a.set.Layout, len(a.cells), a.symbol)
	}
}

// TestTabStripClicks shows another tab from the strip and closes it there:
// the × closes the tab, not the one beside it.
func TestTabStripClicks(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.setLayout("2h")
	quickTab(a)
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

// TestTabStripAsABrowsers (#55): the middle button closes a tab let go over
// it, not when it is dragged off first; ⌘/Ctrl and 1 to 8 show that tab, 9
// the last.
func TestTabStripAsABrowsers(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	for _, sym := range []string{"ETHUSDT", "SOLUSDT", "BNBUSDT"} {
		quickTab(a)
		a.on(a.activeCell(), func() { a.open(sym, "1h") })
	}
	tt.Frame()
	tt.Frame()
	for _, k := range []struct {
		key  ui.Key
		want int
	}{{ui.Key2, 1}, {ui.Key1, 0}, {ui.Key9, 3}, {ui.Key8, 3}} {
		tt.Key(ui.Cmd, k.key)
		tt.Frame()
		if a.set.Tab != k.want {
			t.Fatalf("⌘%c shows tab %d, want %d", '1'+rune(k.key-ui.Key1), a.set.Tab, k.want)
		}
		if a.ivq.open {
			t.Fatal("⌘ and a digit opened the bar size box too")
		}
	}
	middle := func(label string, dx float32) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q", label)
		}
		x, y := center(r)
		tt.MoveTo(testPoint(x, y))
		tt.Frame()
		tt.PressButton(testPoint(x, y), 2, 1)
		tt.Frame()
		tt.MoveTo(testPoint(x+dx, y+40))
		tt.Frame()
		tt.ReleaseButton(testPoint(x+dx, y+40), 2)
		tt.Frame()
		tt.Frame()
	}
	middle("显示标签 SOL", 0) // let go off the tab: it stays
	if len(a.tabs) != 4 {
		t.Fatalf("a middle press let go elsewhere closed a tab: %d left", len(a.tabs))
	}
	r, _ := tt.Find("显示标签 SOL")
	x, y := center(r)
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	tt.PressButton(testPoint(x, y), 2, 1)
	tt.Frame()
	tt.ReleaseButton(testPoint(x, y), 2)
	tt.Frame()
	tt.Frame()
	if len(a.tabs) != 3 || a.tabSymbol(2) != "BNBUSDT" || a.set.Tab != 2 {
		t.Fatalf("after a middle click on SOL: %d tabs, the third %s, showing %d", len(a.tabs), a.tabSymbol(2), a.set.Tab)
	}
}

// TestTabDragReorders drags a tab onto another in the strip: it takes that
// tab's place, the tab shown stays shown, a click still shows a tab, and the
// order is the one the file keeps.
func TestTabDragReorders(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	for _, sym := range []string{"ETHUSDT", "SOLUSDT"} {
		quickTab(a)
		a.on(a.activeCell(), func() { a.open(sym, "1h") })
	}
	tt.Frame()
	tt.Frame()
	order := func() (out []string) {
		for i := range a.tabs {
			out = append(out, a.tabSymbol(i))
		}
		return out
	}
	drag := func(from, onto string) {
		t.Helper()
		f, ok1 := tt.Find("显示标签 " + from)
		o, ok2 := tt.Find("显示标签 " + onto)
		if !ok1 || !ok2 {
			t.Fatalf("the strip has no tab %s or %s", from, onto)
		}
		tt.Press(testPoint(f.X+f.W/2, f.Y+f.H/2), 0)
		for s := float32(0); s <= 1; s += 0.25 {
			tt.MoveTo(testPoint(f.X+f.W/2+(o.X-f.X)*s, f.Y+f.H/2))
		}
		tt.Frame()
		shot(t, tt, "tab-drag-over")
		// No bar marks where the tab lands: the strip keeps its own colours.
		img, strip := tt.Image(), image.Rect(0, 0, 1320, tabBarHeight)
		for y := strip.Min.Y; y < strip.Max.Y; y++ {
			for x := strip.Min.X; x < strip.Max.X; x++ {
				if near8(img.RGBAAt(x, y), paletteFor(true).accent, 12) {
					t.Fatalf("dragging %s onto %s marks the strip at %d,%d", from, onto, x, y)
				}
			}
		}
		tt.Release(testPoint(o.X+o.W/2, o.Y+o.H/2))
		tt.Frame()
		tt.Frame()
	}

	drag("BTC", "SOL")
	if want := []string{"ETHUSDT", "SOLUSDT", "BTCUSDT"}; !slices.Equal(order(), want) {
		t.Fatalf("BTC dragged onto SOL: %v, want %v", order(), want)
	}
	if a.set.Tab != 1 || a.symbol != "SOLUSDT" {
		t.Fatalf("the tab shown moved off SOL: showing %d, %s", a.set.Tab, a.symbol)
	}
	drag("BTC", "ETH")
	if want := []string{"BTCUSDT", "ETHUSDT", "SOLUSDT"}; !slices.Equal(order(), want) || a.set.Tab != 2 {
		t.Fatalf("BTC dragged back onto ETH: %v showing %d, want %v showing 2", order(), a.set.Tab, want)
	}
	click(t, tt, "显示标签 ETH")
	if a.set.Tab != 1 || a.symbol != "ETHUSDT" {
		t.Fatalf("a click after the drags shows %d, %s", a.set.Tab, a.symbol)
	}

	drag("SOL", "BTC")
	set := loadSettings(a.file)
	b := newApplication(set, "", market.Binance{}, func(f func()) { f() })
	var back []string
	for i := range b.tabs {
		back = append(back, b.tabSymbol(i))
	}
	if want := []string{"SOLUSDT", "BTCUSDT", "ETHUSDT"}; !slices.Equal(back, want) || b.set.Tab != 2 {
		t.Fatalf("back from the file: %v showing %d, want %v showing 2", back, b.set.Tab, want)
	}
}

// TestTabsShareFeeds keeps the tab not shown fed: its chart is on the same
// market and bars as the one shown, so the one feed brings both.
func TestTabsShareFeeds(t *testing.T) {
	a := testApp()
	quickTab(a)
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
	quickTab(a)
	if len(a.tabs) != 2 || a.set.Tab != 1 {
		t.Fatalf("after 快速创建: %d tabs, showing %d", len(a.tabs), a.set.Tab)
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
	quickTab(a)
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
	quickTab(a)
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
	a.post(func() { a.quotes["SOLUSDT"] = market.Ticker{Symbol: "SOLUSDT", Open: 2, Last: 4} })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("3.0000") || !tt.HasText("4.0000") {
		t.Fatalf("the strip keeps the prices the tabs were left at: %q", tt.Texts())
	}
	// Every tab is as wide, so one keeps its width as its price ticks.
	before, _ := tt.Find("显示标签 ETH")
	a.post(func() { a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Open: 2, Last: 12345.678} })
	tt.Frame()
	if want := a.commaPrice("ETHUSDT", 12345.678); !tt.HasText(want) {
		t.Fatalf("the strip did not show the new price %q: %q", want, tt.Texts())
	}
	if after, _ := tt.Find("显示标签 ETH"); after.W != before.W {
		t.Fatalf("the tab went from %v wide to %v as its price moved", before.W, after.W)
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

// quickTab adds a tab as 快速创建 does, copying the tab shown at once.
func quickTab(a *application) {
	a.tabAdd()
	a.choose(a.symbol)
}

// TestNewTabKeepsTheLayout: 快速创建 comes with the layout and the charts of
// the tab shown, its charts its own, so a new chart is one click.
func TestNewTabKeepsTheLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	first := a.activeCell()
	quickTab(a)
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
	a.tabAddAs(a.set.Workspaces[0])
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

// TestTabAddFromSavedLayout: the + lists the saved templates, and picking one
// opens its charts at once, with no second market pick.
func TestTabAddFromSavedLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.saveWorkspace("我的布局 1")
	a.setLayout("")
	a.on(a.activeCell(), func() { a.open("BTCUSDT", "1h") })
	tt := newTester(a, true)
	click(t, tt, "新建标签")
	click(t, tt, "用布局 我的布局 1 新建")
	if len(a.tabs) != 2 || a.symSearch || a.pendTab != nil {
		t.Fatalf("用保存的布局 did not open at once: %d tabs, search %v, pending %v",
			len(a.tabs), a.symSearch, a.pendTab != nil)
	}
	if len(a.tabs) != 2 || a.set.Tab != 1 || a.set.Layout != "2h" || len(a.cells) != 2 {
		t.Fatalf("用保存的布局: %d tabs, showing %d, layout %q, %d charts",
			len(a.tabs), a.set.Tab, a.set.Layout, len(a.cells))
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("the saved chart: %s %s", c.symbol, c.interval)
	}
	if a.symSearch {
		t.Fatal("the search stays open after the pick")
	}
}

// TestTabsSavedFromTheMenu: each saved template in the layout menu carries a
// + that opens its tab at once, with the markets the template already keeps.
func TestTabsSavedFromTheMenu(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.saveWorkspace("我的布局 1")
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	click(t, tt, "选择布局")
	shot(t, tt, "layout-menu-saved")
	// The + and the × sit together at the row's end, however long its name.
	row, okRow := tt.Find("打开布局 我的布局 1")
	plus, okPlus := tt.Find("用布局 我的布局 1 新建")
	del, okDel := tt.Find("删除布局 我的布局 1")
	if !okRow || !okPlus || !okDel {
		t.Fatalf("the row's + and × are not shown: %v %v %v", okRow, okPlus, okDel)
	}
	if gap := row.X + row.W - (del.X + del.W); gap < 4 || gap > 12 {
		t.Fatalf("the × sits %v from the row's end", gap)
	}
	if gap := del.X - (plus.X + plus.W); gap < 4 || gap > 12 {
		t.Fatalf("the + and the × are %v apart", gap)
	}
	click(t, tt, "用布局 我的布局 1 新建")
	if len(a.tabs) != 2 || a.symSearch || a.pendTab != nil {
		t.Fatalf("+ on a saved template: %d tabs, search %v, pending %v",
			len(a.tabs), a.symSearch, a.pendTab != nil)
	}
	if a.layoutMenu {
		t.Fatal("the layout menu stayed open")
	}
	if len(a.tabs) != 2 || a.set.Tab != 1 || a.set.Layout != "2h" || len(a.cells) != 2 {
		t.Fatalf("+ on a saved layout: %d tabs, showing %d, layout %q, %d charts",
			len(a.tabs), a.set.Tab, a.set.Layout, len(a.cells))
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("the saved chart: %s %s", c.symbol, c.interval)
	}
	if len(a.tabs[1].cells) == 0 || a.tabs[0].cells[0] == a.tabs[1].cells[0] {
		t.Fatal("the saved charts are shared with the tab shown")
	}
}

// TestTabAddBlank: the + asks what the new tab starts as, and 全新空白图表
// leaves it empty, the market picked first, the tab made then.
func TestTabAddBlank(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	click(t, tt, "新建标签")
	click(t, tt, "全新空白图表")
	if len(a.tabs) != 1 || !a.symSearch || a.pendTab == nil {
		t.Fatalf("全新空白图表 before a pick: %d tabs, search %v, pending %v",
			len(a.tabs), a.symSearch, a.pendTab != nil)
	}
	tt.Frame() // a blank chart draws: no bars, no market, nothing to ask for
	// The market picked makes the blank tab, which then has the market.
	a.choose("SOLUSDT")
	if len(a.tabs) != 2 || a.set.Layout != "" || len(a.cells) != 1 || a.symbol != "SOLUSDT" {
		t.Fatalf("全新空白图表: %d tabs, layout %q, %d charts, %q",
			len(a.tabs), a.set.Layout, len(a.cells), a.symbol)
	}
}

// TestTabAddAsksFirst: the strip's + asks what the new tab starts as, and
// the market is asked after that answer, the tab made once it comes.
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
	if len(a.tabs) != 2 || a.set.Layout != "2h" || len(a.cells) != 2 || a.symSearch || a.pendTab != nil || a.tabMenu {
		t.Fatalf("快速创建: %d tabs, layout %q, %d charts, search %v, pending %v, menu %v",
			len(a.tabs), a.set.Layout, len(a.cells), a.symSearch, a.pendTab != nil, a.tabMenu)
	}
	if a.symbol != "BTCUSDT" {
		t.Fatalf("the copied market: %q", a.symbol)
	}
}

// TestTabStripShowsTheMove: the tab shows the move of its market beside the
// price, as the headline below does, from the same day's open; with that open
// not in yet, the 24 hours' move, so the number does not come and go.
func TestTabStripShowsTheMove(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Open: 78000, Last: 79853}
	a.post(func() { a.dayOpens["BTCUSDT"] = dayOpen{day: a.dayStart(time.Now()), price: 78000} })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("+2.38%") {
		t.Fatalf("the tab shows %q", tt.Texts())
	}
	a.post(func() { delete(a.dayOpens, "BTCUSDT") })
	tt.Frame()
	if !tt.HasText("+2.38%") {
		t.Fatalf("without the day's open the tab shows %q", tt.Texts())
	}
}

// TestTabStripReservesTheMove: a long price and market name may fade, but the
// day's move keeps its own slot, clear of the × and inside the tab.
func TestTabStripReservesTheMove(t *testing.T) {
	// Upstream v0.20.8 replaced the tab's dedicated right-hand move slot with
	// a single ellipsis-clipped line (ui.Spans/MaxLines(1)), so the old slot
	// geometry assertion no longer applies; kept for audit.
	t.Skip("local v0.20.8 sync: upstream tabText no longer has a dedicated move slot")
	a := testApp()
	tt := newTester(a, true)
	a.tabAdd()
	a.choose("ETHUSDT")
	a.showTab(0)
	a.quotes["BTCUSDT"] = market.Ticker{Symbol: "BTCUSDT", Open: 78000, Last: 79853}
	a.post(func() { a.dayOpens["BTCUSDT"] = dayOpen{day: a.dayStart(time.Now()), price: 78000} })
	tt.Frame()
	tt.Frame()
	shot(t, tt, "tab-move-right")
	tab, ok := tt.Find("显示标签 BTC")
	if !ok {
		t.Fatalf("no BTC tab among %q", tt.Texts())
	}
	if tab.W < tabWidth-2 {
		t.Fatalf("the tab is %v wide, want at least %v", tab.W, tabWidth-2)
	}
	move, ok := tt.Find("+2.38%")
	if !ok {
		t.Fatalf("the tab shows %q", tt.Texts())
	}
	if move.X < tab.X+tab.W/2 {
		t.Fatalf("the move %+v is not on the right of the tab %+v", move, tab)
	}
	close, ok := tt.Find("关闭标签 BTC")
	if !ok {
		t.Fatalf("no close button among %q", tt.Texts())
	}
	if move.X < tab.X || move.X+move.W > close.X {
		t.Fatalf("the move %+v ran out of the tab %+v or under the × %+v", move, tab, close)
	}
}

// TestTabShownJoinsTheToolbar: the tab shown is the toolbar's colour down to
// the strip's foot, its foot curving into the toolbar on both sides, while
// the strip around it is a colour of its own, in both themes.
func TestTabShownJoinsTheToolbar(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := testApp()
		tt := newTester(a, dark)
		for _, sym := range []string{"ETHUSDT", "SOLUSDT"} {
			quickTab(a)
			a.on(a.activeCell(), func() { a.open(sym, "1h") })
		}
		a.showTab(1)
		tt.Frame()
		tt.Frame()
		k := paletteFor(dark)
		r, ok := tt.Find("显示标签 ETH")
		if !ok || r.Y+r.H != tabBarHeight {
			t.Fatalf("the tab shown is at %+v, not on the strip's foot", r)
		}
		img := tt.Image()
		foot := tabBarHeight - 1
		for _, p := range []struct {
			what string
			x, y int
			want mygostyle.Color
		}{
			{"the tab's foot", int(r.X + r.W/2), foot, k.bg},
			{"the curve on its left", int(r.X) - 1, foot, k.bg},
			{"the curve on its right", int(r.X+r.W) + 1, foot, k.bg},
			{"the strip past the curve", int(r.X) - tabRound + 1, tabBarHeight - tabRound + 1, k.strip},
			{"the strip past the tabs", 900, 4, k.strip},
		} {
			if got := img.RGBAAt(p.x, p.y); !near8(got, p.want, 12) {
				t.Errorf("dark %v: %s at %d,%d is %v, want %v", dark, p.what, p.x, p.y, got, p.want)
			}
		}
		shot(t, tt, "tab-joins-"+map[bool]string{false: "light", true: "dark"}[dark])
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
// On macOS the first tab keeps a gap from the traffic lights, as wide as
// the one between two of them.
func TestTabsClearTheTrafficLights(t *testing.T) {
	tt := newTester(testApp(), true)
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight, Left: 78, Bottom: 22})
	tt.Frame()
	if r, ok := tt.Find("显示标签 BTC"); !ok || r.X < 78+10 {
		t.Fatalf("the first tab is at %+v, against the traffic lights", r)
	}
}

func TestTabsTakeTheTitleBar(t *testing.T) {
	tt := newTester(testApp(), true)
	if r, ok := tt.Find("图表设置"); !ok || r.X+r.W <= 1320-138 || r.Y < tabBarHeight {
		t.Fatalf("the toolbar's settings button is at %+v, kept clear of the window's buttons", r)
	}
}

// 快速创建 copies the whole tab in one step; the strategy settings belong to
// the chart and stay as they were, with no market pick in between.
func TestQuickTabCopiesStrategyAndCharts(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.set.AutoTrade.IndID = 42
	a.set.AutoTrade.Amount = "0.01"
	quickTab(a)
	if len(a.tabs) != 2 || a.symSearch || a.pendTab != nil {
		t.Fatalf("quick tab: %d tabs, search %v, pending %v", len(a.tabs), a.symSearch, a.pendTab != nil)
	}
	if a.set.AutoTrade.IndID != 42 || a.set.AutoTrade.Amount != "0.01" {
		t.Fatalf("quick tab lost the strategy: %+v", a.set.AutoTrade)
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" {
		t.Fatalf("quick tab lost a chart: %s %s", c.symbol, c.interval)
	}
}

// Each tab shows the watchlist it was left on, its markets' quotes followed
// from then, and starts there again; a file from before that has every tab on
// the one list. Renamed, a list is followed by every tab, one in a window of its
// own too, and deleted, its tabs go to the list by market.
func TestTabsKeepTheirWatchlist(t *testing.T) {
	mine := watchDeck{Name: "Mine", Groups: []watchGroup{{Name: "Main", Symbols: []string{"ADAUSDT"}}}}
	set := defaultSettings()
	set.WatchDecks, set.ActiveDeck = []watchDeck{mine}, "Mine"
	for _, sym := range []string{"BTCUSDT", "ETHUSDT", "SOLUSDT"} {
		set.Tabs = append(set.Tabs, tabSettings{Charts: []chartSettings{{Symbol: sym, Interval: "1h"}}})
	}
	set.Charts = set.Tabs[0].Charts
	old := filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettings(old, set); err != nil {
		t.Fatal(err)
	}
	a := testAppFrom(loadSettings(old))
	a.file = filepath.Join(t.TempDir(), "settings.json")
	lists := func(a *application, when string, want ...string) {
		t.Helper()
		was := a.set.Tab
		for i, w := range want {
			a.showTab(i)
			if a.set.ActiveDeck != w || w != "" && (a.deck() == nil || a.deck().Name != w) {
				t.Errorf("%s: tab %d shows the list %q, want %q", when, i, a.set.ActiveDeck, w)
			}
		}
		a.showTab(was)
	}
	lists(a, "from an older file", "Mine", "Mine", "Mine")

	a.showTab(1)
	a.showDeck("")
	followed := false
	a.stopWatch = func() { followed = true }
	a.showTab(0)
	if !followed || !slices.Equal(a.watchedSymbols(), []string{"ADAUSDT"}) {
		t.Errorf("back on the first tab, quotes followed again: %v, of %v", followed, a.watchedSymbols())
	}
	lists(a, "one switched", "Mine", "", "Mine")
	lists(testAppFrom(loadSettings(a.file)), "started again", "Mine", "", "Mine")

	a.openTabInWindow(2)
	a.showTab(1)
	a.showDeck("Mine")
	a.startNaming("deck-rename", "Mine")
	a.naming.text = "Swing"
	a.commitName()
	a.dockWindow(a.windows[1])
	lists(a, "the list renamed", "Swing", "Swing", "Swing")
	a.showTab(1)
	a.showDeck("")
	a.addTab(tabSettings{})
	lists(a, "a new tab", "Swing", "", "Swing", "")
	a.deleteDeck("Swing")
	lists(a, "the list deleted", "", "", "", "")
}

// A tab is named from its menu, whichever is shown and with the watchlist
// folded away: the name is over its market on the strip and in the layout
// menu, goes with the tab to a window and back, and is kept in the file. An
// empty one takes it off.
func TestTabNamed(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	quickTab(a)
	a.open("ETHUSDT", "1h")
	a.foldWatch(true)
	tt.Frame()
	name := func(label, text string) {
		t.Helper()
		rightClick(t, tt, "显示标签 "+label)
		choose(t, tt, "重命名标签…")
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(0, ui.KeyBackspace)
		tt.Type(text)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
	}
	name("BTC", "Swing")
	named := func() (n int) {
		for _, s := range tt.Texts() {
			if s == "Swing" {
				n++
			}
		}
		return n
	}
	if _, ok := tt.Find("显示标签 Swing"); !ok || a.set.Tab != 1 || named() != 1 {
		t.Fatalf("the tab behind is not called Swing: %v", tt.Texts())
	}
	click(t, tt, "选择布局")
	if named() != 2 {
		t.Fatalf("the layout menu lacks the name: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	a.openTabInWindow(0)
	a.dockWindow(a.windows[1])
	tt.Frame()
	if b := testAppFrom(loadSettings(a.file)); b.tabLabel(0) != "ETH" || b.tabLabel(1) != "Swing" {
		t.Fatalf("started again: %q and %q", b.tabLabel(0), b.tabLabel(1))
	}
	name("Swing", "")
	if _, ok := tt.Find("显示标签 BTC"); !ok || tt.HasText("Swing") {
		t.Fatalf("the name is still there: %v", tt.Texts())
	}
}

// Ctrl+PageUp and Ctrl+PageDown show the tab beside, around the strip's ends,
// and on the Mac ⌥⌘← and ⌥⌘→ too.
func TestTabKeysStepAround(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	quickTab(a)
	quickTab(a)
	tt.Frame()
	for i := range keyNextTab.keys {
		for _, step := range []struct {
			key  ui.KeyShortcut
			want int
		}{{keyNextTab.keys[i], 0}, {keyNextTab.keys[i], 1}, {keyPrevTab.keys[i], 0}, {keyPrevTab.keys[i], 2}} {
			tt.Key(step.key.Mods, step.key.Key)
			tt.Frame()
			if a.set.Tab != step.want {
				t.Fatalf("%s shows tab %d, want %d", step.key, a.set.Tab, step.want)
			}
		}
	}
}

// TestTabNameShots saves named and unnamed tabs, light and dark, shown and not,
// wide and at their narrowest, to look at: CANDLE_SHOTS names the folder.
func TestTabNameShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{false, true} {
		for _, narrow := range []bool{false, true} {
			a := testApp()
			tt := newTester(a, dark)
			tt.SetScale(2)
			names := []string{"", "波段长线观察", "Swing gjpqy", "تداول يومي", "A very long name for a tab"}
			if narrow {
				names = append(names, names...)
				names = append(names, "")
			}
			for i, name := range names {
				if i > 0 {
					quickTab(a)
					a.open(a.set.Watch[i%5], "1h")
				}
				if name != "" {
					a.nameTab(a.tabs[i], name)
				}
			}
			theme := map[bool]string{false: "light", true: "dark"}[dark]
			size := map[bool]string{false: "", true: "-narrow"}[narrow]
			for _, i := range []int{0, 1, 2} {
				a.showTab(i)
				tt.Frame()
				tt.Frame()
				shot(t, tt, fmt.Sprintf("tab-names-%s%s-%d", theme, size, i))
			}
			rightClick(t, tt, "显示标签 Swing gjpqy")
			choose(t, tt, "重命名标签…")
			shot(t, tt, "tab-naming-"+theme+size)
		}
	}
}

// TestNewTabKeyClonesTheTab: with the keyboard on the watchlist, ⌘T puts a
// copy of the tab shown right after it, sharing nothing with it (#290).
func TestNewTabKeyClonesTheTab(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.WatchDecks = []watchDeck{{Name: "Mine", Groups: []watchGroup{{Name: "Main", Symbols: []string{"BTCUSDT", "SOLUSDT"}}}}}
	tt := newTester(a, true)
	quickTab(a)
	a.showTab(0)
	a.showDeck("Mine")
	a.nameTab(a.tabs[0], "Swing")
	root := tabLayoutOf("2h").root
	a.setSplit(root, []float64{0.7, 0.3})
	ema, _ := kindOf("ema")
	a.cells[0].indicators = []indicator{newIndicator(ema, 1, nil)}
	tt.Frame()
	click(t, tt, "BTC/USDT")
	old, last := a.tabs[0], a.tabs[1]

	k := a.keyOf(cmdNewTab)
	press(tt, k.Mods, k.Key)
	if len(a.tabs) != 3 || a.set.Tab != 1 || a.tabs[0] != old || a.tabs[2] != last || a.tabMenu || a.modalOpen() {
		t.Fatalf("%d tabs, showing %d, menu %v, dialog %v; want the copy second of 3", len(a.tabs), a.set.Tab, a.tabMenu, a.modalOpen())
	}
	if a.set.Layout != "2h" || len(a.cells) != 2 || a.cells[0].symbol != "BTCUSDT" || a.cells[1].symbol != "ETHUSDT" || a.cells[1].interval != "5m" ||
		len(a.cells[0].indicators) != 1 || a.set.ActiveDeck != "Mine" || a.set.Splits["2h"][0][0] != 0.7 {
		t.Fatalf("the copy: layout %q, %d charts, list %q, splits %v", a.set.Layout, len(a.cells), a.set.ActiveDeck, a.set.Splits)
	}
	if a.tabLabel(0) != "Swing" || a.tabLabel(1) != "BTC" {
		t.Fatalf("named %q and %q", a.tabLabel(0), a.tabLabel(1))
	}

	a.cells[0].indicators[0].Params[0] = 99
	a.setSplit(root, []float64{0.4, 0.6})
	a.showDeck("")
	a.open("SOLUSDT", "4h")
	a.save()
	was := old.cells[0]
	if was.symbol != "BTCUSDT" || was.interval != "1h" || was.indicators[0].Params[0] == 99 || old.Splits[0][0] != 0.7 || *old.Deck != "Mine" {
		t.Fatalf("the copy changed the tab it was made from: %s %s %v %v", was.symbol, was.interval, was.indicators[0].Params, old.Splits)
	}

	saved := loadSettings(a.file)
	if len(saved.Tabs) != 3 || saved.Tab != 1 || saved.Tabs[0].Charts[0].Symbol != "BTCUSDT" || saved.Tabs[1].Charts[0].Symbol != "SOLUSDT" || saved.Tabs[0].ID == saved.Tabs[1].ID {
		t.Fatalf("the file has %d tabs, showing %d: %+v", len(saved.Tabs), saved.Tab, saved.Tabs)
	}
	for _, step := range []struct {
		key  ui.KeyShortcut
		want int
	}{{keyPrevTab.keys[0], 0}, {keyNextTab.keys[0], 1}, {keyNextTab.keys[0], 2}} {
		press(tt, step.key.Mods, step.key.Key)
		if a.set.Tab != step.want {
			t.Fatalf("%s shows tab %d, want %d", step.key, a.set.Tab, step.want)
		}
	}
	tt.KeyRepeat(k.Mods, k.Key)
	if len(a.tabs) != 3 {
		t.Fatalf("the key held made %d tabs", len(a.tabs))
	}
}

// TestMenuTakesTheKeys: a menu opened with the keyboard on the watchlist takes
// ↑, ↓, Enter and Escape, the list under it staying where it is until the menu
// closes and gives the keyboard back (#290).
func TestMenuTakesTheKeys(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	click(t, tt, "ETH/USDT")
	stays := func(how string) {
		t.Helper()
		if a.symbol != "ETHUSDT" {
			t.Fatalf("%s: the watchlist went to %s", how, a.symbol)
		}
	}

	click(t, tt, "新建标签")
	press(tt, 0, ui.KeyDown)
	stays("↓ in the + menu")
	if !tt.Focused("全新空白图表") {
		t.Fatal("↓ does not take the menu's first row")
	}
	press(tt, 0, ui.KeyDown)
	press(tt, 0, ui.KeyDown)
	press(tt, 0, ui.KeyUp)
	stays("↑ in the + menu")
	shot(t, tt, "menu-focus")
	if !tt.Focused("快速创建") {
		t.Fatal("↑ from the first row does not go round to the last")
	}
	// Local behavior: Enter on 快速创建 clones the shown tab at once
	// (with its saved-layout strategy restored), rather than asking for a
	// market in the quick-create search.
	before := len(a.tabs)
	press(tt, 0, ui.KeyEnter)
	if a.tabMenu || a.symSearch || len(a.tabs) != before+1 {
		t.Fatalf("Enter: menu %v, search %v, tabs %d -> %d", a.tabMenu, a.symSearch, before, len(a.tabs))
	}
	stays("Enter on 快速创建")
	press(tt, 0, ui.KeyEscape)

	for _, m := range []struct {
		button string
		open   *bool
	}{{"新建标签", &a.tabMenu}, {"切换周期", &a.ivMenu}, {"工具", &a.toolsMenu}, {"图表类型", &a.typeMenu}, {"选择布局", &a.layoutMenu}, {"自选列表的位置", &a.watchMenu}, {"图表截图", &a.shotMenu}} {
		click(t, tt, m.button)
		for _, k := range []ui.Key{ui.KeyDown, ui.KeyDown, ui.KeyUp, ui.KeyUp, ui.KeyUp} {
			press(tt, 0, k)
			stays(m.button)
		}
		if !*m.open {
			t.Fatalf("%s: the arrows closed it", m.button)
		}
		press(tt, 0, ui.KeyEscape)
		if *m.open {
			t.Fatalf("%s: Escape leaves it open", m.button)
		}
		stays(m.button)
	}

	// Rows that come as the menu shows take their place among the others.
	click(t, tt, "选择布局")
	click(t, tt, "点开选空白或沿用当前标签")
	// The local Enter above cloned a tab, so the menu's last rows are one
	// per tab: step up past each of them and then to 快速创建.
	for range len(a.tabs) + 1 {
		press(tt, 0, ui.KeyUp)
	}
	if !tt.Focused("快速创建") {
		t.Fatal("↑ from the menu's last row, the tab's, does not go to the one over it")
	}
	press(tt, 0, ui.KeyEscape)

	// Starred, the menu's rows are made anew: ↓ goes on from the one starred.
	click(t, tt, "切换周期")
	click(t, tt, "把2小时放到顶栏")
	press(tt, 0, ui.KeyDown)
	stays("↓ after a star")
	if !tt.Focused("4小时") {
		t.Fatal("after a star ↓ does not go to the row below")
	}
	press(tt, 0, ui.KeyS)
	if a.symSearch {
		t.Fatal("a letter typed over the menu opens the search")
	}
	press(tt, 0, ui.KeyEscape)

	press(tt, 0, ui.KeyDown)
	if a.symbol == "ETHUSDT" {
		t.Fatal("the menus closed, ↓ no longer steps the watchlist")
	}
}

// TestDialogKeysLeaveTheWatchlist: every dialog a key opens holds ↑, ↓ and
// Enter, and Escape closes it (#290).
func TestDialogKeysLeaveTheWatchlist(t *testing.T) {
	for _, c := range []cmdID{cmdSearch, cmdAlerts, cmdStrategy, cmdGoto, cmdNotes, cmdMarketMap, cmdTree, cmdScreener} {
		t.Run(commands[c].id, func(t *testing.T) {
			a := testApp()
			tt := newTester(a, true)
			click(t, tt, "ETH/USDT")
			k := a.keyOf(c)
			press(tt, k.Mods, k.Key)
			if !a.modalOpen() {
				t.Fatalf("%s opened nothing", k)
			}
			for _, key := range []ui.Key{ui.KeyDown, ui.KeyDown, ui.KeyUp} {
				press(tt, 0, key)
			}
			if a.symbol != "ETHUSDT" {
				t.Fatalf("the watchlist went to %s", a.symbol)
			}
			press(tt, 0, ui.KeyEscape)
			if a.modalOpen() {
				t.Fatal("Escape leaves it open")
			}
		})
	}
}
