package main

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

func renderPineTest(t *testing.T, sc *pine.Script, vm *pine.Machine, n int) *image.RGBA {
	t.Helper()
	if vm.Err != nil {
		t.Fatal(vm.Err)
	}
	s := &series{vm: vm, out: vm.Plots}
	tt := ui.NewTester(func(cx *ui.Context) {
		ui.Box(cx).Size(240, 120).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, ui.Hex("#000000"), 0)
			cv := canvas{p: p, r: r, from: 0, to: n - 1, px: 1, sp: 200 / float32(n-1),
				x: func(i int) float32 { return r.X + 20 + float32(i)*200/float32(n-1) },
				y: func(v float64) float32 { return r.Y + 110 - float32(v) }, mid: func(v float32) float32 { return v }}
			(&application{}).drawScript(cv, &indicator{}, &indKind{script: sc, pane: true}, s)
		})
	}, 240, 120)
	tt.Frame()
	return tt.Image()
}

func TestPineHlineInputColor(t *testing.T) {
	sc, err := pine.Compile(`indicator("Level")
col = input.color(color.red)
hline(50, color = color.new(col, 50), linestyle = hline.style_solid, linewidth = 3)`)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Warnings) != 0 {
		t.Fatalf("hline warnings: %v", sc.Warnings)
	}
	bars := []market.Bar{makeBar(0, 1, 1, 1, 1), makeBar(1, 1, 1, 1, 1)}
	for _, color := range []string{"#ff0000", "#0000ff"} {
		c := ui.Hex(color)
		vm := sc.Run(nil, bars, []float64{float64(pine.Pack(c.R, c.G, c.B, 255))}, 0, pine.Env{})
		img := renderPineTest(t, sc, vm, len(bars))
		c.R, c.B = c.R/2, c.B/2
		if got := img.RGBAAt(120, 60); !near8(got, c, 4) {
			t.Fatalf("input %s: hline pixel %v, want %v", color, got, c)
		}
	}
}

func TestPinePolylineRendering(t *testing.T) {
	sc, err := pine.Compile(`indicator("Triangle")
if barstate.islast
    points = array.from(chart.point.from_time(time[2], 20), chart.point.from_time(time[1], 80), chart.point.from_time(time, 20))
    polyline.new(points, curved = true, closed = true, xloc = xloc.bar_time, line_color = #ff0000, fill_color = #0000ff, line_width = 3)`)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Warnings) != 0 {
		t.Fatalf("polyline warnings: %v", sc.Warnings)
	}
	bars := []market.Bar{makeBar(0, 1, 1, 1, 1), makeBar(1, 1, 1, 1, 1), makeBar(2, 1, 1, 1, 1)}
	vm := sc.Run(nil, bars, nil, 0, pine.Env{})
	k := &indKind{script: sc, pane: true}
	if lo, hi := scriptRange(k, &series{vm: vm}, 0, 2, math.Inf(1), math.Inf(-1)); lo != 20 || hi != 80 {
		t.Fatalf("polyline pane range: %v..%v", lo, hi)
	}
	img := renderPineTest(t, sc, vm, len(bars))
	if fill, stroke := img.RGBAAt(120, 55), img.RGBAAt(120, 30); fill.B < 240 || stroke.R < 200 {
		t.Fatalf("polyline fill %v, stroke %v", fill, stroke)
	}
}

func runShippedScript(t *testing.T, key string, bars []market.Bar, inputs []float64) (*pine.Script, *pine.Machine) {
	t.Helper()
	k, ok := kindOf(key)
	if !ok || k.script == nil {
		t.Fatalf("shipped script %q not registered", key)
	}
	env := pine.Env{IntervalMs: 3_600_000, Period: "60", Tick: 0.01}
	m := k.script.Run(nil, bars, inputs, 0, env)
	if m.Err != nil {
		t.Fatalf("%s run error: %v", key, m.Err)
	}
	if len(k.script.Warnings) > 0 {
		t.Fatalf("%s warnings: %v", key, k.script.Warnings)
	}
	return k.script, m
}

