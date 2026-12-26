package main

import (
	"image"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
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
	kind := scriptKind("test", sc, "", "")
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(240), mygostyle.Height(120)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, mygostyle.Hex("#000000"), 0)
			cv := canvas{p: p, r: r, from: 0, to: n - 1, px: 1, sp: 200 / float32(n-1),
				x: func(i int) float32 { return r.X + 20 + float32(i)*200/float32(n-1) },
				y: func(v float64) float32 { return r.Y + 110 - float32(v) }, mid: func(v float32) float32 { return v }}
			(&application{}).drawScript(cv, &indicator{}, &kind, s)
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
		c := mygostyle.Hex(color)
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

// Pine v6 RSI source as reproduced at https://forexr.com/pine-scripts/relative-strength-index-deepentropy.
const tradingViewRSI = `//@version=6
indicator(title="Relative Strength Index", shorttitle="RSI", format=format.price, precision=2, timeframe="", timeframe_gaps=true)

rsiLengthInput = input.int(14, minval=1, title="RSI Length", group="RSI Settings")
rsiSourceInput = input.source(close, "Source", group="RSI Settings")
calculateDivergence = input.bool(false, title="Calculate Divergence", group="RSI Settings", display = display.data_window, tooltip = "Calculating divergences is needed in order for divergence alerts to fire.")

change = ta.change(rsiSourceInput)
up = ta.rma(math.max(change, 0), rsiLengthInput)
down = ta.rma(-math.min(change, 0), rsiLengthInput)
rsi = down == 0 ? 100 : up == 0 ? 0 : 100 - (100 / (1 + up / down))

rsiPlot = plot(rsi, "RSI", color=#7E57C2)
rsiUpperBand = hline(70, "RSI Upper Band", color=#787B86)
midline = hline(50, "RSI Middle Band", color=color.new(#787B86, 50))
rsiLowerBand = hline(30, "RSI Lower Band", color=#787B86)
fill(rsiUpperBand, rsiLowerBand, color=color.rgb(126, 87, 194, 90), title="RSI Background Fill")
midLinePlot = plot(50, color = na, editable = false, display = display.none)
fill(rsiPlot, midLinePlot, 100, 70, top_color = color.new(color.green, 0), bottom_color = color.new(color.green, 100),  title = "Overbought Gradient Fill")
fill(rsiPlot, midLinePlot, 30,  0,  top_color = color.new(color.red, 100), bottom_color = color.new(color.red, 0),      title = "Oversold Gradient Fill")

// Smoothing MA inputs
GRP = "Smoothing"
TT_BB = "Only applies when 'SMA + Bollinger Bands' is selected. Determines the distance between the SMA and the bands."
maTypeInput = input.string("SMA", "Type", options = ["None", "SMA", "SMA + Bollinger Bands", "EMA", "SMMA (RMA)", "WMA", "VWMA"], group = GRP, display = display.data_window)
var isBB = maTypeInput == "SMA + Bollinger Bands"
maLengthInput = input.int(14, "Length", group = GRP, display = display.data_window, active = maTypeInput != "None")
bbMultInput = input.float(2.0, "BB StdDev", minval = 0.001, maxval = 50, step = 0.5, tooltip = TT_BB, group = GRP, display = display.data_window, active = isBB)
var enableMA = maTypeInput != "None"

// Smoothing MA Calculation
ma(source, length, MAtype) =>
    switch MAtype
        "SMA"                   => ta.sma(source, length)
        "SMA + Bollinger Bands" => ta.sma(source, length)
        "EMA"                   => ta.ema(source, length)
        "SMMA (RMA)"            => ta.rma(source, length)
        "WMA"                   => ta.wma(source, length)
        "VWMA"                  => ta.vwma(source, length)

// Smoothing MA plots
smoothingMA = enableMA ? ma(rsi, maLengthInput, maTypeInput) : na
smoothingStDev = isBB ? ta.stdev(rsi, maLengthInput) * bbMultInput : na
plot(smoothingMA, "RSI-based MA", color=color.yellow, display = enableMA ? display.all : display.none, editable = enableMA)
bbUpperBand = plot(smoothingMA + smoothingStDev, title = "Upper Bollinger Band", color=color.green, display = isBB ? display.all : display.none, editable = isBB)
bbLowerBand = plot(smoothingMA - smoothingStDev, title = "Lower Bollinger Band", color=color.green, display = isBB ? display.all : display.none, editable = isBB)
fill(bbUpperBand, bbLowerBand, color= isBB ? color.new(color.green, 90) : na, title="Bollinger Bands Background Fill", display = isBB ? display.all : display.none, editable = isBB)

// Divergence
lookbackRight = 5
lookbackLeft = 5
rangeUpper = 60
rangeLower = 5
bearColor = color.red
bullColor = color.green
textColor = color.white
noneColor = color.new(color.white, 100)

_inRange(bool cond) =>
    bars = ta.barssince(cond)
    rangeLower <= bars and bars <= rangeUpper

plFound = false
phFound = false
bullCond = false
bearCond = false
rsiLBR = rsi[lookbackRight]

if calculateDivergence
    //------------------------------------------------------------------------------
    // Regular Bullish
    // rsi: Higher Low
    plFound := not na(ta.pivotlow(rsi, lookbackLeft, lookbackRight))
    rsiHL = rsiLBR > ta.valuewhen(plFound, rsiLBR, 1) and _inRange(plFound[1])
    // Price: Lower Low
    lowLBR = low[lookbackRight]
    priceLL = lowLBR < ta.valuewhen(plFound, lowLBR, 1)
    bullCond := priceLL and rsiHL and plFound

    //------------------------------------------------------------------------------
    // Regular Bearish
    // rsi: Lower High
    phFound := not na(ta.pivothigh(rsi, lookbackLeft, lookbackRight))
    rsiLH = rsiLBR < ta.valuewhen(phFound, rsiLBR, 1) and _inRange(phFound[1])
    // Price: Higher High
    highLBR = high[lookbackRight]
    priceHH = highLBR > ta.valuewhen(phFound, highLBR, 1)
    bearCond := priceHH and rsiLH and phFound

plot(
     plFound   ? rsiLBR : na,
     offset    = -lookbackRight,
     title     = "Regular Bullish",
     linewidth = 2,
     color     = (bullCond ? bullColor : noneColor),
     display   = display.pane,
     editable  = calculateDivergence)

plotshape(
     bullCond  ? rsiLBR : na,
     offset    = -lookbackRight,
     title     = "Regular Bullish Label",
     text      = " Bull ",
     style     = shape.labelup,
     location  = location.absolute,
     color     = bullColor,
     textcolor = textColor,
     display   = display.pane,
     editable  = calculateDivergence)

plot(
     phFound   ? rsiLBR : na,
     offset    = -lookbackRight,
     title     = "Regular Bearish",
     linewidth = 2,
     color     = (bearCond ? bearColor : noneColor),
     display   = display.pane,
     editable  = calculateDivergence)

plotshape(
     bearCond  ? rsiLBR : na,
     offset    = -lookbackRight,
     title     = "Regular Bearish Label",
     text      = " Bear ",
     style     = shape.labeldown,
     location  = location.absolute,
     color     = bearColor,
     textcolor = textColor,
     display   = display.pane,
     editable  = calculateDivergence)

alertcondition(bullCond, title='Regular Bullish Divergence', message="Found a new Regular Bullish Divergence, ` + "`Pivot Lookback Right`" + ` number of bars to the left of the current bar.")
alertcondition(bearCond, title='Regular Bearish Divergence', message='Found a new Regular Bearish Divergence, ` + "`Pivot Lookback Right`" + ` number of bars to the left of the current bar.')`

