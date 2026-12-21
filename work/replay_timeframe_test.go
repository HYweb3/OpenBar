package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

const hourMs = int64(3_600_000)

// bucketed are bars merged into bars of ms each, as an exchange makes them.
func bucketed(bars []market.Bar, ms int64) []market.Bar {
	var out []market.Bar
	for _, b := range bars {
		t := b.T / ms * ms
		if n := len(out); n > 0 && out[n-1].T == t {
			o := &out[n-1]
			o.H, o.L, o.C, o.V = max(o.H, b.H), min(o.L, b.L), b.C, o.V+b.V
			continue
		}
		b.T = t
		out = append(out, b)
	}
	return out
}

// barsCome answers the chart's feed with bars as its first page.
func barsCome(a *application, bars []market.Bar) {
	ctx, cancel := context.WithCancel(context.Background())
	a.feed(ctx, a.share, tickFeed{bars: bars, stop: cancel}, a.symbol, a.interval, false)
}

// indexAtT is the index of the bar opening at t.
func indexAtT(t *testing.T, bars []market.Bar, at int64) int {
	t.Helper()
	for i, b := range bars {
		if b.T == at {
			return i
		}
	}
	t.Fatalf("no bar at %d", at)
	return -1
}

// A replay goes on through changes of timeframe on its market: from 4 hours
// to 1 hour it shows every hour of the 4 hours it had got to; from 1 hour to
// 4 hours the 4 hours it is inside forms from the hours shown, stepping on
// by them, none of the hours to come in it. The paper account goes along.
// Switching back and forth before the bars come keeps its time; another
// market ends it.
func TestReplayKeepsAcrossTimeframes(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	hours := fakeBars(1200, hourMs)
	fours := bucketed(hours, 4*hourMs)
	tt := newTester(a, false)
	pickInterval(t, tt, "4小时")
	barsCome(a, fours)
	tt.Frame()

	click(t, tt, "回放")
	k := len(fours) - 40
	tt.MoveTo(testPoint(barX(a, k), chartTop(a)+200))
	tt.Frame()
	tt.ClickAt(testPoint(barX(a, k), chartTop(a)+200))
	tt.Frame()
	r := &a.replay
	if !r.active || r.cut != k {
		t.Fatalf("replay at %d, active %v", r.cut, r.active)
	}
	click(t, tt, "买入")
	click(t, tt, "步进")
	pos, cash := r.sim.only(), r.sim.Cash
	if pos.Side != 1 || pos.Entry != fours[k].C || r.cut != k+1 {
		t.Fatalf("bought %+v, at %d", pos, r.cut)
	}

	// 4 hours to 1 hour: nothing shown nor stepped to till the hours come.
	pickInterval(t, tt, "1小时")
	if !r.active || len(a.bars) != 0 {
		t.Fatalf("on 1h, loading: replay %v with %d bars", r.active, len(a.bars))
	}
	press(tt, ui.Shift, ui.KeyRight)
	a.setReplayStep("15m")
	if len(a.bars) != 0 || r.step != "" {
		t.Fatalf("stepped before the hours came: %d bars, step %q", len(a.bars), r.step)
	}
	barsCome(a, hours[len(hours)-300:])
	tt.Frame()
	h := indexAtT(t, hours, fours[k+1].T+3*hourMs) // the 4 hours' last
	if !r.active || len(a.bars) != h-(len(hours)-300)+1 || a.bars[len(a.bars)-1] != hours[h] {
		t.Fatalf("on 1h: replay %v, the newest shown %+v, want %+v", r.active, a.bars[len(a.bars)-1], hours[h])
	}
	if r.sim.only() != pos || r.sim.Cash != cash || r.sim.Marks[""] != hours[h].C || !tt.HasText("回放中") {
		t.Fatalf("the paper account on 1h: %+v cash %v marked %v", r.sim.only(), r.sim.Cash, r.sim.Marks[""])
	}

	// 1 hour to 4 hours, an hour into the next 4: that one forms from it.
	click(t, tt, "步进")
	next := hours[h+1]
	pickInterval(t, tt, "4小时")
	barsCome(a, fours)
	tt.Frame()
	if !r.active || r.step != "1h" || !r.subbed() || len(a.bars) != k+3 || a.bars[k+2] != next || a.replayAt() != next.T {
		t.Fatalf("on 4h: step %q, %d bars, forming %+v want %+v", r.step, len(a.bars), a.bars[len(a.bars)-1], next)
	}
	if r.sim.only() != pos || r.sim.Marks[""] != next.C {
		t.Fatalf("the paper account on 4h: %+v marked %v", r.sim.only(), r.sim.Marks[""])
	}
	click(t, tt, "步进")
	if b := a.bars[k+2]; len(a.bars) != k+3 || b.O != next.O || b.C != hours[h+2].C || b.H != max(next.H, hours[h+2].H) {
		t.Fatalf("a step on 4h: %+v", b)
	}
	formed := a.bars[k+2]

	// To 1 hour and back before the hours come: the same time, formed alike.
	pickInterval(t, tt, "1小时")
	pickInterval(t, tt, "4小时")
	barsCome(a, fours)
	tt.Frame()
	if !r.active || len(a.bars) != k+3 || a.bars[k+2] != formed {
		t.Fatalf("back on 4h: %d bars, forming %+v want %+v", len(a.bars), a.bars[len(a.bars)-1], formed)
	}

	// Its hours are the 1 hour chart's own size: it steps by that chart's.
	pickInterval(t, tt, "1小时")
	barsCome(a, hours[len(hours)-300:])
	tt.Frame()
	if !r.active || r.step != "" || r.stepping || r.subbed() || a.bars[len(a.bars)-1] != hours[h+2] {
		t.Fatalf("on 1h again: step %q stepping %v, newest %+v want %+v", r.step, r.stepping, a.bars[len(a.bars)-1], hours[h+2])
	}

	a.open("ETHUSDT", "1h")
	if r.active || r.full != nil || r.restoring() {
		t.Fatal("another market kept the replay")
	}
}

