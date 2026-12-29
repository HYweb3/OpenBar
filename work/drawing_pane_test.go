package main

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// paneApp is a chart with the indicators keys, the drawings' magnet off.
func paneApp(t *testing.T, keys ...string) (*application, *ui.Tester) {
	t.Helper()
	a := withIndicators(keys...)
	a.set.Magnet = false
	tt := newTester(a, true)
	tt.Frame()
	return a, tt
}

// paneM is the mapper of the pane of the chart's indicator i.
func paneM(t *testing.T, a *application, i int) mapper {
	t.Helper()
	m, ok := a.mapperIn(a.indicators[i].ID)
	if !ok {
		t.Fatalf("no pane to draw on for %s", a.indicators[i].Kind)
	}
	return m
}

func clickValue(tt *ui.Tester, a *application, m mapper, x float32, v float64) {
	clickPlot(tt, a, x, m.top+m.y(v))
}

// A drawing begun in an indicator's pane is in that pane: at the indicator's
// values, taken, dragged, undone, copied and deleted there, and kept in the
// settings. The next one over the candles is the candles' again.
func TestDrawInIndicatorPane(t *testing.T) {
	a, tt := paneApp(t, "rsi", "macd")
	m := paneM(t, a, 0)
	clickTool(t, tt, "趋势线")
	clickValue(tt, a, m, 300, 40)
	clickPlot(tt, a, 500, m.top+m.y(60))
	if len(drawings(a)) != 1 || a.tool != "" {
		t.Fatalf("two clicks left %+v, tool %q", drawings(a), a.tool)
	}
	d := cloneDrawing(drawings(a)[0])
	if d.Pane != (paneRef{"rsi", a.indicators[0].ID}) || math.Abs(d.Pts[0].P-40) > 0.01 || math.Abs(d.Pts[1].P-60) > 0.01 {
		t.Fatalf("drawn at 40 and 60 of the RSI: %+v", d)
	}

	// Taken in its pane, not at its place on the candles or in the MACD's.
	x0, y0 := m.xy(d.Pts[0])
	x1, y1 := m.xy(d.Pts[1])
	x, y := (x0+x1)/2, (y0+y1)/2
	if hit, _ := a.drawingAt(x, m.top+y); hit == nil || hit.ID != d.ID {
		t.Fatalf("on the line: %+v", hit)
	}
	for _, top := range []float32{0, paneM(t, a, 1).top} {
		if hit, _ := a.drawingAt(x, top+y); hit != nil {
			t.Fatalf("taken in the pane at %v", top)
		}
	}

	dragPlot(tt, a, x, m.top+y, 0, 12)
	moved := cloneDrawing(drawings(a)[0])
	if got := m.y(moved.Pts[0].P) - y0; math.Abs(float64(got-12)) > 0.5 || moved.Pane != d.Pane {
		t.Fatalf("dragged 12 DIPs down it went %v: %+v", got, moved)
	}
	dragPlot(tt, a, x1, m.top+m.y(moved.Pts[1].P), 0, -10) // its end's grip
	if got := drawings(a)[0]; got.Pts[0] != moved.Pts[0] || got.Pts[1].P <= moved.Pts[1].P {
		t.Fatalf("its end dragged up: %+v, was %+v", got.Pts, moved.Pts)
	}
	press(tt, ui.Cmd, ui.KeyZ)
	press(tt, ui.Cmd, ui.KeyZ)
	if got := drawings(a)[0]; !slices.Equal(got.Pts, d.Pts) {
		t.Fatalf("undone: %+v, want %+v", got.Pts, d.Pts)
	}

	a.sel = d.ID
	if cp, ok := a.duplicate(drawings(a)[0]); !ok || cp.Pane != d.Pane || math.Abs(float64(m.y(cp.Pts[0].P)-y0-16)) > 0.5 {
		t.Fatalf("the copy: %+v", cp)
	}
	a.deleteSelected()

	raw, err := json.Marshal(drawings(a)[0])
	var back drawing
	if err != nil || json.Unmarshal(raw, &back) != nil || back.Pane != d.Pane {
		t.Fatalf("kept as %s", raw)
	}

	a.rememberDrawingStyle(&drawings(a)[0])
	clickTool(t, tt, "水平线")
	clickPlot(tt, a, 600, 200)
	if got := drawings(a)[1]; got.Pane != (paneRef{}) || got.Pts[0].P < 1000 {
		t.Fatalf("drawn on the candles: %+v", got)
	}
}

