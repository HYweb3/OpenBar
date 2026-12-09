// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/depthHistory.ts, lib/render/liquidityHeatmap.ts, rewritten in Go and changed.

package main

import (
	"cmp"
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// The order book heatmap: a column a second of what rests on the book
// within depthBand of the mid, in rows a footprint row high, drawn behind
// the candles. Binance keeps no history of the book: it begins when the
// book begins streaming.
const (
	depthBand    = 0.03 // the book a column holds: within ±3% of the mid
	depthCap     = 7200 // the columns kept: two hours
	heatTileW    = 120  // the columns a tile of the picture holds
	heatMargin   = 0.25 // the rows drawn past those seen, of their span
	heatMaxRows  = 4000
	heatPct      = 0.97 // the quantity the colors reach their end at
	heatSamples  = 240  // the columns that percentile is taken over, at most
	heatEvery    = 30   // the columns between checks of the scale
	heatDrift    = 0.35 // the scale is redone once the percentile moves this much
	heatGamma    = 0.85 // typical rows stay mid-ramp; only walls reach its end
	heatAlpha    = 0.72
	heatMinRange = 20 // the rows of margin at least
)

// depthCol is a second of the book: the quantity resting in each row from
// row lo, rows step high (row k at k×step).
type depthCol struct {
	t  int64 // the second's start, Unix ms
	lo int32
	q  []float32
}

// depthColumn sums the book within depthBand of mid into rows step high.
func depthColumn(b *market.Book, mid, step float64, t int64) depthCol {
	lo := int32(math.Round(mid * (1 - depthBand) / step))
	hi := int32(math.Round(mid * (1 + depthBand) / step))
	c := depthCol{t: t, lo: lo, q: make([]float32, hi-lo+1)}
	for _, side := range []map[float64]float64{b.Bids, b.Asks} {
		for p, q := range side {
			if k := int32(math.Round(p / step)); k >= lo && k <= hi {
				c.q[k-lo] += float32(q)
			}
		}
	}
	return c
}

// addDepth keeps the columns of the last depthCap seconds, oldest first; a
// second sampled again takes the place of its column.
func (f *bookFeed) addDepth(cols []depthCol) {
	for _, c := range cols {
		if n := len(f.depth); n > 0 && f.depth[n-1].t >= c.t {
			if f.depth[n-1].t == c.t {
				f.depth[n-1] = c
			}
			continue
		}
		f.depth = append(f.depth, c)
	}
	newest := f.depth[len(f.depth)-1].t
	i, _ := slices.BinarySearchFunc(f.depth, newest-depthCap*1000, func(c depthCol, t int64) int {
		return cmp.Compare(c.t, t)
	})
	f.depth = slices.Delete(f.depth, 0, i)
}

// heatmap is the picture of a book's columns, in tiles heatTileW columns
// wide, a column a pixel and a row a pixel: tile k holds the seconds from
// k×heatTileW on. Colors scale to the heatPct quantity of recent columns
// and are redone, all, when it drifts, as when a column falls outside the
// rows drawn. It belongs to the main thread.
type heatmap struct {
	lo, hi  int32 // the rows drawn
	scale   float32
	dark    bool
	built   int64 // the newest column painted
	checked int   // the columns painted since the scale was checked
	tiles   map[int64]*heatTile
	lut     [256]ui.Color
}

// heatTile is a tile's pixels, two buffers taking turns: a bitmap is
// handed one and keeps it till the next update, as ui.Bitmap.Update asks.
type heatTile struct {
	buf   [2]*image.RGBA
	front int
	bmp   *ui.Bitmap
	dirty bool
}

// The ramps, by lightness: thin depth a faint haze, typical depth a muted
// steel blue, only walls bright. Light themes have walls the darkest.
var (
	heatDark = [][5]float64{{0, 20, 24, 34, 0}, {0.1, 30, 38, 58, 0.28}, {0.35, 46, 70, 112, 0.5},
		{0.65, 92, 134, 190, 0.72}, {0.88, 180, 210, 240, 0.9}, {1, 246, 250, 255, 1}}
	heatLight = [][5]float64{{0, 220, 228, 240, 0}, {0.1, 196, 210, 232, 0.3}, {0.35, 140, 168, 214, 0.5},
		{0.65, 70, 108, 170, 0.7}, {0.88, 32, 58, 110, 0.88}, {1, 14, 26, 56, 1}}
)

func heatLUT(stops [][5]float64) (lut [256]ui.Color) {
	for i := range lut {
		t := float64(i) / 255
		k := 1
		for k < len(stops)-1 && stops[k][0] < t {
			k++
		}
		s0, s1 := stops[k-1], stops[k]
		f := (t - s0[0]) / (s1[0] - s0[0])
		at := func(j int) uint8 { return uint8(math.Round(s0[j] + (s1[j]-s0[j])*f)) }
		a := s0[4] + (s1[4]-s0[4])*f
		lut[i] = ui.Color{R: at(1), G: at(2), B: at(3), A: uint8(math.Round(a * 255))}
	}
	return lut
}

// depthPercentile is the heatPct quantity of the rows with orders of the
// newest columns, heatSamples of them at most, spread over the last 300.
func depthPercentile(cols []depthCol) float32 {
	cols = cols[max(0, len(cols)-300):]
	step := max(1, len(cols)/heatSamples)
	var vals []float32
	for i := 0; i < len(cols); i += step {
		for _, q := range cols[i].q {
			if q > 0 {
				vals = append(vals, q)
			}
		}
	}
	if len(vals) == 0 {
		return 1
	}
	slices.Sort(vals)
	return vals[min(len(vals)-1, int(float64(len(vals))*heatPct))]
}

// update brings the picture up to date with the feed's columns.
func (h *heatmap) update(cols []depthCol, dark bool) {
	if len(cols) == 0 {
		return
	}
	rebuild := h.tiles == nil || dark != h.dark
	from, _ := slices.BinarySearchFunc(cols, h.built+1, func(c depthCol, t int64) int { return cmp.Compare(c.t, t) })
	for _, c := range cols[from:] {
		if c.lo < h.lo || c.lo+int32(len(c.q))-1 > h.hi {
			rebuild = true
			break
		}
	}
	if !rebuild && h.checked >= heatEvery {
		h.checked = 0
		if s := depthPercentile(cols); math.Abs(float64(s-h.scale))/float64(h.scale) > heatDrift {
			rebuild = true
		}
	}
	if rebuild {
		h.rebuild(cols, dark)
		return
	}
	for _, c := range cols[from:] {
		h.paint(c)
	}
	h.built = cols[len(cols)-1].t
	for k := range h.tiles { // those older than the oldest column
		if (k+1)*heatTileW*1000 <= cols[0].t {
			delete(h.tiles, k)
		}
	}
	h.flush()
}

func (h *heatmap) rebuild(cols []depthCol, dark bool) {
	lo, hi := int32(math.MaxInt32), int32(math.MinInt32)
	for _, c := range cols {
		lo, hi = min(lo, c.lo), max(hi, c.lo+int32(len(c.q))-1)
	}
	m := max(heatMinRange, int32(math.Ceil(float64(hi-lo)*heatMargin)))
	h.lo, h.hi = lo-m, hi+m
	if h.hi-h.lo+1 > heatMaxRows { // price went far: the newest column's rows
		c := cols[len(cols)-1]
		mid := c.lo + int32(len(c.q))/2
		h.lo, h.hi = mid-heatMaxRows/2, mid+heatMaxRows/2-1
	}
	h.scale, h.checked = depthPercentile(cols), 0
	if h.dark = dark; dark {
		h.lut = heatLUT(heatDark)
	} else {
		h.lut = heatLUT(heatLight)
	}
	h.tiles = map[int64]*heatTile{}
	for _, c := range cols {
		h.paint(c)
	}
	h.built = cols[len(cols)-1].t
	h.flush()
}

// paint colors a column into its tile's back buffer.
func (h *heatmap) paint(c depthCol) {
	sec := c.t / 1000
	k := sec / heatTileW
	t := h.tiles[k]
	rows := int(h.hi - h.lo + 1)
	if t == nil {
		t = &heatTile{}
		for i := range t.buf {
			t.buf[i] = image.NewRGBA(image.Rect(0, 0, heatTileW, rows))
		}
		h.tiles[k] = t
	}
	if !t.dirty { // the back buffer takes up what the front has
		copy(t.buf[1-t.front].Pix, t.buf[t.front].Pix)
		t.dirty = true
	}
	img := t.buf[1-t.front]
	x := int(sec - k*heatTileW)
	inv := 1 / h.scale
	for y := range rows { // cleared: a second sampled again
		o := img.PixOffset(x, y)
		clear(img.Pix[o : o+4])
	}
	for i, q := range c.q {
		y := int(h.hi - (c.lo + int32(i)))
		if q <= 0 || y < 0 || y >= rows {
			continue
		}
		v := min(1, math.Pow(float64(q*inv), heatGamma))
		col := h.lut[int(math.Round(v*255))]
		o := img.PixOffset(x, y)
		// Premultiplied, as image.RGBA is.
		img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = mul(col.R, col.A), mul(col.G, col.A), mul(col.B, col.A), col.A
	}
	h.checked++
}

func mul(c, a uint8) uint8 { return uint8((uint16(c)*uint16(a) + 127) / 255) }

// flush hands the bitmaps the tiles painted.
func (h *heatmap) flush() {
	for _, t := range h.tiles {
		if !t.dirty {
			continue
		}
		t.front, t.dirty = 1-t.front, false
		if t.bmp == nil {
			t.bmp = ui.NewBitmap(t.buf[t.front]).Pixelated()
		} else {
			t.bmp.Update(t.buf[t.front])
		}
	}
}

// paintHeatmap draws the chart's market's book heatmap behind the candles:
// each tile stretched over the time its columns span, its rows over their
// prices.
func paintHeatmap(a *application, cv canvas, _ *indicator, _ *indKind, _ *series) {
	f := a.books[a.symbol]
	if f == nil || len(f.depth) == 0 || f.step <= 0 {
		return
	}
	bg := a.set.Chart.Background.or(cv.k.bg)
	f.heat.update(f.depth, int(bg.R)+int(bg.G)+int(bg.B) < 3*128)
	h := &f.heat
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return
	}
	iv := a.intervalMs()
	from, to := max(cv.from, 0), min(cv.to, n-1)
	// x is where time t is: across the bar it falls in, or on from the
	// newest bar.
	x := func(t int64) float32 {
		i := max(0, min(n-1, sortSearchBars(bars, t)))
		return cv.x(i) - cv.sp/2 + float32(t-bars[i].T)/float32(iv)*cv.sp
	}
	t0, t1 := bars[from].T, bars[to].T+iv
	top := cv.y((float64(h.hi) + 0.5) * f.step)
	bottom := cv.y((float64(h.lo) - 0.5) * f.step)
	rows := float32(h.hi - h.lo + 1)
	tint := ui.ImageOptions{Tint: ui.RGBA(255, 255, 255, heatAlpha)}
	for k, t := range h.tiles {
		start := k * heatTileW * 1000
		a0, a1 := max(start, t0), min(start+heatTileW*1000, t1)
		if a0 >= a1 || t.bmp == nil {
			continue
		}
		src := ui.Rect{X: float32(a0-start) / 1000, W: float32(a1-a0) / 1000, H: rows}
		cv.p.ImageRegion(t.bmp, src, ui.Rect{X: x(a0), Y: top, W: x(a1) - x(a0), H: bottom - top}, tint)
	}
}

// sortSearchBars is the bar time t falls in: the last opening at or before it.
func sortSearchBars(bars []market.Bar, t int64) int {
	i, found := slices.BinarySearchFunc(bars, t, func(b market.Bar, t int64) int { return cmp.Compare(b.T, t) })
	if found {
		return i
	}
	return i - 1
}
