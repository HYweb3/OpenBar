package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Live paper trading: 模拟交易 in the tools menu puts a bar over the chart's
// bottom to trade its market with the paper account of paper.go, at its
// prices as they come, from the chart's stream or the watchlist's quotes.
// The account, its position, orders and record are kept with the settings.

// paperSettings are the live paper trading's: the bar shown, the part of
// the buying power an order takes (0 for all of it), and the account, whose
// money and leverage the replay's account starts with too.
type paperSettings struct {
	On   bool    `json:",omitempty"`
	Size float64 `json:",omitempty"`
	Acct paperAccount
}

// paperForm is the bar's order being made: market, a limit or a stop and
// its price, the stops and the money typed, what was wrong with them, and
// the menu open.
type paperForm struct {
	kind                     int // 0 market, 1 limit, 2 stop
	price, sl, tp, capital   string
	err                      string
	lev, kinds, sizes, stops bool
	orders                   bool
}

var paperKinds = []string{"市价", "限价", "触发单"}

var paperIcon = svg("<path d='M2.5 13.5h11M4.5 11V7.5M8 11V4M11.5 11V6'/><circle cx='11.5' cy='3.5' r='1.3'/>")

func (a *application) orderSize() float64 {
	if s := a.set.Paper.Size; slices.Contains(paperSizes, s) {
		return s
	}
	return 1
}

func leverageText(l float64) string { return strconv.FormatFloat(l, 'f', -1, 64) + "x" }
func sizeText(s float64) string     { return strconv.FormatFloat(s*100, 'f', -1, 64) + "%" }

func sideText(side int) string {
	if side > 0 {
		return lang.T("买")
	}
	return lang.T("卖")
}

func kindText(k orderKind) string { return lang.T(paperKinds[1+int(k)]) }

// orderText names an order waiting: 限价 买, 触发单 卖.
func orderText(k orderKind, side int) string { return kindText(k) + " " + sideText(side) }

// exitText is why a trade closed, "" closed by hand.
func exitText(why paperExit) string {
	switch why {
	case exitStop:
		return lang.T("止损")
	case exitTarget:
		return lang.T("止盈")
	case exitLiquidated:
		return lang.T("强平")
	}
	return ""
}

func parsePrice(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
	return v, err == nil && validPrice(v)
}

// onPrice is a market's price heard, from its chart's stream or the
// watchlist's quotes: for its alerts, and the paper account trading it.
func (a *application) onPrice(sym string, price float64) {
	a.checkAlerts(sym, price)
	acct := &a.set.Paper.Acct
	if acct.Symbol != sym || !acct.busy() {
		return
	}
	if acct.onBar(market.Bar{T: time.Now().UnixMilli(), O: price, H: price, L: price, C: price}) {
		base, _ := a.names(sym)
		a.notify(lang.F("模拟交易：%s 有成交", base), "")
		a.save()
	}
}

func (a *application) togglePaper() {
	a.set.Paper.On = !a.set.Paper.On
	a.save()
}

// livePrice is the chart's market's price now, its newest bar's close.
func (a *application) livePrice() (float64, bool) {
	bars := a.live()
	if len(bars) == 0 || !validPrice(bars[len(bars)-1].C) {
		return 0, false
	}
	return bars[len(bars)-1].C, true
}

// paperHere is whether the live account may trade the chart's market: it
// has nothing open in another.
func (a *application) paperHere() bool {
	acct := &a.set.Paper.Acct
	return !acct.busy() || acct.Symbol == a.symbol
}

// paperMark is the price the live account's position is worth: the chart's
// when it shows its market, the last heard otherwise.
func (a *application) paperMark() float64 {
	acct := &a.set.Paper.Acct
	if p, ok := a.livePrice(); ok && acct.Symbol == a.symbol {
		return p
	}
	return acct.Last
}

// paperOrder places the bar's order of side: at the price now, or waiting
// for the one typed.
func (a *application) paperOrder(side int) {
	acct, f := &a.set.Paper.Acct, &a.paper
	price, ok := a.livePrice()
	if !ok || !a.paperHere() {
		return
	}
	now := time.Now().UnixMilli()
	var done bool
	if f.kind == 0 {
		done = acct.market(side, a.orderSize(), price, now)
	} else {
		at, ok := parsePrice(f.price)
		if !ok {
			f.err = lang.T("先填好挂单价格")
			return
		}
		done = acct.place(orderKind(f.kind-1), side, a.orderSize(), at, price, now)
	}
	if !done {
		f.err = lang.T("可用资金不够")
		return
	}
	f.err, acct.Symbol = "", a.symbol
	a.save()
}

func (a *application) paperClose() {
	acct := &a.set.Paper.Acct
	if acct.close(a.paperMark(), time.Now().UnixMilli(), exitManual) {
		a.save()
	}
}

