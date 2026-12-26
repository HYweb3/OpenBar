package main

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func doubleClickPane(tt *ui.Tester, cl *cell, x, y float32) {
	tt.Advance(time.Second)
	p := testPoint(cl.bounds.X+x, cl.bounds.Y+y)
	tt.ClickAt(p)
	tt.ClickCount(p, 2)
	tt.Frame()
	tt.Frame()
}

func TestPaneFocusMainRestoresSettingsAndView(t *testing.T) {
	a := withIndicators("ma", "macd", "rsi")
	a.indicators[1].Height, a.indicators[2].Height = 0.23, 0.17
	a.indicators[2].Hidden = true
	a.indicators[1].HideOn = []string{"1d"}
	tt := newTester(a, true)
	a.view = view{spacing: 11, offset: -20}
	a.scale = prices{manual: true, lo: 70000, hi: 90000}
	for _, ind := range a.indicators[1:] {
		a.paneViews[ind.ID].scale = prices{manual: true, lo: -50, hi: 150}
	}
	tt.Frame()
	view, scale, mainH := a.view, a.scale, a.plotH
	_, panes := a.layout(a.boxH - timeH)
	settings, _ := json.Marshal(a.cell.saved())
	doubleClickPane(tt, a.cell, 450, 180)
	if a.plotH != a.boxH-timeH || a.view != view || a.scale != scale {
		t.Fatalf("main focus: height %v, view %+v, scale %+v", a.plotH, a.view, a.scale)
	}
	if _, ok := tt.Find("MACD 12 26 9"); ok {
		t.Fatal("main focus still shows the MACD legend")
	}
	for _, ind := range a.indicators[1:] {
		if a.paneViews[ind.ID].scale != (prices{manual: true, lo: -50, hi: 150}) {
			t.Fatal("main focus changed an indicator scale")
		}
	}
	got, _ := json.Marshal(a.cell.saved())
	if string(got) != string(settings) {
		t.Fatal("temporary focus changed saved indicator settings")
	}
	tt.ClickCount(testPoint(a.bounds.X+450, a.bounds.Y+180), 3)
	tt.Frame()
	if a.plotH != a.boxH-timeH {
		t.Fatal("the third click restored the pane")
	}
	doubleClickPane(tt, a.cell, 450, 180)
	_, restored := a.layout(a.boxH - timeH)
	if a.plotH != mainH || !slices.Equal(restored, panes) || a.view != view || a.scale != scale {
		t.Fatalf("restore lost layout/view/scale: %v, %v, %+v, %+v", a.plotH, restored, a.view, a.scale)
	}
	got, _ = json.Marshal(a.cell.saved())
	if string(got) != string(settings) {
		t.Fatal("restoration changed saved settings")
	}
}

