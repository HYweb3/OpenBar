package main

import (
	"math"
	"os"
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

func TestMapperTimes(t *testing.T) {
	const h = 3_600_000
	bars := fakeBars(10, h)
	m := mapper{bars: bars, iv: h}
	for _, f := range []float64{0, 3, 9, 12, -4} {
		if got := m.idx(m.timeAt(f)); math.Abs(got-f) > 1e-9 {
			t.Errorf("idx(timeAt(%v)) = %v", f, got)
		}
	}
	if got := m.timeAt(12); got != bars[9].T+3*h {
		t.Errorf("three bars past the newest: %d, want %d", got, bars[9].T+3*h)
	}
	// An hourly anchor on a daily chart sits inside its day.
	days := fakeBars(5, 86_400_000)
	md := mapper{bars: days, iv: 86_400_000}
	if got := md.idx(days[2].T + 6*h); math.Abs(got-2.25) > 1e-9 {
		t.Errorf("06:00 into the third day is bar %v, want 2.25", got)
	}
}

func TestSnapMagnet(t *testing.T) {
	bars := []market.Bar{{T: 0, O: 100, H: 110, L: 90, C: 105}, {T: 60_000, O: 105, H: 120, L: 100, C: 115}}
	m := mapper{v: view{spacing: 20, offset: 0}, w: 200, h: 400, bars: bars, iv: 60_000,
		sc: prices{lo: 80, hi: 130}, ax: axis{h: 400, top: 0, bottom: 1}}
	x := m.v.x(1, m.w, 2) + 3
	y := m.y(118.5) // 4 DIPs from the high
	if got := m.snap(x, y, magnet{strength: magnetWeak}); got != (point{T: 60_000, P: 120}) {
		t.Fatalf("near the high: %+v", got)
	}
	if got := m.snap(x, y, magnet{}); got.T != 60_000 || math.Abs(got.P-118.5) > 1e-4 {
		t.Fatalf("without the magnet: %+v", got)
	}
	if got := m.snap(x, m.y(85), magnet{strength: magnetWeak}); math.Abs(got.P-85) > 1e-4 { // float32 DIPs
		t.Fatalf("far from every price the magnet took it to %v", got.P)
	}
}

// win is where x, y of the plot is in a test window.
func win(a *application, x, y float32) (float32, float32) {
	return chartLeft(a) + x, chartTop(a) + y
}

func drawApp(t *testing.T) (*application, *ui.Tester) {
	a := testApp()
	a.set.Magnet = false
	tt := newTester(a, true)
	return a, tt
}

func clickPlot(tt *ui.Tester, a *application, x, y float32) {
	wx, wy := win(a, x, y)
	tt.MoveTo(testPoint(wx, wy))
	tt.Frame()
	tt.ClickAt(testPoint(wx, wy))
	tt.Frame()
	tt.Frame()
}

func drawings(a *application) []drawing { return a.set.Drawings[a.symbol] }

// feedPlot hands ev, at x, y of the plot, to the active chart as the
// window would, and lays a frame out.
func feedPlot(tt *ui.Tester, a *application, ev ui.PointerEvent) {
	a.onCell(a.activeCell(), func() bool { return a.chartInput(ev) })
	tt.Frame()
}

// clickWith clicks x, y of the plot with mods held, after moving there.
func clickWith(tt *ui.Tester, a *application, mods ui.Modifiers, x, y float32) {

	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerMove, X: x, Y: y, Button: -1, Mods: mods})
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerPress, X: x, Y: y, Clicks: 1, Mods: mods})
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerRelease, X: x, Y: y, Mods: mods})
}

