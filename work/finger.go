package main

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	fingerSlop = 8                      // how far, in DIPs, a finger held still or tapping wanders
	fingerHold = 400 * time.Millisecond // how long it is held to put the crosshair up
	flingTau   = 325 * time.Millisecond // how a chart flung slows, as TradingView's app
	flingLeast = 0.15                   // the speed, in DIPs a millisecond, that flings it
	flingMost  = 6
	fingerRowH = 44

	penTwice = 400         // milliseconds between a double tap's presses, which the system does not count for a pen
	penNear  = 24          // and DIPs between them
	penGone  = time.Second // a pen down moves all the while: one that did not for so long, the system took
)

// chartFingers is what fingers do on a chart of a phone or tablet. One pans
// it, and flings it on; held still it puts the crosshair up, which it then
// moves, that finger and the next ones, until a tap. Two zoom and pan it
// together. MyGo's own long press ends the finger's press, so that it could
// not go on to move the crosshair without lifting: this waits for its own.
//
// A pen does as one finger. While a tool is in hand and the pen drew with it,
// fingers only pan and zoom. The palm beside a pen does nothing: MyGo keeps one
// press for the window, which the palm's end takes from the pen, whose moves
// then come as a hovering pointer's (adrift).
type chartFingers struct {
	a  *application
	cl *cell
	c  *ui.Context
	// The crosshair, and whether it shows: the chart's own pointer.
	hx, hy *float32
	over   *bool
	redraw func(was view) // tells of what an event changed

	down, moved, held bool    // on the chart; past the slop; long enough for the crosshair
	x, y              float32 // where it landed
	crossX, crossY    float32 // where the crosshair was then
	stopHold          func()
	trail             []fingerAt
	pinchX, pinchY    float32
	pinchAt, twoAt    time.Time // the last pinch; when two fingers were last on it

	pen, adrift bool      // the pen is down; its press was lost to the palm
	byPen       bool      // what was last on the chart is a pen, which leaves no pointer hovering
	penAt       time.Time // when it last did something
	tapX, tapY  float32   // its last press, and how many came in a row
	tapMs       float64
	taps        int

	pans   bool      // this finger only pans: the pen has the tool
	before *inkState // the drawings as this finger landed, unless it pans
}

// inkState is what a finger that places or drags a drawing changes.
type inkState struct {
	drawings   []drawing
	undo, redo [][]drawing
	creating   *drawing
	stage      int
	tool       string
	ruler      ruler
	sel        int64
	editText   bool
}

func (a *application) inkState() *inkState {
	s := &inkState{cloneDrawings(a.set.Drawings[a.symbol]), a.undo, a.redo, nil, a.stage, a.tool, a.ruler, a.sel, a.editText}
	if a.creating != nil {
		d := cloneDrawing(*a.creating)
		s.creating = &d
	}
	return s
}

// takeBack undoes what a finger did that turned out to be a palm, or the first
// of two.
func (a *application) takeBack(s *inkState) {
	a.setDrawings(s.drawings)
	a.undo, a.redo, a.lastEdit = s.undo, s.redo, ""
	a.creating, a.stage, a.tool, a.ruler, a.sel, a.editText = s.creating, s.stage, s.tool, s.ruler, s.sel, s.editText
	a.drag = dragNone
	a.save()
}

type fingerAt struct {
	ms float64
	x  float32
}

func (f *chartFingers) endHold() {
	if f.stopHold != nil {
		f.stopHold()
		f.stopHold = nil
	}
}

// pointer takes a finger's or the pen's events; false for a mouse's or
// trackpad's.
func (f *chartFingers) pointer(ev ui.PointerEvent) bool {
	pen := ev.Pointer == ui.PointerPen && ev.Kind != ui.PointerCancel
	if f.pen && !pen {
		if ev.Kind != ui.PointerPress || f.c.Now().Sub(f.penAt) < penGone { // the palm
			f.adrift = f.adrift || ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel
			return true
		}
		f.end(ui.PointerRelease)
	}
	switch {
	case !pen && ev.Pointer != ui.PointerTouch && !f.down:
		return false
	case !pen && ev.Kind != ui.PointerPress && !f.down:
		return true
	case pen:
		f.penAt = f.c.Now()
		switch {
		case ev.Kind == ui.PointerPress:
			if f.pen { // it lifted unheard, off the chart
				f.end(ui.PointerRelease)
			} else if f.down { // the palm landed first
				f.end(ui.PointerCancel)
			}
			f.pen, f.byPen, f.adrift = true, true, false
			ev.Clicks = f.countTaps(ev)
		case !f.pen:
			return true
		default:
			f.adrift, f.pen = false, ev.Kind == ui.PointerMove
		}
	}
	f.follow(ev)
	return true
}

// end lifts the finger or pen down where it last was.
func (f *chartFingers) end(kind ui.PointerEventKind) {
	f.pen, f.adrift = false, false
	f.follow(ui.PointerEvent{Kind: kind, X: *f.hx, Y: *f.hy})
}

