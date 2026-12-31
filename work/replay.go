package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The bar replay, after TradingView's: 回放 on the top bar, then a click on
// a bar of the past cuts the chart there, bars after it hidden as though
// they had not happened yet, and a bar over the chart steps on through them,
// back, or plays them at a speed. The live bars keep coming meanwhile, kept
// behind the cut and not shown: leaving the replay shows them all again at
// once. Indicators work from the bars shown; drawings keep to their times.

var (
	replayIcon  = svg("<path d='M7.5 4 2.5 8l5 4zM13.5 4l-5 4 5 4z'/>")
	scissorIcon = svg("<circle cx='4' cy='4.5' r='2'/><circle cx='4' cy='11.5' r='2'/><path d='M5.6 5.6 14 12.5M5.6 10.4 14 3.5'/>")
	backIcon    = svg("<path d='M4 3.5v9M13 3.5 6.5 8l6.5 4.5z'/>")
	stepIcon    = svg("<path d='M12 3.5v9M3 3.5 9.5 8 3 12.5z'/>")
	playIcon    = svg("<path d='M4.5 3v10l8.5-5z' fill='currentColor'/>")
	pauseIcon   = svg("<path d='M5 3.5v9M11 3.5v9' stroke-width='2.4'/>")
)

// replaySpeeds are the bars a second the replay plays at.
var replaySpeeds = []float64{0.5, 1, 2, 5, 10}

// replayState is a chart's replay. picking and active go together while a
// new bar is picked during a replay, whose cut stays till one is.
type replayState struct {
	picking bool         // the next click on the chart picks the bar to cut at
	pickAt  int64        // by finger, the time of the bar a tap has marked to cut at, 0 for none
	active  bool         // the chart shows full up to cut
	playing bool         // stepping on by itself, at speed
	full    []market.Bar // every bar: the live ones go on here
	cut     int          // the newest bar shown, in full
	next    time.Time    // when playing steps next
	menu    bool         // the menu of speeds is open
	sim     paperAccount // paper trading in the replay, at the prices it shows
	// step is the bar size it steps by, "" for the chart's; sub are those
	// bars from the cut's on, once they came, subCut the newest shown.
	// stepping while they are asked for; stepGen tells the answer for the
	// asking now from an older one.
	step     string
	sub      []market.Bar
	subCut   int
	stepping bool
	stepGen  int
	stepMenu bool
	// pending, while the bars of a timeframe switched to are on their way,
	// is where the replay had got to, to cut them there once they come.
	pending *replayPending
	// lead is the chart whose replay this one follows,
	// nil for a replay of its own (syncReplays); blind, following, that its
	// bars do not reach back to the lead's time, so it shows none.
	lead  *cell
	blind bool
	// own, following another market's replay that steps by smaller bars, is
	// what the bar forming here is made of.
	own ownSteps
	// ahead, while full is a stretch of the past that does not reach the
	// market's newest bars, is those bars, where the live ones go on, and
	// upTo the time full has every bar up to; nil otherwise. newer is that
	// the bars after full are on their way.
	ahead []market.Bar
	upTo  int64
	newer bool
}

// replayPending is a replay carried to another timeframe: the time it had
// got to, and the bars it stepped by, to form the new bar that time falls
// inside of.
type replayPending struct {
	at   int64        // the end of the newest bar shown, exclusive
	bars []market.Bar // the bars it stepped by, those after at too
	step string       // their size
	// other is that the bars are another market's: they form none of the
	// chart's, which shows its own that had closed by then, and the one
	// after as far as its own bars of that size make it (ownForming).
	other bool
}

// forOther is p for a chart of another market.
func (p *replayPending) forOther() *replayPending {
	o := *p
	o.other, o.at = true, p.moment().at
	return &o
}

// replayMoment is how far a replay has got, as other markets are held
// against it: its newest bar, of size step, opened at open and closed at at.
type replayMoment struct {
	open, at int64
	step     string
}

func (p *replayPending) moment() replayMoment {
	i := firstBarAt(p.bars, p.at) - 1
	if i < 0 { // a time, of no bar
		return replayMoment{open: p.at, at: p.at}
	}
	open := p.bars[i].T
	return replayMoment{open, closedAt(open, p.step, p.at), p.step}
}

// replayMoment is where the chart's replay, or the one it follows, has got to.
func (a *application) replayMoment() (m replayMoment) {
	r := &a.replay
	switch {
	case r.lead != nil:
		a.on(r.lead, func() { m = a.replayMoment() })
		return m
	case r.pending != nil:
		return r.pending.moment()
	}
	m = replayMoment{open: a.replayAt(), step: a.interval}
	if r.subbed() {
		m.step = r.step
	}
	m.at = closedAt(m.open, m.step, a.replayEndAt())
	return m
}

// nextStep is when what a step on would show closed, false with nothing in to
// step to.
func (a *application) nextStep() (int64, bool) {
	r := &a.replay
	bars, i, iv := r.full, r.cut+1, a.interval
	if r.subbed() {
		bars, i, iv = r.sub, r.subCut+1, r.step
	}
	if i >= len(bars) {
		return 0, false
	}
	next := int64(math.MaxInt64)
	if i+1 < len(bars) {
		next = bars[i+1].T
	}
	return closedAt(bars[i].T, iv, next), true
}

// closedAt is when a bar of iv opening at t closed, the one after it opening
// at next: its length on, and not at that open, which past a weekend or a
// night other markets traded through.
func closedAt(t int64, iv string, next int64) int64 {
	if s, ok := intervalOf(iv); ok && s.ms < monthMs {
		return min(next, t+s.ms)
	}
	return next
}

// closed is whether another market's bar b of iv, the one after it opening at
// next, belongs in a replay that has got to m. In days, weeks or months alike
// on both, it does on the same date, whatever hours the two markets keep;
// else once it has closed.
func (m replayMoment) closed(b market.Bar, next int64, iv string) bool {
	if of, ok := sessionPeriod(iv); ok && m.step == iv {
		return of(b.T) <= of(m.open)
	}
	return closedAt(b.T, iv, next) <= m.at
}

// replayed is another market's bars of iv up to the replay's time.
func (a *application) replayed(bars []market.Bar, iv string) []market.Bar {
	m, n, next := a.replayMoment(), len(bars), int64(math.MaxInt64)
	for n > 0 && !m.closed(bars[n-1], next, iv) {
		n--
		next = bars[n].T
	}
	return bars[:n:n]
}

