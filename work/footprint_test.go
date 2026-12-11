package main

import (
	"context"
	"image"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func footprintRow(b *fpBar, key int64) fpRow {
	b.seal()
	i, found := b.cellAt(key)
	if !found {
		return fpRow{}
	}
	return b.cells[i].fpRow
}

func TestFootprintAggregates(t *testing.T) {
	const iv = 60_000
	bars := []market.Bar{{T: 0}, {T: iv}, {T: 2 * iv}}
	fp := newFootprint(0, 10)
	fp.add([]market.Trade{
		{T: iv + 5, Price: 100, Qty: 1, Buy: true},
		{T: iv + 6, Price: 109.99, Qty: 2, Buy: false}, // the same row as 100
		{T: iv + 7, Price: 100, Qty: 0.5, Buy: true},
		{T: 2*iv - 1, Price: 110, Qty: 3, Buy: false}, // the bar's last ms, the row above
		{T: 2 * iv, Price: 110, Qty: 4, Buy: true},    // the next bar's first
		{T: 5*iv + 1, Price: 120, Qty: 1, Buy: true},  // past the bars loaded
		{T: -iv - 1, Price: 90, Qty: 1, Buy: true},    // before them
	}, bars, iv)
	b := fp.bars[iv]
	if footprintRow(b, 10) != (fpRow{Bid: 2, Ask: 1.5}) || footprintRow(b, 11) != (fpRow{Bid: 3}) || b.Buy != 1.5 || b.Sell != 5 {
		t.Fatalf("bar at %d: %+v", iv, b)
	}
	if footprintRow(fp.bars[2*iv], 11) != (fpRow{Ask: 4}) || fp.bars[5*iv] == nil || fp.bars[-2*iv] == nil || len(fp.bars) != 4 {
		t.Fatalf("bars %v", fp.bars)
	}
}

// A bar shows only once every trade from its open on is in.
func TestFootprintComplete(t *testing.T) {
	const iv = 60_000
	fp := newFootprint(0, 1)
	if fp.complete(iv, iv) {
		t.Fatal("complete before any trade")
	}
	fp.cover(iv + 30) // the stream's first trade, half a bar in
	if fp.complete(iv, iv) || !fp.complete(2*iv, iv) {
		t.Fatal("anchored mid bar: that bar complete or the next not")
	}
	fp.cover(iv) // a trade at the open itself: another may precede it in the same ms
	if fp.complete(iv, iv) {
		t.Fatal("complete with the open's ms reached")
	}
	fp.cover(iv - 1)
	if !fp.complete(iv, iv) {
		t.Fatal("incomplete with the bar before reached")
	}
	fp.openHole(3*iv + 10) // the stream dropped
	fp.openHole(4*iv + 10) // and again, before the first gap filled
	if !fp.complete(2*iv, iv) || fp.complete(3*iv, iv) || fp.complete(5*iv, iv) {
		t.Fatal("a hole's bars")
	}
	fp.closeHole()
	if fp.complete(3*iv, iv) {
		t.Fatal("complete with one hole still open")
	}
	fp.closeHole()
	if !fp.complete(3*iv, iv) || !fp.complete(5*iv, iv) {
		t.Fatal("incomplete with the holes filled")
	}
}

func TestFootprintLevels(t *testing.T) {
	b := &fpBar{rows: map[int64]fpRow{
		100: {Bid: 1, Ask: 2},
		101: {Bid: 2, Ask: 9}, // bought 9 against 1 sold a row below: buy imbalance
		102: {Bid: 6, Ask: 1}, // sold 6, against 1 bought a row above
		103: {Bid: 0, Ask: 1},
		105: {Bid: 1, Ask: 0},
	}}
	lv, poc := b.levels(1)
	if len(lv) != 5 || lv[poc].key != 101 {
		t.Fatalf("levels %+v, poc %d", lv, poc)
	}
	hot := map[int64][2]bool{}
	for _, l := range lv {
		hot[l.key] = [2]bool{l.buyHot, l.sellHot}
	}
	if hot[101] != [2]bool{true, false} || hot[102] != [2]bool{false, true} || hot[100] != [2]bool{} || hot[103] != [2]bool{} || hot[105] != [2]bool{} {
		t.Fatalf("imbalances %v", hot)
	}
	// Two rows a level: 100-101, 102-103, 104-105.
	lv, poc = b.levels(2)
	if len(lv) != 3 || lv[0].fpRow != (fpRow{Bid: 3, Ask: 11}) || lv[1].fpRow != (fpRow{Bid: 6, Ask: 2}) || lv[2].key != 52 || poc != 0 {
		t.Fatalf("merged %+v, poc %d", lv, poc)
	}
}

func TestRowStep(t *testing.T) {
	for _, c := range []struct{ tick, price, want float64 }{
		{0.01, 90000, 10}, {0.01, 3000, 0.5}, {0.00001, 0.4, 0.00005}, {0, 90000, 10},
	} {
		if got := rowStep(c.tick, c.price); math.Abs(got-c.want) > c.want*1e-9 {
			t.Errorf("rowStep(%v, %v) = %v, want %v", c.tick, c.price, got, c.want)
		}
	}
}

// fakeTape is a market's trades, ids 1 on, every trade feed method serving
// them: the stream sends the newest, then waits.
type fakeTape struct {
	mu     sync.Mutex
	trades []market.Trade
	asked  int
}

func (f *fakeTape) page(lo, hi int64) []market.Trade {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	var out []market.Trade
	for _, t := range f.trades {
		if t.ID >= lo && t.ID < hi {
			out = append(out, t)
		}
	}
	return out
}

// pages is how many pages were asked for.
func (f *fakeTape) pages() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

func (f *fakeTape) TradesBefore(_ context.Context, _ string, before int64) ([]market.Trade, error) {
	return f.page(before-1000, before), nil
}

func (f *fakeTape) TradesFrom(_ context.Context, _ string, from int64) ([]market.Trade, error) {
	return f.page(from, from+1000), nil
}

func (f *fakeTape) DayTrades(context.Context, string, int64, func(market.Trade)) error {
	return market.ErrNoArchive
}

func (f *fakeTape) StreamTrades(ctx context.Context, _ string, fn func(market.Trade)) error {
	f.mu.Lock()
	last := f.trades[len(f.trades)-1]
	f.mu.Unlock()
	fn(last)
	<-ctx.Done()
	return ctx.Err()
}

// tapeFor is 200 trades in each of the last n bars, spread over each bar's
// range, every third bought.
func tapeFor(bars []market.Bar, n int) *fakeTape {
	f := &fakeTape{}
	id := int64(1)
	for _, b := range bars[len(bars)-n:] {
		for j := range 200 {
			f.trades = append(f.trades, market.Trade{ID: id, T: b.T + int64(j)*1000,
				Price: b.L + (b.H-b.L)*float64(j*37%200)/200, Qty: 0.1 + float64(j%7)*0.3, Buy: j%3 == 0})
			id++
		}
	}
	return f
}

// droppingTape's first connection sends trade 1000 and drops; the next
// sends 2500 and 2501 and stays.
type droppingTape struct {
	fakeTape
	conns int
}

func (f *droppingTape) StreamTrades(ctx context.Context, _ string, fn func(market.Trade)) error {
	f.conns++
	if f.conns == 1 {
		fn(f.trades[999])
		return context.DeadlineExceeded
	}
	fn(f.trades[2499])
	fn(f.trades[2500])
	<-ctx.Done()
	return ctx.Err()
}

// A dropped stream's missed trades are asked for up to the next
// connection's first, and its hole closes once they are in.
func TestStreamTradesFillsDrops(t *testing.T) {
	tape := &droppingTape{}
	for id := int64(1); id <= 3000; id++ {
		tape.trades = append(tape.trades, market.Trade{ID: id, T: id, Price: 100, Qty: 1})
	}
	var mu sync.Mutex
	fp := newFootprint(0, 1)
	bars := []market.Bar{{T: 0}}
	deliver := func(trades []market.Trade, then func(*footprint)) {
		mu.Lock()
		defer mu.Unlock()
		fp.add(trades, bars, 60_000)
		if then != nil {
			then(fp)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	anchor := make(chan market.Trade, 1)
	go streamTrades(ctx, tape, "BTCUSDT", spotTradePace, anchor, deliver)
	if a := <-anchor; a.ID != 1000 {
		t.Fatalf("anchor %d", a.ID)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		sold, holes := 0.0, fp.holes
		if b := fp.bars[0]; b != nil {
			sold = b.Sell
		}
		mu.Unlock()
		if sold == 1502 && holes == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sold %v (want 1502: 1000, 1001-2499, 2500, 2501), holes %d", sold, holes)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Binance answering 429 holds every chart's trade requests for as long as
// it asks, not the second a failed request waits.
func TestThrottleHoldsPace(t *testing.T) {
	b := market.Binance{HTTP: &http.Client{Transport: tradingViewTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"120"}},
			Body: io.NopCloser(strings.NewReader(`{"code":-1003}`))}, nil
	})}}
	_, err := b.TradesBefore(context.Background(), "BTCUSDT", 5000)
	if err == nil {
		t.Fatal("no error for a 429")
	}
	pace := &pacer{every: time.Millisecond}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	retry := time.Second
	backoff(ended, err, &retry, pace)
	pace.mu.Lock()
	held := time.Until(pace.next)
	pace.mu.Unlock()
	if held < 119*time.Second {
		t.Fatalf("requests held %v after a 429 asking for 120s", held)
	}
}