// Shift holds a line being drawn, and an end of one dragged, across, down
// or at 45° on the screen from its other point, whichever is nearest, as
// TradingView's; a channel's first line too. Off a drawing's grips, Shift
// and a press still measure.
func TestShiftHoldsTheAngle(t *testing.T) {
	a, tt := drawApp(t)
	draw := func(kind string, mods ui.Modifiers, pts ...[2]float32) drawing {
		t.Helper()
		a.pickTool(kind)
		for i, p := range pts {
			clickWith(tt, a, map[bool]ui.Modifiers{true: 0, false: mods}[i == 0], p[0], p[1])
		}
		ds := drawings(a)
		if len(ds) == 0 || a.creating != nil || ds[len(ds)-1].Kind != kind {
			t.Fatalf("drawing %s left %+v", kind, ds)
		}
		return cloneDrawing(ds[len(ds)-1])
	}
	m := a.mapper()
	if d := draw("trend", 0, [2]float32{300, 300}, [2]float32{460, 330}); d.Pts[1].P == d.Pts[0].P {
		t.Fatal("held across without Shift")
	}
	if d := draw("trend", ui.Shift, [2]float32{300, 300}, [2]float32{460, 330}); d.Pts[1] != (point{T: m.snap(460, 330, magnet{}).T, P: d.Pts[0].P}) {
		t.Errorf("near across: %+v", d.Pts)
	}
	if d := draw("ray", ui.Shift, [2]float32{300, 300}, [2]float32{320, 140}); d.Pts[1].T != d.Pts[0].T || math.Abs(float64(m.y(d.Pts[1].P)-140)) > 0.01 {
		t.Errorf("near down: %+v", d.Pts)
	}
	diagonal := func(d drawing) bool {
		x0, y0 := m.xy(d.Pts[0])
		x1, y1 := m.xy(d.Pts[1])
		return x1-x0 > 50 && math.Abs(float64((x1-x0)-(y0-y1))) < 0.01
	}
	d := draw("trend", ui.Shift, [2]float32{300, 300}, [2]float32{420, 196})
	if !diagonal(d) || d.Pts[1].T != m.snap(420, 196, magnet{}).T {
		t.Errorf("near 45° up: %+v", d.Pts)
	}
	if c := draw("fib_channel", ui.Shift, [2]float32{300, 300}, [2]float32{440, 288}, [2]float32{400, 380}); c.Pts[1].P != c.Pts[0].P {
		t.Errorf("a Fibonacci channel's first line, near across: %+v", c.Pts)
	}
	// The trend line at 45°, its end dragged with Shift near across: held
	// across, its start where it was, no measure.
	a.sel = d.ID
	tt.Frame()
	x1, y1 := m.xy(d.Pts[1])
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerPress, X: x1, Y: y1, Clicks: 1, Mods: ui.Shift})

	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerMove, X: x1 + 40, Y: y1 + 80, Mods: ui.Shift})
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerMove, X: x1 + 60, Y: y1 + 98, Mods: ui.Shift})
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerRelease, X: x1 + 60, Y: y1 + 98, Mods: ui.Shift})
	got := *a.drawingByID(d.ID)
	if a.ruler.state != rulerOff || got.Pts[0] != d.Pts[0] || got.Pts[1].P != d.Pts[0].P || got.Pts[1].T != m.snap(x1+60, 0, magnet{}).T {
		t.Fatalf("its end dragged with Shift: %+v, from %+v; measure %+v", got.Pts, d.Pts, a.ruler)
	}
	feedPlot(tt, a, ui.PointerEvent{Kind: ui.PointerPress, X: 650, Y: 420, Clicks: 1, Mods: ui.Shift})
	if a.ruler.state != rulerFollows {
		t.Fatalf("Shift and a press off the drawings: %+v", a.ruler)
	}
}

