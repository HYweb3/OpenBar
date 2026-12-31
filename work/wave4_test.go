package main

import (
	"image/color"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// pickTextTool takes up one of the tools under 文字 from its menu.
func pickTextTool(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	click(t, tt, "更多文字工具")
	click(t, tt, label)
}

// inkIn counts the pixels near c in r of the window.
func inkIn(tt *ui.Tester, r ui.Rect, c mygostyle.Color) int {
	return countPixels(tt.Image(), r, func(p color.RGBA) bool { return near8(p, c, 60) })
}

// One click puts an arrow marker with its tip there, up in the up color,
// down in the down color; it drags whole, is taken by a click on it, and is
// kept between runs. The column's 文字 then shows the arrow last taken up.
func TestArrowMarkers(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	k := paletteFor(false)
	pickTextTool(t, tt, "向上箭头")
	clickPlot(tt, a, 300, 200)
	pickTextTool(t, tt, "向下箭头")
	clickPlot(tt, a, 500, 300)
	ds := drawings(a)
	if len(ds) != 2 || ds[0].Kind != "arrow_up" || ds[1].Kind != "arrow_down" || a.tool != "" {
		t.Fatalf("drew %+v, tool %q", ds, a.tool)
	}
	if _, ok := tt.Find("向下箭头"); !ok || a.set.TextTool != "arrow_down" {
		t.Fatalf("文字 shows %q", a.set.TextTool)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	x0, y0 := win(a, 300, 200)
	if n := inkIn(tt, ui.Rect{X: x0 - 8, Y: y0, W: 16, H: 18}, k.up); n < 60 {
		t.Fatalf("%d up-colored pixels under the arrow up's tip", n)
	}
	x1, y1 := win(a, 500, 300)
	if n := inkIn(tt, ui.Rect{X: x1 - 8, Y: y1 - 18, W: 16, H: 18}, k.down); n < 60 {
		t.Fatalf("%d down-colored pixels over the arrow down's tip", n)
	}
	if d, _ := a.hitDrawing(a.mapper(), 300, 212); d == nil || d.Kind != "arrow_up" {
		t.Fatalf("a click on the arrow up's shaft took %+v", d)
	}
	before := ds[0].Pts[0]
	dragPlot(tt, a, 300, 212, 40, 30)
	after := drawings(a)[0].Pts[0]
	if after.T <= before.T || after.P >= before.P {
		t.Fatalf("dragged right and down from %+v to %+v", before, after)
	}
	kept := loadSettings(a.file).Drawings["BTCUSDT"]
	if len(kept) != 2 || kept[0].Kind != "arrow_up" || kept[0].Pts[0] != after || kept[1].Kind != "arrow_down" {
		t.Fatalf("kept %+v", kept)
	}
}

// A callout takes two clicks, what it points at and where its bubble goes;
// its text is typed at once in the bar. Each point has its grip, and a click
// on the bubble or its leader takes it whole.
func TestCallout(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	pickTextTool(t, tt, "标注")
	m := a.mapper()
	want := []point{m.snap(300, 260, magnet{}), m.snap(460, 140, magnet{})}
	clickPlot(tt, a, 300, 260)
	clickPlot(tt, a, 460, 140)
	tt.Frame()
	tt.Type("阻力位")
	tt.Frame()
	tt.Frame()
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "callout" || !equalPts(ds[0].Pts, want) || !strings.Contains(ds[0].Text, "阻力位") {
		t.Fatalf("drew %+v, want points %+v", ds, want)
	}
	m = a.mapper()
	d := &ds[0]
	if gs := grips(d); len(gs) != 2 {
		t.Fatalf("%d grips", len(gs))
	}
	for _, at := range [][2]float32{{460, 140}, {380, 200}} { // the bubble, the leader's middle
		if hit, _ := a.hitDrawing(m, at[0], at[1]); hit == nil || hit.ID != d.ID {
			t.Fatalf("no callout at %v", at)
		}
	}
	// Its leader runs slanted from the dot toward the bubble.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	lx, ly := win(a, 300+(460-300)/4, 260+(140-260)/4)
	if n := inkIn(tt, ui.Rect{X: lx - 3, Y: ly - 3, W: 6, H: 6}, paletteFor(false).accent); n == 0 {
		t.Fatal("no leader a quarter of the way to the bubble")
	}
	// Its target's grip moves the target only.
	dragPlot(tt, a, 300, 260, 0, 40)
	d = &drawings(a)[0]
	if d.Pts[1] != want[1] || d.Pts[0].P >= want[0].P {
		t.Fatalf("dragged its target: %+v", d.Pts)
	}
	kept := loadSettings(a.file).Drawings["BTCUSDT"]
	if len(kept) != 1 || kept[0].Text != d.Text || !equalPts(kept[0].Pts, d.Pts) {
		t.Fatalf("kept %+v", kept)
	}
}

// The brush draws where the pointer goes, a point every 4 DIPs or more,
// smooth with no magnet; a tap leaves nothing. The stroke drags whole, and
// a saved stroke of fewer than two points is dropped as it loads.
func TestBrush(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	click(t, tt, "画笔")
	tt.ClickAt(testPoint(win(a, 200, 200)))
	tt.Frame()
	if len(drawings(a)) != 0 || a.creating != nil || a.tool != "brush" {
		t.Fatalf("a tap drew %+v, the brush in hand %v", drawings(a), a.tool == "brush")
	}
	x, y := win(a, 200, 300)
	tt.Press(testPoint(x, y), 0)
	for i := 1; i <= 30; i++ {
		f := float32(i)
		tt.MoveTo(testPoint(x+f*8, y-float32(math.Sin(float64(f)/5))*60))
	}
	tt.Release(testPoint(x+240, y-float32(math.Sin(6))*60))
	tt.Frame()
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "brush" || len(ds[0].Pts) < 25 {
		t.Fatalf("drew %+v", ds)
	}
	press(tt, 0, ui.KeyEscape)
	m := a.mapper()
	px, py := m.xy(ds[0].Pts[10])
	if hit, _ := a.hitDrawing(m, px, py+3); hit == nil || hit.Kind != "brush" {
		t.Fatal("a click on the stroke did not take it")
	}
	if hit, _ := a.hitDrawing(m, px, py+40); hit != nil {
		t.Fatal("a click well off the stroke took it")
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	if n := inkIn(tt, ui.Rect{X: x, Y: y - 70, W: 240, H: 140}, paletteFor(false).accent); n < 150 {
		t.Fatalf("%d accent pixels along the stroke", n)
	}
	before := slices.Clone(ds[0].Pts)
	bars := 5
	dragPlot(tt, a, px, py, float32(bars)*a.view.spacing, 0)
	for i, pt := range drawings(a)[0].Pts {
		if got := m.idx(pt.T) - m.idx(before[i].T); math.Abs(got-float64(bars)) > 1e-6 {
			t.Fatalf("point %d moved %v bars, want %d", i, got, bars)
		}
	}

	kept := loadSettings(a.file)
	if got := kept.Drawings["BTCUSDT"]; len(got) != 1 || len(got[0].Pts) != len(ds[0].Pts) {
		t.Fatalf("kept %+v", got)
	}
	// A damaged file: a stroke of one point is dropped, a stroke of three
	// and an old line with none of the new fields are kept as they are.
	old := `{"Drawings": {"BTCUSDT": [
		{"ID": 1, "Kind": "brush", "Pts": [{"T": 1, "P": 2}]},
		{"ID": 2, "Kind": "brush", "Pts": [{"T": 1, "P": 2}, {"T": 2, "P": 3}, {"T": 3, "P": 2}]},
		{"ID": 3, "Kind": "hline", "Pts": [{"T": 1, "P": 5}], "Color": "#ff0000", "Width": 2, "Locked": true}]}}`
	if err := os.WriteFile(a.file, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(a.file).Drawings["BTCUSDT"]
	if len(got) != 2 || got[0].ID != 2 || len(got[0].Pts) != 3 || got[1].ID != 3 || !got[1].Locked || got[1].Hidden || got[1].Width != 2 {
		t.Fatalf("loaded %+v", got)
	}
}

// The brush stays in hand stroke after stroke (#277), with 保持绘图模式 off,
// till Escape puts it down or another tool is taken up; the others draw one
// and go back to the cursor.
func TestBrushStaysInHand(t *testing.T) {
	a, tt := drawApp(t)
	clickTool(t, tt, "画笔")
	for i := range 3 {
		dragPlot(tt, a, 250, 260+40*float32(i), 120, 20)
		if n := len(drawings(a)); n != i+1 || a.tool != "brush" {
			t.Fatalf("after stroke %d: %d drawings, tool %q", i+1, n, a.tool)
		}
	}
	press(tt, 0, ui.KeyEscape)
	if a.tool != "" || a.sel != 0 || len(drawings(a)) != 3 {
		t.Fatalf("Escape left tool %q, selection %d, %d drawings", a.tool, a.sel, len(drawings(a)))
	}
	clickTool(t, tt, "画笔")
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 500, 200)
	if ds := drawings(a); len(ds) != 4 || ds[3].Kind != "hline" || a.tool != "" {
		t.Fatalf("a line after the brush: %+v, tool %q", ds, a.tool)
	}
}

// The ruler measures from a click to a second one, reading out the move,
// the bars, the time and the volume, and keeps nothing: the next click
// takes it away, the cursor back in hand.
func TestMeasureRuler(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	click(t, tt, "测量")
	clickPlot(tt, a, 300, 320)
	tt.MoveTo(testPoint(win(a, 520, 160)))
	tt.Frame()
	if a.ruler.state != rulerFollows {
		t.Fatalf("after the first click: %+v", a.ruler)
	}
	clickPlot(tt, a, 520, 160)
	r := a.ruler
	if r.state != rulerPinned || r.to.P <= r.from.P || len(drawings(a)) != 0 || len(a.undo) != 0 {
		t.Fatalf("measured %+v; drawings %d, undo %d", r, len(drawings(a)), len(a.undo))
	}
	m := a.mapper()
	lines := a.measureLines(m, r.from, r.to, a.chartDecimals(r.from.P))
	bars := int(math.Round(m.idx(r.to.T) - m.idx(r.from.T)))
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "+") || !strings.HasSuffix(lines[0], "%)") ||
		!strings.HasPrefix(lines[1], lang.F("%d 根K线", bars)) || !strings.HasPrefix(lines[2], "成交量 ") {
		t.Fatalf("reads %q", lines)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	x0, y0 := win(a, 300, 160)
	if n := inkIn(tt, ui.Rect{X: x0, Y: y0, W: 220, H: 160}, paletteFor(false).accent); n < 200 {
		t.Fatalf("%d accent pixels in the box", n)
	}
	clickPlot(tt, a, 700, 300)
	if a.ruler.state != rulerOff || a.tool != "" || len(drawings(a)) != 0 {
		t.Fatalf("the next click left %+v, tool %q", a.ruler, a.tool)
	}
}

// Shift held over the chart with the cursor measures at once: a drag pins
// the box as it is let go, Escape takes it away; Shift and a click measure
// to the next click.
func TestShiftMeasures(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	tt.Press(testPoint(win(a, 300, 300)), ui.Shift)
	tt.MoveTo(testPoint(win(a, 400, 250)))
	tt.MoveTo(testPoint(win(a, 480, 200)))
	tt.Release(testPoint(win(a, 480, 200)))
	tt.HoldModifiers(0)
	if a.ruler.state != rulerPinned || a.ruler.to.P <= a.ruler.from.P || a.tool != "" || a.drag != dragNone {
		t.Fatalf("Shift and a drag: %+v, tool %q, drag %d", a.ruler, a.tool, a.drag)
	}
	press(tt, 0, ui.KeyEscape)
	if a.ruler.state != rulerOff {
		t.Fatal("Escape left the measure")
	}
	sx, sy := win(a, 300, 300)
	clickAtWith(tt, ui.Shift, sx, sy)
	tt.Frame()
	clickPlot(tt, a, 450, 350)
	if a.ruler.state != rulerPinned || a.ruler.to.P >= a.ruler.from.P {
		t.Fatalf("Shift and a click, then a click: %+v", a.ruler)
	}
	clickPlot(tt, a, 600, 200)
	if a.ruler.state != rulerOff || len(drawings(a)) != 0 {
		t.Fatalf("the next click left %+v", a.ruler)
	}
}

// 保持绘图模式 keeps the tool in hand drawing after drawing, Escape puts it
// down; the switch is kept between runs.
func TestStayInDrawingMode(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	click(t, tt, "保持绘图模式")
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	clickPlot(tt, a, 300, 300)
	if n := len(drawings(a)); n != 2 || a.tool != "hline" {
		t.Fatalf("%d lines, tool %q", n, a.tool)
	}
	press(tt, 0, ui.KeyEscape)
	if a.tool != "" {
		t.Fatalf("Escape left %q in hand", a.tool)
	}
	if !loadSettings(a.file).StayDrawing {
		t.Fatal("not kept")
	}
	click(t, tt, "保持绘图模式")
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 400)
	if a.tool != "" || loadSettings(a.file).StayDrawing {
		t.Fatalf("off: tool %q after a line", a.tool)
	}
}

// 锁定全部画线 keeps every drawing put, a drag on one panning the chart, and
// off again each is as locked as it was.
func TestLockAllDrawings(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	tt := newTester(a, false)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 400)
	a.set.Drawings["BTCUSDT"][1].Locked = true
	free, locked := drawings(a)[0].Pts[0].P, drawings(a)[1].Pts[0].P
	click(t, tt, "锁定全部画线")
	view := a.view.offset
	dragPlot(tt, a, 500, 200, -80, 60)
	if drawings(a)[0].Pts[0].P != free || a.view.offset == view {
		t.Fatalf("locked all: the line went to %v, the chart from %v to %v", drawings(a)[0].Pts[0].P, view, a.view.offset)
	}
	if !loadSettings(a.file).LockDrawings {
		t.Fatal("not kept")
	}
	click(t, tt, "锁定全部画线")
	if !drawings(a)[1].Locked || drawings(a)[0].Locked {
		t.Fatalf("each one's lock: %v %v", drawings(a)[0].Locked, drawings(a)[1].Locked)
	}
	_, y := a.mapper().xy(point{P: free})
	dragPlot(tt, a, 500, y, 0, 60)
	if drawings(a)[0].Pts[0].P == free {
		t.Fatal("unlocked again, the line did not move")
	}
	_, y = a.mapper().xy(point{P: locked})
	dragPlot(tt, a, 500, y, 0, 60)
	if drawings(a)[1].Pts[0].P != locked {
		t.Fatal("the line locked of its own moved")
	}
}

// The object tree lists the chart's indicators, drawings and alerts; its
// eyes hide and show, its locks lock, its trash deletes with an undo, its
// arrows restack, and a click on a drawing selects it on the chart.
func TestObjectTree(t *testing.T) {
	a := savedApp(t)
	a.set.Magnet = false
	ma, _ := kindOf("ma")
	a.addIndicator(ma)
	tt := newTester(a, false)
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 300, 200)
	click(t, tt, "文字")
	clickPlot(tt, a, 300, 400)
	a.addAlert(priceAlert{Symbol: "BTCUSDT", Price: 90000, Cond: "up", Once: true})
	a.addAlert(priceAlert{Symbol: "ETHUSDT", Price: 3000, Cond: "up", Once: true})
	a.sel, a.notices = 0, nil // the notices of the alerts added name them
	click(t, tt, "对象树")
	if !a.treeOpen || !a.modalOpen() {
		t.Fatal("not open")
	}
	for _, s := range []string{"指标", "画线", "价格警报", "MA " + a.indicators[0].paramText(), "水平线", "文字", "上穿 90,000.00"} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %v", s, tt.Texts())
		}
	}
	if tt.HasText("上穿 3,000.00") {
		t.Fatal("lists another market's alert")
	}
	ds := drawings(a)
	textID, lineID := ds[1].ID, ds[0].ID
	// The topmost, the text, first: down it goes under the line.
	click(t, tt, "下移")
	if ds := drawings(a); ds[0].ID != textID || ds[1].ID != lineID {
		t.Fatalf("restacked %d %d", ds[0].ID, ds[1].ID)
	}
	click(t, tt, "隐藏这条画线") // the line, now on top
	if d := a.drawingByID(lineID); !d.Hidden || a.visible(d) {
		t.Fatal("the eye left the line in sight")
	}
	click(t, tt, "锁定画线")
	if !a.drawingByID(lineID).Locked {
		t.Fatal("the lock left the line free")
	}
	click(t, tt, "隐藏指标")
	if !a.indicators[0].Hidden {
		t.Fatal("the eye left the indicator in sight")
	}
	kept := loadSettings(a.file)
	if d := kept.Drawings["BTCUSDT"]; d[1].ID != lineID || !d[1].Hidden || !d[1].Locked || !kept.Charts[0].Indicators[0].Hidden {
		t.Fatalf("kept %+v", kept.Drawings["BTCUSDT"])
	}
	click(t, tt, "暂停这个警报")
	if a.set.Alerts[0].Active {
		t.Fatal("the alert still watches")
	}
	click(t, tt, "删除画线") // the line
	if ds := drawings(a); len(ds) != 1 || ds[0].ID != textID {
		t.Fatalf("deleted: %+v", ds)
	}
	click(t, tt, "在图表上选中文字")
	if a.treeOpen || a.sel != textID {
		t.Fatalf("open %v, selected %d", a.treeOpen, a.sel)
	}
	press(tt, ui.Cmd, ui.KeyZ)
	if len(drawings(a)) != 2 {
		t.Fatal("⌘Z did not bring the line back")
	}
	press(tt, ui.Alt, ui.KeyO)
	if !a.treeOpen {
		t.Fatal("Alt+O did not open it")
	}
	click(t, tt, "删除指标")
	if len(a.indicators) != 0 {
		t.Fatal("the indicator stayed")
	}
	click(t, tt, "删除警报")
	if len(a.set.Alerts) != 1 || a.set.Alerts[0].Symbol != "ETHUSDT" {
		t.Fatalf("alerts %+v", a.set.Alerts)
	}
	for _, s := range []string{"还没有指标。顶栏「指标」里添加", "这个品种还没有警报。价格轴上点 ⊕ 添加"} {
		if !tt.HasText(s) {
			t.Fatalf("no %q", s)
		}
	}
	// From the chart's menu too.
	click(t, tt, "关闭对象树")
	tt.RightClickAt(testPoint(win(a, 400, 300)))
	if err := tt.ChooseMenuItem("对象树…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.treeOpen {
		t.Fatal("the menu did not open it")
	}
}