// footprintApp is testApp with its trades on a fake tape, handed to the
// main thread through posts, which drain runs.
type footprintTester struct {
	*ui.Tester
	app *application
}

// A frame commits fixture edits to the same subscription and paint paths as chart input.
func (t *footprintTester) Frame() {
	t.app.syncChart()
	t.app.publishUI()
	t.app.cell.repaintData()
	t.Tester.Frame()
}

func footprintApp(t *testing.T) (a *application, tt *footprintTester, tape *fakeTape, drain func(cond func() bool)) {
	a = testApp()
	tape = tapeFor(a.bars, 8)
	a.tradesOf = func(sym string) (tradeFeed, bool) { return tape, sym == "BTCUSDT" }
	posts := make(chan func(), 256)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	t.Cleanup(func() {
		for _, c := range a.cells {
			if c.fp != nil {
				c.fp.stop()
			}
		}
	})
	tt = &footprintTester{newTester(a, true), a}
	drain = func(cond func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !cond() {
			select {
			case f := <-posts:
				f()
				tt.Frame()
			case <-deadline:
				t.Fatal("timed out waiting for the trades")
			}
		}
	}
	return a, tt, tape, drain
}

// plotDiff counts the pixels that differ between two frames in the candles'
// pane, below the legend.
func plotDiff(a *application, x, y *image.RGBA) int {
	n := 0
	left, top := int(chartLeft(a)), int(chartTop(a))+60
	for py := top; py < top+int(a.plotH)-90; py++ {
		for px := left; px < left+int(a.plotW); px++ {
			if x.RGBAAt(px, py) != y.RGBAAt(px, py) {
				n++
			}
		}
	}
	return n
}

