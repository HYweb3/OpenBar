package main

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/market"
)

// A cell is one chart of the layout: a market in bars of an interval, how
// it is scrolled and scaled, the drawing being drawn on it and its
// indicators. The application embeds the cell being built, drawn or
// handled, so that the chart's code reads a.bars and a.view whichever cell
// it is; between frames that is the active one, which the toolbar, the
// watchlist and the keys act on.
type cell struct {
	chartEl                      ui.Element
	hoveredBar                   *ui.Signal[int]
	dataRevision, legendRevision *ui.Signal[uint64]
	legendRow                    string   // the legend row under the pointer, by its key
	tracking                     bool     // the crosshair is up for a finger to move
	tapped                       int64    // the drawing under a finger, selected if it lifts there
	legendPointer                ui.Point // where in the window it was last there
	// The chart. gen counts the symbol and interval switches: an answer for
	// an earlier one arrives with an older gen and is dropped.
	symbol, interval string
	schedKey         scheduleKey
	schedCache       market.Schedule
	bars             []market.Bar
	feedPage         *feedPage // shared live history; replay cuts and older pages are private
	view             view
	awayZoom         float32 // the chart's own zoom while on 分时: see ownZoom
	glide            glide   // the mouse wheel's zoom or pan easing in
	plotW, plotH     float32 // the candles' pane
	boxH             float32 // the whole chart, the time axis too
	dpi              float32 // the device pixels a DIP is, as the last frame drew it
	bounds           ui.Rect // the chart in the window, as the last frame had it
	gen              int
	barRev           uint64 // grows on every bars change, including middle-bar corrections
	barDirtyFrom     int    // earliest raw bar changed in this revision, -1 when clean
	ctx              context.Context
	stop             context.CancelFunc
	share            *sharedFeed // the feed bringing its bars
	loading          bool        // the first page is on its way
	older            bool        // a page further back is on its way
	atStart          bool        // the market's first bar is loaded
	olderFailed      time.Time
	olderFails       int // how many pages in a row did not come
	err              string
	stream           int
	drag             int // dragNone, dragChart…
	dragX, dragY     float32
	dragPane         int64  // the indicator whose pane, or its price axis, is dragged
	sep              int    // the pane whose top line is dragged
	scale            prices // the price axis as set: automatic unless scaled by hand
	shown            prices // the prices the last frame showed
	axis             axis   // how the last frame laid them out
	scaleMode        string // the scale the prices were set by hand on
	homeShown        float32
	funding          market.Funding // the perpetual on the chart's, once in
	fundingOf        string         // whose funding is in funding

	pineHistoryFrom    int64
	pineHistoryPages   int
	pineHistoryStopped bool

	// The drawing being drawn and the point it is at, the one selected and
	// the point of it being dragged.
	creating       *drawing
	stage          int
	sel            int64
	handle         int   // the grip being dragged, -1 for the whole drawing
	justDrawn      int64 // the drawing the last click finished, till the next press
	pressX, pressY float32
	dragged        bool
	orig           []point
	editText       bool
	textPick       choice[string]
	textBox        map[int64]ui.Rect // texts as the last frame drew them
	barFor         int64             // the drawing the bar showed last frame
	pricePick      choice[float64]
	accountPick    choice[float64]
	riskPick       choice[float64]
	undo, redo     [][]drawing // the market's drawings before each change, and after each undo
	lastEdit       string      // the key of the last remembered change
	dragBefore     []drawing   // the drawings as a drag of one began
	ruler          ruler       // the measure across the chart, kept with no drawing

	// The bar replay: the chart cut at a bar of the past and stepped on.
	replay replayState

	// The paper positions' tags as the last frame drew them, and the stop
	// of one being dragged.
	paperHits []paperHit
	grab      paperGrab
	alertGrab alertGrab

	// What waits for the bars: a range of the bottom bar's to fit, by
	// key, and a time to go to (Unix ms, 0 for none).
	pendingFit string
	gotoAt     int64
	ivFit      int     // the gen whose session 分时 fitted the view to
	ivRef      float64 // the close 分时's prices are spread around, 0 for none

	// The indicators, each chart its own, and their values and panes.
	indicators   []indicator
	series       map[int64]*series
	paneViews    map[int64]*paneView // the indicators' panes' prices
	paneFocus    *paneTarget         // nil for the normal layout; temporary, never saved
	indCollapsed bool                // the rows of those over the candles folded away
	legendBox    ui.Rect             // the legend over the candles in the chart, as the last frame had it
	legendRows   []ui.Element        // its rows, each as wide as what it shows
	legendRects  []ui.Rect           // and their boxes in the chart
	legendRev    int                 // counts the changes of legendRects

	// The comparison symbols overlaid on this chart.
	compares       []*compareSeries
	compareAutoPct bool // adding a compare auto-switched linear scale to percent

	// Cached transformed bars (Heikin Ashi / Renko) so displayBars() stays O(1)
	// across per-bar draw loops and legend readouts within a frame.
	dispCache displayBarCache

	// The footprint chart's trades, while it shows one or an order flow
	// kind; the paired market's flow, while the spot against perpetual
	// kind is shown.
	fp *footprint
	// A perpetual's open interest, while something on the chart reads it.
	deriv *derivFeed
	// The estimated liquidation levels' map, while the chart has one.
	lmap *liqMapState
	sp   *spotPerp
}