// A timeframe whose first page does not reach back to the replay's time
// asks for the pages before it; the replay keeps them as live bars come.
// One the market has no bars back that far for ends the replay, saying so.
func TestReplayTimeframeReachesBack(t *testing.T) {
	a := testApp()
	hours := fakeBars(1200, hourMs)
	fours := bucketed(hours, 4*hourMs)
	a.open("BTCUSDT", "4h")
	barsCome(a, fours)
	k := 50 // a thousand hours back
	a.cutAt(k)
	srv := &klineServer{bars: hours, iv: "1h"}
	a.bin.HTTP = &http.Client{Transport: srv}
	olderCome := func(bars []market.Bar) {
		a.spawn = func(f func()) { f() }
		barsCome(a, bars)
		a.spawn = func(func()) {}
	}
	a.open("BTCUSDT", "1h")
	olderCome(hours[len(hours)-300:])
	r := &a.replay
	h := indexAtT(t, hours, fours[k].T+3*hourMs)
	if !r.active || len(srv.asked) != 1 || len(r.full) != len(hours) || r.full[0] != hours[0] || len(a.bars) != h+1 || a.bars[h] != hours[h] {
		t.Fatalf("asked %v; %d bars, %d shown", srv.asked, len(r.full), len(a.bars))
	}
	live := market.Bar{T: hours[len(hours)-1].T + hourMs, O: 1, H: 2, L: 0.5, C: 1.5}
	a.receiveBars(a.share, []market.Bar{live}, false)
	if len(r.full) != len(hours)+1 || r.full[0] != hours[0] || r.full[len(hours)] != live || len(a.bars) != h+1 {
		t.Fatalf("a live bar: %d behind the cut, the newest shown %+v", len(r.full), a.bars[len(a.bars)-1])
	}

	a.open("BTCUSDT", "4h")
	barsCome(a, fours)
	a.cutAt(k)
	a.bin.HTTP = &http.Client{Transport: &klineServer{iv: "1h"}}
	a.open("BTCUSDT", "1h")
	olderCome(hours[len(hours)-300:])
	if r.active || r.restoring() || len(a.bars) != 300 || !noticeHas(a, "取不到回放到的那段 K 线") {
		t.Fatalf("no hours back that far: replay %v, %d bars", r.active, len(a.bars))
	}
}

// Another chart of the layout already showing the timeframe switched to
// hands its bars over at once: the replay cuts them, the other chart,
// following the replay, cut alike, its bars behind the cut unchanged.
func TestReplayTimeframeFromAnotherChart(t *testing.T) {
	a := testApp()
	hours := fakeBars(1200, hourMs)
	fours := bucketed(hours, 4*hourMs)
	a.setLayout("2h")
	other := a.cells[1]
	a.on(other, func() {
		a.open("BTCUSDT", "4h")
		barsCome(a, fours)
	})
	a.bars = hours
	h := indexAtT(t, hours, fours[len(fours)-30].T+3*hourMs)
	a.cutAt(h)
	a.open("BTCUSDT", "4h")
	r := &a.replay
	if !r.active || r.restoring() || len(a.bars) != len(fours)-29 || a.bars[len(a.bars)-1] != fours[len(fours)-30] {
		t.Fatalf("on 4h: replay %v restoring %v, %d bars", r.active, r.restoring(), len(a.bars))
	}
	if len(other.live()) != len(fours) || other.live()[len(fours)-1] != fours[len(fours)-1] || len(other.bars) != len(a.bars) || other.bars[len(other.bars)-1] != a.bars[len(a.bars)-1] {
		t.Fatalf("the other chart: %d bars, %d behind the cut", len(other.bars), len(other.live()))
	}
}