// barEnd is when what the chart tells of its bar opening at t ends: as the
// bar closes, or where a replay stepping by smaller ones has got to in it.
func (a *application) barEnd(t int64) int64 {
	end := t + a.intervalMs()
	if a.replay.active {
		end = min(end, a.replayMoment().at)
	}
	return end
}

// replayForming is whether the chart's bar opening at t is still forming in a
// replay: its trades, kept by the whole bar, tell what is to come.
func (a *application) replayForming(t int64) bool {
	return a.replay.subbed() && a.barEnd(t) < t+a.intervalMs()
}

// monthMs is the shortest a month's bar is.
const monthMs = 28 * dayMs

// sessionPeriod numbers the days, weeks or months that bars of iv are of, by
// the date of their session. Those of one date open from 15:00 UTC the day
// before, midnight in Tokyo, to 14:30 UTC, New York's open in winter.
func sessionPeriod(iv string) (func(t int64) int64, bool) {
	day := func(t int64) int64 { return (t + 9*dayMs/24) / dayMs }
	switch iv {
	case "1d":
		return day, true
	case "1w": // 1 January 1970 was a Thursday; MT5's open on Sunday, for the week from Monday
		return func(t int64) int64 { return (day(t) + 5) / 7 }, true
	case "1M":
		return func(t int64) int64 {
			d := time.UnixMilli(day(t) * dayMs).UTC()
			return int64(d.Year())*12 + int64(d.Month())
		}, true
	}
	return nil, false
}

// restoring is whether the replay waits for the bars of a timeframe
// switched to; it shows none and steps nowhere meanwhile.
func (r *replayState) restoring() bool { return r.pending != nil }

// replayRate is the replay's bars a second, as last picked.
func (a *application) replayRate() float64 {
	if a.set.ReplaySpeed > 0 {
		return a.set.ReplaySpeed
	}
	return 1
}

// live is the cell's bars as the market has them: behind the cut in a
// replay, and past its bars in one far back.
func (c *cell) live() []market.Bar {
	if c.replay.active && c.replay.ahead != nil {
		return c.replay.ahead
	}
	return c.loaded()
}

// loaded is the bars shown and, in a replay, those behind the cut.
func (c *cell) loaded() []market.Bar {
	if c.replay.active {
		return c.replay.full
	}
	return c.bars
}

// startPicking shows every bar, a replay's too, for a click to pick the
// one to cut at.
func (a *application) startPicking() {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if len(a.live()) < 2 || r.restoring() {
		return
	}
	a.clearRuler()
	a.tool, a.creating, a.textMenu, a.brushMenu, a.fibMenu, a.shapeMenu = "", nil, false, false, false, false
	r.picking, r.playing, r.menu, r.pickAt = true, false, false, 0
	a.cell.tracking = false // a finger marks the cut now
	if r.active {           // the bars past the cut come back to pick from, those in sight staying
		a.bars = slices.Clone(r.full)
		a.markBarsChanged(0)
		a.view.offset -= float32(len(r.full) - 1 - r.cut)
	}
}

// cancelPicking goes back to the replay as it was, or to none.
func (a *application) cancelPicking() {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	r.picking = false
	if r.active {
		a.bars = slices.Clone(r.full[:r.cut+1])
		a.markBarsChanged(0)
		a.view.offset += float32(len(r.full) - 1 - r.cut)
		if r.subbed() {
			a.showSub()
		}
	}
}

// pickInput is the pointer on the plot while picking the bar to replay
// from, and reports whether it took ev. A click cuts there. On a phone or
// tablet, where a finger has no hover to preview the cut with, a tap only marks the
// bar, for the replay's bar to cut at, and a drag pans as ever.
func (a *application) pickInput(ev ui.PointerEvent) bool {
	if !a.mobile {
		if ev.Kind != ui.PointerPress || ev.Button != 0 {
			return false
		}
		a.cutAt(a.rawBarIndex(a.hoverBar(ev.X, ev.Y, true)))
		return true
	}
	const slop = 8 // a fingertip's tap wanders
	if ev.Kind != ui.PointerRelease || a.drag != dragChart || math.Hypot(float64(ev.X-a.pressX), float64(ev.Y-a.pressY)) > slop {
		return false
	}
	a.drag = dragNone
	a.markPick(ev.X)
	return true
}

// markPick marks the bar at x for a finger's replay to cut at, the newest
// but one at most, as cutAt does.
func (a *application) markPick(x float32) {
	bars, _ := a.displayBars()
	if len(bars) < 2 || x < 0 || x >= a.plotW {
		return
	}
	slot, _ := a.hoverSlot(x)
	a.replay.pickAt = bars[min(max(slot, 0), len(bars)-2)].T
	a.cell.repaintData()
	a.publishUI()
}

// pickedBar is the bar marked among bars, those shown; false with none.
// Kept by its time, it stays put as older bars come in before it.
func (r *replayState) pickedBar(bars []market.Bar) (int, bool) {
	if r.pickAt == 0 {
		return 0, false
	}
	i := sort.Search(len(bars), func(i int) bool { return bars[i].T > r.pickAt }) - 1
	return min(i, len(bars)-2), i >= 0 && len(bars) >= 2
}

// cutPicked starts the replay at the bar marked.
func (a *application) cutPicked() {
	bars, _ := a.displayBars()
	if i, ok := a.replay.pickedBar(bars); ok {
		a.cutAt(a.rawBarIndex(i))
	}
}

