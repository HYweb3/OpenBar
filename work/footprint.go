package main

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// tradeFeed is a feed that has a market's every trade, which the footprint
// chart is made of: Binance's spot pairs' and perpetuals'.
type tradeFeed interface {
	TradesBefore(ctx context.Context, symbol string, beforeID int64) ([]market.Trade, error)
	TradesFrom(ctx context.Context, symbol string, fromID int64) ([]market.Trade, error)
	StreamTrades(ctx context.Context, symbol string, fn func(market.Trade)) error
	// DayTrades has a past UTC day's trades, from Binance's daily archive:
	// market.ErrNoArchive for a day not yet published.
	DayTrades(ctx context.Context, symbol string, day int64, fn func(market.Trade)) error
}

const dayMs int64 = 86_400_000

const (
	fpBarSpacing = 12   // the narrowest bar a footprint is drawn in, in DIPs, as bars
	fpMinSpacing = 56   // the narrowest one it is drawn in as numbers
	fpMaxSpacing = 200  // how wide a footprint chart's bars may be zoomed
	fpRowPx      = 14   // the shortest row of a footprint in numbers
	fpBarRowPx   = 4    // and in bars
	fpImbalance  = 3    // a side this many times the diagonal one's is in imbalance
	fpPageSize   = 1000 // the trades a page has, as Binance answers
	fpPagesAhead = 4    // the pages asked for at once
)

// The requests' pace: Binance weighs aggTrades 4 for a spot pair, of 6000 a
// minute (this is 40% of it), and 20 for a perpetual, of 2400; Gate takes 200
// every 10 seconds (this is half). One pacer each, for every chart.
var (
	spotTradePace = &pacer{every: 100 * time.Millisecond}
	perpTradePace = &pacer{every: 600 * time.Millisecond}
	gateTradePace = &pacer{every: 100 * time.Millisecond}
	fpFlushEvery  = 250 * time.Millisecond // how often the stream's trades go to the chart
)

// tradePace is the pacer sym's trades are asked for on.
func tradePace(sym string) *pacer {
	switch {
	case strings.HasPrefix(sym, "GATE:"):
		return gateTradePace
	case market.IsPerp(sym):
		return perpTradePace
	}
	return spotTradePace
}

// fpRow is what traded at a price in a bar: sold into the bid, bought at
// the ask.
type fpRow struct{ Bid, Ask float64 }

// fpBar is a bar's trades by price, rows keyed by price/step floored, and
// in all, and its oldest trade. It is the bar's order flow too: how many
// trades, Σ price×qty and Σ price²×qty (for the VWAP), and the largest
// trade bought and sold, the zero Trade for none.
type fpBar struct {
	rows      map[int64]fpRow // unordered trades in the bar currently filling
	cells     []fpCell        // sealed rows, sorted by price
	Buy, Sell float64
	N         int
	PQ, P2Q   float64
	bigBuy    market.Trade
	bigSell   market.Trade
	first     market.Trade
}

type fpCell struct {
	key int64
	fpRow
}

// seal makes a single pointer-free allocation for a closed bar. Late trades
// update the sorted cells in place.
func (b *fpBar) seal() {
	if b.rows == nil {
		return
	}
	b.cells = make([]fpCell, 0, len(b.rows))
	for k, r := range b.rows {
		b.cells = append(b.cells, fpCell{k, r})
	}
	b.rows = nil
	slices.SortFunc(b.cells, func(a, b fpCell) int { return cmp.Compare(a.key, b.key) })
}

func (b *fpBar) cellAt(key int64) (int, bool) {
	return slices.BinarySearchFunc(b.cells, key, func(c fpCell, k int64) int { return cmp.Compare(c.key, k) })
}

// fpIsland is a stretch of bars all of whose trades came in at once, a
// past day's from its archive or those cached: the times [from, to), and
// its oldest trade, the zero Trade for none.
type fpIsland struct {
	from, to int64
	first    market.Trade
}

// footprint is a chart's trades by bar and price. It belongs to the main
// thread: the goroutines bringing trades hand them over with post.
type footprint struct {
	gen          int              // the cell's as it started: another market or interval starts another
	step         float64          // the price a row spans
	bars         map[int64]*fpBar // by open time
	filling      *fpBar
	scratch      []fpLevel
	labels       fpLabels
	retainedFrom int64 // closed bars before this day were evicted
	resume       func(market.Trade)
	rowBuffer    map[int64]fpRow
	// since is where the trades in begin: every one after it is in, but
	// those after hole while holes > 0, dropped streams' that are coming.
	since, hole    int64
	holes          int
	historyLimited bool
	short          bool // tradesNeed's
	// islands are the stretches whose bars came whole. since reaches over
	// one once it reaches into it; trades in one are counted already.
	islands []fpIsland
	newest  int64 // the newest trade's time
	// onStream is given the stream's trades, in the order they happen,
	// on the main thread with the chart's cell the one being worked on.
	onStream func([]market.Trade)
	rev      int64 // moves as trades come in, from tradeRevs
	// The stream's: the first trade's time, and the detectors its trades
	// go through, in the order they happen.
	streamedFrom int64
	micro        micro
	// The cache the complete bars are kept in, "" for none: bars ivMs long,
	// which divide a day. saved is the stretch last written, at savedAt.
	cache   string
	ivMs    int64
	saved   [2]int64
	savedAt time.Time
	// need is the open time the trades should reach back to, the oldest
	// bar's in sight; the backfill reads it, and wake tells it it moved.
	need atomic.Int64
	wake chan struct{}
	stop context.CancelFunc
}