func TestDrawTrendLineByClicks(t *testing.T) {
	a, tt := drawApp(t)
	m := a.mapper()
	want := []point{m.snap(300, 200, magnet{}), m.snap(500, 120, magnet{})}
	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 300, 200)
	if a.creating == nil || len(drawings(a)) != 0 {
		t.Fatal("one click finished a trend line")
	}
	clickPlot(tt, a, 500, 120)
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "trend" || ds[0].Pts[0] != want[0] || ds[0].Pts[1] != want[1] {
		t.Fatalf("drew %+v, want points %+v", ds, want)
	}
	if a.tool != "" || a.creating != nil || a.sel != ds[0].ID {
		t.Fatalf("after drawing: tool %q, creating %v, selected %d", a.tool, a.creating != nil, a.sel)
	}
	if !tt.HasText("删除画线") {
		t.Fatal("no bar for the selected drawing")
	}
	// Beside the bar, across the top of the plot, the pointer reaches the chart.
	clickPlot(tt, a, 20, 20)
	if a.sel != 0 {
		t.Fatal("a click left of the bar did not reach the chart")
	}
	clickPlot(tt, a, 400, 160)
	if a.sel != ds[0].ID {
		t.Fatal("a click on the line did not select it")
	}
	click(t, tt, "删除画线")
	if len(drawings(a)) != 0 {
		t.Fatal("the bar's delete button left the line")
	}
}

func TestDrawingMagnetModifier(t *testing.T) {
	a, tt := drawApp(t)
	m := a.mapper()
	i := len(m.bars) - 25
	x := m.v.x(i, m.w, len(m.bars))
	y := max(m.y(m.bars[i].H)-4, 100)
	wantSnap, wantFree := m.snap(x, y, magnet{strength: magnetWeak}), m.snap(x, y, magnet{})
	if wantSnap == wantFree {
		t.Fatal("test point must distinguish snapping from free placement")
	}
	wx, wy := win(a, x, y)
	clickTool(t, tt, "水平线")
	clickAtWith(tt, ui.Cmd, wx, wy)
	tt.Frame()
	if ds := drawings(a); len(ds) != 1 || ds[0].Pts[0] != wantSnap || a.set.Magnet {
		t.Fatalf("holding Cmd with magnet off drew %+v, want %+v", ds, wantSnap)
	}

	click(t, tt, "磁吸")
	clickTool(t, tt, "水平线")
	clickAtWith(tt, ui.Cmd, wx, wy)
	tt.Frame()
	if ds := drawings(a); len(ds) != 2 || ds[1].Pts[0] != wantFree || !a.set.Magnet {
		t.Fatalf("holding Cmd with magnet on drew %+v, want %+v", ds, wantFree)
	}
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, x, y)
	if ds := drawings(a); len(ds) != 3 || ds[2].Pts[0] != wantSnap {
		t.Fatalf("the next click without Cmd drew %+v, want %+v", ds, wantSnap)
	}

	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 250, 140)
	clickPlot(tt, a, 380, 170)
	ds := drawings(a)
	if len(ds) != 4 {
		t.Fatalf("expected a new trend line, got %d drawings", len(ds))
	}
	x0, y0 := m.xy(ds[3].Pts[0])
	a.drawInput(ui.PointerEvent{Kind: ui.PointerPress, X: x0, Y: y0}, true)

	a.drawInput(ui.PointerEvent{Kind: ui.PointerMove, X: x, Y: y, Mods: ui.Cmd}, true)
	a.drawInput(ui.PointerEvent{Kind: ui.PointerRelease, X: x, Y: y, Mods: ui.Cmd}, true)
	if got := drawings(a)[3].Pts[0]; got != wantFree {
		t.Fatalf("dragging the handle with Cmd placed it at %+v, want %+v", got, wantFree)
	}

	if r, ok := tt.Find("磁吸"); ok {
		tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
		tt.Advance(time.Second)
		shot(t, tt, "drawing-magnet-modifier")
	}
}

func TestDrawRectangleByDragging(t *testing.T) {
	a, tt := drawApp(t)
	m := a.mapper()
	click(t, tt, "矩形")
	x0, y0 := win(a, 200, 150)
	x1, y1 := win(a, 420, 300)
	tt.Press(testPoint(x0, y0), 0)
	tt.MoveTo(testPoint((x0+x1)/2, (y0+y1)/2))
	tt.MoveTo(testPoint(x1, y1))
	tt.Release(testPoint(x1, y1))
	tt.Frame()
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Pts[0] != m.snap(200, 150, magnet{}) || ds[0].Pts[1] != m.snap(420, 300, magnet{}) {
		t.Fatalf("dragged a rectangle: %+v", ds)
	}
	if a.view.offset != a.home() {
		t.Fatalf("drawing panned the chart to %v", a.view.offset)
	}
}