func TestPaneFocusIndicatorRenderingAndInput(t *testing.T) {
	for _, cache := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "retained"}[cache], func(t *testing.T) {
			testChartCanvas = cache
			defer func() { testChartCanvas = false }()
			a := withIndicators("ma", "macd", "rsi")
			tt := newTester(a, true)
			_, original := a.layout(a.boxH - timeH)
			mainH, view := a.plotH, a.view
			a.scale = prices{manual: true, lo: 70000, hi: 90000}
			mainScale := a.scale
			id := a.indicators[1].ID
			pv := a.paneViews[id]
			pv.scale = prices{manual: true, lo: -500, hi: 500}
			tt.Frame()
			doubleClickPane(tt, a.cell, 450, original[0].y+original[0].h/2)
			if a.plotH != 0 || pv.ax.h != a.boxH-timeH || a.view != view || a.scale != mainScale || !pv.scale.manual {
				t.Fatalf("indicator focus: height %v, axis %+v, view %+v, scale %+v", a.plotH, pv.ax, a.view, pv.scale)
			}
			if _, ok := tt.Find("MA 5"); ok {
				t.Fatal("main overlay legend interferes with the focused pane")
			}
			if _, ok := tt.Find("MACD 12 26 9"); !ok {
				t.Fatal("focused indicator legend is missing")
			}
			if _, ok := tt.Find("RSI 14"); ok {
				t.Fatal("another indicator legend remains visible")
			}
			tt.ClickCount(testPoint(a.bounds.X+450, a.bounds.Y+180), 3)
			tt.Frame()
			if a.plotH != 0 {
				t.Fatal("third click restored the focused indicator")
			}
			img := tt.Image()
			plot := ui.Rect{X: a.bounds.X + 330, Y: a.bounds.Y + 30, W: a.plotW - 360, H: a.boxH - timeH - 60}
			if countPixels(img, plot, green)+countPixels(img, plot, red) < 100 {
				t.Fatal("maximized MACD bars are missing")
			}
			if ink := inkBox(img, ui.Rect{X: a.bounds.X, Y: a.bounds.Y + a.boxH - timeH + 2, W: a.plotW, H: timeH - 4}); ink[0] < 300 {
				t.Fatalf("focused pane lost its time axis: %v", ink)
			}
			p := testPoint(a.bounds.X+450, a.bounds.Y+180)
			tt.MoveTo(p)
			tt.Frame()
			tt.Frame()
			if a.cross.from != a.cell || !math.IsNaN(a.cross.price) {
				t.Fatal("focused indicator crosshair reports a main-chart price")
			}
			axisPoint := testPoint(a.bounds.X+a.plotW+30, a.bounds.Y+180)
			tt.MoveTo(testPoint(p.X, a.bounds.Y+1))
			tt.Frame()
			if tt.Cursor() == mygostyle.CursorResizeRow {
				t.Fatal("focused pane has a phantom top separator")
			}
			tt.MoveTo(axisPoint)
			tt.Frame()
			if tt.Cursor() != mygostyle.CursorResizeNS {
				t.Fatal("focused pane axis has the wrong cursor")
			}
			before := pv.scale
			tt.Scroll(axisPoint, 0, notch)
			tt.Frame()
			if pv.scale == before || a.scale != mainScale || a.view != view {
				t.Fatal("focused pane axis did not scale only its pane")
			}
			lo := pv.scale.lo
			tt.Advance(time.Second)
			tt.Press(p, 0)
			tt.MoveTo(testPoint(p.X, p.Y+20))
			tt.Release(testPoint(p.X, p.Y+20))
			tt.Frame()
			if pv.scale.lo <= lo || a.scale != mainScale || a.view != view || a.plotH != 0 {
				t.Fatal("dragging the focused pane did not pan only its prices")
			}
			doubleClickPane(tt, a.cell, a.plotW+30, 180)
			if pv.scale.manual || a.plotH != 0 || a.view != view {
				t.Fatal("axis double click did not reset only the focused scale")
			}
			doubleClickPane(tt, a.cell, 450, 180)
			_, restored := a.layout(a.boxH - timeH)
			if a.plotH != mainH || !slices.Equal(original, restored) || a.scale != mainScale || a.view != view {
				t.Fatal("indicator restore changed layout or main view/scale")
			}
		})
	}
}

func TestPaneFocusDailyDoubleClickAndMenu(t *testing.T) {
	a, tt := dailyApp(t)
	k, _ := kindOf("macd")
	a.addIndicator(k)
	tt.Frame()
	tt.Frame()
	if a.set.Chart.ClickIntraday {
		t.Fatal("legacy single-click intraday is enabled by default")
	}
	mainH := a.plotH
	i := len(a.bars) - 10
	x := a.view.x(i, a.plotW, len(a.bars))
	y := a.shown.y(a.bars[i].C, a.axis)
	doubleClickPane(tt, a.cell, x, y)
	if a.intra != nil || a.plotH != a.boxH-timeH {
		t.Fatal("daily candle double click did not maximize without opening intraday")
	}
	doubleClickPane(tt, a.cell, x, 180)
	if a.intra != nil || a.plotH != mainH {
		t.Fatal("daily double click did not restore")
	}
	openDayFromMenu(t, tt, a, i)
	if a.intra == nil || a.intra.days[a.intra.last].T != a.bars[i].T {
		t.Fatal("daily context menu opened a different day")
	}
	click(t, tt, "关闭分时")
	a.set.Chart.RightBars = 20
	a.view.offset = a.home()
	tt.Frame()
	x = a.view.x(len(a.bars)+2, a.plotW, len(a.bars))
	doubleClickPane(tt, a.cell, x, 180)
	if a.intra != nil || a.plotH != a.boxH-timeH {
		t.Fatal("daily future column did not maximize")
	}
}

