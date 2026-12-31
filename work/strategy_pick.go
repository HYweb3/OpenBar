package main

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"candle/pine"
)

// A strategyPick is the trade picked in the backtest report's list, which
// its chart rings. It is of one run: another symbol, bar size or input has
// other trades. The trade is known by what it did, not by its number, which
// older bars loaded change.
type strategyPick struct {
	ind     int64
	sym, iv string
	params  []float64
	trade   pine.StrategyTrade
}

func (a *application) strategyPickOf(ind *indicator, tr pine.StrategyTrade) *strategyPick {
	kind, _ := kindOf(ind.Kind)
	return &strategyPick{ind.ID, a.symbol, a.interval, slices.Clone(kind.inputs(ind.Params, ind.Times)), tr}
}

// pickStrategyTrade rings the trade pick on the chart, or none for nil.
func (a *application) pickStrategyTrade(pick *strategyPick) {
	a.stratPick = pick
	a.repaintData()
	a.publishUI()
}

func (a *application) strategyTradePicked(ind *indicator, tr pine.StrategyTrade) bool {
	p := a.stratPick
	if p == nil || p.ind != ind.ID || p.sym != a.symbol || p.iv != a.interval {
		return false
	}
	if kind, _ := kindOf(ind.Kind); !slices.Equal(p.params, kind.inputs(ind.Params, ind.Times)) {
		return false
	}
	is := p.trade
	return is.EntryTime == tr.EntryTime && is.ExitTime == tr.ExitTime && is.Side == tr.Side &&
		is.EntryID == tr.EntryID && is.ExitID == tr.ExitID && is.Entry == tr.Entry && is.Exit == tr.Exit
}

// drawPickedTrade draws the trade picked in the report over the others: a
// line from its entry to its exit, a ring around each, and its number and
// return on the side of the entry its marker is not on. run is the chart's
// own backtest, whose trades need not be the report's.
func (a *application) drawPickedTrade(cv canvas, ind *indicator, s *series, run *pine.StrategyResult) {
	if a.stratPick == nil || ind.ID != a.stratID {
		return
	}
	kind, _ := kindOf(ind.Kind)
	res, _ := a.strategyReportResult(strategyEntry{ind: ind, kind: kind}, strategyReportRange{result: run})
	i := slices.IndexFunc(res.Trades, func(tr pine.StrategyTrade) bool { return a.strategyTradePicked(ind, tr) })
	if i < 0 {
		return
	}
	tr, p, r := res.Trades[i], cv.p, cv.r
	col := cv.k.up
	if tr.PnL < 0 {
		col = cv.k.down
	}
	halo := a.set.Chart.Background.or(cv.k.bg).Alpha(0.85)
	ex, ey := cv.x(tr.EntryBar), cv.y(tr.Entry)
	xx, xy := cv.x(tr.ExitBar), cv.y(tr.Exit)
	strokeLine(p, ex, ey, xx, xy, 5, halo, lineSolid)
	strokeLine(p, ex, ey, xx, xy, 2.5, col, lineSolid)
	for _, at := range []ui.Point{{X: ex, Y: ey}, {X: xx, Y: xy}} {
		var ring ui.Path
		ring.Circle(at.X, at.Y, 8)
		p.StrokePath(&ring, 5, halo)
		p.StrokePath(&ring, 2.5, col)
	}
	if ex < r.X || ex > r.X+r.W {
		return
	}
	sp := span(fmt.Sprintf("#%d  %s", tr.ID, pctText(tr.ReturnPct, 2)), 11, onColor(col), 600)
	w, _ := paintTextSize(p, 0, sp)
	const h, gap = float32(19), float32(12)
	y := min(cv.y(barHigh(s, tr.EntryBar)), ey-8) - gap - h
	if tr.Side < 0 {
		y = max(cv.y(barLow(s, tr.EntryBar)), ey+8) + gap
	}
	box := ui.Rect{X: min(max(ex-w/2-6, r.X+4), r.X+r.W-w-16), Y: min(max(y, r.Y+4), r.Y+r.H-h-4), W: w + 12, H: h}
	p.Fill(box, col, 4)
	label(p, box.X+6, box.Y+h/2, sp, alignStart)
}
