package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// onTouchScreens runs test on a phone's chart and on a tablet's, mid being a
// point among its candles.
func onTouchScreens(t *testing.T, test func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point)) {
	for name, size := range map[string]ui.Point{"phone": {X: 393, Y: 759}, "tablet": {X: 1210, Y: 790}} {
		t.Run(name, func(t *testing.T) {
			a, tt := phoneApp(size.X, size.Y)
			cl := a.cells[0]
			b := cl.chartEl.Bounds()
			test(t, a, tt, cl, ui.Point{X: b.X + b.W*0.4, Y: b.Y + b.H*0.4})
		})
	}
}

// swipe moves the finger down by dx, dy in steps a frame apart.
func swipe(tt *ui.Tester, from ui.Point, dx, dy float32) ui.Point {
	const steps = 6
	for i := 1; i <= steps; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: from.X + dx*float32(i)/steps, Y: from.Y + dy*float32(i)/steps})
	}
	return ui.Point{X: from.X + dx, Y: from.Y + dy}
}

// barUnder is the bar at x of the window, with how far into it.
func barUnder(cl *cell, x float32) float32 {
	return cl.view.index(x-cl.chartEl.Bounds().X, cl.plotW, len(cl.bars))
}

// Held still a finger has the crosshair, and slides it on without lifting; it
// stays up for the next finger, which moves it from where it is.
func TestFingerHeldSlidesTheCrosshair(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		ticks := 0
		a.haptic = func() { ticks++ }
		offset := cl.view.offset
		tt.FingerDown(mid)
		tt.Advance(time.Second)
		if !cl.tracking || ticks != 1 {
			t.Fatalf("held: crosshair %v, %d ticks", cl.tracking, ticks)
		}
		read := cl.hoveredBar.Peek()
		end := swipe(tt, mid, -80, 0)
		if got := cl.hoveredBar.Peek(); got != read-10 { // 8 DIPs a bar
			t.Errorf("slid 80 to the left, from bar %d to %d", read, got)
		}
		tt.FingerUp(end)
		tt.Frame()
		if !cl.tracking || cl.view.offset != offset {
			t.Fatalf("lifted: crosshair %v, offset %v from %v", cl.tracking, cl.view.offset, offset)
		}
		read = cl.hoveredBar.Peek()
		low := ui.Point{X: mid.X + 40, Y: mid.Y + 60} // nowhere near it
		tt.FingerDown(low)
		tt.FingerUp(swipe(tt, low, 40, 0))
		tt.Frame()
		if got := cl.hoveredBar.Peek(); got != read+5 {
			t.Errorf("another finger, 40 to the right, took it from bar %d to %d", read, got)
		}
		tap(tt, ui.Point{X: low.X + 3, Y: low.Y + 4})
		if cl.tracking {
			t.Error("a tap left the crosshair up")
		}
	})
}

// A finger panning shows no crosshair, and flings the chart on as it lifts,
// not when it had stopped; the next finger down stops it.
func TestFingerFlingsTheChart(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		newest := cl.hoveredBar.Peek()
		tt.FingerDown(mid)
		end := swipe(tt, mid, 90, 0)
		if got := cl.hoveredBar.Peek(); got != newest {
			t.Errorf("panning, the legend reads bar %d out", got)
		}
		tt.FingerUp(end)
		let := cl.view.offset
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
		on := cl.view.offset
		if on >= let {
			t.Fatalf("lifted at offset %v, 100 ms on at %v", let, on)
		}
		tt.FingerDown(mid)
		tt.FingerUp(mid)
		held := cl.view.offset
		tt.Advance(time.Second)
		tt.Frame()
		if cl.view.offset != held {
			t.Errorf("a tap at offset %v left it going to %v", held, cl.view.offset)
		}

		tt.FingerDown(mid)
		end = swipe(tt, mid, 90, 0)
		tt.Advance(300 * time.Millisecond)
		tt.FingerUp(end)
		let = cl.view.offset
		tt.Advance(time.Second)
		tt.Frame()
		if cl.view.offset != let {
			t.Errorf("stopped before lifting at %v, it went on to %v", let, cl.view.offset)
		}
	})
}

