package main

import (
	"context"
	"slices"
	"sort"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The replay can step by bars smaller than the chart's, as TradingView's
// replay does: on an hour chart, by 5 minutes, the hour forming as they
// come, its open the first's, its high and low theirs so far, its close
// the newest's. The paper account trades at those prices and through those
// bars, so an order can fill inside an hour.

// replaySteps are the bar sizes the replay may step by, those shorter than
// the chart's.
var replaySteps = []string{"1m", "5m", "15m", "1h", "4h", "1d"}

// replayStepPages is how many pages of a thousand smaller bars the replay
// asks for from its cut on.
const replayStepPages = 5

// subbed is whether the replay steps by bars smaller than the chart's.
func (r *replayState) subbed() bool { return len(r.sub) > 0 }

// stepOptions are the bar sizes the chart's replay may step by.
func (a *application) stepOptions() []string {
	var out []string
	for _, key := range replaySteps {
		if iv, ok := intervalOf(key); ok && formsBars(iv.ms, a.intervalMs()) {
			out = append(out, key)
		}
	}
	return out
}

// bucket is the chart's bar holding sub-bar i: the newest opening at or
// before it.
func (r *replayState) bucket(i int) int {
	t := r.sub[i].T
	return max(sort.Search(len(r.full), func(j int) bool { return r.full[j].T > t })-1, 0)
}

// developing is the chart's bar b as made by its sub-bars up to i.
func (r *replayState) developing(b, i int) market.Bar {
	j := sort.Search(len(r.sub), func(j int) bool { return r.sub[j].T >= r.full[b].T })
	out := market.Bar{T: r.full[b].T, O: r.sub[j].O, H: r.sub[j].H, L: r.sub[j].L}
	for _, s := range r.sub[j : i+1] {
		out.H, out.L, out.V = max(out.H, s.H), min(out.L, s.L), out.V+s.V
	}
	out.C = r.sub[i].C
	return out
}

// showSub shows the chart's bars up to the one sub-bar subCut is in, that
// one as far as it has formed.
func (a *application) showSub() {
	r := &a.replay
	b := r.bucket(r.subCut)
	dev := r.developing(b, r.subCut)
	if len(a.bars) == b+1 && r.cut == b {
		a.bars[b] = dev
		a.markBarsChanged(b)
	} else {
		a.bars = append(slices.Clone(r.full[:b]), dev)
		a.markBarsChanged(0)
	}
	r.cut = b
}

// firstSub is the furthest back the replay may step by sub-bars: to the one
// the paper account last acted at.
func (r *replayState) firstSub() int {
	lock := r.sim.lockedAt()
	return max(sort.Search(len(r.sub), func(i int) bool { return r.sub[i].T > lock })-1, 0)
}

// atEnd is whether the replay has nothing more to step to; atStart nothing
// before.
func (r *replayState) atEnd() bool {
	if r.ahead != nil || r.cut < len(r.full)-1 {
		return false
	}
	return !r.subbed() || r.subCut >= len(r.sub)-1
}

func (r *replayState) atStart() bool {
	if r.subbed() {
		return r.subCut <= r.firstSub()
	}
	return r.cut <= r.firstCut()
}

// setReplayStep has the replay step by bars of key, "" for the chart's.
func (a *application) setReplayStep(key string) {
	r := &a.replay
	r.stepMenu, r.playing = false, false
	if r.restoring() || key == r.step && (key == "" || r.subbed() || r.stepping) {
		return
	}
	a.leaveSubSteps()
	r.step = key
	if key != "" {
		a.loadSubSteps()
	}
	a.syncReplays()
}

// leaveSubSteps steps by the chart's bars again, the one forming shown
// whole, the paper account trading through the rest of it first.
func (a *application) leaveSubSteps() {
	r := &a.replay
	r.stepGen++
	r.stepping = false
	if !r.subbed() {
		return
	}
	b := r.bucket(r.subCut)
	for i := r.subCut + 1; i < len(r.sub) && r.bucket(i) == b; i++ {
		r.sim.onBar("", r.sub[i])
	}
	r.sub, r.subCut, r.cut = nil, 0, b
	a.bars = slices.Clone(r.full[:b+1])
	a.markBarsChanged(0)
}

// loadSubSteps asks for the replay's step's bars from its cut's bar on, a
// few thousand of them, and steps by them once they come.
func (a *application) loadSubSteps() {
	r := &a.replay
	iv, ok := intervalOf(r.step)
	if !ok || !r.active {
		return
	}
	r.stepGen++
	r.stepping = true
	gen, cell, sym, key := r.stepGen, a.cell, a.symbol, r.step
	from := r.full[r.cut].T
	until := r.full[len(r.full)-1].T + a.intervalMs()
	feed := a.barFeed(sym)
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		sub, _ := stepBars(ctx, feed, sym, key, iv.ms, from, until)
		a.post(func() {
			a.on(cell, func() {
				if r := &a.replay; r.active && r.stepGen == gen {
					a.startSubSteps(sub, from)
				}
			})
		})
	})
}

// stepBars are sym's bars of key opening in [from, until), paged forward
// from from, as many as replayStepPages pages hold, and the time it has them
// all up to.
func stepBars(ctx context.Context, feed market.Feed, sym, key string, ms, from, until int64) (out []market.Bar, upTo int64) {
	upTo = from
	for range replayStepPages {
		if upTo >= until {
			break
		}
		got, end, err := barsAfter(ctx, feed, sym, key, ms, upTo-1, until-1)
		if err != nil {
			break
		}
		out, upTo = append(out, got...), end+1
	}
	return out, upTo
}