func assertIncrementalObjectsMatch(t *testing.T, key string, bars []market.Bar, inputs []float64) {
	t.Helper()
	k, _ := kindOf(key)
	s := k.script
	env := pine.Env{IntervalMs: 3_600_000, Period: "60", Tick: 0.01}
	full := s.Run(nil, bars, inputs, 0, env)
	if full.Err != nil {
		t.Fatalf("%s full run: %v", key, full.Err)
	}
	start := max(len(bars)-20, 1)
	var m *pine.Machine
	for n := start; n <= len(bars); n++ {
		partial := append([]market.Bar(nil), bars[:n]...)
		last := &partial[n-1]
		last.C = (last.O + last.C) / 2
		last.H = max(last.O, last.C)
		last.L = min(last.O, last.C)
		from := 0
		if m != nil {
			from = n - 2
		}
		m = s.Run(m, partial, inputs, from, env)
		m = s.Run(m, bars[:n], inputs, n-1, env)
	}
	if m.Err != nil {
		t.Fatalf("%s incremental run: %v", key, m.Err)
	}
	for j := range s.Plots {
		for i := range bars {
			a, b := m.Plots[j][i], full.Plots[j][i]
			if !(a == b || math.IsNaN(a) && math.IsNaN(b)) {
				t.Fatalf("%s plot %d bar %d: inc=%v full=%v", key, j, i, a, b)
			}
		}
	}
	if !slices.Equal(m.Lines(), full.Lines()) {
		t.Fatalf("%s incremental lines (%d) != full (%d)", key, len(m.Lines()), len(full.Lines()))
	}
	if !slices.Equal(m.Boxes(), full.Boxes()) {
		t.Fatalf("%s incremental boxes (%d) != full (%d)", key, len(m.Boxes()), len(full.Boxes()))
	}
	if !slices.Equal(m.Labels(), full.Labels()) {
		t.Fatalf("%s incremental labels (%d) != full (%d)", key, len(m.Labels()), len(full.Labels()))
	}
	if !slices.Equal(m.LineFills(), full.LineFills()) {
		t.Fatalf("%s incremental linefills (%d) != full (%d)", key, len(m.LineFills()), len(full.LineFills()))
	}
}

func makeBar(i int, o, h, l, c float64) market.Bar {
	return market.Bar{T: int64(i) * 3_600_000, O: o, H: h, L: l, C: c, V: 1000}
}

