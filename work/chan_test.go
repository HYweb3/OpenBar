package main

import (
	"math"
	"testing"

	"candle/market"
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
	if math.Abs(z.Top-90) > 0.5 || math.Abs(z.Bottom-84) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want 84–90: the overlap of the first three strokes", z.Bottom, z.Top)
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
	if n := len(k.script.Alerts); n != 7 {
		t.Fatalf("%d alert conditions, want 7", n)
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
		if l.Width != 1 {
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
