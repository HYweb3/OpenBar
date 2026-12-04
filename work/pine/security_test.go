package pine

import "testing"

// request.security on the chart's market at a longer bar size gives each
// bar the values of the day it is in, as TradingView does on bars past:
// with lookahead the day's last, without it the day before's until the
// day's last bar.
func TestSecurityLongerBars(t *testing.T) {
	cs := make([]float64, 48) // two days of hours, closing 0 to 47
	for i := range cs {
		cs[i] = float64(i)
	}
	_, m := run(t, `//@version=5
indicator("x")
len = input.int(2)
[o, c] = request.security(syminfo.tickerid, "D", [open, close], lookahead = barmerge.lookahead_on)
plot(o)
plot(c)
plot(request.security(syminfo.tickerid, "D", close[1], lookahead = barmerge.lookahead_on))
plot(request.security(syminfo.tickerid, "D", close))
plot(request.security(syminfo.tickerid, "D", ta.sma(close, len), lookahead = barmerge.lookahead_on))
daily(string tf) => request.security(syminfo.tickerid, tf, high, lookahead = barmerge.lookahead_on)
plot(daily("D"))
`, closes(cs...))
	for _, c := range []struct {
		bar  int
		want []float64 // by plot
	}{
		{0, []float64{0, 23, na, na, na, 24}},
		{22, []float64{0, 23, na, na, na, 24}},
		{23, []float64{0, 23, na, 23, na, 24}},
		{24, []float64{24, 47, 23, 23, 35, 48}},
		{47, []float64{24, 47, 23, 47, 35, 48}},
	} {
		for j, w := range c.want {
			if got := m.Plots[j][c.bar]; !near(got, w) {
				t.Errorf("bar %d, plot %d: %v, want %v", c.bar, j, got, w)
			}
		}
	}
}
