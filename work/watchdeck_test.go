package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// choose picks path in the menu shown.
func choose(t *testing.T, tt *ui.Tester, path ...string) {
	t.Helper()
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("%v; the menu has %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Frame()
}

func rightClick(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	if err := tt.RightClick(s); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
}

// The choices made in the window come back after a restart: the
// watchlist's sort and flag filter, drawings hidden, the order book, the
// indicators folded, the alerts of every market.
func TestChoicesKeptAcrossRestart(t *testing.T) {
	a := withIndicators("ma")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	click(t, tt, "最新价")
	click(t, tt, "按旗标筛选")
	choose(t, tt, "所有带旗标的")
	click(t, tt, "隐藏画线")
	click(t, tt, "收起指标")
	press(tt, ui.Alt, ui.KeyD)
	press(tt, ui.Alt, ui.KeyA)
	click(t, tt, "全部")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	b := testAppFrom(loadSettings(a.file))
	tb := newTester(b, true)
	want := sortBy{Col: "last", Desc: true}
	if b.set.WatchSort != want || b.set.FlagFilter != "any" || !b.set.HideDrawings || !b.set.OrderBook || !b.set.AlertsEvery {
		t.Fatalf("after a restart: sort %+v, flags %q, hidden %v, order book %v, every alert %v",
			b.set.WatchSort, b.set.FlagFilter, b.set.HideDrawings, b.set.OrderBook, b.set.AlertsEvery)
	}
	if !b.indCollapsed || !tb.HasText("没有带这种旗标的品种：右键一行，或点它左边，给它加上旗标") {
		t.Fatalf("after a restart: indicators folded %v, flag filter shown %v", b.indCollapsed, tb.Texts())
	}
	if _, ok := tb.Find("展开指标"); !ok {
		t.Fatal("the indicators' rows are not folded on screen")
	}
}

// A click on a row's left edge puts a red flag on it and another takes it
// off; its menu picks any color; the filter shows the flagged only, and
// the flags are kept in the settings.
func TestWatchFlags(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	hover(t, tt, "ETH/USDT")
	click(t, tt, "加红旗")
	if a.set.Flags["ETHUSDT"] != "red" || a.symbol != "BTCUSDT" {
		t.Fatalf("flags %v, the chart on %s", a.set.Flags, a.symbol)
	}
	rightClick(t, tt, "SOL/USDT")
	choose(t, tt, "蓝旗")
	if got := loadSettings(a.file).Flags; got["SOLUSDT"] != "blue" || got["ETHUSDT"] != "red" {
		t.Fatalf("saved flags %v", got)
	}

	click(t, tt, "按旗标筛选")
	choose(t, tt, "红旗")
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#crypto", "ETHUSDT"}) || tt.HasText("SOL/USDT") {
		t.Fatalf("the red ones: %v", got)
	}
	click(t, tt, "按旗标筛选")
	choose(t, tt, "所有带旗标的")
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#crypto", "ETHUSDT", "SOLUSDT"}) {
		t.Fatalf("the flagged: %v", got)
	}
	click(t, tt, "按旗标筛选")
	choose(t, tt, "紫旗")
	if !tt.HasText("没有带这种旗标的品种") {
		t.Fatal("no word on the empty filter")
	}
	click(t, tt, "按旗标筛选")
	choose(t, tt, "显示全部")

	click(t, tt, "清除蓝旗")
	if _, ok := a.set.Flags["SOLUSDT"]; ok || len(loadSettings(a.file).Flags) != 1 {
		t.Fatalf("SOL's flag not taken off: %v", a.set.Flags)
	}
}

