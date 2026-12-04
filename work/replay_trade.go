package main

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const (
	replayDefaultCapital = 10000.0
	replayFeeRate        = 0.0004 // 0.04% per side
)

// replayPosition is the paper account's open position during Bar Replay.
// Side is +1 for long, -1 for short, and 0 when flat.
type replayPosition struct {
	Side      int
	Qty       float64
	Entry     float64
	EntryFee  float64
	EntryTime int64
	EntryIdx  int
}

// replayTrade is a completed round-trip paper trade recorded during Bar Replay.
type replayTrade struct {
	ID        int
	Side      int
	Qty       float64
	Entry     float64
	Exit      float64
	Fee       float64
	PnL       float64
	ReturnPct float64
	EntryTime int64
	ExitTime  int64
	EntryIdx  int
	ExitIdx   int
}

// replayStats is the point-in-time performance summary of a replayAccount.
type replayStats struct {
	Initial      float64
	Equity       float64
	Cash         float64
	RealizedPnL  float64
	Unrealized   float64
	NetPnL       float64
	NetPct       float64
	TotalTrades  int
	Wins         int
	Losses       int
	WinRate      float64
	ProfitFactor float64
	MaxDrawdown  float64
	EquityCurve  []float64
}

// replayAccount holds the interactive paper trading state for a chart's Bar Replay.
type replayAccount struct {
	Initial    float64
	Cash       float64
	Pos        replayPosition
	Trades     []replayTrade
	PeakEquity float64
	MaxDDPct   float64
	Curve      []float64
	ReportOpen bool
}

func (a *replayAccount) ensureInit() {
	if a.Initial <= 0 {
		a.Initial = replayDefaultCapital
		a.Cash = replayDefaultCapital
		a.PeakEquity = replayDefaultCapital
		a.MaxDDPct = 0
		a.Curve = []float64{replayDefaultCapital}
		return
	}
	if len(a.Curve) == 0 {
		a.Curve = []float64{a.Initial}
	}
	if a.PeakEquity <= 0 {
		a.PeakEquity = max(a.Cash, a.Initial)
	}
}

func (a *replayAccount) reset() {
	a.Initial = replayDefaultCapital
	a.Cash = replayDefaultCapital
	a.Pos = replayPosition{}
	a.Trades = nil
	a.PeakEquity = replayDefaultCapital
	a.MaxDDPct = 0
	a.Curve = []float64{replayDefaultCapital}
}

func validReplayPrice(price float64) bool {
	return price > 0 && !math.IsNaN(price) && !math.IsInf(price, 0)
}

// lockedCut returns the earliest bar index replay may step back to without
// invalidating recorded paper trades or an open position, or -1 if unlocked.
func (a *replayAccount) lockedCut() int {
	lock := -1
	if a.Pos.Side != 0 {
		lock = max(lock, a.Pos.EntryIdx)
	}
	for _, tr := range a.Trades {
		lock = max(lock, tr.ExitIdx)
	}
	return lock
}

// marketOrder executes a market buy (+1) or sell (-1) at bar.C:
//   - flat: opens a 1x position sized to Cash (no-op when Cash <= 0)
//   - opposite side: closes the open position cleanly without flipping
//   - same side: scales in by Cash*0.5, capped at 2x Cash notional
func (a *replayAccount) marketOrder(side int, bar market.Bar, idx int) {
	if (side != 1 && side != -1) || !validReplayPrice(bar.C) {
		return
	}
	a.ensureInit()
	switch a.Pos.Side {
	case 0:
		if a.Cash <= 0 {
			return
		}
		notional := a.Cash
		qty := notional / bar.C
		entryFee := notional * replayFeeRate
		a.Pos = replayPosition{
			Side:      side,
			Qty:       qty,
			Entry:     bar.C,
			EntryFee:  entryFee,
			EntryTime: bar.T,
			EntryIdx:  idx,
		}
		a.onMark(bar.C)
	case -side:
		a.flatten(bar, idx)
	case side:
		if a.Cash <= 0 {
			return
		}
		curNotional := a.Pos.Qty * bar.C
		maxNotional := a.Cash * 2.0
		remaining := maxNotional - curNotional
		if remaining <= 1e-6 {
			return
		}
		addNotional := min(a.Cash*0.5, remaining)
		addQty := addNotional / bar.C
		addFee := addNotional * replayFeeRate
		totalQty := a.Pos.Qty + addQty
		a.Pos.Entry = (a.Pos.Entry*a.Pos.Qty + bar.C*addQty) / totalQty
		a.Pos.Qty = totalQty
		a.Pos.EntryFee += addFee
		a.onMark(bar.C)
	}
}

