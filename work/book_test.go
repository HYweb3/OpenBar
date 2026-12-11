package main

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// fakeBooks streams the same book every 10ms.
type fakeBooks struct{ book *market.Book }

func (f fakeBooks) StreamBook(ctx context.Context, _ string, fn func(*market.Book)) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			fn(f.book)
		}
	}
}

// bookApp streams BTCUSDT's book around 80,000: within ±0.5% of the mid 7
// bid and 2 asked, and an ask of 50 at 81,000, the wall.
func bookApp(t *testing.T) (a *application, tt *ui.Tester, drain func(cond func() bool)) {
	a = testApp()
	// The book streamer timestamps samples on receipt. Align the fixture bars with that exchange clock.
	shift := time.Now().Truncate(time.Hour).UnixMilli() - a.bars[len(a.bars)-1].T
	for i := range a.bars {
		a.bars[i].T += shift
	}
	book := &market.Book{Bids: map[float64]float64{79990: 6, 79900: 1, 79500: 0.5}, Asks: map[float64]float64{80010: 2, 81000: 50}}
	a.booksOf = func(sym string) (bookStreamer, bool) { return fakeBooks{book}, sym == "BTCUSDT" }
	posts := make(chan func(), 256)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	t.Cleanup(func() {
		for _, f := range a.books {
			f.stop()
		}
	})
	tt = newTester(a, true)
	drain = func(cond func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !cond() {
			select {
			case f := <-posts:
				f()
				tt.Frame()
			case <-deadline:
				t.Fatal("timed out waiting for the book")
			}
		}
	}
	return a, tt, drain
}

// A tab not shown keeps recording what its charts read from streams with no
// history: the book behind 盘口不平衡, and the liquidations behind 爆仓. Shown
// again, the record goes back to before it was hidden.
func TestHiddenTabKeepsItsStreams(t *testing.T) {
	a, tt, drain := bookApp(t)
	a.booksOf = func(sym string) (bookStreamer, bool) {
		return fakeBooks{&market.Book{Bids: map[float64]float64{79990: 6}, Asks: map[float64]float64{80010: 2}}}, sym == "BTCUSDT.P"
	}
	feed := fakeLiqs{make(chan market.ForceOrder)}
	a.liqsOf = func(sym string) (liqSource, bool) { return feed, binancePerp(sym) }
	t.Cleanup(func() {
		for _, f := range a.liqs {
			f.stop()
		}
	})
	a.on(a.activeCell(), func() { a.open("BTCUSDT.P", "1m") })
	for _, key := range []string{"obi", "liq"} {
		k, _ := kindOf(key)
		a.addIndicator(k)
	}
	tt.Frame()
	book, liqs := a.books["BTCUSDT.P"], a.liqs["BTCUSDT.P"]
	if book == nil || liqs == nil {
		t.Fatalf("the chart streams no book (%v) or liquidations (%v)", book != nil, liqs != nil)
	}
	drain(func() bool { return book.rev > 0 })

	quickTab(a)
	a.on(a.activeCell(), func() { a.open("ETHUSDT", "1m") })
	tt.Frame()
	tt.Frame()
	if a.books["BTCUSDT.P"] != book || a.liqs["BTCUSDT.P"] != liqs {
		t.Fatal("hiding the tab stopped its chart's book or liquidations")
	}
	drain(func() bool { return !a.activeCell().loading })
	visible := a.activeCell().dataRevision
	before := visible.Peek()
	bookRevision := book.rev
	feed.in <- market.ForceOrder{Symbol: "BTCUSDT.P", T: time.Now().UnixMilli(), Price: 80000, Qty: 2}
	drain(func() bool { return book.rev > bookRevision && liqs.rev > 0 })
	if after := visible.Peek(); after != before {
		t.Fatalf("hidden streams changed the visible chart revision: %d -> %d", before, after)
	}
	if len(liqs.list) != 1 || liqs.list[0].Notional != 160000 {
		t.Fatalf("hidden chart did not record liquidation: %+v", liqs.list)
	}
	click(t, tt, "显示标签 BTC")
	if a.books["BTCUSDT.P"] != book || a.liqs["BTCUSDT.P"] != liqs {
		t.Fatal("showing the tab again started its streams over")
	}
}

