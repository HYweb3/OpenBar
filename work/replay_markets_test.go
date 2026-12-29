package main

import (
	"testing"

	"candle/lang"
	"candle/market"
)

// A replay has the charts of other markets go along: each shows its own
// bars that had closed by the replay's time, never one still forming, and
// none of the replay's trades, at another market's prices. A step on any
// chart, and the way out, are of them all.
func TestReplaySyncsOtherMarkets(t *testing.T) {
	a, quarters, _ := syncApp("3h")
	tt := newTester(a, true)
	qc, eth := a.cells[0], a.cells[2]
	whole := eth.bars
	q := len(quarters) - 16 // in sight, to click on
	for quarters[q].T%hourMs != 0 {
		q++
	}
	pickReplay(t, tt, a, qc, q)
	if eth.replay.lead != qc {
		t.Fatalf("ETH follows %v", eth.replay.lead)
	}
	check := func() {
		t.Helper()
		at := qc.bars[len(qc.bars)-1].T + quarterMs
		n := len(eth.bars)
		if last := eth.bars[n-1]; last != whole[n-1] || last.T+hourMs > at || whole[n].T+hourMs <= at {
			t.Fatalf("at %d ETH shows %d bars, the last opening at %d", at, n, last.T)
		}
	}
	check()
	if !tt.HasText(lang.F("跟随 %s 图表回放", a.compareDisplayName("BTCUSDT")+" 15分")) {
		t.Fatalf("no follow bar naming BTC in %v", tt.Texts())
	}
	n := len(eth.bars)
	for range 4 {
		a.on(eth, func() { a.replayStep(1) })
		check()
	}
	if len(eth.bars) != n+1 || qc.replay.cut != q+4 {
		t.Fatalf("an hour on: %d ETH bars, want %d; the quarters at %d, want %d", len(eth.bars), n+1, qc.replay.cut, q+4)
	}
	a.on(eth, func() { a.replayStep(-1) })
	check()

	a.on(qc, func() { a.replayOrder(1) })
	tt.Frame()
	if len(qc.replay.sim.Positions) != 1 || len(eth.paperHits) != 0 {
		t.Fatalf("positions %+v, tags on ETH %+v", qc.replay.sim.Positions, eth.paperHits)
	}
	shot(t, tt, "replay-sync-markets")

	a.on(eth, a.exitReplay)
	if qc.replay.active || eth.replay.active || len(eth.bars) != len(whole) {
		t.Fatalf("after the replay: %v %v, %d ETH bars", qc.replay.active, eth.replay.active, len(eth.bars))
	}
}

// In bars as long, two markets show the same times throughout, played too.
func TestReplaySyncSameInterval(t *testing.T) {
	a, _, hours := syncApp("3h")
	hc, eth := a.cells[1], a.cells[2]
	a.on(hc, func() { a.cutAt(len(hours) - 30) })
	for i := range 29 {
		if h, e := hc.bars[len(hc.bars)-1], eth.bars[len(eth.bars)-1]; h.T != e.T {
			t.Fatalf("step %d: BTC at %d, ETH at %d", i, h.T, e.T)
		}
		a.on(hc, func() { a.replayStep(1) })
	}
}

// Past a gap in the market replayed, a weekend say, the others stop where
// its last bar closed, showing nothing of what they traded through it.
func TestReplaySyncStopsAtGaps(t *testing.T) {
	a, _, hours := syncApp("3h")
	hc, eth := a.cells[1], a.cells[2]
	k := len(hours) - 100
	hc.bars = append(append([]market.Bar{}, hours[:k+1]...), hours[k+49:]...)
	a.on(hc, func() { a.cutAt(k) })
	if got := eth.bars[len(eth.bars)-1].T; got != hours[k].T {
		t.Fatalf("before the gap ETH is at %d, want %d", got, hours[k].T)
	}
	a.on(hc, func() { a.replayStep(1) })
	if got := eth.bars[len(eth.bars)-1].T; got != hours[k+49].T {
		t.Fatalf("after the gap ETH is at %d, want %d", got, hours[k+49].T)
	}
}

// Days of markets opening at different hours go by their date, either way.
func TestReplaySyncDays(t *testing.T) {
	const newYork = 14*hourMs + hourMs/2 // 9:30 in winter
	for _, lead := range []int{0, 1} {
		a, _, _ := syncApp("2h")
		btc, stock := a.cells[0], a.cells[1]
		for i, c := range []*cell{btc, stock} {
			a.on(c, func() { a.open([]string{"BTCUSDT", "ETHUSDT"}[i], "1d") })
			c.loading, c.atStart, c.stream, c.bars = false, true, live, fakeBars(100, dayMs)
		}
		for i := range stock.bars {
			stock.bars[i].T += newYork
		}
		a.on(a.cells[lead], func() { a.cutAt(50) })
		for i := range 5 {
			b, s := btc.bars[len(btc.bars)-1].T, stock.bars[len(stock.bars)-1].T
			if s-b != newYork {
				t.Fatalf("lead %d, step %d: BTC's day opens at %d, the stock's at %d", lead, i, b, s)
			}
			a.on(a.cells[lead], func() { a.replayStep(1) })
		}
	}
}

// The layout's menu tells other markets to keep out, which has them show
// their newest bars, and to go along again, with the active chart's replay
// if each has its own.
func TestReplaySyncSwitch(t *testing.T) {
	a, quarters, hours := syncApp("3h")
	qc, eth := a.cells[0], a.cells[2]
	whole := len(eth.bars)
	a.on(qc, func() { a.cutAt(len(quarters) - 40) })
	a.set.Sync.OwnReplay = true
	a.joinReplays()
	if eth.replay.active || len(eth.bars) != whole || !qc.replay.active {
		t.Fatalf("told to keep out: ETH replays %v, %d bars", eth.replay.active, len(eth.bars))
	}
	a.on(eth, func() { a.cutAt(whole - 90) })
	if eth.replay.lead != nil || qc.replay.lead != nil {
		t.Fatal("two replays apart follow one another")
	}
	a.setActive(2)
	a.set.Sync.OwnReplay = false
	a.joinReplays()
	if !eth.replay.active || eth.replay.lead != nil || qc.replay.lead != eth || a.cells[1].replay.lead != eth {
		t.Fatalf("joined: ETH's lead %v, BTC's %v and %v", eth.replay.lead, qc.replay.lead, a.cells[1].replay.lead)
	}
	at := eth.bars[len(eth.bars)-1].T
	if got := a.cells[1].bars[len(a.cells[1].bars)-1].T; got != at {
		t.Fatalf("the BTC hours are at %d, want %d of %d", got, at, len(hours))
	}
}

// A chart picking where to start goes along once another market's starts.
func TestReplaySyncWhilePicking(t *testing.T) {
	a, _, hours := syncApp("3h")
	hc, eth := a.cells[1], a.cells[2]
	a.on(eth, a.startPicking)
	a.on(hc, func() { a.cutAt(len(hours) - 10) })
	if eth.replay.picking || eth.replay.lead != hc {
		t.Fatalf("ETH picking %v, lead %v", eth.replay.picking, eth.replay.lead)
	}
}