// flatten closes the open position at bar.C and records the trade.
func (a *replayAccount) flatten(bar market.Bar, idx int) bool {
	if a.Pos.Side == 0 || !validReplayPrice(bar.C) {
		return false
	}
	a.ensureInit()
	exitFee := a.Pos.Qty * bar.C * replayFeeRate
	gross := (bar.C - a.Pos.Entry) * float64(a.Pos.Side) * a.Pos.Qty
	totalFee := a.Pos.EntryFee + exitFee
	net := gross - totalFee
	retPct := 0.0
	if a.Pos.Entry > 0 {
		retPct = (bar.C - a.Pos.Entry) / a.Pos.Entry * float64(a.Pos.Side) * 100
	}
	a.Cash += net
	a.Trades = append(a.Trades, replayTrade{
		ID:        len(a.Trades) + 1,
		Side:      a.Pos.Side,
		Qty:       a.Pos.Qty,
		Entry:     a.Pos.Entry,
		Exit:      bar.C,
		Fee:       totalFee,
		PnL:       net,
		ReturnPct: retPct,
		EntryTime: a.Pos.EntryTime,
		ExitTime:  bar.T,
		EntryIdx:  a.Pos.EntryIdx,
		ExitIdx:   idx,
	})
	a.Pos = replayPosition{}
	a.Curve = append(a.Curve, a.Cash)
	a.recordEquity(a.Cash)
	return true
}

func (a *replayAccount) recordEquity(eq float64) {
	if eq > a.PeakEquity {
		a.PeakEquity = eq
	}
	if a.PeakEquity > 0 {
		if dd := (a.PeakEquity - eq) / a.PeakEquity * 100; dd > a.MaxDDPct {
			a.MaxDDPct = dd
		}
	}
}

// onMark updates peak equity and maximum drawdown at the current mark price.
func (a *replayAccount) onMark(price float64) {
	a.ensureInit()
	if !validReplayPrice(price) {
		return
	}
	a.recordEquity(a.Cash + a.unrealized(price))
}

// unrealized returns the open position's mark-to-market PnL after entry fee.
func (a *replayAccount) unrealized(price float64) float64 {
	if a.Pos.Side == 0 || !validReplayPrice(price) {
		return 0
	}
	return (price-a.Pos.Entry)*float64(a.Pos.Side)*a.Pos.Qty - a.Pos.EntryFee
}

// stats computes live performance metrics at price.
func (a *replayAccount) stats(price float64) replayStats {
	a.ensureInit()
	unr := a.unrealized(price)
	realized := a.Cash - a.Initial
	equity := a.Cash + unr
	netPnL := equity - a.Initial
	netPct := 0.0
	if a.Initial > 0 {
		netPct = netPnL / a.Initial * 100
	}
	var wins, losses int
	var sumWins, sumLosses float64
	for _, tr := range a.Trades {
		if tr.PnL > 0 {
			wins++
			sumWins += tr.PnL
		} else if tr.PnL < 0 {
			losses++
			sumLosses += -tr.PnL
		}
	}
	total := len(a.Trades)
	winRate := 0.0
	if total > 0 {
		winRate = float64(wins) / float64(total) * 100
	}
	pf := 0.0
	switch {
	case sumWins <= 0:
		pf = 0
	case sumLosses <= 0:
		pf = sumWins
	default:
		pf = sumWins / sumLosses
	}
	maxDD := a.MaxDDPct
	if peak := max(a.PeakEquity, equity); peak > 0 {
		if curDD := (peak - equity) / peak * 100; curDD > maxDD {
			maxDD = curDD
		}
	}
	curve := slices.Clone(a.Curve)
	if a.Pos.Side != 0 && validReplayPrice(price) {
		curve = append(curve, equity)
	}
	return replayStats{
		Initial:      a.Initial,
		Equity:       equity,
		Cash:         a.Cash,
		RealizedPnL:  realized,
		Unrealized:   unr,
		NetPnL:       netPnL,
		NetPct:       netPct,
		TotalTrades:  total,
		Wins:         wins,
		Losses:       losses,
		WinRate:      winRate,
		ProfitFactor: pf,
		MaxDrawdown:  maxDD,
		EquityCurve:  curve,
	}
}

