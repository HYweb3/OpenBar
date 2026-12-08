package main

import "testing"

// The button in the middle of the watchlist's edge folds it away to a strip,
// the charts taking the room, and the strip's button brings it back as it was.
func TestWatchFold(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	// The button is on the column's edge, half over the chart, in the middle.
	edge := float32(1320 - watchW)
	if r, ok := tt.Find("折叠自选列表"); !ok || r.X+r.W/2 < edge-2 || r.X+r.W/2 > edge+2 {
		t.Fatalf("the button is at %v, not on the edge %v", r, edge)
	}
	w := a.set.Chart.WatchW
	before := a.plotW
	click(t, tt, "折叠自选列表")
	if !a.set.Chart.WatchFolded {
		t.Fatal("not folded")
	}
	if a.plotW <= before {
		t.Fatalf("the chart is %v wide, was %v", a.plotW, before)
	}
	click(t, tt, "打开自选列表")
	if a.set.Chart.WatchFolded || a.set.Chart.WatchW != w {
		t.Fatalf("opened %v, wide %v, want %v", !a.set.Chart.WatchFolded, a.set.Chart.WatchW, w)
	}
	if a.plotW != before {
		t.Fatalf("the chart is %v wide, was %v", a.plotW, before)
	}
}

// The same, on the band under the charts: it folds down to a strip, the
// charts taking the room.
func TestWatchBandFold(t *testing.T) {
	a := mixedApp()
	a.set.Chart.Watchlist = "bottom"
	tt := newTester(a, false)
	// The button is on the band's top edge, half over the charts, in its middle.
	mid := a.watchBand.X + a.watchBand.W/2
	if r, ok := tt.Find("折叠自选列表"); !ok || r.X+r.W/2 < mid-2 || r.X+r.W/2 > mid+2 {
		t.Fatalf("the button is at %v, not in the middle %v of the band", r, mid)
	}
	h := a.set.Chart.WatchH
	before := a.plotH
	click(t, tt, "折叠自选列表")
	if !a.set.Chart.WatchFolded {
		t.Fatal("not folded")
	}
	if a.plotH <= before {
		t.Fatalf("the chart is %v high, was %v", a.plotH, before)
	}
	click(t, tt, "打开自选列表")
	if a.set.Chart.WatchFolded || a.set.Chart.WatchH != h {
		t.Fatalf("opened %v, high %v, want %v", !a.set.Chart.WatchFolded, a.set.Chart.WatchH, h)
	}
	if a.plotH != before {
		t.Fatalf("the chart is %v high, was %v", a.plotH, before)
	}
}
