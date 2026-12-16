package main

import (
	"math"
	"strings"
	"testing"

	"candle/market"
	"candle/pine"
)

// chanPath is bars walking straight between the turning points, eight bars
// to a leg, each bar's range a little wider than its body.
func chanPath(turns ...float64) []market.Bar {
	var bars []market.Bar
	for i := 1; i < len(turns); i++ {
		for s := range 8 {
			o := turns[i-1] + (turns[i]-turns[i-1])*float64(s)/8
			c := turns[i-1] + (turns[i]-turns[i-1])*float64(s+1)/8
			bars = append(bars, makeBar(len(bars), o, max(o, c)+0.2, min(o, c)-0.2, c))
		}
	}
	return bars
}

// 缠论 finds the zone three overlapping strokes make, and the type-3 buy
// point where the pullback after leaving it stays above it; it draws the
// same objects bar by bar as in one run.
func TestChanZoneAndThirdBuy(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112)
	_, m := runShippedScript(t, "chan", bars, nil)

	boxes := m.Boxes()
	if len(boxes) == 0 {
		t.Fatal("no zone")
	}
	z := boxes[0]
	// A zone now waits for the entering leg so class-1 divergence has an
	// area to compare; that shifts the overlap one stroke later.
	if math.Abs(z.Top-90.2) > 0.5 || math.Abs(z.Bottom-84.8) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want about 84.8–90.2: the overlap of three strokes plus the entering leg", z.Bottom, z.Top)
	}
	var buys, sells int
	for _, lb := range m.Labels() {
		switch lb.Text {
		case "3B":
			buys++
			if math.Abs(lb.Y-95) > 0.5 || lb.Y <= z.Top {
				t.Fatalf("3B at %.2f, want the pullback's low 95, above the zone's top %.2f", lb.Y, z.Top)
			}
		case "3S":
			sells++
		default:
			if han(lb.Text) {
				t.Errorf("label %q is Chinese", lb.Text)
			}
		}
	}
	if buys != 1 || sells != 0 {
		t.Fatalf("%d 3B and %d 3S, want one 3B", buys, sells)
	}

	k, _ := kindOf("chan")
	if n := len(k.script.Alerts); n != 11 {
		t.Fatalf("%d alert conditions, want 11", n)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// Local enhanced chan keeps the class-1/2 divergence logic, so a zone waits
// for its entering leg and a third-buy pullback does not open a second zone
// from its own top. With this path the local algorithm draws one zone
// (84.8-90.2) and one 3B at the pullback low 94.8.
func TestChanZoneAfterThirdBuyLocalBehavior(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 98, 125, 118, 130)
	_, m := runShippedScript(t, "chan", bars, nil)
	boxes := m.Boxes()
	if len(boxes) != 1 {
		t.Fatalf("%d zones, want one local zone: %+v", len(boxes), boxes)
	}
	z := boxes[0]
	if math.Abs(z.Top-90.2) > 0.5 || math.Abs(z.Bottom-84.8) > 0.5 {
		t.Fatalf("zone %.2f-%.2f, want 84.8-90.2", z.Bottom, z.Top)
	}
	var bsp int
	for _, lb := range m.Labels() {
		if lb.Text == "3B" {
			bsp++
			if math.Abs(lb.Y-94.8) > 0.5 {
				t.Fatalf("3B at %.2f, want the pullback low 94.8", lb.Y)
			}
		}
	}
	if bsp != 1 {
		t.Fatalf("%d 3B, want one", bsp)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// Strokes alternate up and down, and each spans at least the bars the
// input asks between its fractals.
func TestChanStrokesAlternate(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112, 90, 98, 70)
	_, m := runShippedScript(t, "chan", bars, nil)
	prev, strokes := 0.0, 0
	for _, l := range m.Lines() {
		// Width 1 is a stroke, except the dashed unconfirmed candidate.
		if l.Width != 1 || l.Style == pine.LineDashed {
			continue
		}
		strokes++
		d := math.Copysign(1, l.Y2-l.Y1)
		if d == prev {
			t.Fatalf("two strokes the same way in a row: %+v", l)
		}
		if l.X2-l.X1 < 4 {
			t.Fatalf("stroke over %d bars: %+v", l.X2-l.X1, l)
		}
		prev = d
	}
	if strokes < 10 {
		t.Fatalf("%d strokes for 13 legs", strokes)
	}
}

// chanWarmBars prepends a slow rise so the MACD histogram has real positive
// and negative area by the time the first zone forms. chanPath on its own
// starts with a long fall whose histogram has no positive area yet, so a
// divergence cannot be measured there.
func chanWarmBars(n int, start, end float64, turns ...float64) []market.Bar {
	var bars []market.Bar
	for i := 0; i < n; i++ {
		p := start + (end-start)*float64(i)/float64(n)
		bars = append(bars, makeBar(len(bars), p, p+0.2, p-0.2, p))
	}
	for i := 1; i < len(turns); i++ {
		for s := 0; s < 8; s++ {
			o := turns[i-1] + (turns[i]-turns[i-1])*float64(s)/8
			c := turns[i-1] + (turns[i]-turns[i-1])*float64(s+1)/8
			bars = append(bars, makeBar(len(bars), o, max(o, c)+0.2, min(o, c)-0.2, c))
		}
	}
	return bars
}

// A class-1 buy needs price to break the entering leg's low on a new low
// while the leaving leg's MACD area stays weak against the entering leg.
func TestChanClassOneBuyUsesMACDDivergence(t *testing.T) {
	// 100 -> 70 is the strong entering leg. After the zone, 88 is a failed
	// retest and 68 is a marginal new low: lower price, smaller MACD area.
	bars := chanWarmBars(50, 90, 100, 100, 70, 85, 78, 82, 75, 88, 68, 80, 72, 78)
	_, m := runShippedScript(t, "chan", bars, nil)

	var buy1 int
	for _, lb := range m.Labels() {
		if lb.Text == "1B" {
			buy1++
			if lb.Y >= 70 || lb.Y < 66 {
				t.Fatalf("1B at %.2f, want the marginal new low near 68 (below the entering low 70)", lb.Y)
			}
		}
	}
	if buy1 != 1 {
		t.Fatalf("%d class-1 buys, want one", buy1)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// divRatio is the user's definition of how weak the leaving leg must be.
// Tightening it from 0.8 to 0.1 must reject the same marginal new low.
func TestChanDivRatioControlsSensitivity(t *testing.T) {
	bars := chanWarmBars(50, 90, 100, 100, 70, 85, 78, 82, 75, 88, 68, 80, 72, 78)
	// biGap, showFx, showBi, showCandidate, showSeg, showZs, showBsp,
	// showBsp12, divRatio.
	strict := []float64{4, 0, 1, 1, 1, 1, 1, 1, 0.1}
	_, m := runShippedScript(t, "chan", bars, strict)
	for _, lb := range m.Labels() {
		if lb.Text == "1B" {
			t.Fatal("divRatio=0.1 accepted a leaving leg that is not weak enough")
		}
	}
}

// The newest, unconfirmed stroke is a dashed candidate: visible for reading,
// never a source of alerts or labels.
func TestChanCandidateIsDashedAndSilent(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112)
	_, m := runShippedScript(t, "chan", bars, nil)
	var dashed int
	for _, l := range m.Lines() {
		if l.Style == pine.LineDashed && l.Width == 1 {
			dashed++
		}
	}
	if dashed == 0 {
		t.Fatal("no dashed candidate stroke")
	}
	for _, lb := range m.Labels() {
		if strings.HasPrefix(lb.Text, "候选") {
			t.Fatal("candidate produced an alert label")
		}
	}

	_, noCand := runShippedScript(t, "chan", bars, []float64{4, 0, 1, 0, 1, 1, 1, 1, 0.8})
	for _, l := range noCand.Lines() {
		if l.Style == pine.LineDashed && l.Width == 1 {
			t.Fatal("candidate still drawn with showCandidate=false")
		}
	}
}