// What is being drawn, or dragged, stays in the pane it began in wherever
// the pointer goes, and a click in another pane places no point of it.
func TestDrawingKeepsToItsPane(t *testing.T) {
	a, tt := paneApp(t, "rsi")
	m := paneM(t, a, 0)
	a.pickTool("trend")
	clickValue(tt, a, m, 300, 50)
	clickPlot(tt, a, 420, 150)
	if a.creating == nil || a.stage != 1 {
		t.Fatalf("a click on the candles placed a point: %+v", drawings(a))
	}
	clickValue(tt, a, m, 500, 55)
	if ds := drawings(a); len(ds) != 1 || ds[0].Pane.Kind != "rsi" || math.Abs(ds[0].Pts[1].P-55) > 0.01 {
		t.Fatalf("drawn: %+v", ds)
	}
	clickPlot(tt, a, 700, 150)
	a.pickTool("hline")
	clickPlot(tt, a, 700, a.plotH-60)
	dragPlot(tt, a, 700, a.plotH-60, 0, 90) // down into the RSI's pane
	h := drawings(a)[1]
	if h.Pane != (paneRef{}) || math.Abs(float64(a.mapper().y(h.Pts[0].P)-(a.plotH+30))) > 1 {
		t.Fatalf("dragged off the candles' pane: %+v", h)
	}
}

// The tools reading the candles draw nothing in an indicator's pane.
func TestCandleToolsStayOffIndicatorPanes(t *testing.T) {
	a, tt := paneApp(t, "rsi")
	m := paneM(t, a, 0)
	for _, kind := range []string{"long", "short", "avwap", "vprange", "measure"} {
		a.pickTool(kind)
		clickValue(tt, a, m, 300, 50)
		if len(drawings(a)) != 0 || a.creating != nil || a.ruler.state != rulerOff || a.tool != kind {
			t.Errorf("%s: %+v, in hand %q", kind, drawings(a), a.tool)
		}
		a.putDown()
	}
}

// A drawing follows its indicator: to the first of the kind where a chart
// has another, out of sight with none or with it hidden, and never to one
// of another kind that took its ID.
func TestDrawingFollowsItsIndicator(t *testing.T) {
	a, tt := paneApp(t, "rsi", "rsi")
	second := a.indicators[1].ID
	a.setDrawings([]drawing{{ID: 1, Kind: "hline", Pts: []point{{T: a.bars[0].T, P: 50}}, Pane: paneRef{"rsi", second}}})
	d := &drawings(a)[0]
	in := func(want int64, ok bool) {
		t.Helper()
		if id, got := a.paneOf(d); id != want || got != ok || a.visible(d) != ok {
			t.Fatalf("in pane %d, %v, want %d, %v", id, got, want, ok)
		}
	}
	in(second, true)
	a.indicators[1].Hidden = true
	in(0, false)
	a.indicators[1].Hidden = false
	first := a.indicators[0].ID
	a.deleteIndicator(second)
	in(first, true)
	a.deleteIndicator(first)
	in(0, false)
	a.sel = 1
	tt.Frame() // nothing to lay it out on: it is not drawn on the candles
	if hit, _ := a.drawingAt(300, 200); hit != nil {
		t.Fatalf("taken on the candles: %+v", hit)
	}
	k, _ := kindOf("macd")
	a.addIndicator(k)
	a.indicators[0].ID = second
	in(0, false)
}

