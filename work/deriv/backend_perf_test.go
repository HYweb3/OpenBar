package deriv

import "testing"

func BenchmarkLiquidationPace(b *testing.B) {
	liqs := make([]Liquidation, 200)
	for i := range liqs {
		liqs[i] = Liquidation{T: int64(i) * 1000, Long: i%2 == 0, Notional: 2000}
	}
	liqs[len(liqs)-1].Notional = 500000
	for b.Loop() {
		if got := PaceOf(Buckets(liqs, 10000, 20, 199000), CascadeFloor(10000)); got != Cascade {
			b.Fatal(got)
		}
	}
}

func BenchmarkLevelUpdate(b *testing.B) {
	bars := make([]LevelBar, 512)
	for i := range bars {
		bars[i] = levelBar(int64(i)*60000, 100+float64(i%7), 1000+float64(i), 0.55, 0.004)
	}
	r, _ := PriceRange(bars)
	for b.Loop() {
		m := BuildMap(bars, r, 128)
		s := SummarizeClusters(m, 103, 2)
		if len(m.Times) != len(bars) || m.Scale <= 0 || s.LongTotal <= 0 {
			b.Fatal("empty map")
		}
	}
}
