// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/liquidationLevels.ts, rewritten in Go and changed.

package deriv

import (
	"math"
	"slices"
)

// Estimated liquidation levels. Exchanges do not say where the positions
// open would be liquidated, so this estimates it as the public heatmaps do:
//
//  1. Open interest rising over a bar is positions opened near its typical
//     price (H+L+C)/3, split into longs and shorts by its taker buy share.
//  2. They are spread over the usual leverage tiers, each liquidated at a
//     price that follows from the entry.
//  3. A level stays till price trades through it, liquidating what waits
//     there, and shrinks in proportion as open interest falls.
//
// What comes out is a column a bar of the notional still waiting at each
// price, for a price × time heatmap.

// LevelBar is a bar the model reads: its open time (Unix ms), prices,
// open interest at its close (base units, 0 unknown), volume and taker buy
// volume (base).
type LevelBar struct {
	T          int64
	H, L, C    float64
	OI, V, Buy float64
}

// Tier is a leverage and the share of new positions taken at it.
type Tier struct{ Leverage, Weight float64 }

// Tiers are the retail leverage mix the public heatmaps assume.
var Tiers = []Tier{{10, 0.25}, {25, 0.30}, {50, 0.25}, {100, 0.20}}

// MaintenanceMargin is the lowest tier's maintenance margin rate on the
// big exchanges.
const MaintenanceMargin = 0.004

// LiqPrice is where a position entered at entry with leverage on isolated
// margin is liquidated.
func LiqPrice(entry, leverage float64, long bool) float64 {
	if long {
		return entry * (1 - 1/leverage + MaintenanceMargin)
	}
	return entry * (1 + 1/leverage - MaintenanceMargin)
}

// Range is the prices a map spans.
type Range struct{ Min, Max float64 }

// PriceRange is the bars' range widened, by 35% of it and to 4% of the
// last close each side at least, so the nearer tiers around the action
// show.
func PriceRange(bars []LevelBar) (Range, bool) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, b := range bars {
		if b.L > 0 {
			lo = min(lo, b.L)
		}
		if b.H > 0 {
			hi = max(hi, b.H)
		}
	}
	if math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return Range{}, false
	}
	last := bars[len(bars)-1].C
	if last <= 0 {
		last = (lo + hi) / 2
	}
	const padFraction, minHalfWidth = 0.35, 0.04
	pad := max((hi-lo)*padFraction, last*minHalfWidth*0.5)
	return Range{Min: max(0, min(lo-pad, last*(1-minHalfWidth))), Max: max(hi+pad, last*(1+minHalfWidth))}, true
}

// Bin is the bin of bins over r price falls in, outside [0, bins) when out
// of r.
func (r Range) Bin(price float64, bins int) int {
	return int(math.Floor((price - r.Min) / (r.Max - r.Min) * float64(bins)))
}

// Price is bin's middle.
func (r Range) Price(bin, bins int) float64 {
	return r.Min + (float64(bin)+0.5)/float64(bins)*(r.Max-r.Min)
}

// Map is the notional waiting at each price after each bar: column c's bin
// b at c*Bins+b, bin 0 the lowest price.
type Map struct {
	Times       []int64
	Range       Range
	Bins        int
	Long, Short []float32
	Scale       float64 // the 99th percentile of the cells with any, for color
}

