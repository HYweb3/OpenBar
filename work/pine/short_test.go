package pine

import (
	"math"
	"testing"
)

// Short and Reach tell when a script's windows are all full, as its plot
// shows it: windows of windows add up, those over request.security's longer
// bars count in the chart's, and what waits for an event, or takes all the
// bars there are, does not ask for more.
func TestShortOfBars(t *testing.T) {
	for _, c := range []struct {
		name, src string
		bars      int
		short     int
		reach     int
	}{
		{"window", "ta.sma(close, 50)", 40, 39, 50},
		{"window full", "ta.sma(close, 50)", 60, 48, 50},
		{"past value", "close[70]", 60, 59, 71},
		{"window of a window", "ta.sma(ta.sma(close, 50), 30)", 60, 59, 79},
		{"rsi of an average", "ta.rsi(ta.sma(close, 20), 14)", 100, 32, 34},
		{"past of an average", "ta.sma(close, 50)[30]", 60, 59, 80},
		{"longer bars", "request.security(syminfo.tickerid, 'D', ta.sma(close, 5))", 60, 59, 100},
		{"all there is", "ta.highest(high, bar_index + 1)", 60, -1, 60},
		{"an event", "ta.sma(bar_index == 55 ? close : na, 10)", 60, 8, 10},
	} {
		s, err := Compile("//@version=5\nindicator('x')\nplot(" + c.src + ")")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		bars := testBars(c.bars)
		m := s.Run(nil, bars, nil, 0, Env{Tick: 0.01, Ticker: "BTCUSDT", IntervalMs: 3_600_000, Period: "60"})
		if m.Short != c.short || m.Reach != c.reach {
			t.Errorf("%s: short to bar %d with a reach of %d, want %d and %d", c.name, m.Short, m.Reach, c.short, c.reach)
		}
		if c.short < 0 || c.name == "an event" {
			continue
		}
		for i, v := range m.Plots[0] {
			if c.name != "longer bars" && math.IsNaN(v) != (i <= c.short) {
				t.Errorf("%s: bar %d is %v", c.name, i, v)
				break
			}
		}
	}
}
