package main

import (
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// mixedApp is testApp watching coins, futures and stocks, mixed up.
func mixedApp() *application {
	a := testApp()
	a.set.Watch = []string{"BTCUSDT", "CME:NQ", "US:NVDA", "ETHUSDT", "CME:MNQ", "US:AAPL", "SOLUSDT"}
	for i, s := range a.set.Watch {
		if market.IsYahoo(s) {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 100 + float64(i)}
		}
	}
	return a
}

func syms(rows []watchRow) (out []string) {
	for _, r := range rows {
		if r.sym == "" {
			out = append(out, "#"+r.sec.key)
		} else {
			out = append(out, r.sym)
		}
	}
	return out
}

// The watchlist parts by market, in the order the sections were put in, a
// folded one showing its heading only.
func TestWatchRows(t *testing.T) {
	a := mixedApp()
	if got, want := syms(a.watchRows()), []string{"#crypto", "BTCUSDT", "ETHUSDT", "SOLUSDT", "#futures", "CME:NQ", "CME:MNQ", "#us", "US:NVDA", "US:AAPL"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v", got)
	}
	a.set.Sections, a.set.Folded = []string{"us", "nonsense", "crypto"}, []string{"crypto"}
	if got, want := syms(a.watchRows()), []string{"#us", "US:NVDA", "US:AAPL", "#crypto", "#futures", "CME:NQ", "CME:MNQ"}; !slices.Equal(got, want) {
		t.Fatalf("rows %v", got)
	}
	if r := a.watchRows()[3]; r.n != 3 {
		t.Fatalf("the folded coins count %d", r.n)
	}
	a.set.Watch = []string{"CME:NQ"}
	if got := syms(a.watchRows()); !slices.Equal(got, []string{"#futures", "CME:NQ"}) {
		t.Fatalf("an empty section shows: %v", got)
	}
}

// A market dragged goes where it drops in its section: to its top dropped
// above, its bottom below; the others stay where they are.
func TestMoveWatch(t *testing.T) {
	for _, c := range []struct {
		sym  string
		to   int // row it goes before
		want []string
	}{
		{"ETHUSDT", 1, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "BTCUSDT", "CME:MNQ", "US:AAPL", "SOLUSDT"}},
		{"BTCUSDT", 4, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "SOLUSDT", "CME:MNQ", "US:AAPL", "BTCUSDT"}},
		{"BTCUSDT", 10, []string{"ETHUSDT", "CME:NQ", "US:NVDA", "SOLUSDT", "CME:MNQ", "US:AAPL", "BTCUSDT"}}, // among the stocks: its bottom
		{"CME:MNQ", 0, []string{"BTCUSDT", "CME:MNQ", "US:NVDA", "ETHUSDT", "CME:NQ", "US:AAPL", "SOLUSDT"}},  // above all: its top
		{"US:AAPL", 8, []string{"BTCUSDT", "CME:NQ", "US:AAPL", "ETHUSDT", "CME:MNQ", "US:NVDA", "SOLUSDT"}},
	} {
		a := mixedApp()
		rows := a.watchRows()
		from := slices.IndexFunc(rows, func(r watchRow) bool { return r.sym == c.sym })
		a.moveWatch(rows, from, c.to)
		if !slices.Equal(a.set.Watch, c.want) {
			t.Errorf("%s before row %d: %v", c.sym, c.to, a.set.Watch)
		}
	}
}

func TestMoveSection(t *testing.T) {
	a := mixedApp()
	a.moveSection("us", "crypto")
	if !slices.Equal(a.set.Sections, []string{"us", "crypto", "perp", "futures", "fx", "cn", "hk", "kr", "jp"}) {
		t.Fatalf("us dropped on crypto: %v", a.set.Sections)
	}
	a.moveSection("us", "futures")
	if !slices.Equal(a.set.Sections, []string{"crypto", "perp", "futures", "us", "fx", "cn", "hk", "kr", "jp"}) {
		t.Fatalf("us dropped on futures: %v", a.set.Sections)
	}
}

