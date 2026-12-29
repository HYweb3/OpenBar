package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The measure, as TradingView's: from the ruler in the column of tools, or
// a press with Shift held over the chart, a box stretches from where the
// press was to the pointer and reads out the move in price and percent, the
// bars and time it spans and what traded in them. Letting go of a drag, or
// a second click, pins it; the next click, or Escape, takes it away. It is
// never a drawing: nothing is kept, nothing to undo.

var rulerIcon = svg("<path d='M2 11.3 11.3 2 14 4.7 4.7 14z'/><path d='M5.2 8.1l1.3 1.3M7.1 6.2l.9.9M9 4.3l1.3 1.3'/>")

// ruler is the measure's state on a chart.
type ruler struct {
	state    rulerState
	from, to point
}

type rulerState int

const (
	rulerOff     rulerState = iota
	rulerFollows            // its end follows the pointer
	rulerPinned             // it stays, till the next click
)

// measureInput takes the pointer for the measure, before the drawings do:
// it reports whether it took the event.
func (a *application) measureInput(ev ui.PointerEvent, inPlot bool, m mapper) bool {
	at := func() point { return m.snap(ev.X, ev.Y, a.magnet(false)) }

	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || !inPlot {
			return false
		}
		switch a.ruler.state {
		case rulerPinned:
			a.clearRuler()
			return true
		case rulerFollows: // the second click of click, move, click
			a.ruler.to, a.ruler.state = at(), rulerPinned
			return true
		}
		shift := ev.Mods&ui.Shift != 0 && a.tool == "" && a.creating == nil
		if _, grip := a.hitDrawing(m, ev.X, ev.Y); shift && grip >= 0 { // the grip's drag, held at 45°
			shift = false
		}
		if a.tool != "measure" && !shift {
			return false
		}
		pt := at()
		a.ruler = ruler{state: rulerFollows, from: pt, to: pt}
		a.drag, a.pressX, a.pressY, a.dragged = dragMeasure, ev.X, ev.Y, false
		return true
	case ui.PointerMove:
		if a.ruler.state != rulerFollows {
			return false
		}
		if a.drag == dragMeasure && ev.Button == 0 && math.Hypot(float64(ev.X-a.pressX), float64(ev.Y-a.pressY)) > 4 {
			a.dragged = true
		}
		a.ruler.to = at()
		return true
	case ui.PointerRelease, ui.PointerCancel:
		if a.drag != dragMeasure {
			return false
		}
		a.drag = dragNone
		if a.dragged { // stretched by a drag: letting go pins it
			a.ruler.to, a.ruler.state = at(), rulerPinned
		}
		return true
	}
	return false
}

// clearRuler takes the measure away, and the ruler out of hand.
func (a *application) clearRuler() {
	a.ruler = ruler{}
	if a.drag == dragMeasure {
		a.drag = dragNone
	}
	if a.tool == "measure" {
		a.tool = ""
	}
}

// measureLines are what the measure from from to to reads: the move in
// price and percent, the bars and the time, and, where the market counts
// it, the volume of the bars it spans. Prices show dec decimals.
func (a *application) measureLines(m mapper, from, to point, dec int) []string {
	move, pct := to.P-from.P, 0.0
	if from.P != 0 {
		pct = move / math.Abs(from.P) * 100 // an indicator's may be below zero
	}
	i0, i1 := m.idx(from.T), m.idx(to.T)
	bars := int(math.Round(i1 - i0))
	lines := []string{
		fmt.Sprintf("%s (%+.2f%%)", commas(formatSigned(move, dec)), pct),
		lang.F("%d 根K线 · %s", bars, spanText(to.T-from.T)),
	}
	if hasVolume(a.symbol) {
		lo := max(int(math.Round(min(i0, i1))), 0)
		hi := min(int(math.Round(max(i0, i1))), len(m.bars)-1)
		vol := 0.0
		for i := lo; i <= hi; i++ {
			vol += m.bars[i].V
		}
		lines = append(lines, lang.F("成交量 %s", formatVolume(vol)))
	}
	return lines
}

// drawMeasure draws the measure: a box from where it began to where it
// ends, blue rising and red falling, arrows across its middle each way,
// and what it reads in a pill past the end it points to.
func (a *application) drawMeasure(p *ui.Painter, plot ui.Rect, m mapper, k palette) {
	r := a.ruler
	if r.state == rulerOff {
		return
	}
	x0, y0 := m.xy(r.from)
	x1, y1 := m.xy(r.to)
	x0, y0, x1, y1 = x0+plot.X, y0+plot.Y, x1+plot.X, y1+plot.Y
	col := k.accent
	if r.to.P < r.from.P {
		col = k.down
	}
	l, rt, top, bottom := min(x0, x1), max(x0, x1), min(y0, y1), max(y0, y1)
	p.Fill(ui.Rect{X: l, Y: top, W: rt - l, H: bottom - top}, col.Alpha(0.16), 0)
	cx, cy := (l+rt)/2, (top+bottom)/2
	strokeLine(p, cx, y0, cx, y1, 1.5, col, lineDashed)
	strokeLine(p, x0, cy, x1, cy, 1.5, col, lineDashed)
	head := func(x, y, dx, dy float32) { // an arrowhead at x, y pointing along dx, dy
		if dx == 0 && dy == 0 {
			return
		}
		px, py := -dy, dx
		strokeLine(p, x-dx*6+px*4, y-dy*6+py*4, x, y, 1.5, col, lineSolid)
		strokeLine(p, x-dx*6-px*4, y-dy*6-py*4, x, y, 1.5, col, lineSolid)
	}
	if y1 != y0 {
		head(cx, y1, 0, float32(math.Copysign(1, float64(y1-y0))))
	}
	if x1 != x0 {
		head(x1, cy, float32(math.Copysign(1, float64(x1-x0))), 0)
	}
	ink := onColor(col)
	var spans []ui.Span
	var bw, bh float32
	for i, s := range a.measureLines(m, r.from, r.to, a.chartDecimals(r.from.P)) {
		sp := span(s, 12, ink, map[bool]int{true: 600, false: 0}[i == 0])

		w, h := paintTextSize(p, 0, sp)
		spans, bw, bh = append(spans, sp), max(bw, w), bh+h
	}
	bw, bh = bw+16, bh+10
	// Past the end it points to, as the price range's; inside the plot.
	by := bottom + 6
	if r.to.P >= r.from.P && top-6-bh >= plot.Y || by+bh > plot.Y+plot.H {
		by = top - 6 - bh
	}
	by = min(max(by, plot.Y+2), plot.Y+plot.H-bh-2)
	bx := min(max(cx-bw/2, plot.X+2), plot.X+plot.W-bw-2)
	p.Fill(ui.Rect{X: bx, Y: by, W: bw, H: bh}, col, 4)
	ty := by + 5
	for _, sp := range spans {
		w, h := paintTextSize(p, 0, sp)
		p.RichText(bx+(bw-w)/2, ty, 0, sp)
		ty += h
	}
}
