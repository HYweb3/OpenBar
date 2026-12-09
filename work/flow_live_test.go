package main

import (
	"context"
	"math"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"candle/market"
)

// liveApp is the app against Binance, without a window, and run, which
// drains what the background work posts until done says so, or fails after
// d, syncing the chart's trades as each frame does.
func liveApp(t *testing.T) (a *application, run func(what string, d time.Duration, done func() bool)) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	queue := make(chan func(), 4096)
	a = newApplication(defaultSettings(), "", market.Binance{HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}},
		func(f func()) { queue <- f })
	run = func(what string, d time.Duration, done func() bool) {
		t.Helper()
		deadline := time.After(d)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for !done() {
			select {
			case f := <-queue:
				f()
			case <-tick.C:
				if len(a.bars) > 0 {
					a.syncFootprint()
				}
			case <-deadline:
				t.Fatalf("%s: not after %v", what, d)
			}
		}
	}
	return a, run
}

// TestFlowLive works the order flow kinds out of Binance's BTC spot trades
// on the 1-minute chart, from the start of the UTC day: every closed bar's
// trades must add up to its volume. CANDLE_LIVE=1 turns it on.
func TestFlowLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	a, run := liveApp(t)
	a.start()
	a.open("BTCUSDT", "1m")
	run("1m bars", 30*time.Second, func() bool { return len(a.bars) > 0 && a.interval == "1m" && a.stream == live })
	ids := map[string]int64{}
	for _, key := range []string{"cvd", "svwap", "bigtrades", "volz"} {
		k, _ := kindOf(key)
		a.addIndicator(k)
		ids[key] = a.indicators[len(a.indicators)-1].ID
	}
	t0 := time.Now()
	run("the day's trades", 10*time.Minute, func() bool {
		return a.fp != nil && a.fp.complete(a.fp.need.Load(), a.intervalMs())
	})
	fp, n := a.fp, len(a.bars)
	t.Logf("trades from %s UTC in after %v", time.UnixMilli(fp.need.Load()).UTC().Format("15:04"), time.Since(t0).Round(time.Second))
	ind := func(key string) *indicator {
		for i := range a.indicators {
			if a.indicators[i].ID == ids[key] {
				return &a.indicators[i]
			}
		}
		t.Fatalf("no %s", key)
		return nil
	}
	cvd, vwap, big, volz := a.seriesFor(ind("cvd")), a.seriesFor(ind("svwap")), a.seriesFor(ind("bigtrades")), a.seriesFor(ind("volz"))
	checked, worst, bigs, marks, hot := 0, 0.0, 0, 0, 0
	for i, b := range a.bars[:n-1] {
		fb := fp.bars[b.T]
		if !fp.complete(b.T, a.intervalMs()) || fb == nil {
			continue
		}
		checked++
		worst = max(worst, math.Abs(fb.Buy+fb.Sell-b.V)/b.V)
		if !math.IsNaN(big.at(0, i)) || !math.IsNaN(big.at(1, i)) {
			bigs++
		}
		if !math.IsNaN(cvd.at(1, i)) || !math.IsNaN(cvd.at(2, i)) {
			marks++
		}
		if !math.IsNaN(volz.at(1, i)) {
			hot++
		}
	}
	t.Logf("%d closed bars: volume off by %.2g at most; %d with big trades, %d divergences, %d volume anomalies", checked, worst, bigs, marks, hot)
	if checked < 10 || worst >= 0.005 { // as TestFootprintLive: aggregate trades and klines differ slightly
		t.Fatalf("%d bars checked, volume off by %v", checked, worst)
	}
	for i := n - 5; i < n; i++ {
		b := a.bars[i]
		fb := fp.bars[b.T]
		t.Logf("%s close %.2f  delta %+.3f trades %d  CVD %+.3f  VWAP %.2f ±σ %.2f  big buy %.2f sell %.2f  z %.2f",
			time.UnixMilli(b.T).UTC().Format("15:04"), b.C, fb.Buy-fb.Sell, fb.N, cvd.at(0, i),
			vwap.at(0, i), vwap.at(1, i)-vwap.at(0, i), big.at(0, i), big.at(1, i), volz.at(0, i))
	}
	if math.IsNaN(cvd.at(0, n-1)) || math.IsNaN(vwap.at(0, n-1)) {
		t.Fatal("no CVD or VWAP on the newest bar")
	}
	tt := newTester(a, true)
	tt.Frame()
	shot(t, tt, "flow-live")
	fp.stop()
}