// Picking 足迹图 keeps the zoom, pages the trades back from the stream's
// first, and draws each bar in sight as its footprint once all of its
// trades are in; bars missing trades stay candles.
func TestFootprintChart(t *testing.T) {
	a, tt, _, drain := footprintApp(t)
	before := a.view.spacing
	click(t, tt.Tester, "图表类型")
	click(t, tt.Tester, "足迹图")
	if a.set.Chart.Type != "footprint" || a.view.spacing != before {
		t.Fatalf("picked: type %q, spacing %v from %v", a.set.Chart.Type, a.view.spacing, before)
	}
	a.view.spacing = 96
	tt.Frame()
	drain(func() bool { return a.fp != nil && a.fp.complete(a.fp.need.Load(), a.intervalMs()) })
	tt.Frame()
	if tt.HasText(lang.T("足迹图载入成交中…")) {
		t.Fatal("still loading with every trade in")
	}
	shot(t, tt.Tester, "footprint-dark")
	drawn := tt.Image()

	// The same bars, their trades not all in: candles.
	since := a.fp.since
	a.fp.since = math.MaxInt64
	tt.Frame()
	if d := plotDiff(a, drawn, tt.Image()); d < 2000 {
		t.Fatalf("the footprint differs from candles in %d pixels", d)
	}
	if !tt.HasText(lang.T("足迹图载入成交中…")) {
		t.Fatal("no word of the trades coming")
	}
	a.fp.since = since

	// Wide bars write the quantities: a thousand times them reads otherwise.
	scaleFootprint(a.fp, 1000)
	tt.Frame()
	if d := plotDiff(a, drawn, tt.Image()); d == 0 {
		t.Fatal("wide bars draw no numbers")
	}
	scaleFootprint(a.fp, 0.001)
}