func TestPineTradingViewRSIFill(t *testing.T) {
	sc, err := pine.Compile(tradingViewRSI)
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Warnings) != 0 {
		t.Fatal(sc.Warnings)
	}
	without := strings.Split(tradingViewRSI, "\n")
	without = slices.DeleteFunc(without, func(line string) bool { return strings.HasPrefix(line, "fill(rsiPlot,") })
	base, err := pine.Compile(strings.Join(without, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"neutral", "overbought", "oversold"} {
		t.Run(state, func(t *testing.T) {
			bars := make([]market.Bar, 42)
			for i := range bars {
				close := float64(100 + i%2)
				if state == "overbought" {
					close = float64(100 + i)
				} else if state == "oversold" {
					close = float64(100 - i)
				}
				bars[i] = makeBar(i, close, close, close, close)
			}
			img := renderPineTest(t, sc, sc.Run(nil, bars, nil, 0, pine.Env{}), len(bars))
			bare := renderPineTest(t, base, base.Run(nil, bars, nil, 0, pine.Env{}), len(bars))
			if diff := pixelDiffCount(bare, img, ui.Rect{X: 95, Y: 42, W: 120, H: 36}); diff != 0 {
				t.Errorf("RSI gradient colored %d pixels between 30 and 70", diff)
			}
			switch state {
			case "neutral":
				if diff := pixelDiffCount(bare, img, ui.Rect{X: 95, Y: 0, W: 120, H: 120}); diff != 0 {
					t.Errorf("neutral RSI changed %d pixels", diff)
				}
			case "overbought":
				if strong, weak := img.RGBAAt(170, 15), img.RGBAAt(170, 36); strong.G < 100 || weak.G == 0 || strong.G <= 3*weak.G {
					t.Errorf("overbought gradient: strong %v, weak %v", strong, weak)
				}
			case "oversold":
				if strong, weak := img.RGBAAt(170, 104), img.RGBAAt(170, 83); strong.R < 100 || weak.R == 0 || strong.R <= 3*weak.R {
					t.Errorf("oversold gradient: strong %v, weak %v", strong, weak)
				}
			}
		})
	}
}