// TestSMCStructureFVGAndOrderBlocks verifies SMC detects BOS, CHoCH,
// Fair Value Gaps, and Order Blocks cleanly with no Chinese runtime text.
func TestSMCStructureFVGAndOrderBlocks(t *testing.T) {
	// Piecewise swinging series: up -> swing high -> pullback -> breakout (BOS)
	// -> swing low -> breakdown (CHoCH) -> bounce -> breakdown (BOS) -> rally breakout (CHoCH),
	// with wide impulsive moves creating both bullish and bearish FVGs and opposing OB candles.
	anchors := []struct {
		bar   int
		price float64
	}{
		{0, 100}, {10, 118}, {20, 106}, {32, 132}, // swing high 118 broken upward -> BOS
		{42, 116}, {50, 126}, {62, 102}, // swing low 116 broken downward -> CHoCH
		{72, 114}, {84, 90}, // swing low 102 broken downward -> BOS
		{94, 104}, {110, 128}, // swing high 114 broken upward -> CHoCH
	}
	n := anchors[len(anchors)-1].bar + 1
	bars := make([]market.Bar, n)
	for s := 0; s < len(anchors)-1; s++ {
		a, b := anchors[s], anchors[s+1]
		steps := b.bar - a.bar
		for j := 0; j <= steps; j++ {
			idx := a.bar + j
			p0 := a.price + (b.price-a.price)*float64(max(j-1, 0))/float64(steps)
			p1 := a.price + (b.price-a.price)*float64(j)/float64(steps)
			if j == 0 && idx > 0 {
				continue
			}
			// Inject an opposing candle right before major impulse legs so OB detection triggers.
			o, c := p0, p1
			if idx == 27 || idx == 102 {
				o, c = p1+1.5, p1-0.5 // bearish candle before bullish breakout
			} else if idx == 56 || idx == 78 {
				o, c = p1-1.5, p1+0.5 // bullish candle before bearish breakdown
			}
			hi, lo := max(o, c)+0.6, min(o, c)-0.6
			// Give turning-point anchor bars a distinct rejection wick so ta.pivothigh/pivotlow has a unique extreme.
			if idx == b.bar {
				if b.price > a.price {
					hi += 0.8
				} else {
					lo -= 0.8
				}
			}
			bars[idx] = makeBar(idx, o, hi, lo, c)
		}
	}
	// Inject explicit bullish FVG at bars 29-31 (low[31] > high[29]) and bearish FVG at bars 58-60 (high[60] < low[58]).
	bars[29] = makeBar(29, 118, 119.5, 117.5, 119)
	bars[30] = makeBar(30, 119.5, 126.5, 119.2, 126)
	bars[31] = makeBar(31, 126, 130, 124.5, 129.5)
	bars[58] = makeBar(58, 114, 114.5, 112.5, 113)
	bars[59] = makeBar(59, 112.5, 112.8, 105.5, 106)
	bars[60] = makeBar(60, 106, 107.5, 102.5, 103)

	_, m := runShippedScript(t, "smc", bars, nil)

	var bosCount, chochCount, fvgCount, obCount int
	for _, lb := range m.Labels() {
		if han(lb.Text) {
			t.Errorf("SMC label contains Han characters: %q", lb.Text)
		}
		switch lb.Text {
		case "BOS":
			bosCount++
		case "CHoCH":
			chochCount++
		}
	}
	for _, bx := range m.Boxes() {
		if han(bx.Text) {
			t.Errorf("SMC box contains Han characters: %q", bx.Text)
		}
		switch bx.Text {
		case "FVG":
			fvgCount++
		case "OB":
			obCount++
		}
	}
	if len(m.Lines()) == 0 || bosCount == 0 || chochCount == 0 {
		t.Fatalf("expected BOS & CHoCH structures; got lines=%d BOS=%d CHoCH=%d", len(m.Lines()), bosCount, chochCount)
	}
	if fvgCount < 2 {
		t.Fatalf("expected bullish & bearish FVG boxes; got %d", fvgCount)
	}
	if obCount < 2 {
		t.Fatalf("expected bullish & bearish OB boxes; got %d", obCount)
	}

	// Verify feature toggles suppress each layer independently.
	_, noStruct := runShippedScript(t, "smc", bars, []float64{5, 0, 1, 1})
	if len(noStruct.Lines()) != 0 || len(noStruct.Labels()) != 0 {
		t.Fatalf("showStructure=false still emitted lines=%d labels=%d", len(noStruct.Lines()), len(noStruct.Labels()))
	}
	_, noFVG := runShippedScript(t, "smc", bars, []float64{5, 1, 0, 1})
	for _, bx := range noFVG.Boxes() {
		if bx.Text == "FVG" {
			t.Fatalf("showFVG=false still emitted FVG box")
		}
	}
	_, noOB := runShippedScript(t, "smc", bars, []float64{5, 1, 1, 0})
	for _, bx := range noOB.Boxes() {
		if bx.Text == "OB" {
			t.Fatalf("showOB=false still emitted OB box")
		}
	}

	assertIncrementalObjectsMatch(t, "smc", bars, nil)
}