// cutAt starts the replay at bar i of those shown, a bar before the newest
// at most, so that there is one to step to.
func (a *application) cutAt(i int) {
	defer func() { a.replayAhead(); a.syncReplays(); a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	starting := !r.active
	if starting {
		r.full = a.bars
	}
	if len(r.full) < 2 {
		return
	}
	if starting {
		r.sim = newPaperAccount(a.set.Paper.Acct.Initial, a.set.Paper.Acct.Leverage)
	}
	r.sub, r.subCut, r.stepping = nil, 0, false
	r.stepGen++
	r.cut = min(max(i, 0), len(r.full)-2)
	r.active, r.picking, r.playing, r.pickAt = true, false, false, 0
	a.bars = slices.Clone(r.full[:r.cut+1])
	a.markBarsChanged(0)
	r.sim.mark("", a.bars[len(a.bars)-1].C)
	a.view.offset, a.scale = a.home(), prices{}
	for _, pv := range a.paneViews {
		pv.scale = prices{}
	}
	a.creating = nil
	if r.step != "" { // the smaller bars from the new cut on
		a.loadSubSteps()
	}
}

// carriedReplay is the replay kept on switching to bars of iv: its paper
// account, its step while still smaller than iv, and where it had got to.
func (a *application) carriedReplay(iv string) replayState {
	r := &a.replay
	p := a.replayPoint()
	step := r.step
	s, ok := intervalOf(step)
	if to, _ := intervalOf(iv); !ok || !formsBars(s.ms, to.ms) {
		step = ""
	}
	return replayState{active: true, sim: r.sim, step: step, stepGen: r.stepGen + 1, pending: p}
}

// formsBars is whether bars step ms long make whole ones of ms: 5 minutes are
// not made of 3, one of which goes on into the next 5.
func formsBars(step, ms int64) bool { return step < ms && ms%step == 0 }

// replayPoint is where the replay has got to, for another timeframe of its
// market to be cut at: the end of the newest bar shown, and the bars it
// stepped by, those after it too, to form the bar that time falls inside.
func (a *application) replayPoint() *replayPending {
	r := &a.replay
	if r.pending != nil {
		return r.pending
	}
	p := &replayPending{at: a.replayEndAt(), bars: r.full, step: a.interval}
	if r.subbed() { // the chart's bars up to the smaller ones
		first := sort.Search(len(r.full), func(i int) bool { return r.full[i].T >= r.sub[0].T })
		p.bars, p.step = append(slices.Clone(r.full[:first]), r.sub...), r.step
	}
	if p.step == intradayKey {
		p.step = "1m"
	}
	return p
}

// syncReplays has every chart of the layout showing the market of a chart
// replaying follow its replay, cut where it has got to, as though switched
// to its own timeframe there (followReplay); a chart no longer showing it,
// hidden by the layout, or whose lead has ended, goes back to its bars as
// they are. Charts of other markets follow the first replay, at its time,
// unless the layout has them keep to themselves. It converges: run after
// anything that moves a replay or changes the charts.
func (a *application) syncReplays() {
	shown := a.cells[:a.shownCells()]
	leads := map[string]*cell{}
	var first *cell // the one charts of other markets follow
	for _, c := range shown {
		if c.replay.active && c.replay.lead == nil && leads[c.symbol] == nil {
			leads[c.symbol] = c
			if first == nil && !a.set.Sync.OwnReplay {
				first = c
			}
		}
	}
	points := map[*cell]*replayPending{}
	for _, lead := range leads {
		a.on(lead, func() { points[lead] = a.replayPoint() })
	}
	for _, c := range a.cells { // another tab's or window's have replays of their own
		lead := leads[c.symbol]
		if lead == nil {
			lead = first
		}
		if lead == c || !slices.Contains(shown, c) {
			lead = nil
		}
		// A replay of its own; picking one, it goes along with another
		// market's that has started meanwhile.
		if c.replay.lead == nil && (c.replay.active || c.replay.picking && (lead == nil || lead.symbol == c.symbol)) {
			continue
		}
		switch {
		case lead != nil:
			p := points[lead]
			if lead.symbol != c.symbol {
				p = p.forOther()
			}
			a.on(c, func() { a.followReplay(lead, p) })
		case c.replay.lead != nil:
			a.on(c, a.leaveReplay)
		}
	}
}

// joinReplays leaves one replay for all the layout's charts to follow, as
// the layout has just come to sync them: the active chart's, else the first.
func (a *application) joinReplays() {
	if !a.set.Sync.OwnReplay {
		var lead *cell
		shown := a.cells[:a.shownCells()]
		for _, c := range append([]*cell{a.activeCell()}, shown...) {
			switch own := c.replay.active && c.replay.lead == nil; {
			case !own || c == lead:
			case lead == nil:
				lead = c
			default:
				a.on(c, a.leaveReplay)
			}
		}
	}
	a.syncReplays()
	a.publishUI()
}

// leadName names the chart whose replay this one follows: its timeframe,
// after its market if that is another.
func (a *application) leadName() string {
	lead := a.replay.lead
	iv, _ := intervalOf(lead.interval)
	if lead.symbol == a.symbol {
		return iv.name()
	}
	return a.compareDisplayName(lead.symbol) + " " + iv.name()
}

// followReplay cuts the chart where lead's replay has got to, p: it shows
// none of its bars after that time, the one it falls inside formed from
// lead's bars so far, if of the same market. Its view, once following,
// stays where it is.
func (a *application) followReplay(lead *cell, p *replayPending) {
	r := &a.replay
	fresh := r.lead != lead
	if fresh {
		if r.active { // it followed another
			a.leaveReplay()
		}
		*r = replayState{active: true, full: a.bars, lead: lead}
		a.creating, a.drag = nil, dragNone
	}
	v, sc := a.view, a.scale
	r.pending = p
	a.restoreReplay()
	if !fresh {
		a.view, a.scale = v, sc
	}
	a.cell.repaintData()
}

// replayHistoryBars is how far, in bars, the replay asks for page by page
// to reach where it had got to in a timeframe switched to. Further off, it
// takes a page around that time.
const replayHistoryBars = 20 * fullPageBars

// resumeReplay takes the bars just come for a timeframe switched to as the
// replay's, to cut where it had got to.
func (a *application) resumeReplay() {
	if a.replay.restoring() {
		a.replay.full, a.bars = a.bars, nil
		a.restoreReplay()
	}
}

// restoreReplay cuts the bars of a timeframe switched to where the replay
// had got to, once they reach back that far, asking for the pages before
// them till they do. The bar that time falls inside forms from the bars
// stepped by before, as far as they had gone, stepping on by them; with
// none smaller to form it, the cut is the bar before. A market whose bars
// do not reach back ends the replay and says so.
func (a *application) restoreReplay() {
	r := &a.replay
	p := r.pending
	if !r.restoring() || len(r.full) == 0 {
		return
	}
	if r.ahead != nil && p.at > r.ahead[0].T {
		r.full, r.ahead, r.newer, a.atStart = r.ahead, nil, false, false
	}
	far := replayHistoryBars * a.intervalMs()
	switch {
	case p.at <= r.full[0].T && !a.atStart:
		a.replayOlder(r.full[0].T-p.at > far)
		return
	case r.ahead != nil && p.at-r.upTo > far:
		a.replayOlder(true)
		return
	case r.ahead != nil && p.at > r.upTo:
		a.replayNewer()
		return
	}
	i := sort.Search(len(r.full), func(i int) bool { return r.full[i].T >= p.at }) - 1
	defer func() {
		if r.restoring() {
			return
		}
		if r.lead == nil { // the charts following go along
			a.syncReplays()
		}
		a.historyChanged() // the cut may be near the first bar
		a.replayAhead()
	}()
	var sub []market.Bar
	subCut := 0
	if i >= 0 {
		next := int64(math.MaxInt64)
		if i+1 < len(r.full) {
			next = r.full[i+1].T
		} else if r.ahead != nil {
			next = r.upTo + 1
		}
		from := sort.Search(len(p.bars), func(j int) bool { return p.bars[j].T >= r.full[i].T })
		after := sort.Search(len(p.bars), func(j int) bool { return p.bars[j].T >= p.at })
		s, ok := intervalOf(p.step)
		finer := ok && formsBars(s.ms, a.intervalMs())
		switch {
		case p.other:
			j, m := i, p.moment()
			for i >= 0 && !m.closed(r.full[i], next, a.interval) {
				next = r.full[i].T
				i--
			}
			if finer && i == j-1 && r.lead != nil {
				if sub = a.ownForming(r.full[j].T, p, s.ms); sub != nil {
					i, subCut = j, len(sub)-1
				}
			}
		case after == len(p.bars) || p.bars[after].T >= next: // bar i had ended
		case finer && after > from:
			sub, subCut = slices.Clone(p.bars[from:]), after-1-from
		default:
			i--
		}
	}
	if i < 0 && !a.atStart {
		a.replayOlder(false)
		return
	}
	if i < 0 || len(r.full) < 2 {
		a.replayUnreached(nil)
		return
	}
	r.pending = nil
	r.cut, r.blind = i, false
	r.sub, r.subCut = nil, 0
	a.bars = slices.Clone(r.full[:i+1])
	if sub != nil {
		r.sub, r.subCut = sub, subCut
		if r.lead == nil { // one following steps by nothing: its lead's steps cut it
			r.step = p.step
		}
		a.showSub()
	}
	r.sim.mark("", a.bars[len(a.bars)-1].C)
	a.view.offset, a.scale = a.home(), prices{}
	for _, pv := range a.paneViews {
		pv.scale = prices{}
	}
	if r.step != "" && sub == nil {
		a.loadSubSteps()
	}
}

// replayUnreached ends a replay whose time the bars of a timeframe switched
// to do not reach, for err or for there being none, and says so. A chart
// following shows none of its bars rather than those after that time.
func (a *application) replayUnreached(err error) {
	r := &a.replay
	r.pending = nil
	if r.lead != nil {
		switch {
		case r.blind:
		case err != nil:
			a.notify(lang.F("取不到回放到的那段 K 线，同步回放时不显示：%s", shorten(errText(err), 160)), "")
		default:
			a.notify(lang.T("这个周期取不到回放到的那段 K 线，同步回放时不显示"), "")
		}
		r.blind, a.bars = true, nil
		return
	}
	if err != nil {
		a.notify(lang.F("取不到回放到的那段 K 线，已退出回放：%s", shorten(errText(err), 160)), "")
	} else {
		a.notify(lang.T("这个周期取不到回放到的那段 K 线，已退出回放"), "")
	}
	a.exitReplay()
}

// replayOlder asks for the page before the bars of a timeframe switched to,
// which do not reach back to where the replay had got to, or, to jump, for
// the page around that time. The chart shows none of them meanwhile: they
// had not happened yet. With a page on its way already, that one is waited
// for.
func (a *application) replayOlder(jump bool) {
	a.bars = nil
	if a.older {
		return
	}
	a.older = true
	first := a.replay.full[0].T
	end := first - 1
	if jump {
		end = a.replay.pending.at + fullPageBars/2*a.intervalMs()
	}
	c, ctx, gen, sym, iv, feed := a.cell, a.ctx, a.gen, a.symbol, a.interval, a.barFeed(a.symbol)
	a.spawn(func() {
		got, err := feed.Klines(ctx, sym, iv, end, fullPageBars)
		got = got[:sort.Search(len(got), func(i int) bool { return got[i].T > end })]
		a.postStream(sym, c, func() {
			if gen != c.gen {
				return
			}
			a.on(c, func() {
				a.older = false
				switch r := &a.replay; {
				case !r.restoring(): // left meanwhile
				case r.full[0].T != first:
					a.restoreReplay()
				case jump:
					a.replayJumped(got, end, err)
				default:
					a.replayOlderCame(got, err)
				}
			})
		})
	})
}

// replayOlderCame puts the page before the bars of a timeframe switched to
// in front of them, and cuts them if they now reach back far enough. Only a
// page with none of them is the market's start: some feeds give fewer bars
// than asked for.
func (a *application) replayOlderCame(got []market.Bar, err error) {
	if err != nil && len(got) == 0 {
		a.replayUnreached(err)
		return
	}
	r := &a.replay
	a.atStart = len(got) == 0
	r.full = append(got, r.full...)
	if r.ahead == nil {
		a.feedPage = &feedPage{bars: r.full} // its own page now, as after olderCame
	}
	a.restoreReplay()
}

// replayJumped has the replay go on in got, the page around where it had
// got to, up to end, the market's newest bars kept ahead of it.
func (a *application) replayJumped(got []market.Bar, end int64, err error) {
	if len(got) == 0 {
		a.replayUnreached(err)
		return
	}
	r := &a.replay
	if r.ahead == nil {
		r.ahead = r.full
	}
	r.full, r.upTo, r.newer, a.atStart = got, end, false, false
	a.restoreReplay()
}

// replayAhead asks for the bars after those of a replay far back as its cut
// nears the last of them.
func (a *application) replayAhead() {
	r := &a.replay
	left := len(r.full) - 1 - r.cut
	if r.ahead == nil || r.picking || r.restoring() || left >= 200 || left > 0 && time.Since(a.olderFailed) < olderPause {
		return
	}
	a.replayNewer()
}

// replayNewer asks for the bars after those of a replay far back.
func (a *application) replayNewer() {
	r := &a.replay
	if r.newer {
		return
	}
	r.newer = true
	c, ctx, gen, sym, iv, ms, feed := a.cell, a.ctx, a.gen, a.symbol, a.interval, a.intervalMs(), a.barFeed(a.symbol)
	from, until := r.upTo, r.ahead[0].T
	a.spawn(func() {
		got, upTo, err := barsAfter(ctx, feed, sym, iv, ms, from, until)
		a.postStream(sym, c, func() {
			if gen != c.gen || c.replay.ahead == nil || c.replay.upTo != from {
				return
			}
			a.on(c, func() { a.replayNewerCame(got, upTo, err) })
		})
	})
}

// barsAfter is the page of sym's bars opening after from, and the time up
// to which it has them all, until at most. A stretch with none, a weekend
// or a halt, is crossed in widening steps, narrowed again where they pass
// more bars than a page holds.
func barsAfter(ctx context.Context, feed market.Feed, sym, iv string, ms, from, until int64) ([]market.Bar, int64, error) {
	page := func(end int64) (got []market.Bar, whole bool, err error) {
		got, err = feed.Klines(ctx, sym, iv, end, fullPageBars)
		if err != nil && len(got) == 0 {
			return nil, false, err
		}
		got = got[:sort.Search(len(got), func(i int) bool { return got[i].T > end })]
		n := sort.Search(len(got), func(i int) bool { return got[i].T > from })
		return got[n:], n > 0 || len(got) == 0, nil
	}
	const least = fullPageBars
	for step := int64(least); ; {
		end := min(from+step*ms, until)
		got, whole, err := page(end)
		switch {
		case err != nil:
			return nil, 0, err
		case len(got) == 0 && end < until:
			from, step = end, step*2
			continue
		case !whole && step > least:
			step /= 2
			continue
		}
		for !whole { // a feed of shorter pages
			var before []market.Bar
			if before, whole, err = page(got[0].T - 1); err != nil {
				return nil, 0, err
			}
			got = append(before, got...)
		}
		return got, end, nil
	}
}

// replayNewerCame puts the bars after those of a replay far back, all up to
// upTo, behind them, and the market's newest once they meet. Those that did
// not come stop a replay with none left to step to, saying why.
func (a *application) replayNewerCame(got []market.Bar, upTo int64, err error) {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	r.newer = false
	if err != nil {
		a.olderFailed = time.Now()
		switch {
		case r.restoring():
			a.replayUnreached(err)
		case r.lead == nil && r.cut == len(r.full)-1:
			r.playing = false
			a.notify(lang.F("取不到后面的 K 线，回放先停在这里：%s", shorten(errText(err), 160)), "")
		}
		return
	}
	n := len(r.full)
	r.full, r.upTo = append(r.full, got...), upTo
	if upTo >= r.ahead[0].T {
		r.full, _ = merge(r.full, r.ahead)
		r.ahead = nil
		a.feedPage = &feedPage{bars: r.full}
	}
	if r.picking { // every bar shows, those in sight staying
		a.bars = slices.Clone(r.full)
		a.view.offset -= float32(len(r.full) - n)
	}
	if r.restoring() {
		v, sc := a.view, a.scale
		a.restoreReplay()
		if r.lead != nil {
			a.view, a.scale = v, sc
		}
	}
}

// replayAt is the time of the replay's price now: the newest bar's open,
// or the newest smaller one's.
func (a *application) replayAt() int64 {
	r := &a.replay
	switch {
	case !r.active || r.cut >= len(r.full):
		return 0
	case r.subbed():
		return r.sub[r.subCut].T
	}
	return r.full[r.cut].T
}

// replayEndAt is the exclusive end time of the current replay bar (the next
// bar's open), so switching to a smaller timeframe includes all candles that
// make up the completed bar.
func (a *application) replayEndAt() int64 {
	r := &a.replay
	switch {
	case !r.active || r.cut >= len(r.full):
		return 0
	case r.subbed():
		if r.subCut+1 < len(r.sub) {
			return r.sub[r.subCut+1].T
		}
		if r.subCut > 0 {
			return r.sub[r.subCut].T + (r.sub[r.subCut].T - r.sub[r.subCut-1].T)
		}
		return r.sub[r.subCut].T + 1
	}
	if r.cut+1 < len(r.full) {
		return r.full[r.cut+1].T
	}
	if r.cut > 0 {
		return r.full[r.cut].T + (r.full[r.cut].T - r.full[r.cut-1].T)
	}
	return r.full[r.cut].T + 1
}

// firstCut is the furthest back the replay may step: to the bar holding the
// paper account's newest trade or order, which would not have happened yet
// before it.
func (r *replayState) firstCut() int {
	lock := r.sim.lockedAt()
	if lock == 0 {
		return 0
	}
	return max(sort.Search(len(r.full), func(i int) bool { return r.full[i].T > lock })-1, 0)
}

// replayStep shows by bars more, or fewer for a negative by; false where
// there are none. The paper account trades through each bar stepped to.
func (a *application) replayStep(by int) bool {
	if lead := a.replay.lead; lead != nil { // a chart following steps the replay it follows
		lead.replay.playing = false
		return a.onCell(lead, func() bool { return a.replayStep(by) })
	}
	defer func() { a.replayAhead(); a.syncReplays(); a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if !r.active || r.stepping || r.restoring() {
		return false
	}
	if r.subbed() {
		i := min(max(r.subCut+by, r.firstSub()), len(r.sub)-1)
		if i == r.subCut {
			if by > 0 && r.cut < len(r.full)-1 {
				a.loadSubSteps()
			}
			return false
		}
		for _, b := range r.sub[min(r.subCut+1, i+1) : i+1] {
			r.sim.onBar("", b)
		}
		r.subCut = i
		a.showSub()
		return true
	}
	cut := min(max(r.cut+by, r.firstCut()), len(r.full)-1)
	if cut == r.cut {
		return false
	}
	if cut > r.cut {
		for _, b := range r.full[r.cut+1 : cut+1] {
			r.sim.onBar("", b)
		}
		from := len(a.bars)
		a.bars = append(a.bars, r.full[r.cut+1:cut+1]...)
		a.markBarsChanged(from)
	} else {
		a.bars = a.bars[:cut+1]
		a.markBarsChanged(cut + 1)
	}
	r.cut = cut
	return true
}

// exitReplay shows the market as it is now, every bar that came meanwhile
// too, at the newest, on the charts following the replay as well. On one
// of those it leaves the replay it follows.
func (a *application) exitReplay() {
	if lead := a.replay.lead; lead != nil {
		a.on(lead, a.exitReplay)
		return
	}
	defer a.publishUI()
	a.leaveReplay()
	a.syncReplays()
}

// leaveReplay ends the chart's replay, or its following one, showing its
// bars as they are now.
func (a *application) leaveReplay() {
	r := &a.replay
	if r.active {
		if r.ahead != nil {
			a.atStart = false
		}
		a.bars = a.live()
		a.markBarsChanged(0)
		a.view.offset, a.scale = a.home(), prices{}
	}
	a.replay = replayState{}
	a.cell.repaintData()
}

// togglePlay plays the replay, or pauses it.
func (a *application) togglePlay(now time.Time) {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if r.playing {
		r.playing = false
		return
	}
	if r.atEnd() || r.restoring() {
		return
	}
	r.playing = true
	r.next = now.Add(time.Duration(float64(time.Second) / a.replayRate()))
	if a.chartContext != nil {
		a.playReplay()
	}
}

// playReplay steps a playing replay on when its time comes, and asks for
// a frame then.
func (a *application) playReplay() {
	c := a.chartContext
	cl := a.cell
	r := &a.replay
	if !r.playing {
		return
	}
	now := c.Now()
	if !now.Before(r.next) {
		a.replayStep(1)
		if r.atEnd() {
			r.playing = false
			a.notify(lang.T("已回放到最新 K 线"), "")
			return
		}
		if !r.playing { // the bars after did not come
			return
		}
		r.next = now.Add(time.Duration(float64(time.Second) / a.replayRate()))
	}
	deadline := r.next
	c.After(deadline.Sub(now), func() {
		if cl.replay.playing && cl.replay.next == deadline {
			a.on(cl, a.playReplay)
		}
	})
}

// replayButton, beside 警报, starts picking the bar to replay from, or
// leaves the replay.
func (a *application) replayButton(t *ui.Theme, k palette) {
	r := &a.replay
	none := len(a.live()) < 2
	tip := "回放：选一根K线，从那里一根根往后放"
	if r.active {
		tip = "退出回放"
	}
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row().Key("replay").Style(mygostyle.Height(28), mygostyle.Padding(0, pad), mygostyle.Gap(6), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4)).
		Label(lang.T("回放")).Tooltip(lang.T(tip))
	ink := t.Text
	if !none {
		b.Style(mygostyle.Cursor(mygostyle.CursorPointer))
	}
	switch {
	case none:
		ink = ink.Alpha(0.4)
	case r.picking || r.active:
		b.Style(mygostyle.Background(k.chosen))
		ink = k.accent
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		ui.Icon(replayIcon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(ink))
		if a.bar.fold < foldWords {
			fixedText(ui.Span{Text: lang.T("回放"), Style: mygostyle.Of(mygostyle.FontSize(13.5), mygostyle.FontWeight(500), mygostyle.TextColor(ink))})
		}
	})
	b.OnClick(func() {
		if none {
			return
		}
		switch {
		case r.picking:
			a.cancelPicking()
		case r.active:
			a.exitReplay()
		default:
			a.startPicking()
		}
	})
}

