package main

import (
	"math"
	"testing"
)

// An alert's line dragged moves its price, saved as it is let go: across the
// market's price it does not fire, the chart does not pan, and the line of
// another condition of the same alert, and other alerts, stay. A press that
// does not move changes nothing.
func TestDragAlertLine(t *testing.T) {
	a := savedApp(t)
	last := a.bars[len(a.bars)-1].C
	tt := newTester(a, true)
	defer tt.Close()
	m := a.mapper()
	at := func(y float32) float64 { return a.roundPrice(a.symbol, a.shown.at(y, a.axis)) }
	above, below, floor := at(m.y(last)-120), at(m.y(last)+60), at(m.y(last)+150)
	a.set.Alerts = []priceAlert{
		{ID: 1, Symbol: a.symbol, Price: above, Cond: "cross", Once: true, Active: true, And: alertAnds{{Cond: "above", Price: floor}}},
		{ID: 2, Symbol: a.symbol, Price: floor + (below-floor)/2, Cond: "down", Active: true},
	}
	was := append([]priceAlert(nil), a.set.Alerts...)
	fired := 0
	a.notifyDesktop = func(string, string) { fired++ }
	a.checkAlerts(a.symbol, last)
	offset := a.view.offset
	drag := func(from, to float32) {
		x, y := win(a, 300, from)
		tt.MoveTo(testPoint(x, y))
		tt.PressButton(testPoint(x, y), 0, 1)
		x, y = win(a, 300, (from+to)/2)
		tt.MoveTo(testPoint(x, y))
		x, y = win(a, 300, to)
		tt.MoveTo(testPoint(x, y))
		tt.ReleaseButton(testPoint(x, y), 0)
		tt.Frame()
	}

	drag(m.y(above), m.y(above)+1)
	if a.set.Alerts[0] != was[0] {
		t.Fatalf("a press moved it: %+v", a.set.Alerts[0])
	}
	// While it is dragged the line is seen, not the crosshair over it.
	x, y := win(a, 300, m.y(above))
	tt.PressButton(testPoint(x, y), 0, 1)
	tt.MoveTo(testPoint(x, y+20))
	tt.MoveTo(testPoint(x, y+40))
	amber := 0
	for px := x - 100; px < x+100; px++ {
		if near8(tt.Image().RGBAAt(int(px), int(y+40)), a.pal.amber, 45) {
			amber++
		}
	}
	tt.MoveTo(testPoint(x, y))
	tt.ReleaseButton(testPoint(x, y), 0)
	if amber < 50 {
		t.Errorf("%d of 200 pixels of the dragged line are amber", amber)
	}
	a.set.Alerts[0] = was[0]

	drag(m.y(above), m.y(below)) // down through the price
	got := a.set.Alerts[0]
	if math.Abs(got.Price-below) > math.Abs(above-below)/50 || got.And != was[0].And || !got.Active {
		t.Fatalf("dragged to %v: %+v", below, got)
	}
	if a.set.Alerts[1] != was[1] || fired != 0 || a.view.offset != offset {
		t.Fatalf("the other alert %+v, fired %d, panned %v", a.set.Alerts[1], fired, a.view.offset != offset)
	}
	if saved := loadSettings(a.file).Alerts; len(saved) != 2 || saved[0] != got {
		t.Fatalf("saved %+v", saved)
	}
	a.checkAlerts(a.symbol, got.Price*0.9999)
	if fired != 1 {
		t.Fatalf("at its new price it fired %d times", fired)
	}

	a.set.Alerts[0].Active = true
	drag(m.y(floor), m.y(above)) // the condition that must hold with it
	if p := a.set.Alerts[0].And[0].Price; math.Abs(p-above) > math.Abs(above-below)/50 || a.set.Alerts[0].Price != got.Price {
		t.Fatalf("its other line dragged to %v: %+v", above, a.set.Alerts[0])
	}
}

// Each alert sounds or not as it says, one at a time.
func TestAlertSound(t *testing.T) {
	a := savedApp(t)
	sounds := 0
	a.alertSound = func() { sounds++ }
	a.alertsOpen = true
	a.openAlerts(100)
	tt := newTester(a, true)
	defer tt.Close()
	click(t, tt, "创建警报")
	click(t, tt, "声音")
	click(t, tt, "创建警报")
	if as := a.set.Alerts; len(as) != 2 || as[0].NoSound || !as[1].NoSound || sounds != 0 {
		t.Fatalf("%d sounds, alerts %+v", sounds, as)
	}
	click(t, tt, "声音")
	if sounds != 1 {
		t.Fatalf("switched on, it is heard %d times", sounds)
	}
	for _, p := range []float64{99, 101} {
		a.checkAlerts(a.symbol, p)
	}
	if sounds != 2 || len(a.notices) < 2 {
		t.Fatalf("both fired, %d sounds with %d notices", sounds-1, len(a.notices))
	}
}