func (a *application) paperReverse() {
	acct := &a.set.Paper.Acct
	if a.paperHere() && acct.reverse(a.paperMark(), time.Now().UnixMilli()) {
		a.save()
	}
}

// setStops sets the position's stop-loss and take-profit as typed, empty
// for none: each on its side of the price now.
func (a *application) setStops() bool {
	acct, f := &a.set.Paper.Acct, &a.paper
	price := a.paperMark()
	side := float64(acct.Pos.Side)
	var sl, tp float64
	for _, s := range []struct {
		text string
		to   *float64
		sign float64 // the side of the price it is on, for a long
	}{{f.sl, &sl, -1}, {f.tp, &tp, 1}} {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		v, ok := parsePrice(s.text)
		if !ok || (v-price)*side*s.sign <= 0 {
			f.err = lang.T("止损要在亏损一侧，止盈要在盈利一侧")
			return false
		}
		*s.to = v
	}
	acct.Pos.SL, acct.Pos.TP, f.err = sl, tp, ""
	a.save()
	return true
}

// resetPaper starts the live account over with the money typed and its
// leverage.
func (a *application) resetPaper() {
	acct, f := &a.set.Paper.Acct, &a.paper
	money, ok := parsePrice(f.capital)
	if !ok {
		f.err = lang.T("初始资金要是正数")
		return
	}
	open := acct.ReportOpen
	*acct = newPaperAccount(money, acct.Leverage)
	acct.ReportOpen = open
	f.err, f.lev = "", false
	a.save()
}

// paperBar floats over the chart while live paper trading is on: the
// account, its leverage and money, the order to make, and the open
// position's close, reverse and stops. There is one account and one form,
// so one bar, on the active chart, which its orders trade. It docks at the
// bottom and can be dragged by its grip off the panes it would hide.
func (a *application) paperBar(c *ui.Context, t *ui.Theme, k palette) {
	if !a.set.Paper.On || a.cell != a.activeCell() || a.replay.active || a.replay.picking {
		return
	}
	acct, f := &a.set.Paper.Acct, &a.paper
	compact := a.plotW > 0 && a.plotW < 820
	a.floatingBar(c, t, k, "paper", &a.set.PaperBarX, &a.set.PaperBarY, lang.T("拖动模拟交易工具栏"), func(grip func()) {
		ui.Column(c.Key("paper-bar")).Padding(0, 6).Radius(8).Background(k.field).Border(1, k.line).
			Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.25)).Label(lang.T("模拟交易")).Children(func() {
			ui.Row(c).Height(40).Gap(2).AlignItems(ui.Center).Children(func() {
				grip()
				a.paperAccountPill(c, t, k, compact)
				replayDivider(c, k, compact)
				a.paperMenuButton(c, t, k, "paper-lev", leverageText(acct.Leverage), lang.T("杠杆与初始资金"), &f.lev, func() {
					f.capital = strconv.FormatFloat(acct.Initial, 'f', -1, 64)
				}, func() { a.paperSettingsMenu(c, t, k) })
				replayDivider(c, k, compact)
				if !a.paperHere() {
					base, _ := a.names(acct.Symbol)
					ui.Text(c, lang.F("持仓在 %s", base)).FontSize(12.5).TextColor(t.TextMuted).SingleLine().Margin(0, 6)
					a.replayTextButton(c, t, k, "paper-goto", "切过去", "切到持仓的品种", replayIcon, compact, func() { a.choose(acct.Symbol) })
				} else {
					a.paperOrderControls(c, t, k, compact)
				}
				if acct.Pos.Side != 0 {
					replayDivider(c, k, compact)
					a.paperPositionControls(c, t, k, compact)
				}
				replayDivider(c, k, compact)
				if a.replayIconButton(c, t, k, "paper-off", "关闭模拟交易", "关闭模拟交易（账户会保留）", clearIcon, false, compact) {
					a.afterBuild(a.togglePaper)
				}
			})
			if f.err != "" {
				ui.Text(c, f.err).FontSize(12).TextColor(k.downInk).Padding(0, 8, 6, 8).SingleLine()
			}
		})
	})
}

