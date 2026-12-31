package main

import (
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The layouts, TradingView's: up to eight charts in a window, split into
// rows and columns as its Select Layout menu has them, by its names
// (LayoutType in its Advanced Charts' documentation) and with the charts in
// its order. A layout with fewer charts hides the rest, which come back as
// they were with one with more.

const (
	maxCells = 8
	splitGap = 4   // DIPs between charts, the line between them in the middle
	minCellW = 160 // what a chart keeps at least across, dragging the lines
	minCellH = 110 // and down
)

// syncSettings are what the layout's charts follow of the active one, as
// TradingView's Sync in layout: its market, its bars, where the pointer is
// (the crosshair) and the time in sight. OwnReplay has charts of other
// markets keep out of a replay, which they go along with otherwise.
type syncSettings struct {
	Symbol, Interval, Crosshair, Time bool
	OwnReplay                         bool `json:",omitempty"`
}

// crossPoint is where the crosshair is: on which chart, at what bar's time
// and price, for the other charts to show it.
type crossPoint struct {
	from  *cell
	t     int64
	price float64
}

// A layoutKind is a layout: its name, and how it splits the chart area, as
// a tree of rows (r) and columns (c) of charts by their number:
// "c(0,r(1,2))" is the first chart on the left, the second and third
// stacked on the right.
type layoutKind struct {
	id, tree string
}

// layoutKinds are the layouts by how many charts they show, in the order
// TradingView's menu has them.
var layoutKinds = [][]layoutKind{
	{{"s", "0"}},
	{{"2h", "c(0,1)"}, {"2v", "r(0,1)"}},
	{{"3h", "c(0,1,2)"}, {"3s", "c(0,r(1,2))"}, {"3r", "c(r(0,1),2)"}, {"2-1", "r(c(0,2),1)"}, {"1-2", "r(0,c(1,2))"}, {"3v", "r(0,1,2)"}},
	{{"4", "r(c(0,2),c(1,3))"}, {"4h", "c(0,1,2,3)"}, {"1-3", "r(0,c(1,2,3))"}, {"3-1", "r(c(0,1,2),3)"},
		{"4s", "c(0,r(1,2,3))"}, {"4s-l", "c(r(1,2,3),0)"}, {"2-2-l", "c(0,1,r(2,3))"}, {"2-2-r", "c(r(0,1),2,3)"},
		{"2-2", "r(c(0,1),2,3)"}, {"4v", "r(0,1,2,3)"}},
	{{"1-4", "r(0,c(1,2,3,4))"}, {"5h", "c(0,1,2,3,4)"}, {"4-1", "r(c(0,1,2,3),4)"}, {"2-3", "r(c(0,1),c(2,3,4))"},
		{"3-2", "r(c(0,1,2),c(3,4))"}, {"5s", "c(0,r(1,2,3,4))"}, {"5s-l", "c(r(1,2,3,4),0)"}, {"2-3-l", "c(0,1,r(2,3,4))"},
		{"2-3-r", "c(r(0,1,2),3,4)"}, {"5v", "r(0,1,2,3,4)"}},
	{{"6", "r(c(0,2,4),c(1,3,5))"}, {"6h", "c(0,1,2,3,4,5)"}, {"6c", "r(c(0,1),c(2,3),c(4,5))"},
		{"2-4", "r(c(0,1),c(2,3,4,5))"}, {"4-2", "r(c(0,1,2,3),c(4,5))"}, {"6v", "r(0,1,2,3,4,5)"}},
	{{"4-3", "r(c(0,1,2,3),c(4,5,6))"}, {"7h", "c(0,1,2,3,4,5,6)"}, {"7s", "c(0,r(1,2,3,4,5,6))"}},
	{{"8", "r(c(0,2,4,6),c(1,3,5,7))"}, {"8c", "r(c(0,1),c(2,3),c(4,5),c(6,7))"}, {"8h", "c(0,1,2,3,4,5,6,7)"}, {"8v", "r(0,1,2,3,4,5,6,7)"}},
}

// A split is a node of a layout's tree: a chart, or charts side by side
// (across) or stacked. Its node is its place among the layout's splits
// that hold others, depth first, for the sizes the settings keep.
type split struct {
	chart  int
	across bool
	kids   []*split
	node   int
}

// layoutOf is the layout named id, and how many charts it shows; one chart
// for a name it does not know.
func layoutOf(id string) (*split, int) {
	for n, kinds := range layoutKinds {
		for _, k := range kinds {
			if k.id == id {
				nodes := 0
				root, _ := parseSplit(k.tree, &nodes)
				return root, n + 1
			}
		}
	}
	return &split{}, 1
}

// parseSplit reads a tree as layoutKinds writes it, numbering the splits
// that hold others from *nodes on; it returns what is left of s.
func parseSplit(s string, nodes *int) (*split, string) {
	if s[0] == 'c' || s[0] == 'r' {
		sp := &split{across: s[0] == 'c', node: *nodes}
		*nodes++
		s = s[2:] // past "c("
		for {
			var kid *split
			kid, s = parseSplit(s, nodes)
			sp.kids = append(sp.kids, kid)
			sep := s[0]
			s = s[1:]
			if sep == ')' {
				return sp, s
			}
		}
	}
	end := strings.IndexAny(s, ",)")
	if end < 0 {
		end = len(s)
	}
	n, _ := strconv.Atoi(s[:end])
	return &split{chart: n}, s[end:]
}

// shownCells is how many charts the layout shows.
func (a *application) shownCells() int {
	_, n := layoutOf(a.set.Layout)
	return min(n, len(a.cells))
}

// charts builds the layout's charts, or the one maximized. The pointer
// going down on one, on the chart, its legend or its buttons, makes it
// active: down outside every chart but one, it went down on that one.
func (a *application) charts(t *ui.Theme, k palette, area ui.Element) {
	root, n := layoutOf(a.set.Layout)
	n = min(n, len(a.cells))
	w := a.chartWindow
	ui.Watch(area.Size().Get, func(_, _ ui.Size) {
		w.area = area.Bounds()
		a.publishUI()
	})
	leaf := func(i int, box ui.Element) { a.cellBox(t, k, i, box) }
	if a.maxed >= 0 && a.maxed < n {
		leaf(a.maxed, splitBox(&split{chart: a.maxed}).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)))
		return
	}
	a.maxed = -1
	a.splitView(k, root, nil, leaf)
}

