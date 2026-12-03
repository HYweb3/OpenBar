package main

import (
	"image"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestHeikinAshiBars(t *testing.T) {
	if got := heikinAshiBars(nil); got != nil {
		t.Fatalf("empty input: got %v, want nil", got)
	}
	raw := []market.Bar{
		{T: 1000, O: 100, H: 110, L: 95, C: 105, V: 50},
		{T: 2000, O: 105, H: 120, L: 104, C: 115, V: 80},
		{T: 3000, O: 115, H: 116, L: 90, C: 95, V: 120},
	}
	ha := heikinAshiBars(raw)
	if len(ha) != len(raw) {
		t.Fatalf("len %d, want %d", len(ha), len(raw))
	}

	// Bar 0: C=(100+110+95+105)/4=102.5, O=(100+105)/2=102.5, H=max(110,102.5,102.5)=110, L=min(95,102.5,102.5)=95
	// Bar 1: C=(105+120+104+115)/4=111, O=(102.5+102.5)/2=102.5, H=120, L=min(104,102.5,111)=102.5
	// Bar 2: C=(115+116+90+95)/4=104, O=(102.5+111)/2=106.75, H=116, L=90
	want := []market.Bar{
		{T: 1000, O: 102.5, H: 110, L: 95, C: 102.5, V: 50},
		{T: 2000, O: 102.5, H: 120, L: 102.5, C: 111, V: 80},
		{T: 3000, O: 106.75, H: 116, L: 90, C: 104, V: 120},
	}
	for i := range want {
		g, w := ha[i], want[i]
		if g.T != w.T || g.V != w.V ||
			math.Abs(g.O-w.O) > 1e-9 || math.Abs(g.H-w.H) > 1e-9 ||
			math.Abs(g.L-w.L) > 1e-9 || math.Abs(g.C-w.C) > 1e-9 {
			t.Errorf("bar %d: got %+v, want %+v", i, g, w)
		}
	}
}

func TestRenkoBars(t *testing.T) {
	if bricks, sz := renkoBars(nil, 0); bricks != nil || sz != 0 {
		t.Fatalf("empty input: got %v, %v", bricks, sz)
	}

	// Fixed box size = 10: verify continuation, 2-box reversal invariant, and multi-brick jumps.
	bars := []market.Bar{
		{T: 1, O: 100, H: 100, L: 100, C: 100, V: 10},
		{T: 2, O: 100, H: 109, L: 100, C: 109, V: 11}, // < 110: no brick
		{T: 3, O: 109, H: 122, L: 109, C: 122, V: 12}, // >= 110, >= 120: 2 up bricks [100,110], [110,120]
		{T: 4, O: 122, H: 122, L: 110, C: 110, V: 13}, // only 1 box down from 120 (bot=110): no reversal
		{T: 5, O: 110, H: 110, L: 100, C: 100, V: 14}, // 2 boxes down (<= bot-10=100): 1 down brick [110,100]
		{T: 6, O: 100, H: 115, L: 100, C: 115, V: 15}, // only 1.5 boxes up from 100 (top=110): no reversal
		{T: 7, O: 115, H: 131, L: 115, C: 131, V: 16}, // >= 120, >= 130: 2 up bricks [110,120], [120,130]
	}
	bricks, sz := renkoBars(bars, 10)
	if sz != 10 {
		t.Fatalf("brickSize = %v, want 10", sz)
	}
	want := []market.Bar{
		{T: 3, O: 100, H: 110, L: 100, C: 110, V: 12},
		{T: 3, O: 110, H: 120, L: 110, C: 120, V: 12},
		{T: 5, O: 110, H: 110, L: 100, C: 100, V: 14},
		{T: 7, O: 110, H: 120, L: 110, C: 120, V: 16},
		{T: 7, O: 120, H: 130, L: 120, C: 130, V: 16},
	}
	if len(bricks) != len(want) {
		t.Fatalf("got %d bricks (%+v), want %d", len(bricks), bricks, len(want))
	}
	for i := range want {
		if bricks[i] != want[i] {
			t.Errorf("brick %d: got %+v, want %+v", i, bricks[i], want[i])
		}
	}

	// Auto ATR(14) on >= 14 bars with constant true range of 4.
	atrBars := make([]market.Bar, 20)
	for i := range atrBars {
		c := 100 + float64(i)*2
		atrBars[i] = market.Bar{T: int64(i+1) * 1000, O: c - 2, H: c + 2, L: c - 2, C: c, V: 10}
	}
	autoBricks, autoSize := renkoBars(atrBars, 0)
	if math.Abs(autoSize-4) > 1e-9 {
		t.Fatalf("auto ATR(14) brick size = %v, want 4", autoSize)
	}
	if len(autoBricks) < 5 {
		t.Fatalf("auto ATR emitted %d bricks, want >= 5", len(autoBricks))
	}

	// Fallback 1 (< 14 bars): average H-L.
	shortBars := []market.Bar{
		{T: 1, O: 100, H: 106, L: 100, C: 105, V: 1},
		{T: 2, O: 105, H: 115, L: 105, C: 115, V: 1},
	}
	_, shortSize := renkoBars(shortBars, 0)
	if math.Abs(shortSize-8) > 1e-9 {
		t.Fatalf("short H-L fallback = %v, want 8", shortSize)
	}

	// Fallback 2 (flat bars, H==L): 0.5% of bars[0].C, and fallback single brick when range < brickSize.
	flatBars := []market.Bar{
		{T: 1, O: 200, H: 200, L: 200, C: 200, V: 5},
		{T: 2, O: 200, H: 200, L: 200, C: 200.2, V: 7},
	}
	flatBricks, flatSize := renkoBars(flatBars, 0)
	if math.Abs(flatSize-1.0) > 1e-9 {
		t.Fatalf("flat fallback brick size = %v, want 1.0", flatSize)
	}
	if len(flatBricks) != 1 || flatBricks[0].O != 200 || flatBricks[0].C != 200.2 {
		t.Fatalf("flat fallback bricks = %+v, want 1 brick 200->200.2", flatBricks)
	}

	// Pathological huge jump capped cleanly at maxRenkoBricks.
	huge := []market.Bar{
		{T: 1, O: 100, H: 100, L: 100, C: 100},
		{T: 2, O: 100, H: 1e9, L: 100, C: 1e9},
	}
	capped, _ := renkoBars(huge, 1)
	if len(capped) != maxRenkoBricks {
		t.Fatalf("capped bricks = %d, want %d", len(capped), maxRenkoBricks)
	}
}

func TestBaselineLevel(t *testing.T) {
	if got := baselineLevel(nil, 0, 0); got != 0 {
		t.Fatalf("empty: got %v, want 0", got)
	}
	bars := []market.Bar{
		{C: 50},
		{C: 100},
		{C: 140},
		{C: 120},
		{C: 300},
	}
	// Visible slice [1..3] has closes 100, 140, 120 -> midpoint (100+140)/2 = 120.
	if got := baselineLevel(bars, 1, 3); math.Abs(got-120) > 1e-9 {
		t.Fatalf("baselineLevel([1..3]) = %v, want 120", got)
	}
	// Out-of-bounds indices clamp cleanly to [0..4] -> (50+300)/2 = 175.
	if got := baselineLevel(bars, -5, 99); math.Abs(got-175) > 1e-9 {
		t.Fatalf("baselineLevel([-5..99]) = %v, want 175", got)
	}
}

// countPlotUpDown counts pixels in the main plot (above the volume band)
// matching the palette's up and down colors.
func countPlotUpDown(img *image.RGBA, a *application, k palette) (upPx, downPx int) {
	x0 := int(chartLeft(a)) + 2
	x1 := int(chartLeft(a)+a.plotW) - 2
	y0 := int(chartTop(a)) + 2
	// Exclude bottom 22% so volume bars do not mask the chart series pixels.
	y1 := int(chartTop(a) + a.plotH*0.76)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if near8(c, k.up, 70) {
				upPx++
			}
			if near8(c, k.down, 70) {
				downPx++
			}
		}
	}
	return upPx, downPx
}