func newCell(cs chartSettings, st style) *cell {
	var compares []*compareSeries
	for i, sp := range cs.Compares {
		col := sp.Color
		if !col.set() {
			col = hexColor(s.Hex(compareColors[i%len(compareColors)]))
		}
		compares = append(compares, &compareSeries{
			Symbol: sp.Symbol,
			Color:  col,
			Hidden: sp.Hidden,
		})
	}
	zoom := cmp.Or(cs.Spacing, defaultView().spacing)
	offset := float32(st.RightBars)
	if cs.Offset != nil {
		offset = *cs.Offset
	}
	return &cell{
		symbol: cs.Symbol, interval: cs.Interval, indicators: cs.Indicators, compares: compares,
		indCollapsed: cs.IndCollapsed, compareAutoPct: cs.CompareAutoPct,
		view: view{spacing: zoom, offset: offset}, awayZoom: zoom,
		scaleMode: st.Scale, homeShown: float32(st.RightBars),
		barDirtyFrom: -1,
		series:       map[int64]*series{}, paneViews: map[int64]*paneView{}, textBox: map[int64]ui.Rect{},
	}
}

// markBarsChanged records a change to the raw bars. from is the earliest raw
// index affected; 0 means everything moved (a reset, a prepended page, a new
// market). The revision is what invalidates caches, the index lets incremental
// work restart no earlier than necessary.
func (c *cell) markBarsChanged(from int) {
	if from < 0 {
		from = 0
	}
	if c.barDirtyFrom < 0 || from < c.barDirtyFrom {
		c.barDirtyFrom = from
	}
	c.barRev++
}

func (a *application) markBarsChanged(from int) {
	a.cell.markBarsChanged(from)
}

// ownZoom is the chart's own zoom. 分时 fits its session, and what it is
// zoomed to there is not the chart's: that is the one from before it.
func (c *cell) ownZoom() float32 {
	if c.interval == intradayKey {
		return c.awayZoom
	}
	return c.view.spacing
}

// saved is what the settings keep of the cell.
func (c *cell) saved() chartSettings {
	var compares []compareSpec
	for _, cs := range c.compares {
		compares = append(compares, compareSpec{Symbol: cs.Symbol, Color: cs.Color, Hidden: cs.Hidden})
	}
	spacing := c.ownZoom()
	if spacing == defaultView().spacing {
		spacing = 0
	}
	// The room dragged open right of the newest bar is kept with the zoom. A
	// chart resting at the settings' margin goes on following it; a view of the
	// past, and 分时, whose room is what its session has left to trade, open there.
	var offset *float32
	if c.interval != intradayKey && c.view.offset >= 0 && c.view.offset != c.homeShown {
		o := c.view.offset
		offset = &o
	}
	return chartSettings{Symbol: c.symbol, Interval: c.interval, Indicators: c.indicators, Compares: compares,
		IndCollapsed: c.indCollapsed, CompareAutoPct: c.compareAutoPct, Spacing: spacing, Offset: offset}
}

// on runs fn with c as the cell, as for building, drawing or handling it.
// After it the cell is the one before, or the active one if that was: fn
// may have made another active. A chart of another window has that window too.
func (a *application) on(c *cell, fn func()) {
	if w := a.windowOf(c); w != nil && w != a.chartWindow {
		a.in(w, func() { a.on(c, fn) })
		return
	}
	was, active := a.cell, a.activeCell()
	a.cell = c
	defer func() {
		if was == active {
			was = a.activeCell()
		}
		a.cell = was
	}()
	fn()
}

// setActive makes cell i the one the toolbar, the watchlist and the keys
// act on. What it was doing on the one before, a drawing being drawn, ends.
func (a *application) setActive(i int) {
	if i == a.active || i < 0 || i >= len(a.cells) {
		return
	}
	a.on(a.activeCell(), func() { a.creating, a.drag = nil, dragNone })
	if a.cell == a.activeCell() {
		a.cell = a.cells[i]
	}
	a.active = i
	if a.chartWindow == a.mainWindow() { // the panels beside its charts
		a.syncOrderBook()
		a.syncGEX()
	}
	a.save()
}

// onCell is on for fn reporting back, as an input handler does.
func (a *application) onCell(c *cell, fn func() bool) (ok bool) {
	a.on(c, func() { ok = fn() })
	return ok
}

// Sync chart subscriptions after a range, type, or indicator edit.
func (a *application) historyChanged() {
	if a.chartEl.Valid() {
		a.seekPending()
		a.syncChart()
	}
}