// findCross finds the chart under the pointer, and the bar and the price
// there, as the last frame laid the charts out, before any is built: they
// all show it, built before it or after.
func (a *application) findCross(c *cell, hx, hy float32, over bool) {
	if !over && a.cross.from != c {
		return
	}
	a.cross = crossPoint{}
	if !over {
		return
	}
	r := c.bounds
	bars, _ := a.displayBars()
	if len(bars) == 0 || hx >= a.plotW || hy >= a.boxH-timeH {
		return
	}
	price := math.NaN()
	if hy < a.plotH {
		// At the middle of the pixel the chart draws its crosshair's
		// line at: the price it reads there, not the one under the
		// pointer a half pixel either way, is what the other charts
		// draw and read out.
		py := hy
		if a.dpi > 0 {
			py = midPixel(r.Y+hy, a.dpi) - r.Y
		}
		price = a.shown.at(py, a.axis)
	}
	_, t := a.hoverSlot(hx)
	a.cross = crossPoint{from: c, t: t, price: price}
}

// syncedSlot is the bar slot on this chart at the time of the crosshair on
// another, when the layout syncs the crosshair: the bar holding that time,
// or before the first bar or after the newest the slot it falls in.
func (a *application) syncedSlot() (int, bool) {
	if !a.set.Sync.Crosshair || a.cross.from == nil || a.cross.from == a.cell {
		return 0, false
	}
	bars, _ := a.displayBars()
	if len(bars) == 0 {
		return 0, false
	}
	iv := a.intervalMs()
	if i, ok := barAt(bars, a.cross.t, iv); ok {
		return i, true
	}
	return int(math.Floor(float64(indexAtSched(bars, a.cross.t, iv, a.schedule())))), true
}