func newFootprint(gen int, step float64) *footprint {
	return &footprint{gen: gen, step: step, bars: map[int64]*fpBar{}, since: math.MaxInt64, wake: make(chan struct{}, 1)}
}

// complete is whether every trade of the bar opening at t, ivMs long, is in.
func (fp *footprint) complete(t, ivMs int64) bool {
	return fp.since < t && (fp.holes == 0 || t+ivMs <= fp.hole)
}

// cover moves since back to t, the oldest trade in, and over the islands
// that reaches.
func (fp *footprint) cover(t int64) {
	fp.since, _ = reach(min(fp.since, t), fp.islands)
	if fp.retainedFrom != 0 {
		fp.since = max(fp.since, fp.retainedFrom-1)
	}
}

// Keep the requested history and the disk-cache window. When the chart later
// loads older candles the backfill resumes before the oldest retained trade.
func (fp *footprint) trim(first int64) {
	cutoff := min(first, fp.newest-fpCacheDays*dayMs)
	cutoff -= cutoff % dayMs
	if cutoff <= fp.retainedFrom || cutoff <= fp.since || fp.holes > 0 {
		return
	}
	for t := range fp.bars {
		if t < cutoff {
			delete(fp.bars, t)
		}
	}
	fp.islands = slices.DeleteFunc(fp.islands, func(s fpIsland) bool { return s.to <= cutoff })
	for i := range fp.islands {
		if fp.islands[i].from < cutoff {
			fp.islands[i].from = cutoff
			fp.islands[i].first = market.Trade{}
		}
	}
	fp.since, fp.retainedFrom = cutoff-1, cutoff
}

func (fp *footprint) resumeBefore(t int64) {
	if fp.retainedFrom == 0 || t >= fp.retainedFrom {
		return
	}
	var first market.Trade
	for _, b := range fp.bars {
		if b.first.ID != 0 && (first.ID == 0 || b.first.ID < first.ID) {
			first = b.first
		}
	}
	if first.ID != 0 {
		fp.retainedFrom = 0
		fp.resume(first)
	}
}

// reach is since carried over the islands it reaches into, as they join on
// to the trades in, and the oldest trade of those it went over.
func reach(since int64, islands []fpIsland) (int64, market.Trade) {
	var first market.Trade
	for moved := true; moved; {
		moved = false
		for _, s := range islands {
			if since < s.to && s.from-1 < since {
				since, moved = s.from-1, true
				if s.first.ID != 0 && (first.ID == 0 || s.first.ID < first.ID) {
					first = s.first
				}
			}
		}
	}
	return since, first
}

// merge lays an island's bars over the footprint's, the trades counted in
// them so far dropped.
func (fp *footprint) merge(s fpIsland, bars map[int64]*fpBar) {
	if fp.retainedFrom != 0 && s.to <= fp.retainedFrom {
		return
	}
	for t := range fp.bars {
		if s.from <= t && t < s.to {
			delete(fp.bars, t)
		}
	}
	for t, b := range bars {
		if fp.retainedFrom == 0 || t >= fp.retainedFrom {
			fp.bars[t] = b
		}
	}
	if fp.retainedFrom != 0 && s.from < fp.retainedFrom {
		s.from = fp.retainedFrom
		s.first = market.Trade{}
	}
	fp.islands = append(fp.islands, s)
	fp.cover(fp.since)
}

func (fp *footprint) openHole(t int64) {
	if fp.holes == 0 {
		fp.hole = t
	}
	fp.holes++
}

func (fp *footprint) closeHole() { fp.holes-- }

// add counts trades into the bars they fall in, but for those an island has.
func (fp *footprint) add(trades []market.Trade, bars []market.Bar, ivMs int64) {
next:
	for _, t := range trades {
		for _, s := range fp.islands {
			if s.from <= t.T && t.T < s.to {
				continue next
			}
		}
		fp.count(t, barOpen(bars, ivMs, t.T))
		fp.newest = max(fp.newest, t.T)
	}
}

