package main

import (
	"math"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A phone has no room for the desktop's columns: the chart and the watchlist
// each take the whole screen, behind tabs at its foot, as TradingView's app
// has them, and the dialogs cover it.
const (
	phoneSide  = 600 // a screen whose shorter side is under this is a phone's
	phoneHeadH = 52
	phoneRowH  = 40
	phoneTabH  = 52
	phoneWideH = 34 // the tabs' on a phone on its side, which has little height to give
)

// onPhone is whether a window of size on this device gets the phone's layout:
// not an iPad's, unless narrowed to a phone's width beside another app.
func (a *application) onPhone(size ui.Size) bool {
	return a.mobile && size.Width > 0 && min(size.Width, size.Height) < phoneSide
}

// phoneOneChart shows the active chart alone where the layout, a computer's,
// has several: there is no room for more. Its button shows them all.
func (a *application) phoneOneChart() {
	if a.phone && a.shownCells() > 1 {
		a.maxed = a.active
	}
}

// islandSide is where an iPhone on its side has its island or notch, unknown
// (0) elsewhere. The safe area does not tell: it is as wide on both sides.
type islandSide int

const (
	islandLeft islandSide = iota + 1
	islandRight
)

// phoneEdges are how far the chart goes on under the safe area at its sides.
type phoneEdges struct{ left, right float32 }

// chartEdges has the chart of a phone on its side reach the screen's edges:
// the bars go on under the island, but the price axis stays clear of it, and so
// where its side is not known. What reads or is tapped at the left stays inside.
// It is read as a signal is.
func (a *application) chartEdges(c *ui.Context) phoneEdges {
	size, in := c.Size().Get(), c.SafeArea().Get()
	if !a.phone || size.Width < phoneSide {
		return phoneEdges{}
	}
	e := phoneEdges{left: in.Left}
	if a.island == islandLeft {
		e.right = in.Right
	}
	return e
}

// phoneBar is a bar across a phone h high, its line from edge to edge and what
// is in it inside the safe area.
func phoneBar(h float32, line mygostyle.Attr) ui.Element {
	safe := ui.Current().SafeArea()
	return ui.Box().Style(mygostyle.Height(h), mygostyle.NoShrink(true), line, mygostyle.Dynamic(func() mygostyle.Attr {
		in := safe.Get()
		return mygostyle.Of(mygostyle.Margin(0, -in.Right, 0, -in.Left), mygostyle.Padding(0, in.Right, 0, in.Left))
	}))
}

func (a *application) phoneShell(sk skin, chart func()) {
	type screen struct{ watch, wide, draw bool }
	shown := modelValue(a, func() screen { return screen{a.phoneWatch, a.winW >= phoneSide, a.phoneDraw} })
	ui.DynamicOn(shown.Get, func(s screen) {
		if s.watch {
			sk.region(a.phoneWatchPage)
			return
		}
		sk.region(func(t *ui.Theme, k palette) { a.phoneHeader(t, k, s.wide) })
		chart()
		sk.region(a.phoneReplayBar)
		switch {
		case s.draw:
			sk.region(a.phoneDrawRow)
		case !s.wide: // turned on its side, the bar sizes go in the header
			sk.region(a.phoneIntervals)
		}
	})
	sk.region(a.phoneTabs)
}

// phoneHeader is the market and its price over the chart, with the chart's
// type and the indicators.
func (a *application) phoneHeader(t *ui.Theme, k palette, wide bool) {
	type head struct {
		symbol    string
		last, chg float64
		ok, moved bool
	}
	state := modelValue(a, func() head {
		last, _, chg, ok, moved := a.lastPrice()
		return head{a.symbol, last, chg, ok, moved}
	})
	phoneBar(phoneHeadH, mygostyle.Of(mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0))).Children(func() {
		ui.Row().Key("phone-head").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Padding(mygostyle.Pad(0, 4, 0, 8).Logical()), mygostyle.Align(mygostyle.Center)).Children(func() {
			b := ui.ButtonBase().Key("phone-symbol").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(phoneHeadH-6), mygostyle.Padding(0, 4), mygostyle.Radius(6)).Label(lang.T("切换品种"))
			b.OnClick(func() { a.openSymSearch("") })
			b.Children(func() {
				ui.DynamicOn(state.Get, func(h head) {
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
						a.symIcon(h.symbol, 28)
						ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(1)).Children(func() {
							base, _ := a.names(h.symbol)
							ui.Row().Style(mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(func() {
								ui.RichText(func() {
									ui.Text(base).Style(mygostyle.FontSize(16), mygostyle.FontWeight(700))
									ui.Text(a.after(h.symbol)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
								}).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
								ui.Icon(chevronIcon).Style(mygostyle.Width(9), mygostyle.Height(9), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(90))
							})
							if !h.ok {
								return
							}
							ink := t.TextMuted
							text := a.commaPrice(h.symbol, h.last)
							if h.moved {
								ink = k.move(h.chg)
								text += "  " + pctText(h.chg*100, 2)
							}
							ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
						})
					})
				})
			})
			if wide {
				a.intervalBar(t, k)
			}
			ui.DynamicOn(modelValue(a, func() string { return a.set.Chart.Type }).Get, func(string) { a.chartTypeButton(t, k) })
			a.indicatorsButton(t, k)
			more := ui.ButtonBase().Key("phone-more").Style(mygostyle.Width(36), mygostyle.Height(36), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6)).Label(lang.T("更多功能"))
			more.Children(func() {
				ui.Icon(phoneMoreIcon).Style(mygostyle.Width(20), mygostyle.Height(20), mygostyle.TextColor(t.Text))
			})
			more.PopoverMenuButton(a.menu(a.phoneMoreMenu))
			ui.Show(modelValue(a, a.hasGoogleAccount).Get, func() {
				a.accountButton(t, k)
			})
		})
	})
}

