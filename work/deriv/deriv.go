// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/derivatives.ts, rewritten in Go and changed.

// Package deriv works out what a perpetual's derivatives data says: the
// joint move of price and open interest, funding over a common interval,
// the basis, and its liquidations in buckets. Pure functions: the app keeps
// the data and draws what they work out.
package deriv

import (
	"math"

	"sort"
)

// Funding8h is a funding rate settled every hours hours restated over 8,
// so that perpetuals settling every 1, 4 or 8 hours compare.
func Funding8h(rate, hours float64) float64 {
	if hours <= 0 {
		hours = 8
	}
	return rate * 8 / hours
}

// Annualized is a funding rate settled every hours hours over a year.
func Annualized(rate, hours float64) float64 {
	if hours <= 0 {
		hours = 8
	}
	return rate * 24 / hours * 365
}

// BasisBps is the mark price's premium over the index, in basis points;
// NaN without both.
func BasisBps(mark, index float64) float64 {
	if mark <= 0 || index <= 0 {
		return math.NaN()
	}
	return (mark - index) / index * 1e4
}

// A Regime is what the joint move of price and open interest says.
type Regime int

const (
	Flat          Regime = iota // either barely moved
	NewLongs                    // price up, open interest up
	ShortCovering               // price up, open interest down
	NewShorts                   // price down, open interest up
	LongUnwind                  // price down, open interest down
)

// Moves smaller than these fractions count as flat: 0.05% of price, 0.1%
// of open interest.
const (
	PriceFlat = 0.0005
	OIFlat    = 0.001
)

// Classify is the regime of a price change and an open interest change,
// as fractions (0.001 is 0.1%).
func Classify(priceChange, oiChange float64) Regime {
	if math.Abs(priceChange) < PriceFlat || math.Abs(oiChange) < OIFlat {
		return Flat
	}
	if priceChange > 0 {
		if oiChange > 0 {
			return NewLongs
		}
		return ShortCovering
	}
	if oiChange > 0 {
		return NewShorts
	}
	return LongUnwind
}

// Point is open interest (base units) and the price at T (Unix ms).
type Point struct {
	T         int64
	OI, Price float64
}

// Change is how price and open interest moved over a window.
type Change struct {
	Price, OI float64 // fractions
	OIDelta   float64 // base units
	Regime    Regime
	From, To  Point
}

// MaxGap is the longest gap between samples WindowChange reads across:
// Binance's history is 5 minutes apart, the polls 5 seconds.
const MaxGap = 300_000

// WindowChange is the move over the window ms up to the newest of history,
// oldest first, from where it was at the window's start: read between the
// samples either side of it, MaxGap apart at most. It is false with less
// than two points, or when history does not reach back to the window's
// start: a shorter window would be called this one.
func WindowChange(history []Point, window int64) (Change, bool) {
	n := len(history)
	if n < 2 {
		return Change{}, false
	}
	to := history[n-1]
	cut := to.T - window
	i := sort.Search(n, func(i int) bool { return history[i].T >= cut })
	if i == n-1 || i == 0 && history[0].T > cut {
		return Change{}, false
	}
	from := history[i]
	if from.T > cut {
		a, b := history[i-1], history[i]
		if b.T-a.T > MaxGap {
			return Change{}, false
		}
		w := float64(cut-a.T) / float64(b.T-a.T)
		from = Point{T: cut, OI: a.OI + (b.OI-a.OI)*w, Price: a.Price + (b.Price-a.Price)*w}
	}
	if from.OI <= 0 || from.Price <= 0 {
		return Change{}, false
	}
	c := Change{
		Price:   (to.Price - from.Price) / from.Price,
		OI:      (to.OI - from.OI) / from.OI,
		OIDelta: to.OI - from.OI,
		From:    from,
		To:      to,
	}
	c.Regime = Classify(c.Price, c.OI)
	return c, true
}