// The panel of a market that streams its book shows it from the stream,
// polling nothing, its wall named and its row marked; closed, the stream
// stops.
func TestOrderBookStreams(t *testing.T) {
	a, tt, drain := bookApp(t)
	click(t, tt, "工具")
	click(t, tt, "盘口深度")
	if !a.set.OrderBook || a.books["BTCUSDT"] == nil {
		t.Fatalf("panel %v, books %v", a.set.OrderBook, a.books)
	}
	drain(func() bool { return len(a.ob.Book.Bids) > 0 })
	tt.Frame()
	if b := a.ob.Book; b.Bids[0].Price != 79990 || b.Asks[0].Price != 80010 || b.Bids[2].Total != 7.5 || a.ob.Loading {
		t.Fatalf("panel's book %+v, loading %v", b, a.ob.Loading)
	}
	f := a.books["BTCUSDT"]
	if len(f.walls) != 1 || f.walls[0].bid || f.walls[0].qty != 50 || math.Abs(f.walls[0].price-81000) > 1e-6 {
		t.Fatalf("walls %+v, a wall at least %v", f.walls, f.wall)
	}
	if !tt.HasText(lang.T("卖墙")) || !tt.HasText(a.commaPrice("BTCUSDT", 81000)) {
		t.Fatal("the panel does not name the wall")
	}
	shot(t, tt, "book-panel")
	click(t, tt, "关闭盘口深度")
	if len(a.books) != 0 {
		t.Fatal("the book streams on with the panel closed")
	}
}

// The imbalance kind streams its chart's book with the panel closed, and
// each bar has the imbalance's EMA at its end: a steady 5/9. A market that
// does not stream its book greys it out.
func TestOBIKind(t *testing.T) {
	a, tt, drain := bookApp(t)
	ind := addKind(t, tt, a, "obi")
	if a.books["BTCUSDT"] == nil {
		t.Fatal("the imbalance does not stream the book")
	}
	n := len(a.bars)
	drain(func() bool { return !math.IsNaN(a.seriesFor(ind).at(0, n-1)) })
	if got := a.seriesFor(ind).at(0, n-1); math.Abs(got-5.0/9) > 1e-9 {
		t.Fatalf("imbalance %v, want 5/9", got)
	}
	if !math.IsNaN(a.seriesFor(ind).at(0, n-2)) {
		t.Fatal("a bar from before the book streamed has an imbalance")
	}
	tt.Frame()
	if !tt.HasText(lang.F("盘口记录自 %s，币安不提供历史盘口", time.UnixMilli(a.books["BTCUSDT"].since).Format("15:04"))) {
		t.Fatal("the legend does not say the book is recorded from now")
	}
	shot(t, tt, "book-obi")

	a.booksOf = func(string) (bookStreamer, bool) { return nil, false }
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("obi")
	tt.Frame()
	if !tt.HasText(lang.T("盘口不平衡") + " · " + lang.T("需要实时盘口：只支持币安现货和永续")) {
		t.Fatal("OBI is not greyed out for a market that does not stream its book")
	}
}

// findWalls: rows a footprint row high, a wall at least 4 × the median and
// the 90th percentile.
func TestFindWalls(t *testing.T) {
	b := &market.Book{Bids: map[float64]float64{99.5: 1, 99.2: 1, 98: 1, 97: 9}, Asks: map[float64]float64{100.1: 1, 100.4: 2, 101: 1, 102: 1}}
	wall, walls := findWalls(b, 1)
	// Bid rows 100 (99.5 and 99.2): 2, 98: 1, 97: 9; ask rows 100 (100.1
	// and 100.4): 3, 101: 1, 102: 1. The median 2, the 90th percentile 9.
	if wall != 9 || len(walls) != 1 || walls[0] != (bookWall{price: 97, qty: 9, bid: true}) {
		t.Fatalf("wall %v: %+v", wall, walls)
	}
}

func TestOBIClockGapsAndRollover(t *testing.T) {
	a := testApp()
	a.interval = "1m"
	f := new(bookFeed)
	for i := range obiKeep + 2 {
		f.add([]obiPoint{{t: int64(i) * 1000, v: float64(i)}})
	}
	last := int64(obiKeep+1) * 1000
	f.add([]obiPoint{{last, 0.5}, {last + 120000, 0.7}})
	bars := []market.Bar{{T: -59999}, {T: last}, {T: last + 60000}, {T: last + 120000}}
	values := []float64{-1, -1, -1, -1}
	calcOBI(a, bars, f, nil, [][]float64{values})
	if values[0] != -1 || values[1] != 0.5 || values[2] != -1 || values[3] != 0.7 {
		t.Fatalf("expired, repeated, missing, resumed readings: %v", values)
	}
}
