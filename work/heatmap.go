// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/depthHistory.ts, lib/render/liquidityHeatmap.ts, rewritten in Go and changed.

package main

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"runtime"
	"slices"

	mygostyle "github.com/egoist/mygo/style"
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
	t       int64 // the second's start, Unix ms
	lo, hi  int32 // sampled band, including empty rows
	first   int32 // first stored quantity
	q       []float32
	offsets []uint16 // nil for a contiguous run, otherwise offsets from first
}

// depthColumn sums the book within depthBand of mid into rows step high.
func depthColumn(b *market.Book, mid, step float64, t int64) depthCol {
	lo := int32(math.Round(mid * (1 - depthBand) / step))
	hi := int32(math.Round(mid * (1 + depthBand) / step))
	c := depthCol{t: t, lo: lo, hi: hi}
	dense := make([]float32, hi-lo+1)
	for _, side := range []map[float64]float64{b.Bids, b.Asks} {
		for p, q := range side {
			if k := int32(math.Round(p / step)); k >= lo && k <= hi {
				dense[k-lo] += float32(q)
			}
		}
	}
	start, end, n := len(dense), 0, 0
	for i, q := range dense {
		if q != 0 {
			start = min(start, i)
			end = i + 1
			n++
		}
	}
	if n == 0 {
		return c
	}
	c.first = lo + int32(start)
	span := dense[start:end]
	if len(span) <= math.MaxUint16+1 && n*6 < len(span)*4 {
		c.offsets = make([]uint16, 0, n)
		c.q = make([]float32, 0, n)
		for i, q := range span {
			if q != 0 {
				c.offsets = append(c.offsets, uint16(i))
				c.q = append(c.q, q)
			}
		}
	} else if start == 0 && end == len(dense) {
		c.q = dense
	} else {
		c.q = slices.Clone(span)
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
				delete(f.heat.tiles, c.t/(heatTileW*1000))
				f.heat.active = nil
				if c.lo < f.heat.lo || c.hi > f.heat.hi {
					f.heat.tiles = nil
				}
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
	lo, hi   int32 // the rows drawn
	scale    float32
	dark     bool
	built    int64 // the newest column painted
	checked  int   // the columns painted since the scale was checked
	tiles    map[int64]heatTile
	aligned  bool
	palette  color.Palette
	active   *image.Paletted // indices of the visible tile still taking samples
	activeAt int64
}

type heatTile struct {
	bmp         *ui.Bitmap
	top, height int
}

// The ramps, by lightness: thin depth a faint haze, typical depth a muted
// steel blue, only walls bright. Light themes have walls the darkest.
var (
	heatDark = [][5]float64{{0, 20, 24, 34, 0}, {0.1, 30, 38, 58, 0.28}, {0.35, 46, 70, 112, 0.5},
		{0.65, 92, 134, 190, 0.72}, {0.88, 180, 210, 240, 0.9}, {1, 246, 250, 255, 1}}
	heatLight = [][5]float64{{0, 220, 228, 240, 0}, {0.1, 196, 210, 232, 0.3}, {0.35, 140, 168, 214, 0.5},
		{0.65, 70, 108, 170, 0.7}, {0.88, 32, 58, 110, 0.88}, {1, 14, 26, 56, 1}}
)

func heatLUT(stops [][5]float64) (lut [256]mygostyle.Color) {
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
		lut[i] = mygostyle.RGBA(at(1), at(2), at(3), float32(a))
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
		if c.lo < h.lo || c.hi > h.hi {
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
		delete(h.tiles, c.t/(heatTileW*1000))
	}
	h.checked += len(cols[from:])
	h.built = cols[len(cols)-1].t
}

func (h *heatmap) rebuild(cols []depthCol, dark bool) {
	lo, hi := int32(math.MaxInt32), int32(math.MinInt32)
	for _, c := range cols {
		lo, hi = min(lo, c.lo), max(hi, c.hi)
	}
	m := max(heatMinRange, int32(math.Ceil(float64(hi-lo)*heatMargin)))
	h.lo, h.hi = lo-m, hi+m
	if h.hi-h.lo+1 > heatMaxRows { // price went far: the newest column's rows
		c := cols[len(cols)-1]
		mid := c.lo + (c.hi-c.lo+1)/2
		h.lo, h.hi = mid-heatMaxRows/2, mid+heatMaxRows/2-1
	}
	h.scale, h.checked = depthPercentile(cols), len(cols)
	h.active = nil
	stops := heatLight
	if dark {
		stops = heatDark
	}
	h.dark = dark
	lut := heatLUT(stops)
	h.palette = make(color.Palette, len(lut))
	for i, c := range lut {
		h.palette[i] = color.RGBA{R: mul(c.R, c.A), G: mul(c.G, c.A), B: mul(c.B, c.A), A: c.A}
	}
	h.tiles = make(map[int64]heatTile)
	h.built = cols[len(cols)-1].t
}

// tile expands only visible seconds. The GPU can restore its texture from the
// one-byte indices after an upload or context loss.
func (h *heatmap) tile(k int64, cols []depthCol, accelerated bool) heatTile {
	if b, ok := h.tiles[k]; ok {
		return b
	}
	start := k * heatTileW * 1000
	from := start
	if h.active != nil && h.activeAt/(heatTileW*1000) == k {
		from = h.activeAt + 1
	}
	i, _ := slices.BinarySearchFunc(cols, from, func(c depthCol, t int64) int { return cmp.Compare(c.t, t) })
	if i == len(cols) || cols[i].t >= start+heatTileW*1000 {
		return heatTile{}
	}
	end := i
	for end < len(cols) && cols[end].t < start+heatTileW*1000 {
		end++
	}
	part := cols[i:end]
	rows := int(h.hi - h.lo + 1)
	top, bottom := 0, rows
	// On an integer device-pixel grid, transparent margins can be removed
	// without changing the sampling phase or selecting a different mip level.
	if h.aligned && k != h.built/(heatTileW*1000) {
		top, bottom = rows, 0
		for _, c := range part {
			if len(c.q) == 0 {
				continue
			}
			last := len(c.q) - 1
			if c.offsets != nil {
				last = int(c.offsets[last])
			}
			at := int(h.hi - c.first)
			top = min(top, at-last-1)
			bottom = max(bottom, at+2)
		}
		top = max(top, 0)
		bottom = min(bottom, rows)
		if top >= bottom {
			h.tiles[k] = heatTile{}
			return heatTile{}
		}
	}
	img := image.NewPaletted(image.Rect(0, 0, heatTileW, bottom-top), h.palette)
	if from != start {
		copy(img.Pix, h.active.Pix)
	}
	inv := 1 / h.scale
	for _, c := range part {
		x := int((c.t - start) / 1000)
		for i, q := range c.q {
			off := i
			if c.offsets != nil {
				off = int(c.offsets[i])
			}
			y := int(h.hi-c.first) - off - top
			if q > 0 && y >= 0 && y < img.Rect.Dy() {
				img.Pix[y*img.Stride+x] = uint8(math.Round(min(1, math.Pow(float64(q*inv), heatGamma)) * 255))
			}
		}
	}
	b := ui.NewBitmap(img).Pixelated()
	if accelerated {
		b.ReleasePixels()
		runtime.KeepAlive(img) // NewBitmap's source is weak until ReleasePixels takes it.
	}
	if h.built/(heatTileW*1000) == k {
		h.active, h.activeAt = img, h.built
	}
	tile := heatTile{b, top, bottom - top}
	h.tiles[k] = tile
	return tile
}

func mul(c, a uint8) uint8 { return uint8((uint16(c)*uint16(a) + 127) / 255) }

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
	x := timeX(cv, bars, iv)
	t0, t1 := bars[from].T, a.barEnd(bars[to].T)
	top := cv.y((float64(h.hi) + 0.5) * f.step)
	bottom := cv.y((float64(h.lo) - 0.5) * f.step)
	rows := float32(h.hi - h.lo + 1)
	sc := cv.p.Scale()
	snapPx := func(v float32) float32 { return float32(math.Floor(float64(v*sc) + 0.5)) }
	topPx := snapPx(top)
	pxPerRow := (snapPx(top+(bottom-top)) - topPx) / rows
	aligned := pxPerRow >= 1 && pxPerRow == float32(math.Trunc(float64(pxPerRow)))
	if aligned != h.aligned {
		clear(h.tiles)
		h.active = nil
		h.aligned = aligned
	}
	tint := ui.ImageOptions{Tint: mygostyle.RGBA(255, 255, 255, heatAlpha)}
	first := max(t0, f.depth[0].t) / (heatTileW * 1000)
	last := min(t1-1, f.depth[len(f.depth)-1].t) / (heatTileW * 1000)
	for k := range h.tiles {
		if k < first || k > last {
			delete(h.tiles, k)
		}
	}
	if k := h.activeAt / (heatTileW * 1000); k < first || k > last || k != h.built/(heatTileW*1000) {
		h.active = nil
	}
	accelerated := cv.p.Accelerated()
	for k := first; k <= last; k++ {
		start := k * heatTileW * 1000
		a0, a1 := max(start, t0), min(start+heatTileW*1000, t1)
		if a0 >= a1 {
			continue
		}
		tile := h.tile(k, f.depth, accelerated)
		if tile.bmp == nil {
			continue
		}
		dst := ui.Rect{X: x(a0), Y: top, W: x(a1) - x(a0), H: bottom - top}
		if tile.height != int(rows) {
			dst.Y = (topPx + float32(tile.top)*pxPerRow) / sc
			dst.H = float32(tile.height) * pxPerRow / sc
		}
		src := ui.Rect{X: float32(a0-start) / 1000, W: float32(a1-a0) / 1000, H: float32(tile.height)}
		cv.p.ImageRegion(tile.bmp, src, dst, tint)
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