func TestSelectMoveAndDelete(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "hline" {
		t.Fatalf("one click drew %+v", ds)
	}
	price := ds[0].Pts[0].P
	clickPlot(tt, a, 300, 320)
	if a.sel != 0 {
		t.Fatal("a click beside the line kept it selected")
	}
	clickPlot(tt, a, 600, 202)
	if a.sel != ds[0].ID {
		t.Fatal("a click on the line did not select it")
	}
	tt.Advance(time.Second) // not a double click, which edits rather than drags
	x, y := win(a, 600, 201)
	tt.Press(testPoint(x, y), 0)
	tt.MoveTo(testPoint(x+10, y+30))
	tt.MoveTo(testPoint(x+20, y+60))
	tt.Release(testPoint(x+20, y+60))
	tt.Frame()
	m := a.mapper()
	if got, want := drawings(a)[0].Pts[0].P, m.sc.at(m.y(price)+60, m.ax); math.Abs(got-want) > math.Abs(want)*1e-9 {
		t.Fatalf("dragged 60 DIPs down: price %v, want %v", got, want)
	}
	if a.view.offset != a.home() {
		t.Fatal("dragging the line panned the chart")
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(drawings(a)) != 0 || a.sel != 0 {
		t.Fatalf("Delete left %+v", drawings(a))
	}
}

func TestDragAPoint(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "趋势线")
	clickPlot(tt, a, 300, 200)
	clickPlot(tt, a, 500, 120)
	first := drawings(a)[0].Pts[0]
	tt.Advance(time.Second)
	x, y := win(a, 500, 120)
	tt.Press(testPoint(x, y), 0)
	tt.MoveTo(testPoint(x+40, y+40))
	tt.MoveTo(testPoint(x+80, y+80))
	tt.Release(testPoint(x+80, y+80))
	tt.Frame()
	d := drawings(a)[0]
	if d.Pts[0] != first || d.Pts[1] != a.mapper().snap(580, 200, magnet{}) {
		t.Fatalf("dragging the end moved %+v", d.Pts)
	}
}

func TestChannelTakesThreePoints(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "平行通道")
	clickPlot(tt, a, 200, 250)
	clickPlot(tt, a, 500, 150)
	if a.creating == nil {
		t.Fatal("two clicks finished a channel")
	}
	clickPlot(tt, a, 350, 300)
	ds := drawings(a)
	if len(ds) != 1 || len(ds[0].Pts) != 3 {
		t.Fatalf("drew %+v", ds)
	}
	// 300 is 100 below where the first line passes x=350; snapping to bars moves it a little.
	if off := channelOffset(a.mapper(), &ds[0]); math.Abs(float64(off-100)) > 3 {
		t.Fatalf("the second line runs %v DIPs below the first, want 100", off)
	}
}