// legendBar is the bar the legend reads out: the one under the crosshair,
// on this chart or, synced, on another, else the newest.
func (a *application) legendBar(hx, hy float32, over bool) int {
	if i, ok := a.syncedSlot(); ok && !over {
		bars, _ := a.displayBars()
		return min(max(i, 0), len(bars)-1)
	}
	return a.hoverBar(hx, hy, over)
}

// barAt is the bar holding time t: the last to open at t or before, not
// the newest once it has closed.
func barAt(bars []market.Bar, t, ivMs int64) (int, bool) {
	n := len(bars)
	i := sort.Search(n, func(j int) bool { return bars[j].T > t }) - 1
	if i < 0 || i == n-1 && t >= bars[i].T+ivMs {
		return 0, false
	}
	return i, true
}

// timeAt is the time at a bar, fractional: as far between two bars as it
// is, before the first or after the newest as many bars' lengths.
func timeAt(bars []market.Bar, i float32, ivMs int64) int64 {
	return timeAtSched(bars, i, ivMs, market.Schedule{})
}

func timeAtSched(bars []market.Bar, i float32, ivMs int64, sched market.Schedule) int64 {
	n := len(bars)
	switch {
	case i <= 0:
		return sched.Step(bars[0].T, float64(i), ivMs)
	case i >= float32(n-1):
		return sched.Step(bars[n-1].T, float64(i-float32(n-1)), ivMs)
	}
	j := int(i)
	return bars[j].T + int64(float64(i-float32(j))*float64(bars[j+1].T-bars[j].T))
}

// indexAt is the bar at time t, fractional: timeAt's inverse.
func indexAt(bars []market.Bar, t, ivMs int64) float32 {
	return indexAtSched(bars, t, ivMs, market.Schedule{})
}

func indexAtSched(bars []market.Bar, t, ivMs int64, sched market.Schedule) float32 {
	n := len(bars)
	switch {
	case t <= bars[0].T:
		return float32(sched.Offset(bars[0].T, t, ivMs))
	case t >= bars[n-1].T:
		return float32(n-1) + float32(sched.Offset(bars[n-1].T, t, ivMs))
	}
	j := sort.Search(n, func(k int) bool { return bars[k].T > t }) - 1
	return float32(j) + float32(float64(t-bars[j].T)/float64(bars[j+1].T-bars[j].T))
}

// syncTime brings the layout's other charts to the time this one shows,
// as the layout syncs the time: showing its newest bar, they show theirs;
// looking back, they have the time at its right edge at theirs. Those in
// bars as long take its zoom too.
func (a *application) syncTime() {
	srcBars, _ := a.displayBars()
	n := len(srcBars)
	if !a.set.Sync.Time || a.shownCells() < 2 || n == 0 || a.plotW <= 0 {
		return
	}
	src, v := a.cell, a.view
	a.clampView(&v, a.plotW, n)
	_, to := v.span(a.plotW, n)
	newest := to >= n-1
	edge := timeAtSched(srcBars, v.right(n), a.intervalMs(), a.schedule())
	renko := a.set.Chart.Type == "renko"
	for _, c := range a.cells[:a.shownCells()] {
		if c == src || len(c.bars) == 0 || c.plotW <= 0 {
			continue
		}
		a.on(c, func() {
			bars, _ := a.displayBars()
			m := len(bars)
			if m == 0 {
				return
			}
			same := a.interval == src.interval
			if same {
				a.view.spacing = v.spacing
			}
			switch {
			case same && (newest || (!renko && bars[m-1].T == srcBars[n-1].T)):
				a.view.offset = v.offset
			case newest:
				a.view.offset = a.home()
			default:
				a.view.offset = indexAtSched(bars, edge, a.intervalMs(), a.schedule()) - float32(m-1)
			}
			a.clampView(&a.view, a.plotW, m)
		})
	}
}

