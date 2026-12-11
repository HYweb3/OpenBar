// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/orderFlowEngine.ts, components/OBIPanel.tsx, components/OrderBook.tsx, rewritten in Go and changed.

package main

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// bookStreamer is a feed that streams a market's whole order book:
// Binance's spot pairs' and perpetuals'.
type bookStreamer interface {
	StreamBook(ctx context.Context, symbol string, fn func(*market.Book)) error
}

const (
	// obiBand is the part of the book the imbalance weighs: within ±0.5%
	// of the mid. The top levels alone flip with every quote; a band
	// that wide holds what a move of a few minutes would trade into, and
	// the stream keeps it whole for any market liquid enough to have one.
	obiBand  = 0.005
	obiAlpha = 0.15 // the imbalance's EMA, a step a book message
	// wallBuckets is how many rows a side, a footprint row high, walls
	// are looked for among: Order Flow Screener's book depth.
	wallBuckets = 200
	bookEvery   = 250 * time.Millisecond // how often the book goes to the main thread
	obiKeep     = 24 * 3600              // the seconds of imbalance kept
)

// bookRevs numbers the changes to any market's book.
var bookRevs atomic.Int64

// bookFeed is a market's order book as its depth stream keeps it, for the
// order book panel and the order book kinds. It belongs to the main thread:
// the stream's goroutine hands it what changed with post.
type bookFeed struct {
	stop    context.CancelFunc
	top     market.OrderBook // the nearest orderBookFetchLimit levels a side
	wall    float64          // a row this big is a wall; 0 till the book comes
	walls   []bookWall       // the walls, nearest the mid first
	obi     []float64        // exact EMA values, oldest first
	clock   []obiRun         // first sample and any breaks in the one-second clock
	obiBase int64            // absolute sample index of obi[0]
	since   int64            // when the stream began, Unix ms
	err     string
	rev     int64
	// The heatmap's: its columns, while wantDepth, the rows' height, and
	// its picture.
	wantDepth atomic.Bool
	depth     []depthCol
	step      float64
	heat      heatmap
}

// bookWall is a row of the book, a footprint row high, with a wall's
// worth of orders.
type bookWall struct {
	price, qty float64
	bid        bool
}

// obiPoint is the imbalance's EMA at the end of the second from t, Unix ms.
type obiPoint struct {
	t int64
	v float64
}

type obiRun struct{ index, t int64 }

// obi is (B−A)/(B+A) of what is bid and asked within obiBand of mid.
func obi(b *market.Book, mid float64) float64 {
	var bid, ask float64
	for p, q := range b.Bids {
		if p >= mid*(1-obiBand) {
			bid += q
		}
	}
	for p, q := range b.Asks {
		if p <= mid*(1+obiBand) {
			ask += q
		}
	}
	if bid+ask == 0 {
		return 0
	}
	return (bid - ask) / (bid + ask)
}

// bestOf is the book's best bid and ask, 0 for a side with none.
func bestOf(b *market.Book) (bid, ask float64) {
	for p := range b.Bids {
		bid = max(bid, p)
	}
	for p := range b.Asks {
		if ask == 0 || p < ask {
			ask = p
		}
	}
	return bid, ask
}

// findWalls sums the book into rows step high, the wallBuckets nearest the
// mid a side, and finds those far above the typical row and in the top
// tenth: at least max(4 × the median, the 90th percentile).
func findWalls(b *market.Book, step float64) (wall float64, walls []bookWall) {
	rows := func(side map[float64]float64, bid bool) map[int64]float64 {
		out := map[int64]float64{}
		for p, q := range side {
			k := int64(math.Floor(p/step + 1e-9))
			if bid {
				k = int64(math.Ceil(p/step - 1e-9))
			}
			out[k] += q
		}
		return out
	}
	type row struct {
		k   int64
		q   float64
		bid bool
	}
	var all []row
	for _, s := range []struct {
		m   map[float64]float64
		bid bool
	}{{b.Bids, true}, {b.Asks, false}} {
		var side []row
		for k, q := range rows(s.m, s.bid) {
			side = append(side, row{k, q, s.bid})
		}
		slices.SortFunc(side, func(x, y row) int {
			if s.bid {
				return cmp.Compare(y.k, x.k)
			}
			return cmp.Compare(x.k, y.k)
		})
		all = append(all, side[:min(len(side), wallBuckets)]...)
	}
	if len(all) == 0 {
		return 0, nil
	}
	sizes := make([]float64, len(all))
	for i, r := range all {
		sizes[i] = r.q
	}
	slices.Sort(sizes)
	wall = max(4*sizes[len(sizes)/2], sizes[len(sizes)*9/10])
	for _, r := range all {
		if r.q >= wall {
			walls = append(walls, bookWall{price: float64(r.k) * step, qty: r.q, bid: r.bid})
		}
	}
	return wall, walls
}

