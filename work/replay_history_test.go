package main

import (
	"net/http"
	"slices"
	"testing"

	"candle/market"
)

// requireCut fails unless chart c shows the market's bars all in a row, at
// least before of them ahead of its newest, all[at], and nothing past it.
func requireCut(t *testing.T, c *cell, all []market.Bar, at, before int) {
	t.Helper()
	n := len(c.bars)
	if !c.replay.active || n <= before || n > at+1 || !slices.Equal(c.bars, all[at+1-n:at+1]) {
		t.Fatalf("replay %v: %d bars shown, want over %d, up to %+v", c.replay.active, n, before, all[at])
	}
	if full := c.replay.full; len(full) <= c.replay.cut || full[c.replay.cut] != all[at] {
		t.Fatalf("the cut is at %d of %d bars, not on %+v", c.replay.cut, len(full), all[at])
	}
}

// A replay on 15 minutes taken to 5, whose first page begins just before
// where it had got to, has the bars before that page come in front: the
// replay keeps its time, steps on from it, and shows the market whole once
// left.
func TestReplayFillsHistoryAfterTimeframe(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	fives := fakeBars(6000, hourMs/12)
	quarters := bucketed(fives, quarterMs)
	a.open("BTCUSDT", "15m")
	a.bars, a.loading, a.stream = quarters, false, live
	a.bin.HTTP = &http.Client{Transport: &klineServer{bars: fives, iv: "5m"}}
	tt := newTester(a, true)
	defer tt.Close()
	c := a.cell
	pickReplay(t, tt, a, c, len(quarters)-95)
	at := indexAtT(t, fives, quarters[c.replay.cut+1].T) - 1

	pickInterval(t, tt, "5分")
	a.spawn = func(f func()) { f() }
	barsCome(a, fives[len(fives)-300:])
	a.spawn = func(func()) {}
	tt.Frame()
	tt.Frame()
	requireCut(t, c, fives, at, 200)

	click(t, tt, "步进")
	requireCut(t, c, fives, at+1, 200)
	next := market.Bar{T: fives[len(fives)-1].T + hourMs/12, O: 1, H: 2, L: 0.5, C: 1.5}
	a.receiveBars(c.share, []market.Bar{next}, false)
	requireCut(t, c, fives, at+1, 200)
	click(t, tt, "退出回放")
	if n := len(c.bars) - 1; c.bars[n] != next || !slices.Equal(c.bars[:n], fives[len(fives)-n:]) {
		t.Fatalf("after the replay: %d bars, the newest %+v", len(c.bars), c.bars[n])
	}
}

// Panned left, a replay started on the timeframe it is on has older bars
// come too, the bars in sight staying where they are.
func TestReplayPansIntoHistory(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	hours := fakeBars(3000, hourMs)
	a.bars, a.atStart = hours[2400:], false
	a.bin.HTTP = &http.Client{Transport: &klineServer{bars: hours, iv: "1h"}}
	tt := newTester(a, true)
	defer tt.Close()
	c := a.cell
	pickReplay(t, tt, a, c, 550)
	a.spawn = func(f func()) { f() }
	for range 6 {
		tt.Press(testPoint(c.bounds.X+100, c.bounds.Y+200), 0)
		tt.MoveTo(testPoint(c.bounds.X+400, c.bounds.Y+200))
		tt.MoveTo(testPoint(c.bounds.X+700, c.bounds.Y+200))
		tt.Release(testPoint(c.bounds.X+700, c.bounds.Y+200))
		tt.Frame()
	}
	requireCut(t, c, hours, 2950, 1000)
	if want := a.home() - 6*600/c.view.spacing; !near(c.view.offset, want) {
		t.Fatalf("the view is at %v, want %v", c.view.offset, want)
	}
}

// A chart that follows a replay while a page of its own is on its way is
// cut at once, and stays cut when the page comes.
func TestReplayFollowsWithAPageOnItsWay(t *testing.T) {
	a, quarters, hours := syncApp("2h")
	qc, hc := a.cells[0], a.cells[1]
	hc.bars, hc.atStart = hours[len(hours)-150:], false
	a.bin.HTTP = &http.Client{Transport: &klineServer{bars: hours, iv: "1h"}}
	var jobs []func()
	a.spawn = func(f func()) { jobs = append(jobs, f) }
	tt := newTester(a, true)
	defer tt.Close()
	if !hc.older {
		t.Fatal("the hour chart asked for no older bars")
	}
	q := len(quarters) - 24
	for quarters[q].T%hourMs != 3*quarterMs { // an hour's last quarter
		q++
	}
	h := indexAtT(t, hours, quarters[q].T-3*quarterMs)
	pickReplay(t, tt, a, qc, q)
	requireCut(t, hc, hours, h, 100)
	for _, f := range jobs {
		f()
	}
	tt.Frame()
	requireCut(t, hc, hours, h, 400)
}
