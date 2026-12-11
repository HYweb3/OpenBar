package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const (
	orderBookWidth        = 264
	orderBookLevels       = 10
	orderBookFetchLimit   = 20
	orderBookPollInterval = 1500 * time.Millisecond
)

var orderBookIcon = svg("<path d='M2 12.5V5.5h2.5V8h2.5v4.5M14 12.5V4h-2.5v3.5H9v5'/><path d='M1.5 12.5h13'/>")

// bookMetrics holds summary metrics derived from an L2 order book snapshot.
type bookMetrics struct {
	BestBid, BestAsk, MidPrice, Spread, SpreadBps float64
	TotalBidQty, TotalAskQty, BidRatio, MaxCumQty float64
	Valid                                         bool
}

// computeBookMetrics computes spread, basis-point spread, bid/ask cumulative
// volume, bid imbalance ratio, and max cumulative depth from ob.
func computeBookMetrics(ob market.OrderBook) bookMetrics {
	var m bookMetrics
	if len(ob.Bids) > 0 {
		m.BestBid = ob.Bids[0].Price
		sum := 0.0
		for _, lvl := range ob.Bids {
			sum += lvl.Qty
		}
		if last := ob.Bids[len(ob.Bids)-1].Total; last > sum {
			sum = last
		}
		m.TotalBidQty = sum
	}
	if len(ob.Asks) > 0 {
		m.BestAsk = ob.Asks[0].Price
		sum := 0.0
		for _, lvl := range ob.Asks {
			sum += lvl.Qty
		}
		if last := ob.Asks[len(ob.Asks)-1].Total; last > sum {
			sum = last
		}
		m.TotalAskQty = sum
	}
	m.MaxCumQty = max(m.TotalBidQty, m.TotalAskQty)
	if tot := m.TotalBidQty + m.TotalAskQty; tot > 0 {
		m.BidRatio = m.TotalBidQty / tot
	}
	if len(ob.Bids) > 0 && len(ob.Asks) > 0 && m.BestBid > 0 && m.BestAsk > 0 {
		m.MidPrice = (m.BestBid + m.BestAsk) / 2
		m.Spread = m.BestAsk - m.BestBid
		if m.MidPrice > 0 {
			m.SpreadBps = (m.Spread / m.MidPrice) * 10000
		}
		m.Valid = true
	}
	return m
}

// orderBookState manages the docked L2 Order Book side panel and its background
// polling loop. All fields belong to the UI thread; background polls hand back
// results via a.post guarded by Gen.
type orderBookState struct {
	Symbol    string
	Book      market.OrderBook
	Loading   bool
	Err       string
	Gen       int
	stop      context.CancelFunc
	fetchFn   func(ctx context.Context, sym string, limit int) (market.OrderBook, error)
	pollEvery time.Duration // 0 uses orderBookPollInterval; <0 fetches once (for synchronous tests)
}

func (a *application) stopOrderBook() {
	a.ob.Gen++
	if a.ob.stop != nil {
		a.ob.stop()
		a.ob.stop = nil
	}
	a.ob.Loading = false
}

func (a *application) toggleOrderBook() {
	a.setPopup(&a.toolsMenu, false)
	a.set.OrderBook = !a.set.OrderBook
	a.save()
	if !a.set.OrderBook {
		a.stopOrderBook()
		return
	}
	a.syncOrderBook()
}

func (a *application) refreshOrderBook() {
	if !a.set.OrderBook {
		return
	}
	a.stopOrderBook()
	if f := a.books[a.ob.Symbol]; f != nil { // streamed: syncBooks starts it again
		f.stop()
		delete(a.books, a.ob.Symbol)
	}
	a.ob.Symbol = ""
	a.syncOrderBook()
}

func (a *application) syncOrderBook() {
	if !a.set.OrderBook {
		a.stopOrderBook()
		return
	}
	sym := a.symbol
	if a.ob.Symbol == sym && (a.ob.stop != nil || !market.SupportsDepth(sym)) {
		return
	}
	a.stopOrderBook()
	a.ob.Symbol = sym
	a.ob.Book = market.OrderBook{}
	a.ob.Err = ""
	if !market.SupportsDepth(sym) {
		a.ob.Loading = false
		return
	}
	a.ob.Loading = true
	if _, ok := a.booksOf(sym); ok && a.ob.fetchFn == nil {
		// Streamed whole: syncBooks keeps its feed, which hands the panel
		// the top of the book as it changes.
		a.ob.stop = func() {}
		if f := a.books[sym]; f != nil && f.rev != 0 {
			a.ob.Book, a.ob.Loading = f.top, false
		}
		return
	}
	gen := a.ob.Gen
	ctx, stop := context.WithCancel(context.Background())
	a.ob.stop = stop
	fetchFn := a.ob.fetchFn
	httpClient := a.bin.HTTP
	pollEvery := a.ob.pollEvery
	if pollEvery == 0 {
		pollEvery = orderBookPollInterval
	}
	a.spawn(func() {
		a.pollOrderBook(ctx, gen, sym, fetchFn, httpClient, pollEvery)
	})
}

