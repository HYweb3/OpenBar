package main

import (
	"fmt"
	"math"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"candle/market"
)

const maxRenkoBricks = 10000

// heikinAshiBars transforms OHLC bars into Heikin Ashi candles, preserving
// length, timestamps, and volume 1:1.
func heikinAshiBars(bars []market.Bar) []market.Bar {
	if len(bars) == 0 {
		return nil
	}
	ha := make([]market.Bar, len(bars))
	for i, b := range bars {
		c := (b.O + b.H + b.L + b.C) / 4
		o := (b.O + b.C) / 2
		if i > 0 {
			o = (ha[i-1].O + ha[i-1].C) / 2
		}
		ha[i] = market.Bar{
			T: b.T,
			O: o,
			H: max(b.H, max(o, c)),
			L: min(b.L, min(o, c)),
			C: c,
			V: b.V,
		}
	}
	return ha
}

// renkoATR computes Wilder ATR(period) for adaptive Renko brick sizing,
// falling back to average H-L and then 0.5% of the first close.
func renkoATR(bars []market.Bar, period int) float64 {
	n := len(bars)
	if n == 0 {
		return 0
	}
	tr := func(i int) float64 {
		hl := bars[i].H - bars[i].L
		if i == 0 {
			return hl
		}
		pc := bars[i-1].C
		return max(hl, max(math.Abs(bars[i].H-pc), math.Abs(bars[i].L-pc)))
	}
	if n >= period && period > 0 {
		sum := 0.0
		for i := range period {
			sum += tr(i)
		}
		atr := sum / float64(period)
		for i := period; i < n; i++ {
			atr = (atr*float64(period-1) + tr(i)) / float64(period)
		}
		if atr > 0 && !math.IsNaN(atr) && !math.IsInf(atr, 0) {
			return atr
		}
	}
	sumHL := 0.0
	for _, b := range bars {
		if d := b.H - b.L; d > 0 && !math.IsNaN(d) {
			sumHL += d
		}
	}
	if avg := sumHL / float64(n); avg > 0 && !math.IsNaN(avg) && !math.IsInf(avg, 0) {
		return avg
	}
	return max(math.Abs(bars[0].C)*0.005, 1e-8)
}

// renkoBars converts price bars into Renko bricks using a fixed boxSize or
// adaptive Wilder ATR(14) when boxSize <= 0. It conserves total volume across
// bricks, assigns strictly increasing timestamps to same-bar multi-bricks,
// returns at least 1 brick when len(bars) > 0, and caps total bricks at
// maxRenkoBricks.
//
// With wicks, a brick's low, when it rose, or high, when it fell, is the
// furthest the price went the other way since the brick before. Of the
// bricks one bar makes, the first has it: the bar turned before it ran
// through them all to its close.
func renkoBars(bars []market.Bar, boxSize float64, wicks bool) (bricks []market.Bar, brickSize float64) {
	if len(bars) == 0 {
		return nil, 0
	}
	brickSize = boxSize
	if brickSize <= 0 || math.IsNaN(brickSize) || math.IsInf(brickSize, 0) {
		brickSize = renkoATR(bars, 14)
	}
	eps := brickSize * 1e-9
	top, bot := bars[0].C, bars[0].C
	accVol := bars[0].V
	hi, lo := math.Inf(-1), math.Inf(1) // since the last brick
	for _, b := range bars[1:] {
		accVol += b.V
		hi, lo = max(hi, b.H), min(lo, b.L)
		start := len(bricks)
		if len(bricks) < maxRenkoBricks {
			for b.C >= top+brickSize-eps && len(bricks) < maxRenkoBricks {
				next := top + brickSize
				bricks = append(bricks, market.Bar{
					O: top,
					H: next,
					L: top,
					C: next,
				})
				bot, top = top, next
			}
			for b.C <= bot-brickSize+eps && len(bricks) < maxRenkoBricks {
				next := bot - brickSize
				bricks = append(bricks, market.Bar{
					O: bot,
					H: bot,
					L: next,
					C: next,
				})
				top, bot = bot, next
			}
		}
		if k := len(bricks) - start; k > 0 {
			vol := accVol / float64(k)
			for j := range k {
				idx := start + j
				ts := b.T + int64(j)
				if idx > 0 && ts <= bricks[idx-1].T {
					ts = bricks[idx-1].T + 1
				}
				bricks[idx].T = ts
				bricks[idx].V = vol
			}
			accVol = 0
			if first := &bricks[start]; wicks && first.C > first.O {
				first.L = min(first.L, lo)
			} else if wicks {
				first.H = max(first.H, hi)
			}
			hi, lo = math.Inf(-1), math.Inf(1)
		}
	}
	if len(bricks) == 0 {
		o, c := bars[0].C, bars[len(bars)-1].C
		bricks = []market.Bar{{
			T: bars[len(bars)-1].T,
			O: o,
			H: max(o, c),
			L: min(o, c),
			C: c,
			V: accVol,
		}}
	} else if accVol > 0 {
		bricks[len(bricks)-1].V += accVol
	}
	return bricks, brickSize
}

