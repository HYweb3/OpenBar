package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// penOn puts the pen down at from and moves it by dx, dy.
func penOn(tt *ui.Tester, from ui.Point, dx, dy float32) ui.Point {
	tt.UsePointer(ui.PointerPen, 0.5)
	tt.PressButton(from, 0, 1) // the system counts no pen's taps
	return penMove(tt, from, dx, dy)
}

func penMove(tt *ui.Tester, from ui.Point, dx, dy float32) ui.Point {
	const steps = 6
	for i := 1; i <= steps; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.MoveTo(ui.Point{X: from.X + dx*float32(i)/steps, Y: from.Y + dy*float32(i)/steps})
	}
	return ui.Point{X: from.X + dx, Y: from.Y + dy}
}

// With no tool in hand a pen pans, flings, holds for the crosshair and double
// taps as a finger does, and leaves no crosshair where it lifted.
func TestPenDoesAsAFinger(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		newest, offset := cl.hoveredBar.Peek(), cl.view.offset
		tt.ReleaseButton(penOn(tt, mid, 90, 0), 0)
		tt.Frame()
		if cl.view.offset >= offset || cl.hoveredBar.Peek() != newest {
			t.Fatalf("panned from offset %v to %v, the legend at bar %d", offset, cl.view.offset, cl.hoveredBar.Peek())
		}
		let := cl.view.offset
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
		if cl.view.offset >= let {
			t.Errorf("lifted at offset %v, it did not go on", let)
		}
		tt.Advance(3 * time.Second)
		tt.Frame()

		tt.PressButton(mid, 0, 1)
		tt.Advance(time.Second)
		if !cl.tracking {
			t.Fatal("held, no crosshair")
		}
		read := cl.hoveredBar.Peek()
		tt.ReleaseButton(penMove(tt, mid, -80, 0), 0)
		tt.Frame()
		if got := cl.hoveredBar.Peek(); got != read-10 || !cl.tracking {
			t.Errorf("slid 80 to the left, from bar %d to %d, crosshair %v", read, got, cl.tracking)
		}
		tt.PressButton(mid, 0, 1)
		tt.ReleaseButton(mid, 0)
		if cl.tracking {
			t.Error("a tap left the crosshair up")
		}

		tt.Advance(3 * time.Second)
		focus := cl.paneFocus != nil
		for range 2 {
			tt.PressButton(mid, 0, 1)
			tt.ReleaseButton(mid, 0)
			tt.Advance(100 * time.Millisecond)
		}
		if (cl.paneFocus != nil) == focus {
			t.Error("a double tap did not maximize the pane")
		}
	})
}

// A stroke is the pen's from where it lands to where it lifts, whenever a palm
// comes or goes, and the palm draws nothing.
func TestPalmLeavesThePensStroke(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		palm := ui.Point{X: mid.X + 60, Y: mid.Y + 120}
		stroke := func(first, during, after func()) []point {
			t.Helper()
			had := len(a.set.Drawings["BTCUSDT"])
			tt.Advance(3 * time.Second)
			a.putDown()
			a.pickTool("brush")
			tt.Frame()
			first()
			at := penOn(tt, mid, 60, 20)
			during()
			at = penMove(tt, at, 60, 20)
			after()
			tt.ReleaseButton(at, 0)
			tt.Frame()
			ds := a.set.Drawings["BTCUSDT"]
			if len(ds) != had+1 || a.creating != nil {
				t.Fatalf("%d drawings from %d, drawing on %v", len(ds), had, a.creating != nil)
			}
			return ds[had].Pts
		}
		none := func() {}
		down, up := func() { tt.FingerDown(palm) }, func() { tt.FingerUp(palm) }
		taken := func() { tt.FingerUp(ui.Point{X: -1e6, Y: -1e6}) } // as MyGo tells it on a phone
		want := stroke(none, none, none)
		for name, c := range map[string][3]func(){
			"rests first, the system takes it": {down, taken, none},
			"rests first, lifts":               {down, up, none},
			"touches midway":                   {none, func() { down(); up() }, none},
			"rests midway to the end":          {none, down, up},
		} {
			if got := stroke(c[0], c[1], c[2]); !slices.Equal(got, want) {
				t.Errorf("a palm that %s: %d points, want %d as without", name, len(got), len(want))
			}
			if name == "rests first, lifts" && len(a.undo) != len(a.set.Drawings["BTCUSDT"]) {
				t.Errorf("%d steps to undo for %d strokes", len(a.undo), len(a.set.Drawings["BTCUSDT"]))
			}
		}
	})
}

