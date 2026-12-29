package main

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A chart's drawings stack as TradingView's: one over another in the order
// they are kept, the candles among them. Those kept Behind are under the
// candles, the others over them; 视觉顺序 in a drawing's menu moves it a
// step up or down that stack, crossing the candles too, or to its top or
// bottom. Each indicator's pane is a stack of its own, the indicator in the
// candles' place.
//
// The indicators on the candles stack the same way, between the drawings
// behind and those over the candles.

// stackMove is a move of 视觉顺序's.
type stackMove int

const (
	toFront stackMove = iota
	forward
	backward
	toBack
)

var stackMoves = []struct {
	move  stackMove
	label string
}{{toFront, "置于顶层"}, {forward, "上移一层"}, {backward, "下移一层"}, {toBack, "置于底层"}}

// candlesID stands for the candles in a stack of drawings' IDs.
const candlesID = 0

// stackOf is ds bottom up by ID, the candles among them.
func stackOf(ds []drawing) []int64 {
	out := make([]int64, 0, len(ds)+1)
	for _, d := range ds {
		if d.Behind {
			out = append(out, d.ID)
		}
	}
	out = append(out, candlesID)
	for _, d := range ds {
		if !d.Behind {
			out = append(out, d.ID)
		}
	}
	return out
}

// restacked is the stack with id moved, and whether it moves.
func restacked(stack []int64, id int64, move stackMove) ([]int64, bool) {
	i := slices.Index(stack, id)
	to := i
	switch move {
	case toFront:
		to = len(stack) - 1
	case forward:
		to = min(i+1, len(stack)-1)
	case backward:
		to = max(i-1, 0)
	case toBack:
		to = 0
	}
	if i < 0 || to == i {
		return stack, false
	}
	out := slices.Delete(slices.Clone(stack), i, i+1)
	return slices.Insert(out, to, id), true
}

// restack moves drawing id of the market shown as move says.
func (a *application) restack(id int64, move stackMove) {
	ds, peers := a.set.Drawings[a.symbol], a.stackPeers(id)
	stack, ok := restacked(stackOf(peers), id, move)
	if !ok {
		return
	}
	a.remember("")
	a.set.Drawings[a.symbol] = inStackOrder(ds, stack, func(d *drawing) (int64, *bool) { return d.ID, &d.Behind })
	a.save()
}

// inStackOrder is xs with those in stack in its order, the rest keeping
// their places; of is one's ID and whether it is behind the candles.
func inStackOrder[T any](xs []T, stack []int64, of func(*T) (int64, *bool)) []T {
	byID := make(map[int64]T, len(stack))
	for i := range xs {
		if id, _ := of(&xs[i]); slices.Contains(stack, id) {
			byID[id] = xs[i]
		}
	}
	moved := make([]T, 0, len(stack))
	behind := true
	for _, id := range stack {
		if id == candlesID {
			behind = false
			continue
		}
		x := byID[id]
		_, b := of(&x)
		*b = behind
		moved = append(moved, x)
	}
	out := slices.Clone(xs)
	for i := range out {
		id, _ := of(&out[i])
		if _, ok := byID[id]; ok {
			out[i], moved = moved[0], moved[1:]
		}
	}
	return out
}

// stacks is whether an indicator of kind k can go over or under the
// candles. The volume profile, the heat map and the like have a place of
// their own.
func (k *indKind) stacks() bool {
	return !k.pane && !k.under && k.key != "vpvr" && (k.script != nil || k.paint != nil || len(k.plots) > 0)
}

// indicatorStack is the IDs of the indicators on the candles bottom up, the
// candles among them.
func (a *application) indicatorStack() []int64 {
	var under, over []int64
	for i := range a.indicators {
		ind := &a.indicators[i]
		if k, ok := kindOf(ind.Kind); !ok || !k.stacks() {
			continue
		}
		if ind.Behind {
			under = append(under, ind.ID)
		} else {
			over = append(over, ind.ID)
		}
	}
	return slices.Concat(under, []int64{candlesID}, over)
}

// restackIndicator moves indicator id, or the candles by candlesID, as move
// says.
func (a *application) restackIndicator(id int64, move stackMove) {
	stack, ok := restacked(a.indicatorStack(), id, move)
	if !ok {
		return
	}
	a.indicators = inStackOrder(a.indicators, stack, func(ind *indicator) (int64, *bool) { return ind.ID, &ind.Behind })
	a.save()
}

// stackPeers are the drawings in the pane of drawing id, bottom up.
func (a *application) stackPeers(id int64) (peers []drawing) {
	d := a.drawingByID(id)
	if d == nil {
		return nil
	}
	pane, shown := a.paneOf(d)
	for _, x := range a.set.Drawings[a.symbol] {
		if p, ok := a.paneOf(&x); p == pane && ok == shown {
			peers = append(peers, x)
		}
	}
	return peers
}

// stackMenu is 视觉顺序 for drawing id.
func (a *application) stackMenu(m *ui.Menu, id int64) {
	a.stackMoveMenu(m, stackOf(a.stackPeers(id)), id, a.restack)
}

// stackMoveMenu is 视觉顺序: the moves id can make in stack.
func (a *application) stackMoveMenu(m *ui.Menu, stack []int64, id int64, restack func(int64, stackMove)) {
	owner := a.cell
	m.Submenu(lang.T("视觉顺序"), func(m *ui.Menu) {
		for _, mv := range stackMoves {
			_, moves := restacked(stack, id, mv.move)
			m.Item(lang.T(mv.label)).ID("stack-" + mv.label).Disabled(!moves).OnClick(func() {
				a.on(owner, func() { restack(id, mv.move) })
			})
		}
	})
}
