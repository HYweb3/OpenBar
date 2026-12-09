package deriv

import (
	"math"
	"testing"
)

// The cases of order-flow-screener's __tests__/liquidationLevels.test.ts,
// in Go.

func levelBar(t int64, close, oi, buyShare, rng float64) LevelBar {
	return LevelBar{T: t, C: close, H: close * (1 + rng), L: close * (1 - rng), OI: oi, V: 100, Buy: 100 * buyShare}
}

func total(a []float32, col, bins int) (sum float64) {
	for b := range bins {
		sum += float64(a[col*bins+b])
	}
	return sum
}

func TestLiqPrice(t *testing.T) {
	near(t, "10x long", LiqPrice(100, 10, true), 90.4)
	near(t, "10x short", LiqPrice(100, 10, false), 109.6)
	near(t, "100x long", LiqPrice(100, 100, true), 99.4)
}

func TestBuildMap(t *testing.T) {
	r, bins := Range{80, 120}, 400

	// Levels come as open interest rises, split by the taker side.
	m := BuildMap([]LevelBar{levelBar(0, 100, 1000, 0.5, 0.001), levelBar(1, 100, 1100, 0.75, 0.001)}, r, bins)
	longs, shorts := total(m.Long, 1, bins), total(m.Short, 1, bins)
	if math.Abs(longs+shorts-100*100) > 1 || math.Abs(longs/(longs+shorts)-0.75) > 1e-6 || total(m.Long, 0, bins) != 0 {
		t.Fatalf("new positions: longs %v shorts %v", longs, shorts)
	}

	// Price trading through a level clears it; the rest stay.
	third := levelBar(2, 99, 1100, 0.5, 0.001)
	third.L = 98.9
	m = BuildMap([]LevelBar{levelBar(0, 100, 1000, 0.5, 0.001), levelBar(1, 100, 1100, 0.5, 0.001), third}, r, bins)
	before, after := total(m.Long, 1, bins), total(m.Long, 2, bins)
	if !(after < before && after > 0) || math.Abs(total(m.Short, 2, bins)-total(m.Short, 1, bins)) > 1e-3 {
		t.Fatalf("traded through: %v → %v", before, after)
	}

	// Falling open interest shrinks them.
	m = BuildMap([]LevelBar{levelBar(0, 100, 1000, 0.5, 0.001), levelBar(1, 100, 1200, 0.5, 0.001), levelBar(2, 100, 600, 0.5, 0.001)}, r, bins)
	if got, want := total(m.Short, 2, bins), total(m.Short, 1, bins)*0.5; math.Abs(got-want) > 0.1 {
		t.Fatalf("shrunk: %v, want %v", got, want)
	}

	// The strongest band each side of price.
	m = BuildMap([]LevelBar{levelBar(0, 100, 1000, 0.5, 0.001), levelBar(1, 100, 1100, 0.5, 0.001)}, r, bins)
	s := SummarizeClusters(m, 100, 2)
	if s.Above == nil || s.Above.Long || s.Above.Price <= 100 || s.Below == nil || !s.Below.Long || s.Below.Price >= 100 || s.LongTotal+s.ShortTotal <= 0 {
		t.Fatalf("clusters: %+v %+v %+v", s, s.Above, s.Below)
	}
	if m.Scale <= 0 {
		t.Fatal("no color scale")
	}
}

func TestAttachOIAndRange(t *testing.T) {
	bars := []LevelBar{{T: 0, H: 2, L: 0.5, C: 1.5, V: 10, Buy: 6}, {T: 300_000, H: 2, L: 0.5, C: 1.5, V: 10, Buy: 4}}
	AttachOI(bars, []OISample{{300_000, 7}}, 300_000)
	if bars[0].OI != 7 || bars[1].OI != 7 {
		t.Fatalf("open interest by the bars' close: %+v", bars)
	}
	r, ok := PriceRange([]LevelBar{levelBar(0, 100, 1, 0.5, 0.001), levelBar(1, 101, 1, 0.5, 0.001)})
	if !ok || r.Min > 101*0.96 || r.Max < 101*1.04 {
		t.Fatalf("range %+v", r)
	}
}