// syncBooks streams the books wanted, and stops those no longer: the
// panel's market's, and those of the charts showing an order book kind,
// the tabs not shown's too, for the markets that stream theirs. Each frame.
func (a *application) syncBooks() {
	want := map[string]bool{}
	if a.set.OrderBook && a.ob.fetchFn == nil {
		if _, ok := a.booksOf(a.symbol); ok {
			want[a.symbol] = true
		}
	}
	depth := map[string]bool{}
	for _, c := range a.allCells() {
		if w := c.wanted(); w.book {
			if _, ok := a.booksOf(c.symbol); ok {
				want[c.symbol] = true
				depth[c.symbol] = depth[c.symbol] || w.depth
			}
		}
	}
	for sym, f := range a.books {
		if !want[sym] {
			f.stop()
			delete(a.books, sym)
		}
	}
	for sym := range want {
		if a.books[sym] == nil {
			a.startBook(sym)
		}
		f := a.books[sym]
		if f.wantDepth.Store(depth[sym]); !depth[sym] && f.depth != nil {
			f.depth, f.heat = nil, heatmap{}
		}
	}
}

func (a *application) startBook(sym string) {
	bs, _ := a.booksOf(sym)
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithCancel(parent)
	f := &bookFeed{stop: stop, since: time.Now().UnixMilli()}
	a.books[sym] = f
	tick := a.tick(sym)
	a.spawn(func() { a.streamBook(ctx, bs, sym, f, tick) })
}

// streamBook follows a market's book, reconnecting with a growing pause,
// and hands the feed what it needs every bookEvery: the imbalance's EMA a
// second, the top of the book and its walls.
func (a *application) streamBook(ctx context.Context, bs bookStreamer, sym string, f *bookFeed, tick float64) {
	var ema float64
	var have bool
	var cur obiPoint // the second being sampled
	var points []obiPoint
	var cols []depthCol
	var step float64
	var sent time.Time
	deliver := func(fn func()) {
		a.postStream(sym, nil, func() {
			if a.books[sym] == f {
				fn()
				f.rev = bookRevs.Add(1)
			}
		})
	}
	pause := time.Second
	for {
		err := bs.StreamBook(ctx, sym, func(b *market.Book) {
			bid, ask := bestOf(b)
			if bid <= 0 || ask <= 0 {
				return
			}
			mid := (bid + ask) / 2
			if step == 0 {
				step = rowStep(tick, mid)
			}
			v := obi(b, mid)
			if !have {
				ema, have = v, true
			} else {
				ema += obiAlpha * (v - ema)
			}
			now := time.Now().UnixMilli()
			if sec := now - now%1000; sec != cur.t {
				if cur.t != 0 {
					points = append(points, cur)
					if f.wantDepth.Load() { // the book as the second ended
						cols = append(cols, depthColumn(b, mid, step, cur.t))
					}
				}
				cur.t = sec
			}
			cur.v = ema
			if time.Since(sent) < bookEvery {
				return
			}
			sent = time.Now()
			bids, asks := b.Top(orderBookFetchLimit)
			top := market.OrderBook{Symbol: sym, Bids: bids, Asks: asks, UpdatedAt: now}
			wall, walls := findWalls(b, step)
			slices.SortFunc(walls, func(x, y bookWall) int { return cmp.Compare(math.Abs(x.price-mid), math.Abs(y.price-mid)) })
			pts, depth := append(points, cur), cols
			points, cols = nil, nil
			pause = time.Second
			st := step
			deliver(func() {
				f.top, f.wall, f.walls, f.err, f.step = top, wall, walls, "", st
				f.add(pts)
				if len(depth) > 0 && f.wantDepth.Load() {
					f.addDepth(depth)
				}
				if a.set.OrderBook && a.ob.Symbol == sym && a.ob.fetchFn == nil {
					a.ob.Book, a.ob.Loading, a.ob.Err = top, false, ""
				}
				a.microBook(sym, f)
			})
		})
		if ctx.Err() != nil {
			return
		}
		why := shorten(errText(err), 120)
		deliver(func() {
			f.err = why
			if a.ob.Symbol == sym && a.ob.fetchFn == nil {
				a.ob.Err = why
			}
		})
		if !sleep(ctx, pause) {
			return
		}
		pause = min(pause*2, 30*time.Second)
	}
}

// add lays the seconds sampled over those the feed has: the last one it
// has may be sampled again, as its second went on.
func (f *bookFeed) add(pts []obiPoint) {
	for _, p := range pts {
		index := f.obiBase + int64(len(f.obi))
		next := int64(0)
		if n := len(f.clock); n > 0 {
			run := f.clock[n-1]
			next = run.t + (index-run.index)*1000
			if p.t <= next-1000 {
				if p.t == next-1000 {
					f.obi[len(f.obi)-1] = p.v
				}
				continue
			}
		}
		if len(f.clock) == 0 || p.t != next {
			f.clock = append(f.clock, obiRun{index, p.t})
		}
		f.obi = append(f.obi, p.v)
	}
	if over := len(f.obi) - obiKeep; over > 0 {
		f.trimOBI(over)
	}
}