// count counts a trade into the bar opening at open.
func (fp *footprint) count(t market.Trade, open int64) {
	if fp.retainedFrom != 0 && open < fp.retainedFrom {
		return
	}
	b := fp.bars[open]
	if fp.filling != nil && fp.filling != b {
		fp.filling.seal()
		fp.filling = nil
	}
	if b == nil {
		if fp.rowBuffer == nil {
			fp.rowBuffer = make(map[int64]fpRow)
		} else {
			clear(fp.rowBuffer)
		}
		b = &fpBar{rows: fp.rowBuffer}
		fp.filling = b
		fp.bars[open] = b
	}
	key := int64(math.Floor(t.Price/fp.step + 1e-9))
	var r fpRow
	idx := 0
	if b.rows != nil {
		r = b.rows[key]
	} else {
		var found bool
		idx, found = b.cellAt(key)
		if !found {
			b.cells = slices.Insert(b.cells, idx, fpCell{key: key})
		}
		r = b.cells[idx].fpRow
	}
	if t.Buy {
		r.Ask += t.Qty
		b.Buy += t.Qty
		if t.Qty > b.bigBuy.Qty {
			b.bigBuy = t
		}
	} else {
		r.Bid += t.Qty
		b.Sell += t.Qty
		if t.Qty > b.bigSell.Qty {
			b.bigSell = t
		}
	}
	if b.rows != nil {
		b.rows[key] = r
	} else {
		b.cells[idx].fpRow = r
	}
	b.N++
	b.PQ += t.Price * t.Qty
	b.P2Q += t.Price * t.Price * t.Qty
	if b.first.ID == 0 || t.ID < b.first.ID {
		b.first = t
	}
}

// barOpen is the open time of the bar t falls in: one of bars, or of those
// ivMs apart before or after them.
func barOpen(bars []market.Bar, ivMs, t int64) int64 {
	i := sort.Search(len(bars), func(i int) bool { return bars[i].T > t }) - 1
	switch {
	case i < 0:
		first := bars[0].T
		return first - (first-t+ivMs-1)/ivMs*ivMs
	case i == len(bars)-1 && t >= bars[i].T+ivMs:
		return bars[i].T + (t-bars[i].T)/ivMs*ivMs
	}
	return bars[i].T
}

// fpLevel is a row of a bar as drawn: mult rows merged, from price
// key×step×mult.
type fpLevel struct {
	key int64
	fpRow
	buyHot  bool // bought at least fpImbalance times what sold a row below
	sellHot bool // sold at least fpImbalance times what bought a row above
}

// levels are the bar's rows, mult merged into each, lowest first, and the
// one that traded most.
func (b *fpBar) levels(mult int64) ([]fpLevel, int) { return b.levelsInto(mult, nil) }

func (b *fpBar) levelsInto(mult int64, out []fpLevel) ([]fpLevel, int) {
	b.seal()
	out = out[:0]
	for _, c := range b.cells {
		k := c.key / mult
		n := len(out)
		if n == 0 || out[n-1].key != k {
			out = append(out, fpLevel{key: k, fpRow: c.fpRow})
			continue
		}
		out[n-1].Bid += c.Bid
		out[n-1].Ask += c.Ask
	}
	poc := 0
	for i := range out {
		l := &out[i]
		if i > 0 && out[i-1].key == l.key-1 {
			below := out[i-1].Bid
			l.buyHot = below > 0 && l.Ask >= fpImbalance*below
		}
		if i+1 < len(out) && out[i+1].key == l.key+1 {
			above := out[i+1].Ask
			l.sellHot = above > 0 && l.Bid >= fpImbalance*above
		}
		if l.Bid+l.Ask > out[poc].Bid+out[poc].Ask {
			poc = i
		}
	}
	return out, poc
}

// rowStep is the price a footprint's row spans: the market's tick times 1,
// 2 or 5 × 10ⁿ, the least at least a ten-thousandth of price. BTC at
// 90,000 has rows of 10, ETH at 3,000 of 0.5.
func rowStep(tick, price float64) float64 {
	least := price * 1e-4
	if least <= 0 {
		return max(tick, 1)
	}
	if tick <= 0 {
		tick = math.Pow(10, math.Floor(math.Log10(least)))
	}
	for e := 1.0; ; e *= 10 {
		for _, m := range []float64{1, 2, 5} {
			if s := tick * m * e; s >= least*(1-1e-9) {
				return s
			}
		}
	}
}

// widest is how wide a bar may be zoomed: wider in a footprint chart, for
// its numbers.
func (a *application) widest() float32 {
	if a.set.Chart.Type == "footprint" {
		return fpMaxSpacing
	}
	return maxSpacing
}

// syncFootprint starts the chart's trades coming once it shows a footprint
// or an order flow kind of a market that has them, and stops them once it
// does not; each frame it tells the backfill how far back they need to go.
func (a *application) syncFootprint() {
	var tf tradeFeed
	want := (a.set.Chart.Type == "footprint" || a.flowNeed() != math.MaxInt64) && len(a.live()) > 0
	if want {
		tf, want = a.tradesOf(a.symbol)
	}
	if a.fp != nil && (!want || a.fp.gen != a.gen) {
		a.saveFootprint(a.fp)
		a.fp.stop()
		a.fp = nil
	}
	if !want {
		return
	}
	if a.fp == nil {
		a.startFootprint(tf)
	}
	fp := a.fp
	need, short := a.tradesNeed()
	fp.short = short
	first := need
	// Cumulative indicators also read the complete candles left of the viewport.
	if a.flowNeed() != math.MaxInt64 {
		first = min(first, a.live()[0].T)
	}
	fp.trim(first)
	fp.resumeBefore(first)
	if need != fp.need.Load() {
		fp.need.Store(need)
		select {
		case fp.wake <- struct{}{}:
		default:
		}
	}
	// Cached once the backfill has caught up, then a minute at most apart
	// as bars close, as long as the footprint is shown.
	if fp.complete(fp.need.Load(), a.intervalMs()) && time.Since(fp.savedAt) >= time.Minute {
		a.saveFootprint(fp)
	}
}