func (a *application) pollOrderBook(
	ctx context.Context,
	gen int,
	sym string,
	fetchFn func(context.Context, string, int) (market.OrderBook, error),
	httpClient *http.Client,
	pollEvery time.Duration,
) {
	fetchOnce := func() {
		var (
			book market.OrderBook
			err  error
		)
		if fetchFn != nil {
			book, err = fetchFn(ctx, sym, orderBookFetchLimit)
		} else {
			rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			book, err = market.FetchDepth(rctx, httpClient, sym, orderBookFetchLimit)
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if a.ob.Gen != gen || !a.set.OrderBook || a.ob.Symbol != sym {
				return
			}
			defer a.publishUI()
			a.ob.Loading = false
			if err != nil {
				a.ob.Err = shorten(errText(err), 120)
				return
			}
			a.ob.Book = book
			a.ob.Err = ""
		})
	}
	fetchOnce()
	if pollEvery < 0 || ctx.Err() != nil {
		return
	}
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fetchOnce()
		}
	}
}

// orderBookSymbolName returns a compact display name for the order book header.
func (a *application) orderBookSymbolName(sym string) string {
	base, quote := a.names(sym)
	name := base + suffix(quote)
	if market.IsPerp(sym) {
		name += ".P"
	}
	return name
}

// orderBookPanel renders the docked L2 Order Book & Depth Curve side panel.
func (a *application) orderBookPanel(t *ui.Theme, k palette) {
	if !a.set.OrderBook {
		return
	}
	if a.ob.Symbol != a.symbol {
		a.syncOrderBook()
	}
	type panelState struct {
		sym, err string
		at       int64
		loading  bool
	}
	state := modelValue(a, func() panelState { return panelState{a.symbol, a.ob.Err, a.ob.Book.UpdatedAt, a.ob.Loading} })
	ui.DynamicOn(state.Get, func(panelState) {
		panel(ui.Column().Key("orderbook-panel"), k).Style(mygostyle.Width(orderBookWidth), mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true)).
			Label(lang.T("盘口深度")).Children(func() {
			a.orderBookHeader(t, k)

			if !market.SupportsDepth(a.symbol) {
				ui.Column().Key("ob-unsupported").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 18), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
					ui.Icon(orderBookIcon).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.TextColor(t.TextMuted.Alpha(0.55)))
					ui.Text(lang.T("当前品种不支持实时 L2 盘口（支持 Binance、Bybit 加密货币与永续合约）")).
						Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
				})
				return
			}

			hasBook := len(a.ob.Book.Bids) > 0 || len(a.ob.Book.Asks) > 0
			if !hasBook && a.ob.Err != "" {
				ui.Column().Key("ob-error").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 18), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
					ui.Text(lang.T("盘口深度加载失败")).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
					ui.Text(a.ob.Err).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.MaxWidth(220), mygostyle.TextAlign(mygostyle.Center))
					ui.Button(lang.T("重试")).Key("ob-retry").OnClick(func() {
						a.refreshOrderBook()
					})
				})
				return
			}
			if !hasBook && a.ob.Loading {
				ui.Column().Key("ob-loading").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 18), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
					ui.Text(lang.T("正在加载盘口深度…")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
				return
			}
			if !hasBook {
				ui.Column().Key("ob-empty").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(24, 18), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
					ui.Text(lang.T("暂无盘口数据")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				})
				return
			}

			book := a.ob.Book
			metrics := computeBookMetrics(book)

			// Market Depth Mountain Curve.
			ui.Box().Key("ob-depth-chart").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(92), mygostyle.NoShrink(true), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					drawDepthCurve(p, r, book, metrics, k)
				})

			// Bid/Ask Imbalance Meter.
			a.orderBookImbalance(t, k, metrics)
			feed := a.books[a.ob.Symbol]
			wall := 0.0
			if feed != nil {
				wall = feed.wall
				a.orderBookWalls(t, k, feed)
			}

			// Column Headers.
			ui.Row().Key("ob-col-header").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(lang.T("价格")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
				ui.Text(lang.T("数量")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Width(68), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
				ui.Text(lang.T("累计")).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
			})

			asks := book.Asks[:min(len(book.Asks), orderBookLevels)]
			bids := book.Bids[:min(len(book.Bids), orderBookLevels)]
			ladderMaxCum := 0.0
			if len(asks) > 0 {
				ladderMaxCum = max(ladderMaxCum, asks[len(asks)-1].Total)
			}
			if len(bids) > 0 {
				ladderMaxCum = max(ladderMaxCum, bids[len(bids)-1].Total)
			}

			// Scrollable Asks Ladder -> Spread Strip -> Bids Ladder (fits without scrolling at 820px height).
			ui.ScrollView().Key("ob-ladder").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
					// Asks: highest-to-lowest so best ask sits closest to the spread.
					for i := len(asks) - 1; i >= 0; i-- {
						a.orderBookRow(t, k, fmt.Sprintf("ob-ask-%d", i), asks[i], ladderMaxCum, false, wall > 0 && asks[i].Qty >= wall)
					}

					// Spread Strip.
					a.orderBookSpread(t, k, metrics)

					// Bids: highest-to-lowest so best bid sits closest to the spread.
					for i := range bids {
						a.orderBookRow(t, k, fmt.Sprintf("ob-bid-%d", i), bids[i], ladderMaxCum, true, wall > 0 && bids[i].Qty >= wall)
					}
				})
			})

			// Transient poll failure bar while displaying the last good snapshot.
			if a.ob.Err != "" {
				ui.Row().Key("ob-stale-err").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.field), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					ui.Text(a.ob.Err).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.downInk), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
					b := ui.ButtonBase().Key("ob-stale-retry").Style(mygostyle.Height(20), mygostyle.Padding(0, 6, 0, 6), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("重试"))
					b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
					b.Children(func() {
						ui.Text(lang.T("重试")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(k.accent), mygostyle.SingleLine(true))
					})
					b.OnClick(func() {
						a.refreshOrderBook()
					})
				})
			}

			// Footer aligned with the chart bottom bar: venue badge + click-to-alert hint.
			ui.Row().Key("ob-footer").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(bottomBarH), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text(venue(a.symbol)).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
				ui.Box().Style(mygostyle.Grow(1))
				ui.Text(lang.T("点击价格设警报")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
			})
		})
	})
}

