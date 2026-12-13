package main

import (
	"math"
	"testing"

	"candle/market"
)

func gridFakeBars(n int, base, span float64) []market.Bar {
	bars := make([]market.Bar, n)
	for i := range bars {
		mid := base + math.Sin(float64(i)/3)*span
		bars[i] = market.Bar{
			T: int64(i * 3_600_000),
			O: mid, C: mid,
			H: mid + span*0.2, L: mid - span*0.2,
		}
	}
	return bars
}

func TestGridDetectRangeOscillating(t *testing.T) {
	bars := gridFakeBars(40, 100, 1)
	r, ok := gridDetectRange(bars, 20, 5)
	if !ok || !r.Valid {
		t.Fatalf("tight bars should read as a range: %+v ok=%v", r, ok)
	}
	if r.Source != gridAuto {
		t.Fatalf("auto range source = %q", r.Source)
	}
	if !(r.Low < r.Mid && r.Mid < r.High) {
		t.Fatalf("bad band low/mid/high: %+v", r)
	}
}

func TestGridDetectRangeTrending(t *testing.T) {
	bars := make([]market.Bar, 40)
	for i := range bars {
		p := float64(100 + i*5)
		bars[i] = market.Bar{T: int64(i * 3_600_000), O: p, H: p, L: p, C: p}
	}
	if _, ok := gridDetectRange(bars, 20, 2); ok {
		t.Fatal("a straight uptrend must not qualify as a range")
	}
}

func TestGridDetectRangeTooShort(t *testing.T) {
	bars := gridFakeBars(5, 100, 1)
	if _, ok := gridDetectRange(bars, 20, 3); ok {
		t.Fatal("not enough bars to detect a range")
	}
}

func TestGridManualRange(t *testing.T) {
	if _, ok := gridManualRange(100, 90); ok {
		t.Fatal("low above high must be rejected")
	}
	r, ok := gridManualRange(90, 110)
	if !ok || r.Mid != 100 || r.Source != gridManual {
		t.Fatalf("manual range wrong: %+v ok=%v", r, ok)
	}
}

func TestGridResolveStepPercent(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Valid: true}
	cfg := gridSettings{StepPct: 0.5}
	step := gridResolveStep(&r, cfg)
	if step <= 0 || math.Abs(step-0.5) > 1e-9 {
		t.Fatalf("percent step = %v, want 0.5", step)
	}
}

func TestGridPlanPricesAroundMid(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	buys, sells := gridPlanPrices(r, 3)
	if len(buys) != 3 || len(sells) != 3 {
		t.Fatalf("want 3 buys and 3 sells, got %d/%d: %v %v", len(buys), len(sells), buys, sells)
	}
	for _, b := range buys {
		if !(b < r.Mid && b >= r.Low) {
			t.Fatalf("buy %v outside band below mid", b)
		}
	}
	for _, s := range sells {
		if !(s > r.Mid && s <= r.High) {
			t.Fatalf("sell %v outside band above mid", s)
		}
	}
	// nearest first
	if !(buys[0] > buys[1] && buys[1] > buys[2]) {
		t.Fatalf("buys not nearest-first: %v", buys)
	}
	if !(sells[0] < sells[1] && sells[1] < sells[2]) {
		t.Fatalf("sells not nearest-first: %v", sells)
	}
}

func TestGridBreached(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	if gridBreached(r, 100) {
		t.Fatal("mid must not be breached")
	}
	if gridBreached(r, 111) {
		t.Fatal("one step beyond edge is buffer, not a break")
	}
	if !gridBreached(r, 113) {
		t.Fatal("beyond the buffer must count as a break")
	}
	if !gridBreached(r, 87) {
		t.Fatal("lower break must count")
	}
}

func TestGridOppositePrice(t *testing.T) {
	if got := gridOppositePrice(98, 2, true); math.Abs(got-100) > 1e-9 {
		t.Fatalf("buy fill opposite = %v, want 100", got)
	}
	if got := gridOppositePrice(102, 2, false); math.Abs(got-100) > 1e-9 {
		t.Fatalf("sell fill opposite = %v, want 100", got)
	}
}

func TestGridClientIDStable(t *testing.T) {
	a := gridClientID("b1", 7)
	b := gridClientID("b1", 7)
	if a != b || a == "" {
		t.Fatalf("client id not stable: %q / %q", a, b)
	}
	if gridClientID("b1", 8) == a {
		t.Fatal("different seq must yield different id")
	}
}

func TestGridDefaults(t *testing.T) {
	s := gridDefaults(gridSettings{})
	if s.RangeMode != gridAuto || s.Levels != 3 || s.Lookback != 20 || s.SizeMode != gridPercent {
		t.Fatalf("defaults wrong: %+v", s)
	}
	if s.StepPct <= 0 {
		t.Fatal("a default step is required")
	}
}