func TestPaneFocusResetShortcutAndRebind(t *testing.T) {
	a := withIndicators("macd", "rsi")
	a.file = t.TempDir() + "/settings.json"
	tt := newTester(a, true)
	_, panes := a.layout(a.boxH - timeH)
	doubleClickPane(tt, a.cell, 450, panes[0].y+panes[0].h/2)
	dirty := func() {
		a.view = view{spacing: 16, offset: -25}
		a.scale = prices{manual: true, lo: 70000, hi: 90000}
		for _, pv := range a.paneViews {
			pv.scale = prices{manual: true, lo: -100, hi: 200}
		}
		a.glide = glide{zoom: 1, last: a.view, at: tt.Now()}
	}
	check := func() {
		t.Helper()
		if a.view != (view{spacing: defaultView().spacing, offset: a.home()}) || a.scale.manual || a.glide.moving() || a.plotH != 0 {
			t.Fatalf("reset changed focus or failed: %+v, %+v, %+v, height %v", a.view, a.scale, a.glide, a.plotH)
		}
		for _, pv := range a.paneViews {
			if pv.scale.manual {
				t.Fatal("reset left an indicator scale manual")
			}
		}
	}
	dirty()
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	check()
	tt.RightClickAt(testPoint(a.bounds.X+450, a.bounds.Y+180))
	resetItem := tt.SystemMenu().Items[0]
	if resetItem.Label != "重置图表" || resetItem.Accelerator != commands[cmdResetChart].def.Accelerator() {
		t.Fatalf("default reset menu shortcut: %+v", resetItem)
	}
	tt.CloseMenu()
	openKeysPage(t, tt)
	record(t, tt, a, cmdResetChart, altJ)
	click(t, tt, lang.T("确认"))
	dirty()
	tt.Key(ui.Cmd, ui.KeyR)
	if a.view.spacing != 16 || !a.scale.manual {
		t.Fatal("old reset shortcut still runs after rebinding")
	}
	tt.Key(altJ.Mods, altJ.Key)
	tt.Frame()
	check()
	tt.RightClickAt(testPoint(a.bounds.X+450, a.bounds.Y+180))
	if !slices.Contains(tt.Menu(), "重置图表") {
		t.Fatal("reset menu item is missing")
	}
	resetItem = tt.SystemMenu().Items[0]
	if resetItem.Accelerator != altJ.Accelerator() {
		t.Fatalf("rebound reset menu shortcut: %+v", resetItem)
	}
	if err := tt.ChooseMenuItem("重置图表"); err != nil {
		t.Fatal(err)
	}
	doubleClickPane(tt, a.cell, 450, 180)
	dirty()
	tt.Key(altJ.Mods, altJ.Key)
	tt.Frame()
	if a.scale.manual || a.view.spacing != defaultView().spacing || a.plotH == 0 || a.glide.moving() {
		t.Fatal("rebound reset did not work in the normal layout")
	}
	tt.MoveTo(testPoint(a.bounds.X+a.plotW/2, a.bounds.Y+a.boxH-zoomBarB-zoomChip/2))
	tt.Frame()
	if err := tt.Hover("重置图表"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText(a.tip(lang.T("重置图表"), cmdResetChart)) {
		t.Fatalf("reset button tooltip does not show the rebound shortcut: %v", tt.Texts())
	}
}

func TestPaneFocusInputPrecedence(t *testing.T) {
	for name, mods := range map[string]ui.Modifiers{"command": ui.Cmd, "alt": ui.Alt, "shift": ui.Shift} {
		t.Run(name, func(t *testing.T) {
			a := withIndicators("macd")
			tt := newTester(a, true)
			mainH := a.plotH
			tt.HoldModifiers(mods)
			p := testPoint(a.bounds.X+450, a.bounds.Y+180)
			tt.ClickAt(p)
			tt.PressButton(p, 0, 2)
			tt.ReleaseButton(p, 0)
			tt.HoldModifiers(0)
			if a.plotH != mainH {
				t.Fatal("modified double click maximized a pane")
			}
		})
	}
	t.Run("tool", func(t *testing.T) {
		a := withIndicators("macd")
		tt := newTester(a, true)
		mainH := a.plotH
		clickTool(t, tt, "趋势线")
		doubleClickPane(tt, a.cell, 450, 180)
		if a.plotH != mainH || len(drawings(a)) == 0 && a.creating == nil {
			t.Fatal("drawing tool lost precedence")
		}
	})
	t.Run("drawing", func(t *testing.T) {
		a := withIndicators("macd")
		tt := newTester(a, true)
		mainH := a.plotH
		clickTool(t, tt, "趋势线")
		clickPlot(tt, a, 300, 250)
		clickPlot(tt, a, 600, 150)
		doubleClickPane(tt, a.cell, 450, 200)
		if !a.drawDialog || a.plotH != mainH {
			t.Fatal("drawing double click lost its settings action")
		}
	})
	t.Run("separator", func(t *testing.T) {
		a := withIndicators("macd")
		tt := newTester(a, true)
		mainH := a.plotH
		doubleClickPane(tt, a.cell, 450, mainH)
		if a.plotH != mainH {
			t.Fatal("separator double click maximized a pane")
		}
	})
	t.Run("replay", func(t *testing.T) {
		a := withIndicators("macd")
		tt := newTester(a, true)
		mainH := a.plotH
		a.startPicking()
		tt.Frame()
		tt.ClickCount(testPoint(a.bounds.X+450, a.bounds.Y+180), 2)
		tt.Frame()
		if a.replay.picking || !a.replay.active || a.plotH != mainH {
			t.Fatal("replay picking lost precedence")
		}
	})
}

func TestPaneFocusInvalidTargetRestores(t *testing.T) {
	for _, action := range []string{"interval", "deleted", "overlay", "unknown"} {
		t.Run(action, func(t *testing.T) {
			a := withIndicators("macd", "rsi")
			tt := newTester(a, true)
			_, panes := a.layout(a.boxH - timeH)
			doubleClickPane(tt, a.cell, 450, panes[0].y+panes[0].h/2)
			switch action {
			case "interval":
				a.indicators[0].HideOn = []string{a.currentInterval()}
			case "deleted":
				a.deleteIndicator(a.indicators[0].ID)
			case "overlay":
				a.indicators[0].Kind = "ma"
			case "unknown":
				target := paneTarget(9999)
				a.paneFocus = &target
			}
			a.refreshIndicator()
			a.publishUI()
			tt.Frame()
			tt.Frame()
			if a.plotH <= 0 || a.paneFocus != nil {
				t.Fatal("invalid focused target stranded the chart")
			}
			if _, ok := tt.Find("RSI 14"); !ok {
				t.Fatal("remaining pane did not reappear")
			}
		})
	}
}

func TestPaneFocusCellIsolation(t *testing.T) {
	a := withIndicators("macd")
	a.setLayout("2h")
	for _, cl := range a.cells {
		cl.loading, cl.bars = false, fakeBars(600, 3_600_000)
	}
	tt := newTester(a, true)
	first, second := a.cells[0], a.cells[1]
	otherH, otherView, otherSettings := second.plotH, second.view, second.saved()
	doubleClickPane(tt, first, 300, 150)
	if first.plotH != first.boxH-timeH || second.plotH != otherH || second.view != otherView || !reflect.DeepEqual(second.saved(), otherSettings) {
		t.Fatal("main focus affected another cell")
	}
	doubleClickPane(tt, second, 300, otherH+(second.boxH-timeH-otherH)/2)
	if second.plotH != 0 || first.plotH != first.boxH-timeH {
		t.Fatal("each cell did not retain its own focus")
	}
	firstView := first.view
	second.view = view{spacing: 16, offset: -20}
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	if second.view.spacing != defaultView().spacing || first.view != firstView || first.plotH != first.boxH-timeH || second.plotH != 0 {
		t.Fatal("active-cell reset changed another cell or focus")
	}
	doubleClickPane(tt, first, 300, 150)
	if first.plotH == first.boxH-timeH || second.plotH != 0 {
		t.Fatal("restoration affected another cell")
	}
}

func TestPaneFocusShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	a := withIndicators("ma", "macd", "rsi")
	tt := newTester(a, true)
	shot(t, tt, "pane-focus-normal")
	doubleClickPane(tt, a.cell, 450, 180)
	shot(t, tt, "pane-focus-main")
	doubleClickPane(tt, a.cell, 450, 180)
	_, panes := a.layout(a.boxH - timeH)
	doubleClickPane(tt, a.cell, 450, panes[0].y+panes[0].h/2)
	shot(t, tt, "pane-focus-indicator")
	doubleClickPane(tt, a.cell, 450, 180)
	shot(t, tt, "pane-focus-restored")
}