// The bar under two fingers stays under them as they part and move together,
// and no crosshair is left behind.
func TestTwoFingersZoomAndPan(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		newest, spacing := cl.hoveredBar.Peek(), cl.view.spacing
		tt.FingerDown(mid)
		tt.CancelPress() // the second finger lands
		tt.Pinch(mid, 1.001)
		under := barUnder(cl, mid.X)
		x := mid.X
		for range 6 {
			tt.Advance(16 * time.Millisecond)
			x += 15
			tt.MoveTo(ui.Point{X: x, Y: mid.Y}) // as MyGo does, between them
			tt.Pinch(ui.Point{X: x, Y: mid.Y}, 1.02)
		}
		if got := barUnder(cl, x); math.Abs(float64(got-under)) > 0.1 {
			t.Errorf("bar %.2f was under the fingers, now %.2f is", under, got)
		}
		if cl.view.spacing <= spacing {
			t.Errorf("parted, they left the bars %v wide from %v", cl.view.spacing, spacing)
		}
		if got := cl.hoveredBar.Peek(); got != newest {
			t.Errorf("a crosshair at bar %d stays behind", got)
		}
	})
}

// Panning from on top of a drawing leaves it where it is; selected by a tap,
// it takes the finger.
func TestFingerDragsOnlyTheSelectedDrawing(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		a.addHLine(cl.shown.at(mid.Y-cl.chartEl.Bounds().Y, cl.axis))
		a.sel = 0
		a.publishUI()
		tt.Frame()
		price := func() float64 { return a.set.Drawings["BTCUSDT"][0].Pts[0].P }
		was, offset := price(), cl.view.offset
		tt.FingerDown(mid)
		tt.Advance(100 * time.Millisecond)
		tt.FingerUp(swipe(tt, mid, 60, 40))
		if price() != was || cl.view.offset == offset {
			t.Fatalf("panned over the line: at %v from %v, offset %v from %v", price(), was, cl.view.offset, offset)
		}
		tt.Advance(3 * time.Second) // flung, the prices fitted again, the line is elsewhere
		tt.Frame()
		a.on(cl, func() {
			m, _ := a.mapperOf(&a.set.Drawings["BTCUSDT"][0])
			mid.Y = cl.chartEl.Bounds().Y + m.y(price())
		})
		tap(tt, mid)
		if a.sel == 0 {
			t.Fatal("a tap did not select the line")
		}
		offset = cl.view.offset
		tt.Advance(time.Second)
		tt.FingerDown(mid)
		tt.FingerUp(swipe(tt, mid, 0, 40))
		if price() == was || cl.view.offset != offset {
			t.Errorf("dragged the line selected: at %v from %v, offset %v from %v", price(), was, cl.view.offset, offset)
		}
	})
}

// A trackpad beside a tablet still opens the chart's menu, as a finger held
// does not.
func TestTabletTrackpadOpensTheMenu(t *testing.T) {
	a, tt := phoneApp(1210, 790)
	b := a.cells[0].chartEl.Bounds()
	p := ui.Point{X: b.X + 300, Y: b.Y + 250}
	hold(tt, p)
	tt.Frame()
	if tt.HasText("重置图表") {
		t.Fatal("a finger held opened the menu")
	}
	tt.RightClickAt(p)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("重置图表") {
		t.Error("the secondary button opened no menu")
	}
}

// A finger or pen panning over an alert's line leaves its price; a trackpad
// drags it.
func TestFingerLeavesAlertLines(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		price := a.roundPrice(a.symbol, cl.shown.at(mid.Y-cl.chartEl.Bounds().Y, cl.axis))
		a.set.Alerts = []priceAlert{{ID: 1, Symbol: a.symbol, Cond: "cross", Price: price, Active: true}}
		a.publishUI()
		tt.Frame()
		if _, ok := a.alertLineAt(mid.X-cl.chartEl.Bounds().X, mid.Y-cl.chartEl.Bounds().Y); !ok {
			t.Fatal("no line under the finger")
		}
		offset := cl.view.offset
		tt.FingerDown(mid)
		tt.FingerUp(swipe(tt, mid, 60, 40))
		if a.set.Alerts[0].Price != price || cl.view.offset == offset {
			t.Fatalf("a finger: alert at %v from %v, offset %v from %v", a.set.Alerts[0].Price, price, cl.view.offset, offset)
		}
		tt.Advance(3 * time.Second)
		tt.Frame()
		tt.ReleaseButton(penOn(tt, mid, 0, 40), 0)
		if a.set.Alerts[0].Price != price {
			t.Fatalf("a pen moved the alert to %v from %v", a.set.Alerts[0].Price, price)
		}
		tt.Advance(3 * time.Second)
		tt.Frame()
		y := cl.chartEl.Bounds().Y
		a.on(cl, func() { m := a.mapper(); y += m.y(price) })
		tt.UsePointer(ui.PointerMouse, 0)
		tt.Drag(ui.Point{X: mid.X, Y: y}, ui.Point{X: mid.X, Y: y + 40})
		if a.set.Alerts[0].Price >= price {
			t.Errorf("a trackpad left the alert at %v", a.set.Alerts[0].Price)
		}
	})
}