// On the screen: a click on a heading folds it and another opens it; a
// row dragged below another in its section goes there; a heading dragged
// onto another takes its place; a market picked from the search opens its
// folded section.
func TestWatchlistOnScreen(t *testing.T) {
	a := mixedApp()
	tt := newTester(a, true)
	shot(t, tt, "watch-sections")
	click(t, tt, "期货")
	if !slices.Equal(a.set.Folded, []string{"futures"}) || tt.HasText(" 微型纳指") {
		t.Fatalf("folded %v, MNQ shows %v", a.set.Folded, tt.HasText(" 微型纳指"))
	}
	shot(t, tt, "watch-folded")
	click(t, tt, "期货")
	if len(a.set.Folded) != 0 || !tt.HasText(" 微型纳指") {
		t.Fatal("not opened again")
	}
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
	// (BTC/USDT is the chart's too, in the top bar: ETH is the watchlist's alone.)
	drag("ETH/USDT", "SOL/USDT", true)
	if got := a.set.Watch; got[3] != "SOLUSDT" || got[len(got)-1] != "ETHUSDT" {
		t.Fatalf("ETH dragged below SOL: %v", got)
	}
	drag("AAPL 苹果", "加密货币", false)
	if got := a.set.Watch; got[2] != "US:AAPL" || got[5] != "US:NVDA" {
		t.Fatalf("AAPL dragged above the coins, to the top of its own section: %v", got)
	}
	drag("美股", "加密货币", false)
	if got := syms(a.watchRows())[0]; got != "#us" {
		t.Fatalf("the stocks dragged above the coins: %v", a.set.Sections)
	}
	shot(t, tt, "watch-moved")
	a.fold("futures")
	a.pick("CME:ES")
	if len(a.set.Folded) != 0 || a.set.Watch[0] != "CME:ES" {
		t.Fatalf("picked ES: folded %v, watch %v", a.set.Folded, a.set.Watch)
	}
}

// The watchlist's left edge drags it wider or narrower, kept in the
// settings; narrower than amountMinW, the move in price goes, the percent
// stays. Its rows keep no room for the remove button, which shows over the
// numbers on hover.
func TestWatchColumn(t *testing.T) {
	a := mixedApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	edge, ok := tt.Find("拖动调整自选列表的宽度")
	if !ok || math.Abs(float64(edge.X-(1320-watchW))) > 1 {
		t.Fatalf("the column's edge at %+v, want at %v", edge, 1320-watchW)
	}
	drag := func(dx float32) {
		t.Helper()
		x, y := edge.X+edge.W/2, edge.Y+edge.H/2
		tt.Press(x, y)
		for i := 1; i <= 4; i++ {
			tt.Move(x+dx*float32(i)/4, y)
			tt.Frame()
		}
		tt.Release(x+dx, y)
		tt.Frame()
		tt.Frame()
		edge, _ = tt.Find("拖动调整自选列表的宽度")
	}
	drag(-60)
	if a.set.Chart.WatchW != watchW+60 || loadSettings(a.file).Chart.WatchW != watchW+60 || math.Abs(float64(edge.X-(1320-watchW-60))) > 1 {
		t.Fatalf("dragged 60 left: %v wide, saved %v, edge at %v", a.set.Chart.WatchW, loadSettings(a.file).Chart.WatchW, edge.X)
	}
	if _, ok := tt.Find("按涨跌排序"); !ok {
		t.Fatal("no column of moves in price, wide")
	}
	drag(400) // as narrow as it goes
	if a.set.Chart.WatchW != watchMinW {
		t.Fatalf("dragged far right: %v wide, want %v", a.set.Chart.WatchW, watchMinW)
	}
	if _, ok := tt.Find("按涨跌排序"); ok {
		t.Fatal("the moves in price still show, narrow")
	}
	if _, ok := tt.Find("按涨跌%排序"); !ok {
		t.Fatal("no column of moves in percent, narrow")
	}
	// A narrow window keeps the charts chartMinW wide.
	a.set.Chart.WatchW = watchMaxW
	tt.SetSize(900, 820)
	tt.Frame()
	tt.Frame()
	if w := a.watchWidth(); w != 900-chartMinW {
		t.Fatalf("in a window 900 wide the column is %v, want %v", w, 900-chartMinW)
	}

	tt.SetSize(1320, 820)
	a.set.Chart.WatchW = watchW
	tt.Move(400, 400) // off the rows, on the chart
	tt.Frame()
	tt.Frame()
	// Delete after a click on the chart leaves the list as it is: it is the
	// drawings' key there. After a click on a row, it takes that row off.
	tt.ClickAt(400, 400)
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if !slices.Contains(a.set.Watch, a.symbol) {
		t.Fatalf("Delete over the chart took %s off: %v", a.symbol, a.set.Watch)
	}
	click(t, tt, "ETH/USDT")
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if slices.Contains(a.set.Watch, "ETHUSDT") {
		t.Fatalf("ETH clicked, then Backspace: still watched %v", a.set.Watch)
	}
}

