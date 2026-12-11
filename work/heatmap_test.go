package main

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

// The heatmap kind takes a column of the book a second, within ±3% of the
// mid in rows a footprint row high, and draws it behind the candles; the
// legend says it records from when it began.
func TestHeatmapColumns(t *testing.T) {
	a, tt, drain := bookApp(t)
	ind := addKind(t, tt, a, "heatmap")
	f := a.books["BTCUSDT"]
	if f == nil || !f.wantDepth.Load() {
		t.Fatal("the heatmap does not stream the book's depth")
	}
	drain(func() bool { return len(f.depth) >= 2 })
	c := f.depth[len(f.depth)-1]
	sum := float32(0)
	for _, q := range c.q {
		sum += q
	}
	step := rowStep(a.tick("BTCUSDT"), 80000)
	if sum != 59.5 || f.step != step || c.lo != int32(math.Round(80000*0.97/step)) || c.t%1000 != 0 {
		t.Fatalf("column at %d from row %d: %v in all, rows of %v (want %v)", c.t, c.lo, sum, f.step, step)
	}
	if !tt.HasText(lang.F("盘口记录自 %s，币安不提供历史盘口", time.UnixMilli(f.since).Format("15:04"))) {
		t.Fatal("the legend does not say the book is recorded from now")
	}
	ind.Hidden = true
	a.save()
	tt.Frame()
	if a.books["BTCUSDT"] != nil {
		t.Fatal("the book streams on with the heatmap hidden")
	}
}

// heatColumns is two hours of columns a second around 80,000, rows of 10:
// noise, and a wall that moves.
func heatColumns(now int64) []depthCol {
	r := rand.New(rand.NewPCG(3, 4))
	var cols []depthCol
	for s := now/1000 - depthCap; s < now/1000; s++ {
		c := depthCol{t: s * 1000, lo: 7760, hi: 8240, first: 7760, q: make([]float32, 481)}
		for i := range c.q {
			c.q[i] = float32(r.ExpFloat64())
		}
		c.q[200+int(s/60%40)] = 40
		cols = append(cols, c)
	}
	return cols
}

// Two hours of columns drawn behind 1-minute candles: what a frame costs
// with the heatmap and without, at 1320×820, and the picture differs.
func TestHeatmapDraws(t *testing.T) {
	a, tt, _ := bookApp(t)
	a.interval = "1m"
	a.bars = fakeBars(600, 60_000)
	shift := time.Now().Truncate(time.Minute).UnixMilli() - a.bars[len(a.bars)-1].T
	for i := range a.bars {
		a.bars[i].T += shift
	}
	a.gen++
	ind := addKind(t, tt, a, "heatmap")
	f := a.books["BTCUSDT"]
	f.step = 10
	f.since = time.Now().UnixMilli() - depthCap*1000
	t0 := time.Now()
	f.addDepth(heatColumns(time.Now().UnixMilli()))
	f.heat.update(f.depth, true)
	built := time.Since(t0)
	// A column more, a second on: the first into a new tile makes it.
	var tick time.Duration
	for i := range 5 {
		last := f.depth[len(f.depth)-1]
		t0 = time.Now()
		last.t += 1000
		f.addDepth([]depthCol{last})
		f.heat.update(f.depth, true)
		if i > 0 {
			tick += time.Since(t0) / 4
		}
	}
	frame := func() time.Duration {
		tt.Frame()
		t0 := time.Now()
		const n = 20
		for range n {
			a.chartEl.Repaint()
			tt.Frame()
		}
		return time.Since(t0) / n
	}
	with := frame()
	shot(t, tt, "heatmap")
	shown := tt.Image()
	ind.Hidden = true
	a.save()
	tt.Frame()
	without := frame()
	t.Logf("2h of columns, %d rows: built in %v, a column more in %v; a frame %v with the heatmap, %v without",
		f.heat.hi-f.heat.lo+1, built.Round(time.Millisecond), tick.Round(time.Microsecond), with.Round(time.Microsecond), without.Round(time.Microsecond))
	if d := plotDiff(a, shown, tt.Image()); d < 20000 {
		t.Fatalf("the heatmap differs from none in %d pixels", d)
	}
}

func TestHeatmapSparseRowsStayAtOriginalPrices(t *testing.T) {
	book := &market.Book{Bids: map[float64]float64{9700: 2.25, 10000: 0.125}, Asks: map[float64]float64{10000: 0.25, 10300: 5.5}}
	c := depthColumn(book, 10000, 1, 120000)
	h := new(heatmap)
	h.update([]depthCol{c}, true)
	tile := h.tile(1, []depthCol{c}, true)
	if h.scale != 5.5 || tile.bmp == nil {
		t.Fatalf("scale %v, missing tile %t", h.scale, tile.bmp == nil)
	}
	img := h.active
	for row := c.lo; row <= c.hi; row++ {
		q := map[int32]float32{9700: 2.25, 10000: .375, 10300: 5.5}[row]
		want := uint8(math.Round(math.Pow(float64(q*(1/h.scale)), heatGamma) * 255))
		if got := img.ColorIndexAt(0, int(h.hi-row)); got != want {
			t.Fatalf("row %d: index %d, want %d", row, got, want)
		}
	}
}
