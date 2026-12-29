package main

import (
	"net/http"
	"testing"

	"candle/market"
)

// formingApp has BTC in quarters and ETH in hours, ETH's own quarters,
// making its hours, answered by the server once answer is called.
func formingApp(t *testing.T) (a *application, qc, eth *cell, own []market.Bar, srv *klineServer, answer func()) {
	t.Helper()
	a, _, _ = syncApp("3h")
	qc, eth = a.cells[0], a.cells[2]
	own = quarters(eth.bars)
	srv = &klineServer{bars: own}
	a.bin.HTTP = &http.Client{Transport: srv}
	var jobs []func()
	a.spawn = func(f func()) { jobs = append(jobs, f) }
	return a, qc, eth, own, srv, func() {
		for len(jobs) > 0 {
			f := jobs[0]
			jobs = jobs[1:]
			f()
		}
	}
}

// A replay stepping by smaller bars than another market's chart shows has
// that chart's newest bar form too, from its own smaller bars closed by
// then and nothing of what comes after; one asking serves many steps.
func TestReplayOtherMarketForms(t *testing.T) {
	a, qc, eth, own, srv, answer := formingApp(t)
	whole := eth.bars
	q := len(qc.bars) - 40
	for qc.bars[q].T%hourMs != 0 { // the first quarter of an hour
		q++
	}
	a.on(qc, func() { a.cutAt(q) })
	if last := eth.bars[len(eth.bars)-1]; last != whole[len(eth.bars)-1] || last.T+hourMs > qc.bars[q].T+quarterMs {
		t.Fatalf("before its quarters came ETH shows %+v", last)
	}
	answer()
	asked := len(srv.asked)
	if asked == 0 {
		t.Fatal("ETH's quarters not asked for")
	}
	for i := range 12 {
		at := qc.bars[len(qc.bars)-1].T + quarterMs
		last := eth.bars[len(eth.bars)-1]
		if at%hourMs == 0 { // the hour has closed: whole
			if want := whole[len(eth.bars)-1]; last != want || last.T+hourMs != at {
				t.Fatalf("step %d: closed hour %+v, want %+v", i, last, want)
			}
		} else {
			from := firstBarAt(own, at/hourMs*hourMs)
			to := firstBarAt(own, at) - 1
			if want := forming(own, from, to); !barsNear(last, want) {
				t.Fatalf("step %d: forming %+v, want %+v", i, last, want)
			}
		}
		a.on(qc, func() { a.replayStep(1) })
		answer()
	}
	if len(srv.asked) != asked {
		t.Fatalf("asked again: %v", srv.asked[asked:])
	}
	a.on(qc, func() { a.replayStep(-1) })
	a.on(eth, a.exitReplay)
	if len(eth.bars) != len(whole) || eth.replay.own.bars != nil {
		t.Fatalf("after the replay %d bars, want %d", len(eth.bars), len(whole))
	}
}

// With no smaller bars to be had, the chart shows its closed ones, and does
// not ask at every step.
func TestReplayOtherMarketFormsNot(t *testing.T) {
	a, qc, eth, _, srv, answer := formingApp(t)
	srv.bars = nil
	whole := eth.bars
	q := len(qc.bars) - 40
	for qc.bars[q].T%hourMs != 0 {
		q++
	}
	a.on(qc, func() { a.cutAt(q) })
	answer()
	asked := len(srv.asked)
	for range 3 {
		n := len(eth.bars)
		at := qc.bars[len(qc.bars)-1].T + quarterMs
		if last := eth.bars[n-1]; last != whole[n-1] || last.T+hourMs > at {
			t.Fatalf("at %d the last bar is %+v", at, last)
		}
		a.on(qc, func() { a.replayStep(1) })
		answer()
	}
	if len(srv.asked) != asked {
		t.Fatalf("asked again: %v", srv.asked[asked:])
	}
}

// Switched from 3 minutes to 5, which 3 do not make, a replay shows the 5
// minutes that had closed, whole, and steps by them; an hour forms from 3.
func TestReplayStepsThatDoNotDivide(t *testing.T) {
	a := testApp()
	minutes := fakeBars(1200, 60_000)
	threes, fives, hours := bucketed(minutes, 180_000), bucketed(minutes, 300_000), bucketed(minutes, hourMs)
	at := minutes[0].T
	for at%(15*60_000) != 0 || at < minutes[0].T+10*hourMs {
		at += 60_000
	}
	at += 9 * 60_000 // four minutes into a bar of 5
	show := func(iv string, bars []market.Bar) {
		a.open("BTCUSDT", iv)
		barsCome(a, bars)
	}
	a.open("BTCUSDT", "3m")
	a.loading, a.atStart, a.stream, a.bars = false, true, live, threes
	a.cutAt(firstBarAt(threes, at) - 1)
	show("5m", fives)
	last := a.bars[len(a.bars)-1]
	if want := fives[firstBarAt(fives, at-300_000)-1]; last != want || a.replay.subbed() || a.replay.step != "" {
		t.Fatalf("in 5 minutes the last is %+v, want %+v; step %q", last, want, a.replay.step)
	}
	a.replayStep(1)
	if got := a.bars[len(a.bars)-1]; got != fives[firstBarAt(fives, last.T)+1] {
		t.Fatalf("a step on: %+v", got)
	}
	show("3m", threes)
	show("1h", hours)
	if a.replay.step != "3m" || !a.replay.subbed() {
		t.Fatalf("an hour steps by %q", a.replay.step)
	}
}
