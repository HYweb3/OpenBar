package main

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// A drawing is on the candles or in an indicator's pane, where its prices
// are the indicator's values. Drawings are the market's and indicators each
// chart's own, so a drawing keeps its indicator's kind beside its ID: a chart
// without that very indicator shows it in its first pane of the kind, and
// one with none keeps it out of sight until there is one again.

// paneRef is the indicator whose pane a drawing is in; zero, the candles'.
type paneRef struct {
	Kind string
	ID   int64
}

// noPane is the pane of a mapper with nothing to draw on: no drawing's.
const noPane = -1

func (a *application) paneRefOf(id int64) paneRef {
	for i := range a.indicators {
		if ind := &a.indicators[i]; id != 0 && ind.ID == id {
			return paneRef{Kind: ind.Kind, ID: id}
		}
	}
	return paneRef{}
}

// drawingIndicator is the indicator of this chart whose pane d is in, nil
// for none, and its kind, nil on the candles.
func (a *application) drawingIndicator(d *drawing) (*indicator, *indKind) {
	if d.Pane == (paneRef{}) {
		return nil, nil
	}
	k, ok := kindOf(d.Pane.Kind)
	if !ok || !k.pane {
		return nil, k
	}
	var first *indicator
	for i := range a.indicators {
		ind := &a.indicators[i]
		switch {
		case ind.Kind != d.Pane.Kind:
		case ind.ID == d.Pane.ID:
			return ind, k
		case first == nil:
			first = ind
		}
	}
	return first, k
}

// paneOf is the pane d is in, 0 for the candles'; false when this chart
// does not show it.
func (a *application) paneOf(d *drawing) (int64, bool) {
	if d.Pane == (paneRef{}) {
		return 0, true
	}
	ind, k := a.drawingIndicator(d)
	if ind == nil || k.broken != "" || !a.indShown(ind) {
		return 0, false
	}
	return ind.ID, true
}

// inPane reports whether d shows in m's pane.
func (a *application) inPane(d *drawing, m mapper) bool {
	id, ok := a.paneOf(d)
	return ok && id == m.pane && a.visible(d)
}

// mapperIn lays anchors out in pane id as the last frame did, false when it
// has none to draw on.
func (a *application) mapperIn(id int64) (mapper, bool) {
	if id == 0 {
		return a.mapper(), a.mapReady()
	}
	pv := a.paneViews[id]
	if pv == nil || len(a.bars) == 0 || a.plotW <= 0 || pv.ax.h <= 0 || pv.shown.hi <= pv.shown.lo {
		return mapper{pane: noPane}, false
	}
	_, panes := a.layout(a.boxH - timeH)
	for _, pn := range panes {
		ind := &a.indicators[pn.idx]
		if ind.ID != id {
			continue
		}
		k, ok := kindOf(ind.Kind)
		if !ok || k.broken != "" || !a.indShown(ind) {
			break
		}
		m := a.mapper()
		m.pane, m.top, m.h, m.sc, m.ax = id, pn.y, pn.h, pv.shown, pv.ax
		m.values = func(i int) []float64 { return a.valuesAt(ind, k, a.seriesFor(ind), i, false) }
		return m, true
	}
	return mapper{pane: noPane}, false
}

func (a *application) mapperOf(d *drawing) (mapper, bool) {
	id, ok := a.paneOf(d)
	if !ok {
		return mapper{pane: noPane}, false
	}
	return a.mapperIn(id)
}

// mapperAt is the mapper of the pane at y in the chart.
func (a *application) mapperAt(y float32) (mapper, bool) {
	if y >= 0 && y < a.plotH {
		return a.mapperIn(0)
	}
	if pn, ok := a.paneAt(y); ok {
		return a.mapperIn(a.indicators[pn.idx].ID)
	}
	return mapper{pane: noPane}, false
}

// inputMapper is the mapper the pointer at y acts in: what is being drawn,
// dragged or measured keeps to its pane wherever the pointer goes.
func (a *application) inputMapper(y float32) (mapper, bool) {
	switch {
	case a.creating != nil:
		return a.mapperOf(a.creating)
	case a.ruler.state == rulerFollows || a.drag == dragMeasure:
		return a.mapperIn(0)
	case a.drag == dragDrawing:
		if d := a.selected(); d != nil {
			return a.mapperOf(d)
		}
	}
	return a.mapperAt(y)
}

// drawingAt is the drawing at x, y in the chart, in any pane, and which of
// its grips is there.
func (a *application) drawingAt(x, y float32) (*drawing, int) {
	m, ok := a.mapperAt(y)
	if !ok || x < 0 || x >= a.plotW {
		return nil, -1
	}
	return a.hitDrawing(m, x, y-m.top)
}

// candleTool reports whether the tool kind reads the candles' prices or
// volume, which an indicator's pane has none of.
func candleTool(kind string) bool {
	return isPosition(kind) || slices.Contains([]string{"avwap", "vprange", "measure"}, kind)
}

// drawingDecimals is how many decimals d's value v shows.
func (a *application) drawingDecimals(d *drawing, v float64) int {
	ind, k := a.drawingIndicator(d)
	if k == nil {
		return a.chartDecimals(v)
	}
	if prec := ind.precision(k); prec >= 0 {
		return prec
	}
	switch v = math.Abs(v); {
	case k.decimals >= 0:
		return k.decimals
	case k.decimals == -2 && v >= 100:
		return 0
	case k.decimals == -2:
		return 2
	case k.decimals == -3:
		return min(autoDecimals(v), 8)
	}
	return a.chartDecimals(v)
}

// drawInteraction paints drawDrawingInteraction in m's pane of the chart r,
// the pointer at hx, hy in the chart.
func (a *application) drawInteraction(p *ui.Painter, r ui.Rect, m mapper, k palette, hx, hy float32, over bool) (dot bool) {
	if m.h <= 0 {
		return false
	}
	plot := ui.Rect{X: r.X, Y: r.Y + m.top, W: m.w, H: m.h}
	p.Clip(plot, 0, func() { dot = a.drawDrawingInteraction(p, plot, m, k, hx, hy-m.top, over) })
	return dot
}