func (a *application) orderBookHeader(t *ui.Theme, k palette) {
	ui.Row().Key("ob-header").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(36), mygostyle.NoShrink(true), mygostyle.Padding(0, 8, 0, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(lang.T("盘口深度")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
		ui.Text(a.orderBookSymbolName(a.symbol)).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))

		if market.SupportsDepth(a.symbol) {
			ref := ui.ButtonBase().Key("ob-refresh").Style(mygostyle.Width(24), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("刷新盘口")).Tooltip(lang.T("刷新盘口"))
			ref.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			ref.Children(func() {
				ui.Icon(refreshIcon).Style(mygostyle.Width(13), mygostyle.Height(13), mygostyle.TextColor(t.TextMuted))
			})
			ref.OnClick(func() {
				a.refreshOrderBook()
			})
		}

		cls := ui.ButtonBase().Key("ob-close").Style(mygostyle.Width(24), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("关闭盘口深度")).Tooltip(lang.T("关闭盘口深度"))
		cls.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		cls.Children(func() {
			ui.Icon(clearIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(t.TextMuted))
		})
		cls.OnClick(func() {
			a.toggleOrderBook()
		})
	})
}

func (a *application) orderBookImbalance(t *ui.Theme, k palette, m bookMetrics) {
	bidPct := int(math.Round(m.BidRatio * 100))
	if m.TotalBidQty+m.TotalAskQty == 0 {
		bidPct = 50
	}
	askPct := 100 - bidPct
	ratio := float32(m.BidRatio)
	if m.TotalBidQty+m.TotalAskQty == 0 {
		ratio = 0.5
	}
	ui.Column().Key("ob-imbalance").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(6, 12, 7, 12), mygostyle.Gap(5), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.F("买盘 %d%%", bidPct)).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.upInk), mygostyle.SingleLine(true))
			ui.Box().Style(mygostyle.Grow(1))
			ui.Text(lang.F("卖盘 %d%%", askPct)).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.downInk), mygostyle.SingleLine(true))
		})
		ui.Box().Key("ob-imbalance-bar").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(6)).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			rad := r.H / 2
			p.Fill(r, k.field, rad)
			p.Clip(r, rad, func() {
				bidW := r.W * ratio
				const gap = float32(1.5)
				switch {
				case ratio <= 0:
					p.Fill(r, k.down, 0)
				case ratio >= 1:
					p.Fill(r, k.up, 0)
				default:
					leftW := max(bidW-gap/2, 0)
					rightX := min(r.X+bidW+gap/2, r.X+r.W)
					if leftW > 0 {
						p.Fill(ui.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}, k.up, 0)
					}
					if rightW := r.X + r.W - rightX; rightW > 0 {
						p.Fill(ui.Rect{X: rightX, Y: r.Y, W: rightW, H: r.H}, k.down, 0)
					}
				}
			})
		})
	})
}