// Each shape under 矩形 is drawn by its clicks, takes the pointer on its
// outline and not far off it, and dashes as its line style says.
func TestShapeTools(t *testing.T) {
	for _, c := range []struct {
		label  string
		kind   string
		clicks [][2]float32
		on     [2]float32
	}{
		{"旋转矩形", "rotrect", [][2]float32{{250, 300}, {450, 200}, {500, 300}}, [2]float32{350, 250}},
		{"圆形", "circle", [][2]float32{{350, 250}, {450, 250}}, [2]float32{350, 150}},
		{"椭圆", "ellipse", [][2]float32{{250, 150}, {450, 350}}, [2]float32{350, 150}},
		{"三角形", "triangle", [][2]float32{{250, 350}, {450, 350}, {350, 150}}, [2]float32{350, 350}},
		{"曲线", "curve", [][2]float32{{250, 350}, {450, 350}, {350, 150}}, [2]float32{250, 350}},
		{"双曲线", "double_curve", [][2]float32{{200, 300}, {500, 300}, {300, 150}, {400, 400}}, [2]float32{200, 300}},
	} {
		a, tt := drawApp(t)
		clickTool(t, tt, c.label)
		for _, p := range c.clicks {
			clickPlot(tt, a, p[0], p[1])
		}
		ds := drawings(a)
		if len(ds) != 1 || ds[0].Kind != c.kind || len(ds[0].Pts) != len(c.clicks) || a.set.ShapeTool != c.kind {
			t.Fatalf("%s: drew %+v; 矩形's button shows %q", c.label, ds, a.set.ShapeTool)
		}
		m := a.mapper()
		if hit, _ := a.hitDrawing(m, c.on[0], c.on[1]+3); hit == nil {
			t.Errorf("%s: no hit 3 DIPs off its outline", c.label)
		}
		if hit, _ := a.hitDrawing(m, 100, 450); hit != nil {
			t.Errorf("%s: a hit far off it", c.label)
		}
		col := drawColor(&ds[0], paletteFor(true))
		ink := func() int {
			tt.MoveTo(testPoint(1319, 819))
			tt.Frame()
			x, y := win(a, 0, 0)
			return inkIn(tt, ui.Rect{X: x, Y: y, W: 800, H: 600}, col)
		}
		solid := ink()
		click(t, tt, lang.T("画线线型"))
		click(t, tt, lang.T("虚线"))
		if dashed := ink(); drawings(a)[0].Style != lineDashed || dashed >= solid*9/10 {
			t.Errorf("%s: %d pixels solid, %d dashed", c.label, solid, dashed)
		}
	}
}

// A text is written in the bar right away, and typing there deletes letters,
// not the text.
func TestTextIsEditedInPlace(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "文字")
	clickPlot(tt, a, 300, 200)
	tt.Frame()
	tt.Type("止损")
	tt.Frame()
	tt.Frame()
	d := drawings(a)
	if len(d) != 1 || !strings.Contains(d[0].Text, "止损") {
		t.Fatalf("typed into the text: %+v", d)
	}
	n := len([]rune(d[0].Text))
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	tt.Frame()
	if d := drawings(a); len(d) != 1 || len([]rune(d[0].Text)) != n-1 {
		t.Fatalf("Backspace and Delete while typing: %+v", d)
	}
}

func TestEscapeDropsHalfADrawing(t *testing.T) {
	a, tt := drawApp(t)
	click(t, tt, "斐波那契回撤")
	clickPlot(tt, a, 300, 200)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.creating != nil || a.tool != "" || len(drawings(a)) != 0 {
		t.Fatalf("after Escape: creating %v, tool %q, %d drawings", a.creating != nil, a.tool, len(drawings(a)))
	}
}

// Drawings belong to their market and are kept in the settings file.
func TestDrawingsAreKeptByMarket(t *testing.T) {
	a, tt := drawApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	clickTool(t, tt, "垂直线")
	clickPlot(tt, a, 300, 200)
	if s := loadSettings(a.file); len(s.Drawings["BTCUSDT"]) != 1 || s.Drawings["BTCUSDT"][0].Kind != "vline" {
		t.Fatalf("saved %+v", s.Drawings)
	}
	a.open("ETHUSDT", "1h")
	a.loading, a.bars = false, fakeBars(600, 3_600_000)
	tt.Frame()
	tt.Frame()
	if len(drawings(a)) != 0 || a.sel != 0 {
		t.Fatalf("ETH shows BTC's drawings: %+v", drawings(a))
	}
	a2 := newApplication(loadSettings(a.file), a.file, market.Binance{}, func(f func()) { f() })
	if a2.newID() <= a.set.Drawings["BTCUSDT"][0].ID {
		t.Fatal("a new drawing reuses a kept one's ID")
	}
	os.Remove(a.file)
}