func (a *application) replayOrder(side int) {
	if !a.replay.active || len(a.bars) == 0 {
		return
	}
	a.replay.sim.marketOrder(side, a.bars[len(a.bars)-1], a.replay.cut)
}

func (a *application) replayFlatten() {
	if !a.replay.active || len(a.bars) == 0 {
		return
	}
	a.replay.sim.flatten(a.bars[len(a.bars)-1], a.replay.cut)
}

func formatUSD(v float64) string {
	if math.Abs(v) < 0.005 {
		return "$0.00"
	}
	if v < 0 {
		return "-$" + commas(strconv.FormatFloat(-v, 'f', 2, 64))
	}
	return "$" + commas(strconv.FormatFloat(v, 'f', 2, 64))
}

func formatSignedUSD(v float64) string {
	if math.Abs(v) < 0.005 {
		return "+$0.00"
	}
	if v < 0 {
		return "-$" + commas(strconv.FormatFloat(-v, 'f', 2, 64))
	}
	return "+$" + commas(strconv.FormatFloat(v, 'f', 2, 64))
}

func formatWholeUSD(v float64) string {
	if math.Abs(v) < 0.5 {
		return "$0"
	}
	if v < 0 {
		return "-$" + commas(strconv.FormatFloat(-v, 'f', 0, 64))
	}
	return "$" + commas(strconv.FormatFloat(v, 'f', 0, 64))
}

func formatCompactSignedUSD(v float64) string {
	av := math.Abs(v)
	if av < 0.005 {
		return "+$0"
	}
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	switch {
	case av >= 100:
		return sign + "$" + commas(strconv.FormatFloat(av, 'f', 0, 64))
	case av >= 10:
		return sign + "$" + commas(strconv.FormatFloat(av, 'f', 1, 64))
	default:
		return sign + "$" + commas(strconv.FormatFloat(av, 'f', 2, 64))
	}
}

