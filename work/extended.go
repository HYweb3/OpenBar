package main

import (
	"context"
	"fmt"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// A US stock's hours outside the regular ones, as TradingView shows them:
// with ETH on the top bar its intraday bars run 4:00 to 20:00 New York time,
// the pre-market and the after-hours shaded; with RTH, and in the market's
// detail, the latest pre-market or after-hours price as a dashed line and
// its move from the regular close.

// The sessions' colors: TradingView's orange for the pre-market, blue after.
var (
	preColor  = mygostyle.Hex("#fb8c00")
	postColor = mygostyle.Hex("#2962ff")
)

func sessionColor(s market.Session) mygostyle.Color {
	if s == market.SessionPre {
		return preColor
	}
	return postColor
}

// sessionName is 盘前 or 盘后.
func sessionName(s market.Session) string {
	if s == market.SessionPre {
		return lang.T("盘前")
	}
	return lang.T("盘后")
}

// eth is whether the chart shows a US stock's extended hours: the setting is
// on, and the bars are shorter than a day.
func (a *application) eth() bool {
	return market.IsUSStock(a.symbol) && a.set.StocksETH && a.intervalMs() < 86_400_000
}

// extState is a US stock's last asked extended-hours price.
type extState struct {
	q     market.ExtQuote
	ok    bool
	asked time.Time
}

// askExtended asks, a minute apart, for the pre-market or after-hours price
// of a US stock on the chart.
func (a *application) askExtended(sym string) {
	if !market.IsUSStock(sym) {
		return
	}
	e := a.ext[sym]
	if time.Since(e.asked) < time.Minute {
		return
	}
	e.asked = time.Now()
	a.ext[sym] = e
	y := a.yahoo
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		q, ok, err := y.Extended(ctx, sym)
		if err != nil {
			return
		}
		a.post(func() {
			e := a.ext[sym]
			e.q, e.ok = q, ok
			a.ext[sym] = e
		})
	})
}

// extQuote is sym's pre-market or after-hours price, while there is one.
func (a *application) extQuote(sym string) (market.ExtQuote, bool) {
	e := a.ext[sym]
	return e.q, e.ok && e.q.Base > 0
}

// shadeSessions tints the pre-market's and the after-hours' bars of a US
// stock shown with its extended hours, a run of them at a time.
func (a *application) shadeSessions(p *ui.Painter, plot ui.Rect, bars []market.Bar, from, to int, x func(int) float32, spacing float32) {
	if !a.eth() || a.replay.picking {
		return
	}
	for i := from; i <= to; {
		s := market.USSession(bars[i].T)
		j := i
		for j+1 <= to && market.USSession(bars[j+1].T) == s {
			j++
		}
		if s != market.SessionRegular {
			l, r := x(i)-spacing/2, x(j)+spacing/2
			p.Fill(ui.Rect{X: l, Y: plot.Y, W: r - l, H: plot.H}, sessionColor(s).Alpha(0.07), 0)
		}
		i = j + 1
	}
}

// drawExtended is the pre-market or after-hours price as a dashed line
// across the chart and its label on the price axis, while the candles do
// not show it themselves (RTH, or days).
func (a *application) drawExtended(p *ui.Painter, plot ui.Rect, axisX float32, y func(float64) float32, mid func(float32) float32, px, size float32, priceText func(float64) string) {
	q, ok := a.extQuote(a.symbol)
	if !ok || a.eth() || a.replay.active {
		return
	}
	yy := mid(y(q.Price))
	if yy < plot.Y || yy > plot.Y+plot.H {
		return
	}
	col := sessionColor(q.Session)
	dash(p, plot.X, yy, plot.X+plot.W, yy, px, col, "")
	tag := span(sessionName(q.Session), size, col, 600)

	w, _ := paintTextSize(p, 0, tag)
	label(p, plot.X+plot.W-w-8, yy-9, tag, alignStart)
	p.Fill(ui.Rect{X: plot.X + plot.W, Y: yy - 10, W: axisW, H: 20}, col, 2)
	label(p, axisX, yy, span(priceText(q.Price), size+0.5, onColor(col), 600), alignStart)
}

// extDetail is the market's detail's line of its pre-market or after-hours
// price and move: 盘后 133.63 −3.73%.
func (a *application) extDetail(t *ui.Theme, k palette) {
	q, ok := a.extQuote(a.symbol)
	if !ok {
		return
	}
	col := sessionColor(q.Session)
	ui.Row().Key("watch-detail-ext").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 14, 0, 14), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Box().Style(mygostyle.Padding(1, 6), mygostyle.Radius(4), mygostyle.Background(col.Alpha(0.16))).Children(func() {
			ui.Text(sessionName(q.Session)).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(600), mygostyle.TextColor(col), mygostyle.SingleLine(true))
		})
		ui.Text(a.commaPrice(a.symbol, q.Price)).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.text), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		ui.Text(a.signedPrice(a.symbol, q.Price-q.Base)+"  "+fmt.Sprintf("%+.2f%%", q.Change()*100)).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.move(q.Change())), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
	})
}