// fpNeed is the open time of the oldest bar a footprint is drawn for: the
// leftmost in sight, or, too narrow for one, the newest.
func (a *application) fpNeed() int64 {
	bars := a.live()
	n := len(bars)
	from := n - 1
	if a.plotW > 0 && a.view.spacing >= fpBarSpacing && !a.replay.active {
		v := a.view
		a.clampView(&v, a.plotW, n)
		from, _ = v.span(a.plotW, n)
	}
	return bars[min(from, n-1)].T
}

// fpDeliver hands trades to the main thread, to add to the footprint, and
// then what they settle.
type fpDeliver func(trades []market.Trade, then func(fp *footprint))

func (a *application) startFootprint(tf tradeFeed) {
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithCancel(parent)
	live := a.live()
	fp := newFootprint(a.gen, rowStep(a.tick(a.symbol), live[len(live)-1].C))
	fp.stop = stop
	fp.onStream = func(trades []market.Trade) {
		a.microTrades(fp, trades)
		if a.sp != nil {
			a.sp.add(trades, market.IsPerp(a.symbol))
		}
	}
	need, short := a.tradesNeed()
	fp.need.Store(need)
	fp.short = short
	a.fp = fp
	c, sym := a.cell, a.symbol
	pace := tradePace(sym)
	delivery := func(source context.Context) fpDeliver {
		return func(trades []market.Trade, then func(*footprint)) {
			a.postStream(sym, c, func() {
				if c.fp != fp || source.Err() != nil {
					return
				}
				a.on(c, func() {
					fp.add(trades, a.live(), a.intervalMs())
					if then != nil {
						then(fp)
					}
					fp.rev = tradeRevs.Add(1)
				})
			})
		}
	}
	ivMs := a.intervalMs()
	// A day's archive is summed into bars that open at multiples of their
	// length, and cached ones are kept by them: Binance's within a day, as
	// the bars shown are.
	dayIv := ivMs > 0 && dayMs%ivMs == 0 && live[0].T%ivMs == 0
	if dayIv {
		fp.cache, fp.ivMs = a.footprintCache(sym, ivMs, fp.step), ivMs
	}
	var cancelFill context.CancelFunc
	startFill := func(anchor <-chan market.Trade, file string) {
		if cancelFill != nil {
			cancelFill()
		}
		var fc context.Context
		fc, cancelFill = context.WithCancel(ctx)
		fill := &fpFill{tf: tf, sym: sym, pace: pace, step: fp.step, need: &fp.need, wake: fp.wake, deliver: delivery(fc), dayIv: dayIv, ivMs: ivMs, cache: file}
		a.spawn(func() { fill.run(fc, anchor) })
	}
	fp.resume = func(low market.Trade) { anchor := make(chan market.Trade, 1); anchor <- low; startFill(anchor, "") }
	anchor := make(chan market.Trade, 1)
	a.spawn(func() { streamTrades(ctx, tf, sym, pace, anchor, delivery(ctx)) })
	startFill(anchor, fp.cache)
}

