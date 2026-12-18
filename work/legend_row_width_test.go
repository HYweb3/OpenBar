package main

import (
	"strings"
	"testing"
)

// TestLegendRowHoverWidthTracksContent verifies a short indicator's legend
// row (and its hover background) is sized to its own content, not stretched
// across the full legend column widened by a longer row beside it. Before the
// fix, ui.Row's default AlignSelf: Stretch made both rows the same width (the
// column's), so hovering SuperTrend showed a wide blank background to the
// right of its readout.
func TestLegendRowHoverWidthTracksContent(t *testing.T) {
	a := withIndicators("ma", "ma")
	// One long readout, one short: the long one widens the legend column.
	a.indicators[0].Params = []float64{5, 10, 20, 30, 60, 120, 240, 480}
	a.indicators[1].Params = []float64{5}
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()

	longLabel := strings.TrimSpace("MA " + a.indicators[0].paramText())
	shortLabel := strings.TrimSpace("MA " + a.indicators[1].paramText())
	long, okL := tt.Find(longLabel)
	short, okS := tt.Find(shortLabel)
	if !okL || !okS {
		t.Fatalf("legend rows not found: long=%q short=%q", longLabel, shortLabel)
	}
	// The short row must not be stretched to the column width set by the long
	// row. Allow a small margin for padding/margins.
	if short.W >= long.W-40 {
		t.Fatalf("short legend row is stretched: short.W=%v long.W=%v", short.W, long.W)
	}

	// Hover the short row: its buttons appear, but even then the row must stay
	// clearly narrower than the full column (no wide blank hover background).
	tt.MoveTo(testPoint(short.X+8, short.Y+short.H/2))
	tt.Frame()
	tt.Frame()
	shortHover, okH := tt.Find(shortLabel)
	if !okH {
		t.Fatal("short row not found while hovered")
	}
	if shortHover.W >= long.W-10 {
		t.Fatalf("hovered short legend row still stretched: hover.W=%v long.W=%v", shortHover.W, long.W)
	}
}