// paperAccountPill is the account's equity, or the open position's gain,
// opening the report.
func (a *application) paperAccountPill(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	acct := &a.set.Paper.Acct
	st := acct.stats(a.paperMark())
	text, col := lang.F("权益 %s", formatWholeUSD(st.Equity)), t.Text
	switch {
	case acct.Pos.Side > 0:
		text, col = lang.F("多 %s", formatCompactSignedUSD(st.Unrealized)), k.move(st.Unrealized)
	case acct.Pos.Side < 0:
		text, col = lang.F("空 %s", formatCompactSignedUSD(st.Unrealized)), k.move(st.Unrealized)
	case compact:
		text = formatWholeUSD(st.Equity)
	}
	b := ui.ButtonBase(c.Key("paper-stats")).Height(28).PaddingX(8).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
		Label(lang.T("模拟交易统计")).Tooltip(lang.T("查看模拟交易绩效与成交记录"))
	switch {
	case acct.ReportOpen:
		b.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
	case b.Hovered():
		b.Background(k.hover).Border(1, k.line)
	default:
		b.Background(k.bg.Alpha(0.5)).Border(1, k.line)
	}
	if b.Children(func() {
		fixedText(c, ui.Span{Text: text, Size: 12, Weight: 600, Color: col, Features: "tnum"})
	}).Clicked() {
		a.afterBuild(func() { acct.ReportOpen = !acct.ReportOpen })
	}
}

// paperMenuButton is a button of the bar opening a menu: prepare runs as it
// opens.
func (a *application) paperMenuButton(c *ui.Context, t *ui.Theme, k palette, key, text, tip string, open *bool, prepare, menu func()) {
	b := ui.ButtonBase(c.Key(key)).Height(28).PaddingX(8).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	switch {
	case *open:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() {
		fixedText(c, ui.Span{Text: text, Size: 12.5, Weight: 600, Color: t.Text, Features: "tnum"})
	})
	if b.Clicked() {
		*open = !*open
		if *open && prepare != nil {
			prepare()
		}
	}
	ui.Popover(c, b, open, menu)
}

// paperChoice is a row of a menu of the bar's, checked when chosen.
func paperChoice(c *ui.Context, t *ui.Theme, k palette, key, text string, chosen, off bool) bool {
	row := ui.Row(c.Key(key)).FillWidth().Height(28).Padding(0, 10).AlignItems(ui.Center).Radius(4).Label(text)
	ink := t.Text
	switch {
	case off:
		ink = t.TextMuted.Alpha(0.5)
	case chosen:
		row.Background(k.chosen)
		ink = k.accent
	case row.Hovered():
		row.Background(k.hover)
	}
	if !off {
		row.Cursor(ui.CursorPointer)
	}
	row.Children(func() {
		ui.Text(c, text).FontSize(13).FontFeatures("tnum").TextColor(ink).Grow(1).SingleLine()
		if chosen {
			ui.Icon(c, checkIcon).Size(14, 14).TextColor(ink)
		}
	})
	return row.Clicked() && !off
}

// paperSettingsMenu chooses the leverage, while nothing is open, and starts
// the account over with money of the user's.
func (a *application) paperSettingsMenu(c *ui.Context, t *ui.Theme, k palette) {
	acct, f := &a.set.Paper.Acct, &a.paper
	ui.Column(c).Width(220).Padding(10).Gap(8).Children(func() {
		ui.Text(c, lang.T("杠杆")).FontSize(12).TextColor(t.TextMuted)
		if acct.busy() {
			ui.Text(c, lang.T("有持仓或挂单时不能改杠杆")).FontSize(11.5).TextColor(t.TextMuted)
		}
		ui.Grid(c).Columns(4).GapX(4).GapY(4).FillWidth().Children(func() {
			for _, l := range paperLeverages {
				if paperChoice(c, t, k, "paper-lev-"+leverageText(l), leverageText(l), l == acct.Leverage, acct.busy()) {
					acct.Leverage = l
					a.save()
				}
			}
		})
		ui.Text(c, lang.T("初始资金")).FontSize(12).TextColor(t.TextMuted)
		ui.TextInput(c.Key("paper-capital"), &f.capital).FillWidth().Height(30).FontSize(13).FontFeatures("tnum").Background(k.field).Label(lang.T("初始资金"))
		if ui.Button(c.Key("paper-reset"), lang.T("按此资金重置账户")).Clicked() {
			a.resetPaper()
		}
	})
}

