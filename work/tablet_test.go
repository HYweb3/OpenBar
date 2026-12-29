package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func hold(tt *ui.Tester, p ui.Point) {
	tt.FingerDown(p)
	tt.Advance(time.Second)
	tt.FingerUp(p)
	tt.Frame()
}

func tap(tt *ui.Tester, p ui.Point) {
	tt.FingerDown(p)
	tt.FingerUp(p)
	tt.Frame()
	tt.Frame()
}

// A tablet keeps the desktop's columns, the charts most of the width when it
// is upright, their values read out in full; a width dragged stays.
func TestTabletColumns(t *testing.T) {
	for _, c := range []struct {
		name  string
		w, h  float32
		watch float32
	}{
		{"mini", 744, 1089, watchMinW},
		{"11 inch", 834, 1150, 834 * 0.35},
		{"11 inch on its side", 1210, 790, watchW},
	} {
		a, tt := phoneApp(c.w, c.h)
		if got := a.watchWidth(); got != c.watch {
			t.Errorf("%s: the watchlist is %v wide, want %v", c.name, got, c.watch)
		}
		cl := a.cells[0]
		if box, right := cl.legendBox, cl.chartEl.Bounds().W-axisW; box.W == 0 || box.X+box.W > right {
			t.Errorf("%s: the legend %+v runs past the prices at %v", c.name, box, right)
		}
		box := cl.legendBox
		box.X, box.Y = box.X+cl.chartEl.Bounds().X, box.Y+cl.chartEl.Bounds().Y
		if bar, ok := tt.Find("常用工具栏"); !ok || meets(bar, box) {
			t.Errorf("%s: the favorites bar %+v lies on the legend %+v", c.name, bar, box)
		}
		shot(t, tt, "tablet-"+c.name)
		a.set.Chart.WatchW = 330
		if got := a.watchWidth(); got != 330 {
			t.Errorf("%s: dragged to 330, the watchlist is %v wide", c.name, got)
		}
	}
}

// What a finger does on a phone's chart it does on a tablet's.
func TestTabletTakesFingers(t *testing.T) {
	a, tt := phoneApp(1210, 790)
	cl := a.cells[0]
	b := cl.chartEl.Bounds()
	mid := ui.Point{X: b.X + 400, Y: b.Y + 300}

	hold(tt, mid)
	offset := cl.view.offset
	tt.FingerDown(mid)
	tt.FingerMove(ui.Point{X: mid.X - 60, Y: mid.Y})
	tt.FingerMove(ui.Point{X: mid.X - 120, Y: mid.Y})
	tt.FingerUp(ui.Point{X: mid.X - 120, Y: mid.Y})
	tt.Frame()
	if !cl.tracking || cl.view.offset != offset {
		t.Fatalf("held: crosshair %v, offset %v from %v", cl.tracking, cl.view.offset, offset)
	}
	if _, ok := tt.Find("在这个价格添加警报或水平线"); !ok {
		t.Error("no ⊕ by the crosshair")
	}
	tap(tt, mid)
	if cl.tracking {
		t.Fatal("a tap left the crosshair up")
	}

	// A finger resting before it draws still draws.
	a.tool = "trend"
	a.publishUI()
	tt.Frame()
	tt.Frame()
	to := ui.Point{X: mid.X + 160, Y: mid.Y - 100}
	tt.FingerDown(mid)
	tt.Advance(time.Second)
	tt.FingerMove(ui.Point{X: mid.X + 80, Y: mid.Y - 50})
	tt.FingerMove(to)
	tt.FingerUp(to)
	tt.Frame()
	tt.Frame()
	ds := a.set.Drawings["BTCUSDT"]
	if len(ds) != 1 || ds[0].Pts[0] == ds[0].Pts[1] {
		t.Fatalf("drawn %+v", ds)
	}
	a.sel = 0
	tap(tt, ui.Point{X: mid.X + 80, Y: mid.Y - 38})
	if a.sel != ds[0].ID {
		t.Errorf("a tap beside the line selected %d, want %d", a.sel, ds[0].ID)
	}
	a.sel = 0
	hold(tt, ui.Point{X: mid.X, Y: mid.Y + 150})
	if !cl.tracking {
		t.Error("the drawing done, a long press should put the crosshair up again")
	}
}

func TestTabletLegendOpensByTap(t *testing.T) {
	a, tt := phoneApp(1210, 790)
	kind, _ := kindOf("ma")
	a.addIndicator(kind)
	a.addCompare("ETHUSDT")
	a.publishUI()
	tt.Frame()
	tt.Frame()
	for _, c := range []struct{ row, button string }{
		{"对比 " + a.compareDisplayName("ETHUSDT"), "移除对比"},
		{"", "删除指标"},
	} {
		if _, ok := tt.Find(c.button); ok {
			t.Fatalf("%s shows before a tap", c.button)
		}
		if c.row == "" {
			continue
		}
		r, ok := tt.Find(c.row)
		if !ok {
			t.Fatalf("no row %q", c.row)
		}
		tap(tt, ui.Point{X: r.X + 14, Y: r.Y + r.H/2})
		if b, ok := tt.Find(c.button); !ok || b.H < 36 {
			t.Errorf("after a tap on %q: %s at %+v, found %v", c.row, c.button, b, ok)
		}
	}
}

// Picking where a replay starts, a tap marks the bar and 开始回放 cuts there.
func TestTabletReplayMarksThenStarts(t *testing.T) {
	a, tt := phoneApp(834, 1150)
	a.startPicking()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	cl := a.cells[0]
	b := cl.chartEl.Bounds()
	tap(tt, ui.Point{X: b.X + 200, Y: b.Y + 300})
	i, ok := cl.replay.pickedBar(cl.bars)
	if !ok || cl.replay.active {
		t.Fatalf("after a tap: marked %v, replaying %v", ok, cl.replay.active)
	}
	shot(t, tt, "tablet-replay")
	click(t, tt, "开始回放")
	if !cl.replay.active || cl.replay.cut != i {
		t.Fatalf("replaying %v, cut at %d, marked %d", cl.replay.active, cl.replay.cut, i)
	}
}
