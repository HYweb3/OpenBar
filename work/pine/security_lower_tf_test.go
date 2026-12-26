package pine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"candle/lang"
	"candle/market"
)

func lowerScript(t *testing.T, body string) *Script {
	t.Helper()
	s, err := Compile("//@version=6\nindicator('lower')\n" + body)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSecurityLowerTFScalar(t *testing.T) {
	for _, version := range []int{5, 6} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			m := runEnv(t, fmt.Sprintf(`//@version=%d
indicator('lower')
a = request.security_lower_tf('', '15', close)
plot(a.size())
plot(a.first())
plot(a.last())
plot(a.sum())
`, version), ramp(3, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": ramp(12, hourMs/4, 100)}, nil))
			checkPlot(t, m, 0, 4, 4, 4)
			checkPlot(t, m, 1, 100, 104, 108)
			checkPlot(t, m, 2, 103, 107, 111)
			checkPlot(t, m, 3, 406, 422, 438)
		})
	}
}

func TestSecurityLowerTFTuple(t *testing.T) {
	for _, expression := range []string{"[close, ta.sma(close, 2)]", "values()"} {
		t.Run(expression, func(t *testing.T) {
			m := runEnv(t, `//@version=6
indicator('lower')
values() => [close, ta.sma(close, 2)]
[a, b] = request.security_lower_tf('BINANCE:ETHUSDT', '15', `+expression+`)
plot(a.size())
plot(a.last())
plot(b.last())
`, ramp(3, hourMs, 1), extEnv(map[string][]market.Bar{"ETHUSDT 15": ramp(12, hourMs/4, 100)}, nil))
			checkPlot(t, m, 0, 4, 4, 4)
			checkPlot(t, m, 1, 103, 107, 111)
			checkPlot(t, m, 2, 102.5, 106.5, 110.5)
		})
	}
}

