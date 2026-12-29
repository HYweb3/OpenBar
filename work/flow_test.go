package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// addKind adds the kind keyed key from the list of indicators, as the user
// does: searching for it and pressing Enter.
func addKind(t *testing.T, tt *ui.Tester, a *application, key string) *indicator {
	t.Helper()
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type(key)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ind := a.indicators[len(a.indicators)-1]; ind.Kind != key {
		t.Fatalf("searching %q added %q", key, ind.Kind)
	}
	return &a.indicators[len(a.indicators)-1]
}

// barTrades is the tape's trades by the open time of the bar they are in.
func barTrades(tape *fakeTape, ivMs int64) map[int64][]market.Trade {
	out := map[int64][]market.Trade{}
	for _, tr := range tape.trades {
		open := tr.T - tr.T%ivMs
		out[open] = append(out[open], tr)
	}
	return out
}

// The order flow kinds come from the footprint's trades with no footprint
// chart: adding CVD, the session VWAP and the big trades brings the trades
// in, says so in the legend meanwhile, and then each has the values its
// formula gives on the tape's trades.
func TestFlowKindsFromTrades(t *testing.T) {
	a, tt, tape, drain := footprintApp(t)
	cvd := addKind(t, tt.Tester, a, "cvd")
	vwap := addKind(t, tt.Tester, a, "svwap")
	big := addKind(t, tt.Tester, a, "bigtrades")
	big.Params[0] = 1.5
	if a.fp == nil {
		t.Fatal("no trades coming for the order flow kinds")
	}
	if !tt.HasText(lang.T("载入成交中…")) {
		t.Fatal("the legend does not say the trades are coming")
	}
	newest := tape.trades[len(tape.trades)-1].T // streamed, the rest paged back
	drain(func() bool { return a.fp.complete(a.fp.need.Load(), a.intervalMs()) && a.fp.newest == newest })
	tt.Frame()
	if tt.HasText(lang.T("载入成交中…")) {
		t.Fatal("still loading with every trade in")
	}
	shot(t, tt.Tester, "flow-kinds")

	n := len(a.bars)
	byBar := barTrades(tape, a.intervalMs())
	last := a.bars[n-1]
	var delta, q, pq, p2q float64
	for _, tr := range tape.trades {
		if tr.Buy {
			delta += tr.Qty
		} else {
			delta -= tr.Qty
		}
		if tr.T >= last.T-last.T%dayMs {
			q, pq, p2q = q+tr.Qty, pq+tr.Price*tr.Qty, p2q+tr.Price*tr.Price*tr.Qty
		}
	}
	s := a.seriesFor(cvd)
	if got := s.at(0, n-1); math.Abs(got-delta) > 1e-9 {
		t.Fatalf("CVD %v, want %v", got, delta)
	}
	if got := s.at(0, 0); got != 0 {
		t.Fatalf("CVD on the first bar, which had no trades: %v", got)
	}
	want := pq / q
	sd := math.Sqrt(p2q/q - want*want)
	s = a.seriesFor(vwap)
	if got := s.at(0, n-1); math.Abs(got-want) > 1e-6 {
		t.Fatalf("VWAP %v, want %v", got, want)
	}
	if got := s.at(3, n-1) - s.at(0, n-1); math.Abs(got-2*sd) > 1e-6 {
		t.Fatalf("+2σ is VWAP %+v, want %+v", got, 2*sd)
	}
	// The newest bar's biggest buy is its first 1.9 bought, worth over 1.5
	// times the session's average.
	var biggest market.Trade
	for _, tr := range byBar[last.T] {
		if tr.Buy && tr.Qty > biggest.Qty {
			biggest = tr
		}
	}
	s = a.seriesFor(big)
	if got := s.at(0, n-1); got != biggest.Price || s.at(2, n-1) != biggest.Price*biggest.Qty {
		t.Fatalf("big buy %v worth %v, want %v at %v", got, s.at(2, n-1), biggest.Price, biggest.Qty)
	}
	big.Params[0] = 5
	if s = a.seriesFor(big); !math.IsNaN(s.at(0, n-1)) {
		t.Fatalf("1.9 is not 5 times the average trade, but %v is big", s.at(0, n-1))
	}

	// Taken off the chart, the trades stop.
	a.indicators = nil
	tt.Frame()
	if a.fp != nil {
		t.Fatal("the trades keep coming with no order flow kind shown")
	}
}