// replayTradeControls builds the Buy, Sell, Flatten and live PnL/stats pill
// buttons inside the floating Replay Control Bar.
func (a *application) replayTradeControls(c *ui.Context, t *ui.Theme, k palette, compact, tight bool) {
	r := &a.replay
	padX := float32(9)
	if compact {
		padX = 6
	}
	orderBtn := func(key, label, tip string, tint, ink ui.Color, side int) {
		b := ui.ButtonBase(c.Key(key)).Height(28).PaddingX(padX).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
			Label(label).Tooltip(tip).Border(1, tint.Alpha(0.45))
		bg := tint.Alpha(0.16)
		if b.Hovered() {
			bg = tint.Alpha(0.28)
		}
		b.Background(bg)
		if b.Children(func() {
			fixedText(c, ui.Span{Text: label, Size: 12.5, Weight: 600, Color: ink})
		}).Clicked() {
			a.afterBuild(func() { a.replayOrder(side) })
		}
	}
	orderBtn("replay-buy", lang.T("买入"), lang.T("按当前回放收盘价买入 / 平空"), k.up, k.upInk, 1)
	orderBtn("replay-sell", lang.T("卖出"), lang.T("按当前回放收盘价卖出 / 平多"), k.down, k.downInk, -1)

	flatOff := r.sim.Pos.Side == 0
	flat := ui.ButtonBase(c.Key("replay-flat")).Height(28).PaddingX(padX).Shrink(0).Center().Radius(6).
		Label(lang.T("平仓")).Tooltip(lang.T("按当前回放收盘价平掉持仓"))
	flatInk := t.Text
	if flatOff {
		flat.Disabled(true).Border(1, k.line.Alpha(0.6))
		flatInk = t.TextMuted.Alpha(0.45)
	} else {
		flat.Cursor(ui.CursorPointer).Border(1, k.line)
		if flat.Hovered() {
			flat.Background(k.hover)
		}
	}
	if flat.Children(func() {
		fixedText(c, ui.Span{Text: lang.T("平仓"), Size: 12.5, Weight: 500, Color: flatInk})
	}).Clicked() && !flatOff {
		a.afterBuild(a.replayFlatten)
	}

	price := 0.0
	if len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	st := r.sim.stats(price)
	var pillText string
	pillCol := t.TextMuted
	switch {
	case r.sim.Pos.Side > 0:
		if tight {
			pillText = formatCompactSignedUSD(st.Unrealized)
		} else {
			pillText = lang.F("多 %s", formatCompactSignedUSD(st.Unrealized))
		}
		pillCol = k.move(st.Unrealized)
	case r.sim.Pos.Side < 0:
		if tight {
			pillText = formatCompactSignedUSD(st.Unrealized)
		} else {
			pillText = lang.F("空 %s", formatCompactSignedUSD(st.Unrealized))
		}
		pillCol = k.move(st.Unrealized)
	case st.TotalTrades > 0:
		if compact {
			pillText = formatCompactSignedUSD(st.RealizedPnL)
		} else {
			pillText = lang.F("%s (%d笔)", formatCompactSignedUSD(st.RealizedPnL), st.TotalTrades)
		}
		pillCol = k.move(st.RealizedPnL)
	default:
		if compact {
			pillText = formatWholeUSD(st.Initial)
		} else {
			pillText = lang.F("模拟 %s", formatWholeUSD(st.Initial))
		}
		pillCol = t.Text
	}
	pill := ui.ButtonBase(c.Key("replay-stats")).Height(28).PaddingX(padX).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
		Label(lang.T("回放统计")).Tooltip(lang.T("查看模拟交易绩效与成交记录"))
	switch {
	case r.sim.ReportOpen:
		pill.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
	case pill.Hovered():
		pill.Background(k.hover).Border(1, k.line)
	default:
		pill.Background(k.bg.Alpha(0.5)).Border(1, k.line)
	}
	if pill.Children(func() {
		fixedText(c, ui.Span{Text: pillText, Size: 12, Weight: 600, Color: pillCol, Features: "tnum"})
	}).Clicked() {
		a.afterBuild(func() { a.replay.sim.ReportOpen = !a.replay.sim.ReportOpen })
	}
}

// replayBarIndex locates the display bar matching ts, using fallback in O(1)
// when displayBars aligns 1:1 with raw bars. Returns false if ts lies ahead of
// the currently visible replay history (e.g. after stepping backward).
func replayBarIndex(bars []market.Bar, ts int64, fallback int, maxT int64) (int, bool) {
	n := len(bars)
	if n == 0 || ts > max(bars[n-1].T, maxT) {
		return -1, false
	}
	if fallback >= 0 && fallback < n && bars[fallback].T == ts {
		return fallback, true
	}
	i := sort.Search(n, func(i int) bool { return bars[i].T >= ts })
	if i < n && bars[i].T == ts {
		return i, true
	}
	if i > 0 && ts >= bars[0].T {
		return i - 1, true
	}
	return -1, false
}

// replayTriangle draws an execution triangle with its tip at (x, y).
// When up is true the triangle points upward (placed below a candle low);
// when false it points downward (placed above a candle high).
func replayTriangle(p *ui.Painter, x, y float32, up bool, fill, halo ui.Color) {
	const halfW, h = float32(5.5), float32(8.5)
	dir := float32(1)
	if !up {
		dir = -1
	}
	var outer ui.Path
	outer.MoveTo(x, y-dir*1.2).LineTo(x-halfW-1.2, y+dir*(h+1)).LineTo(x+halfW+1.2, y+dir*(h+1)).Close()
	p.FillPath(&outer, halo)
	var tri ui.Path
	tri.MoveTo(x, y).LineTo(x-halfW, y+dir*h).LineTo(x+halfW, y+dir*h).Close()
	p.FillPath(&tri, fill)
}

