package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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
	defer a.publishUI()
	if acct.onBar(market.Bar{T: time.Now().UnixMilli(), O: price, H: price, L: price, C: price}) {
		base, _ := a.names(sym)
		a.notify(lang.F("模拟交易：%s 有成交", base), "")
		a.save()
	}
}

func (a *application) togglePaper() {
	defer a.publishUI()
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
	defer a.publishUI()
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
	defer a.publishUI()
	acct := &a.set.Paper.Acct
	if acct.close(a.paperMark(), time.Now().UnixMilli(), exitManual) {
		a.save()
	}
}

func (a *application) paperReverse() {
	defer a.publishUI()
	acct := &a.set.Paper.Acct
	if a.paperHere() && acct.reverse(a.paperMark(), time.Now().UnixMilli()) {
		a.save()
	}
}

// setStops sets the position's stop-loss and take-profit as typed, empty
// for none: each on its side of the price now.
func (a *application) setStops() bool {
	defer a.publishUI()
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
	defer a.publishUI()
	acct, f := &a.set.Paper.Acct, &a.paper
	money, ok := parsePrice(f.capital)
	if !ok {
		f.err = lang.T("初始资金要是正数")
		return
	}
	open := acct.ReportOpen
	*acct = newPaperAccount(money, acct.Leverage)
	acct.ReportOpen = open
	f.err = ""
	a.setPopup(&f.lev, false)
	a.save()
}

// paperBar floats over the chart while live paper trading is on: the
// account, its leverage and money, the order to make, and the open
// position's close, reverse and stops. There is one account and one form,
// so one bar, on the active chart, which its orders trade. It docks at the
// bottom and can be dragged by its grip off the panes it would hide.
func (a *application) paperBar(t *ui.Theme, k palette) {
	tradeCellRegion(a, func() paperBarState {
		acct, f := &a.set.Paper.Acct, &a.paper
		return paperBarState{a.set.Paper.On && a.cell == a.activeCell() && !a.replay.active && !a.replay.picking, a.paperHere(), acct.Pos, acct.Leverage, a.orderSize(), f.kind, len(acct.Orders), f.err, acct.Symbol}
	}, func() {
		if a.set.Paper.On && a.cell == a.activeCell() && !a.replay.active && !a.replay.picking {
			owner := a.cell
			ui.DynamicOn(func() bool { return owner.chartEl.Size().Get().Width-axisW < 820 }, func(compact bool) {
				a.on(owner, func() { a.buildPaperBar(t, k, compact) })
			})
		}
	})
}

func (a *application) buildPaperBar(t *ui.Theme, k palette, compact bool) {
	acct, f := &a.set.Paper.Acct, &a.paper
	a.floatingBar(t, k, "paper", &a.set.PaperBarX, &a.set.PaperBarY, lang.T("拖动模拟交易工具栏"), func(grip func()) {
		ui.Column().Key("paper-bar").Style(mygostyle.Padding(0, 6), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("模拟交易")).Children(func() {
			ui.Row().Style(mygostyle.Height(40), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).Children(func() {
				grip()
				tradeRegion(a, func() paperPillState { return paperPillState{acct.Cash, a.paperMark(), acct.Pos, acct.ReportOpen} }, func() { a.paperAccountPill(t, k, compact) })
				replayDivider(k, compact)
				a.paperMenuButton(t, k, "paper-lev", leverageText(acct.Leverage), lang.T("杠杆与初始资金"), &f.lev, func() {
					f.capital = strconv.FormatFloat(acct.Initial, 'f', -1, 64)
				}, func() { a.paperSettingsMenu(t, k) })
				replayDivider(k, compact)
				if !a.paperHere() {
					base, _ := a.names(acct.Symbol)
					ui.Text(lang.F("持仓在 %s", base)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Margin(0, 6))
					a.replayTextButton(t, k, "paper-goto", "切过去", "切到持仓的品种", replayIcon, compact, func() { a.choose(acct.Symbol) })
				} else {
					a.paperOrderControls(t, k, compact)
				}
				if acct.Pos.Side != 0 {
					replayDivider(k, compact)
					a.paperPositionControls(t, k, compact)
				}
				replayDivider(k, compact)
				a.replayIconButton(t, k, "paper-off", "关闭模拟交易", "关闭模拟交易（账户会保留）", clearIcon, false, compact).OnClick(func() {
					a.togglePaper()
				})
			})
			if f.err != "" {
				ui.Text(f.err).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.downInk), mygostyle.Padding(0, 8, 6, 8), mygostyle.SingleLine(true))
			}
		})
	})
}

type paperPillState struct {
	cash, price float64
	pos         paperPosition
	open        bool
}

type paperBarState struct {
	visible, here  bool
	position       paperPosition
	leverage, size float64
	kind, orders   int
	err, symbol    string
}

