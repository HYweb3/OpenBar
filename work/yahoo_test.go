package main

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"candle/market"
)

// The search finds every source's markets: a coin's pair before a stock of
// the same code, futures by code or Chinese name, stocks by code, Chinese
// name or a word of their name, the popular first.
func TestSearchAll(t *testing.T) {
	pairs := []market.Ticker{{Symbol: "BTCUSDT", QuoteVolume: 9e9}, {Symbol: "WBTCUSDT", QuoteVolume: 1e8}, {Symbol: "ESUSDT", QuoteVolume: 1e6}}
	stocks := market.WithPopular([]market.Instrument{
		{ID: "US:BTC", Code: "BTC", Name: "Grayscale Bitcoin Mini Trust"},
		{ID: "US:APLE", Code: "APLE", Name: "Apple Hospitality REIT, Inc."},
		{ID: "US:AAPL", Code: "AAPL", Name: "Apple Inc."},
		{ID: "US:AAPY", Code: "AAPY", Name: "Kurv Yield Premium Strategy Apple (AAPL) ETF"},
		{ID: "US:SNAP", Code: "SNAP", Name: "Snap Inc."},
		{ID: "US:A", Code: "A", Name: "Agilent Technologies, Inc."},
		{ID: "US:AA", Code: "AA", Name: "Alcoa Corporation"},
		{ID: "US:QQQ", Code: "QQQ", Name: "Invesco QQQ Trust, Series 1"},
	})
	ids := func(ts []market.Ticker) (s []string) {
		for _, t := range ts {
			s = append(s, t.Symbol)
		}
		return s
	}
	for _, c := range []struct {
		q    string
		n    int
		want []string
	}{
		{"btc", 10, []string{"BTCUSDT", "US:BTC", "WBTCUSDT"}},
		{"nq", 10, []string{"CME:NQ", "CME:MNQ"}},
		{"MNQ", 10, []string{"CME:MNQ"}},
		{"es", 10, []string{"ESUSDT", "CME:ES", "CME:MES", "US:NTES"}}, // not SERIES nor TechnologiES
		{"纳指", 10, []string{"CME:NQ", "CME:MNQ", "US:QQQ", "US:TQQQ", "US:SQQQ"}},
		{"苹果", 10, []string{"US:AAPL"}},
		{"阿里", 10, []string{"US:BABA"}},
		// Apple Inc. and Apple Hospitality start with the word, the popular
		// first; the ETF holds it further in.
		{"apple", 10, []string{"US:AAPL", "US:APLE", "US:AAPY"}},
		{"aapl", 10, []string{"US:AAPL", "US:AAPY"}},
		// Of the codes starting with A, the popular, then the shortest.
		{"a", 6, []string{"US:A", "US:AAPL", "US:AMZN", "US:AMD", "US:AVGO", "US:ARM"}},
		{"snap", 10, []string{"US:SNAP"}},
		// By pinyin, typed with the input method off: initials anywhere,
		// spelling from a syllable on; codes holding it come after.
		{"ywd", 10, []string{"US:NVDA"}},
		{"yingweida", 10, []string{"US:NVDA"}},
		{"weida", 10, []string{"US:NVDA"}},
		{"pg", 10, []string{"US:AAPL", "US:FXI"}}, // 苹果, then 中国大盘股 (zgdPG)
		{"albb", 10, []string{"US:BABA"}},
		{"nz", 10, []string{"CME:NQ", "CME:MNQ", "US:QQQ", "US:TQQQ", "US:SQQQ"}},
		{"wxnz", 10, []string{"CME:MNQ"}},
		{"ai", 10, []string{"US:XOM", "US:ABNB"}}, // 埃克森美孚, 爱彼迎; not 百度's bAIdu
		{"", 10, nil},
	} {
		if got := ids(searchAll(c.q, pairs, market.Futures, stocks, nil, c.n)); !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
}

// yahooApp is testApp showing hourly NQ bars on the 0.25 tick.
func yahooApp(sym, iv string, ivMs int64) *application {
	a := testApp()
	a.open(sym, iv)
	bars := fakeBars(600, ivMs)
	for i := range bars {
		b := &bars[i]
		for _, p := range []*float64{&b.O, &b.H, &b.L, &b.C} {
			*p = float64(int(*p*4)) / 4
		}
	}
	a.loading, a.bars, a.atStart, a.stream = false, bars, true, live
	return a
}

// A future reads as its code and what it is, with its exchange and how late
// it comes; its prices take its tick's decimals; its icon is a letter, not a
// coin of Binance's to look up.
func TestFutureOnTheChart(t *testing.T) {
	var spawned int
	a := yahooApp("CME:NQ", "1h", 3_600_000)
	a.set.Watch = []string{"CME:NQ", "CME:MNQ"} // no coins of Binance's to show
	a.spawn = func(func()) { spawned++ }
	tt := newTester(a, true)
	for _, want := range []string{" 纳指 E-mini", "  ·  1小时  ·  CME · 晚 10 分钟", "晚 10 分"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q on the chart", want)
		}
	}
	if tt.HasText("实时") {
		t.Fatal("ten minutes late, and the status says live")
	}
	if got := a.priceText("CME:NQ", 29737.5); got != "29737.50" {
		t.Fatalf("NQ at %s", got)
	}
	if a.icons.listing || a.icons.urls != nil || spawned != 0 {
		t.Fatalf("looked for a coin icon for NQ: listing %v, %d started", a.icons.listing, spawned)
	}
	if base, quote := a.names("CME:MNQ"); base != "MNQ" || quote != "" || a.after("CME:MNQ") != " 微型纳指" {
		t.Fatalf("MNQ reads %q %q %q", base, quote, a.after("CME:MNQ"))
	}
	if a.volumeUnit("CME:NQ") != "手" || a.volumeUnit("US:AAPL") != "股" || a.volumeUnit("BTCUSDT") != "BTC" {
		t.Fatal("volume units")
	}
	shot(t, tt, "future")
}

