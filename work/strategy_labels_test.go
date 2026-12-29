package main

import (
	"image/color"
	"slices"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// orderScript fills orders of every kind on known bars of a flat market: the
// orders of bar n fill on bar n+1.
const orderScript = `//@version=6
strategy("Orders", overlay = true, pyramiding = 5)
if bar_index == 520
    strategy.entry("L0", strategy.long, qty = 1)
    strategy.entry("L1", strategy.long, qty = 1, comment = "Grid 1")
if bar_index == 530
    strategy.exit("TP_0", "L0", limit = 1, comment = "any", comment_profit = "TP hit")
    strategy.exit("X1", "L1", limit = 1)
if bar_index == 540
    strategy.entry("S", strategy.short, qty = 1)
if bar_index == 550
    strategy.exit("SX", "S", stop = 1, comment_loss = "SL hit")
if bar_index == 560
    strategy.entry("L2", strategy.long, qty = 1)
if bar_index == 570
    strategy.close("L2")
if bar_index == 575
    strategy.entry("L3", strategy.long, qty = 1)
if bar_index == 580
    strategy.entry("Flip", strategy.short, qty = 1)
if bar_index == 590
    strategy.close_all(comment = "Flat")
plot(close)
`

// A marker's label is the order's comment, else its id: buys below the bar,
// sells above, a bar's own on lines of their own, a reversal's once.
func TestOrderLabelsNameEachOrder(t *testing.T) {
	a, ind := strategyApp(t, orderScript)
	type label struct {
		bar   int
		below bool
		texts string
	}
	var got []label
	for _, s := range orderStacks(a.seriesFor(ind).vm.Strategy.Signals, 0, len(a.bars)-1) {
		texts := ""
		for _, l := range s.labels {
			texts += l.text + ";"
		}
		got = append(got, label{s.bar, s.below, texts})
	}
	want := []label{
		{521, true, "L0;Grid 1;"},
		{531, false, "TP hit;X1;"},
		{541, false, "S;"},
		{551, true, "SL hit;"},
		{561, true, "L2;"},
		{571, false, "L2;"},
		{576, true, "L3;"},
		{581, false, "Flip;"},
		{591, true, "Flat;"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("labels\n%v, want\n%v", got, want)
	}
}

// Zoomed out over orders on every bar, the labels left do not cover each
// other, and there are some.
func TestOrderLabelsDoNotOverlap(t *testing.T) {
	var stacks []orderStack
	for i := range 300 {
		stacks = append(stacks, orderStack{bar: i, below: i%2 == 0, entry: true, labels: []orderTag{{"L0", 1}, {"L1", 1}, {"L2", 1}, {"L3", 1}, {"L4", 1}, {"L5", 1}}})
	}
	r := ui.Rect{W: 900, H: 400}
	placed := placeOrders(stacks, r, func(s orderStack) (float32, float32) { return float32(s.bar) * 3, 200 }, func(s string) float32 { return float32(len(s)) * 6 })
	if len(placed) < 10 {
		t.Fatalf("only %d of %d bars have labels", len(placed), len(stacks))
	}
	for i, p := range placed {
		if len(p.lines) != orderLabelLines || p.lines[orderLabelLines-1].text != "还有 3 个" {
			t.Fatalf("lines %v, want 3 orders and how many more", p.lines)
		}
		for _, q := range placed[i+1:] {
			if p.box.X < q.box.X+q.box.W && q.box.X < p.box.X+p.box.W && p.box.Y < q.box.Y+q.box.H && q.box.Y < p.box.Y+p.box.H {
				t.Fatalf("%v covers %v", p.box, q.box)
			}
		}
	}
}

// The style page's switch takes the labels off the chart and leaves the
// markers; a strategy saved before there was one shows them.
func TestOrderLabelsSwitch(t *testing.T) {
	a, ind := strategyApp(t, orderScript)
	if ind.Hide != nil {
		t.Fatalf("a strategy starts with hidden layers: %v", ind.Hide)
	}
	tt := newTester(a, true)
	defer tt.Close()
	i := 521
	x := chartLeft(a) + a.view.x(i, a.plotW, len(a.bars))
	y := chartTop(a) + a.shown.y(a.bars[i].L, a.axis)
	ink := func(r ui.Rect) int {
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		return countPixels(tt.Image(), r, func(p color.RGBA) bool { return near8(p, paletteFor(true).up, 60) })
	}
	marker, label := ui.Rect{X: x - 6, Y: y + 4, W: 12, H: 9}, ui.Rect{X: x - 20, Y: y + 16, W: 40, H: 27}
	if ink(marker) == 0 || ink(label) == 0 {
		t.Fatalf("marker ink %d, label ink %d", ink(marker), ink(label))
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	click(t, tt, "样式")
	click(t, tt, "订单标签")
	click(t, tt, "确认")
	if ink(marker) == 0 || ink(label) != 0 {
		t.Fatalf("switched off: marker ink %d, label ink %d", ink(marker), ink(label))
	}
	if saved := cloneIndicator(*ind); !saved.fix() || !saved.itemHidden(orderLabelsKey) {
		t.Fatal("the switch is not kept with the indicator")
	}
}

// The prices orders filled at are marked on their candles, an entry's on the
// left and an exit's on the right, and an exit's bar has an arrow too; the
// style page's switch takes the prices off (#247).
func TestFillPriceMarks(t *testing.T) {
	a, ind := strategyApp(t, orderScript)
	tt := newTester(a, true)
	defer tt.Close()
	tr := a.seriesFor(ind).vm.Strategy.Trades[0]
	// ink is how much of c is in a box at dx, dy off bar's middle at price.
	ink := func(bar int, price float64, dx, dy, w, h float32, c mygostyle.Color) int {
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		x := chartLeft(a) + a.view.x(bar, a.plotW, len(a.bars))
		y := chartTop(a) + a.shown.y(price, a.axis)
		return countPixels(tt.Image(), ui.Rect{X: x + dx, Y: y + dy, W: w, H: h}, func(p color.RGBA) bool { return near8(p, c, 60) })
	}
	half := a.view.spacing/2 + 1
	entry := func() int { return ink(tr.EntryBar, tr.Entry, -half-5, -4, 5, 8, paletteFor(true).up) }
	exit := func() int { return ink(tr.ExitBar, tr.Exit, half, -4, 5, 8, exitInk) }
	arrow := func() int { return ink(tr.ExitBar, a.bars[tr.ExitBar].H, -6, -13, 12, 9, exitInk) }
	if entry() == 0 || exit() == 0 || arrow() == 0 {
		t.Fatalf("ink: entry price %d, exit price %d, exit arrow %d", entry(), exit(), arrow())
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	click(t, tt, "样式")
	click(t, tt, "成交价标记")
	click(t, tt, "确认")
	if exit() != 0 || arrow() == 0 {
		t.Fatalf("switched off: exit price ink %d, exit arrow ink %d", exit(), arrow())
	}
}
