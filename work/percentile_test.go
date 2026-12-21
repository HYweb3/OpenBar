package main

import (
	"math"
	"path/filepath"
	"slices"
	"testing"
)

func TestCustomPercentileAdaptivePane(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "percentile.pine"), `//@version=6
indicator("Adaptive percentiles", overlay=false)
length = input.int(500)
percentage = input.float(97)
wt = ta.ema(close, 21)
plot(ta.percentile_nearest_rank(wt, length, percentage), "Upper", color=color.red)
plot(ta.percentile_nearest_rank(wt, length, 100 - percentage), "Lower", color=color.green)
plot(wt, display=display.none)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	k, ok := kindOf("pine:percentile")
	if !ok || k.broken != "" || !k.pane {
		t.Fatalf("percentile script did not load as a pane: %+v", k)
	}
	a.addIndicator(k)
	ind := findInd(a, k.key)
	tt := newTester(a, true)
	tt.Frame()
	s := a.seriesFor(ind)
	if s.vm == nil || s.vm.Err != nil {
		t.Fatalf("percentile pane did not run: %+v", s.vm)
	}
	w := slices.Clone(s.vm.Plots[2][len(a.bars)-500:])
	slices.Sort(w)
	for j, rank := range []int{485, 15} {
		got, want := s.at(j, len(a.bars)-1), w[rank-1]
		if math.IsNaN(got) || got != want {
			t.Fatalf("percentile %d = %v, want %v", j, got, want)
		}
	}
	_, panes := a.layout(a.boxH - timeH)
	if len(panes) != 1 || tt.Image().Bounds().Empty() {
		t.Fatalf("percentile pane was not rendered: %d panes", len(panes))
	}
	shot(t, tt, "pine-percentile-adaptive")
}