// A market with no trades greys the order flow kinds out in the list and
// says why.
func TestFlowKindsNeedTrades(t *testing.T) {
	a := testApp()
	a.tradesOf = func(string) (tradeFeed, bool) { return nil, false }
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("cvd")
	tt.Frame()
	if !tt.HasText(lang.T("累计成交量差") + " · " + lang.T("当前品种没有逐笔成交数据")) {
		t.Fatal("CVD is not greyed out for a market without trades")
	}
}

// The z-score compares a bar with the bars before it only, by their sample
// standard deviation: lib/engine/analytics.ts's samples.
func TestVolumeZScore(t *testing.T) {
	vols := func(vs ...float64) []market.Bar {
		b := fakeBars(len(vs), 60_000)
		for i, v := range vs {
			b[i].V = v
		}
		return b
	}
	var spike []float64
	for i := range 10 {
		spike = append(spike, map[bool]float64{true: 11, false: 9}[i%2 == 1])
	}
	out := values(t, "volz", vols(append(spike, 20)...), 10, 3)
	if want := 10 / math.Sqrt(10.0/9); math.Abs(out[0][10]-want) > 1e-9 || out[1][10] != out[0][10] {
		t.Fatalf("the spike: z %v, flagged %v, want %v", out[0][10], out[1][10], want)
	}
	if !math.IsNaN(out[1][9]) {
		t.Fatalf("9 or 11 flagged: %v", out[1][9])
	}
	out = values(t, "volz", vols(1, 2, 3, 4, 5), 20, 3)
	for i, z := range out[0] {
		if !math.IsNaN(z) {
			t.Fatalf("bar %d has a z-score with %d bars before it", i, i)
		}
	}
	if out = values(t, "volz", vols(5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5), 10, 3); out[0][11] != 0 {
		t.Fatalf("a flat baseline: %v", out[0][11])
	}
}

// A divergence needs both moves big enough: the price two ticks, the CVD a
// tenth of the volume traded meanwhile.
func TestDivergence(t *testing.T) {
	for _, c := range []struct {
		price, cvd, vol float64
		want            int
	}{
		{-3, 20, 100, 1}, {3, -20, 100, -1}, {3, 20, 100, 0},
		{-1, 20, 100, 0}, {-3, 5, 100, 0}, {-3, 20, 0, 0},
	} {
		if got := divergence(c.price, c.cvd, c.vol, 1); got != c.want {
			t.Errorf("price %+v, CVD %+v of %v: %d, want %d", c.price, c.cvd, c.vol, got, c.want)
		}
	}
}

// Gate's trades are brought for the last 7 days at most, whatever the bars,
// and the chart says so where it goes back further; Binance's, with its
// archive, are not cut.
func TestGateTradesReach(t *testing.T) {
	last := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		sym   string
		short bool
	}{{"GATE:BTC_USDT.P", true}, {"BTCUSDT", false}} {
		a := testApp()
		a.symbol, a.interval, a.set.Chart.Type = c.sym, "1d", "footprint"
		a.bars = nil
		for i := 299; i >= 0; i-- {
			a.bars = append(a.bars, market.Bar{T: last.AddDate(0, 0, -i).UnixMilli(), O: 1, H: 2, L: 1, C: 1, V: 1})
		}
		a.plotW, a.view.spacing = 1000, 60
		need, short := a.tradesNeed()
		if short != c.short || c.short != (need == last.AddDate(0, 0, 1-7).UnixMilli()) {
			t.Errorf("%s: back to %s, short %v", c.sym, time.UnixMilli(need).UTC(), short)
		}
	}
	fp := newFootprint(0, 1)
	if fp.shortHint() != "" {
		t.Error("said to be short when it is not")
	}
	if fp.short = true; fp.shortHint() == "" {
		t.Error("nothing said of trades cut short")
	}
}