// A stock's day lines open its sessions, at 9:30 New York time, whatever the
// chart's zone; a future's at 18:00 the evening before.
func TestSessionLines(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	day := func(d int, h, m int) int64 { return time.Date(2026, 10, d, h, m, 0, 0, ny).UnixMilli() }
	var bars []market.Bar
	for d := 26; d <= 28; d++ {
		for k := range 7 { // 9:30 … 15:30
			bars = append(bars, market.Bar{T: day(d, 9, 30) + int64(k)*3_600_000})
		}
	}
	a := testApp()
	a.symbol = "US:AAPL"
	a.set.Chart.Zone = "Asia/Shanghai"
	got := dayBreaks(bars, 0, len(bars)-1, 3_600_000, a.dayOf())
	if !slices.Equal(got, []dayBreak{{7, 0}, {14, 0}}) {
		t.Fatalf("stock: %v", got)
	}
	// Hourly NQ from Tuesday 15:00 to Wednesday 3:00, no 17:00 hour.
	bars = nil
	for h := day(27, 15, 0); h <= day(28, 3, 0); h += 3_600_000 {
		if time.UnixMilli(h).In(ny).Hour() != 17 {
			bars = append(bars, market.Bar{T: h})
		}
	}
	a.symbol = "CME:NQ"
	if got := dayBreaks(bars, 0, len(bars)-1, 3_600_000, a.dayOf()); len(got) != 1 || time.UnixMilli(bars[got[0].i].T).In(ny).Hour() != 18 {
		t.Fatalf("future: %v", got)
	}
}

// The watchlist's quotes come from both: Binance's pairs on its stream, the
// rest from Yahoo, each asked for once.
func TestByFeed(t *testing.T) {
	got := byFeed([]string{"CME:NQ", "BTCUSDT", "US:AAPL", "ETHUSDT"})
	if len(got) != 2 || !slices.Equal(got[0], []string{"BTCUSDT", "ETHUSDT"}) || !slices.Equal(got[1], []string{"CME:NQ", "US:AAPL"}) {
		t.Fatalf("%v", got)
	}
	a := testApp()
	if _, ok := a.feedOf("CME:MNQ").(market.Yahoo); !ok {
		t.Fatal("MNQ from Binance")
	}
	if _, ok := a.feedOf("BTCUSDT").(market.Binance); !ok {
		t.Fatal("BTCUSDT from Yahoo")
	}
}

// What Yahoo found shows in the search with the prices it came with; picking
// a stock puts it on the watchlist and the chart.
func TestSearchFindsStocksAndFutures(t *testing.T) {
	a := testApp()
	a.usFound["apple"] = []market.Instrument{{ID: "US:AAPL", Code: "AAPL", Ticker: "AAPL", Name: "Apple Inc."}}
	a.usNames["US:AAPL"] = "Apple Inc."
	a.quotes["US:AAPL"] = market.Ticker{Symbol: "US:AAPL", Open: 347.1, Last: 343.83}
	if got := a.priceText("US:AAPX", 42.2); got != "42.20" { // not looked up yet: cents
		t.Fatalf("AAPX at %s", got)
	}
	tt := newTester(a, true)
	a.query = "apple"
	tt.Frame()
	tt.Frame()
	if !tt.HasText(" 苹果") || !tt.HasText("-0.94%") || !tt.HasText("343.83") {
		t.Fatal("Apple is not in the results with its move")
	}
	shot(t, tt, "search-stock")
	click(t, tt, "AAPL 苹果")
	if a.symbol != "US:AAPL" || a.set.Watch[0] != "US:AAPL" || a.query != "" {
		t.Fatalf("after picking Apple: showing %s, watch %v", a.symbol, a.set.Watch)
	}
	a.query = "微型"
	tt.Frame()
	tt.Frame()
	if !tt.HasText(" 微型纳指") || !tt.HasText(" 微型标普") {
		t.Fatal("the micro futures are not found by name")
	}
}

