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

// positionSideText is 多 for a long, 空 for a short, 空仓 for none.
func positionSideText(side int) string {
	switch {
	case side > 0:
		return lang.T("多")
	case side < 0:
		return lang.T("空")
	}
	return lang.T("空仓")
}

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
	if !a.set.Paper.Acct.holds(sym) {
		return
	}
	defer a.publishUI()
	a.changePaper(func(acct *paperAccount) bool {
		if !acct.onBar(sym, market.Bar{T: time.Now().UnixMilli(), O: price, H: price, L: price, C: price}) {
			return false
		}
		base, _ := a.names(sym)
		a.notify(lang.F("模拟交易：%s 有成交", base), "")
		return true
	})
}

// changePaper changes the live account with fn, saving it if fn says it
// changed, and follows the prices of the markets it holds now.
func (a *application) changePaper(fn func(acct *paperAccount) bool) {
	before := a.quotedSymbols()
	if fn(&a.set.Paper.Acct) {
		a.save()
	}
	if !slices.Equal(before, a.quotedSymbols()) {
		a.watchQuotes()
	}
}

func (a *application) togglePaper() {
	defer a.publishUI()
	a.set.Paper.On = !a.set.Paper.On
	a.save()
}

// livePrice is the market's traded price, never an adjusted chart price.
func (a *application) livePrice() (float64, bool) {
	if !a.barPricesAreQuotes(a.symbol, a.interval) {
		q, ok := a.quotes[a.symbol]
		return q.Last, ok && validPrice(q.Last)
	}
	bars := a.live()
	if len(bars) == 0 || !validPrice(bars[len(bars)-1].C) {
		return 0, false
	}
	return bars[len(bars)-1].C, true
}

// paperMark is the chart's market's price for the live account: the chart's,
// the last heard there while the chart has none.
func (a *application) paperMark() float64 {
	if p, ok := a.livePrice(); ok {
		return p
	}
	return a.set.Paper.Acct.Marks[a.symbol]
}

// paperOrder places the bar's order of side in the chart's market: at the
// price now, a position of its own, or waiting for the one typed.
func (a *application) paperOrder(side int) {
	defer a.publishUI()
	f := &a.paper
	price, ok := a.livePrice()
	if !ok {
		return
	}
	at := 0.0
	if f.kind != 0 {
		if at, ok = parsePrice(f.price); !ok {
			f.err = lang.T("先填好挂单价格")
			return
		}
	}
	now := time.Now().UnixMilli()
	a.changePaper(func(acct *paperAccount) bool {
		if f.kind == 0 {
			ok = acct.open(a.symbol, side, a.orderSize(), price, now)
		} else {
			ok = acct.place(a.symbol, orderKind(f.kind-1), side, a.orderSize(), at, price, now)
		}
		return ok
	})
	f.err = ""
	if !ok {
		f.err = lang.T("可用资金不够")
	}
}

// paperClose closes the positions in the chart's market.
func (a *application) paperClose() {
	defer a.publishUI()
	a.changePaper(func(acct *paperAccount) bool {
		return acct.closeAll(a.symbol, 0, a.paperMark(), time.Now().UnixMilli(), exitManual)
	})
}

// paperReverse turns the positions in the chart's market, all on one side,
// the other way.
func (a *application) paperReverse() {
	defer a.publishUI()
	a.changePaper(func(acct *paperAccount) bool {
		return acct.reverse(a.symbol, a.paperMark(), time.Now().UnixMilli())
	})
}

// setStops sets the stop-loss and take-profit of the one position in the
// chart's market as typed, empty for none: each on its side of the price
// now. With more, each is set on its tag on the chart.
func (a *application) setStops() bool {
	defer a.publishUI()
	acct, f := &a.set.Paper.Acct, &a.paper
	held := acct.in(a.symbol)
	if len(held) != 1 {
		return false
	}
	price := a.paperMark()
	p := acct.position(held[0].ID)
	var sl, tp float64
	for _, s := range []struct {
		text string
		to   *float64
		loss bool
	}{{f.sl, &sl, true}, {f.tp, &tp, false}} {
		if strings.TrimSpace(s.text) == "" {
			continue
		}
		v, ok := parsePrice(s.text)
		if !ok || !stopFits(p.Side, s.loss, v, price) {
			f.err = lang.T("止损要在亏损一侧，止盈要在盈利一侧")
			return false
		}
		*s.to = v
	}
	p.SL, p.TP, f.err = sl, tp, ""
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
		return paperBarState{a.set.Paper.On && a.trades() && !a.replay.active && !a.replay.picking, acct.holding(), acct.Leverage, a.orderSize(), f.kind, len(acct.Orders), f.err, a.symbol}
	}, func() {
		if a.set.Paper.On && a.trades() && !a.replay.active && !a.replay.picking {
			owner := a.cell
			ui.DynamicOn(func() bool { return owner.chartEl.Size().Get().Width-axisW < 820 }, func(compact bool) {
				a.on(owner, func() { a.buildPaperBar(t, k, compact) })
			})
		}
	})
}

