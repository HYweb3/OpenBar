package main

import (
	"fmt"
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
}

// replayRate is the replay's bars a second, as last picked.
func (a *application) replayRate() float64 {
	if a.set.ReplaySpeed > 0 {
		return a.set.ReplaySpeed
	}
	return 1
}

// live is the cell's bars as the market has them: behind the cut in a
// replay.
func (c *cell) live() []market.Bar {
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
	if len(a.live()) < 2 {
		return
	}
	a.clearRuler()
	a.tool, a.creating, a.textMenu, a.brushMenu, a.fibMenu = "", nil, false, false, false
	r.picking, r.playing, r.menu = true, false, false
	if r.active { // the bars past the cut come back to pick from, those in sight staying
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

// cutAt starts the replay at bar i of those shown, a bar before the newest
// at most, so that there is one to step to.
func (a *application) cutAt(i int) {
	defer func() { a.cell.repaintData(); a.publishUI() }()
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
	r.active, r.picking, r.playing = true, false, false
	a.bars = slices.Clone(r.full[:r.cut+1])
	a.markBarsChanged(0)
	r.sim.mark(a.bars[len(a.bars)-1].C)
	a.view.offset, a.scale = a.home(), prices{}
	for _, pv := range a.paneViews {
		pv.scale = prices{}
	}
	a.creating = nil
	if r.step != "" { // the smaller bars from the new cut on
		a.loadSubSteps()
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
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if !r.active || r.stepping {
		return false
	}
	if r.subbed() {
		i := min(max(r.subCut+by, r.firstSub()), len(r.sub)-1)
		if i == r.subCut {
			return false
		}
		for _, b := range r.sub[min(r.subCut+1, i+1) : i+1] {
			r.sim.onBar(b)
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
			r.sim.onBar(b)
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
// too, at the newest.
func (a *application) exitReplay() {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if r.active {
		a.bars = r.full
		a.markBarsChanged(0)
		a.view.offset, a.scale = a.home(), prices{}
	}
	a.replay = replayState{}
}

// togglePlay plays the replay, or pauses it.
func (a *application) togglePlay(now time.Time) {
	defer func() { a.cell.repaintData(); a.publishUI() }()
	r := &a.replay
	if r.playing {
		r.playing = false
		return
	}
	if r.atEnd() {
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
		if !a.replayStep(1) || r.atEnd() {
			r.playing = false
			a.notify(lang.T("已回放到最新 K 线"), "")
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
// one under the pointer, as they would be hidden, and marks the cut with a
// line down the chart and, on the time axis, its time by a pair of
// scissors.
func (a *application) drawPicking(p *ui.Painter, plot ui.Rect, bottom float32, v view, k palette, size float32, hx, hy float32, over bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if !a.replay.picking || n < 2 || !over || hx < 0 || hx >= plot.W || hy < 0 || plot.Y+hy >= bottom {
		return
	}
	i := min(a.hoverBar(hx, hy, over), n-2)
	x := plot.X + v.x(i, plot.W, n)
	edge := x + v.spacing/2
	if edge < plot.X+plot.W {
		bg := a.set.Chart.Background.or(k.bg)
		p.Fill(ui.Rect{X: edge, Y: plot.Y, W: plot.X + plot.W - edge, H: bottom - plot.Y}, bg.Alpha(0.65), 0)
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
	a.floatingBar(t, k, "replay", &a.set.ReplayBarX, &a.set.ReplayBarY, lang.T("拖动回放控制栏"), func(grip func()) {
		ui.Row().Key("replay-bar").Style(mygostyle.Height(40), mygostyle.Padding(0, 6), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center), mygostyle.Radius(8), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.25)})).Label(lang.T("回放控制")).Children(func() {
			grip()
			if r.picking {
				ui.Icon(scissorIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(k.accent), mygostyle.Margin(0, 4, 0, 6))
				ui.Text(lang.T("点击一根 K 线开始回放")).Style(mygostyle.FontSize(13), mygostyle.SingleLine(true), mygostyle.Margin(0, 8, 0, 0))
				ui.Button(lang.T("取消")).Key("replay-cancel").Label(lang.T("取消选择回放起点")).OnClick(func() {
					a.on(owner, a.cancelPicking)
				})
				return
			}
			compact := width < 760
			tight := width < 540
			a.replayTextButton(t, k, "replay-cut", "切到此处", "重新选一根K线开始回放", scissorIcon, compact, a.startPicking)
			replayDivider(k, compact)
			backOff := r.atStart() || r.stepping
			a.replayIconButton(t, k, "replay-back", "退一步", "退一步", backIcon, backOff, tight).OnClick(func() {
				r.playing = false
				a.replayStep(-1)
			})
			playLabel, icon := "播放", playIcon
			if r.playing {
				playLabel, icon = "暂停", pauseIcon
			}
			a.replayIconButton(t, k, "replay-play", playLabel, playLabel, icon, !r.playing && (r.atEnd() || r.stepping), tight).OnClick(func() {
				a.togglePlay(c.Now())
			})
			a.replayIconButton(t, k, "replay-step", "步进", "步进（Shift+→）", stepIcon, r.atEnd() || r.stepping, tight).OnClick(func() {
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
		b.Style(mygostyle.Padding(0, 10, 0, 8), mygostyle.Gap(6))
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
func (a *application) speedButton(t *ui.Theme, k palette, tight bool) {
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
	ui.Popover(b, a.popup(&r.menu), func(panel ui.Element) {
		ui.Column().Style(mygostyle.Width(96), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			for _, s := range replaySpeeds {
				row := ui.Row().Key("replay-speed-"+speedText(s)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.Padding(0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(speedText(s))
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
}

func speedText(s float64) string { return strconv.FormatFloat(s, 'f', -1, 64) + "x" }

// replayShortcuts: Escape stops picking; Shift+→ steps the replay on.
func (a *application) replayShortcuts() {
	if a.modalOpen() || a.typing() {
		return
	}
	r := &a.replay
	if r.picking {
		ui.Shortcut(0, ui.KeyEscape, a.cancelPicking)
	}
	if r.active && !r.picking {
		ui.Shortcut(ui.Shift, ui.KeyRight, func() {
			r.playing = false
			a.replayStep(1)
		})
	}
}