// drawReplayTrades renders paper trade markers, entry-to-exit connectors, and
// the active open position's entry line and live PnL pill tag on the chart.
func (a *application) drawReplayTrades(p *ui.Painter, plot ui.Rect, bars []market.Bar, v view, from, to int, y func(float64) float32, k palette, size, px float32, mid func(float32) float32) {
	sim := &a.replay.sim
	n := len(bars)
	if n == 0 || (len(sim.Trades) == 0 && sim.Pos.Side == 0) {
		return
	}
	bg := a.set.Chart.Background.or(k.bg)
	xAt := func(i int) float32 { return mid(plot.X + v.x(i, plot.W, n)) }
	maxT := bars[n-1].T
	if len(a.bars) > 0 {
		maxT = max(maxT, a.bars[len(a.bars)-1].T)
	}

	// 1. Closed trades: dotted connector and entry/exit execution triangles.
	for _, tr := range sim.Trades {
		ei, eOk := replayBarIndex(bars, tr.EntryTime, tr.EntryIdx, maxT)
		xi, xOk := replayBarIndex(bars, tr.ExitTime, tr.ExitIdx, maxT)
		if eOk && xOk && ei <= to && xi >= from {
			ex, ey := xAt(ei), mid(y(tr.Entry))
			xx, xy := xAt(xi), mid(y(tr.Exit))
			connCol := k.up
			if tr.PnL < 0 {
				connCol = k.down
			}
			strokeLine(p, ex, ey, xx, xy, max(px, 1.25), connCol.Alpha(0.55), lineDotted)
		}
		if eOk && ei >= from && ei <= to {
			ex := xAt(ei)
			if tr.Side > 0 {
				tip := min(y(bars[ei].L)+4, plot.Y+plot.H-11)
				replayTriangle(p, ex, tip, true, k.up, bg.Alpha(0.85))
			} else {
				tip := max(y(bars[ei].H)-4, plot.Y+11)
				replayTriangle(p, ex, tip, false, k.down, bg.Alpha(0.85))
			}
		}
		if xOk && xi >= from && xi <= to {
			xx := xAt(xi)
			if tr.Side > 0 {
				// Long closed by selling: downward triangle above exit high.
				tip := max(y(bars[xi].H)-4, plot.Y+11)
				replayTriangle(p, xx, tip, false, k.down, bg.Alpha(0.85))
			} else {
				// Short closed by buying: upward triangle below exit low.
				tip := min(y(bars[xi].L)+4, plot.Y+plot.H-11)
				replayTriangle(p, xx, tip, true, k.up, bg.Alpha(0.85))
			}
		}
	}

	// 2. Active open position: dashed entry line, entry marker, and live PnL pill.
	pos := sim.Pos
	if pos.Side == 0 {
		return
	}
	posCol := k.up
	sideLabel := lang.T("多")
	if pos.Side < 0 {
		posCol = k.down
		sideLabel = lang.T("空")
	}
	if ei, ok := replayBarIndex(bars, pos.EntryTime, pos.EntryIdx, maxT); ok && ei >= from && ei <= to {
		ex := xAt(ei)
		if pos.Side > 0 {
			tip := min(y(bars[ei].L)+4, plot.Y+plot.H-11)
			replayTriangle(p, ex, tip, true, k.up, bg.Alpha(0.85))
		} else {
			tip := max(y(bars[ei].H)-4, plot.Y+11)
			replayTriangle(p, ex, tip, false, k.down, bg.Alpha(0.85))
		}
	}
	ey := mid(y(pos.Entry))
	if ey >= plot.Y && ey <= plot.Y+plot.H {
		dash(p, plot.X, ey, plot.X+plot.W, ey, max(px, 1.25), posCol, "")
	}
	if ey < plot.Y-14 || ey > plot.Y+plot.H+14 {
		return
	}

	curPrice := a.bars[len(a.bars)-1].C
	unr := sim.unrealized(curPrice)
	retPct := 0.0
	if pos.Entry > 0 {
		retPct = (curPrice - pos.Entry) / pos.Entry * float64(pos.Side) * 100
	}
	tagSize := max(size, 11.5)
	leftSp := span(sideLabel+" "+a.commaPrice(a.symbol, pos.Entry), tagSize, onColor(posCol), 600)
	rightSp := span(fmt.Sprintf("%s (%s)", formatSignedUSD(unr), pctText(retPct, 1)), tagSize, k.move(unr), 600)
	lw, _ := p.MeasureText(0, leftSp)
	rw, _ := p.MeasureText(0, rightSp)
	leftW := lw + 14
	rightW := rw + 14
	totalW := leftW + rightW
	const pillH = float32(22)
	rx := max(plot.X+8, plot.X+plot.W-totalW-10)
	ry := min(max(ey-pillH/2, plot.Y+4), plot.Y+plot.H-pillH-4)

	outer := ui.Rect{X: rx, Y: ry, W: totalW, H: pillH}
	p.Fill(outer, k.field, 4)
	p.Fill(ui.Rect{X: rx, Y: ry, W: leftW, H: pillH}, posCol, 4)
	if leftW > 6 {
		p.Fill(ui.Rect{X: rx + leftW - 4, Y: ry, W: 4, H: pillH}, posCol, 0)
	}
	p.Stroke(outer, posCol, 4, 1)
	label(p, rx+7, ry+pillH/2, leftSp, alignStart)
	label(p, rx+leftW+7, ry+pillH/2, rightSp, alignStart)
}

