package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const quarterMs = hourMs / 4

// syncApp is a layout of two charts of BTC, 15 minutes and 1 hour, the
// hours made of the quarters, and a third chart of ETH when three.
func syncApp(layout string) (a *application, quarters, hours []market.Bar) {
	a = testApp()
	a.set.DrawTools = false
	quarters = fakeBars(2400, quarterMs)
	hours = bucketed(quarters, hourMs)
	a.setLayout(layout)
	for i, ch := range [][2]string{{"BTCUSDT", "15m"}, {"BTCUSDT", "1h"}, {"ETHUSDT", "1h"}}[:a.shownCells()] {
		c := a.cells[i]
		a.on(c, func() { a.open(ch[0], ch[1]) })
		c.loading, c.atStart, c.stream = false, true, live
		c.bars = map[string][]market.Bar{"15m": quarters, "1h": hours}[ch[1]]
		if ch[0] == "ETHUSDT" {
			c.bars = fakeBars(500, hourMs)
		}
	}
	return a, quarters, hours
}

// pickReplay starts the replay on chart c at its bar i, as a click on 回放
// and on the bar does.
func pickReplay(t *testing.T, tt *ui.Tester, a *application, c *cell, i int) {
	t.Helper()
	tt.Press(testPoint(c.bounds.X+50, c.bounds.Y+100), 0) // the chart taken in hand is the active one
	tt.Release(testPoint(c.bounds.X+50, c.bounds.Y+100))
	tt.Frame()
	click(t, tt, "回放")
	v := c.view
	v.clamp(c.plotW, len(c.bars), maxSpacing)
	tt.ClickAt(testPoint(c.bounds.X+v.x(i, c.plotW, len(c.bars)), c.bounds.Y+200))
	tt.Frame()
	tt.Frame()
	if !c.replay.active || c.replay.lead != nil || c.replay.cut != i {
		t.Fatalf("replay at %d, active %v, lead %v; want %d", c.replay.cut, c.replay.active, c.replay.lead, i)
	}
}

// forming is the hour opening at hours[h].T as made of the quarters up to
// q, the newest shown.
func forming(quarters []market.Bar, from, q int) market.Bar {
	b := market.Bar{T: quarters[from].T, O: quarters[from].O, H: quarters[from].H, L: quarters[from].L}
	for _, s := range quarters[from : q+1] {
		b.H, b.L, b.V = max(b.H, s.H), min(b.L, s.L), b.V+s.V
	}
	b.C = quarters[q].C
	return b
}

// A replay on the 15 minutes chart has the 1 hour chart of the market go
// along: its newest hour forms from the quarters shown, none of its high,
// low or close to come; stepping a quarter steps it, a new hour starting
// from the quarter it opens with. A replay on the hour chart has the
// quarters shown up to its newest hour's end, four more each step. 退出回放
// shows both charts whole again.
func TestReplaySyncsTheMarketsCharts(t *testing.T) {
	a, quarters, hours := syncApp("2h")
	tt := newTester(a, true)
	qc, hc := a.cells[0], a.cells[1]
	q := len(quarters) - 24
	for quarters[q].T%hourMs != quarterMs { // the second quarter of an hour
		q++
	}
	h := indexAtT(t, hours, quarters[q].T-quarterMs)
	pickReplay(t, tt, a, qc, q)
	if hc.replay.lead != qc || !hc.replay.active || len(hc.bars) != h+1 {
		t.Fatalf("the hour chart: lead %v, %d bars, want %d", hc.replay.lead, len(hc.bars), h+1)
	}
	check := func(q int) {
		t.Helper()
		from := q - int(quarters[q].T%hourMs/quarterMs)
		want := forming(quarters, from, q)
		hb := hc.bars[len(hc.bars)-1]
		if hb != want || len(hc.bars) != indexAtT(t, hours, want.T)+1 {
			t.Fatalf("at quarter %d the hour shows %+v, want %+v", q, hb, want)
		}
		if whole := hours[indexAtT(t, hours, want.T)]; q < from+3 && hb.H == whole.H && hb.L == whole.L && hb.C == whole.C {
			t.Fatalf("the test's hour %+v forms no different from its whole %+v", hb, whole)
		}
	}
	check(q)
	if !tt.HasText(lang.F("跟随 %s 图表回放", "15分")) {
		t.Fatalf("no follow bar in %v", tt.Texts())
	}
	shot(t, tt, "replay-sync-15m-1h")
	for s := 1; s <= 3; s++ {
		click(t, tt, "步进")
		check(q + s)
	}
	if hc.bars[h] != hours[h] { // the hour before ended whole
		t.Fatalf("the ended hour %+v, want %+v", hc.bars[h], hours[h])
	}
	// The hour chart's bar steps the replay it follows.
	click(t, tt, "同步步进")
	if qc.replay.cut != q+4 {
		t.Fatalf("同步步进 stepped the quarters to %d, want %d", qc.replay.cut, q+4)
	}
	// So do the keys on the hour chart, back and on.
	tt.ClickAt(testPoint(hc.bounds.X+50, hc.bounds.Y+100))
	tt.Frame()
	if a.activeCell() != hc {
		t.Fatal("the hour chart is not the one in hand")
	}
	press(tt, ui.Shift, ui.KeyLeft)
	if qc.replay.cut != q+3 {
		t.Fatalf("Shift+← on the hour chart took the quarters to %d, want %d", qc.replay.cut, q+3)
	}
	check(q + 3)
	press(tt, ui.Shift, ui.KeyRight)
	if qc.replay.cut != q+4 {
		t.Fatalf("Shift+→ on the hour chart took the quarters to %d, want %d", qc.replay.cut, q+4)
	}
	check(q + 4)

	click(t, tt, "退出回放")
	if qc.replay.active || hc.replay.active || len(qc.bars) != len(quarters) || len(hc.bars) != len(hours) {
		t.Fatalf("after 退出回放: %v %v, %d and %d bars", qc.replay.active, hc.replay.active, len(qc.bars), len(hc.bars))
	}

	// The hour chart leads: the quarters show up to its hour's end.
	k := len(hours) - 10
	pickReplay(t, tt, a, hc, k)
	last := indexAtT(t, quarters, hours[k].T+3*quarterMs)
	if qc.replay.lead != hc || len(qc.bars) != last+1 || qc.bars[last] != quarters[last] {
		t.Fatalf("the quarters: lead %v, %d bars, want %d", qc.replay.lead, len(qc.bars), last+1)
	}
	click(t, tt, "步进")
	if len(qc.bars) != last+5 || qc.bars[last+4] != quarters[last+4] {
		t.Fatalf("a step of the hour: %d quarters, want %d", len(qc.bars), last+5)
	}
	click(t, tt, "退出同步回放")
	if qc.replay.active || hc.replay.active || len(qc.bars) != len(quarters) || len(hc.bars) != len(hours) {
		t.Fatalf("after 退出同步回放: %v %v", qc.replay.active, hc.replay.active)
	}
}