// ownSteps are bars of a chart following another market's replay, of the size
// that one steps by: every one of step opening in [from, upTo).
type ownSteps struct {
	step       string
	from, upTo int64
	bars       []market.Bar
	asked      *int      // the asking under way, nil for none
	failed     time.Time // when one last did not bring those wanted
}

// ownForming is what the chart's bar opening at from is made of by the time
// p, a replay of another market, has got to: the chart's own bars of p's
// step, ms long, that had closed by then. It is nil with none, or while they
// are asked for, which has the charts follow again once they come.
func (a *application) ownForming(from int64, p *replayPending, ms int64) []market.Bar {
	r := &a.replay
	o := &r.own
	if o.step != p.step || from < o.from || p.at > o.upTo {
		a.loadOwnSteps(p.step, ms, from, p.at)
		return nil
	}
	i := firstBarAt(o.bars, from)
	n := i
	for n < len(o.bars) && o.bars[n].T+ms <= p.at {
		n++
	}
	if n == i {
		return nil
	}
	return slices.Clone(o.bars[i:n])
}

// loadOwnSteps asks for the chart's bars of step from from on, a few
// thousand of them, to reach at.
func (a *application) loadOwnSteps(step string, ms, from, at int64) {
	o := &a.replay.own
	if o.step == step && (o.asked != nil || time.Since(o.failed) < olderPause) {
		return
	}
	ask := new(int)
	if o.step != step {
		*o = ownSteps{step: step}
	}
	o.asked = ask
	cell, sym, iv, feed := a.cell, a.symbol, a.interval, a.barFeedFor(a.symbol, step)
	until := a.replay.full[len(a.replay.full)-1].T + a.intervalMs()
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		got, upTo := stepBars(ctx, feed, sym, step, ms, from, until)
		a.post(func() {
			o := &cell.replay.own
			if o.asked != ask || cell.symbol != sym || cell.interval != iv {
				return
			}
			o.asked = nil
			if len(got) == 0 || upTo < at {
				o.failed = time.Now()
			}
			if len(got) == 0 {
				return
			}
			o.from, o.upTo, o.bars = from, upTo, got
			a.on(cell, a.syncReplays)
			a.publishUI()
		})
	})
}

// startSubSteps steps the replay by sub, the bars asked for from the cut's
// bar, which opened at from, on: where it is now, that bar shown whole as
// its sub-bars make it. Stepping by such bars already, it goes on from the
// one it is at. With none for that bar, or after that one, the replay keeps
// to the chart's bars and says so.
func (a *application) startSubSteps(sub []market.Bar, from int64) {
	r := &a.replay
	r.stepping = false
	c := r.cut
	if r.subbed() && len(sub) > 0 && sub[len(sub)-1].T > r.sub[r.subCut].T {
		at := r.sub[r.subCut].T
		r.sub = append(slices.Clone(r.sub[:firstBarAt(r.sub, sub[0].T)]), sub...)
		r.subCut = firstBarAt(r.sub, at)
		return
	}
	if r.subbed() || r.full[c].T != from || len(sub) == 0 || c+1 < len(r.full) && sub[0].T >= r.full[c+1].T {
		a.leaveSubSteps()
		iv, _ := intervalOf(r.step)
		a.notify(lang.F("取不到这段时间的%s K 线，仍按图表周期回放", iv.name()), "")
		r.step = ""
		a.syncReplays()
		return
	}
	r.sub = sub
	r.subCut = len(sub) - 1
	if c+1 < len(r.full) {
		next := r.full[c+1].T
		r.subCut = sort.Search(len(sub), func(i int) bool { return sub[i].T >= next }) - 1
	}
	a.showSub()
	a.syncReplays()
}

// stepButton shows the bar size the replay steps by, and a menu of those
// it may: the chart's, and those shorter.
func (a *application) stepButton(t *ui.Theme, k palette, tight bool) ui.Element {
	r := &a.replay
	opts := a.stepOptions()
	if len(opts) == 0 {
		return ui.Element{}
	}
	text := lang.T("逐根")
	if iv, ok := intervalOf(r.step); ok {
		text = iv.name()
	}
	if r.stepping {
		text = "…"
	}
	padX := float32(8)
	if tight {
		padX = 5
	}
	b := ui.ButtonBase().Key("replay-step-size").Style(mygostyle.Height(30), mygostyle.Padding(0, padX, 0, padX), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("步进周期")).Tooltip(lang.T("每步走多长：可以比图表周期小，一根 K 线在回放里一点点长出来"))
	switch {
	case r.stepMenu:
		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		fixedText(ui.Span{Text: text, Style: mygostyle.Of(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))})
	})
	b.OnClick(func() {
		a.setPopup(&r.stepMenu, !r.stepMenu)
	})
	a.popover(b, a.popup(&r.stepMenu), func(panel ui.Element, m *menuKeys) {
		ui.Column().Style(mygostyle.Width(150), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			choice := func(key, text, step string) {
				row := m.row(paperChoice(t, k, key, text, r.step == step, false))
				if a.phone {
					row.Style(mygostyle.Height(40))
				}
				row.OnClick(func() { a.setReplayStep(step) })
			}
			choice("replay-step-chart", lang.T("逐根（图表周期）"), "")
			for _, key := range opts {
				iv, _ := intervalOf(key)
				choice("replay-step-"+key, iv.name(), key)
			}
		})
	})
	return b
}