var phoneMoreIcon = svg("<circle cx='3' cy='8' r='1.3' fill='currentColor'/><circle cx='8' cy='8' r='1.3' fill='currentColor'/><circle cx='13' cy='8' r='1.3' fill='currentColor'/>")

// phoneMoreMenu is what a phone's header has no room to show: the desktop top
// bar's other tools.
func (a *application) phoneMoreMenu(m *ui.Menu) {
	m.Item(lang.T("画图")).OnClick(a.startPhoneDraw)
	m.Item(lang.T("价格警报")).OnClick(func() { a.openAlerts(0) })
	r := &a.replay
	replay := "回放"
	if r.active || r.picking {
		replay = "退出回放"
	}
	m.Item(lang.T(replay)).Disabled(len(a.live()) < 2).OnClick(func() {
		switch {
		case r.picking:
			a.cancelPicking()
		case r.active:
			a.exitReplay()
		default:
			a.startPicking()
		}
	})
	// One trade bar at a time: both lie along the chart's foot.
	m.Item(lang.T("模拟交易")).Checked(a.set.Paper.On).OnClick(func() {
		a.togglePaper()
		if a.set.Paper.On && a.realTrade.On {
			a.stopRealTrading()
		}
	})
	m.Item(lang.T("真实交易")).Checked(a.realTrade.On).OnClick(func() {
		a.toggleRealTrading()
		if a.realTrade.On && a.set.Paper.On {
			a.togglePaper()
		}
	})
}

// phoneIntervals is the row of bar sizes under the chart, within a thumb's reach.
// More than the screen is wide scroll sideways; fewer sit in the middle.
func (a *application) phoneIntervals(t *ui.Theme, k palette) {
	sizes := modelValue(a, func() [2]string { return [2]string{a.symbol, a.interval} })
	size := ui.Current().Size()
	ui.ScrollView().Key("phone-intervals").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(phoneRowH), mygostyle.NoShrink(true), mygostyle.Overflow(mygostyle.ScrollX), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Style(mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.MinWidth(func() float32 { return size.Get().Width }), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
			ui.DynamicOn(sizes.Get, func([2]string) { a.intervalBar(t, k) })
		})
	})
}

func (a *application) phoneWatchPage(t *ui.Theme, k palette) {
	ui.Column().Key("phone-watch").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Background(k.bg)).Children(func() {
		a.watchBarWith(t, k, func() {
			ui.Show(modelValue(a, a.hasGoogleAccount).Get, func() {
				a.accountButton(t, k)
			})
		})
		a.watchTable(t, k, func() float32 { return float32(math.Floor(float64(a.winW))) }, false)
		// The chart is not up to tell of an alert firing. noticeBar keeps
		// right of it clear for a price axis, which there is none of here.
		ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Bottom(0), mygostyle.Left(0), mygostyle.Right(-axisW)).PassThrough(true).Children(func() {
			a.noticeRegion(t, k)
		})
	})
}

func (a *application) phoneTabs(t *ui.Theme, k palette) {
	type look struct{ watch, wide bool }
	now := modelValue(a, func() look { return look{a.phoneWatch, a.winW >= phoneSide} })
	ui.DynamicOn(now.Get, func(l look) {
		watch, high, line := l.watch, float32(phoneTabH), ui.Column
		icon, size, gap := float32(22), float32(10), float32(3)
		if l.wide { // the names go beside the icons
			high, line = phoneWideH, ui.Row
			icon, size, gap = 18, 12, 6
		}
		phoneBar(high, mygostyle.Of(mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0))).Children(func() {
			ui.Row().Key("phone-tabs").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
				tab := func(key, label string, svg *ui.SVG, chosen bool, click func()) {
					ink := t.TextMuted
					if chosen {
						ink = k.accent
					}
					b := ui.ButtonBase().Key(key).Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill)).Label(lang.T(label)).AccessSelected(chosen)
					b.OnClick(click)
					b.Children(func() {
						line().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Gap(gap), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
							ui.Icon(svg).Style(mygostyle.Width(icon), mygostyle.Height(icon), mygostyle.TextColor(ink))
							ui.Text(lang.T(label)).Style(mygostyle.FontSize(size), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
						})
					})
				}
				tab("tab-watch", "自选", starIcon, watch, func() { a.showPhoneWatch(true) })
				tab("tab-chart", "图表", candleIcon, !watch, func() { a.showPhoneWatch(false) })
				tab("tab-settings", "设置", gearIcon, false, a.openSettings)
			})
		})
	})
}

