package main

import (
	"math/rand"
	"os"
	"testing"

	"candle/market"
	"candle/pine"
)

// The trendlines' cross is the price changing sides of the line shown, not
// the line giving way to the one of a new fractal.
func TestTrendlinesCrossOneLine(t *testing.T) {
	src, err := os.ReadFile("indicators/trendlines.pine")
	if err != nil {
		t.Fatal(err)
	}
	s, err := pine.Compile(string(src) + `
sideUp = math.sign(close - yUp)
sideDn = math.sign(close - yDn)
plot(crossUpper or crossLower ? 1 : 0)
plot(crossUpper and sideUp == math.sign(close[1] - (yUp - mUp)) or crossLower and sideDn == math.sign(close[1] - (yDn - mDn)) ? 1 : 0)
`)
	if err != nil {
		t.Fatal(err)
	}
	r, price := rand.New(rand.NewSource(1)), 100.0
	bars := make([]market.Bar, 1000)
	for i := range bars {
		o := price
		price += r.NormFloat64()
		bars[i] = market.Bar{T: int64(i) * 60_000, O: o, H: max(o, price) + r.Float64(), L: min(o, price) - r.Float64(), C: price, V: 1}
	}
	m := s.Run(nil, bars, nil, 0, pine.Env{Tick: 0.01, Ticker: "BTCUSDT", Period: "1", IntervalMs: 60_000, LastClosed: true})
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	var crosses, wrong float64
	for i := range bars {
		crosses += m.Plots[len(m.Plots)-2][i]
		wrong += m.Plots[len(m.Plots)-1][i]
	}
	if crosses == 0 || wrong != 0 {
		t.Errorf("%v crosses, %v of them with the price on one side of its line", crosses, wrong)
	}
}