// streamTrades hands the market's trades over as they happen, in batches,
// reconnecting with a growing pause. The first trade is the anchor the
// backfill pages back from. A dropped connection leaves a hole from its
// last trade, which the trades missed meanwhile fill, asked for up to the
// next connection's first.
func streamTrades(ctx context.Context, tf tradeFeed, sym string, pace *pacer, anchor chan<- market.Trade, deliver fpDeliver) {
	var mu sync.Mutex
	var batch []market.Trade
	go func() {
		tick := time.NewTicker(fpFlushEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			mu.Lock()
			b := batch
			batch = nil
			mu.Unlock()
			if len(b) > 0 {
				deliver(b, func(fp *footprint) { fp.streamed(b) })
			}
		}
	}()
	var last market.Trade
	dropped := false // a connection that had trades dropped, and the next has had none
	pause := time.Second
	for {
		first := true
		tf.StreamTrades(ctx, sym, func(t market.Trade) {
			if first {
				first, pause = false, time.Second
				switch {
				case last.ID == 0:
					anchor <- t
					deliver(nil, func(fp *footprint) { fp.cover(t.T) })
				case dropped && t.ID > last.ID+1:
					if source, ok := tf.(tradeRangeFeed); ok {
						go fillHoleByTime(ctx, source, sym, last, t, pace, deliver)
					} else {
						go fillTrades(ctx, tf, sym, last.ID+1, t.ID, pace, deliver)
					}
				case dropped:
					deliver(nil, (*footprint).closeHole)
				}
				dropped = false
			}
			if t.ID <= last.ID {
				return
			}
			last = t
			mu.Lock()
			batch = append(batch, t)
			mu.Unlock()
		})
		if ctx.Err() != nil {
			return
		}
		if !first {
			dropped = true
			at := last.T
			deliver(nil, func(fp *footprint) { fp.openHole(at) })
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
	}
}

// streamed hands the stream's trades, in order, to what follows them.
func (fp *footprint) streamed(trades []market.Trade) {
	if fp.streamedFrom == 0 {
		fp.streamedFrom = trades[0].T
	}
	if fp.onStream != nil {
		fp.onStream(trades)
	}
}

// fpFill brings in a footprint's trades from before the stream's first,
// newest first, so the bars nearest now fill in first, until they reach
// back past need, then waits for it to move further back. The stream's
// first day is paged back from Binance's API; the days before come from
// their archives a day at a time, the next one's downloaded while this
// one's is read, and a day not archived yet is paged back too.
type fpFill struct {
	tf      tradeFeed
	sym     string
	pace    *pacer
	step    float64
	ivMs    int64
	dayIv   bool   // the bars divide a day and open at its divisions: archives are summed into them
	cache   string // the file the bars are cached in, "" for none
	need    *atomic.Int64
	wake    <-chan struct{}
	deliver fpDeliver
}

// fpDay is a day's archive being read: done once isl or err is in.
type fpDay struct {
	done chan struct{}
	isl  fpIsland
	err  error
}

func (f *fpFill) run(ctx context.Context, anchor <-chan market.Trade) {
	var low market.Trade // the oldest trade paged in, which the next page ends before
	select {
	case low = <-anchor:
	case <-ctx.Done():
		return
	}
	since := low.T // as the footprint's: every trade after it is in
	today := low.T - low.T%dayMs
	var islands []fpIsland
	if s, bars, ok := readFootprintCache(f.cache, f.ivMs, f.step); ok {
		islands = append(islands, s)
		f.deliver(nil, func(fp *footprint) { fp.merge(s, bars) })
	}
	days := map[int64]*fpDay{}
	fetch := func(day int64) *fpDay {
		d := days[day]
		if d == nil {
			d = &fpDay{done: make(chan struct{})}
			days[day] = d
			go func() { d.isl, d.err = f.day(ctx, day); close(d.done) }()
		}
		return d
	}
	// prefetch starts reading the archive of a day to come, unless what is
	// needed of it is in already.
	prefetch := func(day int64) {
		need := max(day, f.need.Load())
		if !slices.ContainsFunc(islands, func(s fpIsland) bool { return s.from <= need && day+dayMs <= s.to }) {
			fetch(day)
		}
	}
	// The pages are asked for fpPagesAhead at a time, on pace: one waits
	// longer for its answer than the pace spaces them. Aggregate trade ids
	// run on one by one, so the pages ahead end where the one before begins.
	pages := map[int64]*fpPage{}
	page := func(before int64) *fpPage {
		p := pages[before]
		if p == nil {
			p = &fpPage{done: make(chan struct{})}
			pages[before] = p
			go func() {
				defer close(p.done)
				if p.err = f.pace.wait(ctx); p.err == nil {
					p.trades, p.err = f.tf.TradesBefore(ctx, f.sym, before)
				}
			}()
		}
		return p
	}
	retry, dayRetry := time.Second, time.Second
	for {
		var first market.Trade
		if since, first = reach(since, islands); first.ID != 0 && first.ID < low.ID {
			low = first
		}
		need := f.need.Load()
		if since < need {
			select {
			case <-f.wake:
			case <-ctx.Done():
				return
			}
			continue
		}
		if day := since - since%dayMs; f.dayIv && day < today {
			if day > need {
				prefetch(day - dayMs)
			}
			d := fetch(day)
			select {
			case <-d.done:
			case <-ctx.Done():
				return
			}
			if d.err == nil {
				islands = append(islands, d.isl)
				dayRetry = time.Second
				continue
			}
			if !errors.Is(d.err, market.ErrNoArchive) {
				delete(days, day)
				if !backoff(ctx, d.err, &dayRetry, &pacer{}) {
					return
				}
				continue
			}
			// Not archived yet: paged back as the stream's first day.
		} else if f.dayIv && need < today {
			prefetch(today - dayMs)
		}
		for k := int64(1); k < fpPagesAhead && low.ID-k*fpPageSize > 0; k++ {
			page(low.ID - k*fpPageSize)
		}
		p := page(low.ID)
		select {
		case <-p.done:
		case <-ctx.Done():
			return
		}
		delete(pages, low.ID)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(p.err, market.ErrTradeHistoryUnavailable) {
			if source, ok := f.tf.(tradeRangeFeed); ok {
				f.fillByTime(ctx, source, low, islands)
			}
			return
		}
		if p.err != nil {
			if !backoff(ctx, p.err, &retry, f.pace) {
				return
			}
			continue
		}
		retry = time.Second
		if len(p.trades) == 0 { // back to the market's first trade
			f.deliver(nil, func(fp *footprint) { fp.cover(math.MinInt64) })
			return
		}
		low = p.trades[0]
		for before := range pages {
			if before > low.ID {
				delete(pages, before)
			}
		}
		at := low.T
		since = min(since, at)
		f.deliver(p.trades, func(fp *footprint) { fp.cover(at) })
	}
}

// tradeRangeFeed is a feed whose ids reach recent trades only, Gate's, and
// that has the earlier ones by time.
type tradeRangeFeed interface {
	// TradesByTime has the newest page of the trades in [from, to), oldest
	// first, the newest skip of them passed over, and whether it was full.
	TradesByTime(ctx context.Context, symbol string, from, to int64, skip int) ([]market.Trade, bool, error)
}

// fillByTime goes on from run where the ids end: 15 minutes at a time, back
// from low, the oldest trade in.
func (f *fpFill) fillByTime(ctx context.Context, source tradeRangeFeed, low market.Trade, islands []fpIsland) {
	end := low.T + 1
	for {
		since, _ := reach(end-1, islands)
		end = since + 1
		need := f.need.Load()
		if end <= need {
			select {
			case <-ctx.Done():
				return
			case <-f.wake:
				continue
			}
		}
		from := max(need, end-15*time.Minute.Milliseconds())
		var err error
		low, err = tradesByTime(ctx, source, f.sym, from, end, low, f.pace, func(rows []market.Trade) { f.deliver(rows, nil) })
		if errors.Is(err, market.ErrTradeHistoryUnavailable) {
			f.deliver(nil, func(fp *footprint) { fp.historyLimited = true })
		}
		if err != nil {
			return
		}
		end = from
		f.deliver(nil, func(fp *footprint) { fp.cover(from - 1) })
	}
}

// fillHoleByTime is fillTrades by time: the trades between last and next.
func fillHoleByTime(ctx context.Context, source tradeRangeFeed, sym string, last, next market.Trade, pace *pacer, deliver fpDeliver) {
	_, err := tradesByTime(ctx, source, sym, last.T, next.T+1, next, pace, func(rows []market.Trade) {
		deliver(slices.DeleteFunc(rows, func(t market.Trade) bool { return t.ID <= last.ID }), nil)
	})
	switch {
	case errors.Is(err, market.ErrTradeHistoryUnavailable):
		deliver(nil, func(fp *footprint) { fp.historyLimited = true })
	case err == nil:
		deliver(nil, (*footprint).closeHole)
	}
}

// tradesByTime hands each the trades in [from, to) older than low, newest
// page first, and returns the oldest of them. A page ends at the oldest trade
// before it, so trades still coming in move none; a page all of that trade's
// moment is passed over.
func tradesByTime(ctx context.Context, source tradeRangeFeed, sym string, from, to int64, low market.Trade, pace *pacer, each func([]market.Trade)) (market.Trade, error) {
	retry, skip := time.Second, 0
	for {
		if err := pace.wait(ctx); err != nil {
			return low, err
		}
		rows, more, err := source.TradesByTime(ctx, sym, from, min(to, low.T+1), skip)
		if errors.Is(err, market.ErrTradeHistoryUnavailable) {
			return low, err
		}
		if err != nil {
			if !backoff(ctx, err, &retry, pace) {
				return low, ctx.Err()
			}
			continue
		}
		retry = time.Second
		skip += fpPageSize
		if rows = slices.DeleteFunc(rows, func(t market.Trade) bool { return t.ID >= low.ID }); len(rows) > 0 {
			low, skip = rows[0], 0
			each(rows)
		}
		if !more {
			return low, nil
		}
	}
}

// fpPage is a page of trades being asked for: done once trades or err is in.
type fpPage struct {
	done   chan struct{}
	trades []market.Trade
	err    error
}

// day sums the archive of the day opening at day into its bars, off the
// main thread, and hands them to the footprint whole, as an island.
func (f *fpFill) day(ctx context.Context, day int64) (fpIsland, error) {
	sum := newFootprint(0, f.step)
	s := fpIsland{from: day, to: day + dayMs}
	err := f.tf.DayTrades(ctx, f.sym, day, func(t market.Trade) {
		if t.T < s.from || t.T >= s.to {
			return
		}
		if s.first.ID == 0 || t.ID < s.first.ID {
			s.first = t
		}
		sum.count(t, t.T-t.T%f.ivMs)
	})
	if err != nil {
		return fpIsland{}, err
	}
	if sum.filling != nil {
		sum.filling.seal()
	}
	f.deliver(nil, func(fp *footprint) { fp.merge(s, sum.bars) })
	return s, nil
}

// fillTrades asks for the trades from from to until-1, which a dropped
// stream missed, and closes its hole.
func fillTrades(ctx context.Context, tf tradeFeed, sym string, from, until int64, pace *pacer, deliver fpDeliver) {
	retry := time.Second
	for {
		if pace.wait(ctx) != nil {
			return
		}
		page, err := tf.TradesFrom(ctx, sym, from)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !backoff(ctx, err, &retry, pace) {
				return
			}
			continue
		}
		retry = time.Second
		n := 0
		for n < len(page) && page[n].ID < until {
			n++
		}
		page = page[:n]
		if n == 0 || page[n-1].ID >= until-1 {
			deliver(page, (*footprint).closeHole)
			return
		}
		from = page[n-1].ID + 1
		deliver(page, nil)
	}
}