// paperAccountPill is the account's equity, or the open position's gain,
// opening the report.
func (a *application) paperAccountPill(t *ui.Theme, k palette, compact bool) {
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
	b := ui.ButtonBase().Key("paper-stats").Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 8), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("模拟交易统计")).Tooltip(lang.T("查看模拟交易绩效与成交记录"))
	if acct.ReportOpen {
		b.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
	} else {
		b.Style(mygostyle.Background(k.bg.Alpha(0.5)), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		fixedText(ui.Span{Text: text, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(col), mygostyle.FontFeatures("tnum"))})
	}).OnClick(func() {
		acct.ReportOpen = !acct.ReportOpen
		a.publishUI()
	})
}

// A rebuilt toolbar can briefly have two anchors for the same model flag.
// Each anchor owns its projection until MyGo disposes that mount.
func (a *application) tradePopup(open *bool) *ui.Signal[bool] {
	shown := modelValue(a, func() bool { return *open })
	ui.Watch(shown.Get, func(v, _ bool) { *open = v })
	return shown
}

// paperMenuButton is a button of the bar opening a menu: prepare runs as it
// opens.
func (a *application) paperMenuButton[V ui.StringValue](t *ui.Theme, k palette, key string, text V, tip string, open *bool, prepare, menu func()) {
	b := ui.ButtonBase().Key(key).Style(mygostyle.Height(28), mygostyle.Padding(0, 8, 0, 8), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(tip).Tooltip(tip)
	shown := a.tradePopup(open)
	b.Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if shown.Get() {
			return mygostyle.Background(k.chosen)
		}
		return mygostyle.Hover(mygostyle.Background(k.hover))
	}))
	b.Children(func() {
		ui.Text(text).Style(mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.FontFeatures("tnum"))
	})
	b.OnClick(func() {
		*open = !shown.Peek()
		if *open && prepare != nil {
			prepare()
		}
		shown.Set(*open)
	})
	ui.Popover(b, shown, func(ui.Element) { menu() })
}

// paperChoice is a row of a menu of the bar's, checked when chosen.
func paperChoice(t *ui.Theme, k palette, key, text string, chosen, off bool) ui.Element {
	row := ui.ButtonBase().Disabled(off).Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4)).Label(text)
	ink := t.Text
	switch {
	case off:
		ink = t.TextMuted.Alpha(0.5)
	case chosen:
		row.Style(mygostyle.Background(k.chosen))
		ink = k.accent
	default:
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	if !off {
		row.Style(mygostyle.Cursor(mygostyle.CursorPointer))
	}
	row.Children(func() {
		ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.Grow(1), mygostyle.SingleLine(true))
		if chosen {
			ui.Icon(checkIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(ink))
		}
	})
	return row
}

// paperSettingsMenu chooses the leverage, while nothing is open, and starts
// the account over with money of the user's.
func (a *application) paperSettingsMenu(t *ui.Theme, k palette) {
	acct, f := &a.set.Paper.Acct, &a.paper
	ui.Column().Style(mygostyle.Width(220), mygostyle.Padding(10), mygostyle.Gap(8)).Children(func() {
		ui.Text(lang.T("杠杆")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		if acct.busy() {
			ui.Text(lang.T("有持仓或挂单时不能改杠杆")).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
		}
		ui.Box().Style(mygostyle.Columns(mygostyle.Repeat(4, mygostyle.Fr(1))), mygostyle.GapX(4), mygostyle.GapY(4), mygostyle.Width(mygostyle.Fill)).Children(func() {
			for _, l := range paperLeverages {
				paperChoice(t, k, "paper-lev-"+leverageText(l), leverageText(l), l == acct.Leverage, acct.busy()).OnClick(func() {
					acct.Leverage = l
					a.save()
				})
			}
		})
		ui.Text(lang.T("初始资金")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

		capitalValue := ui.NewSignal(f.capital)
		ui.TextInput(capitalValue).OnChange(func() { f.capital = capitalValue.Peek() }).Key("paper-capital").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("初始资金"))
		ui.Button(lang.T("按此资金重置账户")).Key("paper-reset").OnClick(func() {
			a.resetPaper()
		})
	})
}

// paperOrderControls are the order's kind, price and size, and 买入 卖出.
func (a *application) paperOrderControls(t *ui.Theme, k palette, compact bool) {
	f := &a.paper
	a.paperMenuButton(t, k, "paper-kind", lang.T(paperKinds[f.kind]), lang.T("订单类型"), &f.kinds, nil, func() {
		ui.Column().Style(mygostyle.Width(150), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for i, name := range paperKinds {
				paperChoice(t, k, "paper-kind-"+strconv.Itoa(i), lang.T(name), f.kind == i, false).OnClick(func() {
					defer a.publishUI()
					f.kind = i
					a.setPopup(&f.kinds, false)
					if p, ok := a.livePrice(); ok && f.price == "" {
						f.price = strconv.FormatFloat(p, 'f', -1, 64)
					}
				})
			}
		})
	})
	if f.kind != 0 {
		priceValue := ui.NewSignal(f.price)
		ui.TextInput(priceValue).OnChange(func() { f.price = priceValue.Peek() }).
			Placeholder(lang.T("价格")).Key("paper-price").Style(mygostyle.Width(96), mygostyle.Height(28), mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.bg)).
			Label(lang.T("挂单价格"))
	}
	a.paperMenuButton(t, k, "paper-size", sizeText(a.orderSize()), lang.T("下单占可用资金的比例"), &f.sizes, nil, func() {
		ui.Column().Style(mygostyle.Width(110), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, s := range paperSizes {
				paperChoice(t, k, "paper-size-"+sizeText(s), sizeText(s), s == a.orderSize(), false).OnClick(func() {
					a.set.Paper.Size = s
					a.setPopup(&f.sizes, false)
					a.save()
				})
			}
		})
	})
	padX := float32(9)
	if compact {
		padX = 6
	}
	for _, o := range []struct {
		key, label string
		tint, ink  mygostyle.Color
		side       int
	}{{"paper-buy", "买入", k.up, k.upInk, 1}, {"paper-sell", "卖出", k.down, k.downInk, -1}} {
		b := ui.ButtonBase().Key(o.key).Style(mygostyle.Height(28), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(o.tint.Alpha(0.45))).Label(lang.T(o.label))
		b.Style(mygostyle.Background(o.tint.Alpha(0.16)), mygostyle.Hover(mygostyle.Background(o.tint.Alpha(0.28))))
		b.Children(func() {
			fixedText(ui.Span{Text: lang.T(o.label), Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(o.ink))})
		}).OnClick(func() {
			a.paperOrder(o.side)
		})
	}
	if n := len(a.set.Paper.Acct.Orders); n > 0 {
		a.paperMenuButton(t, k, "paper-orders", lang.F("挂单 %d", n), lang.T("挂单"), &f.orders, nil, func() { a.paperOrdersMenu(t, k) })
	}
}