// A click on a column's name sorts each section by it, high to low, then
// low to high, then back as dragged; sorted, the rows do not drag.
func TestWatchSorts(t *testing.T) {
	a := mixedApp()
	a.quotes["CME:NQ"] = market.Ticker{Symbol: "CME:NQ", Open: 100, Last: 200}
	tt := newTester(a, false)
	futures := func() []string {
		var out []string
		for _, r := range a.watchRows() {
			if r.sec.key == "futures" && r.sym != "" {
				out = append(out, r.sym)
			}
		}
		return out
	}
	for _, want := range [][]string{{"CME:NQ", "CME:MNQ"}, {"CME:MNQ", "CME:NQ"}, {"CME:NQ", "CME:MNQ"}} {
		click(t, tt, "按最新价排序")
		if got := futures(); !slices.Equal(got, want) {
			t.Fatalf("sorted %+v: %v, want %v", a.watchSort, got, want)
		}
		if sorted := a.watchSort.col != ""; sorted != (a.watchList.Reorder == nil) {
			t.Fatalf("sorted %v, rows drag %v", sorted, a.watchList.Reorder != nil)
		}
	}
	if a.watchSort.col != "" {
		t.Fatalf("three clicks leave it sorted %+v", a.watchSort)
	}
}

// Under the watchlist, the chart's market: what it is and where it trades,
// its price, how it comes; its button folds it to a line and opens it, its
// top edge drags it higher. Futures read late, with TradingView's D and
// the badge of the index they follow.
func TestWatchDetail(t *testing.T) {
	a := mixedApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	shot(t, tt, "watch-detail")
	if !tt.HasText(a.describe(a.symbol)) || !tt.HasText("24 小时成交额") {
		t.Fatalf("no %q or turnover in the detail", a.describe(a.symbol))
	}
	if _, ok := tt.Find("D"); !ok {
		t.Fatal("no D on the late futures")
	}
	if _, ok := tt.Find("100"); !ok {
		t.Fatal("no Nasdaq 100 badge on NQ")
	}
	grip, _ := tt.Find("拖动调整商品详情的高度")
	gy := grip.Y + grip.H/2
	tt.Press(grip.X+40, gy)
	tt.Move(grip.X+40, gy-20)
	tt.Frame()
	tt.Move(grip.X+40, gy-40)
	tt.Frame()
	tt.Release(grip.X+40, gy-40)
	tt.Frame()
	tt.Frame()
	if a.set.Chart.WatchDetailH != 176+40 || loadSettings(a.file).Chart.WatchDetailH != 176+40 {
		t.Fatalf("dragged 40 up: %v high, saved %v", a.set.Chart.WatchDetailH, loadSettings(a.file).Chart.WatchDetailH)
	}
	click(t, tt, "收起商品详情")
	if a.set.Chart.WatchDetail || loadSettings(a.file).Chart.WatchDetail || tt.HasText(a.describe(a.symbol)) {
		t.Fatal("not folded")
	}
	click(t, tt, "展开商品详情")
	if !a.set.Chart.WatchDetail || !tt.HasText(a.describe(a.symbol)) {
		t.Fatal("not opened again")
	}
}
