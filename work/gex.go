package main

import (
	"cmp"
	"math"
	"slices"
	"time"

	"candle/market"
)

// The expiry groups of the GEX table, by the time left until an option
// expires: under a day, under two, then up to a week, a month, a quarter and
// beyond.
const (
	gex0DTE = iota
	gex1DTE
	gexWeek
	gexMonth
	gexQuarter
	gexLater
	gexBuckets
)

// gexNear is how far from the price a strike counts: the table lists those
// within it, and the key levels are picked from them.
const gexNear = 0.15

var gexBucketNames = [gexBuckets]string{"0DTE", "1DTE", "2-7DTE", "8-30", "31-90", "90+"}

func gexBucketOf(left time.Duration) int {
	const day = 24 * time.Hour
	switch {
	case left < day:
		return gex0DTE
	case left < 2*day:
		return gex1DTE
	case left <= 7*day:
		return gexWeek
	case left <= 30*day:
		return gexMonth
	case left <= 90*day:
		return gexQuarter
	}
	return gexLater
}

// gexStrike is one strike's dealer gamma exposure, in dollars per 1% move:
// the calls' (positive), the puts' (negative), the net in each expiry group
// and in all.
type gexStrike struct {
	strike    float64
	call, put float64
	by        [gexBuckets]float64
	net       float64
}

type gexLevelKind int

const (
	gexCallRes gexLevelKind = iota
	gexPutSup
	gexMagnet
	gexRank // GEX 1..4, rank says which
)

type gexLevel struct {
	kind  gexLevelKind
	rank  int
	price float64
	gex   float64
}

// gexReport is everything the panel and the chart show of one Deribit
// snapshot: the coin's index price, each strike (ascending), the key levels,
// the dealers' total gamma at the index price, the price where it turns from
// positive to negative (0 for none within ±30%), and when it was taken.
type gexReport struct {
	currency string
	spot     float64
	strikes  []gexStrike
	levels   []gexLevel
	atPrice  float64
	flip     float64
	at       time.Time
}

// bsGamma is Black–Scholes gamma with no interest: φ(d1) / (S σ √T).
func bsGamma(s, k, sigma, t float64) float64 {
	if s <= 0 || k <= 0 || sigma <= 0 || t <= 0 {
		return 0
	}
	v := sigma * math.Sqrt(t)
	d1 := (math.Log(s/k) + v*v/2) / v
	return math.Exp(-d1*d1/2) / math.Sqrt(2*math.Pi) / (s * v)
}

// yearsLeft is the time until expiry in years, at least an hour.
func yearsLeft(expiry, now time.Time) float64 {
	return max(expiry.Sub(now), time.Hour).Hours() / (365 * 24)
}

// optionGEX is the dollars dealers trade per 1% move of the price s to stay
// hedged on o, assuming they are long the calls and short the puts: calls
// count positive, puts negative.
func optionGEX(o market.Option, s float64, now time.Time) float64 {
	g := bsGamma(s, o.Strike, o.IV, yearsLeft(o.Expiry, now)) * o.OI * s * s * 0.01
	if o.Call {
		return g
	}
	return -g
}

// totalGEXAt is every option's GEX were the price at s.
func totalGEXAt(opts []market.Option, s float64, now time.Time) float64 {
	sum := 0.0
	for _, o := range opts {
		sum += optionGEX(o, s, now)
	}
	return sum
}

// gexSpot is the coin's index price as Deribit reports it, else the nearest
// expiry's underlying.
func gexSpot(opts []market.Option) float64 {
	var near market.Option
	for _, o := range opts {
		if o.Index > 0 {
			return o.Index
		}
		if near.Underlying == 0 || o.Expiry.Before(near.Expiry) {
			near = o
		}
	}
	return near.Underlying
}

// buildGEX sums opts by strike and expiry group, each at its own
// underlying's price, and picks the levels.
func buildGEX(currency string, opts []market.Option, now time.Time) gexReport {
	r := gexReport{currency: currency, spot: gexSpot(opts), at: now}
	byStrike := map[float64]*gexStrike{}
	for _, o := range opts {
		st := byStrike[o.Strike]
		if st == nil {
			st = &gexStrike{strike: o.Strike}
			byStrike[o.Strike] = st
		}
		g := optionGEX(o, o.Underlying, now)
		if o.Call {
			st.call += g
		} else {
			st.put += g
		}
		st.by[gexBucketOf(o.Expiry.Sub(now))] += g
		st.net += g
	}
	for _, st := range byStrike {
		r.strikes = append(r.strikes, *st)
	}
	slices.SortFunc(r.strikes, func(a, b gexStrike) int { return cmp.Compare(a.strike, b.strike) })
	r.levels = gexLevels(r.strikes, r.spot)
	if r.spot > 0 {
		r.atPrice = totalGEXAt(opts, r.spot, now)
		r.flip = gexFlip(opts, r.spot, now)
	}
	return r
}

// gexLevels picks the call resistance (the largest call GEX above spot), the
// put support (the largest put GEX below), the magnet (the largest positive
// net) and GEX 1..4 (the largest net either way, not already picked).
func gexLevels(strikes []gexStrike, spot float64) []gexLevel {
	// A level far from the price says nothing of where it goes next: today's
	// largest positive strike may be 40% away.
	strikes = slices.DeleteFunc(slices.Clone(strikes), func(st gexStrike) bool { return math.Abs(st.strike/spot-1) > gexNear })
	var out []gexLevel
	taken := map[float64]bool{}
	pick := func(kind gexLevelKind, score func(gexStrike) float64, val func(gexStrike) float64) {
		best, bestScore := -1, 0.0
		for i, st := range strikes {
			if sc := score(st); sc > bestScore {
				best, bestScore = i, sc
			}
		}
		if best >= 0 {
			st := strikes[best]
			out = append(out, gexLevel{kind: kind, price: st.strike, gex: val(st)})
			taken[st.strike] = true
		}
	}
	net := func(st gexStrike) float64 { return st.net }
	pick(gexCallRes, func(st gexStrike) float64 {
		if st.strike <= spot {
			return 0
		}
		return st.call
	}, func(st gexStrike) float64 { return st.call })
	pick(gexPutSup, func(st gexStrike) float64 {
		if st.strike >= spot {
			return 0
		}
		return -st.put
	}, func(st gexStrike) float64 { return st.put })
	pick(gexMagnet, net, net)
	rest := slices.DeleteFunc(strikes, func(st gexStrike) bool { return taken[st.strike] || st.net == 0 })
	slices.SortStableFunc(rest, func(a, b gexStrike) int { return cmp.Compare(math.Abs(b.net), math.Abs(a.net)) })
	for i, st := range rest[:min(len(rest), 4)] {
		out = append(out, gexLevel{kind: gexRank, rank: i + 1, price: st.strike, gex: st.net})
	}
	return out
}

// gexFlip is the price within ±30% of spot nearest to it where the total GEX
// turns from positive above to negative below, linearly between steps of
// 0.25%; 0 where it does not.
func gexFlip(opts []market.Option, spot float64, now time.Time) float64 {
	const steps, reach = 240, 0.30
	prevP, prevG := 0.0, 0.0
	best := 0.0
	for i := 0; i <= steps; i++ {
		p := spot * (1 - reach + 2*reach*float64(i)/steps)
		g := totalGEXAt(opts, p, now)
		if i > 0 && prevG < 0 && g >= 0 {
			x := prevP + (p-prevP)*(-prevG)/(g-prevG)
			if best == 0 || math.Abs(x-spot) < math.Abs(best-spot) {
				best = x
			}
		}
		prevP, prevG = p, g
	}
	return best
}
