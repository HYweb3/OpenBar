package deriv

import (
	"math"
	"testing"
)

// The cases of order-flow-screener's __tests__/derivatives.test.ts, in Go.

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestFundingAndBasis(t *testing.T) {
	near(t, "1h funding over 8h", Funding8h(0.00001, 1), 0.00008)
	near(t, "8h funding over 8h", Funding8h(0.0001, 8), 0.0001)
	near(t, "unknown interval", Funding8h(0.0001, 0), 0.0001)
	near(t, "4h funding over 8h", Funding8h(0.0001, 4), 0.0002)
	near(t, "annualized", Annualized(0.0001, 8), 0.1095)
	near(t, "annualized 4h", Annualized(0.0001, 4), 0.219)
	near(t, "basis", BasisBps(50_010, 50_000), 2)
	if !math.IsNaN(BasisBps(50_010, 0)) {
		t.Error("a basis without the index")
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		price, oi float64
		want      Regime
	}{
		{0.01, 0.01, NewLongs}, {0.01, -0.01, ShortCovering}, {-0.01, 0.01, NewShorts}, {-0.01, -0.01, LongUnwind},
		{0.0001, 0.05, Flat}, {0.05, 0.0001, Flat},
		{0.0004999, 0.05, Flat}, {0.0005, 0.001, NewLongs}, {-0.0005, -0.001, LongUnwind},
	} {
		if got := Classify(c.price, c.oi); got != c.want {
			t.Errorf("Classify(%v, %v) = %v, want %v", c.price, c.oi, got, c.want)
		}
	}
}

func TestWindowChange(t *testing.T) {
	h := make([]Point, 601)
	for i := range h {
		h[i] = Point{T: int64(i) * 1000, OI: 1000 + float64(i), Price: 100 - float64(i)*0.01}
	}
	c, ok := WindowChange(h, 300_000)
	if !ok || c.From.T != 300_000 || c.Regime != NewShorts {
		t.Fatalf("%+v %v", c, ok)
	}
	near(t, "OI delta", c.OIDelta, 300)
	near(t, "OI change", c.OI, 300.0/1300)
	near(t, "price change", c.Price, (94.0-97)/97)
	if _, ok := WindowChange(h[:1], 300_000); ok {
		t.Error("one point")
	}
	// Ten minutes of history is no fifteen minutes' change.
	if _, ok := WindowChange(h, 900_000); ok {
		t.Error("a window longer than the history")
	}
	// Samples five minutes apart: read between them.
	sparse := []Point{{0, 100, 10}, {300_000, 103, 10}, {600_000, 102, 10}, {900_000, 104, 10.1}, {1_000_000, 105, 10.2}}
	c, ok = WindowChange(sparse, 900_000)
	if !ok || c.From.T != 100_000 || c.From.OI != 101 || c.Regime != NewLongs {
		t.Fatalf("sparse: %+v %v", c, ok)
	}
	// Not across a gap longer than MaxGap.
	if _, ok := WindowChange([]Point{{0, 100, 10}, {600_000, 101, 10}, {700_000, 102, 11}}, 300_000); ok {
		t.Fatal("across a gap of ten minutes")
	}
}