// backoff waits after a failed request: retry, which doubles up to 30s, or,
// when the exchange throttles, as long as it asks and a minute at least, for
// which every chart's requests on pace hold too. False once ctx ends.
func backoff(ctx context.Context, err error, retry *time.Duration, pace *pacer) bool {
	d := *retry
	*retry = min(*retry*2, 30*time.Second)
	if se := (*market.StatusError)(nil); errors.As(err, &se) && se.Throttled() {
		d = max(se.RetryAfter, time.Minute)
		pace.hold(d)
	}
	return sleep(ctx, d)
}

// sleep waits d, or reports false once ctx ends first.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// pacer spaces requests every apart, whoever makes them.
type pacer struct {
	mu    sync.Mutex
	next  time.Time
	every time.Duration
}

func (p *pacer) wait(ctx context.Context) error {
	p.mu.Lock()
	at := p.next
	if at.Before(time.Now()) {
		at = time.Now()
	}
	p.next = at.Add(p.every)
	p.mu.Unlock()
	if !sleep(ctx, time.Until(at)) {
		return ctx.Err()
	}
	return nil
}

// hold puts off every request for d.
func (p *pacer) hold(d time.Duration) {
	p.mu.Lock()
	if at := time.Now().Add(d); at.After(p.next) {
		p.next = at
	}
	p.mu.Unlock()
}