// scaleFootprint multiplies every quantity in the footprint by f.
func scaleFootprint(fp *footprint, f float64) {
	for _, b := range fp.bars {
		b.seal()
		for i := range b.cells {
			b.cells[i].Bid *= f
			b.cells[i].Ask *= f
		}
		b.Buy, b.Sell = b.Buy*f, b.Sell*f
	}
}

// Bars 12 to 56 DIPs wide draw each price's sold and bought as bars, with
// no numbers; narrower ones are candles, with word to zoom in.
func TestFootprintNarrow(t *testing.T) {
	a, tt, _, drain := footprintApp(t)
	a.set.Chart.Type = "footprint"
	a.view.spacing = 30
	tt.Frame()
	drain(func() bool { return a.fp != nil && a.fp.complete(a.fp.need.Load(), a.intervalMs()) })
	tt.Frame()
	if tt.HasText(lang.T("放大后显示足迹")) || tt.HasText(lang.T("足迹图载入成交中…")) {
		t.Fatalf("hint at 30 DIPs: %v", tt.Texts())
	}
	shot(t, tt.Tester, "footprint-narrow")
	narrow := tt.Image()
	since := a.fp.since
	a.fp.since = math.MaxInt64
	tt.Frame()
	if d := plotDiff(a, narrow, tt.Image()); d < 500 {
		t.Fatalf("30 DIP bars differ from candles in %d pixels", d)
	}
	a.fp.since = since
	// Bars only, scaled to the bar's most: a thousand times every quantity
	// draws the same.
	scaleFootprint(a.fp, 1000)
	tt.Frame()
	if d := plotDiff(a, narrow, tt.Image()); d != 0 {
		t.Fatalf("numbers drawn at 30 DIPs: %d pixels changed with the quantities", d)
	}

	a.view.spacing = 8
	tt.Frame()
	tiny := tt.Image()
	a.fp.since = math.MaxInt64
	tt.Frame()
	if d := plotDiff(a, tiny, tt.Image()); d != 0 {
		t.Fatalf("8 DIP bars differ from candles in %d pixels", d)
	}
	if !tt.HasText(lang.T("放大后显示足迹")) {
		t.Fatal("no word to zoom in")
	}
}

func TestFootprintLight(t *testing.T) {
	a, tt, _, drain := footprintApp(t)
	tt.SetDark(false)
	a.set.Chart.Type = "footprint"
	a.view.spacing = 150
	tt.Frame()
	drain(func() bool { return a.fp != nil && a.fp.complete(a.fp.need.Load(), a.intervalMs()) })
	tt.Frame()
	shot(t, tt.Tester, "footprint-light-wide")
}