func (f *chartFingers) countTaps(ev ui.PointerEvent) int {
	ms := f.ms(ev)
	if f.moved || ms-f.tapMs > penTwice || math.Hypot(float64(ev.X-f.tapX), float64(ev.Y-f.tapY)) > penNear {
		f.taps = 0
	}
	f.taps++
	f.tapX, f.tapY, f.tapMs = ev.X, ev.Y, ms
	return f.taps
}

// hover takes a pointer's moves without a press, the pen's own once adrift. It
// reports whether the crosshair is not to follow them.
func (f *chartFingers) hover(x, y float32) bool {
	if f.pen {
		if f.adrift {
			f.penAt = f.c.Now()
			f.follow(ui.PointerEvent{Kind: ui.PointerMove, X: x, Y: y, Pointer: ui.PointerPen})
		}
		return true
	}
	if f.cl.tracking || f.pinching() || f.c.Now().Sub(f.penAt) < time.Second {
		return true
	}
	f.byPen = false
	return false
}

// observe hears the pen lift that no press tells of.
func (f *chartFingers) observe(ev ui.InputEvent) {
	if f.pen && f.adrift && ev.Kind == ui.InputPointerUp && ev.Pointer == ui.PointerPen {
		f.pointer(ui.PointerEvent{Kind: ui.PointerRelease, X: ev.X, Y: ev.Y, Pointer: ui.PointerPen})
	}
}

// input hands the chart an event, without the tool in hand and the drawing
// selected from a finger that only pans.
func (f *chartFingers) input(ev ui.PointerEvent) {
	a := f.a
	if f.pans {
		tool, creating, measure, sel := a.tool, a.creating, a.ruler, a.sel
		a.tool, a.creating, a.ruler, a.sel = "", nil, ruler{}, 0
		defer func() { a.tool, a.creating, a.ruler, a.sel = tool, creating, measure, sel }()
		ev.Clicks = min(ev.Clicks, 1)
	}
	a.chartInput(ev)
}

// follow has the chart follow the finger or the pen.
func (f *chartFingers) follow(ev ui.PointerEvent) {
	a, cl := f.a, f.cl
	var was view
	a.on(cl, func() {
		was = a.view
		switch ev.Kind {
		case ui.PointerPress:
			f.press(ev)
		case ui.PointerMove:
			f.move(ev)
		case ui.PointerRelease, ui.PointerCancel:
			f.lift(ev)
		}
	})
	if ev.Kind != ui.PointerMove {
		a.publishUI()
	}
	f.redraw(was)
}

func (f *chartFingers) press(ev ui.PointerEvent) {
	a := f.a
	f.endHold()
	f.down, f.moved, f.held = true, false, false
	f.x, f.y, f.trail, f.pans, f.before = ev.X, ev.Y, f.trail[:0], false, nil
	if a.tracking {
		f.crossX, f.crossY = *f.hx, *f.hy
		if f.pen { // its tip covers nothing: the crosshair comes to it
			f.crossX, f.crossY = ev.X, ev.Y
		}
		return
	}
	if f.pen {
		a.penInk = a.inking()
	}
	f.pans = !f.pen && a.penInk && a.inking()
	before := a.inkState()
	*f.hx, *f.hy = ev.X, ev.Y
	a.menuDrawing, a.tapped = 0, 0
	f.input(ev)
	*f.over = !f.pans && a.fingerDraws()
	if a.drag != dragChart {
		f.before = before
	}
	if a.drag == dragChart && !a.inking() && ev.X < a.plotW && ev.Y < a.boxH-timeH {
		f.stopHold = f.c.After(fingerHold, f.crosshair)
	}
}

// crosshair is the finger held still: the chart lets go, the crosshair comes
// up under it.
func (f *chartFingers) crosshair() {
	f.stopHold = nil
	a, cl := f.a, f.cl
	if !f.down || f.moved || !cl.chartEl.Valid() {
		return
	}
	a.on(cl, func() {
		a.chartInput(ui.PointerEvent{Kind: ui.PointerCancel, X: f.x, Y: f.y})
		a.tracking, f.held, *f.over = true, true, true
		f.crossX, f.crossY = f.x, f.y
		if a.replay.picking {
			a.markPick(*f.hx)
		}
	})
	a.haptic()
	a.publishUI()
	f.redraw(cl.view)
}

