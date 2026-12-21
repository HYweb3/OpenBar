package pine

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"candle/market"
)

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

const hourMs, dayMs = 3_600_000, 86_400_000

// extEnv is an hourly BTCUSDT chart whose request.security reads from bars
// by market and Pine bar size, counting what it is asked.
func extEnv(feeds map[string][]market.Bar, asked map[string]int) Env {
	return Env{Ticker: "BTCUSDT", IntervalMs: hourMs, Period: "60", LastClosed: true, DayOf: func(t int64) int64 { return t / dayMs },
		Security: func(sym, tf string) ([]market.Bar, error) {
			if asked != nil {
				asked[sym+" "+tf]++
			}
			bars, ok := feeds[sym+" "+tf]
			if !ok {
				return nil, errors.New("no such market")
			}
			return bars, nil
		}}
}

func runEnv(t *testing.T, src string, bars []market.Bar, env Env) *Machine {
	t.Helper()
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	m := s.Run(nil, bars, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	return m
}

func ramp(n int, ms int64, base float64) []market.Bar {
	bars := make([]market.Bar, n)
	for i := range bars {
		c := base + float64(i)
		bars[i] = market.Bar{T: int64(i) * ms, O: c - 0.5, H: c + 2, L: c - 3, C: c, V: 1}
	}
	return bars
}

func wantPlot(t *testing.T, m *Machine, j int, want map[int]float64) {
	t.Helper()
	for i, w := range want {
		if got := m.Plots[j][i]; !near(got, w) {
			t.Errorf("plot %d, bar %d: %v, want %v", j, i, got, w)
		}
	}
}

// Another market's daily bars on an hourly chart: each hour sees the day
// closed by its close; with lookahead the day it is in; with gaps the new
// day's value only on the hour it came.
func TestSecurityOtherMarketDaily(t *testing.T) {
	asked := map[string]int{}
	env := extEnv(map[string][]market.Bar{"ETHUSDT D": ramp(2, dayMs, 100)}, asked)
	m := runEnv(t, `//@version=6
indicator("x")
[c, s] = request.security("BINANCE:ETHUSDT", "D", [close, ta.sma(close, 2)])
plot(c)
plot(s)
plot(request.security("ETHUSDT", "D", close, lookahead = barmerge.lookahead_on))
plot(request.security("ETHUSDT", "D", close, gaps = barmerge.gaps_on))
`, ramp(48, hourMs, 1), env)
	wantPlot(t, m, 0, map[int]float64{0: na, 22: na, 23: 100, 46: 100, 47: 101})
	wantPlot(t, m, 1, map[int]float64{23: na, 47: 100.5})
	wantPlot(t, m, 2, map[int]float64{0: 100, 23: 100, 24: 101, 47: 101})
	wantPlot(t, m, 3, map[int]float64{22: na, 23: 100, 24: na, 46: na, 47: 101})
	if len(asked) != 1 || asked["ETHUSDT D"] == 0 {
		t.Fatalf("asked %v, want ETHUSDT D only", asked)
	}
}

// The chart's market at a shorter bar size: each hour takes its last
// closed quarter, or with lookahead its first; ta.* run on the quarters.
func TestSecurityShorterBars(t *testing.T) {
	quarters := testBars(96)
	for i := range quarters {
		quarters[i].T = int64(i) * 900_000
	}
	env := extEnv(map[string][]market.Bar{"BTCUSDT 15": quarters}, nil)
	m := runEnv(t, `//@version=6
indicator("x")
plot(request.security(syminfo.tickerid, "15", close))
plot(request.security(syminfo.tickerid, "15", close, lookahead = barmerge.lookahead_on))
plot(request.security(syminfo.tickerid, "15", ta.rsi(close, 14)))
`, ramp(24, hourMs, 1), env)
	rsi := runEnv(t, "//@version=6\nindicator(\"x\")\nplot(ta.rsi(close, 14))", quarters, Env{IntervalMs: 900_000, Period: "15"})
	for i := range 24 {
		wantPlot(t, m, 0, map[int]float64{i: quarters[i*4+3].C})
		wantPlot(t, m, 1, map[int]float64{i: quarters[i*4].C})
		wantPlot(t, m, 2, map[int]float64{i: rsi.Plots[0][i*4+3]})
	}
}

// Without lookahead no chart bar sees a bar that closes after it: changing
// every later bar of the other market leaves its value as it was, and a
// chart still forming its newest bar never takes the other market's
// forming one.
func TestSecurityNoFutureLeak(t *testing.T) {
	const src = `//@version=6
indicator("x")
plot(request.security("ETHUSDT", "240", ta.sma(close, 3)))
plot(request.security("ETHUSDT", "240", close))
`
	chart, four := ramp(48, hourMs, 1), ramp(12, 4*hourMs, 500)
	base := runEnv(t, src, chart, extEnv(map[string][]market.Bar{"ETHUSDT 240": four}, nil))
	for i := range chart {
		closes := chart[i].T + hourMs
		mutated := slices.Clone(four)
		for k := range mutated {
			if mutated[k].T+4*hourMs > closes {
				mutated[k].C *= 10
			}
		}
		m := runEnv(t, src, chart, extEnv(map[string][]market.Bar{"ETHUSDT 240": mutated}, nil))
		for j := range 2 {
			if !near(m.Plots[j][i], base.Plots[j][i]) {
				t.Fatalf("bar %d plot %d: %v after the later bars changed, %v before", i, j, m.Plots[j][i], base.Plots[j][i])
			}
		}
	}
	// Live: the chart grows bar by bar, the other market's newest bar forms.
	for n := 1; n <= len(chart); n++ {
		now := chart[n-1].T + hourMs/2
		var live []market.Bar
		for _, b := range four {
			if b.T <= now {
				live = append(live, b)
			}
		}
		live[len(live)-1].C = -1 // forming: never to be seen
		env := extEnv(map[string][]market.Bar{"ETHUSDT 240": live}, nil)
		env.LastClosed = false
		m := runEnv(t, src, chart[:n], env)
		for i := range n {
			if m.Plots[1][i] == -1 {
				t.Fatalf("%d bars: bar %d took the forming bar", n, i)
			}
			if i < n-1 && !near(m.Plots[1][i], base.Plots[1][i]) {
				t.Fatalf("%d bars: bar %d repainted to %v from %v", n, i, m.Plots[1][i], base.Plots[1][i])
			}
		}
	}
}

func TestSecurityHeikinAshiOtherMarket(t *testing.T) {
	days := ramp(2, dayMs, 100)
	m := runEnv(t, `//@version=6
indicator("x")
plot(request.security(ticker.heikinashi("ETHUSDT"), "D", close, lookahead = barmerge.lookahead_on))
`, ramp(48, hourMs, 1), extEnv(map[string][]market.Bar{"ETHUSDT D": days}, nil))
	ha := func(b market.Bar) float64 { return (b.O + b.H + b.L + b.C) / 4 }
	wantPlot(t, m, 0, map[int]float64{0: ha(days[0]), 47: ha(days[1])})
}

// Where there is nothing to take the bars from, or they do not come, the
// script stops with why; while they load it shows na, and their coming
// works it out again.
func TestSecurityMissingData(t *testing.T) {
	const src = "//@version=6\nindicator(\"x\")\nplot(request.security(\"ETHUSDT\", \"D\", close))"
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	chart := ramp(48, hourMs, 1)
	offline := Env{Ticker: "BTCUSDT", IntervalMs: hourMs, Period: "60"}
	if m := s.Run(nil, chart, nil, 0, offline); m.Err == nil || !strings.Contains(m.Err.Error(), "ETHUSDT") || !strings.Contains(m.Err.Error(), "pinecheck") {
		t.Fatalf("offline: %v", m.Err)
	}
	lower, _ := Compile("//@version=6\nindicator(\"x\")\nplot(request.security(syminfo.tickerid, \"15\", close))")
	if m := lower.Run(nil, chart, nil, 0, offline); m.Err == nil {
		t.Fatal("a shorter bar size ran on the chart's own bars")
	}
	if m := s.Run(nil, chart, nil, 0, extEnv(nil, nil)); m.Err == nil || !strings.Contains(m.Err.Error(), "no such market") {
		t.Fatalf("failed feed: %v", m.Err)
	}
	var feed []market.Bar
	env := extEnv(nil, nil)
	env.Security = func(string, string) ([]market.Bar, error) {
		if feed == nil {
			return nil, ErrSecurityPending
		}
		return feed, nil
	}
	m := s.Run(nil, chart, nil, 0, env)
	if m.Err != nil || !math.IsNaN(m.Plots[0][47]) {
		t.Fatalf("loading: %v %v", m.Err, m.Plots[0][47])
	}
	feed = ramp(2, dayMs, 100)
	m = s.Run(m, chart, nil, 0, env)
	wantPlot(t, m, 0, map[int]float64{23: 100, 47: 101})
}