// TestCandlestickPatternsDetection verifies TA-Lib geometric detection of
// Engulfing, Hammer, Shooting Star, Doji, Morning Star, and Evening Star,
// and confirms labels never stack on the same bar.
func TestCandlestickPatternsDetection(t *testing.T) {
	bars := make([]market.Bar, 65)
	// Warmup bars with steady body=2.0 so avgBody ≈ 2.0.
	for i := range bars {
		o := 100.0 + float64(i%3)*0.5
		c := o + 2.0
		if i%2 == 1 {
			o, c = c, o
		}
		bars[i] = makeBar(i, o, max(o, c)+0.4, min(o, c)-0.4, c)
	}

	// Bar 18: Bullish Engulfing (bear bar 17 engulfed by strong bull bar 18)
	bars[17] = makeBar(17, 102.0, 102.3, 100.2, 100.5)
	bars[18] = makeBar(18, 100.2, 103.5, 100.0, 103.0)

	// Bar 24: Bearish Engulfing (bull bar 23 engulfed by strong bear bar 24)
	bars[23] = makeBar(23, 100.5, 102.3, 100.2, 102.0)
	bars[24] = makeBar(24, 102.3, 102.5, 99.2, 99.5)

	// Bar 30: Hammer after 3-bar decline
	bars[27] = makeBar(27, 104, 104.2, 101.8, 102)
	bars[28] = makeBar(28, 102, 102.2, 99.8, 100)
	bars[29] = makeBar(29, 100, 100.2, 97.8, 98)
	bars[30] = makeBar(30, 97.2, 98.3, 93.0, 98.2) // body=1.0, lowerWick=4.2, upperWick=0.1

	// Bar 36: Shooting Star after 3-bar advance
	bars[33] = makeBar(33, 98, 100.2, 97.8, 100)
	bars[34] = makeBar(34, 100, 102.2, 99.8, 102)
	bars[35] = makeBar(35, 102, 104.2, 101.8, 104)
	bars[36] = makeBar(36, 105.0, 109.5, 103.9, 104.0) // body=1.0, upperWick=4.5, lowerWick=0.1

	// Bars 42-44: Morning Star
	bars[42] = makeBar(42, 105.0, 105.3, 100.8, 101.0) // big bear body=4.0
	bars[43] = makeBar(43, 100.4, 101.1, 99.6, 100.1)  // small star body=0.3
	bars[44] = makeBar(44, 100.5, 104.8, 100.3, 104.5) // strong bull closing above 103.0 midpoint

	// Bars 50-52: Evening Star
	bars[50] = makeBar(50, 100.0, 104.2, 99.8, 104.0)  // big bull body=4.0
	bars[51] = makeBar(51, 104.4, 105.2, 103.8, 104.7) // small star body=0.3
	bars[52] = makeBar(52, 104.3, 104.5, 100.2, 100.5) // strong bear closing below 102.0 midpoint

	// Bar 58: Doji (body=0.1, range=3.4)
	bars[58] = makeBar(58, 101.0, 102.7, 99.3, 101.1)

	_, m := runShippedScript(t, "patterns", bars, nil)

	byBar := map[int]pine.Label{}
	for _, lb := range m.Labels() {
		if han(lb.Text) {
			t.Errorf("pattern label contains Han characters: %q", lb.Text)
		}
		if prev, dup := byBar[lb.X]; dup {
			t.Fatalf("stacked labels on bar %d: %q and %q", lb.X, prev.Text, lb.Text)
		}
		byBar[lb.X] = lb
	}

	want := []struct {
		bar  int
		text string
		yloc int
	}{
		{18, "Engulf", pine.LocBelowBar},
		{24, "Engulf", pine.LocAboveBar},
		{30, "Hammer", pine.LocBelowBar},
		{36, "Star", pine.LocAboveBar},
		{44, "M.Star", pine.LocBelowBar},
		{52, "E.Star", pine.LocAboveBar},
		{58, "Doji", pine.LocAboveBar},
	}
	for _, w := range want {
		lb, ok := byBar[w.bar]
		if !ok {
			t.Errorf("bar %d: missing expected pattern %q", w.bar, w.text)
			continue
		}
		if lb.Text != w.text || lb.YLoc != w.yloc {
			t.Errorf("bar %d: got (%q, yloc=%d), want (%q, yloc=%d)", w.bar, lb.Text, lb.YLoc, w.text, w.yloc)
		}
	}

	assertIncrementalObjectsMatch(t, "patterns", bars, nil)
}