// With the magnet on an anchor in an indicator's pane takes its lines'
// values, not the candles' prices.
func TestMagnetInIndicatorPane(t *testing.T) {
	a, tt := paneApp(t, "rsi")
	a.set.Magnet, a.set.StrongMagnet = true, true
	m := paneM(t, a, 0)
	i := len(a.bars) - 30
	want := a.seriesFor(&a.indicators[0]).out[0][i]
	a.pickTool("hline")
	clickPlot(tt, a, m.v.x(i, m.w, len(m.bars)), m.top+m.y(want)+9)
	if ds := drawings(a); len(ds) != 1 || ds[0].Pts[0].P != want {
		t.Fatalf("snapped to %+v, want the RSI's %v", ds, want)
	}
}

// Each pane stacks its drawings by itself, and the right-click menu there
// moves them.
func TestPaneVisualOrder(t *testing.T) {
	a, tt := paneApp(t, "rsi")
	m := paneM(t, a, 0)
	ref := paneRef{"rsi", a.indicators[0].ID}
	at := func(id int64, v float64, pane paneRef) drawing {
		return drawing{ID: id, Kind: "hline", Width: 1, Pts: []point{{T: a.bars[0].T, P: v}}, Pane: pane}
	}
	price := a.bars[len(a.bars)-1].C
	a.setDrawings([]drawing{at(1, 50, ref), at(2, price, paneRef{}), at(3, 60, ref)})
	a.cell.repaintData()
	tt.Frame()
	x, y := win(a, 300, m.top+m.y(50))
	tt.RightClickAt(testPoint(x, y))
	if a.sel != 1 {
		t.Fatalf("a right-click on the line selected %d", a.sel)
	}
	if err := tt.ChooseMenuItem("视觉顺序", "上移一层"); err != nil {
		t.Fatalf("%v in %v", err, tt.Menu())
	}
	if got := stackOf(drawings(a)); !slices.Equal(got, []int64{candlesID, 3, 2, 1}) {
		t.Fatalf("a step up made it %v", got)
	}
}

// Drawings show in their own pane only, on the retained canvas as without
// it, and in a pane that is maximized.
func TestPaneDrawingsPaint(t *testing.T) {
	for _, cached := range []bool{false, true} {
		testChartCanvas = cached
		defer func() { testChartCanvas = false }()
		a, tt := paneApp(t, "rsi", "macd")
		tt.MoveTo(testPoint(1, 1))
		tt.Frame()
		tt.Frame()
		bare := tt.Image()
		rect := func(top, h float32) ui.Rect {
			x, y := win(a, 0, top)
			return ui.Rect{X: x, Y: y + 2, W: a.plotW, H: h - 4}
		}
		m := paneM(t, a, 0)
		n := len(a.bars)
		a.setDrawings([]drawing{{ID: 1, Kind: "rect", Width: 2, Color: hx("#e91e63"), Pane: paneRef{"rsi", a.indicators[0].ID},
			Pts: []point{{T: a.bars[n-60].T, P: 60}, {T: a.bars[n-20].T, P: 40}}}})
		a.sel = 1 // its grips too
		a.save()
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		if got := pixelDiffCount(bare, img, rect(m.top, m.h)); got < 500 {
			t.Errorf("cached %v: %d pixels changed in the RSI's pane", cached, got)
		}
		macd := paneM(t, a, 1)
		if got := pixelDiffCount(bare, img, rect(macd.top, macd.h)); got != 0 {
			t.Errorf("cached %v: %d pixels changed in the MACD's pane", cached, got)
		}
		if got := pixelDiffCount(bare, img, rect(120, a.plotH-120)); got != 0 { // below the drawing bar
			t.Errorf("cached %v: %d pixels changed over the candles", cached, got)
		}
		shot(t, tt, map[bool]string{false: "pane-drawing", true: "pane-drawing-cached"}[cached])

		a.togglePane(paneTarget(a.indicators[0].ID))
		tt.Frame()
		tt.Frame()
		m = paneM(t, a, 0)
		x0, y0 := m.xy(drawings(a)[0].Pts[0])
		if hit, grip := a.drawingAt(x0, m.top+y0); m.top != 0 || hit == nil || grip < 0 {
			t.Errorf("cached %v: maximized, its corner at %v, %v: %+v, grip %d", cached, x0, y0, hit, grip)
		}
	}
}
