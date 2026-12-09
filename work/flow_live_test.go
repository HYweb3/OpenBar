package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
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

// microRecord is a line of a recording of what the detectors are fed: a
// batch of streamed trades, or the top of the book as the panel gets it.
type microRecord struct {
	Trades [][4]float64 `json:"t,omitempty"` // time, price, qty, 1 bought
	Bids   [][2]float64 `json:"b,omitempty"`
	Asks   [][2]float64 `json:"a,omitempty"`
}

// TestMicroLive records BTC perpetual's streamed trades and the top of its
// book for CANDLE_MICRO_MIN minutes (20 if unset) into CANDLE_MICRO_DUMP,
// for TestMicroReplay, and runs the detectors on them as the chart does.
// CANDLE_LIVE=1 turns it on.
func TestMicroLive(t *testing.T) {
	dump := os.Getenv("CANDLE_MICRO_DUMP")
	if os.Getenv("CANDLE_LIVE") == "" || dump == "" {
		t.Skip("CANDLE_LIVE or CANDLE_MICRO_DUMP is not set")
	}
	mins := 20
	if s := os.Getenv("CANDLE_MICRO_MIN"); s != "" {
		fmt.Sscan(s, &mins)
	}
	out, err := os.Create(dump)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	enc := json.NewEncoder(out)
	a, run := liveApp(t)
	a.start()
	a.open("BTCUSDT.P", "1m")
	run("1m bars", 30*time.Second, func() bool { return len(a.bars) > 0 && a.symbol == "BTCUSDT.P" && a.stream == live })
	k, _ := kindOf("micro")
	a.addIndicator(k)
	hooked := false
	var rev int64
	t0 := time.Now()
	run("the recording", time.Duration(mins+2)*time.Minute, func() bool {
		a.syncBooks()
		if fp := a.fp; fp != nil && !hooked {
			hooked = true
			next := fp.onStream
			fp.onStream = func(ts []market.Trade) {
				var r microRecord
				for _, x := range ts {
					r.Trades = append(r.Trades, [4]float64{float64(x.T), x.Price, x.Qty, map[bool]float64{true: 1}[x.Buy]})
				}
				enc.Encode(r)
				next(ts)
			}
		}
		if f := a.books["BTCUSDT.P"]; f != nil && f.rev != rev {
			rev = f.rev
			var r microRecord
			for _, l := range f.top.Bids {
				r.Bids = append(r.Bids, [2]float64{l.Price, l.Qty})
			}
			for _, l := range f.top.Asks {
				r.Asks = append(r.Asks, [2]float64{l.Price, l.Qty})
			}
			enc.Encode(r)
		}
		return time.Since(t0) > time.Duration(mins)*time.Minute
	})
	fp := a.fp
	t.Logf("%d minutes, %d trades streamed, rows of %v, average trade %.4f; the chart found %d", mins, fp.micro.n, fp.step, fp.micro.q/float64(fp.micro.n), len(fp.micro.events))
	tt := newTester(a, true)
	tt.Frame()
	shot(t, tt, "micro-live")
}