func (a *application) showPhoneWatch(watch bool) {
	a.phoneWatch = watch
	a.publishUI()
}

// narrow is whether the window is as narrow as a phone held upright, where a
// form's controls take another line rather than run off the side.
func narrow() bool { return ui.Current().Size().Peek().Width < phoneSide }

// dialogSize sizes a dialog's panel w by h at most, inside the window's
// margins, its corners rounded by radius; on a phone it covers the screen.
func (a *application) dialogSize(panel ui.Element, size ui.Reader[ui.Size], w, h, radius float32) {
	side := func(most, have float32) float32 {
		if a.phone {
			return have
		}
		return min(most, have-48)
	}
	if a.phone {
		radius = 0
		// A dialog lies over the whole window, under the status bar, the home
		// indicator and the keyboard: its content keeps out from under them.
		safe := ui.Current().SafeArea()
		panel.Style(mygostyle.Dynamic(func() mygostyle.Attr {
			in := safe.Get()
			return mygostyle.Of(mygostyle.Padding(in.Top, in.Right, in.Bottom, in.Left))
		}))
	}
	panel.Style(mygostyle.Width(func() float32 { return side(w, size.Get().Width) }), mygostyle.Height(func() float32 { return side(h, size.Get().Height) }), mygostyle.Radius(radius))
}

// phoneDialogHeader is dialogHeader for a dialog covering a phone: its close
// button a finger's size, and nothing to drag it by.
func phoneDialogHeader(t *ui.Theme, k palette, title, closeLabel string, close func()) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(phoneHeadH), mygostyle.NoShrink(true), mygostyle.Padding(mygostyle.Pad(0, 6, 0, 16).Logical()), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T(title)).Style(mygostyle.FontSize(18), mygostyle.FontWeight(600), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
		x := ui.ButtonBase().Key(closeLabel).Style(mygostyle.Width(phoneRowH), mygostyle.Height(phoneRowH), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6)).Label(lang.T(closeLabel))
		x.Children(func() {
			ui.Icon(clearIcon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(t.TextMuted))
		}).OnClick(close)
	})
}

// phoneSegments is tradeSegments a finger's size, the choices sharing the
// width given.
func phoneSegments(t *ui.Theme, k palette, key string, opts []tradeOption, cur string, choose func(string)) {
	ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Padding(2), mygostyle.Gap(2), mygostyle.Radius(8), mygostyle.Background(k.field)).Children(func() {
		for _, o := range opts {
			b := ui.ButtonBase().Key(key+"-"+o.id).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(36), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6)).Label(o.label).AccessSelected(o.id == cur)
			ink, weight := t.TextMuted, mygostyle.Weight(500)
			if o.id == cur {
				b.Style(mygostyle.Background(k.bg), mygostyle.Shadow(mygostyle.BoxShadow{Y: 1, Blur: 2, Color: mygostyle.RGBA(0, 0, 0, 0.12)}))
				ink, weight = t.Text, 600
			}
			b.Children(func() {
				ui.Text(o.label).Style(mygostyle.FontSize(13), mygostyle.FontWeight(weight), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			})
			b.OnClick(func() { choose(o.id) })
		}
	})
}

// phoneChips is a phone's stand-in for a dialog's sidebar: its pages in a
// row that scrolls sideways.
func phoneChips(t *ui.Theme, k palette, key string, labels []string, chosen int, pick func(int)) {
	ui.ScrollView().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(48), mygostyle.NoShrink(true), mygostyle.Overflow(mygostyle.ScrollX)).Children(func() {
		ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Padding(7, 12), mygostyle.Gap(6)).Children(func() {
			for i, label := range labels {
				bg, ink := k.sel, t.Text
				if i == chosen {
					bg, ink = t.Text, k.bg
				}
				b := ui.ButtonBase().Key(key+"-"+label).Style(mygostyle.Height(34), mygostyle.NoShrink(true), mygostyle.Padding(0, 14), mygostyle.Radius(17), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Background(bg)).Label(lang.T(label)).AccessSelected(i == chosen)
				b.Children(func() {
					ui.Text(lang.T(label)).Style(mygostyle.FontSize(14), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
				})
				b.OnClick(func() { pick(i) })
			}
		})
	})
}