// baselineLevel returns the midpoint (minC + maxC) / 2 of visible closes
// across bars[from..to].
func baselineLevel(bars []market.Bar, from, to int) float64 {
	if len(bars) == 0 {
		return 0
	}
	from = max(from, 0)
	to = min(to, len(bars)-1)
	if to < from {
		return bars[len(bars)-1].C
	}
	lo, hi := bars[from].C, bars[from].C
	for i := from + 1; i <= to; i++ {
		c := bars[i].C
		if c < lo {
			lo = c
		}
		if c > hi {
			hi = c
		}
	}
	return (lo + hi) / 2
}

// drawBaseline draws a TradingView-style baseline chart: translucent gradient
// fills above (upCol) and below (downCol) base, a horizontal dashed baseline
// across plot, and 2px colored curve strokes split cleanly at baseline crossings.
func drawBaseline(p *ui.Painter, plot ui.Rect, bars []market.Bar, v view, from, to int, y func(float64) float32, base float64, upCol, downCol, dashCol mygostyle.Color, px float32, mid func(float32) float32) {
	n := len(bars)
	if n == 0 {
		return
	}
	i0, i1 := max(from-1, 0), min(to+1, n-1)
	baseY := y(base)

	type seg struct {
		ax, ay, bx, by float32
		above          bool
	}
	var segs []seg
	if i0 < i1 {
		segs = make([]seg, 0, i1-i0+8)
		x := func(i int) float32 { return plot.X + v.x(i, plot.W, n) }
		x0, y0 := x(i0), y(bars[i0].C)
		for i := i0 + 1; i <= i1; i++ {
			x1, y1 := x(i), y(bars[i].C)
			switch {
			case y0 < baseY && y1 > baseY:
				t := (baseY - y0) / (y1 - y0)
				xm := x0 + (x1-x0)*t
				segs = append(segs,
					seg{x0, y0, xm, baseY, true},
					seg{xm, baseY, x1, y1, false},
				)
			case y0 > baseY && y1 < baseY:
				t := (baseY - y0) / (y1 - y0)
				xm := x0 + (x1-x0)*t
				segs = append(segs,
					seg{x0, y0, xm, baseY, false},
					seg{xm, baseY, x1, y1, true},
				)
			case y0 > baseY || y1 > baseY:
				segs = append(segs, seg{x0, y0, x1, y1, false})
			default:
				segs = append(segs, seg{x0, y0, x1, y1, true})
			}
			x0, y0 = x1, y1
		}
	}

	// Pass 1: gradient fills between the curve and the baseline for each
	// contiguous above/below run.
	var runPts [][2]float32
	flushFill := func(above bool) {
		if len(runPts) < 2 {
			runPts = runPts[:0]
			return
		}
		g := ui.LinearGradient{From: downCol.Alpha(0.04), To: downCol.Alpha(0.28), Angle: 180}
		if above {
			g.From, g.To = upCol.Alpha(0.28), upCol.Alpha(0.04)
		}
		fillCurveGradient(p, runPts, baseY, g)
		runPts = runPts[:0]
	}
	if len(segs) > 0 {
		runAbove := segs[0].above
		runPts = append(runPts, [2]float32{segs[0].ax, segs[0].ay}, [2]float32{segs[0].bx, segs[0].by})
		for _, s := range segs[1:] {
			if s.above != runAbove {
				flushFill(runAbove)
				runAbove = s.above
				runPts = append(runPts, [2]float32{s.ax, s.ay}, [2]float32{s.bx, s.by})
			} else {
				runPts = append(runPts, [2]float32{s.bx, s.by})
			}
		}
		flushFill(runAbove)
	}

	// Pass 2: horizontal dashed baseline across the plot.
	if by := mid(baseY); by >= plot.Y && by <= plot.Y+plot.H {
		dash(p, plot.X, by, plot.X+plot.W, by, px, dashCol, "")
	}

	// Pass 3: crisp 2px curve strokes above and below the baseline.
	upLine := liner{p: p, w: 2, c: upCol}
	downLine := liner{p: p, w: 2, c: downCol}
	for _, s := range segs {
		if s.above {
			if !upLine.at || upLine.x != s.ax || upLine.y != s.ay {
				upLine.lift()
				upLine.moveTo(s.ax, s.ay)
			}
			upLine.lineTo(s.bx, s.by)
		} else {
			if !downLine.at || downLine.x != s.ax || downLine.y != s.ay {
				downLine.lift()
				downLine.moveTo(s.ax, s.ay)
			}
			downLine.lineTo(s.bx, s.by)
		}
	}
	upLine.flush()
	downLine.flush()
}