func (a *application) syncChart() {
	a.loadOlder()
	a.syncFootprint()
	a.syncDerivs()
	a.syncLiqMap()
	a.syncSpotPerp()
}

func (cl *cell) repaintData() {
	if cl.chartEl.Valid() {
		cl.chartEl.Repaint()
		cl.dataRevision.Set(cl.dataRevision.Peek() + 1)
	}
}

// postStream records every sample, including those received by hidden tabs.
// The visible chart elements alone request paint after the main-thread write.
func (a *application) postStream(sym string, owner *cell, record func()) {
	dispatch := a.postModel
	if dispatch == nil {
		dispatch = a.post
	}
	dispatch(func() {
		a.in(a.mainWindow(), record)
		visible := false
		for _, cl := range a.windowCells() {
			if (owner == cl || owner == nil && cl.symbol == sym) && cl.chartEl.Valid() {
				cl.repaintData()
				visible = true
			}
		}
		if visible {
			a.publishUI()
		}
	})
}

// activeCell is the chart the toolbar, the watchlist and the keys act on.
func (a *application) activeCell() *cell { return a.cells[a.active] }

// A feedPage owns a mutable bar array. Each delivery merges into it once,
// even when multiple charts or replay histories reference the page.
type feedPage struct {
	bars     []market.Bar
	revision uint64
	added    int
	reset    bool
}

func (p *feedPage) update(revision uint64, got []market.Bar, refetch bool) {
	if p.revision == revision {
		return
	}
	p.revision = revision
	p.reset = refetch && (len(p.bars) == 0 || got[0].T > p.bars[len(p.bars)-1].T)
	if p.reset {
		p.bars = slices.Clone(got)
		return
	}
	p.bars, p.added = merge(p.bars, got)
}

// A sharedFeed loads and follows one market and interval for every subscriber.
type sharedFeed struct {
	revision   uint64
	cacheGroup uint64
	preview    bool
	key        string
	stop       context.CancelFunc
	cells      []*cell
}

// feedKey tells feeds apart: the market, the interval and, for a CME
// future, whether in the regular hours only; and Twelve Data's from the free
// source's.
func (a *application) feedKey(sym, iv string) string {
	key := sym + " " + iv
	if strings.HasPrefix(sym, "CME:") && a.set.FuturesRTH {
		key += " rth"
	}
	if market.IsUSStock(sym) && a.set.StocksETH {
		key += " eth"
	}
	if market.IsEastmoney(sym) {
		switch a.priceAdjustment(sym, iv) {
		case market.AdjustmentNone:
			key += " raw"
		case market.AdjustmentBackward:
			key += " hfq"
		}
	}
	if market.IsAShare(sym) && a.east.AShareSource != market.AShareAuto {
		key += " " + string(a.east.AShareSource)
	}
	if a.twelveServes(sym) {
		key += " twelve"
	}
	return key
}

// each runs fn on each cell f feeds, as answers for it come in.
func (a *application) each(f *sharedFeed, fn func()) {
	for _, c := range slices.Clone(f.cells) {
		a.on(c, fn)
	}
}

// leaveFeed stops the cell's feed feeding it, and the feed itself when no
// other cell takes it.
func (a *application) leaveFeed() {
	f := a.share
	if f == nil {
		return
	}
	a.share, a.feedPage = nil, nil
	f.cells = slices.DeleteFunc(f.cells, func(c *cell) bool { return c == a.cell })
	if len(f.cells) == 0 {
		f.stop()
		if a.feeds[f.key] == f {
			delete(a.feeds, f.key)
		}
	}
}

// joinFeed has the cell take the bars another cell already has from a feed
// for its market and interval, and what comes after. It reports false when
// no cell has that feed.
func (a *application) joinFeed(key string) bool {
	f := a.feeds[key]
	if f == nil {
		return false
	}
	f.cells = append(f.cells, a.cell)
	a.share = f
	for _, peer := range f.cells {
		if peer == a.cell || peer.loading {
			continue
		}
		a.feedPage = peer.feedPage
		if a.feedPage != nil {
			a.bars = a.feedPage.bars
		} else {
			a.bars = slices.Clone(peer.live())
		}
		a.atStart, a.err, a.stream = peer.atStart && peer.replay.ahead == nil, peer.err, peer.stream
		a.funding, a.fundingOf = peer.funding, peer.fundingOf
		a.loading = false
		break
	}
	return true
}

// everyIndicator calls fn with every chart's indicators, those of the
// charts the layout hides too.
func (a *application) everyIndicator(fn func(ind *indicator)) {
	for _, c := range a.allCells() {
		for i := range c.indicators {
			fn(&c.indicators[i])
		}
	}
}

// onAnyChart is whether an indicator of kind key is on a chart, shown or
// hidden by the layout.
func (a *application) onAnyChart(key string) (on bool) {
	a.everyIndicator(func(ind *indicator) { on = on || ind.Kind == key })
	return on
}