// drawPicking, while a bar is being picked, washes out the bars past the
// one under the pointer, or the one a finger marked, as they would be
// hidden, and marks the cut with a line down the chart and, on the time
// axis, its time by a pair of scissors.
func (a *application) drawPicking(p *ui.Painter, plot ui.Rect, bottom float32, v view, k palette, size float32, hx, hy float32, over bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if !a.replay.picking || n < 2 {
		return
	}
	i, ok := a.replay.pickedBar(bars)
	if !a.mobile {
		if ok = over && hx >= 0 && hx < plot.W && hy >= 0 && plot.Y+hy < bottom; ok {
			i = min(a.hoverBar(hx, hy, over), n-2)
		}
	}
	if !ok {
		return
	}
	x := plot.X + v.x(i, plot.W, n)
	edge := max(x+v.spacing/2, plot.X) // a marked bar may be panned out of sight
	if edge < plot.X+plot.W {
		bg := a.set.Chart.Background.or(k.bg)
		p.Fill(ui.Rect{X: edge, Y: plot.Y, W: plot.X + plot.W - edge, H: bottom - plot.Y}, bg.Alpha(0.65), 0)
	}
	if x < plot.X || x > plot.X+plot.W {
		return
	}
	p.Line(x, plot.Y, x, bottom, 1.5, k.accent)
	ts := span(a.set.Chart.crossTime(bars[i].T, a.intervalMs()), size+0.5, onColor(k.accent), 0)

	w, _ := paintTextSize(p, 0, ts)
	tw := w + 16 + 18 // the time and the scissors before it
	bx := min(max(x-tw/2, plot.X), plot.X+plot.W-tw)
	p.Fill(ui.Rect{X: bx, Y: bottom + 3, W: tw, H: timeH - 6}, k.accent, 2)
	scissors(p, bx+12, bottom+timeH/2, onColor(k.accent))
	label(p, bx+26, bottom+timeH/2, ts, alignStart)
}