// TestRSIDivergenceDetection constructs both Regular Bullish/Bearish and
// Hidden Bullish divergences and verifies line/label emission.
func TestRSIDivergenceDetection(t *testing.T) {
	// Piecewise close curve designed to produce:
	// 1. Regular Bullish Divergence: sharp drop to trough1 (low=70, very low RSI),
	//    bounce to 92, then slower grind to deeper trough2 (low=66, higher RSI!).
	// 2. Regular Bearish Divergence: sharp rally to peak1 (high=128, very high RSI),
	//    pullback to 108, then slower push to higher peak2 (high=133, lower RSI!).
	// 3. Hidden Bullish Divergence: pullback trough3 (low=106, higher price low than trough2
	//    or peak pullback) followed by higher low (110) with deeper fast RSI dip.
	waypoints := []struct {
		bar   int
		price float64
	}{
		{0, 100}, {16, 102}, // warmup
		{24, 70},  // trough 1: fast sharp drop -> very low RSI
		{34, 92},  // bounce
		{50, 66},  // trough 2: slower drop over 16 bars to LOWER price (66 < 70) -> HIGHER RSI => Regular Bullish Div!
		{60, 128}, // peak 1: fast sharp surge over 10 bars -> very high RSI
		{70, 108}, // pullback
		{88, 133}, // peak 2: slower rise over 18 bars to HIGHER price (133 > 128) -> LOWER RSI => Regular Bearish Div!
		{98, 114}, // pullback 1 (after peak 2)
		{108, 126},
		{114, 116}, // fast sharp drop to HIGHER price low (116 > 114) -> LOWER RSI => Hidden Bullish Div!
		{126, 130}, // right pivot confirmation
	}
	n := waypoints[len(waypoints)-1].bar + 1
	bars := make([]market.Bar, n)
	for s := 0; s < len(waypoints)-1; s++ {
		a, b := waypoints[s], waypoints[s+1]
		steps := b.bar - a.bar
		for j := 0; j <= steps; j++ {
			idx := a.bar + j
			if j == 0 && idx > 0 {
				continue
			}
			c := a.price + (b.price-a.price)*float64(j)/float64(steps)
			o := c
			if idx > 0 {
				o = bars[idx-1].C
			}
			bars[idx] = makeBar(idx, o, max(o, c)+0.4, min(o, c)-0.4, c)
		}
	}

	// Default inputs: showHidden = false -> should find Regular Bull & Regular Bear.
	_, m := runShippedScript(t, "rsi_div", bars, nil)
	var bullDiv, bearDiv int
	for _, lb := range m.Labels() {
		if han(lb.Text) {
			t.Errorf("RSI Div label contains Han characters: %q", lb.Text)
		}
		switch lb.Text {
		case "Bull":
			bullDiv++
		case "Bear":
			bearDiv++
		case "H.Bull", "H.Bear":
			t.Errorf("hidden divergence %q emitted when showHidden=false", lb.Text)
		}
	}
	if bullDiv == 0 || bearDiv == 0 {
		t.Fatalf("expected regular bull & bear divergences; got Bull=%d Bear=%d (lines=%d)", bullDiv, bearDiv, len(m.Lines()))
	}
	if len(m.Lines()) < bullDiv+bearDiv {
		t.Fatalf("expected divergence line for each label; lines=%d labels=%d", len(m.Lines()), len(m.Labels()))
	}

	// Enable showHidden = 1 -> verify hidden divergence is detected with dashed line.
	_, mh := runShippedScript(t, "rsi_div", bars, []float64{14, 5, 5, 1, 60})
	var hiddenCount, dashedCount int
	for _, lb := range mh.Labels() {
		if lb.Text == "H.Bull" || lb.Text == "H.Bear" {
			hiddenCount++
		}
	}
	for _, ln := range mh.Lines() {
		if ln.Style == pine.LineDashed {
			dashedCount++
		}
	}
	if hiddenCount == 0 || dashedCount == 0 {
		t.Fatalf("expected hidden divergence with dashed line; got hiddenLabels=%d dashedLines=%d", hiddenCount, dashedCount)
	}

	assertIncrementalObjectsMatch(t, "rsi_div", bars, []float64{14, 5, 5, 1, 60})
}

