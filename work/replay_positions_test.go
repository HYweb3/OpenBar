package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Positions open side by side, each with its own stops: a bar reaching one
// position's take-profit and another's stop-loss closes both, at their
// prices, and leaves the third; the liquidation is the account's, its
// equity meeting the margin of all it holds.
func TestPaperPositionsEachTheirOwn(t *testing.T) {
	acct := newPaperAccount(10000, 10)
	for _, side := range []int{1, 1, -1} {
		if !acct.open("", side, 0.25, 100, 1) {
			t.Fatalf("no position on side %d", side)
		}
	}
	if len(acct.Positions) != 3 || acct.side("") != 0 || acct.Positions[0].ID == acct.Positions[1].ID {
		t.Fatalf("positions %+v", acct.Positions)
	}
	liq, falling := acct.liquidation("")
	held := 0.0
	for _, p := range acct.Positions {
		held += p.Qty
	}
	if !falling || !almostEq(acct.equity("", liq), paperMaintenance*held*liq, 1e-6) {
		t.Fatalf("liquidation %.4f falling %v leaves equity %.4f", liq, falling, acct.equity("", liq))
	}
	long1, long2, short := acct.Positions[0].ID, acct.Positions[1].ID, acct.Positions[2].ID
	if acct.setStop(long1, false, 99, 100) || acct.setStop(short, true, 98, 100) {
		t.Fatal("a stop set on the side it would fill at once")
	}
	if !acct.setStop(long1, false, 104, 100) || !acct.setStop(short, true, 103, 100) || !acct.setStop(long2, true, 90, 100) {
		t.Fatalf("stops not set: %+v", acct.Positions)
	}
	acct.onBar("", market.Bar{T: 2, O: 100, H: 105, L: 99.5, C: 101})
	if len(acct.Trades) != 2 || len(acct.Positions) != 1 || acct.Positions[0].ID != long2 {
		t.Fatalf("after the bar: trades %+v open %+v", acct.Trades, acct.Positions)
	}
	byWhy := map[paperExit]paperTrade{acct.Trades[0].Why: acct.Trades[0], acct.Trades[1].Why: acct.Trades[1]}
	if tp, sl := byWhy[exitTarget], byWhy[exitStop]; tp.Exit != 104 || tp.Side != 1 || sl.Exit != 103 || sl.Side != -1 || tp.ExitTime != 2 {
		t.Fatalf("trades %+v", acct.Trades)
	}
	if !acct.setStop(long2, true, 0, 101) || acct.Positions[0].SL != 0 {
		t.Fatal("stop not taken off")
	}
}

// A settings file from before there were many positions, all in one
// market, keeps its one, in that market at its last price.
func TestPaperLegacyPositionLoads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	set := defaultSettings()
	set.Paper.Acct = newPaperAccount(10000, 2)
	set.Paper.Acct.Seq, set.Paper.Acct.LegacySymbol, set.Paper.Acct.LegacyLast = 4, "BTCUSDT", 101
	if err := saveSettings(file, set); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["Paper"].(map[string]any)["Acct"].(map[string]any)["Pos"] = map[string]any{"Side": 1, "Qty": 2, "Entry": 100, "Time": 7, "SL": 90}
	if raw, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	acct := loadSettings(file).Paper.Acct
	want := paperPosition{ID: 5, Symbol: "BTCUSDT", Side: 1, Qty: 2, Entry: 100, Time: 7, SL: 90}
	if len(acct.Positions) != 1 || acct.Positions[0] != want || acct.LegacyPos != (paperPosition{}) || acct.Marks["BTCUSDT"] != 101 || acct.LegacySymbol != "" {
		t.Fatalf("loaded %+v marks %v", acct.Positions, acct.Marks)
	}
}

// replayBarsAt100 are hourly bars drifting around 100, flat at 100 from
// the bar cut at on, but for a spike to 115 three bars after it.
func replayBarsAt100(n, cut int) []market.Bar {
	bars := make([]market.Bar, n)
	end := int64(1_000_000_000) / hourMs * hourMs
	prev := 100.0
	for i := range bars {
		c := 100 + 3*math.Sin(float64(i)/7)
		if i >= cut-1 {
			c = 100
		}
		bars[i] = market.Bar{T: end - int64(n-1-i)*hourMs, O: prev, C: c, H: max(prev, c) + 0.2, L: min(prev, c) - 0.2, V: 1000}
		prev = c
	}
	bars[cut+3].H = 115
	return bars
}