// The watchlist by market copies into a list of the user's own, whose
// sections are renamed, added, dragged and deleted, and whose markets go
// into any section; the search adds to it, the quotes follow it, and it is
// kept. The list by market is as it was.
func TestWatchDecks(t *testing.T) {
	a := mixedApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	byMarket := syms(a.watchRows())
	tt := newTester(a, false)
	click(t, tt, "切换自选列表")
	choose(t, tt, "复制当前为自定义列表")
	d := a.deck()
	if d == nil || d.Name != "我的自选" || !slices.Equal(syms(a.watchRows()), []string{"#加密货币", "BTCUSDT", "ETHUSDT", "SOLUSDT",
		"#期货", "CME:NQ", "CME:MNQ", "#美股", "US:NVDA", "US:AAPL"}) {
		t.Fatalf("copied: %+v, rows %v", d, syms(a.watchRows()))
	}

	rightClick(t, tt, "期货")
	choose(t, tt, "重命名分区…")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("US INDEX FUTURES")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	click(t, tt, "添加分区")
	tt.Type("CHINA HK")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := syms(a.watchRows()); !slices.Equal(got[4:], []string{"#US INDEX FUTURES", "CME:NQ", "CME:MNQ", "#美股", "US:NVDA", "US:AAPL", "#CHINA HK"}) {
		t.Fatalf("renamed and added: %v", got)
	}

	// Any market in any section: by the row's menu, and dragged.
	rightClick(t, tt, rowLabel(a, "US:NVDA"))
	choose(t, tt, "移到分区", "CHINA HK")
	drag := func(from, to string, below bool) {
		t.Helper()
		f, ok1 := tt.Find(from)
		g, ok2 := tt.Find(to)
		if !ok1 || !ok2 {
			t.Fatalf("no %q or %q", from, to)
		}
		x, y := f.X+f.W/2, f.Y+f.H/2
		ty := g.Y + g.H*0.25
		if below {
			ty = g.Y + g.H*0.75
		}
		tt.Press(x, y)
		for i := 1; i <= 8; i++ {
			tt.Move(x, y+(ty-y)*float32(i)/8)
			tt.Frame()
		}
		tt.Release(x, ty)
		tt.Frame()
		tt.Frame()
	}
	// (Under a section's last row, the list puts the drop under the next
	// heading, where it draws it: at the top of the next section.)
	drag("ETH/USDT", rowLabel(a, "CME:MNQ"), false)
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#加密货币", "BTCUSDT", "SOLUSDT", "#US INDEX FUTURES", "CME:NQ", "ETHUSDT", "CME:MNQ",
		"#美股", "US:AAPL", "#CHINA HK", "US:NVDA"}) {
		t.Fatalf("NVDA moved by the menu, ETH dragged above MNQ: %v", got)
	}
	drag("SOL/USDT", "美股", true)
	if got := syms(a.watchRows()); !slices.Equal(got[:3], []string{"#加密货币", "BTCUSDT", "#US INDEX FUTURES"}) || got[7] != "SOLUSDT" {
		t.Fatalf("SOL dragged under the stocks' heading: %v", got)
	}
	rightClick(t, tt, "SOL/USDT")
	choose(t, tt, "移到分区", "加密货币")
	drag("CHINA HK", "加密货币", false)
	rightClick(t, tt, "美股")
	choose(t, tt, "删除分区")
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#CHINA HK", "US:NVDA", "#加密货币", "BTCUSDT", "SOLUSDT",
		"#US INDEX FUTURES", "CME:NQ", "ETHUSDT", "CME:MNQ", "US:AAPL"}) {
		t.Fatalf("CHINA HK dragged to the top, the stocks' section deleted: %v", got)
	}

	// The search adds to the first section; the quotes follow the list.
	tt.ClickAt(1320-watchW/2, topChrome+28)
	tt.Type("pepe")
	tt.Frame()
	tt.Frame()
	click(t, tt, "PEPE/USDT")
	want := []string{"PEPEUSDT", "US:NVDA", "BTCUSDT", "SOLUSDT", "CME:NQ", "ETHUSDT", "CME:MNQ", "US:AAPL"}
	if got := a.watchedSymbols(); a.symbol != "PEPEUSDT" || !slices.Equal(got, want) || slices.Contains(a.set.Watch, "PEPEUSDT") {
		t.Fatalf("picked PEPE: showing %s, watched %v, by market %v", a.symbol, got, a.set.Watch)
	}
	if got := loadSettings(a.file); got.ActiveDeck != "我的自选" || len(got.WatchDecks) != 1 || len(got.WatchDecks[0].Groups) != 3 {
		t.Fatalf("saved %q %+v", got.ActiveDeck, got.WatchDecks)
	}

	click(t, tt, "切换自选列表")
	choose(t, tt, "默认自选")
	if got := syms(a.watchRows()); a.set.ActiveDeck != "" || !slices.Equal(got, byMarket) {
		t.Fatalf("back by market: %v", got)
	}
	click(t, tt, "切换自选列表")
	choose(t, tt, "我的自选")
	click(t, tt, "切换自选列表")
	choose(t, tt, "删除列表「我的自选」")
	if a.set.ActiveDeck != "" || len(loadSettings(a.file).WatchDecks) != 0 {
		t.Fatalf("deleted: showing %q, kept %+v", a.set.ActiveDeck, loadSettings(a.file).WatchDecks)
	}
}