// TestLinearRegressionChannelAccuracy verifies OLS regression midline,
// ±Nσ channel width, Pearson R² badge on a linear trend, and constant-price safety.
func TestLinearRegressionChannelAccuracy(t *testing.T) {
	const n = 150
	bars := make([]market.Bar, n)
	for i := range bars {
		noise := 0.5
		if i%2 == 1 {
			noise = -0.5
		}
		c := 100.0 + 2.0*float64(i) + noise
		bars[i] = makeBar(i, c-0.2, c+0.5, c-0.5, c)
	}

	_, m := runShippedScript(t, "linreg", bars, nil) // close, length=100, mult=2.0, showLiveChannel=true
	last := n - 1
	mid := m.Plots[0][last]
	up := m.Plots[1][last]
	dn := m.Plots[2][last]
	wantMid := 100.0 + 2.0*float64(last) // 398.0
	if math.Abs(mid-wantMid) > 0.15 {
		t.Fatalf("last rolling mid = %.4f, want ≈ %.4f", mid, wantMid)
	}
	if math.Abs((up-mid)-1.0) > 0.05 || math.Abs((mid-dn)-1.0) > 0.05 {
		t.Fatalf("channel half-width: up-mid=%.4f mid-dn=%.4f, want ≈ 1.0", up-mid, mid-dn)
	}
	if len(m.Lines()) != 3 {
		t.Fatalf("expected 3 live channel lines, got %d", len(m.Lines()))
	}
	if len(m.LineFills()) != 1 {
		t.Fatalf("expected 1 live channel linefill, got %d", len(m.LineFills()))
	}
	if len(m.Labels()) != 1 {
		t.Fatalf("expected 1 R² label, got %d", len(m.Labels()))
	}
	lbl := m.Labels()[0].Text
	if !strings.HasPrefix(lbl, "R² = ") {
		t.Fatalf("unexpected R² label: %q", lbl)
	}
	r2Val, err := strconv.ParseFloat(strings.TrimPrefix(lbl, "R² = "), 64)
	if err != nil || r2Val < 0.99 || r2Val > 1.0 {
		t.Fatalf("expected R² near 1.0, got %q (parsed %v, err %v)", lbl, r2Val, err)
	}
	if ln := m.Lines()[0]; ln.X1 != 50 || ln.X2 != 149 {
		t.Fatalf("midline span [%d..%d], want [50..149]", ln.X1, ln.X2)
	}

	// Constant flat prices must not produce NaN.
	flat := make([]market.Bar, 120)
	for i := range flat {
		flat[i] = makeBar(i, 50, 50, 50, 50)
	}
	_, mf := runShippedScript(t, "linreg", flat, nil)
	if mf.Plots[0][119] != 50 || mf.Plots[1][119] != 50 || mf.Plots[2][119] != 50 {
		t.Fatalf("flat series plots = (%v, %v, %v), want (50, 50, 50)", mf.Plots[0][119], mf.Plots[1][119], mf.Plots[2][119])
	}

	assertIncrementalObjectsMatch(t, "linreg", bars, nil)
}