// TestMicroReplay runs the detectors over CANDLE_MICRO_REPLAY, a recording
// TestMicroLive made, with settings to compare, and checks each event a
// minute on: did the level hold, the price not trading 0.1% through it?
// Against a baseline: the last trade's price as such a level at the same
// moments.
func TestMicroReplay(t *testing.T) {
	path := os.Getenv("CANDLE_MICRO_REPLAY")
	if path == "" {
		t.Skip("CANDLE_MICRO_REPLAY is not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var recs []microRecord
	var tape []market.Trade
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r microRecord
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		recs = append(recs, r)
		for _, x := range r.Trades {
			tape = append(tape, market.Trade{T: int64(x[0]), Price: x[1], Qty: x[2], Buy: x[3] == 1})
		}
	}
	step := rowStep(0.1, tape[0].Price)
	mins := float64(tape[len(tape)-1].T-tape[0].T) / 60_000
	held := func(bid bool, price float64, at int64) (ok, seen bool) {
		i, _ := slices.BinarySearchFunc(tape, at+1, func(x market.Trade, t int64) int { return cmp.Compare(x.T, t) })
		for _, x := range tape[i:] {
			if x.T > at+60_000 {
				break
			}
			seen = true
			if bid && x.Price < price*0.999 || !bid && x.Price > price*1.001 {
				return false, true
			}
		}
		return true, seen
	}
	lastPrice := func(at int64) float64 {
		i, _ := slices.BinarySearchFunc(tape, at+1, func(x market.Trade, t int64) int { return cmp.Compare(x.T, t) })
		return tape[max(i-1, 0)].Price
	}
	t.Logf("%.1f minutes, %d trades, rows of %v", mins, len(tape), step)
	type variant struct {
		name string
		abs  absOptions
		ice  iceOptions
	}
	loose := absDefault
	loose.minRatio = 0.5
	looser := loose
	looser.minShare = 0.3
	loosest := looser
	loosest.minRatio = 0.25
	dust := iceDefault
	dust.minShown = 0
	shown3 := iceDefault
	shown3.minShown = 3
	for _, v := range []variant{{"Order Flow Screener's", absDefault, dust}, {"minShown 1 (default)", absDefault, iceDefault},
		{"minShown 3", absDefault, shown3}, {"absorption minRatio 0.5", loose, iceDefault}, {"absorption minRatio 0.5 minShare 0.3", looser, iceDefault},
		{"absorption minRatio 0.25 minShare 0.3", loosest, iceDefault}} {
		m := micro{abs: absorption{o: v.abs}, ice: icebergs{o: v.ice}}
		var top market.OrderBook
		var newest int64
		var events []microEvent
		for _, r := range recs {
			if len(r.Bids) > 0 || len(r.Asks) > 0 {
				top = market.OrderBook{}
				for _, l := range r.Bids {
					top.Bids = append(top.Bids, market.DepthLevel{Price: l[0], Qty: l[1]})
				}
				for _, l := range r.Asks {
					top.Asks = append(top.Asks, market.DepthLevel{Price: l[0], Qty: l[1]})
				}
				m.ice.onBook(top)
				if m.n >= iceWarmup {
					events = append(events, m.ice.evaluate(newest, m.q/float64(m.n))...)
				}
				continue
			}
			for _, x := range r.Trades {
				tr := market.Trade{T: int64(x[0]), Price: x[1], Qty: x[2], Buy: x[3] == 1}
				m.q, m.n, newest = m.q+tr.Qty, m.n+1, tr.T
				events = append(events, m.abs.onTrade(tr, step)...)
				if len(top.Bids) > 0 {
					m.ice.onTrade(tr, top)
				}
			}
		}
		var counts [2]struct{ n, checked, held, base int }
		for _, ev := range events {
			c := &counts[map[bool]int{true: 1}[ev.iceberg]]
			c.n++
			if ok, seen := held(ev.bid, ev.price, ev.time); seen {
				c.checked++
				if ok {
					c.held++
				}
				if ok, _ := held(ev.bid, lastPrice(ev.time), ev.time); ok {
					c.base++
				}
			}
		}
		for i, name := range []string{"absorption", "iceberg"} {
			c := counts[i]
			t.Logf("%s: %s %d (%.2f/min), held a minute %d of %d, baseline %d", v.name, name, c.n, float64(c.n)/mins, c.held, c.checked, c.base)
		}
		for i := 0; i < len(events) && i < 5; i++ {
			ev := events[i*len(events)/min(5, len(events))]
			ok, _ := held(ev.bid, ev.price, ev.time)
			t.Logf("  %s %v bid %v at %.1f: %.3f traded, shown %.3f, ratio %.1f; held %v",
				time.UnixMilli(ev.time).UTC().Format("15:04:05"), map[bool]string{true: "iceberg", false: "absorption"}[ev.iceberg], ev.bid, ev.price, ev.volume, ev.shown, ev.ratio, ok)
		}
	}
}

// TestSpotPerpLive follows BTC's spot and perpetual flow side by side for
// three minutes on the perpetual's 1-minute chart. CANDLE_LIVE=1 turns it
// on.
func TestSpotPerpLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	a, run := liveApp(t)
	a.start()
	a.open("BTCUSDT.P", "1m")
	run("1m bars", 30*time.Second, func() bool { return len(a.bars) > 0 && a.symbol == "BTCUSDT.P" && a.stream == live })
	k, _ := kindOf("spcvd")
	a.addIndicator(k)
	ind := &a.indicators[len(a.indicators)-1]
	t0 := time.Now()
	run("three minutes", 4*time.Minute, func() bool {
		if a.fp != nil {
			a.on(a.activeCell(), a.syncSpotPerp)
		}
		return time.Since(t0) > 3*time.Minute
	})
	s := a.sp
	var spotVol, perpVol float64
	for _, b := range s.bars {
		spotVol, perpVol = spotVol+b.spotVol, perpVol+b.perpVol
	}
	hint, _ := a.liveHint(k)
	t.Logf("%d seconds paired with %s: spot %s, perpetual %s traded; %s", len(s.bars), s.paired, formatVolume(spotVol), formatVolume(perpVol), hint)
	ser, n := a.seriesFor(ind), len(a.bars)
	for i := n - 4; i < n; i++ {
		t.Logf("%s spot CVD %s perpetual CVD %s", time.UnixMilli(a.bars[i].T).UTC().Format("15:04"), formatVolume(ser.at(0, i)), formatVolume(ser.at(1, i)))
	}
	if spotVol == 0 || perpVol == 0 || math.IsNaN(ser.at(0, n-1)) {
		t.Fatal("a market's flow is missing")
	}
	tt := newTester(a, true)
	tt.Frame()
	shot(t, tt, "spot-perp-live")
}
