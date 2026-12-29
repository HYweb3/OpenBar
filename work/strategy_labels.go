package main

import (
	"slices"
	"sort"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// orderLabelsKey is the order labels' layer in indicator.Hide: settings from
// before there were any have no such key, and show them.
const orderLabelsKey = "orders"

// fillPricesKey is the same of the marks at the prices orders filled at.
const fillPricesKey = "fills"

// exitInk is the color of an exit's marks, neither side's own.
var exitInk = mygostyle.RGBA(186, 104, 255, 1)

// drawFillPrices marks the prices res traded at on their bars: an entry's
// by a triangle at the bar's left edge and a line across it, an exit's by
// one at its right edge.
func drawFillPrices(cv canvas, res *pine.StrategyResult, halo mygostyle.Color) {
	half := max(cv.bw/2, 1)
	mark := func(bar int, price, dir float64, col mygostyle.Color) {
		y := cv.mid(cv.y(price))
		if bar < cv.from || bar > cv.to || y < cv.r.Y-4 || y > cv.r.Y+cv.r.H+4 {
			return
		}
		const w, h = float32(6), float32(4)
		d, tip := float32(dir), cv.x(bar)+float32(dir)*half
		var outer, tri ui.Path
		outer.MoveTo(tip-d*1.5, y).LineTo(tip+d*(w+1), y-h-1.5).LineTo(tip+d*(w+1), y+h+1.5).Close()
		cv.p.FillPath(&outer, halo)
		tri.MoveTo(tip, y).LineTo(tip+d*w, y-h).LineTo(tip+d*w, y+h).Close()
		cv.p.FillPath(&tri, col)
	}
	i0 := sort.Search(len(res.Signals), func(i int) bool { return res.Signals[i].Bar >= cv.from })
	for _, sig := range res.Signals[i0:] {
		if sig.Bar > cv.to {
			break
		}
		if sig.Kind != "entry" {
			continue
		}
		col := cv.k.up
		if sig.Side < 0 {
			col = cv.k.down
		}
		if y := cv.mid(cv.y(sig.Price)); y >= cv.r.Y && y <= cv.r.Y+cv.r.H {
			x := cv.x(sig.Bar)
			cv.p.Line(x-half, y, x+half, y, 3*cv.px, halo)
			cv.p.Line(x-half, y, x+half, y, cv.px, col)
		}
		mark(sig.Bar, sig.Price, -1, col)
	}
	for _, tr := range res.Trades {
		mark(tr.ExitBar, tr.Exit, 1, exitInk)
	}
}

const (
	orderLabelRunes = 28 // of a longer comment, what is drawn
	orderLabelLines = 4  // of one bar's orders on a side, the rest counted
	orderLabelLineH = float32(14)
)

// An orderStack is the labels of a bar's orders on one side of it: the buys
// below, the sells above. entry is whether one of them is an entry.
type orderStack struct {
	bar    int
	below  bool
	entry  bool
	labels []orderTag
}

// An orderTag is an order's comment, or its id without one. side is an
// entry's direction, 0 for an exit.
type orderTag struct {
	text string
	side int
}

// orderStacks are the labels of the fills on bars from to to, oldest first. A
// text a bar has on a side already is not repeated: a reversal is a close and
// an entry of one order, and an exit of several entries fills one by one.
func orderStacks(signals []pine.StrategySignal, from, to int) []orderStack {
	var out []orderStack
	i0 := sort.Search(len(signals), func(i int) bool { return signals[i].Bar >= from })
	for _, sig := range signals[i0:] {
		if sig.Bar > to {
			break
		}
		entry := sig.Kind == "entry"
		o := orderTag{text: orderLabelText(sig)}
		if entry {
			o.side = sig.Side
		}
		below := entry == (sig.Side > 0)
		j := slices.IndexFunc(out[max(0, len(out)-2):], func(s orderStack) bool { return s.bar == sig.Bar && s.below == below })
		if j < 0 {
			j = len(out)
			out = append(out, orderStack{bar: sig.Bar, below: below})
		} else {
			j += max(0, len(out)-2)
		}
		s := &out[j]
		s.entry = s.entry || entry
		if o.text == "" {
			continue
		}
		if dup := slices.IndexFunc(s.labels, func(l orderTag) bool { return l.text == o.text }); dup < 0 {
			s.labels = append(s.labels, o)
		} else if entry {
			s.labels[dup] = o
		}
	}
	return out
}

func orderLabelText(sig pine.StrategySignal) string {
	text := sig.Comment
	if text == "" {
		text = sig.ID
	}
	r := []rune(strings.Join(strings.Fields(lang.T(text)), " "))
	if len(r) > orderLabelRunes {
		r = append(r[:orderLabelRunes-1], '…')
	}
	return string(r)
}

// lines are the stack's labels, from the bar outwards: past orderLabelLines,
// the last line counts those left out.
func (s orderStack) lines() []orderTag {
	if len(s.labels) <= orderLabelLines {
		return s.labels
	}
	n := orderLabelLines - 1
	return append(slices.Clone(s.labels[:n]), orderTag{text: lang.F("还有 %d 个", len(s.labels)-n)})
}

// A placedOrders is a stack's lines and the room they take.
type placedOrders struct {
	box   ui.Rect
	below bool
	lines []orderTag
}

// placeOrders finds room for the stacks inside r, the newest first, and
// leaves out one that would cover another: zoomed out, some orders keep a
// readable label rather than all an unreadable one. at is a stack's bar's
// middle and its low or high.
func placeOrders(stacks []orderStack, r ui.Rect, at func(orderStack) (x, y float32), width func(string) float32) []placedOrders {
	var out []placedOrders
	for _, s := range slices.Backward(stacks) {
		x, y := at(s)
		if len(s.labels) == 0 || !(y >= r.Y && y <= r.Y+r.H) {
			continue
		}
		lines := s.lines()
		var w float32
		for _, l := range lines {
			w = max(w, width(l.text))
		}
		const gap = float32(15) // past the triangle
		h := orderLabelLineH * float32(len(lines))
		box := ui.Rect{X: x - w/2 - 3, Y: y + gap, W: w + 6, H: h}
		if !s.below {
			box.Y = y - gap - h
		}
		box.Y = min(max(box.Y, r.Y), r.Y+r.H-h)
		if slices.ContainsFunc(out, func(o placedOrders) bool {
			return box.X < o.box.X+o.box.W && o.box.X < box.X+box.W && box.Y < o.box.Y+o.box.H && o.box.Y < box.Y+box.H
		}) {
			continue
		}
		out = append(out, placedOrders{box, s.below, lines})
	}
	return out
}

// drawOrderLabels writes each order's name by its marker: entries in their
// marker's color, exits in the ink that shows on the chart's background.
func drawOrderLabels(cv canvas, s *series, stacks []orderStack, bg mygostyle.Color) {
	const size = 10.5
	ink := func(o orderTag) mygostyle.Color {
		switch {
		case o.side > 0:
			return cv.k.up
		case o.side < 0:
			return cv.k.down
		}
		return onColor(bg)
	}
	at := func(o orderStack) (float32, float32) {
		if o.below {
			return cv.x(o.bar), cv.y(barLow(s, o.bar))
		}
		return cv.x(o.bar), cv.y(barHigh(s, o.bar))
	}
	width := func(text string) float32 {
		w, _ := paintTextSize(cv.p, 0, span(text, size, bg, 600))
		return w
	}
	for _, o := range placeOrders(stacks, cv.r, at, width) {
		cv.p.Fill(o.box, bg.Alpha(0.72), 3)
		for i, l := range o.lines {
			if !o.below { // the first nearest to the bar
				i = len(o.lines) - 1 - i
			}
			label(cv.p, o.box.X+o.box.W/2, o.box.Y+orderLabelLineH*(float32(i)+0.5), span(l.text, size, ink(l), 600), alignCenter)
		}
	}
}
