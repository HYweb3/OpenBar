package main

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func almostEqual(a, b, tol float64) bool {
	return !math.IsNaN(a) && !math.IsNaN(b) && math.Abs(a-b) <= tol
}

func TestComputeAnchoredVWAP(t *testing.T) {
	t.Run("exact multi-bar weighted VWAP and stdev with zero-volume gap", func(t *testing.T) {
		bars := []market.Bar{
			{T: 1000, O: 100, H: 110, L: 90, C: 100, V: 10},  // tp = 100
			{T: 2000, O: 115, H: 130, L: 110, C: 120, V: 30}, // tp = 120
			{T: 3000, O: 110, H: 120, L: 100, C: 110, V: 0},  // zero vol -> carry forward
			{T: 4000, O: 135, H: 150, L: 130, C: 140, V: 10}, // tp = 140
		}
		idx, pts := computeAnchoredVWAP(bars, 1000)
		if idx != 0 || len(pts) != 4 {
			t.Fatalf("idx=%d len=%d, want 0, 4", idx, len(pts))
		}
		want := []avwapPoint{
			{Idx: 0, VWAP: 100, Stdev: 0},
			{Idx: 1, VWAP: 115, Stdev: math.Sqrt(75)},
			{Idx: 2, VWAP: 115, Stdev: math.Sqrt(75)},
			{Idx: 3, VWAP: 120, Stdev: math.Sqrt(160)},
		}
		for i, w := range want {
			got := pts[i]
			if got.Idx != w.Idx || !almostEqual(got.VWAP, w.VWAP, 1e-12) || !almostEqual(got.Stdev, w.Stdev, 1e-12) {
				t.Errorf("bar %d: got %+v, want %+v", i, got, w)
			}
		}

		// Anchor mid-series between bar 0 and bar 1 snaps to bar 1.
		idx2, pts2 := computeAnchoredVWAP(bars, 1500)
		if idx2 != 1 || len(pts2) != 3 {
			t.Fatalf("mid-series anchor: idx=%d len=%d, want 1, 3", idx2, len(pts2))
		}
		// Bar 1 (tp=120, V=30), Bar 2 (V=0 carry), Bar 3 (tp=140, V=10):
		// VWAP = (120*30 + 140*10)/40 = 125
		// Var = (30*(120-125)^2 + 10*(140-125)^2)/40 = (750 + 2250)/40 = 75
		if !almostEqual(pts2[2].VWAP, 125, 1e-12) || !almostEqual(pts2[2].Stdev, math.Sqrt(75), 1e-12) {
			t.Errorf("mid-series last: %+v, want VWAP=125 Stdev=%v", pts2[2], math.Sqrt(75))
		}
	})

	t.Run("leading zero-volume bar before volume bars", func(t *testing.T) {
		bars := []market.Bar{
			{T: 1000, H: 105, L: 95, C: 100, V: 0},
			{T: 2000, H: 115, L: 105, C: 110, V: 10},
			{T: 3000, H: 135, L: 125, C: 130, V: 10},
		}
		idx, pts := computeAnchoredVWAP(bars, 1000)
		if idx != 0 || len(pts) != 3 {
			t.Fatalf("idx=%d len=%d", idx, len(pts))
		}
		if !almostEqual(pts[0].VWAP, 100, 1e-12) || pts[0].Stdev != 0 {
			t.Errorf("leading zero-vol bar: %+v, want VWAP=100 Stdev=0", pts[0])
		}
		if !almostEqual(pts[1].VWAP, 110, 1e-12) || pts[1].Stdev != 0 {
			t.Errorf("first vol bar: %+v, want VWAP=110 Stdev=0", pts[1])
		}
		if !almostEqual(pts[2].VWAP, 120, 1e-12) || !almostEqual(pts[2].Stdev, 10, 1e-12) {
			t.Errorf("second vol bar: %+v, want VWAP=120 Stdev=10", pts[2])
		}
	})

	t.Run("large price numerical stability (BTC ~80000 and 1e8)", func(t *testing.T) {
		for _, tc := range []struct {
			base, tol float64
		}{
			{80_000.0, 1e-9},
			{1e8, 1e-7},
		} {
			offsets := []float64{0, 1, 2, 3}
			vols := []float64{10, 20, 30, 40}
			bars := make([]market.Bar, len(offsets))
			for i, off := range offsets {
				p := tc.base + off
				bars[i] = market.Bar{T: int64(i+1) * 1000, O: p, H: p + 0.5, L: p - 0.5, C: p, V: vols[i]}
			}
			_, pts := computeAnchoredVWAP(bars, 1000)
			// Weighted mean of offsets {0,1,2,3} with weights {10,20,30,40}:
			// sumW = 100, meanOff = (0 + 20 + 60 + 120)/100 = 2.0
			// var = (10*4 + 20*1 + 30*0 + 40*1)/100 = 100/100 = 1.0 -> stdev = 1.0
			last := pts[len(pts)-1]
			if !almostEqual(last.VWAP, tc.base+2.0, tc.tol) || !almostEqual(last.Stdev, 1.0, tc.tol) {
				t.Errorf("base=%v: got VWAP=%.12f Stdev=%.12f, want VWAP=%.12f Stdev=1", tc.base, last.VWAP, last.Stdev, tc.base+2.0)
			}
		}
	})

	t.Run("zero-volume forex fallback to anchored TWAP", func(t *testing.T) {
		bars := []market.Bar{
			{T: 1000, O: 1.10, H: 1.11, L: 1.09, C: 1.10, V: 0}, // tp = 1.10
			{T: 2000, O: 1.12, H: 1.13, L: 1.11, C: 1.12, V: 0}, // tp = 1.12
			{T: 3000, O: 1.14, H: 1.15, L: 1.13, C: 1.14, V: 0}, // tp = 1.14
		}
		idx, pts := computeAnchoredVWAP(bars, 1000)
		if idx != 0 || len(pts) != 3 {
			t.Fatalf("idx=%d len=%d", idx, len(pts))
		}
		// Equal weights: mean = 1.12, var = ((0.02)^2 + 0 + (0.02)^2)/3 = 0.0008/3
		wantStd := math.Sqrt(0.0008 / 3)
		last := pts[2]
		if !almostEqual(last.VWAP, 1.12, 1e-12) || !almostEqual(last.Stdev, wantStd, 1e-12) {
			t.Errorf("forex fallback: got %+v, want VWAP=1.12 Stdev=%v", last, wantStd)
		}
	})

	t.Run("edge cases: empty, before first bar, after last bar", func(t *testing.T) {
		if idx, pts := computeAnchoredVWAP(nil, 1000); idx != -1 || pts != nil {
			t.Errorf("empty bars: idx=%d pts=%v", idx, pts)
		}
		bars := []market.Bar{
			{T: 1000, H: 10, L: 10, C: 10, V: 5},
			{T: 2000, H: 20, L: 20, C: 20, V: 5},
		}
		if idx, pts := computeAnchoredVWAP(bars, 100); idx != 0 || len(pts) != 2 || !almostEqual(pts[1].VWAP, 15, 1e-12) {
			t.Errorf("anchor before first bar: idx=%d pts=%+v", idx, pts)
		}
		if idx, pts := computeAnchoredVWAP(bars, 5000); idx != -1 || pts != nil {
			t.Errorf("anchor after last bar: idx=%d pts=%v", idx, pts)
		}
	})
}