// In a replay 买入 and 卖出 open one position after another, each with its
// line and tag on the chart. On a tag, TP and SL drag out to set the
// position's take-profit and stop-loss, a stop's tag drags to move it, and
// × takes a stop off or closes the position; a stop dragged to the wrong
// side is not set. Stepping on fills each position's stops by themselves,
// and 全部平仓 closes what is left.
func TestReplayManyPositionsDragStops(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	n := 600
	cut := n - 80
	a.bars = replayBarsAt100(n, cut)
	a.set.Paper.Size = 0.25
	tt := newTester(a, true)
	k := paletteFor(true)
	click(t, tt, "回放")
	tt.ClickAt(testPoint(barX(a, cut), chartTop(a)+200))
	tt.Frame()
	r := &a.replay
	if !r.active || r.cut != cut {
		t.Fatalf("replay at %d, active %v", r.cut, r.active)
	}

	click(t, tt, "买入")
	click(t, tt, "步进")
	click(t, tt, "买入")
	click(t, tt, "卖出")
	if len(r.sim.Positions) != 3 {
		t.Fatalf("three orders opened %+v", r.sim.Positions)
	}
	long1, long2, short := r.sim.Positions[0], r.sim.Positions[1], r.sim.Positions[2]
	if long1.Side != 1 || long2.Side != 1 || short.Side != -1 || long1.Time != a.bars[cut].T || long2.Time != a.bars[cut+1].T {
		t.Fatalf("positions %+v", r.sim.Positions)
	}
	if want := lang.F("%d笔持仓 %s", 3, formatCompactSignedUSD(r.sim.unrealized("", 100))); !tt.HasText(want) {
		t.Fatalf("no %q in %v", want, tt.Texts())
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	hit := func(id int, part paperPart) ui.Point {
		t.Helper()
		for _, h := range a.paperHits {
			if h.id == id && h.part == part {
				return testPoint(a.bounds.X+h.r.X+h.r.W/2, a.bounds.Y+h.r.Y+h.r.H/2)
			}
		}
		t.Fatalf("no part %d of position %d on the chart: %+v", part, id, a.paperHits)
		return ui.Point{}
	}
	yOf := func(price float64) float32 { return chartTop(a) + a.shown.y(price, a.axis) }
	for _, p := range r.sim.Positions {
		for _, part := range []paperPart{partTP, partSL, partClose} {
			hit(p.ID, part)
		}
	}
	// Three tags for one price: none covers another.
	if a1, a2 := hit(long1.ID, partClose), hit(short.ID, partClose); math.Abs(float64(a1.Y-a2.Y)) < float64(tagH) {
		t.Fatalf("tags at %v and %v overlap", a1, a2)
	}
	drag := func(from ui.Point, price float64, check func()) {
		t.Helper()
		to := testPoint(from.X-40, yOf(price))
		tt.Press(from, 0)
		tt.MoveTo(testPoint(from.X, (from.Y+to.Y)/2))
		tt.MoveTo(to)
		tt.Frame()
		if check != nil {
			check()
		}
		tt.Release(to)
		tt.Frame()
		tt.Frame()
		if a.drag != dragNone {
			t.Fatal("still dragging after the release")
		}
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.05 }

	// TP out of the first long's tag, the line and its gain drawn while dragged.
	drag(hit(long1.ID, partTP), 102, func() {
		// The tag at the pointer's price, the crosshair's line over its own.
		if px := inkIn(tt, ui.Rect{X: a.bounds.X + a.plotW - 300, Y: yOf(102) - 4, W: 300, H: 8}, k.up); px < 200 {
			t.Errorf("no take-profit tag while dragging: %d pixels", px)
		}
		if a.drag != dragPaper || r.sim.position(long1.ID).TP != 0 {
			t.Errorf("set before the release: %+v", r.sim.position(long1.ID))
		}
	})
	if tp := r.sim.position(long1.ID).TP; !near(tp, 102) {
		t.Fatalf("take-profit %v, want 102", tp)
	}
	// SL out of the short's, and out of the first long's.
	drag(hit(short.ID, partSL), 102.5, nil)
	drag(hit(long1.ID, partSL), 98, nil)
	if sl := r.sim.position(short.ID).SL; !near(sl, 102.5) || !near(r.sim.position(long1.ID).SL, 98) {
		t.Fatalf("stop-losses %+v", r.sim.Positions)
	}
	// The take-profit's own tag drags it on.
	drag(hit(long1.ID, partTP), 101.5, nil)
	if tp := r.sim.position(long1.ID).TP; !near(tp, 101.5) {
		t.Fatalf("take-profit moved to %v, want 101.5", tp)
	}
	// A long's take-profit under the price is not set.
	drag(hit(long2.ID, partTP), 98.5, nil)
	if r.sim.position(long2.ID).TP != 0 || !noticeHas(a, "止损要在亏损一侧，止盈要在盈利一侧") {
		t.Fatalf("a take-profit below the price: %+v", r.sim.position(long2.ID))
	}
	shot(t, tt, "replay-positions-stops-dark")

	// × on the first long's stop-loss takes it off; × on the second long closes it.
	tt.ClickAt(hit(long1.ID, partClearSL))
	tt.Frame()
	if r.sim.position(long1.ID).SL != 0 || r.sim.position(long1.ID).TP == 0 {
		t.Fatalf("stop-loss not taken off alone: %+v", r.sim.position(long1.ID))
	}
	tt.ClickAt(hit(long2.ID, partClose))
	tt.Frame()
	if r.sim.position(long2.ID) != nil || len(r.sim.Trades) != 1 || r.sim.Trades[0].Exit != 100 || r.sim.Trades[0].Why != exitManual {
		t.Fatalf("closing the second long: %+v %+v", r.sim.Positions, r.sim.Trades)
	}

	// The spike reaches the long's take-profit and the short's stop-loss.
	click(t, tt, "步进")
	if len(r.sim.Trades) != 1 {
		t.Fatalf("closed by a flat bar: %+v", r.sim.Trades)
	}
	click(t, tt, "步进")
	spike := a.bars[len(a.bars)-1]
	if spike.H != 115 || len(r.sim.Positions) != 0 || len(r.sim.Trades) != 3 {
		t.Fatalf("after the spike %+v: open %+v trades %+v", spike, r.sim.Positions, r.sim.Trades)
	}
	for _, tr := range r.sim.Trades[1:] {
		want := map[int]paperExit{1: exitTarget, -1: exitStop}[tr.Side]
		price := map[int]float64{1: 101.5, -1: 102.5}[tr.Side]
		if tr.Why != want || !near(tr.Exit, price) || tr.ExitTime != spike.T {
			t.Errorf("trade %+v", tr)
		}
	}

	// 全部平仓 closes all that is open at once.
	click(t, tt, "买入")
	click(t, tt, "卖出")
	click(t, tt, "全部平仓")
	if len(r.sim.Positions) != 0 || len(r.sim.Trades) != 5 {
		t.Fatalf("全部平仓: open %+v, %d trades", r.sim.Positions, len(r.sim.Trades))
	}
}

// With no buying power left, 买入 opens nothing and says so.
func TestReplayOrderWithoutMargin(t *testing.T) {
	a := testApp()
	a.cutAt(len(a.bars) - 40)
	a.replayOrder(1)
	a.replayOrder(-1)
	if len(a.replay.sim.Positions) != 1 || !noticeHas(a, "可用保证金不够，开不了新仓") {
		t.Fatalf("all the buying power twice: %+v", a.replay.sim.Positions)
	}
}

// Live, the position's tag works the same: SL dragged out of it sets the
// stop-loss, kept with the settings, and × closes the position.
func TestPaperLiveTagStops(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.DrawTools = false
	a.set.Paper.On = true
	tt := newTester(a, true)
	click(t, tt, "买入")
	acct := &a.set.Paper.Acct
	if len(acct.Positions) != 1 {
		t.Fatalf("not long: %+v", acct.Positions)
	}
	id := acct.Positions[0].ID
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	at := func(part paperPart) ui.Point {
		t.Helper()
		for _, h := range a.paperHits {
			if h.id == id && h.part == part {
				return testPoint(a.bounds.X+h.r.X+h.r.W/2, a.bounds.Y+h.r.Y+h.r.H/2)
			}
		}
		t.Fatalf("no part %d on the chart: %+v", part, a.paperHits)
		return ui.Point{}
	}
	price, _ := a.livePrice()
	from := at(partSL)
	to := testPoint(from.X, chartTop(a)+a.shown.y(price*0.99, a.axis))
	tt.Press(from, 0)
	tt.MoveTo(to)
	tt.Release(to)
	tt.Frame()
	sl := acct.Positions[0].SL
	if sl <= 0 || sl >= price || math.Abs(sl-price*0.99) > price*0.002 {
		t.Fatalf("stop-loss %v, want about %v", sl, price*0.99)
	}
	if kept := loadSettings(a.file).Paper.Acct; len(kept.Positions) != 1 || kept.Positions[0].SL != sl {
		t.Fatalf("kept %+v", kept.Positions)
	}
	tt.ClickAt(at(partClose))
	tt.Frame()
	if len(acct.Positions) != 0 || len(acct.Trades) != 1 {
		t.Fatalf("× did not close it: %+v", acct)
	}
}