// barStamp identifies a chart history and its mutable tail. The pointer also
// distinguishes replacement histories with the same timestamps and closes.
type barStamp struct {
	first      *market.Bar
	n          int
	revision   uint64
	firstT     int64
	prev, last market.Bar
}

func stampBars(b []market.Bar) barStamp {
	if len(b) == 0 {
		return barStamp{}
	}
	s := barStamp{first: &b[0], n: len(b), firstT: b[0].T, last: b[len(b)-1]}
	if len(b) > 1 {
		s.prev = b[len(b)-2]
	}
	return s
}

func (c *cell) barStamp(bars []market.Bar) barStamp {
	stamp := stampBars(bars)
	// A reconnect may correct an interior bar without changing the tail.
	if c.dataRevision != nil {
		stamp.revision = c.dataRevision.Peek()
	}
	return stamp
}

// One quad per segment. All segments use the gradient bounds of the whole
// run, including the points beyond the clip, so the color stays continuous.
var curveGradient = shader.MustCompile(`package main
var From, To vec4
var Base, Top, Height, Pixel float
// Integrate the clamped height across a pixel to antialias steep slopes.
func integral(z float) float {
	t := clamp(z, 0, 1)
	return 0.5*t*t + max(z-1, 0)
}
func Fragment(dst vec4, pos vec2) vec4 {
	y := pos.y + instanceData(0)
	slope := instanceData(2)
	curve := instanceData(1) + pos.x*slope
	z := (y-curve)/Pixel+0.5
	width := abs(slope)
	below := clamp(z, 0, 1)
	if width > 0.001 && z > -width*0.5 && z < 1+width*0.5 {
		below = (integral(z+width*0.5)-integral(z-width*0.5))/width
	}
	coverage := abs(below-clamp((y-Base)/Pixel+0.5, 0, 1))
	c := mix(From, To, clamp((y-Top)/Height, 0, 1))
	return vec4(c.rgb*c.a,c.a)*coverage
}`)

func fillCurveGradient(p *ui.Painter, points [][2]float32, base float32, g ui.LinearGradient) {
	if len(points) < 2 {
		return
	}
	if !p.Accelerated() && !testChartCanvas {
		var path ui.Path
		path.MoveTo(points[0][0], base)
		for _, pt := range points {
			path.LineTo(pt[0], pt[1])
		}
		path.LineTo(points[len(points)-1][0], base).Close()
		p.FillPathGradient(&path, g)
		return
	}
	drawGradientQuads(p, points, base, g)
}

