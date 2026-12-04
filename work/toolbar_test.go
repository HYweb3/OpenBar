package main

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The top bar's bar size shows its label on one line, whole, whichever is
// chosen: not wrapped onto two lines (27 pixels tall), not cut to an
// ellipsis (2).
func TestIntervalLabelsStayWhole(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	for _, iv := range intervals {
		a.openSynced(a.symbol, iv.key)
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find(iv.label)
		if !ok {
			t.Fatalf("%s chosen: not on the top bar", iv.label)
		}
		if box := inkBox(tt.Image(), r); box[1] < 8 || box[1] > 16 {
			t.Errorf("%s chosen: it takes %dx%d pixels", iv.label, box[0], box[1])
		}
	}
}

// inkBox is the width and height of what r holds besides its background,
// the color a little in from its left edge.
func inkBox(img *image.RGBA, r ui.Rect) [2]int {
	return inkBoxOn(img, r, img.RGBAAt(int(r.X)+3, (int(r.Y)+int(r.Y+r.H))/2))
}

// inkBoxOn is inkBox on a background known to be bg.
func inkBoxOn(img *image.RGBA, r ui.Rect, bg color.RGBA) [2]int {
	x0, y0, x1, y1 := int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)
	diff := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	left, right, top, bottom := x1, x0-1, y1, y0-1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if c := img.RGBAAt(x, y); diff(c.R, bg.R)+diff(c.G, bg.G)+diff(c.B, bg.B) > 90 {
				left, right, top, bottom = min(left, x), max(right, x), min(top, y), max(bottom, y)
			}
		}
	}
	return [2]int{max(right-left+1, 0), max(bottom-top+1, 0)}
}

// Pinned from the bar sizes' menu, the starred ones are buttons on the top
// bar, a click from showing, as TradingView's favorites; a window too
// narrow for them folds them back into the menu.
func TestStarredIntervalsPinnedToTheBar(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	if _, ok := tt.Find("4小时"); ok {
		t.Fatal("4小时 is on the top bar before the starred are pinned")
	}
	click(t, tt, "切换周期")
	click(t, tt, "常用周期固定在顶栏")
	click(t, tt, "切换周期") // closes the menu
	if !a.set.IntervalsOnBar || a.ivMenu {
		t.Fatalf("pinned %v, menu open %v", a.set.IntervalsOnBar, a.ivMenu)
	}
	shot(t, tt, "intervals-pinned")
	click(t, tt, "15分")
	if a.interval != "15m" || a.ivMenu {
		t.Fatalf("after a click on 15分: %s, menu open %v", a.interval, a.ivMenu)
	}
	tt.SetSize(900, 820)
	for range 6 {
		tt.Frame()
	}
	if _, ok := tt.Find("4小时"); ok {
		t.Error("4小时 is still on the top bar of a window 900 wide")
	}
	if a.bar.fold < foldStarred {
		t.Errorf("900 wide, the top bar folds to %d", a.bar.fold)
	}
}