// scissors draws a small pair of scissors centered on x, y.
func scissors(p *ui.Painter, x, y float32, c mygostyle.Color) {
	p.Border(ui.Rect{X: x - 5, Y: y - 5, W: 4, H: 4}, c, 1.2, 2)
	p.Border(ui.Rect{X: x - 5, Y: y + 1, W: 4, H: 4}, c, 1.2, 2)
	strokeLine(p, x-1.3, y-1.5, x+5, y+4, 1.2, c, lineSolid) // Line draws no slant
	strokeLine(p, x-1.3, y+1.5, x+5, y-4, 1.2, c, lineSolid)
}

// replayTransport is what the replay's bar shows of the chart cl, for the
// bar to be built again as it changes.
type replayTransport struct {
	active, playing, picking, marked, stepping, atStart, atEnd bool
	step                                                       string
	speed                                                      float64
	cl, lead                                                   *cell
}

func (a *application) replayTransport(cl *cell) replayTransport {
	r := &cl.replay
	if r.lead != nil { // its bar's buttons are of the replay it follows
		r = &r.lead.replay
	}
	return replayTransport{r.active, r.playing, r.picking, r.pickAt != 0, r.stepping || r.restoring(), r.active && r.atStart(), r.active && r.atEnd(), r.step, a.replayRate(), cl, cl.replay.lead}
}