// barX is where bar i is in the window, x, over the plot.
func barX(a *application, i int) float32 {
	v := a.view
	v.clamp(a.plotW, len(a.bars), maxSpacing)
	return chartLeft(a) + v.x(i, a.plotW, len(a.bars))
}

// lastLabelHeight is how tall the last price's label on the price axis is:
// 34 with the countdown under the price, 20 without.
func lastLabelHeight(tt *ui.Tester, a *application) int {
	k := paletteFor(false)
	img := tt.Image()
	x := int(chartLeft(a) + a.plotW + 3)
	n := 0
	for y := int(chartTop(a)); y < int(chartTop(a)+a.plotH); y++ {
		if c := img.RGBAAt(x, y); near8(c, k.up, 40) || near8(c, k.down, 40) {
			n++
		}
	}
	return n
}

// 回放 picks a bar, the bars after it washed out under the pointer; a click
// cuts the chart there and the indicators work from the bars shown. 步进,
// 退一步, Shift+→, Shift+←, 播放 at a speed and 切到此处 step and cut again; the live
// bars go on behind the cut, firing no alert, and 退出回放 shows them all.
func TestBarReplay(t *testing.T) {
	a := savedApp(t)
	ma, _ := kindOf("ma")
	a.addIndicator(ma)
	period := int(a.indicators[0].Params[0])
	a.addAlert(priceAlert{Symbol: "BTCUSDT", Price: a.bars[len(a.bars)-70].C, Cond: "cross"})
	tt := newTester(a, false)
	n := len(a.bars)
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	if h := lastLabelHeight(tt, a); h < 30 {
		t.Fatalf("live, the last price's label is %d tall: no countdown", h)
	}
	maNow := func() float64 {
		s := a.seriesFor(&a.indicators[0])
		return s.out[0][len(a.bars)-1]
	}
	click(t, tt, "回放")
	if !a.replay.picking || !tt.HasText("点击一根 K 线开始回放") {
		t.Fatal("not picking")
	}
	at := n - 80 // in sight, as the chart first shows
	x, y := barX(a, at), chartTop(a)+200
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	tt.Frame()
	k := paletteFor(false)
	cutLine := inkIn(tt, ui.Rect{X: x - 1, Y: chartTop(a), W: 3, H: a.plotH}, k.accent)
	if cutLine < int(a.plotH)/2 {
		t.Fatalf("%d accent pixels down the cut", cutLine)
	}
	tt.ClickAt(testPoint(x, y))
	tt.Frame()
	tt.Frame()
	r := &a.replay
	if !r.active || r.picking || r.cut != at || len(a.bars) != at+1 || len(r.full) != n {
		t.Fatalf("cut at %d: %d bars shown of %d", r.cut, len(a.bars), len(r.full))
	}
	// The top bar says so; the headline and the detail keep the market's price now.
	if r, ok := tt.Find("回放中"); !ok || r.Y > topChrome {
		t.Fatal("the top bar does not say 回放中")
	}
	if now := a.commaPrice("BTCUSDT", r.full[n-1].C); !tt.HasText(now) || tt.HasText(a.commaPrice("BTCUSDT", a.bars[at].C)) {
		t.Fatalf("the headline does not keep the price now, %s", now)
	}
	if got := maNow(); math.Abs(got-smaOf(a, period)) > 1e-6 {
		t.Fatalf("MA at the cut %v, want %v", got, smaOf(a, period))
	}
	click(t, tt, "步进")
	click(t, tt, "步进")
	click(t, tt, "退一步")
	press(tt, ui.Shift, ui.KeyRight)
	press(tt, ui.Shift, ui.KeyRight)
	press(tt, ui.Shift, ui.KeyLeft)
	if r.cut != at+2 || len(a.bars) != at+3 || math.Abs(maNow()-smaOf(a, period)) > 1e-6 {
		t.Fatalf("stepped to %d, %d bars", r.cut, len(a.bars))
	}
	click(t, tt, "播放")
	tt.Advance(3100 * time.Millisecond)
	tt.Frame()
	if !r.playing || r.cut != at+5 {
		t.Fatalf("played 3s at 1x to %d, playing %v", r.cut, r.playing)
	}
	click(t, tt, "回放速度")
	click(t, tt, "10x")
	tt.Advance(time.Second + 50*time.Millisecond)
	tt.Frame()
	if r.cut < at+13 || r.cut > at+17 {
		t.Fatalf("a second at 10x to %d", r.cut)
	}
	click(t, tt, "暂停")
	cut := r.cut
	tt.Advance(2 * time.Second)
	tt.Frame()
	if r.playing || r.cut != cut || math.Abs(maNow()-smaOf(a, period)) > 1e-6 {
		t.Fatalf("paused at %d, now %d", cut, r.cut)
	}
	if al := a.set.Alerts[0]; al.TriggeredAt != 0 || noticeHas(a, "警报触发") {
		t.Fatalf("the replay crossed the alert's price and fired it: %+v", al)
	}

	// A live bar comes: behind the cut.
	iv := int64(3_600_000)
	live := market.Bar{T: a.replay.full[n-1].T + iv, O: 80000, H: 80100, L: 79900, C: 80050, V: 10}
	shown := len(a.bars)
	a.addBars([]market.Bar{live})
	tt.Frame()
	if len(a.bars) != shown || len(r.full) != n+1 || a.bars[len(a.bars)-1].T == live.T {
		t.Fatalf("a live bar in the replay: %d bars shown (%d), %d behind", len(a.bars), shown, len(r.full))
	}

	click(t, tt, "切到此处")
	if !r.picking || !r.active || len(a.bars) != n+1 {
		t.Fatalf("切到此处: picking %v with %d bars", r.picking, len(a.bars))
	}
	again := at - 30
	tt.MoveTo(testPoint(barX(a, again), y))
	tt.Frame()
	tt.ClickAt(testPoint(barX(a, again), y))
	tt.Frame()
	tt.Frame()
	if r.cut != again || len(a.bars) != again+1 || math.Abs(maNow()-smaOf(a, period)) > 1e-6 {
		t.Fatalf("cut again at %d, %d bars", r.cut, len(a.bars))
	}
	// Escape while picking keeps the cut.
	click(t, tt, "切到此处")
	press(tt, 0, ui.KeyEscape)
	if r.picking || r.cut != again || len(a.bars) != again+1 {
		t.Fatalf("Escape: picking %v at %d", r.picking, r.cut)
	}
	// Stepped up to the newest bar, open now: no countdown, still.
	click(t, tt, "回放速度")
	click(t, tt, "10x")
	for r.cut < len(r.full)-2 {
		a.replayStep(1)
	}
	click(t, tt, "播放")
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if r.playing || r.cut != len(r.full)-1 || !noticeHas(a, "已回放到最新 K 线") {
		t.Fatalf("played to the end: %d of %d, playing %v", r.cut, len(r.full), r.playing)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	if h := lastLabelHeight(tt, a); h > 24 {
		t.Fatalf("in the replay the last price's label is %d tall: a countdown", h)
	}

	click(t, tt, "退出回放")
	if r.active || len(a.bars) != n+1 || a.bars[n].T != live.T || !tt.HasText("实时") {
		t.Fatalf("out: active %v, %d bars", r.active, len(a.bars))
	}
	if math.Abs(maNow()-smaOf(a, period)) > 1e-6 {
		t.Fatal("MA out of the replay")
	}

	// Another bar size keeps the replay, to cut its bars once they come.
	click(t, tt, "回放")
	tt.MoveTo(testPoint(barX(a, n-50), y))
	tt.Frame()
	tt.ClickAt(testPoint(barX(a, n-50), y))
	tt.Frame()
	if !r.active {
		t.Fatal("no replay to keep")
	}
	pickInterval(t, tt, "4小时")
	if a.interval != "4h" || !r.active || !r.restoring() || r.picking || len(a.bars) != 0 {
		t.Fatalf("on 4h: replay %v, restoring %v, %d bars", r.active, r.restoring(), len(a.bars))
	}
}

// Escape stops picking a replay never begun; switching the market ends one.
func TestReplayPickingEscapeAndMarket(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	n := len(a.bars)
	click(t, tt, "回放")
	press(tt, 0, ui.KeyEscape)
	if a.replay.picking || a.replay.active || len(a.bars) != n {
		t.Fatalf("Escape: %+v", a.replay.picking)
	}
	click(t, tt, "回放")
	tt.ClickAt(testPoint(barX(a, n-40), chartTop(a)+100))
	tt.Frame()
	if !a.replay.active {
		t.Fatal("no replay")
	}
	a.open("ETHUSDT", "1h")
	if a.replay.active || a.replay.full != nil {
		t.Fatal("another market kept the replay")
	}
}

// The top bar keeps every control in the window with 回放 on it, no two
// overlapping, and dragRoom empty to drag the window by, folding as far as
// it needs to. The window's buttons are on the tabs above it.
func TestWave4TopBarFits(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	for _, replaying := range []bool{false, true} {
		if replaying {
			click(t, tt, "回放")
			tt.ClickAt(testPoint(barX(a, len(a.bars)-40), chartTop(a)+100))
			tt.Frame()
		}
		for _, width := range []int{1600, 1320, 1080, 960} {
			tt.Resize(float32(width), 820)
			tt.Frame()
			tt.Frame()
			var row []ui.Rect
			for _, label := range []string{"指标", "警报", "回放", "选择布局", "图表截图", "自选列表的位置", "图表设置"} {
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.X+r.W > float32(width) || r.Y+r.H > topChrome {
					t.Errorf("%d wide: %s at %+v", width, label, r)
				}
				for _, o := range row {
					if r.X < o.X+o.W-0.5 && o.X < r.X+r.W-0.5 {
						t.Errorf("%d wide: %s at %+v overlaps %+v", width, label, r, o)
					}
				}
				row = append(row, r)
			}
			state := map[bool]string{false: "实时", true: "回放中"}[replaying]
			if r, ok := tt.Find(state); !ok || r.X+r.W > float32(width) {
				t.Errorf("%d wide: %s at %+v", width, state, r)
			}
			last, _ := tt.Find("选择布局")
			if r, ok := tt.Find("重做画线"); ok {
				last = r
			}
			if next, _ := tt.Find("图表截图"); next.X-(last.X+last.W) < dragRoom {
				t.Errorf("%d wide: %v left to drag the window by", width, next.X-(last.X+last.W))
			}
			if r, _ := tt.Find("回放"); width >= 1320 && r.W < 44 {
				t.Errorf("%d wide: 回放 without its word", width)
			}
		}
		tt.Resize(1320, 820)
		tt.Frame()
	}
}

// The column of tools shows whole in the window as it first opens.
func TestToolColumnFits(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	for _, label := range []string{"光标", "趋势线", "画笔", "斐波那契回撤", "多头盈亏比", "文字", "测量", "常用工具栏", "磁吸", "保持绘图模式", "锁定全部画线", "隐藏画线", "对象树", "删除画线或指标"} {
		if r, ok := tt.Find(label); !ok || r.H < toolBtn || r.Y+r.H > 820 || r.X > toolsW { // a box clipped by the column is short
			t.Errorf("%s at %+v", label, r)
		}
	}
}

// wave4App is a chart with Wave 4's drawings on it, an indicator and
// alerts, for a person to look at and for the English test.
func wave4App() *application {
	a := wave3App()
	a.set.Magnet = false
	a.set.Chart.Watchlist = ""
	ma, _ := kindOf("ma")
	a.addIndicator(ma)
	ema, _ := kindOf("ema")
	a.addIndicator(ema)
	a.set.FavTools = []string{"trend", "hline", "rect", "arrow_up", "arrow_down", "callout", "brush"}
	return a
}

// drawWave4 draws an arrow up and down, a callout with text, a brush stroke
// and pins a measure, as a person would.
func drawWave4(t *testing.T, tt *ui.Tester, a *application) {
	t.Helper()
	m := a.mapper()
	low, high := 0, 0
	from, to := a.view.span(a.plotW, len(a.bars))
	for i := from; i <= to; i++ {
		if a.bars[i].L < a.bars[from+low].L {
			low = i - from
		}
		if a.bars[i].H > a.bars[from+high].H {
			high = i - from
		}
	}
	// The highest of the left half, clear of the bar of favorites at the top right.
	top := from + 8
	for i := from + 8; i < from+(to-from)/2; i++ {
		if a.bars[i].H > a.bars[top].H {
			top = i
		}
	}
	at := func(i int, p float64) (float32, float32) { return m.v.x(i, m.w, len(a.bars)), m.y(p) }
	pickTextTool(t, tt, "向上箭头")
	x, y := at(from+low, a.bars[from+low].L)
	clickPlot(tt, a, x, y+6)
	pickTextTool(t, tt, "向下箭头")
	x, y = at(top, a.bars[top].H)
	clickPlot(tt, a, x, y-6)
	a.sel = 0
	pickTextTool(t, tt, "标注")
	clickPlot(tt, a, x+2, y-30)
	clickPlot(tt, a, x+170, max(y-40, 200))
	tt.Frame()
	tt.Type("前高压力")
	tt.Frame()
	click(t, tt, "画笔")
	bx, by := win(a, 120, a.plotH*0.72)
	tt.Press(testPoint(bx, by), 0)
	for i := 1; i <= 24; i++ {
		f := float32(i)
		tt.MoveTo(testPoint(bx+f*7, by-float32(math.Sin(float64(f)/4))*36))
	}
	tt.Release(testPoint(bx+170, by-float32(math.Sin(6))*36))
	tt.Frame()
	a.sel = 0
	click(t, tt, "测量")
	clickPlot(tt, a, a.plotW*0.55, a.plotH*0.78)
	clickPlot(tt, a, a.plotW*0.72, a.plotH*0.5)
}

// TestWave4Shots saves Wave 4's screens to CANDLE_SHOTS, for a person to
// look at.
func TestWave4Shots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		a := wave4App()
		tt := newTester(a, dark)
		drawWave4(t, tt, a)
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		tt.Frame()
		shot(t, tt, "drawings-"+name)

		click(t, tt, "对象树")
		shot(t, tt, "objtree-"+name)
		a.treeOpen = false
		a.clearRuler()
		tt.Frame()

		click(t, tt, "回放")
		if !dark {
			tt.MoveTo(testPoint(barX(a, len(a.bars)-35), chartTop(a)+180))
			tt.Frame()
			tt.Frame()
			shot(t, tt, "replay-pick-light")
		}
		tt.ClickAt(testPoint(barX(a, len(a.bars)-35), chartTop(a)+180))
		tt.Frame()
		click(t, tt, "步进")
		click(t, tt, "步进")
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		tt.Frame()
		shot(t, tt, "replay-active-"+name)
		if !dark {
			tt.Resize(960, 820)
			tt.Frame()
			tt.Frame()
			shot(t, tt, "main-960-light")
		}
	}
}

