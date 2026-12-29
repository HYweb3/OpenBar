package main

import (
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/pine"
)

func TestScriptDrawingsPastLastBarAndBoxText(t *testing.T) {
	a, dir := customApp(t)
	a.set.Chart.RightBars = 65
	a.view.offset = 65
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Future Drawings.pine"), `//@version=5
indicator("Future Drawings", overlay = true, max_boxes_count = 500, max_lines_count = 500)
if barstate.islast
    box.new(bar_index + 10, close * 1.01, bar_index + 40, close * 0.99, border_color = color.rgb(0, 255, 0), bgcolor = color.rgb(0, 255, 0), border_style = line.style_dotted, text = "WIDE", text_color = chart.fg_color)
    box.new(bar_index + 25, close * 0.99, bar_index + 25, close * 0.97, border_color = color.new(color.black, 100), bgcolor = color.new(color.black, 100), text = "ZERO_WIDTH_VOL", text_color = color.rgb(255, 255, 0), text_size = size.normal)
    line.new(bar_index + 10, close * 1.002, bar_index + 40, close * 1.002, color = color.rgb(255, 0, 255), width = 3)
    label.new(bar_index + 55, close, "FAR", color = color.rgb(0, 0, 255), textcolor = color.white)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Future Drawings")
	if ind == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
	if s := a.seriesFor(ind); s == nil || s.vm == nil || s.vm.Err != nil {
		t.Fatalf("script failed: %+v", s)
	}
	tt := newTester(a, true)
	defer tt.Close()

	m := a.mapper()
	last := len(m.bars) - 1
	lastClose := m.bars[last].C
	bx, by := win(a, m.v.x(last+25, m.w, len(m.bars)), m.y(lastClose))
	if got := findColor(tt.Image(), int(bx)-15, int(by)-10, int(bx)+15, int(by)+10, color.RGBA{0, 255, 0, 255}); got < 0 {
		t.Fatalf("box past last bar (bar_index+10..+40) was not drawn at x=%v y=%v", bx, by)
	}
	lx, ly := win(a, m.v.x(last+25, m.w, len(m.bars)), m.y(lastClose*1.002))
	if got := findColor(tt.Image(), int(lx)-15, int(ly)-5, int(lx)+15, int(ly)+5, color.RGBA{255, 0, 255, 255}); got < 0 {
		t.Fatalf("line past last bar (bar_index+10..+40) was not drawn at x=%v y=%v", lx, ly)
	}
	zx, zy := win(a, m.v.x(last+25, m.w, len(m.bars)), m.y(lastClose*0.98))
	if got := findColor(tt.Image(), int(zx)-20, int(zy)-10, int(zx)-4, int(zy)+10, color.RGBA{255, 255, 0, 255}); got < 0 {
		t.Fatalf("zero-width box text was not drawn around x=%v y=%v", zx, zy)
	}
	fx, fy := win(a, m.v.x(last+55, m.w, len(m.bars)), m.y(lastClose))
	if got := findColor(tt.Image(), int(fx)-20, int(fy)-30, int(fx)+20, int(fy)+10, color.RGBA{0, 0, 255, 255}); got < 0 {
		t.Fatalf("label past bar_index+50 was not drawn at x=%v y=%v", fx, fy)
	}
}

func TestScriptBoxPartiallyInDefaultRightMargin(t *testing.T) {
	a, dir := customApp(t)
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Default Margin Box.pine"), `//@version=5
indicator("Default Margin Box", overlay = true)
if barstate.islast
    box.new(bar_index + 3, close * 1.01, bar_index + 30, close * 0.99, border_color = color.rgb(0, 255, 255), bgcolor = color.rgb(0, 255, 255))
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	tt := newTester(a, true)
	defer tt.Close()

	m := a.mapper()
	last := len(m.bars) - 1
	bx, by := win(a, m.v.x(last+4, m.w, len(m.bars)), m.y(m.bars[last].C))
	if got := findColor(tt.Image(), int(bx)-8, int(by)-10, int(bx)+8, int(by)+10, color.RGBA{0, 255, 255, 255}); got < 0 {
		t.Fatalf("box starting at bar_index+3 was not drawn in default right margin at x=%v y=%v", bx, by)
	}
}