func TestTrashAsksTwice(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	click(t, tt, "删除全部画线")
	if len(drawings(a)) != 1 {
		t.Fatal("one click on the bin deleted the drawings")
	}
	click(t, tt, "删除全部画线")
	if len(drawings(a)) != 0 {
		t.Fatal("two clicks on the bin left the drawings")
	}
}

// sampleDrawings is one of each, on fake hourly bars.
func sampleDrawings(a *application) []drawing {
	b := a.bars
	n := len(b)
	pt := func(i int, p float64) point { return point{T: b[i].T, P: p} }
	hi, lo := b[n-60].H, b[n-60].L
	for _, x := range b[n-90:] {
		hi, lo = max(hi, x.H), min(lo, x.L)
	}
	mid := (hi + lo) / 2
	return []drawing{
		{ID: 1, Kind: "trend", Pts: []point{pt(n-88, lo), pt(n-50, hi)}, Width: 2},
		{ID: 2, Kind: "ray", Pts: []point{pt(n-80, hi), pt(n-40, mid)}, Width: 2, Color: hexColor(mygostyle.Hex("#f0b90b"))},
		{ID: 3, Kind: "hline", Pts: []point{pt(n-30, mid)}, Width: 1, Color: hexColor(mygostyle.Hex("#ab47bc"))},
		{ID: 4, Kind: "hray", Pts: []point{pt(n-70, lo)}, Width: 2, Color: hexColor(mygostyle.Hex("#ef5350"))},
		{ID: 5, Kind: "vline", Pts: []point{pt(n-45, mid)}, Width: 1},
		{ID: 6, Kind: "channel", Pts: []point{pt(n-35, lo), pt(n-10, mid), pt(n-25, lo-(hi-lo)*0.2)}, Width: 2, Color: hexColor(mygostyle.Hex("#26a69a"))},
		{ID: 7, Kind: "rect", Pts: []point{pt(n-86, hi), pt(n-72, mid)}, Width: 1, Color: hexColor(mygostyle.Hex("#ff9800"))},
		{ID: 8, Kind: "fib", Pts: []point{pt(n-62, lo), pt(n-48, hi)}, Width: 1},
		{ID: 9, Kind: "range", Pts: []point{pt(n-20, mid), pt(n-6, hi)}, Width: 2},
		{ID: 10, Kind: "text", Pts: []point{pt(n-84, lo)}, Width: 2, Text: "这里是支撑"},
		{ID: 11, Kind: "avwap", Pts: []point{pt(n-55, (b[n-55].H+b[n-55].L+b[n-55].C)/3)}, Width: 2, Color: hx("#2962ff"), BandMult: 1, Back: triOn, Opacity: 0.1},
		{ID: 12, Kind: "path", Pts: []point{pt(n-40, lo), pt(n-34, hi), pt(n-28, mid)}, Width: 2, Color: hx("#e91e63")},
		withLevels(drawing{ID: 13, Kind: "fib_channel", Pts: []point{pt(n-80, lo), pt(n-60, mid), pt(n-75, hi)}, Width: 1}),
		withLevels(drawing{ID: 15, Kind: "fib_ext", Pts: []point{pt(n-24, lo), pt(n-14, mid), pt(n-8, lo)}, Width: 1, ExtR: true}),
		withLevels(drawing{ID: 14, Kind: "gann_box", Pts: []point{pt(n-26, lo), pt(n-12, mid)}, Width: 1}),
	}
}

// withLevels is d with its kind's levels.
func withLevels(d drawing) drawing {
	d.Levels = builtinDrawing(d.Kind).Levels
	return d
}

func TestDrawingShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{true, false} {
		a := testApp()
		a.view.spacing = 10
		a.set.Drawings = map[string][]drawing{"BTCUSDT": sampleDrawings(a)}
		a.nextID = int64(len(drawings(a)))
		a.sel = 6
		tt := newTester(a, dark)
		x, y := win(a, 640, 260)
		tt.MoveTo(testPoint(x, y))
		tt.Frame()
		tt.Frame()
		shot(t, tt, map[bool]string{true: "drawings-dark", false: "drawings-light"}[dark])
	}
	a := testApp()
	a.view.spacing = 10
	a.set.Drawings = map[string][]drawing{"BTCUSDT": sampleDrawings(a)}
	a.nextID = int64(len(drawings(a)))
	tt := newTester(a, true)
	click(t, tt, "文字")
	clickPlot(tt, a, 700, 400)
	shot(t, tt, "drawings-text")
}