// BuildMap runs the model over bars, oldest first.
func BuildMap(bars []LevelBar, r Range, bins int) Map {
	cols := len(bars)
	m := Map{Range: r, Bins: bins, Long: make([]float32, cols*bins), Short: make([]float32, cols*bins)}
	long, short := make([]float64, bins), make([]float64, bins)
	span := r.Max - r.Min
	prevOI := 0.0
	if cols > 0 {
		m.Times = make([]int64, cols)
	}
	occupied := 0
	for c, b := range bars {
		m.Times[c] = b.T
		// Price trading through a level liquidates what waits there: longs'
		// below their entries, shorts' above.
		if span > 0 && b.L > 0 && b.H > 0 {
			for i := max(0, r.Bin(b.L, bins)); i < bins; i++ {
				long[i] = 0
			}
			for i := 0; i <= min(bins-1, r.Bin(b.H, bins)); i++ {
				short[i] = 0
			}
		}
		if oi := b.OI; oi > 0 && prevOI > 0 {
			switch delta := oi - prevOI; {
			case delta > 0:
				entry := (b.H + b.L + b.C) / 3
				notional := delta * entry
				buy := 0.5
				if b.V > 0 {
					buy = min(1, max(0, b.Buy/b.V))
				}
				for _, t := range Tiers {
					if i := r.Bin(LiqPrice(entry, t.Leverage, true), bins); i >= 0 && i < bins {
						long[i] += notional * buy * t.Weight
					}
					if i := r.Bin(LiqPrice(entry, t.Leverage, false), bins); i >= 0 && i < bins {
						short[i] += notional * (1 - buy) * t.Weight
					}
				}
			case delta < 0:
				keep := oi / prevOI
				for i := range bins {
					long[i] *= keep
					short[i] *= keep
				}
			}
		}
		if b.OI > 0 {
			prevOI = b.OI
		}
		for i := range bins {
			l, s := float32(long[i]), float32(short[i])
			m.Long[c*bins+i], m.Short[c*bins+i] = l, s
			if l+s > 0 {
				occupied++
			}
		}
	}
	cells := make([]float32, 0, occupied)
	for i := range m.Long {
		if v := m.Long[i] + m.Short[i]; v > 0 {
			cells = append(cells, v)
		}
	}
	if len(cells) > 0 {
		slices.Sort(cells)
		m.Scale = float64(cells[min(len(cells)-1, int(float64(len(cells))*0.99))])
	}
	return m
}

// Cluster is a band of waiting liquidations: its middle price, notional,
// and whether it is longs'.
type Cluster struct {
	Price, Notional float64
	Long            bool
}

// Clusters are the strongest bands either side of price in the last column:
// shorts' above, bought back if price rises into them, longs' below, sold
// if it falls into them; and the totals.
type Clusters struct {
	Above, Below          *Cluster
	LongTotal, ShortTotal float64
}

// SummarizeClusters reads m's last column about price, pooling window bins
// each side of a bin so that a band reads as one level.
func SummarizeClusters(m Map, price float64, window int) Clusters {
	var s Clusters
	cols := len(m.Times)
	if cols == 0 || price <= 0 {
		return s
	}
	off := (cols - 1) * m.Bins
	pooled := func(a []float32, bin int) float64 {
		sum := 0.0
		for i := max(0, bin-window); i <= min(m.Bins-1, bin+window); i++ {
			sum += float64(a[off+i])
		}
		return sum
	}
	for b := range m.Bins {
		s.LongTotal += float64(m.Long[off+b])
		s.ShortTotal += float64(m.Short[off+b])
		p := m.Range.Price(b, m.Bins)
		switch {
		case p > price && m.Short[off+b] > 0:
			if n := pooled(m.Short, b); s.Above == nil || n > s.Above.Notional {
				if s.Above == nil {
					s.Above = new(Cluster)
				}
				*s.Above = Cluster{Price: p, Notional: n}
			}
		case p < price && m.Long[off+b] > 0:
			if n := pooled(m.Long, b); s.Below == nil || n > s.Below.Notional {
				if s.Below == nil {
					s.Below = new(Cluster)
				}
				*s.Below = Cluster{Price: p, Notional: n, Long: true}
			}
		}
	}
	return s
}

// OISample is open interest (base units) at T, as Binance's history has it.
type OISample struct {
	T  int64
	OI float64
}

// AttachOI gives each bar the open interest at its close: the sample at
// the end of its period, else at its open, else the bar before's.
func AttachOI(bars []LevelBar, hist []OISample, periodMs int64) {
	at := make(map[int64]float64, len(hist))
	for _, h := range hist {
		if h.OI > 0 {
			at[h.T] = h.OI
		}
	}
	last := 0.0
	for i := range bars {
		oi, ok := at[bars[i].T+periodMs]
		if !ok {
			if oi, ok = at[bars[i].T]; !ok {
				oi = last
			}
		}
		bars[i].OI, last = oi, oi
	}
}