func TestNewChartTypesUI(t *testing.T) {
	a := savedApp(t)
	a.set.Chart.Volume = false // isolate series rendering from volume bars
	origBars := slices.Clone(a.bars)
	origView := a.view
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Switch to Heikin Ashi via top-bar Chart Type dropdown.
	click(t, tt, "图表类型")
	for _, want := range []string{"平均K线", "砖形图", "基线"} {
		if !tt.HasText(want) {
			t.Fatalf("chart type popover lacks %q", want)
		}
	}
	shot(t, tt, "charttypes-menu-dark")
	click(t, tt, "平均K线")
	if a.set.Chart.Type != "heikin" || loadSettings(a.file).Chart.Type != "heikin" {
		t.Fatalf("heikin: type %q, saved %q", a.set.Chart.Type, loadSettings(a.file).Chart.Type)
	}
	upPx, downPx := countPlotUpDown(tt.Image(), a, k)
	if upPx < 50 || downPx < 50 {
		t.Fatalf("heikin rendered too few candle pixels: up=%d down=%d", upPx, downPx)
	}
	// Verify legend shows Heikin Ashi OHLC rather than raw candle OHLC.
	ha := heikinAshiBars(a.bars)
	lastIdx := len(ha) - 1
	d := a.chartDecimals(ha[lastIdx].C)
	_, haSpans := a.legendSpans(k, lastIdx)
	var haLegend strings.Builder
	for _, sp := range haSpans {
		haLegend.WriteString(sp.Text)
	}
	if !strings.Contains(haLegend.String(), formatPrice(ha[lastIdx].C, d)) ||
		!strings.Contains(haLegend.String(), formatPrice(ha[lastIdx].O, d)) {
		t.Fatalf("heikin legend %q lacks HA O=%s C=%s", haLegend.String(), formatPrice(ha[lastIdx].O, d), formatPrice(ha[lastIdx].C, d))
	}
	shot(t, tt, "charttype-heikin-dark")

	// 2. Switch to Renko via top-bar Chart Type dropdown.
	click(t, tt, "图表类型")
	click(t, tt, "砖形图")
	if a.set.Chart.Type != "renko" || loadSettings(a.file).Chart.Type != "renko" {
		t.Fatalf("renko: type %q, saved %q", a.set.Chart.Type, loadSettings(a.file).Chart.Type)
	}
	upPx, downPx = countPlotUpDown(tt.Image(), a, k)
	if upPx < 50 || downPx < 50 {
		t.Fatalf("renko rendered too few brick pixels: up=%d down=%d", upPx, downPx)
	}
	// Legend title shows brick size.
	_, brickSize := renkoBars(a.bars, 0)
	renkoTitle, _ := a.legendSpans(k, 0)
	var rt strings.Builder
	for _, sp := range renkoTitle {
		rt.WriteString(sp.Text)
	}
	wantBrick := formatPrice(brickSize, a.chartDecimals(a.bars[len(a.bars)-1].C))
	if !strings.Contains(rt.String(), "砖形图 "+wantBrick) {
		t.Fatalf("renko legend title %q lacks %q", rt.String(), "砖形图 "+wantBrick)
	}
	// Hover crosshair in Renko mode works without panic.
	tt.Move(chartLeft(a)+420, chartTop(a)+260)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "charttype-renko-dark")
	tt.Move(1319, 819)
	tt.Frame()

	// 3. Switch to Baseline via top-bar Chart Type dropdown.
	click(t, tt, "图表类型")
	click(t, tt, "基线")
	if a.set.Chart.Type != "baseline" || loadSettings(a.file).Chart.Type != "baseline" {
		t.Fatalf("baseline: type %q, saved %q", a.set.Chart.Type, loadSettings(a.file).Chart.Type)
	}
	upPx, downPx = countPlotUpDown(tt.Image(), a, k)
	if upPx < 50 || downPx < 50 {
		t.Fatalf("baseline rendered too few up/down pixels: up=%d down=%d", upPx, downPx)
	}
	shot(t, tt, "charttype-baseline-dark")

	// 4. Verify switching back to Candles leaves a.bars and a.view completely intact.
	click(t, tt, "图表类型")
	click(t, tt, "K线")
	if !slices.Equal(a.bars, origBars) {
		t.Fatal("switching through Heikin Ashi / Renko / Baseline mutated a.bars")
	}
	if a.view != origView {
		t.Fatalf("switching chart types mutated a.view: got %+v, want %+v", a.view, origView)
	}

	// 5. Settings › Symbol selects Renko and shows Box size input, persisted on 确认.
	a.set.Chart.Type = "baseline"
	tt.Frame()
	openSettings(t, tt, "商品")
	click(t, tt, "基线")
	click(t, tt, "砖形图")
	if !tt.HasText("砖块大小") || !tt.HasText("0 为自动 (ATR)") {
		t.Fatalf("Settings › Symbol in Renko lacks box size controls: %v", tt.Texts())
	}
	a.set.Chart.RenkoBox = 250
	tt.Frame()
	click(t, tt, "确认")
	saved := loadSettings(a.file).Chart
	if saved.Type != "renko" || saved.RenkoBox != 250 {
		t.Fatalf("settings persistence: got type=%q renkoBox=%v", saved.Type, saved.RenkoBox)
	}

	// 6. Indicators (overlay, sub-pane, VPVR) and drawings render cleanly across all 3 new types
	// including Renko with tiny box (more bricks than raw bars) and huge box (1 fallback brick).
	for _, key := range []string{"ma", "macd", "vol", "vpvr"} {
		if kind, ok := kindOf(key); ok {
			a.addIndicator(kind)
		}
	}
	a.addHLine(a.bars[len(a.bars)-1].C)
	for _, tc := range []struct {
		typ string
		box float64
	}{
		{"heikin", 0},
		{"renko", 0},
		{"renko", 50},  // likely more bricks than len(a.bars)
		{"renko", 1e7}, // forces 1 fallback brick
		{"baseline", 0},
	} {
		a.set.Chart.Type, a.set.Chart.RenkoBox = tc.typ, tc.box
		tt.Move(chartLeft(a)+350, chartTop(a)+220)
		tt.Frame()
		tt.Frame()
	}

	// 7. English mode shows zero Chinese in chart type popover, Renko legend, and Settings › Symbol.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a.set.Chart.Type, a.set.Chart.RenkoBox = "renko", 0
	tt.Frame()
	tt.Frame()
	checkEnglish := func(where string) {
		t.Helper()
		for _, s := range tt.Texts() {
			if han(s) {
				t.Errorf("%s has Chinese in English mode: %q", where, s)
			}
		}
	}
	checkEnglish("renko chart")
	enTitle, _ := a.legendSpans(k, 0)
	var ent strings.Builder
	for _, sp := range enTitle {
		ent.WriteString(sp.Text)
	}
	if !strings.Contains(ent.String(), "Renko ") {
		t.Fatalf("English Renko legend title %q lacks 'Renko '", ent.String())
	}
	click(t, tt, "Chart type")
	for _, want := range []string{"Heikin Ashi", "Renko", "Baseline"} {
		if !tt.HasText(want) {
			t.Fatalf("English chart type popover lacks %q", want)
		}
	}
	checkEnglish("chart type popover")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	click(t, tt, "Chart settings")
	click(t, tt, "Symbol")
	if !tt.HasText("Box size") || !tt.HasText("0 for Auto (ATR)") {
		t.Fatalf("English Settings › Symbol lacks Box size controls: %v", tt.Texts())
	}
	checkEnglish("settings › Symbol (Renko)")
	click(t, tt, "Cancel")
}

func TestDisplayBarsCache(t *testing.T) {
	a := testApp()
	a.set.Chart.Type = "heikin"
	b1, _ := a.displayBars()
	b2, _ := a.displayBars()
	if len(b1) == 0 || &b1[0] != &b2[0] {
		t.Fatalf("expected cached Heikin Ashi slice across repeated calls")
	}
	a.bars[len(a.bars)-1].C += 10
	b3, _ := a.displayBars()
	if &b3[0] == &b1[0] {
		t.Fatalf("expected cache invalidation when last bar changes")
	}
	a.set.Chart.Type = "renko"
	r1, sz1 := a.displayBars()
	r2, sz2 := a.displayBars()
	if len(r1) == 0 || &r1[0] != &r2[0] || sz1 != sz2 {
		t.Fatalf("expected cached Renko slice across repeated calls")
	}
	a.set.Chart.RenkoBox = sz1 * 2
	r3, sz3 := a.displayBars()
	if &r3[0] == &r1[0] || sz3 == sz1 {
		t.Fatalf("expected cache invalidation when RenkoBox changes")
	}
}