func TestScriptZeroWidthBoxTextPixels(t *testing.T) {
	a, dir := customApp(t)
	a.set.Chart.RightBars = 40
	a.view.offset = 40
	files, _ := readScripts(dir, nil)
	write(t, filepath.Join(dir, "Zero Box Pixels.pine"), `//@version=5
indicator("Zero Box Pixels", overlay = true)
if barstate.islast
    box.new(bar_index + 20, close * 1.005, bar_index + 20, close * 0.995, border_color = color.new(color.black, 100), bgcolor = color.new(color.black, 100), text = "888.88K", text_color = color.rgb(255, 255, 0), text_size = size.normal)
`)
	files, _ = readScripts(dir, files)
	a.takeScripts(files, false)
	tt := newTester(a, true)
	defer tt.Close()

	m := a.mapper()
	last := len(m.bars) - 1
	bx, by := win(a, m.v.x(last+20, m.w, len(m.bars)), m.y(m.bars[last].C))
	foundLeft := findColor(tt.Image(), int(bx)-20, int(by)-12, int(bx)-4, int(by)+12, color.RGBA{255, 255, 0, 255})
	foundRight := findColor(tt.Image(), int(bx)+4, int(by)-12, int(bx)+20, int(by)+12, color.RGBA{255, 255, 0, 255})
	if foundLeft < 0 || foundRight < 0 {
		t.Fatalf("zero-width box text clipped: left=%d right=%d around (%v,%v)", foundLeft, foundRight, bx, by)
	}
}

func TestScriptReversedLineExtendsIntoChart(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "Reversed Line.pine"), `//@version=5
indicator("Reversed Line", overlay=true)
if barstate.islast
    line.new(bar_index + 20, close, bar_index + 10, close, extend=extend.left, color=color.rgb(255, 0, 255), width=3)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	tt := newTester(a, true)
	defer tt.Close()
	m := a.mapper()
	x, y := win(a, m.v.x(len(m.bars)-1, m.w, len(m.bars)), m.y(m.bars[len(m.bars)-1].C))
	if findColor(tt.Image(), int(x)-20, int(y)-5, int(x)+20, int(y)+5, color.RGBA{255, 0, 255, 255}) < 0 {
		t.Fatal("reversed line did not extend into the chart")
	}
}

func TestScriptWideLabelReachesIntoChart(t *testing.T) {
	a, dir := customApp(t)
	a.view.spacing = 12
	write(t, filepath.Join(dir, "Wide Label.pine"), `//@version=5
indicator("Wide Label", overlay=true)
if barstate.islast
    label.new(bar_index + 42, close, "`+strings.Repeat("W", 200)+`", style=label.style_label_right, color=color.rgb(0, 0, 255), textcolor=color.white)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:Wide Label")
	if ind == nil {
		t.Fatalf("label script failed to load: %+v", a.notices)
	}
	tt := newTester(a, true)
	defer tt.Close()
	m := a.mapper()
	x, y := win(a, m.w-30, m.y(m.bars[len(m.bars)-1].C))
	if findColor(tt.Image(), int(x)-10, int(y)-10, int(x)+10, int(y)+10, color.RGBA{0, 0, 255, 255}) < 0 {
		s := a.seriesFor(ind)
		t.Fatalf("wide label did not reach into the chart: vm error=%v labels=%+v point=(%g,%g)", s.vm.Err, s.vm.Labels(), x, y)
	}
}

func TestScriptArrowHeadReachesIntoChart(t *testing.T) {
	a := testApp()
	sc, err := pine.Compile(`//@version=5
indicator("Edge arrow", overlay=true)
if barstate.islast
    line.new(bar_index, 20, bar_index, 80, style=line.style_arrow_right, color=color.rgb(255,0,255), width=5)
`)
	if err != nil {
		t.Fatal(err)
	}
	vm := sc.Run(nil, a.bars, nil, 0, pine.Env{})
	if vm.Err != nil {
		t.Fatal(vm.Err)
	}
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(100), mygostyle.Height(100)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, 0, func() {
				cv := canvas{p: p, r: r, main: true, x: func(int) float32 { return r.X - 6 }, y: func(v float64) float32 { return r.Y + float32(v) }}
				drawLines(cv, &indicator{}, &series{vm: vm})
			})
		})
	}, 100, 100)
	defer tt.Close()
	tt.Frame()
	if findColor(tt.Image(), 0, 60, 4, 82, color.RGBA{255, 0, 255, 255}) < 0 {
		t.Fatal("arrow head was culled while it still reached into the chart")
	}
}