// Space and ↓ show the next market of the watchlist on the chart, Shift+
// Space and ↑ the one before, around the ends; not while the search has the
// keys, nor under a dialog.
func TestWatchKeys(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	for _, s := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{0, ui.KeySpace, "ETHUSDT"}, {0, ui.KeyDown, "SOLUSDT"}, {ui.Shift, ui.KeySpace, "ETHUSDT"},
		{0, ui.KeyUp, "BTCUSDT"}, {0, ui.KeyUp, "ADAUSDT"}, {0, ui.KeyDown, "BTCUSDT"},
	} {
		tt.Key(s.mods, s.key)
		tt.Frame()
		tt.Frame()
		if a.symbol != s.want {
			t.Fatalf("%v %v: on %s, want %s", s.mods, s.key, a.symbol, s.want)
		}
	}
	a.fold("crypto")
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	if a.symbol != "BTCUSDT" {
		t.Fatalf("a folded section's market stepped to: %s", a.symbol)
	}
	a.fold("crypto")

	tt.ClickAt(1320-watchW/2, topChrome+28)
	tt.Frame()
	tt.TypeKey(0, ui.KeySpace, " ")
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.symbol != "BTCUSDT" || a.symSearch {
		t.Fatalf("keys in the search box: on %s, symbol search %v", a.symbol, a.symSearch)
	}
	a.clearSearch()
	tt.Move(400, 400)
	tt.ClickAt(400, 400) // the focus off the search box
	tt.Frame()
	tt.Frame()
	a.openSettings()
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.symbol != "BTCUSDT" {
		t.Fatalf("Space under the settings: on %s", a.symbol)
	}
}

