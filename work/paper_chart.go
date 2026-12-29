package main

import (
	"math"
	"slices"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The paper account on the chart: each open position's line and tag, after
// TradingView's. A tag reads the side, the entry and the gain; beside it TP
// and SL, dragged up or down to where its take-profit or stop-loss goes,
// and × closing it. A stop set has its own line and tag, dragged to move it,
// with × taking it off. The tags step aside from one another where their
// prices are close.

// A paperPart is the piece of a tag the pointer is on.
type paperPart int8

const (
	partNone    paperPart = iota
	partClose             // the position's ×
	partSL                // its SL handle or stop-loss tag, dragged
	partTP                // its TP handle or take-profit tag, dragged
	partClearSL           // the × on its stop-loss tag
	partClearTP
)

// loss is whether the part is of the stop-loss.
func (p paperPart) loss() bool { return p == partSL || p == partClearSL }

// paperHit is a piece of a tag as the last frame drew it, in the chart's
// box, and the position it is of.
type paperHit struct {
	r    ui.Rect
	id   int
	part paperPart
}

// paperGrab is a position's stop being dragged: partSL or partTP, and the
// price the pointer has it at, 0 till it moves.
type paperGrab struct {
	id    int
	part  paperPart
	price float64
}

// paperShown is the paper account whose trades the chart shows, the market
// they are in for it, and the newest time it shows: the replay's, the one it
// follows' for a chart following another's (its bars end at that time), none
// if that is of another market, or live the account's in the chart's market.
func (a *application) paperShown() (*paperAccount, string, int64) {
	switch r := &a.replay; {
	case r.lead != nil && r.lead.symbol != a.symbol:
		return nil, "", 0
	case r.lead != nil:
		return &r.lead.replay.sim, "", math.MaxInt64
	case r.active:
		return &r.sim, "", a.replayAt()
	}
	if a.set.Paper.On {
		return &a.set.Paper.Acct, a.symbol, math.MaxInt64
	}
	return nil, "", 0
}

// paperDesk is the account the chart's tags act on, with the price and time
// they act at: the replay's at its newest bar, or live the one trading the
// chart's market at the price heard. live is whether it is kept on disk.
func (a *application) paperDesk() (acct *paperAccount, price float64, at int64, live bool) {
	switch acct, _, _ = a.paperShown(); {
	case acct == nil:
		return nil, 0, 0, false
	case a.replay.active:
		if len(a.bars) == 0 {
			return nil, 0, 0, false
		}
		at = a.replayAt()
		if lead := a.replay.lead; lead != nil { // the same time, so the same price
			a.on(lead, func() { at = a.replayAt() })
		}
		return acct, a.bars[len(a.bars)-1].C, at, false
	}
	return acct, a.paperMark(), time.Now().UnixMilli(), true
}

// paperHitAt is the piece of a tag at x, y in the chart's box.
func (a *application) paperHitAt(x, y float32) (paperHit, bool) {
	for _, h := range slices.Backward(a.paperHits) {
		if x >= h.r.X && x < h.r.X+h.r.W && y >= h.r.Y && y < h.r.Y+h.r.H {
			return h, true
		}
	}
	return paperHit{}, false
}

// paperInput is the pointer on the tags: a press on × closes the position
// or takes its stop off; one on TP, SL or a stop's tag drags it, and it is
// set where it is let go, if on its side of the price. It goes before the
// drawings and the panning, the tags being on top of them.
func (a *application) paperInput(ev ui.PointerEvent) bool {
	acct, price, at, live := a.paperDesk()
	switch ev.Kind {
	case ui.PointerPress:
		if acct == nil || ev.Button != 0 || a.tool != "" || a.creating != nil || ev.Clicks >= 2 {
			return false
		}
		h, ok := a.paperHitAt(ev.X, ev.Y)
		if !ok || acct.position(h.id) == nil {
			return false
		}
		switch h.part {
		case partClose:
			acct.close(h.id, price, at, exitManual)
		case partClearSL, partClearTP:
			acct.setStop(h.id, h.part.loss(), 0, price)
		default:
			a.drag, a.grab = dragPaper, paperGrab{id: h.id, part: h.part}
			return true
		}
		if live {
			a.save()
		}
		return true
	case ui.PointerMove:
		if a.drag != dragPaper {
			return false
		}
		if ev.Button != 0 { // let go somewhere we did not hear of
			a.drag, a.grab = dragNone, paperGrab{}
			return true
		}
		if a.shown.hi > a.shown.lo {
			a.grab.price = a.roundPrice(a.symbol, a.shown.at(min(max(ev.Y, 0), a.plotH), a.axis))
		}
		return true
	case ui.PointerRelease, ui.PointerCancel:
		if a.drag != dragPaper {
			return false
		}
		g := a.grab
		a.drag, a.grab = dragNone, paperGrab{}
		if ev.Kind == ui.PointerCancel || g.price <= 0 || acct == nil {
			return true
		}
		if !acct.setStop(g.id, g.part.loss(), g.price, price) {
			a.notify(lang.T("止损要在亏损一侧，止盈要在盈利一侧"), "")
			return true
		}
		if live {
			a.save()
		}
		return true
	}
	return false
}

// tagPiece is a box of a tag: its text, its fill and border, and what a
// press on it does.
type tagPiece struct {
	text         ui.Span
	fill, border mygostyle.Color
	part         paperPart
}

// chartTag is a tag at the right of the plot, its pieces side by side, for
// the price at y; at is where it ends up, stepped aside from the others.
type chartTag struct {
	y, at  float32
	id     int
	pieces []tagPiece
}

const (
	tagH   = float32(22)
	tagPad = float32(7)
	// tagRight keeps the tags off the plot's right edge, where the price's
	// + button follows the pointer (plusButton): it would take their clicks.
	tagRight = float32(32)
)

func (t chartTag) width(p *ui.Painter) (w float32) {
	for _, pc := range t.pieces {
		tw, _ := paintTextSize(p, 0, pc.text)
		w += tw + 2*tagPad
	}
	return w
}

// drawPaper draws the paper account's trades on the chart: their marks and
// what joins them, each open position's line and tag, the lines of the
// stops, the liquidation and the orders waiting, and the stop being dragged.
// It keeps where the tags' pieces are, for paperInput.
func (a *application) drawPaper(p *ui.Painter, plot ui.Rect, bars []market.Bar, v view, from, to int, y func(float64) float32, k palette, size, px float32, mid func(float32) float32) {
	a.paperHits = a.paperHits[:0]
	sim, sym, maxT := a.paperShown()
	n := len(bars)
	if sim == nil || n == 0 || len(a.bars) == 0 {
		return
	}
	bg := a.set.Chart.Background.or(k.bg)
	xAt := func(i int) float32 { return mid(plot.X + v.x(i, plot.W, n)) }
	inPlot := func(yy float32) bool { return yy >= plot.Y && yy <= plot.Y+plot.H }
	level := func(price float64, col mygostyle.Color, text string) {
		yy := mid(y(price))
		if !inPlot(yy) {
			return
		}
		dash(p, plot.X, yy, plot.X+plot.W, yy, max(px, 1), col, "dotted")
		tag := span(text+" "+a.commaPrice(a.symbol, price), max(size, 11), onColor(col), 600)

		w, _ := paintTextSize(p, 0, tag)
		p.Fill(ui.Rect{X: plot.X + 8, Y: yy - 9, W: w + 12, H: 18}, col, 4)
		label(p, plot.X+14, yy, tag, alignStart)
	}
	for _, o := range sim.Orders {
		if o.Symbol != sym {
			continue
		}
		col := k.up
		if o.Side < 0 {
			col = k.down
		}
		level(o.Price, col, orderText(o.Kind, o.Side))
	}
	if liq, _ := sim.liquidation(sym); liq > 0 {
		level(liq, k.amber, lang.T("强平"))
	}
	entryMark := func(side int, t int64) {
		ei, ok := replayBarIndex(bars, t, -1, maxT)
		if !ok || ei < from || ei > to {
			return
		}
		if side > 0 {
			replayTriangle(p, xAt(ei), min(y(bars[ei].L)+4, plot.Y+plot.H-11), true, k.up, bg.Alpha(0.85))
		} else {
			replayTriangle(p, xAt(ei), max(y(bars[ei].H)-4, plot.Y+11), false, k.down, bg.Alpha(0.85))
		}
	}

	// 1. Closed trades: dotted connector and entry/exit execution triangles.
	for _, tr := range sim.Trades {
		if tr.Symbol != "" && tr.Symbol != a.symbol { // the live account's in another market
			continue
		}
		ei, eOk := replayBarIndex(bars, tr.EntryTime, -1, maxT)
		xi, xOk := replayBarIndex(bars, tr.ExitTime, -1, maxT)
		if eOk && xOk && ei <= to && xi >= from {
			connCol := k.up
			if tr.PnL < 0 {
				connCol = k.down
			}
			strokeLine(p, xAt(ei), mid(y(tr.Entry)), xAt(xi), mid(y(tr.Exit)), max(px, 1.25), connCol.Alpha(0.55), lineDotted)
		}
		entryMark(tr.Side, tr.EntryTime)
		entryMark(-tr.Side, tr.ExitTime) // closing a long sells, a short buys
	}

	// 2. Open positions: entry marks and lines, and the tags of them and of
	// their stops.
	cur := a.bars[len(a.bars)-1].C
	tagSize := max(size, 11.5)
	var tags []chartTag
	stopTag := func(pos paperPosition, part paperPart, at float64) {
		col, name, off := k.up, lang.T("止盈"), partClearTP
		if part == partSL {
			col, name, off = k.down, lang.T("止损"), partClearSL
		}
		grabbed := a.drag == dragPaper && a.grab.id == pos.ID && a.grab.part == part
		if grabbed && !stopFits(pos.Side, part == partSL, at, cur) {
			col = k.amber // let go here, it would not be set
		}
		yy := mid(y(at))
		if inPlot(yy) {
			dash(p, plot.X, yy, plot.X+plot.W, yy, max(px, 1.25), col, "")
		}
		gain := pos.gain(at)
		t := chartTag{y: yy, id: pos.ID, pieces: []tagPiece{
			{span(name+" "+a.commaPrice(a.symbol, at), tagSize, onColor(col), 600), col, col, part},
			{span(formatSignedUSD(gain)+" ("+pctText(pos.movePct(at), 1)+")", tagSize, k.move(gain), 600), k.field, col, part},
		}}
		if !grabbed {
			t.pieces = append(t.pieces, tagPiece{span("×", tagSize+1, k.text, 600), k.field, col, off})
		}
		tags = append(tags, t)
	}
	for _, pos := range sim.in(sym) {
		col := k.up
		if pos.Side < 0 {
			col = k.down
		}
		entryMark(pos.Side, pos.Time)
		ey := mid(y(pos.Entry))
		if inPlot(ey) {
			dash(p, plot.X, ey, plot.X+plot.W, ey, max(px, 1.25), col, "")
		}
		gain := pos.gain(cur)
		t := chartTag{y: ey, id: pos.ID, pieces: []tagPiece{
			{span(positionSideText(pos.Side)+" "+a.commaPrice(a.symbol, pos.Entry), tagSize, onColor(col), 600), col, col, partNone},
			{span(formatSignedUSD(gain)+" ("+pctText(pos.movePct(cur), 1)+")", tagSize, k.move(gain), 600), k.field, col, partNone},
		}}
		grabbing := func(part paperPart) bool { return a.drag == dragPaper && a.grab.id == pos.ID && a.grab.part == part }
		for _, s := range []struct {
			part  paperPart
			text  string
			set   float64
			color mygostyle.Color
		}{{partTP, "TP", pos.TP, k.up}, {partSL, "SL", pos.SL, k.down}} {
			if s.set == 0 && !grabbing(s.part) {
				t.pieces = append(t.pieces, tagPiece{span(s.text, tagSize, s.color, 700), k.field, s.color, s.part})
			}
		}
		t.pieces = append(t.pieces, tagPiece{span("×", tagSize+1, k.text, 600), k.field, col, partClose})
		tags = append(tags, t)
		for _, s := range []struct {
			part paperPart
			at   float64
		}{{partTP, pos.TP}, {partSL, pos.SL}} {
			at := s.at
			if grabbing(s.part) && a.grab.price > 0 {
				at = a.grab.price
			}
			if at > 0 {
				stopTag(pos, s.part, at)
			}
		}
	}

	// The tags step down from one another where they would cover each other,
	// kept inside the plot.
	slices.SortStableFunc(tags, func(s, t chartTag) int {
		switch {
		case s.y < t.y:
			return -1
		case s.y > t.y:
			return 1
		}
		return 0
	})
	bottom := plot.Y - tagH
	for i := range tags {
		tags[i].at = max(tags[i].y-tagH/2, bottom+tagH+2, plot.Y+4)
		bottom = tags[i].at
	}
	if over := bottom + tagH - (plot.Y + plot.H - 4); over > 0 && len(tags) > 0 {
		// Pushed off the bottom: lift them all, as far as the top allows.
		lift := min(over, tags[0].at-(plot.Y+4))
		for i := range tags {
			tags[i].at -= lift
		}
	}
	for _, t := range tags {
		if t.y < plot.Y-tagH || t.y > plot.Y+plot.H+tagH {
			continue // its price is far out of sight
		}
		w := t.width(p)
		x := max(plot.X+8, plot.X+plot.W-w-tagRight)
		for i, pc := range t.pieces {
			tw, _ := paintTextSize(p, 0, pc.text)
			r := ui.Rect{X: x, Y: t.at, W: tw + 2*tagPad, H: tagH}
			p.Fill(r, pc.fill, 4)
			if i > 0 || pc.fill != pc.border {
				p.Border(r, pc.border, 1, 4)
			}
			label(p, x+tagPad, t.at+tagH/2, pc.text, alignStart)
			if pc.part != partNone {
				a.paperHits = append(a.paperHits, paperHit{ui.Rect{X: r.X - plot.X, Y: r.Y - plot.Y, W: r.W, H: r.H}, t.id, pc.part})
			}
			x += r.W
		}
	}
}
