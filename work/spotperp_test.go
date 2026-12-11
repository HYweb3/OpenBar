package main

import (
	"math"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

// lib/engine/spotPerpCvd.ts's samples: spot and perpetual flow kept apart
// in quote notional, a late trade in its own second, the perpetual's price
// first, six hours kept.
func TestSpotPerpBars(t *testing.T) {
	var s spotPerp
	s.add([]market.Trade{tr(100, 5, true, 1_000)}, false)
	s.add([]market.Trade{tr(100, 3, false, 1_200), tr(100, 1, true, 2_100)}, true)
	if len(s.bars) != 2 || s.bars[0].spot != 500 || s.bars[0].perp != -300 || s.bars[1].perp != 100 {
		t.Fatalf("bars %+v", s.bars)
	}
	s = spotPerp{}
	s.add([]market.Trade{tr(100, 0.1, true, 1_000), tr(100, 0.1, true, 3_000)}, false)
	s.add([]market.Trade{tr(100, 0.05, false, 2_500)}, true)
	if len(s.bars) != 3 || s.bars[1].t != 2_000 || s.bars[1].perp != -5 {
		t.Fatalf("a late trade: %+v", s.bars)
	}
	s = spotPerp{}
	s.add([]market.Trade{tr(101, 1, true, 1_000)}, true)
	s.add([]market.Trade{tr(99, 1, true, 1_100)}, false)
	if s.bars[0].price != 101 {
		t.Fatalf("price %v, want the perpetual's", s.bars[0].price)
	}
	s = spotPerp{}
	for i := range int64(spKeep + 5) {
		s.add([]market.Trade{tr(1, 1, true, i*1000)}, false)
	}
	if len(s.bars) != spKeep || s.bars[0].t != 5_000 {
		t.Fatalf("%d bars from %d", len(s.bars), s.bars[0].t)
	}
}

// A market leads with half again the other's net flow; a side a tenth of
// the larger's is noise; only the window counts.
func TestSummarizeSpotPerp(t *testing.T) {
	bar := func(t int64, spot, perp float64) spBar { return spBar{t: t, spot: spot, perp: perp} }
	for _, c := range []struct {
		bars      []spBar
		leader    int
		none, div bool
	}{
		{[]spBar{bar(0, 900, 100)}, 1, false, false},
		{[]spBar{bar(0, 100, 900)}, -1, false, false},
		{[]spBar{bar(0, 500, 450)}, 0, false, false},
		{[]spBar{bar(0, 500, -400)}, 0, false, true},
		{[]spBar{bar(0, 500, -40)}, 1, false, false},
		{nil, 0, true, false},
		{[]spBar{bar(0, 1000, 0), bar(spWindowMs*2, 5, -5)}, 0, false, true},
	} {
		s := summarizeSpotPerp(c.bars, spWindowMs)
		if s.leader != c.leader || s.none != c.none || s.diverging != c.div {
			t.Errorf("%+v: %+v", c.bars, s)
		}
	}
}

// The kind streams the paired market's trades beside the chart's own, and
// draws both CVDs, saying who leads.
func TestSpotPerpKind(t *testing.T) {
	a, tt, tape, drain := footprintApp(t)
	a.tradesOf = func(sym string) (tradeFeed, bool) { return tape, sym == "BTCUSDT" || sym == "BTCUSDT.P" }
	ind := addKind(t, tt.Tester, a, "spcvd")
	drain(func() bool {
		return a.sp != nil && len(a.sp.bars) > 0 && a.sp.bars[0].spotVol > 0 && a.sp.bars[0].perpVol > 0
	})
	if a.sp.paired != "BTCUSDT.P" {
		t.Fatalf("paired with %s", a.sp.paired)
	}
	last := tape.trades[len(tape.trades)-1]
	v := last.Price * last.Qty
	if !last.Buy {
		v = -v
	}
	n := len(a.bars)
	s := a.seriesFor(ind)
	if math.Abs(s.at(0, n-1)-v) > 1e-6 || math.Abs(s.at(1, n-1)-v) > 1e-6 || !math.IsNaN(s.at(0, n-2)) {
		t.Fatalf("CVDs %v, %v, want %v each", s.at(0, n-1), s.at(1, n-1), v)
	}
	if got := formatVolume(-142860.76); got != "-142.86K" { // the pane's values, a net sold
		t.Fatalf("a net sold reads %s", got)
	}
	a.on(a.activeCell(), func() { a.fp.streamed([]market.Trade{tr(last.Price, 50, true, last.T+1000)}) })
	tt.Frame()
	if !tt.HasText(lang.F("近 5 分钟%s · %s · 记录自 %s", lang.T("现货领先"), lang.T("同向"), timeOf(a.sp.since))) {
		t.Fatal("the legend does not say spot leads")
	}
	shot(t, tt.Tester, "spot-perp")
	a.indicators = nil
	tt.Frame()
	if a.sp != nil {
		t.Fatal("the paired market streams on with the kind gone")
	}
}

func timeOf(ms int64) string { return time.UnixMilli(ms).Format("15:04") }