// The backfill reaches back only as far as the bars in sight, and on as
// the chart scrolls back.
func TestFootprintBackfillFollowsView(t *testing.T) {
	a := testApp()
	tape := tapeFor(a.bars, 40) // 8000 trades, 8 pages
	a.tradesOf = func(string) (tradeFeed, bool) { return tape, true }
	posts := make(chan func(), 256)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	a.set.Chart.Type = "footprint"
	a.view.spacing = 96
	tt := newTester(a, true)
	defer func() { a.fp.stop() }()
	settle := func() {
		quiet := time.After(1500 * time.Millisecond)
		for {
			select {
			case f := <-posts:
				f()
				tt.Frame()
			case <-quiet:
				return
			}
		}
	}
	settle()
	need := a.fp.need.Load()
	if a.fp.since >= need || a.fp.since == math.MinInt64 {
		t.Fatalf("since %d, need %d: not stopped at the bars in sight", a.fp.since, need)
	}
	a.view.offset -= 20 // twenty bars back
	a.syncChart()
	tt.Frame()
	if a.fp.need.Load() >= need {
		t.Fatal("need did not move back")
	}
	settle()
	if a.fp.since >= a.fp.need.Load() {
		t.Fatalf("since %d, need %d: not caught up", a.fp.since, a.fp.need.Load())
	}
}

// A market without trades: the menu's item off, with why, and a chart left
// on the footprint says so over candles.
func TestFootprintUnsupported(t *testing.T) {
	a := testApp()
	a.tradesOf = func(string) (tradeFeed, bool) { return nil, false }
	tt := newTester(a, true)
	click(t, tt, "图表类型")
	info, ok := tt.AccessNamed(lang.T("足迹图"))
	if !ok || !info.Disabled {
		t.Fatalf("menu item: %+v, %v", info, ok)
	}
	tt.Click(lang.T("足迹图"))
	tt.Frame()
	if a.set.Chart.Type != "" {
		t.Fatalf("picked %q", a.set.Chart.Type)
	}
	a.typeMenu = false
	a.set.Chart.Type = "footprint"
	a.save()
	tt.Frame()
	if a.fp != nil || !tt.HasText(lang.T("足迹图目前只支持币安现货和永续")) {
		t.Fatalf("fp %v, hint shown %v", a.fp, tt.HasText(lang.T("足迹图目前只支持币安现货和永续")))
	}
}

// dayTape is a tape whose days have archives, all but noArchive's.
type dayTape struct {
	fakeTape
	noArchive map[int64]bool
	days      []int64 // the archives asked for
}

func (f *dayTape) DayTrades(_ context.Context, _ string, day int64, fn func(market.Trade)) error {
	f.mu.Lock()
	f.days = append(f.days, day)
	trades := f.trades
	f.mu.Unlock()
	if f.noArchive[day] {
		return market.ErrNoArchive
	}
	for _, t := range trades {
		if t.T >= day && t.T < day+dayMs {
			fn(t)
		}
	}
	return nil
}

const fillDay = 20_000 * dayMs // a UTC day's start: the stream's first trade is 6h into it

// tapeOfDays is a trade every 30s from two days before fillDay to 6h into it.
func tapeOfDays() *dayTape {
	f := &dayTape{noArchive: map[int64]bool{}}
	for i, at := int64(0), fillDay-2*dayMs; at < fillDay+6*3_600_000; i, at = i+1, at+30_000 {
		f.trades = append(f.trades, market.Trade{ID: i + 1, T: at, Price: 100 + float64(i%17), Qty: 0.5 + float64(i%5), Buy: i%3 == 0})
	}
	return f
}

