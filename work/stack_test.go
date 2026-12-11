package main

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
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