func TestPineFillSignaturesAndClipping(t *testing.T) {
	for _, tc := range []struct {
		name, plots, fill string
		on, off           [][2]int
	}{
		{"clipped crossing plots", "a = plot(open, display=display.none)\nb = plot(close, display=display.none)",
			"fill(a, b, 90, 70, #ff0000, #ff0000)", [][2]int{{35, 35}, {200, 35}}, [][2]int{{90, 35}, {120, 35}, {35, 50}, {35, 15}}},
		{"implicit bounds", "a = plot(open, display=display.none)\nb = plot(close, display=display.none)",
			"fill(plot1=a, plot2=b, top_color=#ff0000, bottom_color=#ff0000)", [][2]int{{35, 35}, {200, 35}}, [][2]int{{120, 45}}},
		{"bounded levels", "a = hline(80, color=na)\nb = hline(20, color=na)",
			"fill(hline1=a, hline2=b, top_value=90, bottom_value=60, top_color=#ff0000, bottom_color=#ff000000)", [][2]int{{120, 33}, {120, 45}}, [][2]int{{120, 55}, {120, 23}}},
		{"hidden gradient", "a = hline(80, color=na)\nb = hline(20, color=na)",
			"fill(a, b, 90, 60, #ff0000, #ff0000, 'Band', display.none)", nil, [][2]int{{120, 35}}},
		{"hidden solid", "a = hline(80, color=na)\nb = hline(20, color=na)",
			"fill(a, b, #ff0000, 'Band', true, 10, false, display.none)", nil, [][2]int{{120, 60}}},
		{"hidden named solid", "a = hline(80, color=na)\nb = hline(20, color=na)",
			"fill(a, b, #ff0000, display=display.none)", nil, [][2]int{{120, 60}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := pine.Compile("//@version=6\nindicator('Fill')\n" + tc.plots + "\n" + tc.fill)
			if err != nil {
				t.Fatal(err)
			}
			bars := []market.Bar{makeBar(0, 100, 100, 20, 20), makeBar(1, 20, 100, 20, 100)}
			img := renderPineTest(t, sc, sc.Run(nil, bars, nil, 0, pine.Env{}), len(bars))
			for _, p := range tc.on {
				if c := img.RGBAAt(p[0], p[1]); c.R < 20 || c.G != 0 || c.B != 0 {
					t.Errorf("pixel %v = %v, want red fill", p, c)
				}
			}
			for _, p := range tc.off {
				if c := img.RGBAAt(p[0], p[1]); c.R != 0 || c.G != 0 || c.B != 0 {
					t.Errorf("pixel %v = %v, want no fill", p, c)
				}
			}
		})
	}
}

