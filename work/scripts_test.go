package main

import (
	"math"
	"testing"

	"candle/market"
	"candle/pine"
)

// The Pine interpreter works out the indicators OpenBar has in Go, which
// match TradingView's, to the same values: its history, its moving
// averages seeded as TradingView's, its state kept by bar.
func TestPineMatchesTheBuiltIns(t *testing.T) {
	bars := fakeBars(600, 3_600_000)
	for _, c := range []struct {
		kind   string
		params []float64
		src    string
	}{
		{"ma", []float64{20}, `indicator("x", overlay = true)
plot(ta.sma(close, 20))`},
		{"ema", []float64{12}, `indicator("x", overlay = true)
plot(ta.ema(close, 12))`},
		{"boll", []float64{20, 2}, `indicator("x", overlay = true)
[m, u, l] = ta.bb(close, 20, 2)
plot(m)
plot(u)
plot(l)`},
		{"macd", []float64{12, 26, 9}, `indicator("x")
[d, s, h] = ta.macd(close, 12, 26, 9)
plot(d)
plot(s)
plot(h)`},
		{"rsi", []float64{14}, `indicator("x")
plot(ta.rsi(close, 14))`},
		{"kdj", []float64{9, 3, 3}, `indicator("x")
// TradingView's KDJ script, as OpenBar's Go has it
ilong = 9
isig = 3
bcwsma(s, l, m) =>
    _bcwsma = float(na)
    _s = s
    _l = l
    _m = m
    _bcwsma := (_m * _s + (_l - _m) * nz(_bcwsma[1])) / _l
    _bcwsma
c = close
h = ta.highest(high, ilong)
l = ta.lowest(low, ilong)
RSV = 100 * ((c - l) / (h - l))
pK = bcwsma(RSV, isig, 1)
pD = bcwsma(pK, isig, 1)
pJ = 3 * pK - 2 * pD
plot(pK)
plot(pD)
plot(pJ)`},
		{"vol", []float64{20}, `indicator("x")
plot(volume)
plot(ta.sma(volume, 20))`},
		{"amo", []float64{20}, `indicator("x")
plot(volume * hlc3)
plot(ta.sma(volume * hlc3, 20))`},
	} {
		k, _ := kindOf(c.kind)
		want := make([][]float64, len(k.plots)+k.state)
		for j := range want {
			want[j] = make([]float64, len(bars))
		}
		k.calc(bars, source(bars, ""), c.params, want, 0)
		s, err := pine.Compile(c.src)
		if err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		m := s.Run(nil, bars, nil, 0, pine.Env{})
		if m.Err != nil {
			t.Fatalf("%s: %v", c.kind, m.Err)
		}
		for j := range k.plots {
			for i := range bars {
				g, w := m.Plots[j][i], want[j][i]
				if math.IsNaN(g) && math.IsNaN(w) {
					continue
				}
				if math.IsNaN(g) != math.IsNaN(w) || math.Abs(g-w) > 1e-9*math.Max(1, math.Abs(w)) {
					// KDJ's Go starts K and D from the first full period: let Pine's start from 0 settle.
					if c.kind == "kdj" && i < 60 {
						continue
					}
					t.Fatalf("%s plot %d bar %d: Pine %v, Go %v", c.kind, j, i, g, w)
				}
			}
		}
	}
}