// countBooks counts the books a streamer hands on, and the snapshots they
// came from: a gap takes another.
type countBooks struct {
	bookStreamer
	msgs, books, crossed atomic.Int64
}

func (c *countBooks) StreamBook(ctx context.Context, sym string, fn func(*market.Book)) error {
	var last *market.Book
	return c.bookStreamer.StreamBook(ctx, sym, func(b *market.Book) {
		c.msgs.Add(1)
		if b != last {
			last = b
			c.books.Add(1)
		}
		if bid, ask := bestOf(b); bid >= ask {
			c.crossed.Add(1)
		}
		fn(b)
	})
}

// TestBookLive streams Binance's BTC book, spot and perpetual, for the
// panel and the imbalance a minute each: every diff must follow on, the
// book never crossed. CANDLE_LIVE=1 turns it on.
func TestBookLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	for _, sym := range []string{"BTCUSDT", "BTCUSDT.P"} {
		t.Run(sym, func(t *testing.T) {
			a, run := liveApp(t)
			counts := map[string]*countBooks{}
			booksOf := a.booksOf
			a.booksOf = func(s string) (bookStreamer, bool) {
				bs, ok := booksOf(s)
				if !ok {
					return nil, false
				}
				if counts[s] == nil {
					counts[s] = &countBooks{bookStreamer: bs}
				}
				return counts[s], true
			}
			a.start()
			a.open(sym, "1m")
			run("1m bars", 30*time.Second, func() bool { return len(a.bars) > 0 && a.symbol == sym && a.stream == live })
			a.toggleOrderBook()
			k, _ := kindOf("obi")
			a.addIndicator(k)
			ind := &a.indicators[len(a.indicators)-1]
			t0 := time.Now()
			run("a minute of the book", 90*time.Second, func() bool {
				a.syncBooks()
				return time.Since(t0) > time.Minute
			})
			c, f := counts[sym], a.books[sym]
			secs := time.Since(t0).Seconds()
			t.Logf("%.1f messages/s, %d snapshots, crossed %d; book %d bids %d asks; best %.2f / %.2f",
				float64(c.msgs.Load())/secs, c.books.Load(), c.crossed.Load(), len(f.top.Bids), len(f.top.Asks), f.top.Bids[0].Price, f.top.Asks[0].Price)
			t.Logf("OBI on the newest bar %.3f, %d seconds sampled; wall ≥ %.3f: %d walls, nearest %+v",
				a.seriesFor(ind).at(0, len(a.bars)-1), len(f.obi), f.wall, len(f.walls), f.walls[:min(3, len(f.walls))])
			if c.msgs.Load() < 100 || c.books.Load() != 1 || c.crossed.Load() != 0 || a.ob.Err != "" {
				t.Fatalf("messages %d, snapshots %d, crossed %d, panel error %q", c.msgs.Load(), c.books.Load(), c.crossed.Load(), a.ob.Err)
			}
			tt := newTester(a, true)
			tt.Frame()
			shot(t, tt, "book-live-"+sym)
			a.toggleOrderBook()
			a.indicators = nil
			a.syncBooks()
		})
	}
}

// TestHeatmapLive records BTC perpetual's book behind its 1-minute candles
// for two minutes and times a frame with it. CANDLE_LIVE=1 turns it on.
func TestHeatmapLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	a, run := liveApp(t)
	a.start()
	a.open("BTCUSDT.P", "1m")
	run("1m bars", 30*time.Second, func() bool { return len(a.bars) > 0 && a.symbol == "BTCUSDT.P" && a.stream == live })
	k, _ := kindOf("heatmap")
	a.addIndicator(k)
	t0 := time.Now()
	run("two minutes of the book", 150*time.Second, func() bool {
		a.syncBooks()
		return time.Since(t0) > 2*time.Minute
	})
	f := a.books["BTCUSDT.P"]
	tt := newTester(a, true)
	tt.Frame()
	start := time.Now()
	for range 20 {
		tt.Frame()
	}
	frame := time.Since(start) / 20
	h := &f.heat
	nonzero := 0
	for _, q := range f.depth[len(f.depth)-1].q {
		if q > 0 {
			nonzero++
		}
	}
	t.Logf("%d columns of %d rows of %v (%d with orders in the newest), drawn %d rows, scale %.3f; a frame %v",
		len(f.depth), len(f.depth[len(f.depth)-1].q), f.step, nonzero, h.hi-h.lo+1, h.scale, frame.Round(time.Microsecond))
	if len(f.depth) < 100 {
		t.Fatalf("%d columns in two minutes", len(f.depth))
	}
	shot(t, tt, "heatmap-live")
}
