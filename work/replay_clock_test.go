package main

import (
	"testing"
	"time"

	"candle/market"
)

// The clock under the charts tells the replay's time on whichever chart of it
// is active, moving with its steps, and the time now again after it.
func TestReplayClock(t *testing.T) {
	a, quarters, _ := syncApp("3h")
	a.set.Chart.Zone, a.set.Chart.Weekday = "America/New_York", false
	qc, hc := a.cells[0], a.cells[1]
	tt := newTester(a, true)
	if got := a.replayClock(); got != "" {
		t.Fatalf("a replay's clock without one: %s", got)
	}
	q := len(quarters) - 30
	a.on(qc, func() { a.cutAt(q) })
	for i := range 3 {
		tt.Frame()
		closed := time.UnixMilli(quarters[q+i].T + quarterMs).In(a.set.Chart.loc())
		want := closed.Format("2006-01-02 15:04") + " UTC-5"
		for n := range 3 { // the hours of the same market follow, and another's
			a.setActive(n)
			if got := a.replayClock(); got != want {
				t.Fatalf("chart %d, step %d: %s, want %s", n, i, got, want)
			}
		}
		a.on(hc, func() { a.replayStep(1) })
	}
	tt.Frame()
	shot(t, tt, "replay-clock")
	a.on(qc, a.exitReplay)
	if got := a.replayClock(); got != "" {
		t.Fatalf("the clock stays in the replay: %s", got)
	}
}

// Before a gap in the market the clock stops where its last bar closed; its
// zone's offset is the one of then, not of now; a day tells its date.
func TestReplayClockTimes(t *testing.T) {
	a := testApp()
	a.set.Chart.Zone, a.set.Chart.Weekday = "Europe/London", false
	hour := func(at string) int64 {
		got, err := time.Parse("2006-01-02 15:04", at)
		if err != nil {
			t.Fatal(err)
		}
		return got.UnixMilli()
	}
	for _, c := range []struct {
		iv        string
		last, nxt int64
		want      string
	}{
		{"1h", hour("2026-07-10 19:00"), hour("2026-07-13 13:00"), "2026-07-10 21:00 UTC+1"},
		{"1h", hour("2026-12-11 20:00"), hour("2026-12-14 14:00"), "2026-12-11 21:00 UTC"},
		{"1d", hour("2026-12-11 14:30"), hour("2026-12-14 14:30"), "2026-12-11 UTC"},
	} {
		a.open("BTCUSDT", c.iv)
		a.loading, a.bars = false, []market.Bar{{T: c.last}, {T: c.nxt}, {T: c.nxt + dayMs}}
		a.cutAt(0)
		if got := a.replayClock(); got != c.want {
			t.Errorf("%s: %s, want %s", c.iv, got, c.want)
		}
		a.exitReplay()
	}
}
