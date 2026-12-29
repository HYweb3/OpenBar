package main

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The highest and lowest bars in sight are labeled beside their wicks: on
// the right of a bar, unless the label would run off the chart, then on
// its left, whole either way.
func TestHighLowMarksStayOnTheChart(t *testing.T) {
	for _, c := range []struct {
		name string
		dark bool
		high func(from, to int) int // the bar made the highest
	}{
		{"highlow-left-light", false, func(from, to int) int { return from + 1 }},
		{"highlow-right-dark", true, func(from, to int) int { return to }},
	} {
		a := testApp()
		a.set.Chart.TopMargin = 20 // the high clear of the legend
		tt := newTester(a, c.dark)
		n := len(a.bars)
		from, to := a.view.span(a.plotW, n)
		hi, lo := c.high(from, to), (from+to)/2
		a.bars[hi].H *= 1.03 // far above the rest, so the label's row has nothing else in it
		a.bars[lo].L *= 0.97
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		shot(t, tt, c.name)
		img := tt.Image()
		left, top := chartLeft(a), chartTop(a)
		for _, m := range []struct {
			i     int
			price float64
		}{{hi, a.bars[hi].H}, {lo, a.bars[lo].L}} {
			x, y := left+a.view.x(m.i, a.plotW, n), top+a.shown.y(m.price, a.axis)
			// Against the chart's background: a sample of the strip's own
			// can land on the wick or the label's arrow.
			k := paletteFor(c.dark)
			bg := color.RGBA{k.bg.R, k.bg.G, k.bg.B, 255}
			strip := func(x0, x1 float32) int {
				return inkBoxOn(img, ui.Rect{X: x0, Y: y - 7, W: x1 - x0, H: 14}, bg)[0]
			}
			lw, rw := strip(left+1, x-2), strip(x+2, left+a.plotW-1)
			if lw > 0 == (rw > 0) || max(lw, rw) < 40 {
				t.Errorf("%s: bar %d's label %d wide on the left, %d on the right; want one side, whole", c.name, m.i, lw, rw)
			}
			if right := m.i == to && m.price == a.bars[hi].H; right && rw > 0 {
				t.Errorf("%s: the newest bar's label is on its right, off the chart", c.name)
			}
		}
	}
}

// A high under the legend has its label below the legend, not on it; the
// legend's ^ folds the rows of the indicators over the candles away, and
// opens them again.
func TestHighLowMarkClearsTheLegend(t *testing.T) {
	a := withIndicators("ma")
	tt := newTester(a, false)
	n := len(a.bars)
	from, _ := a.view.span(a.plotW, n)
	hi := from + 1 // under the legend, with no room on its left
	a.bars[hi].H *= 1.1
	a.cell.repaintData()
	tt.Frame()
	tt.Frame()
	shot(t, tt, "highlow-legend")
	legend := a.legendBox
	legend.X, legend.Y = legend.X+a.bounds.X, legend.Y+a.bounds.Y
	x, y := chartLeft(a)+a.view.x(hi, a.plotW, n), chartTop(a)+a.shown.y(a.bars[hi].H, a.axis)
	if y < legend.Y || y > legend.Y+legend.H || x > legend.X+legend.W {
		t.Fatalf("the high's tip at %v, %v is not under the legend %+v", x, y, legend)
	}
	below := ui.Rect{X: x + 10, Y: legend.Y + legend.H + 1, W: 90, H: 16}
	if w := inkBox(tt.Image(), below)[0]; w < 40 {
		t.Fatalf("the high's label is not below the legend: %v wide there", w)
	}

	if !tt.HasText("MA") {
		t.Fatal("no MA row in the legend")
	}
	h := a.legendBox.H
	click(t, tt, "收起指标")
	if !a.indCollapsed || a.legendBox.H >= h || tt.HasText("MA ") {
		t.Fatalf("folded %v, legend %v high (was %v)", a.indCollapsed, a.legendBox.H, h)
	}
	click(t, tt, "展开指标")
	if a.indCollapsed || a.legendBox.H != h {
		t.Fatalf("opened %v, legend %v high, want %v", !a.indCollapsed, a.legendBox.H, h)
	}
}

// A high in the clear beside the legend's short rows, though within its
// longest one's width, keeps its label by its tip.
func TestHighLowMarkStaysByItsTip(t *testing.T) {
	a, tt := tabletWithEMAs(t)
	cl := a.cells[0]
	n := len(cl.bars)
	b, legend := cl.chartEl.Bounds(), cl.legendBox
	hi := int(cl.view.index(legend.X+legend.W*0.72, cl.plotW, n))
	top := 0.0
	for _, bar := range cl.bars {
		top = max(top, bar.H)
	}
	cl.bars[hi].H = top * 1.02
	cl.repaintData()
	tt.Frame()
	tt.Frame()
	shot(t, tt, "highlow-beside-legend")
	x, y := b.X+cl.view.x(hi, cl.plotW, n), b.Y+cl.shown.y(cl.bars[hi].H, cl.axis)
	if y > b.Y+legend.Y+legend.H || x > b.X+legend.X+legend.W {
		t.Fatalf("the tip at %v, %v is not within the legend's box %+v", x, y, legend)
	}
	if w := inkBox(tt.Image(), ui.Rect{X: x + 19, Y: y - 6, W: 60, H: 12})[0]; w < 25 {
		t.Errorf("no label by the tip: %v wide there", w)
	}
}

func tabletWithEMAs(t *testing.T) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.mobile, a.set.DrawTools = true, false
	k, _ := kindOf("ema")
	a.addIndicator(k)
	a.addIndicator(k)
	tt := ui.NewTester(func() { a.render() }, 1180, 820)
	tt.Frame()
	tt.Frame()
	return a, tt
}