func (a *application) orderBookSpread(t *ui.Theme, k palette, m bookMetrics) {
	ui.Column().Key("ob-spread").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(42), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Gap(1), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Background(k.field), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 1, 0)).Children(func() {
		if !m.Valid {
			ui.Text("—").Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(600), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			return
		}
		ui.Text(a.commaPrice(a.symbol, m.MidPrice)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(700), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
		ui.Text(lang.F("价差 %s · %s bps", a.commaPrice(a.symbol, m.Spread), formatSpreadBps(m.SpreadBps))).
			Style(mygostyle.FontSize(10.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
}

// A wall's row has its quantity bold in its side's color, and a bar at its
// left.
func (a *application) orderBookRow(t *ui.Theme, k palette, key string, lvl market.DepthLevel, maxCum float64, isBid, wall bool) {
	priceStr := a.commaPrice(a.symbol, lvl.Price)
	qtyStr := formatOrderQty(lvl.Qty)
	totStr := formatOrderQty(lvl.Total)

	priceCol, barCol, rowLabel := k.downInk, k.down.Alpha(0.18), lang.F("卖盘 %s", priceStr)
	if isBid {
		priceCol, barCol, rowLabel = k.upInk, k.up.Alpha(0.18), lang.F("买盘 %s", priceStr)
	}
	frac := 0.0
	if maxCum > 0 {
		frac = min(max(lvl.Total/maxCum, 0), 1)
	}

	row := ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(rowLabel).Tooltip(lang.T("点击在此价格创建警报"))
	row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	rowW := row.Bounds().W
	if rowW <= 0 {
		rowW = orderBookWidth - 1
	}
	row.Children(func() {
		if frac > 0 {
			ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(1), mygostyle.Bottom(1), mygostyle.Right(0), mygostyle.Width(rowW*float32(frac)), mygostyle.Background(barCol)).PassThrough(true)
		}
		ui.Text(priceStr).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(priceCol), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
		qty := ui.Text(qtyStr).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Width(68), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
		if wall {
			qty.Style(mygostyle.FontWeight(700), mygostyle.TextColor(priceCol))
			ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(2), mygostyle.Bottom(2), mygostyle.Left(0), mygostyle.Width(3), mygostyle.Background(priceCol)).PassThrough(true)
		}
		ui.Text(totStr).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))
	})
	row.OnClick(func() {
		a.openAlerts(lvl.Price)
	})
}

