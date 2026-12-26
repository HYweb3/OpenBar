package main

import (
	"image"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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

// A REST refetch can correct a middle bar without changing the first, last or
// count. The revision must still invalidate the transformed display series.
func TestDisplayBarsInvalidatedByMiddleBarRevision(t *testing.T) {
	a := testApp()
	a.set.Chart.Type = "heikin"
	a.bars = barsOfCloses(1, 2, 3, 4, 5, 6, 7, 8)
	a.cell.barDirtyFrom = -1 // the first frame has consumed setup changes
	before, _ := a.displayBars()
	if len(before) != len(a.bars) {
		t.Fatalf("display bars = %d, raw bars = %d", len(before), len(a.bars))
	}

	a.bars[3].C = 50
	a.markBarsChanged(3)
	after, _ := a.displayBars()
	if math.Abs(after[3].C-before[3].C) < 1e-9 {
		t.Fatalf("middle bar still stale: got %v, was %v", after[3].C, before[3].C)
	}
	if a.dispCache.rev != a.barRev || a.dispCache.dirtyFrom != 3 || a.barDirtyFrom != 3 {
		t.Fatalf("cache not tied to revision: rev=%d/%d dirty=%d/%d",
			a.dispCache.rev, a.barRev, a.dispCache.dirtyFrom, a.barDirtyFrom)
	}
}

func TestRenkoBars(t *testing.T) {
	if bricks, sz := renkoBars(nil, 0, false); bricks != nil || sz != 0 {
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
	bricks, sz := renkoBars(bars, 10, false)
	if sz != 10 {
		t.Fatalf("brickSize = %v, want 10", sz)
	}
	want := []market.Bar{
		{T: 3, O: 100, H: 110, L: 100, C: 110, V: 16.5},
		{T: 4, O: 110, H: 120, L: 110, C: 120, V: 16.5},
		{T: 5, O: 110, H: 110, L: 100, C: 100, V: 27},
		{T: 7, O: 110, H: 120, L: 110, C: 120, V: 15.5},
		{T: 8, O: 120, H: 130, L: 120, C: 130, V: 15.5},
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
	autoBricks, autoSize := renkoBars(atrBars, 0, false)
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
	_, shortSize := renkoBars(shortBars, 0, false)
	if math.Abs(shortSize-8) > 1e-9 {
		t.Fatalf("short H-L fallback = %v, want 8", shortSize)
	}

	// Fallback 2 (flat bars, H==L): 0.5% of bars[0].C, and fallback single brick when range < brickSize.
	flatBars := []market.Bar{
		{T: 1, O: 200, H: 200, L: 200, C: 200, V: 5},
		{T: 2, O: 200, H: 200, L: 200, C: 200.2, V: 7},
	}
	flatBricks, flatSize := renkoBars(flatBars, 0, false)
	if math.Abs(flatSize-1.0) > 1e-9 {
		t.Fatalf("flat fallback brick size = %v, want 1.0", flatSize)
	}
	if len(flatBricks) != 1 || flatBricks[0].O != 200 || flatBricks[0].C != 200.2 || math.Abs(flatBricks[0].V-12) > 1e-9 {
		t.Fatalf("flat fallback bricks = %+v, want 1 brick 200->200.2 V=12", flatBricks)
	}

	// Pathological huge jump capped cleanly at maxRenkoBricks.
	huge := []market.Bar{
		{T: 1, O: 100, H: 100, L: 100, C: 100},
		{T: 2, O: 100, H: 1e9, L: 100, C: 1e9},
	}
	capped, _ := renkoBars(huge, 1, false)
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
	_, brickSize := renkoBars(a.bars, 0, false)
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
	tt.MoveTo(testPoint(chartLeft(a)+420, chartTop(a)+260))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "charttype-renko-dark")
	tt.MoveTo(testPoint(1319, 819))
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
	openSettings(t, tt, "K线")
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
		tt.MoveTo(testPoint(chartLeft(a)+350, chartTop(a)+220))
		tt.Frame()
		tt.Frame()
	}

	// 7. English mode shows zero Chinese in chart type popover, Renko legend, and Settings › Symbol.
	lang.Set("en")
	a.publishUI()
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
	click(t, tt, "Candles")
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

func TestRenkoVolumeAndTimestamps(t *testing.T) {
	const base int64 = 1_700_000_000_000
	const iv int64 = 60_000
	raw := []market.Bar{
		{T: base + 0*iv, O: 100, H: 100, L: 100, C: 100, V: 100},
		{T: base + 1*iv, O: 100, H: 105, L: 98, C: 104, V: 25},    // 0-brick stall
		{T: base + 2*iv, O: 104, H: 108, L: 101, C: 107, V: 35},   // 0-brick stall
		{T: base + 3*iv, O: 107, H: 155, L: 107, C: 152, V: 90},   // 5 up bricks: accVol=250 -> 50 each
		{T: base + 4*iv, O: 152, H: 154, L: 141, C: 142, V: 40},   // 0-brick stall
		{T: base + 5*iv, O: 142, H: 142, L: 118, C: 119, V: 60},   // 2 down bricks [140->130], [130->120]: accVol=100 -> 50 each
		{T: base + 6*iv, O: 119, H: 125, L: 118, C: 123, V: 17.5}, // trailing 0-brick bar
		{T: base + 7*iv, O: 123, H: 126, L: 120, C: 124, V: 22.5}, // trailing 0-brick bar -> +40 onto last brick
	}
	bricks, sz := renkoBars(raw, 10, false)
	if sz != 10 || len(bricks) != 7 {
		t.Fatalf("got %d bricks (sz=%v), want 7 (sz=10): %+v", len(bricks), sz, bricks)
	}

	var rawVol, brickVol float64
	for _, b := range raw {
		rawVol += b.V
	}
	for i, b := range bricks {
		brickVol += b.V
		if i > 0 && b.T <= bricks[i-1].T {
			t.Fatalf("non-monotonic brick timestamps: bricks[%d].T=%d <= bricks[%d].T=%d", i, b.T, i-1, bricks[i-1].T)
		}
	}
	if math.Abs(brickVol-rawVol) > 1e-6 {
		t.Fatalf("volume not conserved: brickVol=%.9f rawVol=%.9f", brickVol, rawVol)
	}
	// First 5 bricks came from raw[3] with 50 volume each and +1ms offsets.
	for j := range 5 {
		if bricks[j].T != raw[3].T+int64(j) {
			t.Errorf("brick %d T=%d, want %d", j, bricks[j].T, raw[3].T+int64(j))
		}
		if math.Abs(bricks[j].V-50) > 1e-9 {
			t.Errorf("brick %d V=%v, want 50", j, bricks[j].V)
		}
	}
	// Last brick holds its 50 + trailing 40 = 90.
	if math.Abs(bricks[6].V-90) > 1e-9 {
		t.Errorf("last brick V=%v, want 90", bricks[6].V)
	}

	// Tightly spaced timestamps where multi-brick +1ms offsets collide with next bar's T still stay strictly increasing.
	tight := []market.Bar{
		{T: 100, C: 100, V: 10},
		{T: 101, C: 155, V: 20}, // 5 bricks: 101,102,103,104,105
		{T: 102, C: 170, V: 30}, // 2 bricks: must advance past 105 -> 106,107
	}
	tightBricks, _ := renkoBars(tight, 10, false)
	if len(tightBricks) != 7 {
		t.Fatalf("tight bricks = %d, want 7", len(tightBricks))
	}
	for i := 1; i < len(tightBricks); i++ {
		if tightBricks[i].T <= tightBricks[i-1].T {
			t.Fatalf("tight timestamps not strictly increasing at %d: %+v", i, tightBricks)
		}
	}

	// Verify mapper.idx, mapper.timeAt, and dragging a drawing across same-bar multi-bricks.
	v := defaultView()
	v.clamp(800, len(bricks), maxSpacing)
	m := mapper{
		v:    v,
		w:    800,
		h:    400,
		bars: bricks,
		iv:   iv,
		sc:   prices{lo: 90, hi: 160},
		ax:   axis{h: 400, top: 0.05, bottom: 0.95},
	}
	for i, b := range bricks {
		if got := m.idx(b.T); math.Abs(got-float64(i)) > 1e-9 {
			t.Fatalf("mapper.idx(bricks[%d].T) = %v, want %d", i, got, i)
		}
		if got := m.timeAt(float64(i)); got != b.T {
			t.Fatalf("mapper.timeAt(%d) = %d, want %d", i, got, b.T)
		}
	}
	orig := []point{{T: bricks[0].T, P: 110}, {T: bricks[1].T, P: 120}}
	prevX := m.x(orig[0].T)
	for step := 1; step <= 4; step++ {
		moved := m.move(orig, step, 0)
		if got0, got1 := m.idx(moved[0].T), m.idx(moved[1].T); math.Abs(got0-float64(step)) > 1e-9 || math.Abs(got1-float64(step+1)) > 1e-9 {
			t.Fatalf("drag step %d stalled/collapsed: idx=(%v,%v), want (%d,%d)", step, got0, got1, step, step+1)
		}
		curX := m.x(moved[0].T)
		if curX <= prevX {
			t.Fatalf("drag step %d x=%v did not advance past %v", step, curX, prevX)
		}
		prevX = curX
	}

	// Trailing 0-brick bar replay marker still resolves to the last visible brick.
	if idx, ok := replayBarIndex(bricks, raw[7].T, 7, raw[7].T); !ok || idx != len(bricks)-1 {
		t.Fatalf("replayBarIndex on trailing 0-brick bar = (%d, %v), want (%d, true)", idx, ok, len(bricks)-1)
	}
}

func TestRenkoNavigationAndSyncParity(t *testing.T) {
	// 1. Renko centerOn, openGoto, seekDate, and fitRange in brick index space.
	a := testApp()
	a.set.Chart.Type = "renko"
	a.set.Chart.RenkoBox = 200 // fewer bricks than len(a.bars)=600
	tt := newTester(a, false)

	bricks, _ := a.displayBars()
	if len(bricks) >= len(a.bars) || len(bricks) < 20 {
		t.Fatalf("expected 20 <= renko bricks < %d, got %d", len(a.bars), len(bricks))
	}
	midIdx := func() int {
		b, _ := a.displayBars()
		v := a.view
		v.clamp(a.plotW, len(b), maxSpacing)
		return min(max(int(v.index(a.plotW/2, a.plotW, len(b))+0.5), 0), len(b)-1)
	}

	target := len(bricks) / 2
	a.centerOn(target)
	if got := midIdx(); got != target {
		t.Fatalf("centerOn(%d): middle brick = %d", target, got)
	}

	// openGoto reads the middle Renko brick's timestamp, not raw a.bars[mid].
	a.openGoto()
	wantGoto := time.UnixMilli(bricks[midIdx()].T).In(a.set.Chart.loc()).Format("2006-01-02 15:04")
	if !a.gotoOpen || a.gotoText != wantGoto {
		t.Fatalf("openGoto on Renko: open=%v text=%q want %q", a.gotoOpen, a.gotoText, wantGoto)
	}
	a.gotoOpen = false

	// seekDate centers the brick holding targetT.
	seekTarget := len(bricks) / 3
	a.gotoAt = bricks[seekTarget].T
	a.seekDate()
	if a.gotoAt != 0 || midIdx() != seekTarget {
		t.Fatalf("seekDate on Renko: gotoAt=%d mid=%d want %d", a.gotoAt, midIdx(), seekTarget)
	}

	// seekDate older than bricks[0].T triggers loadOlder and completes once olderCame + seekPending run.
	a.atStart = false
	olderTarget := a.bars[0].T - 120*3_600_000
	a.gotoAt = olderTarget
	a.seekDate()
	if a.gotoAt != olderTarget {
		t.Fatalf("older seekDate cleared gotoAt prematurely")
	}
	a.loadOlder()
	if !a.older {
		t.Fatalf("older seekDate on Renko did not trigger loadOlder")
	}
	olderPage := fakeBars(len(a.bars)+1000, 3_600_000)[:1000]
	a.olderCame(olderPage, nil)
	a.seekPending()
	if a.gotoAt != 0 {
		t.Fatalf("seekPending did not resolve older gotoAt on Renko: gotoAt=%d", a.gotoAt)
	}
	bLoaded, _ := a.displayBars()
	gotMidT := bLoaded[midIdx()].T
	if d := math.Abs(float64(gotMidT - olderTarget)); d > float64(48*3_600_000) {
		t.Fatalf("seekPending on Renko centered at %v, far from %v", time.UnixMilli(gotMidT), time.UnixMilli(olderTarget))
	}
	a.atStart = true

	// rangeFits fits 5D directly on a 5m Renko chart covering > 5 days without switching interval.
	a5 := testApp()
	a5.interval = "5m"
	a5.bars = fakeBars(2000, 300_000) // ~6.94 days of 5m bars (> 500 raw bars for 5D)
	a5.set.Chart.Type = "renko"
	a5.set.Chart.RenkoBox = 0
	a5.plotW = a.plotW
	p5D, _ := rangeOf("5D")
	if !a5.rangeFits(p5D) {
		t.Fatalf("rangeFits(5D) on 5m Renko covering 6.9 days = false, want true")
	}
	a5.pickRange(p5D)
	if a5.interval != "5m" || a5.pendingFit != "" {
		t.Fatalf("pickRange(5D) on Renko switched interval to %q pendingFit=%q", a5.interval, a5.pendingFit)
	}
	b5, _ := a5.displayBars()
	from5, to5 := a5.view.span(a5.plotW, len(b5))
	if from5 < 0 || to5 != len(b5)-1 {
		t.Fatalf("fitRange(5D) span = [%d..%d] of %d", from5, to5, len(b5))
	}
	spanHours := time.UnixMilli(b5[to5].T).Sub(time.UnixMilli(b5[from5].T)).Hours()
	if spanHours < 4*24 || spanHours > 7*24 {
		t.Fatalf("fitRange(5D) visible span = %.1fh, want ~120h", spanHours)
	}
	p1Y, _ := rangeOf("1Y")
	if a5.rangeFits(p1Y) {
		t.Fatalf("rangeFits(1Y) on 6.9 days of Renko bars = true, want false")
	}

	// 2. loadOlder triggers in Renko brick space (even when len(a.bars)=600 > 200 but len(bricks) <= 200)
	// and olderCame keeps scrolled view pinned by timestamp.
	aOld := testApp()
	aOld.atStart = false
	aOld.set.Chart.Type = "renko"
	aOld.set.Chart.RenkoBox = 1200 // yields < 100 bricks from 600 raw bars
	aOld.plotW = a.plotW
	bOld, _ := aOld.displayBars()
	if len(bOld) >= 150 {
		t.Fatalf("expected < 150 bricks for large box, got %d", len(bOld))
	}
	aOld.loadOlder()
	if !aOld.older {
		t.Fatalf("loadOlder did not trigger on Renko with %d bricks (raw %d)", len(bOld), len(aOld.bars))
	}
	// Scroll left into history, receive older page, and verify right-edge timestamp stays pinned.
	aOld.centerOn(len(bOld) / 2)
	if aOld.view.offset >= 0 {
		aOld.view.offset = -float32(len(bOld) / 2)
	}
	vBefore := aOld.view
	vBefore.clamp(aOld.plotW, len(bOld), maxSpacing)
	edgeBefore := timeAt(bOld, vBefore.right(len(bOld)), aOld.intervalMs())
	older := fakeBars(len(aOld.bars)+1000, 3_600_000)[:1000]
	aOld.olderCame(older, nil)
	bAfter, _ := aOld.displayBars()
	vAfter := aOld.view
	vAfter.clamp(aOld.plotW, len(bAfter), maxSpacing)
	edgeAfter := timeAt(bAfter, vAfter.right(len(bAfter)), aOld.intervalMs())
	if d := math.Abs(float64(edgeAfter - edgeBefore)); d > float64(aOld.intervalMs()*2) {
		t.Fatalf("olderCame drifted Renko right edge by %v", time.Duration(d)*time.Millisecond)
	}

	// 3. addBars while scrolled left shifts offset by display brick delta, not raw bar delta.
	aLive := testApp()
	aLive.set.Chart.Type = "renko"
	aLive.set.Chart.RenkoBox = 100
	aLive.plotW = a.plotW
	bLive0, _ := aLive.displayBars()
	aLive.view.offset = -30
	rightBefore := aLive.view.right(len(bLive0))
	lastRaw := aLive.bars[len(aLive.bars)-1]
	// Append 1 raw bar that jumps +450 -> spawns >= 3 bricks.
	jumpBar := market.Bar{T: lastRaw.T + 3_600_000, O: lastRaw.C, H: lastRaw.C + 450, L: lastRaw.C, C: lastRaw.C + 450, V: 100}
	aLive.addBars([]market.Bar{jumpBar})
	bLive1, _ := aLive.displayBars()
	if len(bLive1)-len(bLive0) < 3 {
		t.Fatalf("expected >= 3 new bricks from jump bar, got %d", len(bLive1)-len(bLive0))
	}
	if got := aLive.view.right(len(bLive1)); math.Abs(float64(got-rightBefore)) > 1e-4 {
		t.Fatalf("addBars (multi-brick): right drifted from %v to %v", rightBefore, got)
	}
	// Append 1 raw bar that moves +1 -> spawns 0 bricks; offset must not shift by -1.
	stallBar := market.Bar{T: jumpBar.T + 3_600_000, O: jumpBar.C, H: jumpBar.C + 1, L: jumpBar.C, C: jumpBar.C + 1, V: 50}
	aLive.addBars([]market.Bar{stallBar})
	bLive2, _ := aLive.displayBars()
	if len(bLive2) != len(bLive1) {
		t.Fatalf("expected 0 new bricks from stall bar, got %d", len(bLive2)-len(bLive1))
	}
	if got := aLive.view.right(len(bLive2)); math.Abs(float64(got-rightBefore)) > 1e-4 {
		t.Fatalf("addBars (0-brick stall): right drifted from %v to %v", rightBefore, got)
	}
	// Update latest raw bar in-place (raw delta=0) to jump +350 -> spawns >= 3 bricks; view must still stay pinned.
	inplaceBar := stallBar
	inplaceBar.C += 350
	inplaceBar.H = inplaceBar.C
	aLive.addBars([]market.Bar{inplaceBar})
	bLive3, _ := aLive.displayBars()
	if len(bLive3)-len(bLive2) < 3 {
		t.Fatalf("expected >= 3 new bricks from in-place update, got %d", len(bLive3)-len(bLive2))
	}
	if got := aLive.view.right(len(bLive3)); math.Abs(float64(got-rightBefore)) > 1e-4 {
		t.Fatalf("addBars (in-place multi-brick): right drifted from %v to %v", rightBefore, got)
	}

	// 4. syncTime aligns Renko panes (same-interval different brick counts and cross-interval)
	// accurately by timestamp, and handles fallback/Candle switches without OOB.
	la := layoutApp("3h", [2]string{"ETHUSDT", "1h"}, [2]string{"SOLUSDT", "5m"})
	la.cells[2].bars = fakeBars(2000, 300_000) // ~7 days of 5m bars so c0 can scroll back inside c2's window
	la.set.Sync.Time = true
	la.set.Chart.Type = "renko"
	la.set.Chart.RenkoBox = 0
	// Scale cell 1's volatility differently so cell 0 and cell 1 have distinct Renko brick counts on 1h.
	for i := range la.cells[1].bars {
		b := &la.cells[1].bars[i]
		if i%3 == 0 {
			b.C += 900
			b.H = max(b.H, b.C)
		}
	}
	ltt := newTester(la, false)
	c0, c1, c2 := la.cells[0], la.cells[1], la.cells[2]
	var b0, b1, b2 []market.Bar
	la.on(c0, func() { b0, _ = la.displayBars() })
	la.on(c1, func() { b1, _ = la.displayBars() })
	la.on(c2, func() { b2, _ = la.displayBars() })
	if len(b0) == len(b1) {
		t.Fatalf("expected different Renko brick counts on c0 (%d) and c1 (%d)", len(b0), len(b1))
	}

	// Center c0 in the middle of its Renko history and sync peer panes.
	la.on(c0, func() {
		la.centerOn(len(b0) / 2)
		la.syncTime()
	})
	v0, v1, v2 := c0.view, c1.view, c2.view
	v0.clamp(c0.plotW, len(b0), maxSpacing)
	v1.clamp(c1.plotW, len(b1), maxSpacing)
	v2.clamp(c2.plotW, len(b2), maxSpacing)
	edge0 := timeAt(b0, v0.right(len(b0)), 3_600_000)
	edge1 := timeAt(b1, v1.right(len(b1)), 3_600_000)
	if d := math.Abs(float64(edge1 - edge0)); d > float64(4*3_600_000) {
		t.Fatalf("syncTime on same-interval Renko panes misaligned: edge0=%v edge1=%v diff=%v",
			time.UnixMilli(edge0), time.UnixMilli(edge1), time.Duration(d)*time.Millisecond)
	}
	// Verify c2 (5m pane) stays within valid brick bounds when c0 is scrolled before c2's history.
	if from2, to2 := v2.span(c2.plotW, len(b2)); from2 < 0 || to2 >= len(b2) {
		t.Fatalf("syncTime 5m Renko pane span out of bounds: [%d..%d] of %d", from2, to2, len(b2))
	}
	// Position c0's right edge inside c2's 5m history (looking back, newest == false) and verify timestamp sync.
	midC2T := b2[len(b2)/2].T
	la.on(c0, func() {
		la.view.offset = indexAt(b0, midC2T, 3_600_000) - float32(len(b0)-1)
		la.view.clamp(la.plotW, len(b0), maxSpacing)
		la.syncTime()
	})
	v0, v2 = c0.view, c2.view
	v0.clamp(c0.plotW, len(b0), maxSpacing)
	v2.clamp(c2.plotW, len(b2), maxSpacing)
	if _, to0 := v0.span(c0.plotW, len(b0)); to0 >= len(b0)-1 {
		t.Fatalf("test setup expected c0 looking back (to0=%d < %d)", to0, len(b0)-1)
	}
	edge0 = timeAt(b0, v0.right(len(b0)), 3_600_000)
	edge2 := timeAt(b2, v2.right(len(b2)), 300_000)
	if d := math.Abs(float64(edge2 - edge0)); d > float64(3_600_000) {
		t.Fatalf("syncTime 1h->5m Renko misaligned: edge0=%v edge2=%v diff=%v",
			time.UnixMilli(edge0), time.UnixMilli(edge2), time.Duration(d)*time.Millisecond)
	}
	// Resetting c0 back to newest brings both Renko peers back to home().
	la.on(c0, func() { la.resetView() })
	if c1.view.offset != la.home() || c2.view.offset != la.home() {
		t.Fatalf("resetView on Renko did not sync peers to home: c1=%v c2=%v home=%v", c1.view.offset, c2.view.offset, la.home())
	}
	// Huge RenkoBox forcing 1 fallback brick on all panes syncs and renders without panic/OOB.
	la.set.Chart.RenkoBox = 1e8
	la.on(c0, func() {
		la.centerOn(0)
		la.syncTime()
	})
	ltt.Frame()
	// Switch back to Candles and verify syncTime aligns cleanly in raw candle index space.
	la.set.Chart.Type, la.set.Chart.RenkoBox = "", 0
	la.on(c0, func() {
		la.centerOn(len(c0.bars) / 2)
		la.syncTime()
	})
	ltt.Frame()
	if c1.view != c0.view {
		t.Fatalf("Candle syncTime after Renko switch: c1=%+v c0=%+v", c1.view, c0.view)
	}
	_ = tt
}

// A brick's wick is the furthest the price went against it while it formed;
// the bricks one bar makes give it to the first. The rest of a brick is as
// without wicks.
func TestRenkoWicks(t *testing.T) {
	bars := []market.Bar{
		{T: 1, O: 100, H: 180, L: 20, C: 100, V: 1},  // before the first brick starts to form
		{T: 2, O: 100, H: 109, L: 93, C: 105, V: 1},  // no brick, but the lowest before the next two
		{T: 3, O: 105, H: 124, L: 97, C: 121, V: 1},  // up 100-110, 110-120: the first from 93
		{T: 4, O: 121, H: 127, L: 111, C: 115, V: 1}, // no brick, but the highest before the next two
		{T: 5, O: 115, H: 118, L: 85, C: 90, V: 1},   // down 110-100, 100-90: the first from 127
		{T: 6, O: 90, H: 91, L: 79, C: 80, V: 1},     // down 90-80: 91
		{T: 7, O: 80, H: 101, L: 80, C: 100, V: 1},   // up 90-100: from 80, below the brick
	}
	want := []struct{ h, l float64 }{{110, 93}, {120, 110}, {127, 100}, {100, 90}, {91, 80}, {100, 80}}
	got, _ := renkoBars(bars, 10, true)
	if len(got) != len(want) {
		t.Fatalf("bricks %+v", got)
	}
	for i, w := range want {
		if got[i].H != w.h || got[i].L != w.l {
			t.Errorf("brick %d: high %v, low %v, want %v, %v", i, got[i].H, got[i].L, w.h, w.l)
		}
	}
	for _, box := range []float64{10, 0} { // fixed and automatic
		raw := bars
		if box == 0 {
			raw = fakeBars(600, 3_600_000)
		}
		plain, size := renkoBars(raw, box, false)
		wicked, wickedSize := renkoBars(raw, box, true)
		if size != wickedSize || len(plain) != len(wicked) {
			t.Fatalf("box %v: %d bricks of %v, with wicks %d of %v", box, len(plain), size, len(wicked), wickedSize)
		}
		longer := 0
		for i, p := range plain {
			w := wicked[i]
			if w.T != p.T || w.O != p.O || w.C != p.C || w.V != p.V {
				t.Fatalf("box %v, brick %d: %+v, with a wick %+v", box, i, p, w)
			}
			if p.C > p.O && w.H != p.H || p.C < p.O && w.L != p.L || w.H < p.H || w.L > p.L {
				t.Fatalf("box %v, brick %d has a wick the way it went: %+v", box, i, w)
			}
			if w.H != p.H || w.L != p.L {
				longer++
			}
		}
		if longer == 0 {
			t.Errorf("box %v: no wicks", box)
		}
	}
}

// 显示影线 draws the wicks, and the chart's indicators, its backtest and an
// auto-trading run all read the highs and lows it draws.
func TestRenkoWicksSwitch(t *testing.T) {
	a, dir := customApp(t)
	src := `//@version=6
strategy("wick", overlay = true)
plot(low, "low")
if bar_index == 1
    strategy.entry("L", strategy.long)
strategy.exit("X", "L", stop = 113, limit = 145)
`
	write(t, filepath.Join(dir, "wick.pine"), src)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.bars = nil
	for i, b := range []market.Bar{
		{O: 100, H: 100, L: 100, C: 100}, {O: 100, H: 111, L: 100, C: 110}, {O: 110, H: 121, L: 110, C: 120}, {O: 120, H: 131, L: 120, C: 130},
		{O: 130, H: 141, L: 112, C: 140}, // through the stop, then a brick up
		{O: 140, H: 151, L: 140, C: 150}, {O: 150, H: 161, L: 150, C: 160},
	} {
		b.T, b.V = int64(i+1)*3_600_000, 1
		a.bars = append(a.bars, b)
	}
	a.set.Chart.Type, a.set.Chart.RenkoBox = "renko", 10
	a.addIndicator(customs["pine:wick"])
	tt := newTester(a, true)
	exit := func() (price, low float64) {
		s := a.seriesFor(findInd(a, "pine:wick"))
		if s.vm.Err != nil || len(s.vm.Strategy.Trades) != 1 {
			t.Fatalf("backtest: %v, %+v", s.vm.Err, s.vm.Strategy)
		}
		return s.vm.Strategy.Trades[0].Exit, s.at(0, 3)
	}
	if price, low := exit(); price != 145 || low != 130 {
		t.Fatalf("without wicks: out at %v, low %v", price, low)
	}
	a.set.Chart.WickUp = hexColor(mygostyle.Hex("#ff00ff"))
	wicks := func() (n int) {
		tt.Frame()
		img := tt.Image()
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 200 && img.Pix[i+1] < 60 && img.Pix[i+2] > 200 {
				n++
			}
		}
		return n
	}
	if n := wicks(); n != 0 {
		t.Fatalf("%d pixels of wicks before", n)
	}
	click(t, tt, "图表设置")
	click(t, tt, "K线")
	click(t, tt, "显示影线")
	click(t, tt, "确认")
	if price, low := exit(); price != 113 || low != 112 {
		t.Fatalf("with wicks: out at %v, low %v", price, low)
	}
	shown, _ := a.displayBars()
	if run := a.autoRunBars(a.cell); !slices.Equal(run, shown) {
		t.Fatalf("a run reads %+v, the chart shows %+v", run, shown)
	}
	if wicks() == 0 {
		t.Fatal("the chart drew no wick")
	}
}
