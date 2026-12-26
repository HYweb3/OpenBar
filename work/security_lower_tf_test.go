package main

import (
	"math"
	"testing"

	"candle/market"
)

func TestSecurityLowerTFOnTheChart(t *testing.T) {
	chart := fakeBars(600, 3_600_000)
	quarters := make([]market.Bar, 0, len(chart)*4+1)
	for _, bar := range chart {
		for j, prices := range [][2]float64{{100, 102}, {102, 99}, {99, 105}, {105, 101}} {
			quarters = append(quarters, market.Bar{T: bar.T + int64(j)*900_000, O: prices[0], H: 105, L: 99, C: prices[1], V: float64(j+1) * 100})
		}
	}
	quarters = append(quarters, market.Bar{T: chart[len(chart)-1].T + 3_600_000, O: 1, C: 2, V: 999999})
	a, posts, asked := securityApp(t, map[string][]market.Bar{"BTCUSDT 15m": quarters})
	key, err := a.saveScript("", `//@version=6
indicator("Intrabar volume", overlay=true)
volumes() => [close > open ? volume : 0.0, close < open ? volume : 0.0]
[up, down] = request.security_lower_tf(syminfo.tickerid, "15", volumes())
plot(array.sum(up), "Up")
plot(array.sum(down), "Down")
plot(array.size(up), "Count")
`)
	if err != nil {
		t.Fatal(err)
	}
	kind, _ := kindOf(key)
	a.addIndicator(kind)
	ind := findInd(a, key)
	tt := newTester(a, false)
	drainPosts(t, posts, func() bool { f := a.secFeeds["BTCUSDT 15m"]; return f != nil && !f.loading })
	tt.Frame()
	s := a.series[ind.ID]
	if s == nil || s.vm == nil || s.vm.Err != nil {
		t.Fatalf("lower-timeframe chart series: %+v", s)
	}
	for _, i := range []int{0, 299, 599} {
		for j, want := range []float64{400, 600, 4} {
			if got := s.at(j, i); got != want {
				t.Fatalf("bar %d, plot %d: %v, want %v", i, j, got, want)
			}
		}
	}
	if len(*asked) != 1 || (*asked)[0] != "BTCUSDT 15m" {
		t.Fatalf("requested feeds: %v", *asked)
	}
	a.cutAt(300)
	tt.Frame()
	s = a.series[ind.ID]
	if s == nil || s.vm == nil || s.vm.Err != nil {
		t.Fatalf("lower-timeframe replay series: %+v", s)
	}
	for j, want := range []float64{400, 600, 4} {
		if got := s.at(j, 300); got != want {
			t.Fatalf("replay plot %d: %v, want %v", j, got, want)
		}
	}
	if !math.IsNaN(s.at(0, 301)) {
		t.Fatal("replay plotted beyond its current bar")
	}
}