// drawDepthCurve paints a native staircase cumulative depth mountain curve:
// green Bid curve on the left half, red Ask curve on the right half.
func drawDepthCurve(p *ui.Painter, r ui.Rect, ob market.OrderBook, m bookMetrics, k palette) {
	if r.W <= 24 || r.H <= 24 || m.MaxCumQty <= 0 {
		return
	}
	const padX, padT, padB, halfGap = float32(6), float32(10), float32(8), float32(2)
	leftX := r.X + padX
	rightX := r.X + r.W - padX
	topY := r.Y + padT
	bottomY := r.Y + r.H - padB
	midX := r.X + r.W/2
	bidRight := midX - halfGap
	askLeft := midX + halfGap
	halfW := max(bidRight-leftX, 4)
	plotH := max(bottomY-topY, 8)

	scaleY := m.MaxCumQty * 1.08
	yOf := func(cum float64) float32 {
		return bottomY - float32(min(max(cum/scaleY, 0), 1))*plotH
	}

	s := p.Scale()
	px := 1 / s
	snap := func(v float32) float32 { return (float32(math.Floor(float64(v*s))) + 0.5) / s }

	// Baseline and subtle dashed mid-price divider.
	p.Line(leftX, snap(bottomY), rightX, snap(bottomY), px, k.line)
	dash(p, snap(midX), topY, snap(midX), bottomY, px, k.muted.Alpha(0.35), "")

	// Determine symmetric price span around mid-price when both sides exist.
	midPrice := m.MidPrice
	bidSpan, askSpan := 0.0, 0.0
	if len(ob.Bids) > 0 {
		ref := midPrice
		if ref <= 0 {
			ref = ob.Bids[0].Price
		}
		bidSpan = max(ref-ob.Bids[len(ob.Bids)-1].Price, 0)
	}
	if len(ob.Asks) > 0 {
		ref := midPrice
		if ref <= 0 {
			ref = ob.Asks[0].Price
		}
		askSpan = max(ob.Asks[len(ob.Asks)-1].Price-ref, 0)
	}
	priceSpan := max(bidSpan, askSpan)

	p.Clip(ui.Rect{X: leftX, Y: r.Y, W: rightX - leftX, H: r.H}, 0, func() {
		// Left half: Bid cumulative staircase (right-to-left from best bid to deepest bid).
		if n := len(ob.Bids); n > 0 {
			ref := midPrice
			if ref <= 0 {
				ref = ob.Bids[0].Price
			}
			bidX := func(i int) float32 {
				if priceSpan > 0 && ob.Bids[i].Price <= ref {
					t := float32((ref - ob.Bids[i].Price) / priceSpan)
					return max(leftX, bidRight-min(t, 1)*halfW)
				}
				return bidRight - float32(i)/float32(max(n, 1))*halfW
			}
			var fill ui.Path
			stroke := liner{p: p, w: 1.7, c: k.up}
			x0, y0 := bidX(0), yOf(ob.Bids[0].Total)
			fill.MoveTo(x0, bottomY).LineTo(x0, y0)
			stroke.lineTo(x0, bottomY)
			stroke.lineTo(x0, y0)
			prevY := y0
			for i := 1; i < n; i++ {
				xi, yi := bidX(i), yOf(ob.Bids[i].Total)
				fill.LineTo(xi, prevY).LineTo(xi, yi)
				stroke.lineTo(xi, prevY)
				stroke.lineTo(xi, yi)
				prevY = yi
			}
			fill.LineTo(leftX, prevY).LineTo(leftX, bottomY).Close()
			stroke.lineTo(leftX, prevY)
			p.FillPath(&fill, k.up.Alpha(0.22))
			stroke.flush()
		}

		// Right half: Ask cumulative staircase (left-to-right from best ask to deepest ask).
		if n := len(ob.Asks); n > 0 {
			ref := midPrice
			if ref <= 0 {
				ref = ob.Asks[0].Price
			}
			askX := func(i int) float32 {
				if priceSpan > 0 && ob.Asks[i].Price >= ref {
					t := float32((ob.Asks[i].Price - ref) / priceSpan)
					return min(rightX, askLeft+min(t, 1)*halfW)
				}
				return askLeft + float32(i)/float32(max(n, 1))*halfW
			}
			var fill ui.Path
			stroke := liner{p: p, w: 1.7, c: k.down}
			x0, y0 := askX(0), yOf(ob.Asks[0].Total)
			fill.MoveTo(x0, bottomY).LineTo(x0, y0)
			stroke.lineTo(x0, bottomY)
			stroke.lineTo(x0, y0)
			prevY := y0
			for i := 1; i < n; i++ {
				xi, yi := askX(i), yOf(ob.Asks[i].Total)
				fill.LineTo(xi, prevY).LineTo(xi, yi)
				stroke.lineTo(xi, prevY)
				stroke.lineTo(xi, yi)
				prevY = yi
			}
			fill.LineTo(rightX, prevY).LineTo(rightX, bottomY).Close()
			stroke.lineTo(rightX, prevY)
			p.FillPath(&fill, k.down.Alpha(0.22))
			stroke.flush()
		}
	})

	// Subtle max cumulative volume hint in the open center valley above the spread.
	label(p, midX, r.Y+8, span(formatOrderQty(m.MaxCumQty), 9.5, k.muted, 0), alignCenter)
}

func formatOrderQty(v float64) string {
	switch {
	case v >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.2fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.2fK", v/1e3)
	case v >= 100:
		return fmt.Sprintf("%.1f", v)
	case v >= 0.01:
		return fmt.Sprintf("%.3f", v)
	case v > 0:
		return fmt.Sprintf("%.4f", v)
	default:
		return "0"
	}
}

func formatSpreadBps(bps float64) string {
	if math.Abs(bps) >= 10 {
		return fmt.Sprintf("%.1f", bps)
	}
	return fmt.Sprintf("%.2f", bps)
}