// paperOrdersMenu lists the orders waiting, each to cancel.
func (a *application) paperOrdersMenu(t *ui.Theme, k palette) {
	acct := &a.set.Paper.Acct
	ui.Column().Style(mygostyle.Width(240), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
		for _, o := range acct.Orders {
			ui.Row().Key(fmt.Sprintf("paper-order-%d", o.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.Padding(0, 4, 0, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(orderText(o.Kind, o.Side)+"  "+a.commaPrice(acct.Symbol, o.Price)).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Grow(1), mygostyle.SingleLine(true))
				a.replayIconButton(t, k, fmt.Sprintf("paper-cancel-%d", o.ID), "撤单", "撤单", clearIcon, false, true).OnClick(func() {
					acct.cancel(o.ID)
					a.publishUI()
					a.save()
				})
			})
		}
	})
}

// paperPositionControls close the position, reverse it, and set its stops.
func (a *application) paperPositionControls(t *ui.Theme, k palette, compact bool) {
	acct, f := &a.set.Paper.Acct, &a.paper
	a.replayTextButton(t, k, "paper-close", "平仓", "按现价平掉持仓", clearIcon, compact, a.paperClose)
	if a.paperHere() {
		a.replayTextButton(t, k, "paper-reverse", "反手", "平掉持仓，再反向开同样多", replayIcon, compact, a.paperReverse)
	}
	stops := lang.T("止盈止损")
	if acct.Pos.SL > 0 || acct.Pos.TP > 0 {
		stops += " ✓"
	}
	a.paperMenuButton(t, k, "paper-stops", stops, lang.T("给持仓设止损和止盈"), &f.stops, func() {
		f.sl, f.tp = "", ""
		if acct.Pos.SL > 0 {
			f.sl = strconv.FormatFloat(acct.Pos.SL, 'f', -1, 64)
		}
		if acct.Pos.TP > 0 {
			f.tp = strconv.FormatFloat(acct.Pos.TP, 'f', -1, 64)
		}
	}, func() {
		ui.Column().Style(mygostyle.Width(220), mygostyle.Padding(10), mygostyle.Gap(8)).Children(func() {
			for _, in := range []struct {
				key, name string
				text      *string
			}{{"paper-sl", "止损", &f.sl}, {"paper-tp", "止盈", &f.tp}} {
				ui.Text(lang.T(in.name)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
				textValue := ui.NewSignal(*in.text)
				ui.TextInput(textValue).OnChange(func() { *in.text = textValue.Peek() }).
					Placeholder(lang.T("不设")).Key(in.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).
					Label(lang.T(in.name))
			}
			ui.PrimaryButton(lang.T("设置")).Key("paper-stops-set").OnClick(func() {
				if a.setStops() {
					f.stops = false
					a.publishUI()
				}
			})
		})
	})
}