// Told to, a chart of another market keeps to itself through a replay; a chart the
// layout hides lets go of the replay, and shown again it follows once its
// bars come, cut at the replay's time from the first.
func TestReplaySyncKeepsOtherMarketsAndLayout(t *testing.T) {
	a, quarters, hours := syncApp("3h")
	a.set.Sync.OwnReplay = true
	tt := newTester(a, true)
	qc, hc, eth := a.cells[0], a.cells[1], a.cells[2]
	ethBars := len(eth.bars)
	q := len(quarters) - 20
	pickReplay(t, tt, a, qc, q)
	if eth.replay.active || len(eth.bars) != ethBars || hc.replay.lead != qc {
		t.Fatalf("ETH: replay %v, %d bars; the hour chart's lead %v", eth.replay.active, len(eth.bars), hc.replay.lead)
	}
	// The replay's positions show on the chart following it too, and its
	// tags act on them, at the replay's time.
	a.on(qc, func() { a.replayOrder(1) })
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	sim := &qc.replay.sim
	var closeAt ui.Point
	for _, h := range hc.paperHits {
		if h.part == partClose && h.id == sim.Positions[0].ID {
			closeAt = testPoint(hc.bounds.X+h.r.X+h.r.W/2, hc.bounds.Y+h.r.Y+h.r.H/2)
		}
	}
	if closeAt == (ui.Point{}) {
		t.Fatalf("no tag on the hour chart: %+v", hc.paperHits)
	}
	tt.ClickAt(closeAt)
	tt.Frame()
	if len(sim.Positions) != 0 || len(sim.Trades) != 1 || sim.Trades[0].ExitTime != quarters[q].T || sim.Trades[0].Exit != quarters[q].C {
		t.Fatalf("× on the hour chart: open %+v, trades %+v", sim.Positions, sim.Trades)
	}

	a.setLayout("")
	tt.Frame()
	if hc.replay.active || !qc.replay.active {
		t.Fatalf("one chart: the hidden one replays %v, the shown %v", hc.replay.active, qc.replay.active)
	}
	a.setLayout("2h")
	tt.Frame()
	if !hc.replay.active || hc.replay.lead != qc || len(hc.bars) != 0 {
		t.Fatalf("shown again before its bars: replay %v lead %v, %d bars", hc.replay.active, hc.replay.lead, len(hc.bars))
	}
	a.on(hc, func() { barsCome(a, hours) })
	h := indexAtT(t, hours, quarters[q].T/hourMs*hourMs)
	if len(hc.bars) != h+1 || hc.bars[h].T != hours[h].T || hc.live()[len(hc.live())-1] != hours[len(hours)-1] {
		t.Fatalf("its bars come: %d shown, want %d", len(hc.bars), h+1)
	}
	a.on(qc, a.exitReplay)
	if hc.replay.active || len(hc.bars) != len(hours) {
		t.Fatalf("after the replay: %v, %d bars", hc.replay.active, len(hc.bars))
	}
}

// In English the bar of a chart following a replay has no Chinese.
func TestReplaySyncEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, quarters, _ := syncApp("2h")
	tt := newTester(a, false)
	a.on(a.cells[0], func() { a.cutAt(len(quarters) - 10) })
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Exit synced replay") {
		t.Fatalf("no follow bar in %v", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese in English: %q", s)
		}
	}
}