// A right-click while drawing or measuring goes back to the cursor and opens
// no menu (#214); the next one opens it.
func TestRightClickPutsTheToolDown(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		clicks     [][2]float32
		kept       int // the points of the drawing kept, 0 for none
	}{
		{"tool in hand", "趋势线", nil, 0},
		{"half a line", "趋势线", [][2]float32{{300, 250}}, 0},
		{"a path", "路径", [][2]float32{{300, 250}, {400, 200}, {500, 260}}, 3},
		{"a measure", "测量", [][2]float32{{300, 250}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.set.StayDrawing = true
			tt := newTester(a, true)
			clickTool(t, tt, tc.tool)
			for _, p := range tc.clicks {
				tt.Advance(time.Second)
				clickPlot(tt, a, p[0], p[1])
			}
			p := testPoint(win(a, 600, 150))
			tt.RightClickAt(p)
			tt.Frame()
			if a.tool != "" || a.creating != nil || a.ruler.state != rulerOff || tt.Menu() != nil {
				t.Fatalf("tool %q, creating %v, ruler %v, menu %v", a.tool, a.creating, a.ruler.state, tt.Menu())
			}
			if ds := drawings(a); tc.kept == 0 && len(ds) != 0 || tc.kept != 0 && (len(ds) != 1 || len(ds[0].Pts) != tc.kept) {
				t.Fatalf("kept %+v, want %d points", ds, tc.kept)
			}
			tt.RightClickAt(p)
			if !slices.Contains(tt.Menu(), "重置图表") {
				t.Fatalf("the next right-click's menu: %v", tt.Menu())
			}
		})
	}
}

// The date range, and the one of dates and prices, are drawn from the tools'
// menu, read what is between their points and are taken by a press inside
// (#249).
func TestDateRanges(t *testing.T) {
	for _, tc := range []struct {
		label, kind string
		starts      []string // of the lines it reads
		color       bool     // its own, not those of a rise and a fall
	}{
		{"价格区间", "range", []string{"-", "-20 根K线"}, false},
		{"日期区间", "date_range", []string{"-20 根K线", "成交量 "}, true},
		{"日期和价格区间", "date_price_range", []string{"-", "-20 根K线", "成交量 "}, false},
	} {
		a, tt := drawApp(t)
		clickTool(t, tt, tc.label)
		dx := 20 * a.view.spacing
		clickPlot(tt, a, 600, 200)
		clickPlot(tt, a, 600-dx, 320)
		if len(drawings(a)) != 1 || drawings(a)[0].Kind != tc.kind {
			t.Fatalf("%s drew %+v", tc.label, drawings(a))
		}
		d := &a.set.Drawings[a.symbol][0]
		lines := a.rangeLines(a.mapper(), d)
		if len(lines) != len(tc.starts) {
			t.Fatalf("%s reads %q", tc.label, lines)
		}
		for i, s := range tc.starts {
			if !strings.HasPrefix(lines[i], s) {
				t.Errorf("%s reads %q, want %q first in line %d", tc.label, lines, s, i)
			}
		}
		if _, ok := tt.Find("画线颜色"); ok != tc.color {
			t.Errorf("%s: a color of its own in the bar: %v", tc.label, ok)
		}
		shot(t, tt, "range-"+tc.kind)
		a.sel = 0
		clickPlot(tt, a, 600-dx/2+8, 230)
		if a.sel != d.ID {
			t.Errorf("%s: a press inside took %d", tc.label, a.sel)
		}
		click(t, tt, "画线设置")
		shot(t, tt, "range-settings-"+tc.kind)
	}
}