// paperOrderControls are the order's kind, price and size, and 买入 卖出.
func (a *application) paperOrderControls(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	f := &a.paper
	a.paperMenuButton(c, t, k, "paper-kind", lang.T(paperKinds[f.kind]), lang.T("订单类型"), &f.kinds, nil, func() {
		ui.Column(c).Width(150).Padding(4).Gap(2).Children(func() {
			for i, name := range paperKinds {
				if paperChoice(c, t, k, "paper-kind-"+strconv.Itoa(i), lang.T(name), f.kind == i, false) {
					f.kind, f.kinds = i, false
					if p, ok := a.livePrice(); ok && f.price == "" {
						f.price = strconv.FormatFloat(p, 'f', -1, 64)
					}
				}
			}
		})
	})
	if f.kind != 0 {
		ui.TextInput(c.Key("paper-price"), &f.price).Width(96).Height(28).FontSize(12.5).FontFeatures("tnum").Background(k.bg).
			Placeholder(lang.T("价格")).Label(lang.T("挂单价格"))
	}
	a.paperMenuButton(c, t, k, "paper-size", sizeText(a.orderSize()), lang.T("下单占可用资金的比例"), &f.sizes, nil, func() {
		ui.Column(c).Width(110).Padding(4).Gap(2).Children(func() {
			for _, s := range paperSizes {
				if paperChoice(c, t, k, "paper-size-"+sizeText(s), sizeText(s), s == a.orderSize(), false) {
					a.set.Paper.Size, f.sizes = s, false
					a.save()
				}
			}
		})
	})
	padX := float32(9)
	if compact {
		padX = 6
	}
	for _, o := range []struct {
		key, label string
		tint, ink  ui.Color
		side       int
	}{{"paper-buy", "买入", k.up, k.upInk, 1}, {"paper-sell", "卖出", k.down, k.downInk, -1}} {
		b := ui.ButtonBase(c.Key(o.key)).Height(28).PaddingX(padX).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
			Label(lang.T(o.label)).Border(1, o.tint.Alpha(0.45))
		bg := o.tint.Alpha(0.16)
		if b.Hovered() {
			bg = o.tint.Alpha(0.28)
		}
		b.Background(bg)
		if b.Children(func() {
			fixedText(c, ui.Span{Text: lang.T(o.label), Size: 12.5, Weight: 600, Color: o.ink})
		}).Clicked() {
			side := o.side
			a.afterBuild(func() { a.paperOrder(side) })
		}
	}
	if n := len(a.set.Paper.Acct.Orders); n > 0 {
		a.paperMenuButton(c, t, k, "paper-orders", lang.F("挂单 %d", n), lang.T("挂单"), &f.orders, nil, func() { a.paperOrdersMenu(c, t, k) })
	}
}

// paperOrdersMenu lists the orders waiting, each to cancel.
func (a *application) paperOrdersMenu(c *ui.Context, t *ui.Theme, k palette) {
	acct := &a.set.Paper.Acct
	ui.Column(c).Width(240).Padding(4).Gap(2).Children(func() {
		for _, o := range acct.Orders {
			ui.Row(c.Key(fmt.Sprintf("paper-order-%d", o.ID))).FillWidth().Height(30).Padding(0, 4, 0, 10).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, orderText(o.Kind, o.Side)+"  "+a.commaPrice(acct.Symbol, o.Price)).FontSize(12.5).FontFeatures("tnum").Grow(1).SingleLine()
				if a.replayIconButton(c, t, k, fmt.Sprintf("paper-cancel-%d", o.ID), "撤单", "撤单", clearIcon, false, true) {
					acct.cancel(o.ID)
					a.save()
				}
			})
		}
	})
}

// paperPositionControls close the position, reverse it, and set its stops.
func (a *application) paperPositionControls(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	acct, f := &a.set.Paper.Acct, &a.paper
	a.replayTextButton(c, t, k, "paper-close", "平仓", "按现价平掉持仓", clearIcon, compact, a.paperClose)
	if a.paperHere() {
		a.replayTextButton(c, t, k, "paper-reverse", "反手", "平掉持仓，再反向开同样多", replayIcon, compact, a.paperReverse)
	}
	stops := lang.T("止盈止损")
	if acct.Pos.SL > 0 || acct.Pos.TP > 0 {
		stops += " ✓"
	}
	a.paperMenuButton(c, t, k, "paper-stops", stops, lang.T("给持仓设止损和止盈"), &f.stops, func() {
		f.sl, f.tp = "", ""
		if acct.Pos.SL > 0 {
			f.sl = strconv.FormatFloat(acct.Pos.SL, 'f', -1, 64)
		}
		if acct.Pos.TP > 0 {
			f.tp = strconv.FormatFloat(acct.Pos.TP, 'f', -1, 64)
		}
	}, func() {
		ui.Column(c).Width(220).Padding(10).Gap(8).Children(func() {
			for _, in := range []struct {
				key, name string
				text      *string
			}{{"paper-sl", "止损", &f.sl}, {"paper-tp", "止盈", &f.tp}} {
				ui.Text(c, lang.T(in.name)).FontSize(12).TextColor(t.TextMuted)
				ui.TextInput(c.Key(in.key), in.text).FillWidth().Height(30).FontSize(13).FontFeatures("tnum").Background(k.field).
					Placeholder(lang.T("不设")).Label(lang.T(in.name))
			}
			if ui.PrimaryButton(c.Key("paper-stops-set"), lang.T("设置")).Clicked() && a.setStops() {
				f.stops = false
			}
		})
	})
}