// What a script draws reaches the chart's kinds: its inputs as parameters
// of the right kinds, its plots, whether it goes over the candles.
func TestScriptKinds(t *testing.T) {
	kc, _ := kindOf("kc")
	if kc.pane || kc.script == nil || kc.category != "通道" || len(kc.plots) != 3 {
		t.Fatalf("KC %+v", kc)
	}
	var kinds []int
	for _, p := range kc.params {
		kinds = append(kinds, p.kind)
	}
	if want := []int{paramNumber, paramNumber, paramChoice, paramBool, paramChoice, paramNumber}; !equalInts(kinds, want) {
		t.Fatalf("KC's parameters are %v, want %v", kinds, want)
	}
	st, _ := kindOf("supertrend")
	if !st.plots[2].hidden || st.plots[0].hidden {
		t.Fatalf("SuperTrend's plots %+v", st.plots)
	}
	obv, _ := kindOf("obv")
	if !obv.pane || obv.decimals != -2 {
		t.Fatalf("OBV %+v", obv)
	}
	for _, sh := range shippedScripts {
		if k, ok := kindOf(sh.file); !ok || k.short == "" || k.category == "" {
			t.Errorf("%s: %+v", sh.file, k)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// VStop trails factor ATRs off the extreme close of the trend and turns when
// a close crosses it, as TradingView's Volatility Stop does: worked out bar by
// bar here, the uptrend's stop in the first plot, the downtrend's in the
// second.
func TestVolatilityStop(t *testing.T) {
	bars := fakeBars(600, 3_600_000)
	_, m := runShippedScript(t, "vstop", bars, nil)
	const n, factor = 20, 2.0
	na := math.NaN()
	hi, lo, up, stop, atr, sum := bars[0].C, bars[0].C, true, na, na, 0.0
	flips := 0
	for i, b := range bars {
		tr, trOrNa := b.H-b.L, na
		if i > 0 {
			p := bars[i-1].C
			tr = math.Max(b.H-b.L, math.Max(math.Abs(b.H-p), math.Abs(b.L-p)))
			trOrNa = tr
		}
		switch {
		case i < n-1:
			sum += tr
		case i == n-1:
			atr = (sum + tr) / n
		default:
			atr = (atr*(n-1) + tr) / n
		}
		atrM := atr * factor
		if math.IsNaN(atrM) {
			atrM = trOrNa
		}
		hi, lo = math.Max(hi, b.C), math.Min(lo, b.C)
		next := math.Max(stop, hi-atrM)
		if !up {
			next = math.Min(stop, lo+atrM)
		}
		if math.IsNaN(stop) || math.IsNaN(atrM) {
			next = na
		}
		if stop = next; math.IsNaN(stop) {
			stop = b.C
		}
		wasUp := up
		if up = b.C-stop >= 0; up != wasUp {
			flips++
			hi, lo = b.C, b.C
			if stop = lo + atrM; up {
				stop = hi - atrM
			}
		}
		upStop, downStop := na, stop
		if up {
			upStop, downStop = stop, na
		}
		for j, want := range []float64{upStop, downStop} {
			if got := m.Plots[j][i]; !(math.IsNaN(got) && math.IsNaN(want)) && math.Abs(got-want) > 1e-9 {
				t.Fatalf("bar %d plot %d: %v, want %v", i, j, got, want)
			}
		}
	}
	if flips < 4 {
		t.Fatalf("the trend turned %d times over %d bars", flips, len(bars))
	}
}

// Vegas Tunnel: EMA12 filter, EMA144/169 short-term tunnel, EMA576/676
// long-term tunnel, all seeded as TradingView seeds ta.ema.
func TestVegasTunnel(t *testing.T) {
	bars := fakeBars(800, 3_600_000)
	k, ok := kindOf("vegas")
	if !ok || k.script == nil {
		t.Fatal("vegas not registered")
	}
	if k.pane || k.category != "通道" || len(k.plots) != 5 || len(k.params) != 9 {
		t.Fatalf("Vegas %+v", k)
	}
	_, m := runShippedScript(t, "vegas", bars, nil)
	for j, n := range []int{12, 144, 169, 576, 676} {
		want := emaOf(bars, n)
		for i := range bars {
			got := m.Plots[j][i]
			if math.IsNaN(got) != math.IsNaN(want[i]) || (!math.IsNaN(got) && math.Abs(got-want[i]) > 1e-6) {
				t.Fatalf("vegas bar %d plot %d (EMA%d): %v, want %v", i, j, n, got, want[i])
			}
		}
	}
	// The filter line takes the chart's text color: white is lost on a light chart.
	dark := pine.Pack(19, 23, 34, 255)
	light := k.script.Run(nil, bars, nil, 0, pine.Env{IntervalMs: 3_600_000, Period: "60", Tick: 0.01, ChartFG: dark})
	if c := uint32(light.PlotColors[0][len(bars)-1]); c>>8 != uint32(dark)>>8 {
		t.Errorf("the filter line is %08x on a light chart, want the text's %08x", c, uint32(dark))
	}
	inputs := []float64{12, 144, 169, 576, 676, 0, 0, 0x089981, 0xF23645}
	_, off := runShippedScript(t, "vegas", bars, inputs)
	for _, j := range []int{0, 3, 4} {
		if !math.IsNaN(off.Plots[j][len(bars)-1]) {
			t.Errorf("vegas plot %d drawn with its display switched off", j)
		}
	}
	for _, j := range []int{1, 2} {
		if math.IsNaN(off.Plots[j][len(bars)-1]) {
			t.Errorf("vegas plot %d missing with its display switched off", j)
		}
	}
}

func emaOf(bars []market.Bar, n int) []float64 {
	out := make([]float64, len(bars))
	al := 2 / float64(n+1)
	for i := range bars {
		if i < n-1 {
			out[i] = math.NaN()
			continue
		}
		if i == n-1 {
			s := 0.0
			for j := 0; j < n; j++ {
				s += bars[j].C
			}
			out[i] = s / float64(n)
			continue
		}
		out[i] = al*bars[i].C + (1-al)*out[i-1]
	}
	return out
}
