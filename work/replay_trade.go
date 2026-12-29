package main

import (
	"cmp"
	"fmt"
	"math"
	"sort"
	"strconv"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// replayOrder opens a position of its own on side at the replay's price
// now: the newest bar's close, a part of a bar's while stepping by smaller
// ones. With no buying power left for it, it says so.
func (a *application) replayOrder(side int) {
	defer a.publishUI()
	if !a.replay.active || len(a.bars) == 0 {
		return
	}
	if !a.replay.sim.open("", side, a.orderSize(), a.bars[len(a.bars)-1].C, a.replayAt()) {
		a.notify(lang.T("可用保证金不够，开不了新仓"), "")
	}
}

// replayFlatten closes every position at the replay's price now.
func (a *application) replayFlatten() {
	defer a.publishUI()
	if !a.replay.active || len(a.bars) == 0 {
		return
	}
	a.replay.sim.closeAll("", 0, a.bars[len(a.bars)-1].C, a.replayAt(), exitManual)
}

// holding is what the account holds, to tell a change of it.
func (a *paperAccount) holding() string { return fmt.Sprint(a.Positions) }

// holdingText is what the account holds with its gain, for a pill: 多 or
// 空 and the gain with one position, how many with more; the gain alone
// when tight.
func holdingText(acct *paperAccount, gain float64, tight bool) string {
	g := formatCompactSignedUSD(gain)
	switch n := len(acct.Positions); {
	case tight:
		return g
	case n > 1:
		return lang.F("%d笔持仓 %s", n, g)
	case n == 1 && acct.Positions[0].Side < 0:
		return lang.F("空 %s", g)
	}
	return lang.F("多 %s", g)
}

func formatUSD(v float64) string {
	if math.Abs(v) < 0.005 {
		return "$0.00"
	}
	if v < 0 {
		return lang.Signed("-$" + commas(strconv.FormatFloat(-v, 'f', 2, 64)))
	}
	return "$" + commas(strconv.FormatFloat(v, 'f', 2, 64))
}

func formatSignedUSD(v float64) string {
	if math.Abs(v) < 0.005 {
		return lang.Signed("+$0.00")
	}
	if v < 0 {
		return lang.Signed("-$" + commas(strconv.FormatFloat(-v, 'f', 2, 64)))
	}
	return lang.Signed("+$" + commas(strconv.FormatFloat(v, 'f', 2, 64)))
}

func formatWholeUSD(v float64) string {
	if math.Abs(v) < 0.5 {
		return "$0"
	}
	if v < 0 {
		return lang.Signed("-$" + commas(strconv.FormatFloat(-v, 'f', 0, 64)))
	}
	return "$" + commas(strconv.FormatFloat(v, 'f', 0, 64))
}

func formatCompactSignedUSD(v float64) string {
	av := math.Abs(v)
	if av < 0.005 {
		return lang.Signed("+$0")
	}
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	switch {
	case av >= 100:
		return lang.Signed(sign + "$" + commas(strconv.FormatFloat(av, 'f', 0, 64)))
	case av >= 10:
		return lang.Signed(sign + "$" + commas(strconv.FormatFloat(av, 'f', 1, 64)))
	default:
		return lang.Signed(sign + "$" + commas(strconv.FormatFloat(av, 'f', 2, 64)))
	}
}

// replayTradeControls builds the Buy, Sell, Flatten and live PnL/stats pill
// buttons inside the floating Replay Control Bar.
func (a *application) replayTradeControls(t *ui.Theme, k palette, compact, tight bool) {
	tradeCellRegion(a, func() replayPillState {
		r := &a.replay
		price := 0.0
		if len(a.bars) > 0 {
			price = a.bars[len(a.bars)-1].C
		}
		return replayPillState{r.sim.Initial, r.sim.Cash, r.sim.holding(), "", price, len(r.sim.Trades), r.sim.ReportOpen}
	}, func() { a.buildReplayTradeControls(t, k, compact, tight) })
}

func (a *application) buildReplayTradeControls(t *ui.Theme, k palette, compact, tight bool) {
	r := &a.replay
	padX := float32(9)
	if compact {
		padX = 6
	}
	// A phone's are a finger high and share their row.
	finger := func(b ui.Element) {
		if a.phone {
			b.Style(mygostyle.Height(40), mygostyle.Grow(1))
		}
	}
	orderBtn := func(key, label, tip string, col mygostyle.Color, side int) {
		b := ui.ButtonBase().Key(key).Style(mygostyle.Height(28), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(col.Alpha(0.45))).Label(label).Tooltip(tip)
		b.Style(mygostyle.Background(col.Alpha(0.16)), mygostyle.Hover(mygostyle.Background(col.Alpha(0.28))))
		finger(b)
		b.Children(func() {
			fixedText(ui.Span{Text: label, Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(col))})
		}).OnClick(func() {
			a.replayOrder(side)
		})
	}
	orderBtn("replay-buy", lang.T("买入"), lang.T("按当前回放收盘价开一笔多单，可连续开多笔"), k.up, 1)
	orderBtn("replay-sell", lang.T("卖出"), lang.T("按当前回放收盘价开一笔空单，可连续开多笔"), k.down, -1)

	flatOff := len(r.sim.Positions) == 0
	// Tight, it is its icon only, as the paper bar's 平仓 is.
	flat := ui.ButtonBase().Key("replay-flat").Style(mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6)).
		Label(lang.T("全部平仓")).Tooltip(lang.T("按当前回放收盘价平掉全部持仓；单笔平仓点图上持仓标签的 ×"))
	if tight {
		flat.Style(mygostyle.Width(26))
	} else {
		flat.Style(mygostyle.PaddingX(padX))
	}
	finger(flat)
	flatInk := t.Text
	if flatOff {
		flat.Disabled(true).Style(mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line.Alpha(0.6)))
		flatInk = t.TextMuted.Alpha(0.45)
	} else {
		flat.Style(mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
		flat.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	flat.Children(func() {
		if tight {
			ui.Icon(clearIcon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(flatInk))
		} else {
			fixedText(ui.Span{Text: lang.T("全部平仓"), Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(500), mygostyle.TextColor(flatInk))})
		}
	}).OnClick(func() {
		if !flatOff {
			a.replayFlatten()
		}
	})

	price := 0.0
	if len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	st := r.sim.stats("", price)
	var pillText string
	pillCol := t.TextMuted
	switch {
	case len(r.sim.Positions) > 0:
		pillText, pillCol = holdingText(&r.sim, st.Unrealized, tight), k.move(st.Unrealized)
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
	pill := ui.ButtonBase().Key("replay-stats").Style(mygostyle.Height(28), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("回放统计")).Tooltip(lang.T("查看模拟交易绩效与成交记录"))
	if r.sim.ReportOpen {
		pill.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
	} else {
		pill.Style(mygostyle.Background(k.bg.Alpha(0.5)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
		pill.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	finger(pill)
	pill.Children(func() {
		fixedText(ui.Span{Text: pillText, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(pillCol), mygostyle.FontFeatures("tnum"))})
	}).OnClick(func() {
		a.replay.sim.ReportOpen = !a.replay.sim.ReportOpen
		a.publishUI()
	})
}

type replayPillState struct {
	initial, cash float64
	pos, marks    string
	price         float64
	trades        int
	open          bool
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
func replayTriangle(p *ui.Painter, x, y float32, up bool, fill, halo mygostyle.Color) {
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

// paperReportDialog is the paper account's report: its numbers, its equity
// curve and its trades; the replay's while replaying, else the live one's.
func (a *application) paperReportDialog(t *ui.Theme, k palette) {
	tradeRegion(a, func() *paperAccount {
		if a.replay.active {
			if a.replay.sim.ReportOpen {
				return &a.replay.sim
			}
		} else if a.set.Paper.Acct.ReportOpen {
			return &a.set.Paper.Acct
		}
		return nil
	}, func() { a.buildPaperReportDialog(t, k) })
}

func (a *application) buildPaperReportDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	sim, title, empty := &a.replay.sim, "回放交易统计", "回放时点「买入」或「卖出」即可记录模拟成交"
	live := !a.replay.active
	if live {
		sim, title, empty = &a.set.Paper.Acct, "模拟交易统计", "点「买入」或「卖出」即可记录模拟成交"
	}
	if !sim.ReportOpen {
		return
	}
	size := c.Size()
	a.tradingModal("replay-report", func() { sim.ReportOpen = false }, func() bool { return sim.ReportOpen }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(680), mygostyle.Height(func() float32 { return min(640, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T(title))
		side := float32(24) // the page's margins
		if a.phone {
			a.dialogSize(panel, size, 680, 640, 10)
			side = 12
		}
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			header := dialogHeader
			if a.phone {
				header = phoneDialogHeader
			}
			header(t, k, title, "关闭交易统计", func() { sim.ReportOpen = false; a.publishUI() })
			// The chart's market: the replay's, and that of a live trade from
			// before trades kept theirs. The account is valued with it at
			// price, the replay's market being "".
			reportSymbol, valued := a.symbol, ""
			if live {
				valued = a.symbol
			}
			// Trades are only added or all reset, so their count tells them apart.
			trades := modelValue(a, func() int { return len(sim.Trades) })
			tradeReport(func() []paperTrade { trades.Get(); return sim.Trades }, func(tr paperTrade) int { return tr.ID }, func() {
				tradeRegion(a, func() replayPillState {
					price := a.paperMark()
					if !live && len(a.bars) > 0 {
						price = a.bars[len(a.bars)-1].C
					}
					return replayPillState{sim.Initial, sim.Cash, sim.holding(), fmt.Sprint(sim.Marks), price, len(sim.Trades), sim.ReportOpen}
				}, func() {
					price := 0.0
					if len(a.bars) > 0 {
						price = a.bars[len(a.bars)-1].C
					}
					if live {
						price = a.paperMark()
					}
					st := sim.stats(valued, price)

					ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
						sub := lang.F("初始资金 %s · 杠杆 %s · 手续费 %s", formatWholeUSD(st.Initial), leverageText(sim.Leverage), "0.04%")
						if !live { // the live account trades many markets
							base, _ := a.names(reportSymbol)
							iv, _ := intervalOf(a.interval)
							sub = fmt.Sprintf("%s · %s · %s", base+a.after(reportSymbol), iv.name(), sub)
						}
						ui.Text(sub).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, side, 10, side), mygostyle.SingleLine(!a.phone))
						ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
						a.paperCurrentPosition(t, k, sim, reportSymbol, valued, price, st)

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
							ddText = lang.Signed(fmt.Sprintf("-%.2f%%", st.MaxDrawdown))
							ddCol = k.down
						}
						tradesSub := lang.T("空仓")
						if len(sim.Positions) > 0 {
							tradesSub = lang.T("持仓中")
						}
						kpiCard := func(title, value, note string, valCol, noteCol mygostyle.Color) {
							ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(74), mygostyle.Padding(10, 12), mygostyle.Gap(2), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
								ui.Text(title).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
								ui.Text(value).Style(mygostyle.FontSize(16), mygostyle.FontWeight(700), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(valCol), mygostyle.SingleLine(true))
								if note != "" {
									ui.Text(note).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(noteCol), mygostyle.SingleLine(true))
								}
							})
						}
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(12, side, 8, side), mygostyle.Gap(8)).Children(func() {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
								kpiCard(lang.T("模拟权益"), formatUSD(st.Equity), lang.F("可用 %s", formatUSD(st.Cash)), t.Text, t.TextMuted)
								kpiCard(lang.T("净盈亏"), formatSignedUSD(st.NetPnL), pctText(st.NetPct, 2), k.move(st.NetPnL), k.move(st.NetPnL))
								kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", st.Wins, st.Losses), t.Text, t.TextMuted)
							})
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
								kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
								kpiCard(lang.T("最大回撤"), ddText, "", ddCol, t.TextMuted)
								kpiCard(lang.T("成交笔数"), strconv.Itoa(st.TotalTrades), tradesSub, t.Text, t.TextMuted)
							})
						})

						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(4, side, 10, side), mygostyle.Gap(6)).Children(func() {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.Text(lang.T("资金曲线")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.Grow(1), mygostyle.SingleLine(true))
								ui.Text(lang.F("基准 %s", formatWholeUSD(st.Initial))).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
							})
							ui.Box().Key("replay-equity-curve").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(130), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									drawReplayEquityCurve(p, r, st, k)
								})
						})

						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(2, side, 6, side), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
							ui.Text(lang.T("成交记录")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
							ui.Text(strconv.Itoa(len(sim.Trades))).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						})
						if !a.phone {
							ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Height(28), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
								ui.Text("#").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(32), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("品种")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("方向")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(96), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
								ui.Text(lang.T("开仓价")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("平仓价")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
								ui.Text(lang.T("收益率")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(84), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
								ui.Text(lang.T("净盈亏")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(104), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
							})
						}
						if len(sim.Trades) == 0 {
							ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(28, 24), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
								ui.Text(lang.T(empty)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
							})
						}
					})
				})
			}, func(tr paperTrade) {
				sideText, sideCol := lang.T("多"), k.up
				if tr.Side < 0 {
					sideText, sideCol = lang.T("空"), k.down
				}
				pnlCol := k.move(tr.PnL)
				sym, name := tr.market(live, a.symbol), "—"
				if sym != "" {
					base, _ := a.names(sym)
					name = base + a.after(sym)
				} else {
					sym = reportSymbol
				}
				if a.phone {
					a.phoneTradeRow(t, k, tr, sym, name, sideText, sideCol)
					return
				}
				ui.Row().Key(fmt.Sprintf("replay-trade-%d", tr.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.5)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Text(strconv.Itoa(tr.ID)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(32), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
					ui.Text(name).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					ui.Row().Style(mygostyle.Width(96), mygostyle.NoShrink(true), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Box().Style(mygostyle.Padding(2, 7), mygostyle.Radius(4), mygostyle.Background(sideCol.Alpha(0.16))).Children(func() {
							ui.Text(sideText).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(sideCol), mygostyle.SingleLine(true))
						})
						if why := exitText(tr.Why); why != "" {
							ui.Text(why).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						}
					})
					ui.Text(a.commaPrice(sym, tr.Entry)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					ui.Text(a.commaPrice(sym, tr.Exit)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					ui.Text(pctText(tr.ReturnPct, 2)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.Width(84), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
					ui.Text(formatSignedUSD(tr.PnL)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.Width(104), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
				})
			})

			finger := func(b ui.Element) ui.Element {
				if a.phone {
					b.Style(mygostyle.Height(40))
				}
				return b
			}
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.NoShrink(true), mygostyle.Padding(0, side), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				finger(ui.Button(lang.T("重置模拟账户")).Key("replay-reset-sim")).OnClick(func() {
					sim.reset()
					a.publishUI()
					if live {
						a.save()
					}
				})
				finger(ui.Button(lang.T("导出 Excel")).Key("replay-report-export-excel").Label(lang.T("把模拟交易记录导出为 Excel 文件"))).OnClick(func() {
					a.exportPaperTradingExcel(sim, a.symbol)
				})
				ui.Box().Style(mygostyle.Grow(1))
				finger(ui.PrimaryButton(lang.T("关闭")).Key("replay-report-close")).OnClick(func() {
					sim.ReportOpen = false
					a.publishUI()
				})
			})
		})
	})
}

