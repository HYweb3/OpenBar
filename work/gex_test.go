package main

import (
	"math"
	"slices"
	"testing"
	"time"

	"candle/market"
)

func TestBSGamma(t *testing.T) {
	// φ(d1)/(Sσ√T) with S=K=100, σ=0.5, T=0.1: d1 = 0.0125/0.158114 = 0.0790569.
	if g := bsGamma(100, 100, 0.5, 0.1); math.Abs(g-0.02515260040048569) > 1e-12 {
		t.Errorf("bsGamma = %.15f, want 0.025152600400486", g)
	}
	if g := bsGamma(100, 100, 0, 0.1); g != 0 {
		t.Errorf("no volatility should have no gamma, got %v", g)
	}
}

func TestGEXBuckets(t *testing.T) {
	h, d := time.Hour, 24*time.Hour
	for _, c := range []struct {
		left time.Duration
		want int
	}{
		{-h, gex0DTE}, {23 * h, gex0DTE}, {d, gex1DTE}, {2*d - time.Second, gex1DTE}, {2 * d, gexWeek},
		{7 * d, gexWeek}, {7*d + time.Second, gexMonth}, {30 * d, gexMonth}, {31 * d, gexQuarter},
		{90 * d, gexQuarter}, {90*d + h, gexLater},
	} {
		if got := gexBucketOf(c.left); got != c.want {
			t.Errorf("gexBucketOf(%v) = %s, want %s", c.left, gexBucketNames[got], gexBucketNames[c.want])
		}
	}
}

var gexNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func gexOpt(strike float64, call bool, oi float64, expiresIn time.Duration) market.Option {
	return market.Option{Strike: strike, Call: call, OI: oi, IV: 0.5, Underlying: 100, Index: 100, Expiry: gexNow.Add(expiresIn)}
}

func TestBuildGEX(t *testing.T) {
	day := 24 * time.Hour
	opts := []market.Option{
		gexOpt(110, true, 500, 10*day),       // the call wall above
		gexOpt(105, true, 300, 10*day),       // a smaller one
		gexOpt(90, false, 600, 10*day),       // the put wall below
		gexOpt(95, false, 100, 10*day),       // a smaller one
		gexOpt(100, true, 400, 12*time.Hour), // at the money, expiring today
		gexOpt(100, false, 100, 40*day),
		gexOpt(120, true, 50, 200*day),
	}
	r := buildGEX("BTC", opts, gexNow)
	if r.spot != 100 || r.currency != "BTC" || !r.at.Equal(gexNow) {
		t.Fatalf("report header = %v %v %v", r.spot, r.currency, r.at)
	}
	if len(r.strikes) != 6 || r.strikes[0].strike != 90 || r.strikes[5].strike != 120 {
		t.Fatalf("strikes not one per strike ascending: %+v", r.strikes)
	}
	var at100 gexStrike
	for _, st := range r.strikes {
		if sum := st.by[0] + st.by[1] + st.by[2] + st.by[3] + st.by[4] + st.by[5]; math.Abs(sum-st.net) > 1e-6 || math.Abs(st.call+st.put-st.net) > 1e-6 {
			t.Errorf("strike %v groups %v sum %v, net %v", st.strike, st.by, sum, st.net)
		}
		if st.strike == 100 {
			at100 = st
		}
	}
	if at100.by[gex0DTE] <= 0 || at100.by[gexQuarter] >= 0 || at100.by[gexMonth] != 0 {
		t.Errorf("strike 100 groups = %v: want 0DTE call positive, 31-90 put negative", at100.by)
	}
	// One contract: γ × OI × S² × 1%.
	want := bsGamma(100, 100, 0.5, 0.5/365) * 400 * 100 * 100 * 0.01
	if math.Abs(at100.by[gex0DTE]-want) > 1e-6 {
		t.Errorf("0DTE GEX = %v, want %v", at100.by[gex0DTE], want)
	}

	levels := map[gexLevelKind][]float64{}
	for _, l := range r.levels {
		levels[l.kind] = append(levels[l.kind], l.price)
	}
	if got := levels[gexCallRes]; len(got) != 1 || got[0] != 110 {
		t.Errorf("call resistance = %v, want 110", got)
	}
	if got := levels[gexPutSup]; len(got) != 1 || got[0] != 90 {
		t.Errorf("put support = %v, want 90", got)
	}
	if got := levels[gexMagnet]; len(got) != 1 || got[0] != 100 {
		t.Errorf("magnet = %v, want 100 (the 0DTE at-the-money calls)", got)
	}
	ranks := levels[gexRank]
	if len(ranks) != 2 || slices.Contains(ranks, 120) {
		t.Fatalf("GEX ranks = %v, want 105 and 95: 120 is past ±15%%", ranks)
	}
	for _, p := range ranks {
		if p == 110 || p == 90 || p == 100 {
			t.Errorf("GEX rank repeats a level already picked: %v", ranks)
		}
	}
	if r.atPrice <= 0 {
		t.Errorf("gamma at price = %v, want positive with the calls dominating", r.atPrice)
	}
}

func TestGEXFlip(t *testing.T) {
	day := 24 * time.Hour
	opts := []market.Option{gexOpt(85, false, 1000, 20*day), gexOpt(115, true, 1000, 20*day)}
	r := buildGEX("ETH", opts, gexNow)
	if r.flip <= 85 || r.flip >= 115 {
		t.Fatalf("flip = %v, want between the put and call walls", r.flip)
	}
	if lo, hi := totalGEXAt(opts, r.flip*0.98, gexNow), totalGEXAt(opts, r.flip*1.02, gexNow); lo >= 0 || hi <= 0 {
		t.Errorf("total GEX around the flip %v: below %v above %v, want negative then positive", r.flip, lo, hi)
	}
	// Puts only: negative everywhere, no flip, and negative gamma at price.
	r = buildGEX("ETH", opts[:1], gexNow)
	if r.flip != 0 || r.atPrice >= 0 {
		t.Errorf("puts only: flip %v atPrice %v, want 0 and negative", r.flip, r.atPrice)
	}
}