func TestAnchoredVWAPUI(t *testing.T) {
	a, tt := drawApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.view.spacing = 10
	tt.Frame()
	tt.Frame()

	// 1. Tool rail visibility at 1320x820.
	r, ok := tt.Find("更多预测和测量工具") // 锚定 VWAP's group
	if !ok || r.Y+r.H > 820 || r.X > toolsW {
		t.Fatalf("锚定 VWAP's group out of rail bounds: ok=%v rect=%+v", ok, r)
	}

	// Capture bare chart pixels before placing AVWAP for visual comparison.
	bare := tt.Image()

	// 2. Click "锚定 VWAP" in the left rail and click a bar on the chart.
	m := a.mapper()
	anchorBar := len(m.bars) - 55
	anchorX := m.v.x(anchorBar, m.w, len(m.bars))
	anchorY := m.y(m.bars[anchorBar].C)

	clickTool(t, tt, "锚定 VWAP")
	if a.tool != "avwap" {
		t.Fatalf("tool = %q, want avwap", a.tool)
	}
	clickPlot(tt, a, anchorX, anchorY)

	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "avwap" {
		t.Fatalf("created drawings = %+v", ds)
	}
	d := cloneDrawing(ds[0])
	if a.sel != d.ID || a.tool != "" {
		t.Fatalf("after placement: sel=%d id=%d tool=%q", a.sel, d.ID, a.tool)
	}
	if d.BandMult != 1 || !backOn(&d) || !labelsOn(&d) {
		t.Fatalf("defaults: BandMult=%v back=%v labels=%v", d.BandMult, backOn(&d), labelsOn(&d))
	}
	if d.Pts[0].T != m.bars[anchorBar].T {
		t.Fatalf("anchor T = %d, want %d", d.Pts[0].T, m.bars[anchorBar].T)
	}

	// 3. Verify rendered pixels along AVWAP curve, band fill, and right price axis pill.
	anchorIdx, pts := computeAnchoredVWAP(m.bars, d.Pts[0].T)
	if anchorIdx != anchorBar || len(pts) < 30 {
		t.Fatalf("computed anchorIdx=%d len=%d", anchorIdx, len(pts))
	}
	img := tt.Image()
	col := mygostyle.Hex("#2962ff")

	// Check main AVWAP curve pixels at midpoint bar.
	midPt := pts[len(pts)/2]
	mx, my := win(a, m.v.x(midPt.Idx, m.w, len(m.bars)), m.y(midPt.VWAP))
	curvePx := countPixels(img, ui.Rect{X: mx - 6, Y: my - 6, W: 12, H: 12}, func(c color.RGBA) bool {
		return near8(c, col, 80)
	})
	if curvePx < 4 {
		t.Fatalf("expected AVWAP curve pixels near (%.1f, %.1f), got %d", mx, my, curvePx)
	}

	// Check that band shading changed pixels between upper and lower band relative to bare chart.
	bandChanged := 0
	for k := len(pts) / 3; k < len(pts)*2/3; k++ {
		pt := pts[k]
		if pt.Stdev <= 0 {
			continue
		}
		bx := int(chartLeft(a) + m.v.x(pt.Idx, m.w, len(m.bars)))
		yHi := int(chartTop(a) + m.y(pt.VWAP+0.5*d.BandMult*pt.Stdev))
		yLo := int(chartTop(a) + m.y(pt.VWAP-0.5*d.BandMult*pt.Stdev))
		for _, by := range []int{yHi, yLo} {
			if bare.RGBAAt(bx, by) != img.RGBAAt(bx, by) {
				bandChanged++
			}
		}
	}
	if bandChanged == 0 {
		t.Fatal("expected ±1σ band shading pixels to differ from bare chart")
	}

	// Check price axis tag at latest VWAP value.
	lastVWAP := pts[len(pts)-1].VWAP
	axisX := chartLeft(a) + a.plotW + 2
	axisY := chartTop(a) + m.y(lastVWAP)
	tagPx := countPixels(img, ui.Rect{X: axisX, Y: axisY - 10, W: axisW - 4, H: 20}, func(c color.RGBA) bool {
		return near8(c, col, 40)
	})
	if tagPx < 50 {
		t.Fatalf("expected AVWAP price pill on axis near y=%.1f, got %d pixels", axisY, tagPx)
	}

	// Save screenshot if requested.
	shot(t, tt, "avwap-selected-dark")

	// 4. Deselect by clicking empty area, then re-select by clicking mid-curve!
	clickPlot(tt, a, 20, 20)
	if a.sel != 0 {
		t.Fatalf("clicking empty plot did not deselect: sel=%d", a.sel)
	}
	clickPlot(tt, a, m.v.x(midPt.Idx, m.w, len(m.bars)), m.y(midPt.VWAP))
	if a.sel != d.ID {
		t.Fatalf("clicking on AVWAP curve did not select it: sel=%d want %d", a.sel, d.ID)
	}

	// 5. Drag anchor handle right by 10 bars; verify Pts[0].T and VWAP update live.
	tt.Advance(time.Second)
	gx, gy, ok := avwapAnchorXY(m, &d)
	if !ok {
		t.Fatal("avwapAnchorXY returned !ok")
	}
	dragPlot(tt, a, gx, gy, 10*m.v.spacing, 0)
	moved := cloneDrawing(drawings(a)[0])
	if moved.Pts[0].T != m.bars[anchorBar+10].T {
		t.Fatalf("dragging anchor 10 bars right: T=%d, want %d", moved.Pts[0].T, m.bars[anchorBar+10].T)
	}
	_, ptsMoved := computeAnchoredVWAP(m.bars, moved.Pts[0].T)
	if len(ptsMoved) == 0 || ptsMoved[len(ptsMoved)-1].VWAP == lastVWAP {
		t.Fatalf("expected VWAP to recompute after drag: before=%v after=%+v", lastVWAP, ptsMoved)
	}

	// Also verify dragging the curve body itself shifts the anchor horizontally.
	tt.Advance(time.Second)
	midMoved := ptsMoved[len(ptsMoved)/2]
	dragPlot(tt, a, m.v.x(midMoved.Idx, m.w, len(m.bars)), m.y(midMoved.VWAP), -5*m.v.spacing, 0)
	moved = cloneDrawing(drawings(a)[0])
	if moved.Pts[0].T != m.bars[anchorBar+5].T {
		t.Fatalf("dragging curve 5 bars left: T=%d, want %d", moved.Pts[0].T, m.bars[anchorBar+5].T)
	}

	// 6. Floating bar band multiplier quick switch + Drawing Settings dialog.
	click(t, tt, "画线标准差")
	click(t, tt, "关闭")
	if got := drawings(a)[0].BandMult; got != 0 {
		t.Fatalf("floating bar 关闭: BandMult = %v, want 0", got)
	}

	click(t, tt, "画线设置")
	if !a.drawDialog {
		t.Fatal("画线设置 did not open dialog")
	}
	click(t, tt, "标准差倍数")
	click(t, tt, "2σ")
	if got := drawings(a)[0].BandMult; got != 2 {
		t.Fatalf("dialog 2σ live preview: BandMult = %v, want 2", got)
	}
	shot(t, tt, "avwap-dialog-dark")
	click(t, tt, "确认")
	if a.drawDialog || drawings(a)[0].BandMult != 2 {
		t.Fatalf("after 确认: dialog=%v BandMult=%v", a.drawDialog, drawings(a)[0].BandMult)
	}

	// Opening settings and confirming without edits must leave state and undo untouched.
	beforeSnap := cloneDrawings(drawings(a))
	undoCount := len(a.undo)
	a.openDrawing(drawings(a)[0].ID)
	for tab := range drawTabs("avwap") {
		a.drawTab = tab
		tt.Frame()
		tt.Frame()
	}
	click(t, tt, "确认")
	if !reflect.DeepEqual(drawings(a), beforeSnap) || len(a.undo) != undoCount {
		t.Fatalf("unchanged settings confirmation modified drawing or undo: undo %d->%d", undoCount, len(a.undo))
	}

	// 7. JSON persistence round-trip via loadSettings.
	saved := loadSettings(a.file)
	if got := saved.Drawings["BTCUSDT"]; len(got) != 1 || got[0].Kind != "avwap" || got[0].BandMult != 2 || got[0].Pts[0].T != moved.Pts[0].T {
		t.Fatalf("persisted AVWAP mismatch: %+v", got)
	}

	// 8. Favorites bar integration: star "锚定 VWAP" and pick it from Favorites bar.
	a.toggleFav("avwap")
	tt.Frame()
	tt.Frame()
	if !slices.Contains(a.set.FavTools, "avwap") {
		t.Fatalf("avwap not in FavTools: %v", a.set.FavTools)
	}
	click(t, tt, "常用 锚定 VWAP")
	if a.tool != "avwap" {
		t.Fatalf("clicking fav bar AVWAP: tool=%q", a.tool)
	}
	a.pickTool("")
	tt.Frame()

	// 9. Object Tree lists AVWAP with its latest VWAP summary.
	click(t, tt, "对象树")
	if !a.treeOpen {
		t.Fatal("对象树 did not open")
	}
	texts := tt.Texts()
	hasName, hasVWAP := false, false
	for _, s := range texts {
		if s == "锚定 VWAP" {
			hasName = true
		}
		if strings.HasPrefix(s, "VWAP ") {
			hasVWAP = true
		}
	}
	if !hasName || !hasVWAP {
		t.Fatalf("Object Tree missing AVWAP row/summary: hasName=%v hasVWAP=%v texts=%v", hasName, hasVWAP, texts)
	}
	shot(t, tt, "avwap-objtree-dark")
	a.treeOpen = false
	tt.Frame()

	// 10. English mode: zero Chinese in rail, bar, settings tabs, and Object Tree.
	lang.Set("en")
	a.publishUI()
	t.Cleanup(func() { lang.Set("") })
	a.sel = drawings(a)[0].ID
	tt.Frame()
	tt.Frame()
	checkNoHan := func(where string) {
		t.Helper()
		for _, s := range tt.Texts() {
			if han(s) {
				t.Errorf("English %s leaked Chinese: %q", where, s)
			}
		}
	}
	if _, ok := tt.Find("Anchored VWAP"); !ok {
		t.Fatal("English rail missing Anchored VWAP")
	}
	checkNoHan("chart & floating bar")
	a.openDrawing(a.sel)
	for tab := range drawTabs("avwap") {
		a.drawTab = tab
		tt.Frame()
		tt.Frame()
		checkNoHan("settings tab " + lang.T(drawTabs("avwap")[tab]))
	}
	a.closeDrawing(false)
	a.openTree()
	tt.Frame()
	tt.Frame()
	checkNoHan("object tree")
	a.treeOpen = false

	// Save a clean light-theme English shot too if CANDLE_SHOTS is set.
	if os.Getenv("CANDLE_SHOTS") != "" {
		a2 := testApp()
		a2.view.spacing = 10
		a2.set.DrawTools = true
		b := a2.bars
		n := len(b)
		d2 := builtinDrawing("avwap")
		d2.ID = 1
		d2.Pts = []point{{T: b[n-55].T, P: (b[n-55].H + b[n-55].L + b[n-55].C) / 3}}
		d2.BandMult = 2
		a2.set.Drawings = map[string][]drawing{"BTCUSDT": {d2}}
		a2.sel = 1
		tt2 := newTester(a2, false)
		tt2.Frame()
		tt2.Frame()
		shot(t, tt2, "avwap-light-en")
	}
}