// phoneReplayBar docks the active chart's replay under a phone's charts:
// floating over them, as the desktop's, it would cover too many candles.
func (a *application) phoneReplayBar(t *ui.Theme, k palette) {
	state := modelValue(a, func() replayTransport { return a.replayTransport(a.activeCell()) })
	ui.DynamicOn(state.Get, func(s replayTransport) {
		if s.active || s.picking {
			a.on(s.cl, func() { a.phoneReplayControls(t, k) })
		}
	})
}

// phoneReplayControls is the replay's bar on a phone, its buttons a
// finger's size: the steps over the paper trades on a phone held upright,
// beside them on its side.
func (a *application) phoneReplayControls(t *ui.Theme, k palette) {
	c := ui.Current()
	owner := a.cell
	r := &a.replay
	row := func(build func()) {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(build)
	}
	button := func(key, label string, icon *ui.SVG, off bool, do func()) {
		b := a.replayIconButton(t, k, key, label, label, icon, off, false).Style(mygostyle.Grow(1), mygostyle.MinWidth(40), mygostyle.Height(44))
		b.OnClick(func() { a.on(owner, do) })
	}
	text := func(s string) {
		ui.Text(s).Style(mygostyle.FontSize(14), mygostyle.SingleLine(true), mygostyle.Grow(1), mygostyle.MinWidth(0))
	}
	cutIcon := func(icon *ui.SVG) {
		ui.Icon(icon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.NoShrink(true), mygostyle.TextColor(k.accent), mygostyle.Margin(0, 4))
	}
	ui.Column().Key("replay-bar").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(4, 8), mygostyle.Gap(4), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Label(lang.T("回放控制")).Children(func() {
		if lead := r.lead; lead != nil {
			lr := &lead.replay
			row(func() {
				cutIcon(replayIcon)
				text(lang.F("跟随 %s 图表回放", a.leadName()))
				step := a.replayIconButton(t, k, "replay-follow-step", "同步步进", "同步步进", stepIcon, lr.atEnd() || lr.stepping || lr.restoring(), false).Style(mygostyle.Width(44), mygostyle.Height(44))
				step.OnClick(func() {
					a.on(lead, func() {
						lr.playing = false
						a.replayStep(1)
					})
				})
				exit := a.replayIconButton(t, k, "replay-follow-exit", "退出同步回放", "退出同步回放", clearIcon, false, false).Style(mygostyle.Width(44), mygostyle.Height(44))
				exit.OnClick(func() { a.on(owner, a.exitReplay) })
			})
			return
		}
		if r.picking {
			row(func() {
				cutIcon(scissorIcon)
				text(lang.T("点一下 K 线选起点"))
				ui.Button(lang.T("取消")).Key("replay-cancel").Label(lang.T("取消选择回放起点")).Style(mygostyle.Height(40), mygostyle.NoShrink(true)).OnClick(func() {
					a.on(owner, a.cancelPicking)
				})
				ui.PrimaryButton(lang.T("开始回放")).Key("replay-start").Label(lang.T("开始回放")).Disabled(r.pickAt == 0).Style(mygostyle.Height(40), mygostyle.NoShrink(true)).OnClick(func() {
					a.on(owner, a.cutPicked)
				})
			})
			return
		}
		busy := r.stepping || r.restoring()
		steps := func() {
			button("replay-cut", "切到此处", scissorIcon, false, a.startPicking)
			button("replay-back", "退一步", backIcon, r.atStart() || busy, func() {
				r.playing = false
				a.replayStep(-1)
			})
			playLabel, icon := "播放", playIcon
			if r.playing {
				playLabel, icon = "暂停", pauseIcon
			}
			button("replay-play", playLabel, icon, !r.playing && (r.atEnd() || busy), func() { a.togglePlay(c.Now()) })
			button("replay-step", "步进", stepIcon, r.atEnd() || busy, func() {
				r.playing = false
				a.replayStep(1)
			})
			a.speedButton(t, k, false).Style(mygostyle.Grow(1), mygostyle.MinWidth(40), mygostyle.Height(44))
			a.stepButton(t, k, false).Style(mygostyle.Grow(1), mygostyle.MinWidth(40), mygostyle.Height(44))
			progress := modelValue(a, func() string { return fmt.Sprintf("%d/%d", r.cut+1, len(r.full)) })
			ui.Text(progress).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.FontFeatures("tnum"), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
			button("replay-exit", "退出回放", clearIcon, false, a.exitReplay)
		}
		trades := func() { a.replayTradeControls(t, k, false, false) }
		if a.winW >= phoneSide {
			row(func() { steps(); replayDivider(k, false); trades() })
			return
		}
		row(steps)
		row(trades)
	})
}