// replayReportDialog renders the Performance Report modal with KPI cards,
// native equity curve, and scrollable trade log.
func (a *application) replayReportDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.replay.sim.ReportOpen {
		return
	}
	sim := &a.replay.sim
	price := 0.0
	if len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	st := sim.stats(price)
	_, wh := c.Size()
	ui.DialogBase(c.Key("replay-report"), &sim.ReportOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(680).Height(min(640, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("回放交易统计"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "回放交易统计", "关闭回放统计", func() { sim.ReportOpen = false })
			ui.Scroll(c.Key("replay-report-body")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					base, _ := a.names(a.symbol)
					iv, _ := intervalOf(a.interval)
					sub := fmt.Sprintf("%s · %s · %s", base+a.after(a.symbol), iv.name(), lang.F("初始资金 %s · 手续费 %s", formatWholeUSD(st.Initial), "0.04%"))
					ui.Text(c, sub).FontSize(12).TextColor(t.TextMuted).Padding(0, 24, 10, 24).SingleLine()
					ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)

					winRateText := "—"
					if st.TotalTrades > 0 {
						winRateText = fmt.Sprintf("%.1f%%", st.WinRate)
					}
					pfText, pfSub := "—", ""
					switch {
					case st.TotalTrades == 0:
						pfText = "—"
					case st.Losses == 0 && st.Wins > 0:
						pfText = "∞"
						pfSub = lang.T("无亏损")
					default:
						pfText = fmt.Sprintf("%.2f", st.ProfitFactor)
					}
					ddText := "0.00%"
					ddCol := t.Text
					if st.MaxDrawdown >= 0.005 {
						ddText = fmt.Sprintf("-%.2f%%", st.MaxDrawdown)
						ddCol = k.downInk
					}
					tradesSub := lang.T("空仓")
					if sim.Pos.Side != 0 {
						tradesSub = lang.T("持仓中")
					}
					kpiCard := func(title, value, note string, valCol, noteCol ui.Color) {
						ui.Column(c).Grow(1).MinWidth(0).Height(74).Padding(10, 12).Gap(2).Radius(8).Background(k.field).Border(1, k.line).Children(func() {
							ui.Text(c, title).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
							ui.Text(c, value).FontSize(16).FontWeight(700).FontFeatures("tnum").TextColor(valCol).SingleLine()
							if note != "" {
								ui.Text(c, note).FontSize(11.5).FontFeatures("tnum").TextColor(noteCol).SingleLine()
							}
						})
					}
					ui.Column(c).FillWidth().Shrink(0).Padding(12, 24, 8, 24).Gap(8).Children(func() {
						ui.Row(c).FillWidth().Gap(8).Children(func() {
							kpiCard(lang.T("模拟权益"), formatUSD(st.Equity), lang.F("可用 %s", formatUSD(st.Cash)), t.Text, t.TextMuted)
							kpiCard(lang.T("净盈亏"), formatSignedUSD(st.NetPnL), pctText(st.NetPct, 2), k.move(st.NetPnL), k.move(st.NetPnL))
							kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", st.Wins, st.Losses), t.Text, t.TextMuted)
						})
						ui.Row(c).FillWidth().Gap(8).Children(func() {
							kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
							kpiCard(lang.T("最大回撤"), ddText, "", ddCol, t.TextMuted)
							kpiCard(lang.T("成交笔数"), strconv.Itoa(st.TotalTrades), tradesSub, t.Text, t.TextMuted)
						})
					})

					ui.Column(c).FillWidth().Shrink(0).Padding(4, 24, 10, 24).Gap(6).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T("资金曲线")).FontSize(12.5).FontWeight(600).Grow(1).SingleLine()
							ui.Text(c, lang.F("基准 %s", formatWholeUSD(st.Initial))).FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
						})
						ui.Box(c.Key("replay-equity-curve")).FillWidth().Height(130).Radius(8).Background(k.field).Border(1, k.line).
							Draw(func(p *ui.Painter, r ui.Rect) {
								drawReplayEquityCurve(p, r, st, k)
							})
					})

					ui.Row(c).FillWidth().Shrink(0).Padding(2, 24, 6, 24).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("成交记录")).FontSize(12.5).FontWeight(600).SingleLine()
						ui.Text(c, strconv.Itoa(len(sim.Trades))).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
					})
					ui.Row(c).FillWidth().Shrink(0).Height(28).Padding(0, 24).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
						ui.Text(c, "#").FontSize(11.5).TextColor(t.TextMuted).Width(32).Shrink(0).SingleLine()
						ui.Text(c, lang.T("方向")).FontSize(11.5).TextColor(t.TextMuted).Width(56).Shrink(0).SingleLine()
						ui.Text(c, lang.T("开仓价")).FontSize(11.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
						ui.Text(c, lang.T("平仓价")).FontSize(11.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
						ui.Text(c, lang.T("收益率")).FontSize(11.5).TextColor(t.TextMuted).Width(84).Shrink(0).TextAlign(ui.End).SingleLine()
						ui.Text(c, lang.T("净盈亏")).FontSize(11.5).TextColor(t.TextMuted).Width(104).Shrink(0).TextAlign(ui.End).SingleLine()
					})
					ui.Column(c).FillWidth().Children(func() {
						if len(sim.Trades) == 0 {
							ui.Column(c).FillWidth().Padding(28, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, lang.T("回放时点「买入」或「卖出」即可记录模拟成交")).FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
							})
							return
						}
						ui.Column(c).FillWidth().Padding(2, 0, 10, 0).Children(func() {
							for _, tr := range sim.Trades {
								sideText, sideTint, sideInk := lang.T("多"), k.up, k.upInk
								if tr.Side < 0 {
									sideText, sideTint, sideInk = lang.T("空"), k.down, k.downInk
								}
								pnlCol := k.move(tr.PnL)
								ui.Row(c.Key(fmt.Sprintf("replay-trade-%d", tr.ID))).FillWidth().Height(32).Shrink(0).Padding(0, 24).Gap(8).
									AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.5)).Children(func() {
									ui.Text(c, strconv.Itoa(tr.ID)).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).Width(32).Shrink(0).SingleLine()
									ui.Row(c).Width(56).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Padding(2, 7).Radius(4).Background(sideTint.Alpha(0.16)).Children(func() {
											ui.Text(c, sideText).FontSize(11.5).FontWeight(600).TextColor(sideInk).SingleLine()
										})
									})
									ui.Text(c, a.commaPrice(a.symbol, tr.Entry)).FontSize(12).FontFeatures("tnum").TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
									ui.Text(c, a.commaPrice(a.symbol, tr.Exit)).FontSize(12).FontFeatures("tnum").TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
									ui.Text(c, pctText(tr.ReturnPct, 2)).FontSize(12).FontFeatures("tnum").TextColor(pnlCol).Width(84).Shrink(0).TextAlign(ui.End).SingleLine()
									ui.Text(c, formatSignedUSD(tr.PnL)).FontSize(12).FontWeight(600).FontFeatures("tnum").TextColor(pnlCol).Width(104).Shrink(0).TextAlign(ui.End).SingleLine()
								})
							}
						})
					})
				})
			})

			ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				if ui.Button(c.Key("replay-reset-sim"), lang.T("重置模拟账户")).Clicked() {
					sim.reset()
				}
				ui.Box(c).Grow(1)
				if ui.PrimaryButton(c.Key("replay-report-close"), lang.T("关闭")).Clicked() {
					sim.ReportOpen = false
				}
			})
		})
	})
}