// Wave 4's tools, menus, dialogs and bars say nothing in Chinese in English.
func TestWave4English(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := wave4App()
	tt := newTester(a, false)
	look := func(where string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		for _, s := range append(tt.Texts(), tt.Menu()...) {
			if han(s) {
				t.Errorf("%s: %q", where, s)
			}
		}
	}
	look("chart")
	for _, menu := range []string{"More text tools", "More brush tools", "More Fibonacci tools"} {
		click(t, tt, menu)
		look(menu)
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		a.textMenu, a.brushMenu, a.fibMenu = false, false, false
	}
	for _, kind := range []string{"arrow_up", "arrow_down", "callout", "brush"} {
		d := a.newDrawing(kind, a.newID(), 2)
		m := a.mapper()
		d.Pts = []point{m.snap(200, 200, magnet{}), m.snap(400, 300, magnet{})}
		if kind == "arrow_up" || kind == "arrow_down" {
			d.Pts = d.Pts[:1]
		}
		d.Text = ""
		a.add(d)
		look("drawing bar " + kind)
		a.openDrawing(d.ID)
		tt.Frame()
		tt.Frame()
		for tab := range drawTabs(kind) {
			click(t, tt, lang.T(drawTabs(kind)[tab]))
			look("drawing " + kind + " tab " + lang.T(drawTabs(kind)[tab]))
		}
		a.closeDrawing(false)
	}
	a.sel = 0
	tt.Frame()
	click(t, tt, "Measure")
	clickPlot(tt, a, 300, 300)
	clickPlot(tt, a, 500, 200)
	look("measure")
	tt.RightClickAt(testPoint(win(a, 400, 250)))
	look("chart menu")
	tt.CloseMenu()
	a.clearRuler()
	click(t, tt, "Object tree")
	look("object tree")
	click(t, tt, "Close object tree")
	click(t, tt, "Replay")
	look("replay picking")
	tt.ClickAt(testPoint(barX(a, len(a.bars)-40), chartTop(a)+100))
	look("replaying")
	click(t, tt, "Replay speed")
	look("replay speeds")
	tt.Key(0, ui.KeyEscape)
	click(t, tt, "Play")
	tt.Advance(1100 * time.Millisecond)
	look("replay playing")
}

// Clicking a bar behind an indicator legend row while picking a replay start
// still cuts the chart at that bar instead of being swallowed by the legend.
func TestReplayPickingPassesThroughLegend(t *testing.T) {
	a := wave4App()
	tt := newTester(a, false)
	r, ok := tt.Find("MA 5")
	if !ok {
		t.Fatal("missing MA 5 legend row")
	}
	click(t, tt, "回放")
	if !a.replay.picking {
		t.Fatal("not picking after clicking 回放")
	}
	tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
	if !a.replay.active || a.replay.picking {
		t.Fatalf("click over legend row did not start replay: active=%v picking=%v", a.replay.active, a.replay.picking)
	}
}