// replayBar floats over the chart's bottom while picking or replaying: what
// to do while picking; the replay's steps, speed and progress, and the way
// out of it, while replaying.
func (a *application) replayBar(t *ui.Theme, k palette, width float32) {
	owner := a.cell
	c := ui.Current()
	r := &a.replay
	if !r.picking && !r.active {
		return
	}
	if r.lead != nil {
		a.followBar(t, k)
		return
	}
	a.floatingBar(t, k, "replay", &a.set.ReplayBarX, &a.set.ReplayBarY, lang.T("拖动回放控制栏"), func(grip func()) {
		ui.Row().Key("replay-bar").Style(mygostyle.Height(40), mygostyle.Padding(0, 6), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("回放控制")).Children(func() {
			grip()
			if r.picking {
				ui.Icon(scissorIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(k.accent), mygostyle.Margin(mygostyle.Pad(0, 4, 0, 6).Logical()))
				said := "点击一根 K 线开始回放"
				if a.mobile {
					said = "点一下 K 线选起点"
				}
				ui.Text(lang.T(said)).Style(mygostyle.FontSize(13), mygostyle.SingleLine(true), mygostyle.Margin(mygostyle.Pad(0, 8, 0, 0).Logical()))
				ui.Button(lang.T("取消")).Key("replay-cancel").Label(lang.T("取消选择回放起点")).OnClick(func() {
					a.on(owner, a.cancelPicking)
				})
				if a.mobile {
					ui.PrimaryButton(lang.T("开始回放")).Key("replay-start").Label(lang.T("开始回放")).Disabled(r.pickAt == 0).Style(mygostyle.Margin(0, 4)).OnClick(func() {
						a.on(owner, a.cutPicked)
					})
				}
				return
			}
			compact := width < 760
			tight := width < 540
			a.replayTextButton(t, k, "replay-cut", "切到此处", "重新选一根K线开始回放", scissorIcon, compact, a.startPicking)
			replayDivider(k, compact)
			busy := r.stepping || r.restoring()
			a.replayIconButton(t, k, "replay-back", "退一步", withKey(lang.T("退一步"), keyReplayBack.String()), backIcon, r.atStart() || busy, tight).OnClick(func() {
				r.playing = false
				a.replayStep(-1)
			})
			playLabel, icon := "播放", playIcon
			if r.playing {
				playLabel, icon = "暂停", pauseIcon
			}
			a.replayIconButton(t, k, "replay-play", playLabel, playLabel, icon, !r.playing && (r.atEnd() || busy), tight).OnClick(func() {
				a.togglePlay(c.Now())
			})
			a.replayIconButton(t, k, "replay-step", "步进", withKey(lang.T("步进"), keyReplayStep.String()), stepIcon, r.atEnd() || busy, tight).OnClick(func() {
				r.playing = false
				a.replayStep(1)
			})
			replayDivider(k, compact)
			a.speedButton(t, k, tight)
			a.stepButton(t, k, tight)
			if !tight {
				progress := modelValue(a, func() string { return fmt.Sprintf("%d/%d", r.cut+1, len(r.full)) })
				progMargin := float32(8)
				if compact {
					progMargin = 4
				}
				ui.Text(progress).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.FontFeatures("tnum"), mygostyle.SingleLine(true), mygostyle.Margin(0, progMargin)).Tooltip(lang.T("回放到第几根 / 一共几根"))
			}
			replayDivider(k, compact)
			a.replayTradeControls(t, k, compact, tight)
			replayDivider(k, compact)
			a.replayTextButton(t, k, "replay-exit", "退出回放", "退出回放，回到实时行情", clearIcon, compact, a.exitReplay)
		})
	})
}

