package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"candle/lang"

	"github.com/egoist/mygo/ui"
)

func TestDrawingRemembersToolbarStyleByKind(t *testing.T) {
	a, tt := drawingWidthApp(t, true, "zh-CN")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	drawingWidthChoose(t, a, tt, 4)
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("画线线型"))
	click(t, tt, lang.T("虚线"))
	want := styleOf(*a.selected())
	clickTool(t, tt, lang.T("趋势线"))
	clickPlot(tt, a, 400, 350)
	clickPlot(tt, a, 650, 250)
	got := a.selected()
	if got == nil || !reflect.DeepEqual(styleOf(*got), want) {
		t.Fatalf("next trend line style = %+v, want %+v", got, want)
	}
	if next := a.newDrawing("path", 99, 0); next.Width != 2 || next.Color.set() || next.Style != lineSolid {
		t.Fatalf("trend style leaked to path: %+v", next)
	}
	b := testAppFrom(loadSettings(a.file))
	if next := b.newDrawing("trend", 100, 2); !reflect.DeepEqual(styleOf(next), want) {
		t.Fatalf("reloaded trend style = %+v, want %+v", styleOf(next), want)
	}
}

func TestDrawingRemembersConfirmedDialogStyle(t *testing.T) {
	a, tt := drawingWidthApp(t, false, "zh-CN")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	click(t, tt, lang.T("画线设置"))
	click(t, tt, lang.T("向左延伸"))
	click(t, tt, lang.T("确认"))
	if next := a.newDrawing("trend", 99, 2); !next.ExtL {
		t.Fatal("confirmed line style was not remembered")
	}
	click(t, tt, lang.T("画线设置"))
	click(t, tt, lang.T("向左延伸"))
	openDrawingColors(t, tt, lang.F("%s颜色", lang.T("线条")))
	click(t, tt, "#000000")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("取消"))
	if next := a.newDrawing("trend", 100, 2); !next.ExtL || next.Color.set() {
		t.Fatalf("cancelled preview replaced remembered style: %+v", next)
	}
	if next := testAppFrom(loadSettings(a.file)).newDrawing("trend", 101, 2); !next.ExtL || next.Color.set() {
		t.Fatalf("saved style includes cancelled preview: %+v", next)
	}
}

func TestDrawingRemembersPathEndpoints(t *testing.T) {
	a, tt := pathEndpointApp(t, true)
	choosePathEndpoint(t, tt, "起点", true)
	choosePathEndpoint(t, tt, "终点", false)
	drawingWidthChoose(t, a, tt, 3)
	press(tt, 0, ui.KeyEscape)
	clickTool(t, tt, lang.T("路径"))
	clickPlot(tt, a, 300, 400)
	clickPlot(tt, a, 500, 350)
	press(tt, 0, ui.KeyEnter)
	d := a.selected()
	if d == nil || d.Kind != "path" || !d.StartHead.on(false) || d.EndHead.on(true) || d.Width != 3 {
		t.Fatalf("new path lost last endpoints or width: %+v", d)
	}
	if next := testAppFrom(loadSettings(a.file)).newDrawing("path", 99, 3); !next.StartHead.on(false) || next.EndHead.on(true) || next.Width != 3 {
		t.Fatalf("reloaded path lost last endpoints or width: %+v", next)
	}
}

func TestDrawingCoordinatesDoNotReplaceRememberedStyle(t *testing.T) {
	a, tt := drawingWidthApp(t, true, "zh-CN")
	a.set.DrawDefaults = map[string]drawing{"trend": {Kind: "trend", Width: 4}}
	a.openDrawing(a.sel)
	tt.Frame()
	tt.Frame()
	d := a.drawingByID(a.drawEdit)
	d.Pts[0].P += 100
	a.closeDrawing(true)
	if next := a.newDrawing("trend", 99, 2); next.Width != 4 {
		t.Fatalf("coordinate-only edit replaced last style with old drawing: %+v", next)
	}
}

func TestDrawingRememberedStyleOmitsObjectState(t *testing.T) {
	a := testApp()
	d := builtinDrawing("fib")
	d.ID, d.Locked, d.Hidden, d.Behind, d.Text = 7, true, true, true, "annotation"
	d.Pts = []point{{T: 100, P: 10}, {T: 200, P: 20}}
	d.Color, d.Width = hx("#F2364580"), 4
	a.rememberDrawingStyle(&d)
	d.Levels[0].V = 99
	next := a.newDrawing("fib", 8, 2)
	if next.ID != 8 || next.Locked || next.Hidden || next.Behind || next.Text != "" || next.Pts[0] != (point{}) || next.Color != hx("#F2364580") || next.Width != 4 || next.Levels[0].V == 99 {
		t.Fatalf("remembered style retained object state or shared levels: %+v", next)
	}
}
