package main

import (
	"slices"
	"strings"
	"testing"
)

// Each switch of VPVR's 样式 page takes its own part off the chart, and its
// prices out of the legend, and brings it back: the bars, the POC, the
// value area.
func TestVPVRStyleSwitches(t *testing.T) {
	a := withIndicators("vpvr")
	tt := newTester(a, true)
	defer tt.Close()
	ind := &a.indicators[0]
	kind, _ := kindOf("vpvr")
	from, to, _ := a.visibleSpan()
	poc := a.vpvrProfile(ind, from, to).POC
	m := a.mapper()
	pocLine := func() bool {
		img := tt.Image()
		wx, wy := win(a, 20, m.y(poc)) // left of the bars, which stand on the right
		return near8(img.RGBAAt(int(wx), int(wy)), ind.color(kind, 1), 45)
	}
	legend := func(name string) bool {
		return slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, name) })
	}
	set := func(plot int, hidden bool) []byte {
		ind.setPlotHidden(3, plot, hidden)
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		return slices.Clone(tt.Image().Pix)
	}
	whole := set(1, false)
	if !pocLine() || !legend("POC") || !legend("VAH") || !legend("VAL") {
		t.Fatalf("not whole to begin with: POC line %v, texts %q", pocLine(), tt.Texts())
	}
	for plot, name := range []string{"the bars", "POC", "VA"} {
		if slices.Equal(set(plot, true), whole) || legend(name) || plot == 1 && pocLine() {
			t.Errorf("%s: still there, switched off", name)
		}
		if plot != 1 && !pocLine() {
			t.Errorf("%s: took the POC with it", name)
		}
		if !slices.Equal(set(plot, false), whole) {
			t.Errorf("%s: not back as before", name)
		}
	}
}