// followBar is the replay's bar on a chart following another's: whose
// replay it follows, a step on and the way out, both of that replay.
func (a *application) followBar(t *ui.Theme, k palette) {
	lead := a.replay.lead
	a.floatingBar(t, k, "replay", &a.set.ReplayBarX, &a.set.ReplayBarY, lang.T("拖动回放控制栏"), func(grip func()) {
		ui.Row().Key("replay-follow-bar").Style(mygostyle.Height(40), mygostyle.Padding(0, 6), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("同步回放")).Children(func() {
			grip()
			ui.Icon(replayIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(k.accent), mygostyle.Margin(mygostyle.Pad(0, 4, 0, 6).Logical()))
			ui.Text(lang.F("跟随 %s 图表回放", a.leadName())).Style(mygostyle.FontSize(13), mygostyle.SingleLine(true), mygostyle.Margin(mygostyle.Pad(0, 8, 0, 0).Logical()))
			lr := &lead.replay
			a.replayIconButton(t, k, "replay-follow-step", "同步步进", withKey(lang.T("让正在回放的图表步进"), keyReplayStep.String()), stepIcon, lr.atEnd() || lr.stepping || lr.restoring(), false).OnClick(func() {
				a.on(lead, func() {
					lr.playing = false
					a.replayStep(1)
				})
			})
			replayDivider(k, false)
			a.replayTextButton(t, k, "replay-follow-exit", "退出同步回放", "退出回放，同步的图表一起回到实时行情", clearIcon, false, a.exitReplay)
		})
	})
}

func replayDivider(k palette, compact bool) {
	m := float32(4)
	if compact {
		m = 2
	}
	ui.Box().Style(mygostyle.Width(1), mygostyle.Height(20), mygostyle.NoShrink(true), mygostyle.Margin(0, m), mygostyle.Background(k.line))
}

// replayIconButton is a step of the replay's bar; it reports a click, none
// while it is off.
func (a *application) replayIconButton(t *ui.Theme, k palette, key, label, tip string, icon *ui.SVG, off, tight bool) ui.Element {
	w := float32(30)
	if tight {
		w = 26
	}
	b := ui.ButtonBase().Key(key).Style(mygostyle.Width(w), mygostyle.Height(30), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6)).Label(lang.T(label)).Tooltip(lang.T(tip))
	ink := t.Text
	switch {
	case off:
		b.Disabled(true)
		ink = t.TextMuted.Alpha(0.5)
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	if !off {
		b.Style(mygostyle.Cursor(mygostyle.CursorPointer))
	}
	return b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(ink))
	})
}

// replayTextButton is an icon and its word on the replay's bar, collapsing to
// icon-only when compact so the bar fits narrow charts without clipping.
func (a *application) replayTextButton(t *ui.Theme, k palette, key, label, tip string, icon *ui.SVG, compact bool, do func()) {
	owner := a.cell
	b := ui.Row().Key(key).Style(mygostyle.Height(30), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(label)).Tooltip(lang.T(tip))
	if compact {
		b.Style(mygostyle.Width(26))
	} else {
		b.Style(mygostyle.Padding(mygostyle.Pad(0, 10, 0, 8).Logical()), mygostyle.Gap(6))
	}
	b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.Text))
		if !compact {
			fixedText(ui.Span{Text: lang.T(label), Style: mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text))})
		}
	})
	b.OnClick(func() {
		a.on(owner, do)
		a.publishUI()
	})
}

// speedButton shows the replay's speed, and a menu of the speeds.
func (a *application) speedButton(t *ui.Theme, k palette, tight bool) ui.Element {
	c := ui.Current()
	r := &a.replay
	padX := float32(8)
	if tight {
		padX = 5
	}
	b := ui.ButtonBase().Key("replay-speed").Style(mygostyle.Height(30), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("回放速度")).Tooltip(lang.T("回放速度：每秒几根K线"))
	switch {
	case r.menu:
		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		fixedText(ui.Span{Text: speedText(a.replayRate()), Style: mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.FontFeatures("tnum"))})
	})
	b.OnClick(func() {
		a.setPopup(&r.menu, !r.menu)
	})
	a.popover(b, a.popup(&r.menu), func(panel ui.Element, m *menuKeys) {
		ui.Column().Style(mygostyle.Width(96), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, s := range replaySpeeds {
				row := m.row(ui.Row().Key("replay-speed-"+speedText(s)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(speedText(s)))
				if a.phone {
					row.Style(mygostyle.Height(40))
				}
				ink := t.Text
				switch {
				case s == a.replayRate():
					row.Style(mygostyle.Background(k.chosen))
					ink = k.accent
				default:
					row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				}
				row.Children(func() {
					ui.Text(speedText(s)).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.Grow(1), mygostyle.SingleLine(true))
					if s == a.replayRate() {
						ui.Icon(checkIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(ink))
					}
				})
				row.OnClick(func() {
					a.set.ReplaySpeed, r.menu = s, false
					a.save()
					if r.playing { // the next step at the new speed
						r.next = c.Now().Add(time.Duration(float64(time.Second) / a.replayRate()))
						a.playReplay()
					}
				})
			}
		})
	})
	return b
}

func speedText(s float64) string { return strconv.FormatFloat(s, 'f', -1, 64) + "x" }

// replayShortcuts: Escape stops picking; Shift+→ steps the replay on and
// Shift+← back.
func (a *application) replayShortcuts() {
	if a.modalOpen() || a.typing() {
		return
	}
	r := &a.replay
	if r.picking {
		keyPickCancel.on(a.cancelPicking)
	}
	if r.active && !r.picking {
		keyReplayStep.on(func() {
			r.playing = false
			a.replayStep(1)
		})
		keyReplayBack.on(func() {
			r.playing = false
			a.replayStep(-1)
		})
	}
}
