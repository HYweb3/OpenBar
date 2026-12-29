package main

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A drawing over the candles can go under them from its right-click menu,
// as TradingView's 视觉顺序: the candles then show through its fill; it
// keeps the place, it comes back on Undo, and a step up from the bottom
// crosses the candles again.
func TestDrawingVisualOrder(t *testing.T) {
	a, tt := drawApp(t)
	m := a.mapper()
	b := m.bars
	n := len(b)
	i := n - 25 // a candle with a body to look at
	for j := n - 35; j < n-15; j++ {
		if abs64(b[j].C-b[j].O) > abs64(b[i].C-b[i].O) {
			i = j
		}
	}
	hi, lo := b[i].H, b[i].L
	for _, x := range b[n-40 : n-10] {
		hi, lo = max(hi, x.H), min(lo, x.L)
	}
	body := func() s.Color {
		m := a.mapper()
		x, y := win(a, m.v.x(i, m.w, len(m.bars)), m.y((b[i].O+b[i].C)/2))
		c := tt.Image().RGBAAt(int(x), int(y))
		return s.RGBA(c.R, c.G, c.B, 1)
	}
	tt.Frame()
	bare := body()
	box := drawing{ID: 1, Kind: "rect", Pts: []point{{T: b[n-40].T, P: hi}, {T: b[n-10].T, P: lo}}, Width: 1,
		Color: hx("#e91e63"), Back: triOn, Fill: hx("#e91e63")}
	a.set.Drawings = map[string][]drawing{a.symbol: {box, {ID: 2, Kind: "hline", Pts: []point{{T: b[n-20].T, P: (hi + lo) / 2}}, Width: 1}}}
	a.cell.repaintData()
	tt.Frame()
	if body() == bare {
		t.Fatal("the box's fill does not cover the candle to begin with")
	}

	m = a.mapper()
	x, y := win(a, m.v.x(n-25, m.w, n), m.y(hi)) // on the box's top edge
	tt.RightClickAt(testPoint(x, y))
	if a.sel != 1 {
		t.Fatalf("a right-click on the box selected %d", a.sel)
	}
	if err := tt.ChooseMenuItem("视觉顺序", "置于底层"); err != nil {
		t.Fatalf("%v in %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Frame()
	if d := a.drawingByID(1); d == nil || !d.Behind {
		t.Fatalf("置于底层 left the box %+v", d)
	}
	if got := body(); got != bare {
		t.Fatalf("under the candles the box still covers them: %v, bare %v", got, bare)
	}
	if got := stackOf(a.set.Drawings[a.symbol]); !slices.Equal(got, []int64{1, candlesID, 2}) {
		t.Fatalf("the stack is %v", got)
	}
	a.restack(1, forward) // a step up crosses the candles
	if got := stackOf(a.set.Drawings[a.symbol]); !slices.Equal(got, []int64{candlesID, 1, 2}) {
		t.Fatalf("a step up made it %v", got)
	}
	a.restack(1, toFront)
	if got := stackOf(a.set.Drawings[a.symbol]); !slices.Equal(got, []int64{candlesID, 2, 1}) {
		t.Fatalf("置于顶层 made it %v", got)
	}
	a.undoDrawings()
	a.undoDrawings()
	if d := a.drawingByID(1); d == nil || !d.Behind {
		t.Fatalf("two undos left the box %+v", d)
	}
}

// A line over the candles goes under them from its legend row's menu, and
// the object tree lifts the candles over the lines, or puts them back, a step
// at a time (#228).
func TestIndicatorVisualOrder(t *testing.T) {
	a, tt := drawApp(t)
	a.indicators = nil
	a.save()
	tt.Frame()
	tt.Frame()
	b := a.bars
	i, best := 0, 0.0 // a candle whose body the average runs through
	for j := len(b) - 60; j < len(b)-20; j++ {
		avg := (b[j].C + b[j-1].C + b[j-2].C) / 3
		if in := min(avg-min(b[j].O, b[j].C), max(b[j].O, b[j].C)-avg); in > best {
			i, best = j, in
		}
	}
	if i == 0 {
		t.Fatal("no candle has the average in its body")
	}
	price := (b[i].C + b[i-1].C + b[i-2].C) / 3
	at := func() s.Color {
		tt.Frame()
		tt.Frame()
		m := a.mapper()
		x, y := win(a, m.v.x(i, m.w, len(m.bars)), m.y(price))
		c := tt.Image().RGBAAt(int(x), int(y))
		return s.RGBA(c.R, c.G, c.B, 1)
	}
	candle := at()
	ma, _ := kindOf("ma")
	first := newIndicator(ma, 1, nil)
	first.Params, first.Widths, first.Colors = []float64{3}, []float64{4}, []hexColor{hx("#00ffff")}
	second := newIndicator(ma, 2, nil)
	second.Params = []float64{30}
	rsi, _ := kindOf("rsi")
	a.indicators = []indicator{first, newIndicator(rsi, 3, nil), second}
	a.save()
	line := at()
	if line == candle {
		t.Fatal("the line does not cover the candle to begin with")
	}

	if err := tt.RightClick("MA 3"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("视觉顺序", "置于底层"); err != nil {
		t.Fatalf("%v in %v", err, tt.Menu())
	}
	if got := at(); got != candle {
		t.Fatalf("置于底层 left the line over the candle: %v, bare %v", got, candle)
	}
	if got := a.indicatorStack(); !slices.Equal(got, []int64{1, candlesID, 2}) {
		t.Fatalf("the stack is %v", got)
	}
	if a.indicators[1].ID != 3 || a.indicators[1].Behind {
		t.Fatalf("the pane's indicator moved: %+v", a.indicators)
	}
	if got := loadSettings(a.file); a.file != "" && !got.Charts[0].Indicators[0].Behind {
		t.Fatal("the order was not saved")
	}

	a.openTree()
	step := func(row, button string, want ...int64) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if !clickInRow(tt, row, button) {
			t.Fatalf("the tree has no %s for %s", button, row)
		}
		if got := a.indicatorStack(); !slices.Equal(got, want) {
			t.Fatalf("%s of %s made the stack %v, want %v", button, row, got, want)
		}
	}
	step("K线", "上移一层", 1, 2, candlesID) // the candles over both lines
	step("K线", "下移一层", 1, candlesID, 2)
	step("MA 3", "上移一层", candlesID, 1, 2)
	tt.Frame()
	tt.Frame()
	if !clickInRow(tt, "RSI 14", "隐藏指标") || clickInRow(tt, "RSI 14", "上移一层") {
		t.Fatal("an indicator in a pane of its own can cross the candles")
	}
	shot(t, tt, "tree-visual-order")
	a.treeOpen = false
	a.publishUI()
	if got := at(); got != line {
		t.Fatalf("a step up left the line at %v, over the candles %v", got, line)
	}
}

// clickInRow clicks the button named so in the object tree's row, and is
// whether it has one.
func clickInRow(tt *ui.Tester, row, button string) bool {
	all := tt.AccessAll()
	for _, r := range all {
		if r.Name != row || r.Bounds.W < 400 {
			continue
		}
		for _, b := range all {
			if y := b.Bounds.Y + b.Bounds.H/2; b.Name == button && y > r.Bounds.Y && y < r.Bounds.Y+r.Bounds.H {
				tt.ClickAt(testPoint(b.Bounds.X+b.Bounds.W/2, y))
				return true
			}
		}
	}
	return false
}
