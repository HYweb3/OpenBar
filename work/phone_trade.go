package main

import (
	"fmt"
	"math"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// A phone has no room to float a trade bar, nor to drag one about: it lies
// along the chart's foot, its controls taking another line when they must,
// and its order buttons as high as a thumb needs.
const phoneOrderH = 36

func (a *application) phoneDock(bar func(grip func())) {
	ui.Column().Key("phone-dock").Style(mygostyle.Position(mygostyle.Absolute), a.alongFoot(), mygostyle.Bottom(timeH+8)).PassThrough(true).Children(func() { bar(func() {}) })
}

// alongFoot has a bar over a phone's chart as wide as what is around the chart,
// which goes on past it at the sides (chartEdges).
func (a *application) alongFoot() mygostyle.Attr {
	c, side := ui.Current(), modelValue(a, func() islandSide { return a.island })
	return mygostyle.Dynamic(func() mygostyle.Attr {
		side.Get()
		e := a.chartEdges(c)
		return mygostyle.Of(mygostyle.Left(4+e.left), mygostyle.Right(4+e.right))
	})
}

// tradeRow is the line of a trade bar's controls.
func (a *application) tradeRow() ui.Element {
	row := ui.Row().Style(mygostyle.Gap(2), mygostyle.Align(mygostyle.Center))
	if a.phone {
		return row.Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(4, 0), mygostyle.Wrap(true), mygostyle.Justify(mygostyle.Center))
	}
	return row.Style(mygostyle.Height(40))
}

func (a *application) orderButtonH() float32 {
	if a.phone {
		return phoneOrderH
	}
	return 28
}

// phoneScroll is a row of a dialog's head, which on a phone scrolls sideways.
func (a *application) phoneScroll(key string, gap mygostyle.Attr) ui.Element {
	if !a.phone {
		return ui.Row().Style(mygostyle.Width(mygostyle.Fill), gap, mygostyle.Align(mygostyle.Center))
	}
	return ui.ScrollView().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Direction(mygostyle.Horizontal), gap, mygostyle.Align(mygostyle.Center), mygostyle.Overflow(mygostyle.ScrollX))
}

// phoneCards is a trade table on a phone, whose columns run off its side: each
// row is a card of its cells under their columns' titles, three to a line.
func phoneCards(t *ui.Theme, k palette, key string, cols []tradeCol, rows int, row func(i int, cell func(col int, body func()))) {
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
		for i := range rows {
			ui.Row().Key(fmt.Sprintf("%s-%d", key, i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Wrap(true), mygostyle.Padding(10, 12), mygostyle.Gap(8), mygostyle.Radius(8), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).Children(func() {
				row(i, func(col int, body func()) {
					ui.Column().Style(mygostyle.Width(100), mygostyle.Gap(2), mygostyle.Align(mygostyle.Start)).Children(func() {
						if title := cols[col].title; title != "" {
							ui.Text(lang.T(title)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						}
						body()
					})
				})
			})
		}
	})
}

// phoneRealOrders is one of the live report's order lists as cards.
func (a *application) phoneRealOrders(t *ui.Theme, k palette, title string, orders []trading.Order, cancellable, showPnL bool, pnl map[string]float64) {
	if len(orders) == 0 {
		ui.Text(lang.T("没有订单")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		return
	}
	cols := []tradeCol{{title: "时间"}, {title: "方向"}, {title: "品种"}, {title: "数量"}, {title: "价格"}, {title: "状态"}, {title: "收益"}, {}}
	phoneCards(t, k, "real-report-"+title, cols, len(orders), func(i int, cell func(int, func())) {
		o := orders[i]
		cell(0, func() { tradeCellText(trading.OrderTimeCompact(o.Time), t.TextMuted) })
		cell(1, func() {
			side := "买入"
			if o.Side == "sell" {
				side = "卖出"
			}
			tradeCellText(lang.T(side), tradeSideInk(t, k, o.Side))
		})
		cell(2, func() { tradeCellText(o.Symbol, t.Text) })
		cell(3, func() { tradeCellText(o.Filled+"/"+o.Amount, t.Text) })
		cell(4, func() {
			price := o.Price
			if price == "" || price == "0" {
				price = o.TriggerPrice
			}
			tradeCellText(price, t.Text)
		})
		cell(5, func() { tradeCellText(o.Status, t.Text) })
		if v, ok := pnl[o.ID]; showPnL && ok && math.Abs(v) > 0.0001 {
			cell(6, func() { tradeCellText(a.realSignedMoney(v), k.move(v)) })
		}
		if cancellable {
			cell(7, func() {
				ui.Button(lang.T("撤单")).Key(fmt.Sprintf("real-report-cancel-%d", i)).Disabled(modelValue(a, func() bool { return !a.realCanWrite() })).OnClick(func() {
					defer a.publishUI()
					a.reviewRealCancelUI(o)
				})
			})
		}
	})
}