func (f *chartFingers) move(ev ui.PointerEvent) {
	a := f.a
	if !f.moved && math.Hypot(float64(ev.X-f.x), float64(ev.Y-f.y)) > fingerSlop {
		f.moved = true
		f.endHold()
		if a.drag == dragChart { // from here on: it does not jump by the slop
			a.dragX, a.dragY = ev.X, ev.Y
		}
	}
	if a.tracking {
		if f.held || f.moved { // by as much as the finger, which need not cover it
			*f.hx = min(max(f.crossX+ev.X-f.x, 0), a.plotW-1)
			*f.hy = min(max(f.crossY+ev.Y-f.y, 0), a.boxH-timeH-1)
			if a.replay.picking { // the cut goes where the crosshair does
				a.markPick(*f.hx)
			}
		}
		return
	}
	if a.drag == dragChart && !f.moved {
		return
	}
	*f.hx, *f.hy = ev.X, ev.Y
	f.input(ev)
	*f.over = !f.pans && a.fingerDraws()
	f.trail = append(f.trail, fingerAt{f.ms(ev), ev.X})
	for len(f.trail) > 2 && f.trail[len(f.trail)-1].ms-f.trail[0].ms > 100 {
		f.trail = f.trail[1:]
	}
}

func (f *chartFingers) lift(ev ui.PointerEvent) {
	a := f.a
	f.endHold()
	f.down = false
	let := ev.Kind == ui.PointerRelease
	if a.tracking {
		if let && !f.held && !f.moved {
			a.tracking, *f.over = false, false
		}
		return
	}
	if !let {
		f.pinchAt, f.twoAt = time.Time{}, f.c.Now() // a second finger landed, or the system took this one
	} else if !f.moved { // a tap is where it landed
		ev.X, ev.Y = f.x, f.y
	}
	panned := a.drag == dragChart
	f.input(ev)
	*f.over = false
	if !let && f.before != nil {
		a.takeBack(f.before)
	}
	switch {
	case !let || !panned:
	case f.moved:
		a.fling(f.speed(f.ms(ev)), f.c.Now())
	case a.tool == "" && a.creating == nil:
		a.sel = a.tapped
	}
}

// pinch takes two fingers', or a trackpad's: the bars under them stay under
// them as they part, close and move.
func (f *chartFingers) pinch(p ui.Pinch) {
	if f.pen {
		return
	}
	a, cl := f.a, f.cl
	var was view
	a.on(cl, func() {
		was = a.view
		a.glide = glide{}
		now := f.c.Now()
		dx, dy := p.X-f.pinchX, p.Y-f.pinchY
		// After a pause, or as another finger lands, they start anew.
		follows := now.Sub(f.pinchAt) < 120*time.Millisecond && math.Hypot(float64(dx), float64(dy)) < 60
		f.pinchX, f.pinchY, f.pinchAt, f.twoAt = p.X, p.Y, now, now
		if follows && p.X <= a.plotW {
			a.view.pan(dx)
			if a.scale.manual && p.Y < a.plotH {
				a.scale.pan(dy, a.axis)
			}
		}
		if p.Scale > 0 {
			a.chartZoom(p.X, p.Y, float64(p.Scale))
		}
	})
	*f.over = cl.tracking
	f.redraw(was)
}

// pinching is whether two fingers are, or just were, on the chart: MyGo moves
// the pointer between them, which is none the user has.
func (f *chartFingers) pinching() bool {
	return f.c.Now().Sub(f.twoAt) < time.Second
}

// ms is when ev was, by the touch screen's clock where it tells.
func (f *chartFingers) ms(ev ui.PointerEvent) float64 {
	if ev.Time > 0 {
		return ev.Time
	}
	return float64(f.c.Now().UnixMicro()) / 1000
}

// speed is how fast the finger went as it lifted at now, in DIPs a
// millisecond; 0 when it had stopped.
func (f *chartFingers) speed(now float64) float64 {
	if len(f.trail) < 2 {
		return 0
	}
	first, last := f.trail[0], f.trail[len(f.trail)-1]
	if now-last.ms > 60 || last.ms-first.ms < 5 {
		return 0
	}
	return float64(last.x-first.x) / (last.ms - first.ms)
}

// fling has the chart go on at speed, in DIPs a millisecond, and slow down.
func (a *application) fling(speed float64, now time.Time) {
	if math.Abs(speed) < flingLeast {
		return
	}
	speed = min(max(speed, -flingMost), flingMost)
	a.glide = glide{pan: float32(speed * float64(flingTau.Milliseconds())), at: now, last: a.view, tau: flingTau}
}

// fingerDraws is whether the finger places or drags what the chart shows
// under it; panning, it has no crosshair.
func (a *application) fingerDraws() bool {
	return a.creating != nil || a.drag == dragDrawing || a.drag == dragCreate || a.drag == dragMeasure
}

// menu is build, whose items a finger can take where the window draws its
// menus itself, as on Android.
func (a *application) menu(build func(m *ui.Menu)) func(m *ui.Menu) {
	if !a.mobile {
		return build
	}
	return func(m *ui.Menu) {
		m.ItemStyle(s.MinHeight(fingerRowH), s.FontSize(15), s.Padding(4, 14))
		build(m)
	}
}

// gripW is how wide, across, the edge a pointer drags is: w, or for a finger
// enough to take.
func (a *application) gripW(w float32) float32 {
	if a.mobile {
		return 14
	}
	return w
}