// splitView builds sp, a part of the layout, in box (nil for the whole
// area): its charts by leaf, and the lines between them, which drag.
func (a *application) splitView(k palette, sp *split, box *ui.Element, leaf func(int, ui.Element)) {
	if box == nil {
		el := splitBox(sp).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill))
		box = &el
	}
	if len(sp.kids) == 0 {
		leaf(sp.chart, *box)
		return
	}
	el := *box
	room := func() float32 {
		size := el.Bounds()
		length := size.H
		if sp.across {
			length = size.W
		}
		return length - float32(len(sp.kids)-1)*splitGap
	}
	el.Children(func() {
		for i, kid := range sp.kids {
			if i > 0 {
				a.splitter(k, sp, i-1, room)
			}
			share := modelValue(a, func() float32 { return float32(a.splitSizes(sp)[i]) })
			kb := splitBox(kid).Style(mygostyle.Basis(0), mygostyle.Grow(share.Get), mygostyle.MinWidth(0), mygostyle.MinHeight(0))
			if sp.across {
				kb.Style(mygostyle.Height(mygostyle.Fill))
			} else {
				kb.Style(mygostyle.Width(mygostyle.Fill))
			}
			a.splitView(k, kid, &kb, leaf)
		}
	})
}

// splitBox is the box sp is built in: a row of charts side by side, a
// column of them stacked, or a chart's.
func splitBox(sp *split) ui.Element {
	switch {
	case len(sp.kids) > 0 && sp.across:
		return ui.Row().Key("split-" + strconv.Itoa(sp.node))
	case len(sp.kids) > 0:
		return ui.Column().Key("split-" + strconv.Itoa(sp.node))
	}
	return ui.Box().Key("cell-" + strconv.Itoa(sp.chart))
}

// splitSizes are the shares sp's parts take, as dragged, else alike.
func (a *application) splitSizes(sp *split) []float64 {
	if all := a.set.Splits[a.layoutID()]; sp.node < len(all) && len(all[sp.node]) == len(sp.kids) {
		return all[sp.node]
	}
	w := make([]float64, len(sp.kids))
	for i := range w {
		w[i] = 1
	}
	return w
}

// layoutID is the layout's name, "s" for one chart.
func (a *application) layoutID() string { return layoutIDOf(a.set.Layout) }

// layoutIDOf is the layout named id, "s" for the one chart.
func layoutIDOf(id string) string {
	if id == "" {
		return "s"
	}
	return id
}

// splitter is the line between parts i and i+1 of sp, room DIPs long
// together: dragged, it moves, the two parts giving and taking the room,
// each keeping minCellW (or minCellH) at least; double clicked, sp's parts
// share alike again.
func (a *application) splitter(k palette, sp *split, i int, available func() float32) {
	key := "splitter-" + strconv.Itoa(sp.node) + "-" + strconv.Itoa(i)
	b := ui.Box().Key(key).Style(mygostyle.NoShrink(true))
	if sp.across {
		b.Style(mygostyle.Width(splitGap), mygostyle.Height(mygostyle.Fill), mygostyle.Cursor(mygostyle.CursorResizeColumn))
	} else {
		b.Style(mygostyle.Height(splitGap), mygostyle.Width(mygostyle.Fill), mygostyle.Cursor(mygostyle.CursorResizeRow))
	}

	across := sp.across
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() {
			p.Fill(r, k.accent.Alpha(0.6), 0)
			return
		}
		px := 1 / p.Scale()
		if across {
			x := r.X + (r.W-px)/2
			p.Fill(ui.Rect{X: x, Y: r.Y, W: px, H: r.H}, k.line, 0)
		} else {
			y := r.Y + (r.H-px)/2
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: px}, k.line, 0)
		}
	})
	onHandleDrag(b, func(dx, dy float32) {
		a.splitHeld = key
		d := dy
		if across {
			d = dx
		}
		room := available()
		if d != 0 && room > 0 {
			w := slices.Clone(a.splitSizes(sp))
			sum := 0.0
			for _, v := range w {
				sum += v
			}
			least := float64(minCellH)
			if across {
				least = minCellW
			}
			least = min(least/float64(room)*sum, (w[i]+w[i+1])/2) // a short window: halves at least
			move := float64(d) / float64(room) * sum
			move = min(max(move, least-w[i]), w[i+1]-least)
			w[i] += move
			w[i+1] -= move
			a.setSplit(sp, w)
			a.publishUI()
		}
	}, func() { a.splitHeld = ""; a.save() }, func() { a.setSplit(sp, nil); a.save() })
}