// fillFrom runs the stream and the backfill on tf until every trade of the
// hourly bars from need on is in, and returns the footprint they made.
func fillFrom(t *testing.T, tf tradeFeed, need int64) *footprint {
	t.Helper()
	var mu sync.Mutex
	fp := newFootprint(0, 1)
	bars := []market.Bar{{T: fillDay - 3*dayMs}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deliver := func(trades []market.Trade, then func(*footprint)) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		fp.add(trades, bars, 3_600_000)
		if then != nil {
			then(fp)
		}
	}
	fp.need.Store(need)
	pace := &pacer{}
	fill := &fpFill{tf: tf, sym: "BTCUSDT", pace: pace, step: 1, ivMs: 3_600_000, dayIv: true, need: &fp.need, wake: fp.wake, deliver: deliver}
	anchor := make(chan market.Trade, 1)
	go streamTrades(ctx, tf, "BTCUSDT", pace, anchor, deliver)
	go fill.run(ctx, anchor)
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		done := fp.complete(need, 3_600_000)
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the bars from %d did not fill in: since %d", need, fp.since)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(fpFlushEvery + 50*time.Millisecond) // the stream's batch
	mu.Lock()
	defer mu.Unlock()
	cancel()
	out := newFootprint(0, 1)
	out.since, out.bars = fp.since, fp.bars
	return out
}

// sameBars fails unless fp's bars from need on are those of every trade.
func sameBars(t *testing.T, fp *footprint, trades []market.Trade, need int64) {
	t.Helper()
	want := newFootprint(0, 1)
	want.add(trades, []market.Bar{{T: fillDay - 3*dayMs}}, 3_600_000)
	for open, w := range want.bars {
		if open < need {
			continue
		}
		g := fp.bars[open]
		w.seal()
		if g != nil {
			g.seal()
		}
		if g == nil || len(g.cells) != len(w.cells) || math.Abs(g.Buy-w.Buy) > 1e-6 || math.Abs(g.Sell-w.Sell) > 1e-6 {
			t.Fatalf("bar %d: %+v, want %+v", open, g, w)
		}
		for i, r := range w.cells {
			got := g.cells[i]
			if got.key != r.key || math.Abs(got.Bid-r.Bid) > 1e-6 || math.Abs(got.Ask-r.Ask) > 1e-6 {
				t.Fatalf("bar %d row %d: %+v, want %+v", open, i, got, r)
			}
		}
	}
}

// The days before the stream's come from their archives, the newest first:
// only the stream's own day is paged, and every trade counts once.
func TestFootprintArchivesPastDays(t *testing.T) {
	tape := tapeOfDays()
	need := fillDay - 2*dayMs + 3*3_600_000
	fp := fillFrom(t, tape, need)
	sameBars(t, fp, tape.trades, need)
	if n := tape.pages(); n > fpPagesAhead { // its 720 trades' page, and those asked for ahead with it
		t.Fatalf("%d pages asked for, want the stream's day's one and %d ahead", n, fpPagesAhead-1)
	}
	tape.mu.Lock()
	defer tape.mu.Unlock()
	if len(tape.days) != 2 || tape.days[0] != fillDay-dayMs && tape.days[1] != fillDay-dayMs {
		t.Fatalf("archives asked for %v", tape.days)
	}
}

// A day not archived yet is paged back instead, and the archived day
// before it follows on.
func TestFootprintUnarchivedDayIsPaged(t *testing.T) {
	tape := tapeOfDays()
	tape.noArchive[fillDay-dayMs] = true
	need := fillDay - 2*dayMs + 3*3_600_000
	fp := fillFrom(t, tape, need)
	sameBars(t, fp, tape.trades, need)
	if n := tape.pages(); n < 3 { // the day's 2880 trades
		t.Fatalf("%d pages asked for: the unarchived day not paged", n)
	}
}

