package main

import (
	"math"
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/market"
)

// Anchored VWAP (avwap): cumulative volume-weighted average price and optional
// ±Nσ volume-weighted standard deviation bands anchored to a chosen bar's time.

// avwapPoint holds the anchored VWAP and volume-weighted standard deviation at
// bar index Idx.
type avwapPoint struct {
	Idx   int
	VWAP  float64
	Stdev float64
}

// computeAnchoredVWAP computes cumulative VWAP and weighted Welford standard
// deviation from the first bar with T >= anchorT to the end of bars. When no
// bar from anchorIdx onward has positive volume (e.g. Forex), each bar falls
// back to equal weight 1 (anchored TWAP). When some bars have volume and a
// bar has non-positive volume, the previous VWAP and Stdev carry forward.
func computeAnchoredVWAP(bars []market.Bar, anchorT int64) (anchorIdx int, pts []avwapPoint) {
	if len(bars) == 0 {
		return -1, nil
	}
	anchorIdx = sort.Search(len(bars), func(i int) bool { return bars[i].T >= anchorT })
	if anchorIdx >= len(bars) {
		return -1, nil
	}

	hasVol := false
	for i := anchorIdx; i < len(bars); i++ {
		if v := bars[i].V; v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			hasVol = true
			break
		}
	}

	pts = make([]avwapPoint, 0, len(bars)-anchorIdx)
	var sumV, mean, m2, stdev float64
	have := false
	for i := anchorIdx; i < len(bars); i++ {
		b := bars[i]
		tp := (b.H + b.L + b.C) / 3
		w := 1.0
		if hasVol {
			if b.V > 0 && !math.IsNaN(b.V) && !math.IsInf(b.V, 0) {
				w = b.V
			} else {
				w = 0
			}
		}
		if w > 0 {
			if sumV == 0 {
				sumV, mean, m2, stdev = w, tp, 0, 0
			} else {
				sumV += w
				delta := tp - mean
				mean += (w / sumV) * delta
				m2 += w * delta * (tp - mean)
				stdev = math.Sqrt(max(m2/sumV, 0))
			}
			have = true
			pts = append(pts, avwapPoint{Idx: i, VWAP: mean, Stdev: stdev})
		} else if have {
			pts = append(pts, avwapPoint{Idx: i, VWAP: mean, Stdev: stdev})
		} else {
			// Leading zero-volume bar before the first volume bar: anchor at its
			// typical price without polluting sumV.
			pts = append(pts, avwapPoint{Idx: i, VWAP: tp, Stdev: 0})
		}
	}
	return anchorIdx, pts
}

type avwapMemo struct {
	bars       barStamp
	anchor     int64
	gen, index int
	points     []avwapPoint
}

func (a *application) anchored(bars []market.Bar, d *drawing) (int, []avwapPoint) {
	state := a.renderState()
	stamp, anchor := a.barStamp(bars), d.Pts[0].T
	if m, ok := state.anchors[d.ID]; ok && m.bars == stamp && m.anchor == anchor && m.gen == a.gen {
		return m.index, m.points
	}
	i, points := computeAnchoredVWAP(bars, anchor)
	if state.anchors == nil || len(state.anchors) > len(a.set.Drawings[a.symbol])+1 {
		state.anchors = make(map[int64]avwapMemo)
	}
	state.anchors[d.ID] = avwapMemo{stamp, anchor, a.gen, i, points}
	return i, points
}

// The first VWAP is always the anchor bar's typical price, including on
// zero-volume bars. Placing its grip needs only the binary search.
func avwapStart(bars []market.Bar, t int64) (int, float64) {
	i := sort.Search(len(bars), func(i int) bool { return bars[i].T >= t })
	if i == len(bars) {
		return -1, 0
	}
	b := bars[i]
	return i, (b.H + b.L + b.C) / 3
}

// clampAVWAPAnchor keeps an anchored VWAP's anchor within bars and aligns its
// stored price to the anchor bar's VWAP.
func clampAVWAPAnchor(d *drawing, bars []market.Bar) {
	if len(bars) == 0 || len(d.Pts) == 0 {
		return
	}
	if d.Pts[0].T < bars[0].T {
		d.Pts[0].T = bars[0].T
	} else if d.Pts[0].T > bars[len(bars)-1].T {
		d.Pts[0].T = bars[len(bars)-1].T
	}
	if i, price := avwapStart(bars, d.Pts[0].T); i >= 0 {
		d.Pts[0] = point{T: bars[i].T, P: price}
	}
}

// avwapAnchorXY is the plot-relative coordinate of d's anchor marker.
func avwapAnchorXY(m mapper, d *drawing) (x, y float32, ok bool) {
	i, price := avwapStart(m.bars, d.Pts[0].T)
	if i < 0 {
		return 0, 0, false
	}
	return m.v.x(i, m.w, len(m.bars)), m.y(price), true
}