// 双击图表 set to 重置图表 does what a double click did before panes were
// maximized (#215): it resets the view, or opens a day's minutes. A pane
// maximized when the setting changed can still be restored.
func TestDoubleClickResetsWhenSet(t *testing.T) {
	a := withIndicators("macd")
	a.file = t.TempDir() + "/settings.json"
	tt := newTester(a, true)
	mainH := a.plotH
	_, panes := a.layout(a.boxH - timeH)
	doubleClickPane(tt, a.cell, 450, 180)
	if a.plotH == mainH {
		t.Fatal("a double click does not maximize by default")
	}

	openSettings(t, tt, "K线")
	tt.Scroll(testPoint(700, 500), 0, 600) // the last on the page
	tt.Frame()
	click(t, tt, "最大化或还原窗格")
	click(t, tt, "重置图表（日线打开分时）")
	click(t, tt, "确认")
	if got := loadSettings(a.file).Chart.DoubleClick; got != "reset" {
		t.Fatalf("saved %q", got)
	}
	doubleClickPane(tt, a.cell, 450, 180)
	if a.plotH != mainH {
		t.Fatal("the pane maximized before stays so")
	}

	for name, y := range map[string]float32{"main": 180, "indicator": panes[0].y + panes[0].h/2, "time axis": a.boxH - timeH/2} {
		a.view, a.scale = view{spacing: 16, offset: -25}, prices{manual: true, lo: 70000, hi: 90000}
		tt.Frame()
		doubleClickPane(tt, a.cell, 450, y)
		if a.view != (view{spacing: defaultView().spacing, offset: a.home()}) || a.scale.manual || a.plotH != mainH {
			t.Fatalf("%s: view %+v, scale %+v, height %v", name, a.view, a.scale, a.plotH)
		}
	}

	a, tt = dailyApp(t)
	a.set.Chart.DoubleClick = "reset"
	i := len(a.bars) - 10
	doubleClickPane(tt, a.cell, a.view.x(i, a.plotW, len(a.bars)), 180)
	if a.intra == nil || a.intra.days[a.intra.last].T != a.bars[i].T {
		t.Fatal("a double click on a day did not open its minutes")
	}
}