// phoneTradeRow is a trade of the report on a phone, too narrow for the
// desktop's columns: what it made, over where it went in and out.
func (a *application) phoneTradeRow(t *ui.Theme, k palette, tr paperTrade, sym, name, sideText string, sideCol mygostyle.Color) {
	pnlCol := k.move(tr.PnL)
	ui.Column().Key(fmt.Sprintf("replay-trade-%d", tr.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(8, 12), mygostyle.Gap(3), mygostyle.BorderColor(k.line.Alpha(0.5)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(sideText).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(sideCol), mygostyle.Background(sideCol.Alpha(0.16)), mygostyle.Padding(2, 7), mygostyle.Radius(4), mygostyle.NoShrink(true))
			ui.Text(name).Style(mygostyle.FontSize(13), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
			ui.Text(formatSignedUSD(tr.PnL)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		})
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			prices := fmt.Sprintf("#%d  %s → %s", tr.ID, a.commaPrice(sym, tr.Entry), a.commaPrice(sym, tr.Exit))
			if why := exitText(tr.Why); why != "" {
				prices += "  " + why
			}
			ui.Text(prices).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
			ui.Text(pctText(tr.ReturnPct, 2)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(pnlCol), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		})
	})
}

// paperCurrentPosition lists the open positions, each in its market, chart's
// for the replay's, worth what it is with valued at price.
func (a *application) paperCurrentPosition(t *ui.Theme, k palette, sim *paperAccount, chart, valued string, price float64, st paperStats) {
	side := float32(24)
	if a.phone {
		side = 12
	}
	ui.Column().Key("paper-current-position").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(12, side, 4, side), mygostyle.Gap(6)).Children(func() {
		ui.Text(lang.T("当前持仓")).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600))
		ui.Text(lang.F("账户余额 %s · 当前权益 %s", formatUSD(st.Cash), formatUSD(st.Equity))).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		if len(sim.Positions) == 0 {
			ui.Text(lang.T("暂无当前持仓")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			return
		}
		for _, p := range sim.Positions {
			symbol, now := cmp.Or(p.Symbol, chart), sim.markOf(p, valued, price)
			base, _ := a.names(symbol)
			gain := p.gain(now)
			ui.Column().Key(fmt.Sprintf("paper-position-%d", p.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 12), mygostyle.Gap(5), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
				ui.Text(lang.F("%s · %s · 持仓数量 %s", base+a.after(symbol), positionSideText(p.Side), strconv.FormatFloat(p.Qty, 'f', -1, 64))).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600))
				ui.Text(lang.F("开仓价 %s · 当前价 %s", a.commaPrice(symbol, p.Entry), a.commaPrice(symbol, now))).Style(mygostyle.FontSize(12))
				ui.Text(lang.F("持仓未实现盈亏 %s", formatSignedUSD(gain))).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(k.move(gain)))
				sl, tp := lang.T("不设"), lang.T("不设")
				if p.SL > 0 {
					sl = a.commaPrice(symbol, p.SL)
				}
				if p.TP > 0 {
					tp = a.commaPrice(symbol, p.TP)
				}
				ui.Text(lang.F("止损 %s · 止盈 %s", sl, tp)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			})
		}
	})
}

// drawReplayEquityCurve paints the paper account's equity polyline, translucent
// gradient fill, and dashed initial-capital reference line inside r.
func drawReplayEquityCurve(p *ui.Painter, r ui.Rect, st paperStats, k palette) {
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
	ink := k.up
	if st.NetPnL < 0 {
		col = k.down
		ink = k.down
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