func TestScriptBoxTextReachesIntoChart(t *testing.T) {
	a := testApp()
	sc, err := pine.Compile(`//@version=5
indicator("Edge box text", overlay=true)
if barstate.islast
    box.new(bar_index, 60, bar_index, 40, border_color=color.new(color.black, 100), bgcolor=color.new(color.black, 100), text="WWWWWWWWWWWW", text_color=color.rgb(255,255,0))
`)
	if err != nil {
		t.Fatal(err)
	}
	vm := sc.Run(nil, a.bars, nil, 0, pine.Env{})
	if vm.Err != nil {
		t.Fatal(vm.Err)
	}
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(100), mygostyle.Height(100)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Clip(r, 0, func() {
				cv := canvas{p: p, r: r, main: true, x: func(int) float32 { return r.X - 30 }, y: func(v float64) float32 { return r.Y + float32(v) }}
				drawBoxes(cv, &indicator{}, &series{vm: vm})
			})
		})
	}, 100, 100)
	defer tt.Close()
	tt.Frame()
	if findColor(tt.Image(), 0, 40, 30, 60, color.RGBA{255, 255, 0, 255}) < 0 {
		t.Fatal("text of a box left of the chart did not reach into it")
	}
}

func TestScriptOffsetPlotPastLastBar(t *testing.T) {
	a, dir := customApp(t)
	a.set.Chart.RightBars = 40
	a.view.offset = 40
	write(t, filepath.Join(dir, "Shifted.pine"), `//@version=5
indicator("Shifted", overlay = true)
p1 = plot(close * 1.01, "a", color = color.rgb(255, 0, 255), linewidth = 3, offset = 26)
p2 = plot(close * 0.99, "b", color = color.rgb(255, 0, 255), linewidth = 3, offset = 26)
fill(p1, p2, color = color.rgb(0, 255, 255))
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	tt := newTester(a, true)
	defer tt.Close()
	m := a.mapper()
	last := len(m.bars) - 1
	for _, k := range []int{5, 15, 25} {
		c := m.bars[last+k-26].C
		x, y := win(a, m.v.x(last+k, m.w, len(m.bars)), m.y(c*0.99))
		if findColor(tt.Image(), int(x)-4, int(y)-6, int(x)+4, int(y)+6, color.RGBA{255, 0, 255, 255}) < 0 {
			t.Fatalf("plot with offset = 26 not drawn at bar last+%d", k)
		}
		x, y = win(a, m.v.x(last+k, m.w, len(m.bars)), m.y(c))
		if findColor(tt.Image(), int(x)-4, int(y)-4, int(x)+4, int(y)+4, color.RGBA{0, 255, 255, 255}) < 0 {
			t.Fatalf("fill between plots with offset = 26 not drawn at bar last+%d", k)
		}
	}
}

// What is shifted past the newest bar is drawn there for the built-in lines
// and backgrounds too, and the prices fit it.
func TestShiftedPastLastBar(t *testing.T) {
	a, dir := customApp(t)
	a.set.Chart.RightBars = 40
	a.view.offset = 40
	write(t, filepath.Join(dir, "Ahead.pine"), `//@version=6
indicator("Ahead", overlay = true)
plot(barstate.islast ? close * 1.5 : close, "a", color = color.rgb(255, 0, 255), linewidth = 3, offset = 26)
bgcolor(color.rgb(0, 255, 255), offset = 26)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ma, _ := kindOf("ma")
	a.addIndicator(ma)
	ind := findInd(a, "ma")
	ind.Offset = 26
	ind.Colors, ind.Widths = []hexColor{hexColor(mygostyle.RGBA(255, 128, 0, 1))}, []float64{3}
	tt := newTester(a, true)
	defer tt.Close()
	m := a.mapper()
	last := len(m.bars) - 1
	near := func(bar int, price float64, c color.RGBA) bool {
		x, y := win(a, m.v.x(bar, m.w, len(m.bars)), m.y(price))
		return findColor(tt.Image(), int(x)-4, int(y)-6, int(x)+4, int(y)+6, c) >= 0
	}
	if !near(last+15, a.seriesFor(ind).at(0, last-11), color.RGBA{255, 128, 0, 255}) {
		t.Error("MA with offset 26 is not drawn at bar last+15")
	}
	if !near(last+20, m.bars[last].C*0.97, color.RGBA{0, 255, 255, 255}) {
		t.Error("bgcolor with offset 26 is not drawn at bar last+20")
	}
	if !near(last+26, m.bars[last].C*1.5, color.RGBA{255, 0, 255, 255}) {
		t.Error("the prices do not fit the plot's value at bar last+26")
	}
}