// The market's name in the top bar, ⌘K, or a letter typed opens the
// symbol search, the watchlist hidden too: a result picked shows on the
// chart, the watchlist left as it is; its + watches it.
func TestSymbolSearch(t *testing.T) {
	a := testApp()
	a.set.Chart.Watchlist = "hidden"
	tt := newTester(a, false)
	click(t, tt, "切换品种")
	tt.Type("pepe")
	tt.Frame()
	tt.Frame()
	shot(t, tt, "symbol-search")
	if !a.symSearch || !tt.HasText("PEPE/USDT") {
		t.Fatalf("open %v, query %q", a.symSearch, a.query)
	}
	hover(t, tt, "PEPE/USDT")
	toggle, _ := tt.Find("加入自选")
	tt.ClickAt(toggle.X+toggle.W/2, toggle.Y+toggle.H/2)
	tt.Frame()
	tt.Frame()
	if a.set.Watch[0] != "PEPEUSDT" || a.symbol != "BTCUSDT" || !a.symSearch {
		t.Fatalf("+ on PEPE: watch %v, showing %s, open %v", a.set.Watch, a.symbol, a.symSearch)
	}
	click(t, tt, "已在自选，点一下移出")
	if slices.Contains(a.set.Watch, "PEPEUSDT") {
		t.Fatalf("✓ on PEPE left it watched: %v", a.set.Watch)
	}
	watch := slices.Clone(a.set.Watch)
	click(t, tt, "PEPE/USDT")
	if a.symbol != "PEPEUSDT" || a.symSearch || a.query != "" || !slices.Equal(a.set.Watch, watch) {
		t.Fatalf("picked PEPE: showing %s, open %v, query %q, watch %v", a.symbol, a.symSearch, a.query, a.set.Watch)
	}

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if !a.symSearch {
		t.Fatal("⌘K did not open it")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if a.symSearch {
		t.Fatal("Escape did not close it")
	}

	tt.TypeKey(0, ui.KeyB, "b")
	tt.Frame()
	tt.Frame()
	tt.Type("tc")
	tt.Frame()
	tt.Frame()
	if !a.symSearch || a.query != "btc" {
		t.Fatalf("typed b, then tc: open %v, query %q", a.symSearch, a.query)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if a.symbol != "BTCUSDT" || a.symSearch || !slices.Equal(a.set.Watch, watch) {
		t.Fatalf("Enter: showing %s, open %v, watch %v", a.symbol, a.symSearch, a.set.Watch)
	}
	// A platform that keeps a key's text from the window once a shortcut
	// took the key: the letter is typed all the same.
	tt.Key(ui.Shift, ui.KeyN)
	tt.Frame()
	tt.Frame()
	if !a.symSearch || a.query != "N" {
		t.Fatalf("Shift+N with no text: open %v, query %q", a.symSearch, a.query)
	}
}

// In English, the new bar, its menus, a row's menu and the symbol search
// show no Chinese.
func TestWatchDeckEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := mixedApp()
	a.set.WatchDecks = []watchDeck{{Name: "Mine", Groups: []watchGroup{{Name: "Alpha", Symbols: []string{"BTCUSDT"}}, {Name: "Beta"}}}}
	a.set.ActiveDeck = "Mine"
	a.set.Flags = map[string]string{"BTCUSDT": "red"}
	tt := newTester(a, false)
	look := func(where string, texts []string) {
		t.Helper()
		for _, s := range texts {
			if han(s) {
				t.Errorf("%s: %q", where, s)
			}
		}
	}
	look("watchlist", tt.Texts())
	click(t, tt, "Switch watchlist")
	look("lists' menu", tt.Menu())
	tt.CloseMenu()
	click(t, tt, "Filter by flag")
	look("flag filter", tt.Menu())
	tt.CloseMenu()
	rightClick(t, tt, "BTC/USDT")
	look("row menu", tt.Menu())
	tt.CloseMenu()
	rightClick(t, tt, "Alpha")
	look("section menu", tt.Menu())
	tt.CloseMenu()
	a.startNaming("group", "")
	tt.Frame()
	tt.Frame()
	look("naming", tt.Texts())
	a.naming = naming{}
	a.openSymSearch("")
	tt.Frame()
	tt.Frame()
	look("symbol search", tt.Texts())
	a.query = "pepe"
	tt.Frame()
	tt.Frame()
	look("symbol search results", tt.Texts())
}

// listedApp watches what TradingView's screenshot does, in sections of the
// user's own: index futures and QQQ, China and Hong Kong, metals, coins,
// some flagged.
func listedApp() *application {
	a := testApp()
	quotes := []struct {
		sym        string
		last, move float64
	}{
		{"CME:MES", 7395.50, -0.0027}, {"CME:MNQ", 27348.75, -0.0078}, {"CME:NQ", 27348.75, -0.0078}, {"US:QQQ", 670.01, 0.018},
		{"SSE:000001", 3680.15, 0.0074}, {"SSE:600795", 5.41, -0.0092}, {"HKEX:HSI", 22641.39, -0.0070},
		{"CME:MGC", 3631.9, 0.0012}, {"ETHUSDT", 1669.93, 0.0043}, {"SOLUSDT", 72.36, -0.0001},
	}
	for _, q := range quotes {
		a.quotes[q.sym] = market.Ticker{Symbol: q.sym, Open: q.last / (1 + q.move), Last: q.last, QuoteVolume: 1e8}
	}
	a.set.WatchDecks = []watchDeck{{Name: "Tradingview", Groups: []watchGroup{
		{Name: "US INDEX FUTURES", Symbols: []string{"CME:MES", "CME:MNQ", "CME:NQ", "US:QQQ"}},
		{Name: "CHINA HK", Symbols: []string{"SSE:000001", "SSE:600795", "HKEX:HSI"}},
		{Name: "METALS", Symbols: []string{"CME:MGC"}},
		{Name: "CRYPTO", Symbols: []string{"BTCUSDT", "ETHUSDT", "SOLUSDT"}},
	}}}
	a.set.ActiveDeck = "Tradingview"
	a.set.Flags = map[string]string{"CME:MNQ": "red", "SSE:600795": "blue", "ETHUSDT": "green"}
	a.zhNames["SSE:600795"] = "国电电力" // as Eastmoney's search names it
	return a
}

// At the watchlist's first width, a future's, an index's and a share's
// names show whole, under their codes.
func TestListedNamesWhole(t *testing.T) {
	a := listedApp()
	tt := newTester(a, false)
	for _, sym := range []string{"CME:MES", "CME:MNQ", "SSE:000001", "SSE:600795", "HKEX:HSI", "CME:MGC"} {
		name := a.after(sym)[1:]
		a.reveal = sym // rows below the list's fold scroll up
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find(name)
		var w float32
		for _, g := range ui.Shape(name, ui.Font{Size: 11}) {
			w = max(w, g.X+g.Advance)
		}
		if !ok || r.W+0.5 < w {
			t.Errorf("%s: %q in %+v, %v wide", sym, name, r, w)
		}
	}
}

func rowLabel(a *application, sym string) string {
	base, _ := a.names(sym)
	return base + a.after(sym)
}

// shotOf saves the part r of what the tester shows, as shot does.
func shotOf(t *testing.T, tt *ui.Tester, name string, r image.Rectangle) {
	dir := os.Getenv("CANDLE_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image().SubImage(r)); err != nil {
		t.Fatal(err)
	}
}

func TestWatchShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		a := listedApp()
		tt := newTester(a, dark)
		hover(t, tt, rowLabel(a, "US:QQQ"))
		shot(t, tt, "main-"+name)
		w := tt.Image().Bounds().Dx()
		shotOf(t, tt, "watchlist-"+name, image.Rect(w-int(watchW*float32(w)/1320), 0, w, tt.Image().Bounds().Dy()))
		a.openSymSearch("")
		tt.Frame()
		tt.Frame()
		tt.Type("nq")
		tt.Frame()
		tt.Frame()
		shot(t, tt, "symbol-search-"+name)
	}
	a := listedApp()
	a.set.ActiveDeck = ""
	a.set.Watch = append(a.set.Watch, "CME:MES", "CME:MNQ", "SSE:000001", "SSE:600795", "HKEX:HSI", "US:QQQ")
	tt := newTester(a, false)
	click(t, tt, "切换自选列表")
	shot(t, tt, "deck-menu-light")
	tt.CloseMenu()
}