// An archived day counts as in only once the trades in reach it: one that
// came before the day between them did leaves that day's bars, and its own,
// incomplete.
func TestFootprintIslandsWaitForTheGap(t *testing.T) {
	const h = 3_600_000
	bars := []market.Bar{{T: fillDay - 3*dayMs}}
	day := func(from int64) map[int64]*fpBar {
		f := newFootprint(0, 1)
		f.count(market.Trade{T: from + h, Price: 100, Qty: 1, Buy: true}, from+h)
		return f.bars
	}
	fp := newFootprint(0, 1)
	fp.cover(fillDay + 5*h) // the stream's day paged back to 05:00
	fp.add([]market.Trade{{T: fillDay - dayMs + h, Price: 100, Qty: 7}}, bars, h)
	fp.merge(fpIsland{from: fillDay - 2*dayMs, to: fillDay - dayMs}, day(fillDay-2*dayMs))
	if fp.complete(fillDay-2*dayMs+h, h) || fp.complete(fillDay-dayMs+h, h) || fp.complete(fillDay+h, h) {
		t.Fatal("bars past the gap complete")
	}
	fp.merge(fpIsland{from: fillDay - dayMs, to: fillDay}, day(fillDay-dayMs))
	if fp.complete(fillDay+h, h) || fp.complete(fillDay-dayMs+h, h) {
		t.Fatal("the day before the stream's complete before the pages reach it")
	}
	if b := fp.bars[fillDay-dayMs+h]; b.Sell != 0 || b.Buy != 1 {
		t.Fatalf("the archived bar kept the paged trade: %+v", b)
	}
	// The pages reach past midnight; their trades from before it are the
	// archive's already.
	fp.add([]market.Trade{{T: fillDay - 1, Price: 100, Qty: 3}, {T: fillDay + 1, Price: 100, Qty: 2}}, bars, h)
	fp.cover(fillDay - 1)
	if fp.since != fillDay-2*dayMs-1 || !fp.complete(fillDay-2*dayMs, h) {
		t.Fatalf("since %d: not carried over both days", fp.since)
	}
	if fp.bars[fillDay-h] != nil || fp.bars[fillDay].Sell != 2 {
		t.Fatal("a paged trade counted twice, or the stream's day's lost")
	}
}

// slowTape answers each page after a while, counting how many are asked
// for at once.
type slowTape struct {
	fakeTape
	at, most atomic.Int32
}

func (f *slowTape) TradesBefore(ctx context.Context, sym string, before int64) ([]market.Trade, error) {
	f.most.Store(max(f.most.Load(), f.at.Add(1)))
	defer f.at.Add(-1)
	time.Sleep(30 * time.Millisecond)
	return f.fakeTape.TradesBefore(ctx, sym, before)
}

// The pages are asked for several at once, so a slow answer does not hold
// up those after it; they are counted in order all the same.
func TestFootprintPagesAhead(t *testing.T) {
	slow := &slowTape{}
	slow.trades = tapeOfDays().trades
	fp := fillFrom(t, slow, fillDay-2*dayMs) // every day paged: no archives
	sameBars(t, fp, slow.trades, fillDay-2*dayMs)
	if m := slow.most.Load(); m < 2 {
		t.Fatalf("at most %d page asked for at once", m)
	}
}

func TestFootprintRetainsRequestedHistory(t *testing.T) {
	fp := newFootprint(0, 1)
	for day := int64(1); day <= 20; day++ {
		at := day * dayMs
		fp.count(market.Trade{T: at, ID: day, Price: 100, Qty: 1}, at)
		fp.newest = at
	}
	fp.cover(math.MinInt64)
	fp.trim(5 * dayMs)
	if len(fp.bars) != 16 || !fp.complete(5*dayMs, dayMs) || fp.complete(4*dayMs, dayMs) {
		t.Fatal("lost the requested older day or reported an evicted one complete")
	}
	fp.trim(20 * dayMs)
	floor := int64(20-fpCacheDays) * dayMs
	if len(fp.bars) != fpCacheDays+1 {
		t.Fatalf("retained %d daily bars", len(fp.bars))
	}
	fp.cover(math.MinInt64)
	if fp.complete(floor-dayMs, dayMs) {
		t.Fatal("late backfill marked evicted history complete")
	}
	var anchor market.Trade
	fp.resume = func(t market.Trade) { anchor = t }
	fp.resumeBefore(floor - dayMs)
	if anchor.T != floor || anchor.ID != floor/dayMs {
		t.Fatalf("resumed at %+v", anchor)
	}
}