// drawAVWAP renders the anchored VWAP curve, optional ±BandMult*σ bands and
// fill, and the anchor marker ring/dot.
func (a *application) drawAVWAP(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing) {
	anchorIdx, pts := a.anchored(m.bars, d)
	if anchorIdx < 0 || len(pts) == 0 {
		return
	}
	n := len(m.bars)
	from, to := m.v.span(m.w, n)
	visStart := max(from-1, anchorIdx)
	visEnd := min(to+1, n-1)
	if visEnd < visStart {
		return
	}
	i0, i1 := visStart-anchorIdx, visEnd-anchorIdx
	col, w := drawColor(d, k), lineWidth(d)
	bandCol := d.Color2.or(col)

	xOf := func(i int) float32 { return plot.X + m.v.x(pts[i].Idx, m.w, n) }
	yOf := func(pr float64) float32 { return plot.Y + m.y(pr) }

	if d.BandMult > 0 && i1 > i0 {
		upper := func(i int) float32 { return yOf(pts[i].VWAP + d.BandMult*pts[i].Stdev) }
		lower := func(i int) float32 { return yOf(pts[i].VWAP - d.BandMult*pts[i].Stdev) }
		if backOn(d) {
			fillPieces(p, xOf, upper, lower, i0, i1, bandCol.Alpha(fibOpacity(d)))
		}
		bw := max(w-0.5, 1)
		bc := bandCol.Alpha(0.75)
		strokeCurve(p, xOf, upper, i0, i1, bw, bc, lineDashed)
		strokeCurve(p, xOf, lower, i0, i1, bw, bc, lineDashed)
	}

	strokeCurve(p, xOf, func(i int) float32 { return yOf(pts[i].VWAP) }, i0, i1, w, col, d.Style)

	// Anchor marker ring/dot so the anchor candle is clear even when unselected.
	ax, ay := xOf(0), yOf(pts[0].VWAP)
	if ax >= plot.X-8 && ax <= plot.X+plot.W+8 && ay >= plot.Y-8 && ay <= plot.Y+plot.H+8 {
		const r = 4.5
		ring := ui.Rect{X: ax - r, Y: ay - r, W: 2 * r, H: 2 * r}
		p.Fill(ring, a.set.Chart.Background.or(k.bg), r)
		p.Border(ring, col, 1.5, r)
		p.Fill(ui.Rect{X: ax - 2, Y: ay - 2, W: 4, H: 4}, col, 2)
	}
}

// hitAVWAP reports whether plot-relative x, y lies on d's anchor, main curve,
// or visible ±BandMult*σ band lines.
func (a *application) hitAVWAP(m mapper, d *drawing, x, y float32) bool {
	anchorIdx, pts := a.anchored(m.bars, d)
	if anchorIdx < 0 || len(pts) == 0 {
		return false
	}
	n := len(m.bars)
	ax, ay := m.v.x(anchorIdx, m.w, n), m.y(pts[0].VWAP)
	if math.Hypot(float64(x-ax), float64(y-ay)) <= hitTolerance+2 {
		return true
	}
	from, to := m.v.span(m.w, n)
	left := int(math.Floor(float64(m.v.index(x-hitTolerance, m.w, n)))) - 1
	right := int(math.Ceil(float64(m.v.index(x+hitTolerance, m.w, n)))) + 1
	visStart := max(from-1, anchorIdx, left)
	visEnd := min(to+1, n-1, right)
	if visEnd <= visStart {
		return false
	}
	i0, i1 := visStart-anchorIdx, visEnd-anchorIdx
	for i := i0; i < i1; i++ {
		x0 := m.v.x(pts[i].Idx, m.w, n)
		x1 := m.v.x(pts[i+1].Idx, m.w, n)
		if x < x0-hitTolerance || x > x1+hitTolerance {
			continue
		}
		y0, y1 := m.y(pts[i].VWAP), m.y(pts[i+1].VWAP)
		if distSeg(x, y, x0, y0, x1, y1) <= hitTolerance {
			return true
		}
		if d.BandMult > 0 {
			u0, u1 := m.y(pts[i].VWAP+d.BandMult*pts[i].Stdev), m.y(pts[i+1].VWAP+d.BandMult*pts[i+1].Stdev)
			if distSeg(x, y, x0, u0, x1, u1) <= hitTolerance {
				return true
			}
			l0, l1 := m.y(pts[i].VWAP-d.BandMult*pts[i].Stdev), m.y(pts[i+1].VWAP-d.BandMult*pts[i+1].Stdev)
			if distSeg(x, y, x0, l0, x1, l1) <= hitTolerance {
				return true
			}
		}
	}
	return false
}

// strokeCurve strokes a polyline across indices i0..i1 in style, carrying the
// dash/dot phase seamlessly across vertices so curves look even.
func strokeCurve(p *ui.Painter, x, y func(int) float32, i0, i1 int, w float32, c s.Color, style int) {
	if i1 <= i0 {
		return
	}
	l := liner{p: p, w: w, c: c}
	if style == lineSolid {
		l.moveTo(x(i0), y(i0))
		for i := i0 + 1; i <= i1; i++ {
			l.lineTo(x(i), y(i))
		}
		l.flush()
		return
	}
	on, off := max(4, 3*w), max(3, 2*w)
	if style == lineDotted {
		on, off = w, max(2, 1.6*w)
	}
	period := on + off
	var phase float32
	ax, ay := x(i0), y(i0)
	for i := i0 + 1; i <= i1; i++ {
		bx, by := x(i), y(i)
		dx, dy := bx-ax, by-ay
		seg := float32(math.Hypot(float64(dx), float64(dy)))
		if seg > 0 && !math.IsInf(float64(seg), 0) {
			var pos float32
			for pos < seg {
				if phase < on {
					step := min(on-phase, seg-pos)
					if step <= 0 {
						break
					}
					t0, t1 := pos/seg, (pos+step)/seg
					l.moveTo(ax+dx*t0, ay+dy*t0)
					l.lineTo(ax+dx*t1, ay+dy*t1)
					pos += step
					phase += step
				} else {
					step := min(period-phase, seg-pos)
					if step <= 0 {
						break
					}
					pos += step
					phase += step
				}
				if phase >= period-1e-4 {
					phase = 0
				}
			}
		}
		ax, ay = bx, by
	}
	l.flush()
}
