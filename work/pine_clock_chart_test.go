package main

import (
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

func TestPineClockLiveChart(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "clock.pine"), `//@version=5
indicator("Clock channel", overlay=true)
clock = str.tostring(hour(timenow, "GMT+8"))
total = 0.0
for i = 0 to 9
    total += close[i]
plot(total / 10, "Mean", color=color.lime)
if barstate.islast
    label.new(bar_index, close, clock)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:clock")
	if ind == nil {
		t.Fatal("clock indicator missing")
	}
	tt := newTester(a, true)
	defer tt.Close()
	s := a.seriesFor(ind)
	if s.vm == nil || s.vm.Err != nil {
		t.Fatalf("clock indicator failed: %+v", s)
	}
	history := slices.Clone(s.out[0][:len(a.bars)-1])
	runs := s.vm.Runs()
	r := a.chartEl.Bounds()
	for i := range 3 {
		tt.MoveTo(ui.Point{X: r.X + r.W/2 + float32(i)*5, Y: r.Y + r.H/3})
		tt.Frame()
	}
	if s.vm.Runs() != runs {
		t.Fatal("pointer movement reran the clock indicator")
	}
	last := a.bars[len(a.bars)-1]
	last.C += 100
	last.H = max(last.H, last.C)
	a.addBars([]market.Bar{last})
	a.cell.repaintData()
	tt.Frame()
	s = a.seriesFor(ind)
	if s.vm.Err != nil || s.vm.Runs() <= runs {
		t.Fatalf("live update did not complete: %v", s.vm.Err)
	}
	for i, v := range history {
		got := s.out[0][i]
		if got != v && !(math.IsNaN(got) && math.IsNaN(v)) {
			t.Fatalf("live update changed historical mean at bar %d: %v -> %v", i, v, got)
		}
	}
	want := 0.0
	for _, bar := range a.bars[len(a.bars)-10:] {
		want += bar.C / 10
	}
	if got := s.at(0, len(a.bars)-1); math.IsNaN(got) || math.Abs(got-want) > 1e-8 {
		t.Fatalf("live mean = %v, want %v", got, want)
	}
	if len(s.vm.Labels()) != 1 {
		t.Fatalf("live clock left %d labels", len(s.vm.Labels()))
	}
}