func (a *application) buildPaperBar(t *ui.Theme, k palette, compact bool) {
	acct, f := &a.set.Paper.Acct, &a.paper
	bar := func(build func(grip func())) {
		a.floatingBar(t, k, "paper", &a.set.PaperBarX, &a.set.PaperBarY, lang.T("拖动模拟交易工具栏"), build)
	}
	if a.phone {
		bar = a.phoneDock
	}
	bar(func(grip func()) {
		ui.Column().Key("paper-bar").Style(mygostyle.Padding(0, 6), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("模拟交易")).Children(func() {
			a.tradeRow().Children(func() {
				grip()
				tradeRegion(a, func() paperPillState {
					return paperPillState{acct.Cash, a.paperMark(), fmt.Sprint(acct.Marks), acct.holding(), acct.ReportOpen}
				}, func() { a.paperAccountPill(t, k, compact) })
				replayDivider(k, compact)
				a.paperMenuButton(t, k, "paper-lev", leverageText(acct.Leverage), lang.T("杠杆与初始资金"), &f.lev, func() {
					f.capital = strconv.FormatFloat(acct.Initial, 'f', -1, 64)
				}, func() { a.paperSettingsMenu(t, k) })
				replayDivider(k, compact)
				a.paperOrderControls(t, k, compact)
				if len(acct.in(a.symbol)) > 0 {
					replayDivider(k, compact)
					a.paperPositionControls(t, k, compact && !a.phone)
				}
				replayDivider(k, compact)
				a.replayIconButton(t, k, "paper-off", "关闭模拟交易", "关闭模拟交易（账户会保留）", clearIcon, false, compact).OnClick(func() {
					a.togglePaper()
				})
			})
			if f.err != "" {
				ui.Text(f.err).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.Padding(0, 8, 6, 8), mygostyle.SingleLine(true))
			}
		})
	})
}

type paperPillState struct {
	cash, price float64
	marks, pos  string
	open        bool
}

type paperBarState struct {
	visible        bool
	position       string
	leverage, size float64
	kind, orders   int
	err, symbol    string
}

// paperAccountPill is the account's equity, or the open position's gain,
// opening the report.
func (a *application) paperAccountPill(t *ui.Theme, k palette, compact bool) {
	acct := &a.set.Paper.Acct
	st := acct.stats(a.symbol, a.paperMark())
	text, col := lang.F("权益 %s", formatWholeUSD(st.Equity)), t.Text
	switch {
	case len(acct.Positions) > 0:
		text, col = holdingText(acct, st.Unrealized, false), k.move(st.Unrealized)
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
	a.popover(b, shown, func(_ ui.Element, m *menuKeys) { menu() })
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
		col        mygostyle.Color
		side       int
	}{{"paper-buy", "买入", k.up, 1}, {"paper-sell", "卖出", k.down, -1}} {
		b := ui.ButtonBase().Key(o.key).Style(mygostyle.Height(a.orderButtonH()), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(o.col.Alpha(0.45))).Label(lang.T(o.label))
		b.Style(mygostyle.Background(o.col.Alpha(0.16)), mygostyle.Hover(mygostyle.Background(o.col.Alpha(0.28))))
		b.Children(func() {
			fixedText(ui.Span{Text: lang.T(o.label), Style: mygostyle.Of(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(o.col))})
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
			ui.Row().Key(fmt.Sprintf("paper-order-%d", o.ID)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.Padding(mygostyle.Pad(0, 4, 0, 10).Logical()), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				text := orderText(o.Kind, o.Side) + "  " + a.commaPrice(o.Symbol, o.Price)
				if o.Symbol != a.symbol {
					base, _ := a.names(o.Symbol)
					text = base + " " + text
				}
				ui.Text(text).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.Grow(1), mygostyle.SingleLine(true))
				a.replayIconButton(t, k, fmt.Sprintf("paper-cancel-%d", o.ID), "撤单", "撤单", clearIcon, false, true).OnClick(func() {
					a.changePaper(func(acct *paperAccount) bool { acct.cancel(o.ID); return true })
					a.publishUI()
				})
			})
		}
	})
}

// paperPositionControls close the positions in the chart's market, turn
// them the other way when all are on one side, and set the stops of one.
func (a *application) paperPositionControls(t *ui.Theme, k palette, compact bool) {
	acct, f := &a.set.Paper.Acct, &a.paper
	held := acct.in(a.symbol)
	a.replayTextButton(t, k, "paper-close", "平仓", "按现价平掉这个品种的持仓", clearIcon, compact, a.paperClose)
	if acct.side(a.symbol) != 0 {
		a.replayTextButton(t, k, "paper-reverse", "反手", "平掉持仓，再反向开同样多", replayIcon, compact, a.paperReverse)
	}
	if len(held) != 1 { // each position's stops are on its tag on the chart
		return
	}
	pos := held[0]
	stops := lang.T("止盈止损")
	if pos.SL > 0 || pos.TP > 0 {
		stops += " ✓"
	}
	a.paperMenuButton(t, k, "paper-stops", stops, lang.T("给持仓设止损和止盈"), &f.stops, func() {
		f.sl, f.tp = "", ""
		if pos.SL > 0 {
			f.sl = strconv.FormatFloat(pos.SL, 'f', -1, 64)
		}
		if pos.TP > 0 {
			f.tp = strconv.FormatFloat(pos.TP, 'f', -1, 64)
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
