package main

import (
	"math"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// Visible Range Volume Profile (VPVR): histograms volume across price levels
// within the bars currently in sight, marking the Point of Control (POC) and
// the Value Area (VAH–VAL) behind the candles.

// vpvrBin is one price bucket of a volume profile.
type vpvrBin struct {
	Lo, Hi, Up, Down, Total float64
}

// vpvrProfile is the volume distribution across a range of bars.
type vpvrProfile struct {
	Bins                   []vpvrBin
	POCIdx, VAHIdx, VALIdx int
	POC, VAH, VAL          float64
	MaxVol, TotalVol       float64
}

// computeVPVR divides [minL, maxH] of bars into rows equal price bins,
// allocates each bar's volume proportionally across the bins its [L, H] spans,
// finds the Point of Control (POC), and expands the Value Area around the POC
// until at least vaPct percent of total volume is covered.
func computeVPVR(bars []market.Bar, rows int, vaPct float64) vpvrProfile {
	if len(bars) == 0 || rows <= 0 {
		return vpvrProfile{}
	}
	vaPct = min(max(vaPct, 0), 100)

	minL, maxH := bars[0].L, bars[0].H
	for _, b := range bars[1:] {
		if b.L < minL {
			minL = b.L
		}
		if b.H > maxH {
			maxH = b.H
		}
	}
	if minL >= maxH || math.IsNaN(minL) || math.IsNaN(maxH) {
		return vpvrProfile{}
	}

	step := (maxH - minL) / float64(rows)
	bins := make([]vpvrBin, rows)
	bins[0].Lo = minL
	for i := range rows {
		if i > 0 {
			bins[i].Lo = bins[i-1].Hi
		}
		if i == rows-1 {
			bins[i].Hi = maxH
		} else {
			bins[i].Hi = minL + float64(i+1)*step
		}
	}

	for _, b := range bars {
		if b.V <= 0 || math.IsNaN(b.V) {
			continue
		}
		up := b.C >= b.O
		if b.H <= b.L {
			idx := min(max(int(math.Floor((b.C-minL)/step)), 0), rows-1)
			if up {
				bins[idx].Up += b.V
			} else {
				bins[idx].Down += b.V
			}
			continue
		}
		i0 := min(max(int(math.Floor((b.L-minL)/step)), 0), rows-1)
		i1 := min(max(int(math.Floor((b.H-minL)/step)), 0), rows-1)
		for i0 > 0 && b.L < bins[i0].Lo {
			i0--
		}
		for i0 < rows-1 && b.L >= bins[i0].Hi {
			i0++
		}
		for i1 < rows-1 && b.H > bins[i1].Hi {
			i1++
		}
		for i1 > i0 && b.H <= bins[i1].Lo {
			i1--
		}
		if i0 == i1 {
			if up {
				bins[i0].Up += b.V
			} else {
				bins[i0].Down += b.V
			}
			continue
		}
		span := b.H - b.L
		for k := i0; k <= i1; k++ {
			lo := max(b.L, bins[k].Lo)
			hi := min(b.H, bins[k].Hi)
			if hi <= lo {
				continue
			}
			v := b.V * ((hi - lo) / span)
			if up {
				bins[k].Up += v
			} else {
				bins[k].Down += v
			}
		}
	}

	var totalVol, maxVol float64
	pocIdx := 0
	midIdx := float64(rows-1) / 2
	for i := range bins {
		bins[i].Total = bins[i].Up + bins[i].Down
		totalVol += bins[i].Total
		if bins[i].Total > maxVol || (bins[i].Total == maxVol && math.Abs(float64(i)-midIdx) < math.Abs(float64(pocIdx)-midIdx)) {
			maxVol = bins[i].Total
			pocIdx = i
		}
	}
	if totalVol <= 0 {
		return vpvrProfile{}
	}

	// Expand Value Area from POC by comparing adjacent 2-bin sums above and
	// below (falling back to 1 bin at the edges) until acc reaches target.
	lo, hi := pocIdx, pocIdx
	acc := bins[pocIdx].Total
	target := totalVol * vaPct / 100
	for acc < target && (lo > 0 || hi < rows-1) {
		var aboveVol, belowVol float64
		aboveCount, belowCount := 0, 0
		if hi+1 < rows {
			aboveVol += bins[hi+1].Total
			aboveCount++
			if hi+2 < rows {
				aboveVol += bins[hi+2].Total
				aboveCount++
			}
		}
		if lo-1 >= 0 {
			belowVol += bins[lo-1].Total
			belowCount++
			if lo-2 >= 0 {
				belowVol += bins[lo-2].Total
				belowCount++
			}
		}
		expandAbove := belowCount == 0 || (aboveCount > 0 && aboveVol >= belowVol)
		if expandAbove {
			for s := 0; s < aboveCount && acc < target; s++ {
				hi++
				acc += bins[hi].Total
			}
		} else {
			for s := 0; s < belowCount && acc < target; s++ {
				lo--
				acc += bins[lo].Total
			}
		}
	}

	return vpvrProfile{
		Bins:     bins,
		POCIdx:   pocIdx,
		VAHIdx:   hi,
		VALIdx:   lo,
		POC:      (bins[pocIdx].Lo + bins[pocIdx].Hi) / 2,
		VAH:      bins[hi].Hi,
		VAL:      bins[lo].Lo,
		MaxVol:   maxVol,
		TotalVol: totalVol,
	}
}

func vpvrParams(ind *indicator) (rows int, vaPct, widthPct float64, showVA bool) {
	rows, vaPct, widthPct, showVA = 24, 70, 30, true
	if len(ind.Params) > 0 {
		rows = max(iparam(ind.Params, 0), 1)
	}
	if len(ind.Params) > 1 {
		vaPct = ind.Params[1]
	}
	if len(ind.Params) > 2 {
		widthPct = ind.Params[2]
	}
	if len(ind.Params) > 3 {
		showVA = ind.Params[3] != 0
	}
	return rows, vaPct, widthPct, showVA
}

// visibleSpan is the range of bars currently in sight on the active cell's plot.
func (a *application) visibleSpan() (from, to int, ok bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return 0, -1, false
	}
	w := a.plotW
	if w <= 0 {
		w = a.bounds.W - axisW
	}
	if w <= 0 {
		return 0, n - 1, true
	}
	v := a.view
	a.clampView(&v, w, n)
	from, to = v.span(w, n)
	if to < from {
		return 0, -1, false
	}
	return from, to, true
}