// fpHint is what the legend says of a footprint chart not showing one:
// why, or that its trades are coming.
func (a *application) fpHint() string {
	if _, ok := a.tradesOf(a.symbol); !ok {
		return lang.T("当前品种不支持足迹图")
	}
	if a.view.spacing < fpBarSpacing {
		return lang.T("放大后显示足迹")
	}
	if fp := a.fp; fp == nil || !fp.complete(fp.need.Load(), a.intervalMs()) {
		if fp != nil && fp.historyLimited {
			return lang.T("更早的逐笔成交不可用")
		}
		return lang.T("足迹图载入成交中…")
	}
	return a.fp.shortHint()
}

// fpQty is a quantity in four characters or so: 1.2K, 57, 3.25, .25.
func fpQty(v float64) string {
	f := func(v float64, d int) string { return strconv.FormatFloat(v, 'f', d, 64) }
	switch {
	case v >= 1e8:
		return f(v/1e6, 0) + "M"
	case v >= 1e6:
		return f(v/1e6, 1) + "M"
	case v >= 1e5:
		return f(v/1e3, 0) + "K"
	case v >= 1e3:
		return f(v/1e3, 1) + "K"
	case v >= 100:
		return f(v, 0)
	case v >= 10:
		return f(v, 1)
	case v >= 1:
		return f(v, 2)
	case v == 0:
		return "0"
	case v < 0.005:
		return "<.01"
	}
	return strings.TrimPrefix(f(v, 2), "0")
}

type fpLabelKey struct {
	qty    float64
	size   float32
	weight int
	signed bool
}
type fpLabel struct {
	draw  func(*ui.Painter, float32, float32, mygostyle.Color, align)
	frame uint64
}
type fpLabels struct {
	font    string
	scale   float32
	frame   uint64
	widths  [4]float32
	entries map[fpLabelKey]fpLabel
}

func (l *fpLabels) begin(p *ui.Painter) {
	if l.entries == nil || l.font != p.Theme().Font || l.scale != p.Scale() {
		*l = fpLabels{font: p.Theme().Font, scale: p.Scale(), entries: make(map[fpLabelKey]fpLabel)}
		for i := range l.widths {
			l.widths[i], _ = paintTextSize(p, 0, span("888K", float32(8+i), mygostyle.Color{}, 600))
		}
	}
	for k, v := range l.entries {
		if v.frame != l.frame {
			delete(l.entries, k)
		}
	}
	l.frame++
}

func (l *fpLabels) paint(p *ui.Painter, qty float64, size float32, weight int, signed bool, ink mygostyle.Color, x, y float32, side align) {
	key := fpLabelKey{qty, size, weight, signed}
	entry := l.entries[key]
	if entry.draw == nil {
		text := fpQty(math.Abs(qty))
		if signed {
			if qty < 0 {
				text = "-" + text
			} else {
				text = "+" + text
			}
		}
		sp := span(text, size, ink, weight)
		w, h := paintTextSize(p, 0, sp)
		layout := ui.ShapeRichText([]ui.Span{sp}, mygostyle.Of(mygostyle.Font(p.Theme().Font), mygostyle.FontSize(size)), 0)
		entry.draw = func(p *ui.Painter, x, y float32, ink mygostyle.Color, side align) {
			if side == alignEnd {
				x -= w
			} else if side == alignCenter {
				x -= w / 2
			}
			p.TextColored(layout, x, y-h/2, mygostyle.Palette.Text, func(int) (mygostyle.Color, bool) { return ink, true })
		}
	}
	entry.frame = l.frame
	l.entries[key] = entry
	entry.draw(p, x, y, ink, side)
}