// setSplit keeps the shares of sp's parts, nil for alike.
func (a *application) setSplit(sp *split, w []float64) {
	id := a.layoutID()
	if a.set.Splits == nil {
		a.set.Splits = map[string][][]float64{}
	}
	all := slices.Clone(a.set.Splits[id])
	for len(all) <= sp.node {
		all = append(all, nil)
	}
	all[sp.node] = w
	a.set.Splits = maps.Clone(a.set.Splits)
	a.set.Splits[id] = all
}

// setLayout shows the charts as layout id has them. Charts it shows that
// were not there show the active chart's market, bars and indicators, as
// TradingView's do; those it hides stop asking for their bars.
func (a *application) setLayout(id string) {
	if id == "s" {
		id = ""
	}
	before := a.shownCells()
	_, n := layoutOf(id)
	for len(a.cells) < n {
		a.cells = append(a.cells, newCell(cloneChart(a.activeCell().saved()), a.set.Chart))
	}
	a.set.Layout, a.maxed = id, -1
	for i := n; i < before; i++ {
		a.on(a.cells[i], func() {
			a.park()
			a.bars = nil // loaded again when it shows
		})
	}
	for i := before; i < n; i++ {
		c := a.cells[i]
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
	if a.active >= n {
		a.setActive(0)
	}
	a.syncReplays()
	a.save()
}

// openSynced shows sym in bars of iv on the active chart, and on the
// others too as the layout syncs their markets and their bars.
func (a *application) openSynced(sym, iv string) {
	act := a.activeCell()
	newSym, newIv := sym != act.symbol, iv != act.interval
	a.on(act, func() { a.open(sym, iv) })
	a.syncCharts(newSym, newIv)
	if newSym {
		a.linkWindows()
	}
}

// syncCharts has the other charts take the active one's market (sym), its
// bars (iv) or both, as the layout syncs them.
func (a *application) syncCharts(sym, iv bool) {
	act := a.activeCell()
	for _, c := range a.cells[:a.shownCells()] {
		s, v := c.symbol, c.interval
		if sym && a.set.Sync.Symbol {
			s = act.symbol
		}
		if iv && a.set.Sync.Interval {
			v = act.interval
		}
		if c != act && (s != c.symbol || v != c.interval) {
			a.on(c, func() { a.open(s, v) })
		}
	}
}

// reopen loads the charts of the markets of again, for the settings as they
// are now: the trading hours, or the prices adjusted or not.
func (a *application) reopen(of func(sym string) bool) {
	a.inEachWindow(func() {
		for _, c := range a.cells[:a.shownCells()] {
			if of(c.symbol) {
				a.on(c, func() { a.open(c.symbol, c.interval) })
			}
		}
	})
}

// hasSessions is whether sym has ETH and RTH to choose: a CME future or a
// US stock.
func hasSessions(sym string) bool { return strings.HasPrefix(sym, "CME:") || market.IsUSStock(sym) }

var (
	maximizeIcon = svg("<path d='M2.5 6V2.5H6M10 2.5h3.5V6M13.5 10v3.5H10M6 13.5H2.5V10'/>")
	restoreIcon  = svg("<path d='M6 2.5V6H2.5M13.5 6H10V2.5M10 13.5V10h3.5M2.5 10H6v3.5'/>")
)

// cellFrame is, over chart i of a layout with more than one, the line
// around the active one and, while the pointer is on the chart, the button
// maximizing it, or with it maximized, bringing back the layout.
func (a *application) cellFrame(k palette, i int, hovered *ui.Signal[bool]) {
	if a.shownCells() < 2 {
		return
	}
	ui.Show(modelValue(a, func() bool { return i == a.active && a.maxed < 0 }), func() {
		ui.Box().Key("active-frame").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent)).PassThrough(true)
	})

	label, icon := lang.T("最大化这个图表"), maximizeIcon
	if a.maxed >= 0 {
		label, icon = lang.T("还原布局"), restoreIcon
	}
	chart := a.cells[i].chartEl
	favorites := modelValue(a, a.favRect)
	top := func() float32 {
		chart.Size().Get()
		r := chart.Bounds()
		at := ui.Rect{X: r.X + r.W - axisW - 30, Y: r.Y + 6, W: 24, H: 24}
		if f := favorites.Get(); meets(at, f) {
			return f.Y + f.H + 6 - r.Y
		}
		return 6
	}
	b := ui.ButtonBase().Hidden(func() bool { return a.maxed < 0 && !a.mobile && !hovered.Get() }).Key("maximize").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(top), mygostyle.Right(axisW+6), mygostyle.Width(24), mygostyle.Height(24), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(k.muted))
	}).OnClick(func() {
		a.maximize(i)
	})
}