func pixelDiffCount(a, b *image.RGBA, r ui.Rect) int {
	x0 := max(int(r.X), a.Bounds().Min.X)
	y0 := max(int(r.Y), a.Bounds().Min.Y)
	x1 := min(int(r.X+r.W), a.Bounds().Max.X)
	y1 := min(int(r.Y+r.H), a.Bounds().Max.Y)
	diff := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diff++
			}
		}
	}
	return diff
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// TestAdvancedIndicatorsUI opens the Indicators catalog, searches and adds
// SMC, Patterns, LinReg, and RSI Div, checks chart/sub-pane rendering and
// English mode (zero Han characters), and optionally exports screenshots.
func TestAdvancedIndicatorsUI(t *testing.T) {
	// Baseline bare chart for pixel comparison.
	bare := readmeApp()
	ttBare := newTester(bare, true)
	bareImg := ttBare.Image()

	// 1. Add all 4 indicators through the real UI ("指标" dialog -> search -> Enter).
	a := readmeApp()
	tt := newTester(a, true)
	click(t, tt, "指标")
	if !a.indList {
		t.Fatal("指标 did not open indicator catalog")
	}
	if !tt.HasText("形态") {
		t.Fatal("Patterns category (形态) missing from indicator catalog")
	}
	for _, q := range []string{"SMC", "Patterns", "LinReg", "RSI Div"} {
		a.indQuery = q
		tt.Frame()
		click(t, tt, "添加 "+q)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	wantKeys := []string{"smc", "patterns", "linreg", "rsi_div"}
	if len(a.indicators) != len(wantKeys) {
		t.Fatalf("added %d indicators, want %d", len(a.indicators), len(wantKeys))
	}
	for i, wk := range wantKeys {
		if a.indicators[i].Kind != wk {
			t.Fatalf("indicator[%d] = %q, want %q", i, a.indicators[i].Kind, wk)
		}
	}

	// Verify main chart & RSI Div sub-pane both rendered real pixels.
	fullImg := tt.Image()
	mainRect := ui.Rect{X: chartLeft(a), Y: chartTop(a), W: a.plotW, H: a.plotH}
	if d := pixelDiffCount(bareImg, fullImg, mainRect); d < 500 {
		t.Fatalf("main chart changed by only %d pixels with SMC+Patterns+LinReg", d)
	}
	_, panes := a.layout(a.boxH - timeH)
	if len(panes) != 1 {
		t.Fatalf("expected 1 sub-pane for RSI Div, got %d", len(panes))
	}
	paneRect := ui.Rect{X: chartLeft(a), Y: chartTop(a) + panes[0].y, W: a.plotW, H: panes[0].h}
	if box := inkBox(fullImg, paneRect); box[0] < 100 || box[1] < 20 {
		t.Fatalf("RSI Div sub-pane ink box too small: %v", box)
	}

	// 2. Dark mode: SMC + RSI Div (wider span so RSI divergence lines & SMC structures both show).
	aDark := readmeApp("smc", "rsi_div")
	aDark.view.spacing = 6
	ttDark := newTester(aDark, true)
	ttDark.Frame()
	ttDark.Frame()

	// 3. Light mode + English: LinReg + Patterns, assert ZERO Han characters anywhere.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aLight := readmeApp("linreg", "patterns")
	aLight.view.spacing = 10
	ttLight := newTester(aLight, false)
	ttLight.Frame()
	ttLight.Frame()
	for _, s := range ttLight.Texts() {
		if han(s) {
			t.Errorf("English mode rendered Chinese text: %q", s)
		}
	}
	lightImg := ttLight.Image()

	// Open Indicators catalog in English and verify Patterns category & all 4 names appear with zero Han.
	click(t, ttLight, "Indicators")
	ttLight.Frame()
	ttLight.Frame()
	for _, s := range ttLight.Texts() {
		if han(s) {
			t.Errorf("English indicators catalog rendered Chinese text: %q", s)
		}
	}
	if !ttLight.HasText("Patterns") || !ttLight.HasText("Smart Money Concepts") {
		t.Errorf("English indicators catalog missing Patterns / Smart Money Concepts")
	}
	catalogImg := ttLight.Image()
	ttLight.Key(0, ui.KeyEscape)
	ttLight.Frame()
	ttLight.Frame()

	if dir := os.Getenv("OPENBAR_ADV_SHOTS"); dir != "" {
		savePNG(t, filepath.Join(dir, "smc-rsidiv-dark.png"), ttDark.Image())
		savePNG(t, filepath.Join(dir, "linreg-patterns-light-en.png"), lightImg)
		savePNG(t, filepath.Join(dir, "indicators-catalog-en.png"), catalogImg)
	}
}