func (f *bookFeed) trimOBI(over int) {
	if over <= 0 {
		return
	}
	f.obi = f.obi[over:]
	f.obiBase += int64(over)
	for len(f.clock) > 1 && f.clock[1].index <= f.obiBase {
		f.clock = f.clock[1:]
	}
}

func (f *bookFeed) obiRange() obiRange {
	if len(f.obi) == 0 || len(f.clock) == 0 {
		return obiRange{}
	}
	first := f.clock[0].t + (f.obiBase-f.clock[0].index)*1000
	lastRun := f.clock[len(f.clock)-1]
	lastIdx := f.obiBase + int64(len(f.obi)) - 1
	last := lastRun.t + (lastIdx-lastRun.index)*1000
	return obiRange{feed: f, base: f.obiBase, first: first, last: last}
}

// bookKind is an order book kind: calc works its values out from the
// chart's market's book feed, nil while it has none.
type bookKind struct {
	depth bool // the heatmap's: the book's columns too
	calc  func(a *application, bars []market.Bar, f *bookFeed, p []float64, out [][]float64)
}

func (k bookKind) wants() liveWant { return liveWant{book: true, depth: k.depth} }

func (k bookKind) rev(a *application) int64 {
	if f := a.books[a.symbol]; f != nil {
		return f.rev
	}
	return 0
}

func (k bookKind) fill(a *application, bars []market.Bar, p []float64, out [][]float64) {
	if f := a.books[a.symbol]; f != nil {
		k.calc(a, bars, f, p, out)
	}
}

// status says the book is recorded only from when it began streaming:
// Binance keeps no history of it.
func (k bookKind) status(a *application) (string, bool) {
	if _, ok := a.booksOf(a.symbol); !ok {
		return lang.T("需要实时盘口：只支持币安现货和永续"), false
	}
	f := a.books[a.symbol]
	if f == nil || f.rev == 0 {
		return lang.T("接收盘口中…"), true
	}
	return lang.F("盘口记录自 %s，币安不提供历史盘口", time.UnixMilli(f.since).Format("15:04")), true
}

// calcOBI is each bar's imbalance: its last second's EMA.
func calcOBI(a *application, bars []market.Bar, f *bookFeed, _ []float64, out [][]float64) {
	iv := a.intervalMs()
	for i, b := range bars {
		end := b.T + iv - 1
		j := sort.Search(len(f.clock), func(i int) bool { return f.clock[i].t > end }) - 1
		if j < 0 {
			continue
		}
		run := f.clock[j]
		last := f.obiBase + int64(len(f.obi)) - 1
		if j+1 < len(f.clock) {
			last = f.clock[j+1].index - 1
		}
		idx := min(last, run.index+(end-run.t)/1000)
		if idx >= f.obiBase && run.t+(idx-run.index)*1000 >= b.T {
			out[0][i] = f.obi[idx-f.obiBase]
		}
	}
}

// drawBookWalls marks the walls of the chart's market's book at the right
// of the candles, at their prices: a bar as long as they are big, green
// bid, red asked.
func (a *application) drawBookWalls(p *ui.Painter, plot ui.Rect, y func(float64) float32, k palette) {
	f := a.books[a.symbol]
	if f == nil || len(f.walls) == 0 {
		return
	}
	most := 0.0
	for _, w := range f.walls {
		most = max(most, w.qty)
	}
	for _, w := range f.walls {
		yy := y(w.price)
		if yy < plot.Y || yy > plot.Y+plot.H {
			continue
		}
		l := 8 + 48*float32(w.qty/most)
		c := k.down
		if w.bid {
			c = k.up
		}
		p.Fill(ui.Rect{X: plot.X + plot.W - l, Y: yy - 1.5, W: l, H: 3}, c.Alpha(0.85), 1.5)
	}
}

// orderBookWalls is the panel's line naming the walls nearest the mid, a
// side each: how big a row a footprint row high must be to be one, and the
// chart marks them all at its right.
func (a *application) orderBookWalls(t *ui.Theme, k palette, f *bookFeed) {
	var spans []ui.Span
	for _, bid := range []bool{true, false} {
		i := slices.IndexFunc(f.walls, func(w bookWall) bool { return w.bid == bid })
		name, col := lang.T("卖墙"), k.downInk
		if bid {
			name, col = lang.T("买墙"), k.upInk
		}
		if len(spans) > 0 {
			spans = append(spans, span("   ", 11, t.TextMuted, 0))
		}
		spans = append(spans, span(name+" ", 11, t.TextMuted, 0))
		if i < 0 {
			spans = append(spans, span("—", 11, t.TextMuted, 0))
			continue
		}
		w := f.walls[i]
		spans = append(spans, span(a.commaPrice(a.ob.Symbol, w.price)+" ", 11, col, 600), span(formatOrderQty(w.qty), 11, t.Text, 0))
	}
	ui.Row().Key("ob-walls").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(24), mygostyle.NoShrink(true), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).
		Tooltip(lang.F("大单墙：挂单量至少 %s 的价位（中位数 4 倍且在前 10%%），主图右侧标出", formatOrderQty(f.wall))).
		Children(func() { fixedText(spans...) })
}