// maximize shows chart i alone, or with it maximized, the layout again.
func (a *application) maximize(i int) {
	defer a.publishUI()
	if a.maxed >= 0 {
		a.maxed = -1
		return
	}
	a.maxed = i
	a.setActive(i)
}

// layoutButton, in the top bar, shows the layout and opens the menu of
// them, with what the charts sync.
func (a *application) layoutButton(t *ui.Theme, k palette) {
	layout := modelValue(a, a.layoutID)
	open := a.popup(&a.layoutMenu)
	b := ui.ButtonBase().Key("layouts").Style(mygostyle.Height(28), mygostyle.Padding(0, 8), mygostyle.Margin(mygostyle.Pad(0, 6, 0, 0).Logical()), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T("选择布局")).Tooltip(lang.T("选择布局：一个窗口看多个图表"))
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)), mygostyle.When(open, mygostyle.Background(k.chosen)))
	b.Children(func() {
		ui.DynamicOn(layout.Get, func(id string) {
			root, n := layoutOf(id)
			ui.Row().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
				layoutIcon(root, t.Text)
				if n > 1 {
					ui.Text(strconv.Itoa(n)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
				}
			})
		})
	})
	b.OnClick(func() {
		a.setPopup(&a.layoutMenu, !a.layoutMenu)
		a.tabsSub = false // the ways a new tab starts are asked for again
	})
	a.popover(b, open, func(panel ui.Element, m *menuKeys) { a.layoutChoices(t, k, m) })
}