// drawFootprint draws each bar in sight whose trades are all in as its
// footprint, by price, with a thin candle on its left; bars whose trades
// are still coming, or narrower than fpBarSpacing, are candles. Bars
// fpMinSpacing wide show what sold into the bid left of what bought at the
// ask, on the row's delta: the row that traded most boxed, a side
// outweighing the diagonal one fpImbalance times in bold, the bar's delta
// under it. Narrower ones draw the two as bars instead of numbers, sold red
// leftward and bought green rightward, as long as the bar's most on a side
// makes half the bar, the row that traded most boxed.
func (a *application) drawFootprint(p *ui.Painter, plot ui.Rect, k palette, bars []market.Bar, v view, from, to int, y func(float64) float32, px float32, snap func(float32) float32, candles func(from, to int)) {
	fp := a.fp
	if fp == nil || v.spacing < fpBarSpacing {
		candles(from, to)
		return
	}
	n, ivMs := len(bars), a.intervalMs()
	colW := snap(v.spacing - 6)
	size := float32(11) // the largest the widest number fits in half a bar at
	numbers := v.spacing >= fpMinSpacing
	if numbers {
		fp.labels.begin(p)
		for ; size >= 8; size-- {
			if fp.labels.widths[int(size)-8] <= (colW-4)/2-3 {
				break
			}
		}
		numbers = size >= 8
	}
	rowPx := float64(fpRowPx)
	if !numbers {
		colW, rowPx = snap(v.spacing*0.8), fpBarRowPx
	}
	ref := bars[to].C
	unit := math.Abs(float64(y(ref) - y(ref+fp.step)))
	// As many rows merged, 1, 2 or 5 × 10ⁿ, as make one rowPx high.
	mult, base := int64(1), int64(1)
	for unit*float64(mult) < rowPx && base < 1e12 {
		switch mult / base {
		case 1:
			mult = 2 * base
		case 2:
			mult = 5 * base
		default:
			base *= 10
			mult = base
		}
	}
	rowP := fp.step * float64(mult)
	st := &a.set.Chart
	ki := k.withInk(st, st.Background.or(k.bg))
	for i := from; i <= to; i++ {
		b := bars[i]
		fb := fp.bars[b.T]
		if fb == nil || !fp.complete(b.T, ivMs) || a.replayForming(b.T) {
			candles(i, i)
			continue
		}
		levels, poc := fb.levelsInto(mult, fp.scratch)
		fp.scratch = levels
		xc := plot.X + v.x(i, plot.W, n)
		left := snap(xc - colW/2)
		cells := ui.Rect{X: left + 4, W: colW - 4}
		xm := cells.X + cells.W/2
		body := k.bodyDown
		if b.C >= b.O {
			body = k.bodyUp
		}
		wx := left + 1
		p.Line(wx, snap(y(b.H)), wx, snap(y(b.L)), px, body)
		ot, ob := snap(y(max(b.O, b.C))), snap(y(min(b.O, b.C)))
		p.Fill(ui.Rect{X: left, Y: ot, W: 2 + px, H: max(ob-ot, px)}, body, 0)
		if !numbers {
			most := 0.0
			for _, l := range levels {
				most = max(most, l.Bid, l.Ask)
			}
			for j, l := range levels {
				top, bot := snap(y(float64(l.key+1)*rowP)), snap(y(float64(l.key)*rowP))
				h := max(bot-top-px, px)
				if most > 0 {
					sold, bought := snap(cells.W/2*float32(l.Bid/most)), snap(cells.W/2*float32(l.Ask/most))
					p.Fill(ui.Rect{X: xm - sold, Y: top, W: sold, H: h}, k.down.Alpha(0.85), 0)
					p.Fill(ui.Rect{X: xm, Y: top, W: bought, H: h}, k.up.Alpha(0.85), 0)
				}
				if j == poc {
					outline(p, ui.Rect{X: cells.X, Y: top, W: cells.W, H: h}, px, k.amber)
				}
			}
			continue
		}
		most := 0.0
		for _, l := range levels {
			most = max(most, math.Abs(l.Ask-l.Bid))
		}
		for j, l := range levels {
			top, bot := snap(y(float64(l.key+1)*rowP)), snap(y(float64(l.key)*rowP))
			r := ui.Rect{X: cells.X, Y: top, W: cells.W, H: max(bot-top-px, px)}
			if d := l.Ask - l.Bid; most > 0 && d != 0 {
				tint := k.down
				if d > 0 {
					tint = k.up
				}
				p.Fill(r, tint.Alpha(float32(0.08+0.32*math.Abs(d)/most)), 0)
			}
			if j == poc {
				outline(p, r, px, k.amber)
			}
			cy := top + (bot-top)/2
			sell, buy := k.text, k.text
			sellWeight, buyWeight := 0, 0
			if l.sellHot {
				sell, sellWeight = ki.down, 700
			}
			if l.buyHot {
				buy, buyWeight = ki.up, 700
			}
			fp.labels.paint(p, l.Bid, size, sellWeight, false, sell, xm-3, cy, alignEnd)
			fp.labels.paint(p, l.Ask, size, buyWeight, false, buy, xm+3, cy, alignStart)
		}
		if len(levels) > 0 {
			d := fb.Buy - fb.Sell
			low := snap(y(float64(levels[0].key) * rowP))
			fp.labels.paint(p, d, size, 600, true, ki.move(d), xm, low+size, alignCenter)
		}
	}
}
