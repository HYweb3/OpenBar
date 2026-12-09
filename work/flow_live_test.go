package main

import (
	"math"
	"net/http"
	"os"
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