func TestPineGradientLatestBar(t *testing.T) {
	sc, err := pine.Compile(`indicator("Live band")
a = hline(80, color=na)
b = hline(20, color=na)
fill(a, b, close + 20, close, #ff0000, #ff000000)`)
	if err != nil {
		t.Fatal(err)
	}
	bars := []market.Bar{makeBar(0, 20, 20, 20, 20), makeBar(1, 60, 60, 60, 60)}
	vm := sc.Run(nil, bars, nil, 0, pine.Env{})
	before := renderPineTest(t, sc, vm, len(bars))
	bars[1].C = 25
	vm = sc.Run(vm, bars, nil, 1, pine.Env{})
	after := renderPineTest(t, sc, vm, len(bars))
	if before.RGBAAt(120, 35).R < 100 || after.RGBAAt(120, 35).R != 0 || after.RGBAAt(120, 70).R < 100 {
		t.Fatalf("live band did not move: old %v, new %v, new interior %v", before.RGBAAt(120, 35), after.RGBAAt(120, 35), after.RGBAAt(120, 70))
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
	// The bearish gap is still open at the end; the bullish one was there till
	// price fell back through it.
	_, early := runShippedScript(t, "smc", bars[:36], nil)
	bullGap := func(m *pine.Machine) bool {
		return slices.ContainsFunc(m.Boxes(), func(b pine.Box) bool { return b.Text == "FVG" && b.Left == 29 })
	}
	if !bullGap(early) || bullGap(m) || fvgCount == 0 {
		t.Fatalf("bullish gap open early %v, at the end %v; %d gaps at the end", bullGap(early), bullGap(m), fvgCount)
	}
	if obCount < 2 {
		t.Fatalf("expected bullish & bearish OB boxes; got %d", obCount)
	}

	// Verify feature toggles suppress each layer independently.
	k, _ := kindOf("smc")
	off := make([]float64, len(k.params)) // the groups added since, off; numbers and colors as they are
	for j, pd := range k.params {
		if off[j] = pd.def; pd.kind == paramBool {
			off[j] = 0
		}
	}
	_, noStruct := runShippedScript(t, "smc", bars, append([]float64{5, 0, 1, 1}, off[4:]...))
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

// What SMC marked once a bar closed stays as the bars after it come, and the
// bar still forming marks nothing: only a zone narrows, fades or goes.
func TestSMCMarksDoNotRepaint(t *testing.T) {
	k, _ := kindOf("smc")
	bars := readmeBars(500, 900_000)
	env := pine.Env{IntervalMs: 900_000, Period: "15", Tick: 0.01}
	type mark struct {
		text string
		bar  int
		y    float64
	}
	marks := func(n int, closed bool) map[mark]bool {
		env.LastClosed = closed
		m := k.script.Run(nil, bars[:n], nil, 0, env)
		if m.Err != nil {
			t.Fatal(m.Err)
		}
		out := map[mark]bool{}
		for _, l := range m.Labels() {
			if l.Text != "PDH" && l.Text != "PDL" { // the newest day's, moved on every day
				out[mark{l.Text, l.X, l.Y}] = true
			}
		}
		return out
	}
	kinds := map[string]bool{}
	was := marks(200, true)
	for n := 201; n <= len(bars); n++ {
		if forming := marks(n, false); !maps.Equal(forming, was) {
			t.Fatalf("bar %d still forming changed the marks:\n%v\n%v", n-1, was, forming)
		}
		now := marks(n, true)
		for m := range was {
			if !now[m] {
				t.Fatalf("bar %d took %v away", n-1, m)
			}
			kinds[m.text] = true
		}
		was = now
	}
	for _, want := range []string{"BOS", "CHoCH", "Sweep"} {
		if !kinds[want] {
			t.Errorf("no %s among %v: the bars prove nothing about it", want, kinds)
		}
	}
}

// Settings saved with the six inputs SMC had keep them, the inputs since at
// their defaults.
func TestSMCKeepsSavedInputs(t *testing.T) {
	ind := indicator{Kind: "smc", Params: []float64{9, 1, 0, 1, 0x112233ff, 0x445566ff}}
	if !ind.fix() {
		t.Fatal("the saved indicator was dropped")
	}
	k, _ := kindOf("smc")
	names := []string{"摆动周期", "显示 BOS / CHoCH", "显示公允价值缺口 (FVG)", "显示订单块 (OB)", "看涨颜色", "看跌颜色"}
	for j, want := range []float64{9, 1, 0, 1, 0x112233ff, 0x445566ff} {
		if k.params[j].name != names[j] || ind.Params[j] != want {
			t.Errorf("input %d is %s = %v, want %s = %v", j, k.params[j].name, ind.Params[j], names[j], want)
		}
	}
	for j := len(names); j < len(k.params); j++ {
		if ind.Params[j] != k.params[j].def {
			t.Errorf("input %s = %v, want its default %v", k.params[j].name, ind.Params[j], k.params[j].def)
		}
	}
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
		if err := tt.Focus(lang.T("搜索指标")); err != nil {
			t.Fatal(err)
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(q)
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

// VStop is found in the catalog by its name and draws over the candles.
func TestVStopFromCatalog(t *testing.T) {
	bare := newTester(readmeApp(), true).Image()
	a := readmeApp()
	tt := newTester(a, true)
	click(t, tt, "指标")
	if err := tt.Focus(lang.T("搜索指标")); err != nil {
		t.Fatal(err)
	}
	tt.Type("VStop")
	click(t, tt, "添加 VStop")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if len(a.indicators) != 1 || a.indicators[0].Kind != "vstop" {
		t.Fatalf("added %+v", a.indicators)
	}
	main := ui.Rect{X: chartLeft(a), Y: chartTop(a), W: a.plotW, H: a.plotH}
	if d := pixelDiffCount(bare, tt.Image(), main); d < 300 {
		t.Fatalf("VStop changed the chart by %d pixels", d)
	}
	shot(t, tt, "vstop")
}