func TestSecurityLowerTFTypes(t *testing.T) {
	m := runEnv(t, `//@version=6
indicator('lower')
a = request.security_lower_tf('', '15', close > open)
b = request.security_lower_tf('', '15', color.red)
c = request.security_lower_tf('', '15', str.tostring(close))
plot(a.last() ? 1 : 0)
plot(b.last() == color.red ? 1 : 0)
plot(c.last() == '103' ? 1 : 0)
`, ramp(1, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": ramp(4, hourMs/4, 100)}, nil))
	for j := range 3 {
		checkPlot(t, m, j, 1)
	}
	for _, expression := range []string{"array.from(close)", "[close, array.from(close)]", "bad()", "label.new(bar_index, close)", "map.new<string, float>()", "matrix.new<float>(1, 1)", "table.new(position.top_right, 1, 1)"} {
		_, err := Compile("//@version=6\nindicator('lower')\nbad() => [close, array.from(close)]\na = request.security_lower_tf('', '15', " + expression + ")\nplot(0)")
		if err == nil {
			t.Errorf("accepted cross-VM reference: %s", expression)
		}
	}
}

func TestSecurityLowerTFArguments(t *testing.T) {
	for _, args := range []string{
		"", "''", "'', '15'", "timeframe='15', expression=close", "symbol='', expression=close", "symbol='', timeframe='15'",
		"1, '15', close", "'', 15, close", "'', '15', close, unknown=true", "'', '15', close, gaps=barmerge.gaps_on", "'', '15', close, lookahead=barmerge.lookahead_on", "'', '15', close, transp=10",
		"'', '15', close, symbol=''", "'', '15', close, ignore_invalid_symbol=true, ignore_invalid_symbol=false", "symbol='', '15', close",
		"'', '15', close, false, '', false, 10, 20", "'', '15', close, ignore_invalid_symbol='yes'", "'', '15', close, ignore_invalid_timeframe='yes'",
		"'', '15', close, ignore_invalid_symbol=array.from(true)", "'', '15', close, currency=1", "'', '15', close, calc_bars_count='all'", "'', '15', close, calc_bars_count=array.from(10)",
	} {
		t.Run(args, func(t *testing.T) {
			if _, err := Compile("//@version=6\nindicator('arguments')\na = request.security_lower_tf(" + args + ")\nplot(0)"); err == nil {
				t.Fatal("accepted missing or invalid arguments")
			}
		})
	}
	m := runEnv(t, `//@version=6
indicator('arguments')
a = request.security_lower_tf(expression=close, calc_bars_count=1, ignore_invalid_timeframe=false, currency='USD', timeframe='15', ignore_invalid_symbol=false, symbol='')
plot(a.size())
`, ramp(2, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": ramp(8, hourMs/4, 100)}, nil))
	checkPlot(t, m, 0, 4, 4)
}

func TestSecurityLowerTFBoundariesAndOrder(t *testing.T) {
	feed := ramp(9, hourMs/4, 100)
	for i := range feed {
		feed[i].T -= hourMs / 8
	}
	slices.Reverse(feed)
	before := slices.Clone(feed)
	chart := ramp(3, hourMs, 1)
	chart[1].T, chart[2].T = hourMs/2, 2*hourMs
	m := runEnv(t, `//@version=6
indicator('boundaries')
[a, times] = request.security_lower_tf('', '15', [close, time])
plot(a.size())
plot(a.sum())
plot(a.size() > 0 ? times.first() : 0)
plot(a.size() > 0 ? times.last() : 0)
`, chart, extEnv(map[string][]market.Bar{"BTCUSDT 15": feed}, nil))
	checkPlot(t, m, 0, 1, 3, 0)
	checkPlot(t, m, 1, 101, 312, 0)
	checkPlot(t, m, 2, hourMs/8, 5*hourMs/8, 0)
	checkPlot(t, m, 3, hourMs/8, 9*hourMs/8, 0)
	if !slices.Equal(feed, before) {
		t.Fatal("request changed the source's order")
	}
}

func TestSecurityLowerTFFunctionMetadata(t *testing.T) {
	for _, body := range []string{
		"    if close > open\n        [close, array.from(close)]\n    else\n        [close, array.from(open)]",
		"    switch\n        close > open => [close, label.new(bar_index, close)]\n        => [close, label.new(bar_index, open)]",
	} {
		if _, err := Compile("//@version=6\nindicator('metadata')\nbad() =>\n" + body + "\n[a, b] = request.security_lower_tf('', '15', bad())\nplot(0)"); err == nil {
			t.Fatal("conditional tuple lost its reference metadata")
		}
	}
	m := runEnv(t, `//@version=6
indicator('metadata')
values() =>
    if close > open
        [volume, 0.0]
    else
        [0.0, volume]
arrays() => request.security_lower_tf('', '15', values())
[up, down] = arrays()
plot(up.sum())
plot(down.sum())
`, ramp(3, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": ramp(12, hourMs/4, 100)}, nil))
	checkPlot(t, m, 0, 4, 4, 4)
	checkPlot(t, m, 1, 0, 0, 0)
}

func TestSecurityLowerTFStringHistory(t *testing.T) {
	m := runEnv(t, `//@version=6
indicator('text')
var seed = array.from('parent text')
a = request.security_lower_tf('', '15', 'left-' + str.tostring(close))
b = request.security_lower_tf('', '15', 'right-' + str.tostring(close))
previous = a[1]
plot(a.last() == 'left-' + str.tostring(103 + 4 * bar_index) ? 1 : 0)
plot(b.last() == 'right-' + str.tostring(103 + 4 * bar_index) ? 1 : 0)
plot(bar_index > 0 ? (previous.last() == 'left-' + str.tostring(99 + 4 * bar_index) ? 1 : 0) : 0)
`, ramp(310, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": ramp(1240, hourMs/4, 100)}, nil))
	for j := range 2 {
		wantPlot(t, m, j, map[int]float64{0: 1, 309: 1})
	}
	wantPlot(t, m, 2, map[int]float64{0: 0, 1: 1, 309: 1})
}

func TestSecurityLowerTFHistoricalRevision(t *testing.T) {
	for _, sym := range []string{"''", "ticker.heikinashi('BTCUSDT')"} {
		t.Run(sym, func(t *testing.T) {
			s := lowerScript(t, "a = request.security_lower_tf("+sym+", '15', ta.ema(close, 3))\nplot(a.sum())")
			chart, feed := ramp(310, hourMs, 1), ramp(1240, hourMs/4, 100)
			env := extEnv(map[string][]market.Bar{"BTCUSDT 15": feed}, nil)
			m := s.Run(nil, chart, nil, 0, env)
			if m.Err != nil {
				t.Fatal(m.Err)
			}
			old := m.Plots[0][0]
			feed[1].C += 500
			m = s.Run(m, chart, nil, len(chart)-1, env)
			compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
			if near(m.Plots[0][0], old) {
				t.Fatal("an earlier source revision did not refresh chart history")
			}
		})
	}
}

func TestSecurityLowerTFEqualLive(t *testing.T) {
	s := lowerScript(t, "a = request.security_lower_tf('', '', close)\nplot(a.size())")
	chart := ramp(310, hourMs, 1)
	env := Env{Ticker: "BTCUSDT", Period: "60", IntervalMs: hourMs}
	m := s.Run(nil, chart, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	wantPlot(t, m, 0, map[int]float64{0: 1, 308: 1, 309: 0})
	env.LastClosed = true
	m = s.Run(m, chart, nil, len(chart)-1, env)
	compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
	wantPlot(t, m, 0, map[int]float64{309: 1})
}

func TestSecurityLowerTFErrorsInEnglish(t *testing.T) {
	lang.Set("en")
	defer lang.Set("zh-CN")
	_, err := Compile("//@version=6\nindicator('errors')\na = request.security_lower_tf()\nplot(0)")
	if err == nil || !strings.Contains(err.Error(), "takes a symbol") {
		t.Fatalf("missing-argument translation: %v", err)
	}
	env := Env{Ticker: "BTCUSDT", Period: "60", IntervalMs: hourMs, LastClosed: true}
	for _, tf := range []string{"240", "invalid", "0"} {
		s := lowerScript(t, "a = request.security_lower_tf('', '"+tf+"', close)\nplot(a.size())")
		m := s.Run(nil, ramp(1, hourMs, 1), nil, 0, env)
		if m.Err == nil || !strings.Contains(m.Err.Error(), "must be valid") {
			t.Fatalf("invalid-timeframe translation: %v", m.Err)
		}
	}
	s := lowerScript(t, "a = request.security_lower_tf('', '15', close, ignore_invalid_symbol=true)\nplot(a.size())")
	m := s.Run(nil, ramp(1, hourMs, 1), nil, 0, env)
	if m.Err == nil || !strings.Contains(m.Err.Error(), "no market data source") {
		t.Fatalf("missing-source translation: %v", m.Err)
	}
}

func TestSecurityLowerTFMissingIntervals(t *testing.T) {
	quarters := ramp(16, hourMs/4, 100)
	feed := []market.Bar{quarters[0], quarters[2], quarters[3], quarters[8], quarters[11], quarters[12]}
	m := runEnv(t, `//@version=6
indicator('lower')
a = request.security_lower_tf('', '15', close)
plot(a.size())
plot(a.sum())
`, ramp(3, hourMs, 1), extEnv(map[string][]market.Bar{"BTCUSDT 15": feed}, nil))
	checkPlot(t, m, 0, 3, 0, 2)
	checkPlot(t, m, 1, 305, 0, 219)
	chart := []market.Bar{ramp(4, hourMs, 1)[0], ramp(4, hourMs, 1)[3]}
	m = runEnv(t, "//@version=6\nindicator('lower')\na = request.security_lower_tf('', '15', close)\nplot(a.size())", chart, extEnv(map[string][]market.Bar{"BTCUSDT 15": quarters}, nil))
	checkPlot(t, m, 0, 4, 4)
}

func TestSecurityLowerTFDynamicAndEqual(t *testing.T) {
	m := runEnv(t, `//@version=6
indicator('lower')
tf = input.timeframe('15')
chosen = timeframe.in_seconds(timeframe.period) < timeframe.in_seconds(tf) ? timeframe.period : tf
values() => [close > open ? volume : 0, close < open ? volume : 0]
[up, down] = request.security_lower_tf('', chosen, values())
a = request.security_lower_tf('', '', close)
plot(up.sum())
plot(down.sum())
plot(a.size())
plot(a.last())
`, ramp(3, hourMs/12, 1), Env{Ticker: "BTCUSDT", Period: "5", IntervalMs: hourMs / 12, LastClosed: true})
	checkPlot(t, m, 0, 1, 1, 1)
	checkPlot(t, m, 1, 0, 0, 0)
	checkPlot(t, m, 2, 1, 1, 1)
	checkPlot(t, m, 3, 1, 2, 3)
}

func TestSecurityLowerTFMissingData(t *testing.T) {
	s := lowerScript(t, "a = request.security_lower_tf('', '15', close)\nplot(a.size())")
	chart := ramp(3, hourMs, 1)
	offline := Env{Ticker: "BTCUSDT", Period: "60", IntervalMs: hourMs, LastClosed: true}
	if m := s.Run(nil, chart, nil, 0, offline); m.Err == nil || !strings.Contains(m.Err.Error(), "pinecheck") {
		t.Fatalf("offline did not report a missing real feed: %v", m.Err)
	}
	var feed []market.Bar
	var feedErr error = ErrSecurityPending
	env := offline
	env.Security = func(string, string) ([]market.Bar, error) { return feed, feedErr }
	m := s.Run(nil, chart, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	checkPlot(t, m, 0, 0, 0, 0)
	feedErr = nil
	m = s.Run(m, chart, nil, len(chart)-1, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	checkPlot(t, m, 0, 0, 0, 0)
	feed = ramp(12, hourMs/4, 100)
	m = s.Run(m, chart, nil, len(chart)-1, env)
	checkPlot(t, m, 0, 4, 4, 4)
	feedErr = errors.New("invalid market")
	if m = s.Run(nil, chart, nil, 0, env); m.Err == nil || !strings.Contains(m.Err.Error(), "invalid market") {
		t.Fatalf("failed feed: %v", m.Err)
	}
	ignored := lowerScript(t, "a = request.security_lower_tf('missing', '15', close, ignore_invalid_symbol=true)\nplot(a.size())")
	m = ignored.Run(nil, chart, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	checkPlot(t, m, 0, 0, 0, 0)
}

func TestSecurityLowerTFHigherTimeframe(t *testing.T) {
	env := Env{Ticker: "BTCUSDT", Period: "60", IntervalMs: hourMs, LastClosed: true}
	s := lowerScript(t, "a = request.security_lower_tf('', '240', close)\nplot(a.size())")
	if m := s.Run(nil, ramp(3, hourMs, 1), nil, 0, env); m.Err == nil || !strings.Contains(m.Err.Error(), "240") {
		t.Fatalf("higher timeframe accepted: %v", m.Err)
	}
	for _, args := range []string{"ignore_invalid_timeframe=true", "false, '', true"} {
		s = lowerScript(t, "a = request.security_lower_tf('', '240', close, "+args+")\nplot(na(a) ? 1 : 0)")
		m := s.Run(nil, ramp(3, hourMs, 1), nil, 0, env)
		if m.Err != nil {
			t.Fatal(m.Err)
		}
		checkPlot(t, m, 0, 1, 1, 1)
	}
	s = lowerScript(t, "[a, b] = request.security_lower_tf('', '240', [close, volume], ignore_invalid_timeframe=true)\nplot(na(a) and na(b) ? 1 : 0)")
	m := s.Run(nil, ramp(3, hourMs, 1), nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	checkPlot(t, m, 0, 1, 1, 1)
}

func TestSecurityLowerTFArrayHistoryAndGC(t *testing.T) {
	s := lowerScript(t, `a = request.security_lower_tf('', '15', close)
[b, c] = request.security_lower_tf('', '15', [close, volume])
var saved = a
previous = a[2]
tuplePrevious = b[2]
plot(bar_index >= 2 ? previous.sum() : 0)
plot(bar_index >= 2 ? tuplePrevious.last() : 0)
plot(saved.sum())
plot(c.size())
`)
	chart, feed := ramp(310, hourMs, 1), ramp(1240, hourMs/4, 100)
	env := extEnv(map[string][]market.Bar{"BTCUSDT 15": feed}, nil)
	m := s.Run(nil, chart, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	wantPlot(t, m, 0, map[int]float64{2: 406, 309: 5318})
	wantPlot(t, m, 1, map[int]float64{2: 103, 309: 1331})
	wantPlot(t, m, 2, map[int]float64{0: 406, 309: 406})
	if len(m.arrs.byID) > 20 {
		t.Fatalf("unreachable arrays retained: %d", len(m.arrs.byID))
	}
	feed[len(feed)-1].C += 5
	m = s.Run(m, chart, nil, len(chart)-1, env)
	compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
}

func TestSecurityLowerTFLiveParity(t *testing.T) {
	s := lowerScript(t, `a = request.security_lower_tf('', '15', ta.ema(close, 3))
plot(a.size())
plot(a.sum())
`)
	chart, all := ramp(4, hourMs, 1), ramp(16, hourMs/4, 100)
	feeds := map[string][]market.Bar{"BTCUSDT 15": slices.Clone(all[:9])}
	env := extEnv(feeds, nil)
	env.LastClosed = false
	m := s.Run(nil, chart[:3], nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	wantPlot(t, m, 0, map[int]float64{0: 4, 1: 4, 2: 0})
	for n := 10; n <= 16; n++ {
		feeds["BTCUSDT 15"] = slices.Clone(all[:n])
		for _, revision := range []float64{0, 7} {
			feeds["BTCUSDT 15"][n-1].C += revision
			count := 3
			if n > 12 {
				count = 4
			}
			m = s.Run(m, chart[:count], nil, count-1, env)
			compareMachines(t, m, s.Run(nil, chart[:count], nil, 0, env))
		}
	}
	env.LastClosed = true
	m = s.Run(m, chart, nil, 3, env)
	compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
	wantPlot(t, m, 0, map[int]float64{3: 4})
	feeds["BTCUSDT 15"][15].C += 50
	m = s.Run(m, chart, nil, 3, env)
	compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
}

func TestSecurityLowerTFRegistry(t *testing.T) {
	if !slices.Contains(Names(), "request.security_lower_tf(") || probeName("request", "security_lower_tf(") != compatYes {
		t.Fatal("lower timeframe request is absent from the registry or compatibility probe")
	}
}

// A tick of the newest intrabar runs the newest chart bar again, not the
// history; one an earlier chart bar holds runs it all.
func TestSecurityLowerTFTickKeepsHistory(t *testing.T) {
	s := lowerScript(t, "a = request.security_lower_tf('', '15', ta.ema(close, 3))\nplot(a.sum())")
	chart, feed := ramp(4, hourMs, 1), ramp(15, hourMs/4, 100)
	env := extEnv(map[string][]market.Bar{"BTCUSDT 15": feed}, nil)
	env.LastClosed = false
	m := s.Run(nil, chart, nil, 0, env)
	for range 3 {
		feed[14].C++
		m = s.Run(m, chart, nil, 3, env)
		compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
		if m.secFrom != 3 {
			t.Fatalf("a tick ran the script again from bar %d, want 3", m.secFrom)
		}
	}
	late := map[string][]market.Bar{"BTCUSDT 15": feed[:12]}
	env = extEnv(late, nil)
	env.LastClosed = false
	m = s.Run(nil, chart, nil, 0, env)
	feed[11].C += 50 // the chart's bar 2 holds it
	m = s.Run(m, chart, nil, 3, env)
	compareMachines(t, m, s.Run(nil, chart, nil, 0, env))
}