// layoutChoices are the layout menu: TradingView's layouts by how many
// charts they show, and what the charts sync.
func (a *application) layoutChoices(t *ui.Theme, k palette, m *menuKeys) {
	id := a.layoutID()
	ui.Column().Style(mygostyle.Padding(6, 4), mygostyle.Gap(2)).Children(func() {
		for n, kinds := range layoutKinds {
			ui.Row().Style(mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(strconv.Itoa(n+1)).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.Width(18), mygostyle.TextAlign(mygostyle.Center))
				for _, lk := range kinds {
					root, _ := layoutOf(lk.id)
					chosen := lk.id == id
					b := m.row(ui.ButtonBase().Key("layout-"+lk.id).Style(mygostyle.Width(34), mygostyle.Height(28), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
						Label(lang.F("布局 %s", lk.id)))
					switch {
					case chosen:
						b.Style(mygostyle.Background(k.chosen))
					default:
						b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
					}
					col := t.TextMuted
					if chosen {
						col = k.accent
					}
					b.Children(func() { layoutIcon(root, col) })
					b.OnClick(func() {
						a.setPopup(&a.layoutMenu, false)
						if !chosen {
							a.setLayout(lk.id)
						}
					})
				}
			})
		}
		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(6, 0), mygostyle.Background(k.line))
		ui.Text(lang.T("同步（其他图表跟着当前图表）")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6, 4, 6))
		ui.Box().Style(mygostyle.Columns(mygostyle.Repeat(2, mygostyle.Fr(1))), mygostyle.Gap(6), mygostyle.Padding(0, 6, 4, 6)).Children(func() {
			sync := &a.set.Sync
			for _, o := range []struct {
				on        *bool
				name, tip string
				then      func()
			}{
				{&sync.Symbol, "品种", "换品种时所有图表一起换", func() { a.syncCharts(true, false) }},
				{&sync.Crosshair, "十字线", "鼠标在一个图表上，其他图表在同一时间画竖线", nil},
				{&sync.Interval, "周期|同步", "换周期时所有图表一起换", func() { a.syncCharts(false, true) }},
				{&sync.Time, "时间", "拖动或缩放一个图表，其他图表跟着到同一时间", func() { a.on(a.activeCell(), a.syncTime) }},
			} {
				onValue := ui.NewSignal(*o.on)
				ui.Checkbox(onValue, lang.T(o.name)).OnChange(func() {
					*o.on = onValue.Peek()

					a.save()
					if *o.on && o.then != nil {
						o.then()
					}
				}).Key("sync-" + o.name).Tooltip(lang.T(o.tip))
			}
			replays := ui.NewSignal(!sync.OwnReplay)
			ui.Checkbox(replays, lang.T("回放")).OnChange(func() {
				sync.OwnReplay = !replays.Peek()
				a.save()
				a.joinReplays()
			}).Key("sync-回放").Tooltip(lang.T("回放一个图表，其他品种的图表也一起回放到同一时间"))
		})
		a.tabsMenu(t, k, m)
		a.workspaces(t, k, m)
	})
}

// layoutIcon is a layout drawn small, each chart a block.
func layoutIcon(root *split, col mygostyle.Color) {
	ui.Box().Style(mygostyle.Width(24), mygostyle.Height(18), mygostyle.NoShrink(true)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
		drawSplit(p, r, root, col)
	})
}

func drawSplit(p *ui.Painter, r ui.Rect, sp *split, col mygostyle.Color) {
	if len(sp.kids) == 0 {
		p.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, col, 1, 1.5)
		return
	}
	const gap = 1.5
	n := float32(len(sp.kids))
	for i, kid := range sp.kids {
		f := float32(i)
		if sp.across {
			w := (r.W - gap*(n-1)) / n
			drawSplit(p, ui.Rect{X: r.X + f*(w+gap), Y: r.Y, W: w, H: r.H}, kid, col)
		} else {
			h := (r.H - gap*(n-1)) / n
			drawSplit(p, ui.Rect{X: r.X, Y: r.Y + f*(h+gap), W: r.W, H: h}, kid, col)
		}
	}
}

// fitLegend keeps a legend on a chart of a layout of more off the price
// axis: what does not fit is cut off at it.
func (a *application) fitLegend(el ui.Element) ui.Element {
	chart := a.cell.chartEl
	constrained := modelValue(a, func() bool { return a.shownCells() > 1 || a.set.OrderBook || a.set.GEX })
	return el.Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if constrained.Get() {
			return mygostyle.Of(mygostyle.MaxWidth(max(0, chart.Size().Get().Width-axisW-14)), mygostyle.Overflow(mygostyle.ClipX))
		}
		return mygostyle.Attr{}
	}))
}

// meets is whether two rectangles overlap.
func meets(r, s ui.Rect) bool {
	return r.W > 0 && r.H > 0 && s.W > 0 && s.H > 0 && r.X < s.X+s.W && s.X < r.X+r.W && r.Y < s.Y+s.H && s.Y < r.Y+r.H
}