func TestCountsDown(t *testing.T) {
	a := testApp()
	for _, c := range []struct {
		sym  string
		ivMs int64
		want bool
	}{{"BTCUSDT", 86_400_000, true}, {"CME:NQ", 3_600_000, true}, {"CME:NQ", 86_400_000, false}, {"US:AAPL", 604_800_000, false}} {
		a.symbol = c.sym
		if got := a.countsDown(c.ivMs); got != c.want {
			t.Errorf("%s every %dms: counts down %v", c.sym, c.ivMs, got)
		}
	}
}

// burst is a feed whose quotes all come at once, then nothing until ctx ends,
// as Yahoo's every ten seconds.
type burst struct{ market.Feed }

func (burst) Watch(ctx context.Context, syms []string, fn func(market.Ticker)) error {
	for _, s := range syms {
		fn(market.Ticker{Symbol: s, Open: 1, Last: 2})
	}
	<-ctx.Done()
	return ctx.Err()
}

// Every quote of a burst is passed on within half a second, not only the first.
func TestFollowPassesEveryQuote(t *testing.T) {
	prevFlush := followFlushDelay
	followFlushDelay = 20 * time.Millisecond
	t.Cleanup(func() { followFlushDelay = prevFlush })
	got := make(chan map[string]market.Ticker, 10)
	a := testApp()
	a.quotes = map[string]market.Ticker{}
	a.post = func(f func()) { f(); got <- maps.Clone(a.quotes) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.follow(ctx, burst{}, []string{"CME:NQ", "CME:MNQ", "US:AAPL"})
	select {
	case q := <-got:
		if len(q) != 3 {
			t.Fatalf("passed on %v", q)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("nothing passed on")
	}
}

// A future's chart chooses its hours, ETH or RTH: RTH reloads the bars from
// a feed in the regular hours and says so in the legend; days have no such
// choice; a coin's chart has no buttons.
func TestSessionButtons(t *testing.T) {
	a := yahooApp("CME:NQ", "1h", 3_600_000)
	a.spawn = func(f func()) {}
	tt := newTester(a, true)
	if !tt.HasText("ETH") || !tt.HasText("RTH") || tt.HasText(" · RTH") {
		t.Fatal("no ETH and RTH buttons, or RTH said before it is chosen")
	}
	gen := a.gen
	click(t, tt, "RTH")
	tt.Frame()
	if !a.set.FuturesRTH || a.gen == gen || !a.loading {
		t.Fatalf("RTH chosen: setting %v, reloaded %v", a.set.FuturesRTH, a.gen != gen)
	}
	if y, ok := a.barFeed("CME:NQ").(market.Yahoo); !ok || !y.RTH {
		t.Fatal("the bars come from a feed of every hour")
	}
	a.loading, a.bars = false, fakeBars(600, 3_600_000)
	a.quotes["CME:NQ"] = market.Ticker{Symbol: "CME:NQ", Open: 29900, Last: 29677.75}
	tt.Frame()
	if !tt.HasText(" · RTH") {
		t.Fatal("the legend does not say RTH")
	}
	// After the regular hours the last bar is old: the top bar has the quote.
	if !tt.HasText("29,677.75") {
		t.Fatal("the top bar shows the regular hours' last close, not the price now")
	}
	shot(t, tt, "future-rth")
	a.open("CME:NQ", "1d")
	a.loading, a.bars = false, fakeBars(600, 86_400_000)
	tt.Frame()
	if tt.HasText(" · RTH") || a.rth() {
		t.Fatal("days in the regular hours")
	}
	a.open("BTCUSDT", "1h")
	tt.Frame()
	if tt.HasText("RTH") {
		t.Fatal("RTH on a coin's chart")
	}
}

// usHours are a US stock's 4-hour bars of Friday 2026-12-04, opening at
// opens (New York time), the last closing at last.
func usHours(t *testing.T, last float64, opens ...int) []market.Bar {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	var bars []market.Bar
	for _, hm := range opens {
		at := time.Date(2026, 12, 4, hm/100, hm%100, 0, 0, ny).UnixMilli()
		bars = append(bars, market.Bar{T: at, O: 320, H: 321, L: 315, C: 318, V: 1})
	}
	bars[len(bars)-1].C = last
	return bars
}

// After the regular session a US stock's price is its close, the one the
// watchlist and the after-hours line count from: not its last hour's,
// which leaves out the closing auction, nor an after-hours bar's. During
// the session the chart's newest bar is fresher than the quote.
func TestUSStockPriceAfterTheClose(t *testing.T) {
	a := yahooApp("US:AVGO", "4h", 4*3_600_000)
	a.set.Chart.WatchDetail = true
	a.quotes["US:AVGO"] = market.Ticker{Symbol: "US:AVGO", Open: 344.08, Last: 317.18}
	post := extState{q: market.ExtQuote{Session: market.SessionPost, Price: 312.20, Base: 317.18}, ok: true, asked: time.Now()}
	for _, c := range []struct {
		name string
		eth  bool
		ext  extState
		bars []market.Bar
		want float64
	}{
		{"after hours", false, post, usHours(t, 316.91, 930, 1330), 317.18},
		{"after hours with ETH", true, post, usHours(t, 312.20, 400, 800, 1200, 1600), 317.18},
		{"an after-hours bar, its quote not yet asked", true, extState{asked: time.Now()}, usHours(t, 312.20, 400, 800, 1200, 1600), 317.18},
		{"the regular session", false, extState{asked: time.Now()}, usHours(t, 316.91, 930, 1330), 316.91},
	} {
		a.set.StocksETH, a.ext["US:AVGO"], a.bars = c.eth, c.ext, c.bars
		if last, _, _, ok, _ := a.lastPrice(); !ok || last != c.want {
			t.Errorf("%s: %v, want %v", c.name, last, c.want)
		}
	}
	a.set.StocksETH, a.ext["US:AVGO"], a.bars = false, post, usHours(t, 316.91, 930, 1330)
	tt := newTester(a, true)
	if !tt.HasText("317.18") || !tt.HasText("盘后") {
		t.Fatalf("the detail after hours: %v", tt.Texts())
	}
}

// tickFeed has bars for Klines, then streams ticks and ends the feed.
type tickFeed struct {
	market.Feed
	bars, ticks []market.Bar
	stop        context.CancelFunc
}

func (f tickFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	return slices.Clone(f.bars), nil
}

func (f tickFeed) Stream(ctx context.Context, _, _ string, fn func(market.Bar, bool, int64)) error {
	for _, b := range f.ticks {
		fn(b, false, 0)
	}
	f.stop()
	return ctx.Err()
}

// The chart's stream keeps the watchlist's quote of its market in step
// during the regular session; after hours the quote keeps the close.
func TestStreamKeepsTheQuote(t *testing.T) {
	a := yahooApp("US:AVGO", "4h", 4*3_600_000)
	stream := func(ticks ...market.Bar) {
		ctx, cancel := context.WithCancel(context.Background())
		a.feed(ctx, a.share, tickFeed{bars: usHours(t, 318, 930), ticks: ticks, stop: cancel}, "US:AVGO", "4h", false)
	}
	a.quotes["US:AVGO"] = market.Ticker{Symbol: "US:AVGO", Open: 344.08, Last: 319}
	a.ext["US:AVGO"] = extState{asked: time.Now()}
	old, now := usHours(t, 318.5, 930, 1330)[0], usHours(t, 320.25, 930, 1330)[1]
	stream(old, now)
	if q := a.quotes["US:AVGO"]; q.Last != 320.25 || q.Open != 344.08 {
		t.Fatalf("during the session: %+v", q)
	}
	if last, _, _, _, _ := a.lastPrice(); last != 320.25 {
		t.Fatalf("the chart's price %v, the watchlist's 320.25", last)
	}

	a.quotes["US:AVGO"] = market.Ticker{Symbol: "US:AVGO", Open: 344.08, Last: 317.18}
	a.ext["US:AVGO"] = extState{q: market.ExtQuote{Session: market.SessionPost, Price: 312.20, Base: 317.18}, ok: true, asked: time.Now()}
	stream(usHours(t, 316.91, 930, 1330)[1])
	a.set.StocksETH = true
	stream(usHours(t, 312.20, 400, 800, 1200, 1600)[3])
	if q := a.quotes["US:AVGO"]; q.Last != 317.18 {
		t.Fatalf("after hours the quote became %v", q.Last)
	}
}