// Once the pen draws with a tool, a finger pans with it still in hand; a tool
// picked anew is the finger's too.
func TestFingerPansWhileThePenDraws(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		a.set.StayDrawing = true
		if a.phone {
			a.phoneDraw = true
		}
		a.pickTool("trend")
		tt.Frame()
		tt.ReleaseButton(penOn(tt, mid, 90, 40), 0)
		if n := len(a.set.Drawings["BTCUSDT"]); n != 1 {
			t.Fatalf("the pen drew %d lines", n)
		}
		tt.Advance(time.Second)
		offset := cl.view.offset
		tt.FingerDown(mid)
		tt.FingerUp(swipe(tt, mid, 60, 0))
		if len(a.set.Drawings["BTCUSDT"]) != 1 || a.creating != nil || cl.view.offset == offset || a.tool != "trend" {
			t.Fatalf("a finger: %d drawings, drawing on %v, offset %v from %v, tool %q", len(a.set.Drawings["BTCUSDT"]), a.creating != nil, cl.view.offset, offset, a.tool)
		}
		a.pickTool("ray")
		tt.Advance(3 * time.Second)
		tt.Frame()
		tt.FingerDown(mid)
		tt.FingerUp(swipe(tt, mid, 60, 40))
		if n := len(a.set.Drawings["BTCUSDT"]); n != 2 {
			t.Errorf("a finger with a tool picked anew left %d drawings", n)
		}
	})
}

// The first of two fingers draws nothing with the tool in hand.
func TestPinchLeavesNoStroke(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, cl *cell, mid ui.Point) {
		for _, tool := range []string{"brush", "trend", "hline"} {
			a.pickTool(tool)
			tt.Frame()
			tt.FingerDown(mid)
			swipe(tt, mid, 20, 10)
			tt.FingerCancel() // the second lands
			if n := len(a.set.Drawings["BTCUSDT"]); n != 0 || a.creating != nil || a.tool != tool || len(a.undo) != 0 {
				t.Errorf("%s: %d drawings, drawing on %v, tool %q, %d to undo", tool, n, a.creating != nil, a.tool, len(a.undo))
			}
			a.putDown()
		}
	})
}

// A finger held on a watchlist's row drags it on, or opens its menu when it
// lifts there; one that does not wait scrolls.
func TestFingerMovesWatchRows(t *testing.T) {
	onTouchScreens(t, func(t *testing.T, a *application, tt *ui.Tester, _ *cell, _ ui.Point) {
		if a.phone {
			a.showPhoneWatch(true)
			tt.Frame()
			tt.Frame()
		}
		row := func(s string) ui.Point {
			t.Helper()
			r, ok := tt.Find(s)
			if !ok {
				t.Fatalf("no %s", s)
			}
			return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		}
		was, shown := slices.Clone(a.set.Watch), a.symbol
		p := row("SOL")
		tt.FingerDown(p)
		tt.FingerUp(swipe(tt, p, 0, 100))
		if !slices.Equal(a.set.Watch, was) {
			t.Fatalf("a swipe moved rows: %v", a.set.Watch)
		}
		tt.Advance(3 * time.Second)
		tt.Frame()

		p = row("SOL")
		tt.FingerDown(p)
		tt.Advance(time.Second)
		if len(tt.Menu()) != 0 {
			t.Fatal("the menu opened under the finger")
		}
		tt.FingerUp(swipe(tt, p, 0, 2*quoteRowH))
		tt.Frame()
		tt.Frame()
		want := []string{"BTCUSDT", "ETHUSDT", "BNBUSDT", "XRPUSDT", "SOLUSDT", "DOGEUSDT", "SUIUSDT", "ADAUSDT"}
		if !slices.Equal(a.set.Watch, want) || len(tt.Menu()) != 0 {
			t.Fatalf("SOL dragged two rows down: %v, menu %v", a.set.Watch, tt.Menu())
		}

		for _, c := range []struct {
			sym, item string
			at        int
		}{{"SOLUSDT", "上移", 3}, {"SOLUSDT", "下移", 4}, {"SOLUSDT", "置顶", 0}} {
			hold(tt, row(c.sym[:3]))
			choose(t, tt, c.item)
			if got := slices.Index(a.set.Watch, c.sym); got != c.at || a.symbol != shown {
				t.Fatalf("%s: %s at %d, want %d; the chart shows %s", c.item, c.sym, got, c.at, a.symbol)
			}
		}
	})
}