type vpvrKey struct {
	bars                barStamp
	gen, from, to, rows int
	vaPct               float64
}

type vpvrMemo struct {
	key     vpvrKey
	profile vpvrProfile
}

func (a *application) vpvrProfile(ind *indicator, from, to int) vpvrProfile {
	bars, _ := a.displayBars()
	if from < 0 || to < from || to >= len(bars) {
		return vpvrProfile{}
	}
	rows, vaPct, _, _ := vpvrParams(ind)
	state := a.renderState()
	key := vpvrKey{a.barStamp(bars), a.gen, from, to, rows, vaPct}
	if saved, ok := state.profiles[ind.ID]; ok && saved.key == key {
		return saved.profile
	}
	profile := computeVPVR(bars[from:to+1], rows, vaPct)
	if state.profiles == nil || len(state.profiles) > len(a.indicators) {
		state.profiles = make(map[int64]vpvrMemo)
	}
	state.profiles[ind.ID] = vpvrMemo{key, profile}
	return profile
}

// drawVPVR draws every visible VPVR indicator behind the candles: the Value
// Area band, right-aligned stacked Up/Down volume bars, VAH/VAL dashed lines,
// and the POC horizontal line.
func (a *application) drawVPVR(p *ui.Painter, plot ui.Rect, bars []market.Bar, from, to int, y func(float64) float32, px float32, mid, snap func(float32) float32) {
	if from < 0 || to < from || to >= len(bars) {
		return
	}
	rightEdge := plot.X + plot.W
	for i := range a.indicators {
		ind := &a.indicators[i]
		if ind.Hidden || ind.Kind != "vpvr" {
			continue
		}
		k, ok := kindOf(ind.Kind)
		if !ok {
			continue
		}
		_, _, widthPct, showVA := vpvrParams(ind)
		prof := a.vpvrProfile(ind, from, to)
		if len(prof.Bins) == 0 || prof.MaxVol <= 0 {
			continue
		}

		upCol := ind.color(k, 0)
		downCol := ind.downColor(k, 0)
		pocCol := ind.color(k, 1)
		vaCol := ind.color(k, 2)
		pocW := max(ind.width(1), float32(1.5))
		vaW := ind.width(2)

		if showVA {
			yVAH, yVAL := y(prof.VAH), y(prof.VAL)
			bandTop := max(min(yVAH, yVAL), plot.Y)
			bandBot := min(max(yVAH, yVAL), plot.Y+plot.H)
			if bandBot > bandTop {
				p.Fill(ui.Rect{X: plot.X, Y: bandTop, W: plot.W, H: bandBot - bandTop}, vaCol.Alpha(0.05), 0)
			}
		}

		maxBarW := plot.W * float32(widthPct/100)
		for idx, bin := range prof.Bins {
			if bin.Total <= 0 {
				continue
			}
			yTop := snap(y(bin.Hi))
			yBot := snap(y(bin.Lo))
			if yBot < plot.Y || yTop > plot.Y+plot.H || yBot <= yTop {
				continue
			}
			rawH := yBot - yTop
			gap := float32(0)
			if rawH > 3 {
				gap = 1
			}
			barH := max(rawH-gap, px)

			alpha := float32(0.45)
			if showVA {
				if idx >= prof.VALIdx && idx <= prof.VAHIdx {
					alpha = 0.55
				} else {
					alpha = 0.22
				}
			}

			totalW := max(maxBarW*float32(bin.Total/prof.MaxVol), px)
			upW := totalW * float32(bin.Up/bin.Total)
			xLeft := snap(rightEdge - totalW)
			xMid := snap(rightEdge - upW)
			if bin.Down > 0 && xMid > xLeft {
				p.Fill(ui.Rect{X: xLeft, Y: yTop, W: xMid - xLeft, H: barH}, downCol.Alpha(alpha), 0)
			}
			if bin.Up > 0 && rightEdge > xMid {
				p.Fill(ui.Rect{X: xMid, Y: yTop, W: rightEdge - xMid, H: barH}, upCol.Alpha(alpha), 0)
			}
		}

		if showVA {
			for _, lvl := range []float64{prof.VAH, prof.VAL} {
				if yy := mid(y(lvl)); yy >= plot.Y && yy <= plot.Y+plot.H {
					dash(p, plot.X, yy, rightEdge, yy, vaW, vaCol.Alpha(0.85), "")
				}
			}
		}
		if yPOC := mid(y(prof.POC)); yPOC >= plot.Y && yPOC <= plot.Y+plot.H {
			p.Line(plot.X, yPOC, rightEdge, yPOC, pocW, pocCol)
		}
	}
}