// drawReplayEquityCurve paints the paper account's equity polyline, translucent
// gradient fill, and dashed initial-capital reference line inside r.
func drawReplayEquityCurve(p *ui.Painter, r ui.Rect, st replayStats, k palette) {
	if r.W <= 24 || r.H <= 24 {
		return
	}
	curve := st.EquityCurve
	if len(curve) == 0 {
		curve = []float64{st.Initial}
	}
	const padL, padR, padT, padB = float32(12), float32(72), float32(14), float32(14)
	cr := ui.Rect{X: r.X + padL, Y: r.Y + padT, W: max(r.W-padL-padR, 10), H: max(r.H-padT-padB, 10)}

	lo, hi := st.Initial, st.Initial
	for _, v := range curve {
		lo, hi = min(lo, v), max(hi, v)
	}
	minSpan := max(st.Initial*0.005, 10.0)
	if hi-lo < minSpan {
		midVal := (lo + hi) / 2
		lo, hi = midVal-minSpan/2, midVal+minSpan/2
	} else {
		pad := (hi - lo) * 0.12
		lo, hi = lo-pad, hi+pad
	}
	yOf := func(v float64) float32 {
		return cr.Y + float32((hi-v)/(hi-lo))*cr.H
	}
	s := p.Scale()
	px := 1 / s
	mid := func(v float32) float32 { return (float32(math.Floor(float64(v*s))) + 0.5) / s }

	col := k.up
	ink := k.upInk
	if st.NetPnL < 0 {
		col = k.down
		ink = k.downInk
	}

	p.Clip(cr, 0, func() {
		initY := mid(yOf(st.Initial))
		dash(p, cr.X, initY, cr.X+cr.W, initY, px, k.muted.Alpha(0.55), "")

		if len(curve) == 1 {
			y0 := mid(yOf(curve[0]))
			p.Line(cr.X, y0, cr.X+cr.W, y0, 2, col)
			return
		}
		xs := make([]float32, len(curve))
		ys := make([]float32, len(curve))
		for i, v := range curve {
			xs[i] = cr.X + cr.W*float32(i)/float32(len(curve)-1)
			ys[i] = yOf(v)
		}

		// Translucent fill below the curve down to the chart bottom.
		var area ui.Path
		area.MoveTo(xs[0], ys[0])
		for i := 1; i < len(curve); i++ {
			area.LineTo(xs[i], ys[i])
		}
		area.LineTo(xs[len(curve)-1], cr.Y+cr.H).LineTo(xs[0], cr.Y+cr.H).Close()
		p.FillPathGradient(&area, ui.LinearGradient{From: col.Alpha(0.24), To: col.Alpha(0.02), Angle: 180})

		// Equity polyline.
		line := liner{p: p, w: 2, c: col}
		for i := range curve {
			line.lineTo(xs[i], ys[i])
		}
		line.flush()

		if len(curve) <= 32 {
			for i := 1; i < len(curve); i++ {
				p.Fill(ui.Rect{X: xs[i] - 2.5, Y: ys[i] - 2.5, W: 5, H: 5}, col, 2.5)
			}
		}
		lx, ly := xs[len(curve)-1], ys[len(curve)-1]
		p.Fill(ui.Rect{X: lx - 4, Y: ly - 4, W: 8, H: 8}, k.field, 4)
		p.Fill(ui.Rect{X: lx - 3, Y: ly - 3, W: 6, H: 6}, col, 3)
	})

	// Right-side reference values.
	rx := r.X + r.W - 8
	lastVal := curve[len(curve)-1]
	lastY := min(max(yOf(lastVal), cr.Y+8), cr.Y+cr.H-8)
	if math.Abs(float64(lastY-cr.Y)) > 15 {
		label(p, rx, cr.Y+2, span(formatWholeUSD(hi), 10.5, k.muted, 0), alignEnd)
	}
	if math.Abs(float64(lastY-(cr.Y+cr.H))) > 15 {
		label(p, rx, cr.Y+cr.H-2, span(formatWholeUSD(lo), 10.5, k.muted, 0), alignEnd)
	}
	label(p, rx, lastY, span(formatWholeUSD(lastVal), 11, ink, 600), alignEnd)
}