func drawGradientQuads(p *ui.Painter, points [][2]float32, base float32, g ui.LinearGradient) {
	top, bottom := base, base
	for _, pt := range points {
		top, bottom = min(top, pt[1]), max(bottom, pt[1])
	}
	if top >= bottom {
		return
	}
	scale := p.Scale()
	pixel := 1 / scale
	visible := p.Visible()
	snap := func(x float32) float32 { return float32(math.Floor(float64(x*scale+.5))) / scale }
	opts := shader.Options{Uniforms: map[string]any{"From": g.From, "To": g.To, "Top": top, "Height": bottom - top, "Base": base, "Pixel": pixel}}
	var rects [128]ui.Rect
	var data [128 * 3]float32
	n := 0
	flush := func() {
		curveGradient.DrawInstances(p, shader.Instances{Rects: rects[:n], Data: data[:3*n], Stride: 3}, opts)
		n = 0
	}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		x0, x1 := snap(max(a[0], visible.X)), snap(min(b[0], visible.X+visible.W))
		y0, y1 := snap(max(min(a[1], b[1], base)-pixel, visible.Y)), snap(min(max(a[1], b[1], base)+pixel, visible.Y+visible.H))
		if x1 <= x0 || y1 <= y0 || b[0] <= a[0] {
			continue
		}
		slope := (b[1] - a[1]) / (b[0] - a[0])
		rects[n] = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		data[n*3], data[n*3+1], data[n*3+2] = y0, a[1]+(x0-a[0])*slope, slope
		n++
		if n == len(rects) {
			flush()
		}
	}
	if n > 0 {
		flush()
	}
}

// displayBarCache caches the transformed bar slice for Heikin Ashi / Renko on
// a cell, invalidated whenever chart type, Renko settings, or raw bars change.
type displayBarCache struct {
	typ         string
	renkoBox    float64
	renkoWicks  bool
	gen, n      int
	rev         uint64 // raw-bar revision; catches middle-bar corrections
	dirtyFrom   int    // earliest raw index changed in that revision
	first, last market.Bar
	bars        []market.Bar
	brickSize   float64
}

// displayBars returns the bar series rendered for the current chart type,
// along with the active Renko brick size (0 for non-Renko types).
// a.bars is never mutated, and transformed series are cached on the cell.
func (a *application) displayBars() ([]market.Bar, float64) {
	return a.displayBarsOf(a.bars)
}

func (a *application) displayBarsOf(bars []market.Bar) ([]market.Bar, float64) {
	n := len(bars)
	if n == 0 {
		return nil, 0
	}
	typ := a.set.Chart.Type
	if typ != "heikin" && typ != "renko" {
		return bars, 0
	}
	box, wicks := a.set.Chart.RenkoBox, a.set.Chart.RenkoWicks
	first, last := bars[0], bars[n-1]
	c := &a.dispCache
	if c.typ == typ && c.renkoBox == box && c.renkoWicks == wicks && c.gen == a.gen && c.rev == a.barRev &&
		c.n == n && c.first == first && c.last == last && len(c.bars) > 0 {
		return c.bars, c.brickSize
	}
	var out []market.Bar
	var brick float64
	if typ == "heikin" {
		out = heikinAshiBars(bars)
	} else {
		out, brick = renkoBars(bars, box, wicks)
	}
	*c = displayBarCache{typ: typ, renkoBox: box, renkoWicks: wicks, gen: a.gen, rev: a.barRev, dirtyFrom: a.barDirtyFrom,
		n: n, first: first, last: last, bars: out, brickSize: brick}
	return out, brick
}

// barsTag distinguishes bar-transforming chart types so cached indicator
// series recompute when switching to/from Heikin Ashi or Renko.
func (a *application) barsTag(brickSize float64) string {
	switch a.set.Chart.Type {
	case "heikin":
		return "heikin"
	case "renko":
		return fmt.Sprintf("renko:%.12g:%t", brickSize, a.set.Chart.RenkoWicks)
	default:
		return ""
	}
}

// dirtyDisplayFrom maps the earliest changed raw bar to the display series an
// indicator reads. Heikin Ashi keeps indices; Renko rebuilds from the start
// because one raw bar can change the brick sequence before it.
func (a *application) dirtyDisplayFrom(rawFrom int, bars []market.Bar) int {
	if rawFrom <= 0 || a.set.Chart.Type == "renko" || len(bars) == 0 {
		return 0
	}
	return min(rawFrom, len(bars)-1)
}

// rawBarIndex maps an index in displayBars back to an index in a.bars.
func (a *application) rawBarIndex(displayIdx int) int {
	n := len(a.bars)
	if n == 0 {
		return 0
	}
	if a.set.Chart.Type != "renko" {
		return min(max(displayIdx, 0), n-1)
	}
	bars, _ := a.displayBars()
	if len(bars) == 0 {
		return 0
	}
	di := min(max(displayIdx, 0), len(bars)-1)
	if i, ok := barAt(a.bars, bars[di].T, a.intervalMs()); ok {
		return i
	}
	return min(max(di, 0), n-1)
}
