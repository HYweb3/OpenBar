package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// bottomBarH is the bar under the charts, as TradingView's: the ranges to
// show, 转到日期, and the clock in the chart's zone.
const bottomBarH = 28

// A rangePreset shows the bars from start (end, the newest bar's time) to
// the newest, in bars of iv when the chart's do not fit it; nil start is
// all there are.
type rangePreset struct {
	key, label, iv string
	start          func(end time.Time) time.Time
}

var rangePresets = []rangePreset{
	{"1D", "1天", "5m", func(t time.Time) time.Time { return t.AddDate(0, 0, -1) }},
	{"5D", "5天", "15m", func(t time.Time) time.Time { return t.AddDate(0, 0, -5) }},
	{"1M", "1个月", "1h", func(t time.Time) time.Time { return t.AddDate(0, -1, 0) }},
	{"3M", "3个月", "4h", func(t time.Time) time.Time { return t.AddDate(0, -3, 0) }},
	{"6M", "6个月", "1d", func(t time.Time) time.Time { return t.AddDate(0, -6, 0) }},
	{"YTD", "YTD", "1d", func(t time.Time) time.Time { return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, t.Location()) }},
	{"1Y", "1年", "1d", func(t time.Time) time.Time { return t.AddDate(-1, 0, 0) }},
	{"All", "全部", "1w", nil},
}

func rangeOf(key string) (rangePreset, bool) {
	for _, p := range rangePresets {
		if p.key == key {
			return p, true
		}
	}
	return rangePreset{}, false
}

var calendarIcon = svg("<rect x='2' y='3' width='12' height='11' rx='1.5'/><path d='M2 6.5h12M5.5 1.5v3M10.5 1.5v3'/>")

// bottomBar is the bar under the charts. Narrow, it shows as many of the
// ranges as fit beside the clock, which stays whole.
func (a *application) bottomBar(c *ui.Context, t *ui.Theme, k palette) {
	// Folded away, the tools leave a corner at the window's left for the
	// button bringing them back; the ranges start after it.
	padL := float32(6)
	if !a.set.DrawTools {
		padL = toolsFoldW + 6
	}
	row := ui.Row(c.Key("bottom-bar")).FillWidth().Height(bottomBarH).Shrink(0).Padding(0, 6, 0, padL).Gap(2).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(k.line)
	clock := a.clockLabel(time.Now())
	clockW, _ := c.MeasureText(0, ui.Span{Text: clock, Size: 12.5, Weight: 500, Features: "tnum"})
	// The room the last frame had for the ranges: the bar but its padding,
	// the line and the calendar after them, and the clock.
	room := row.Bounds().W - 6 - padL - 15 - 28 - (clockW + 18)
	row.Children(func() {
		if !a.set.DrawTools {
			a.toolsToggle(c, t, k).Absolute().Left(0).Top(0).Width(toolsFoldW)
		}
		for _, p := range rangePresets {
			w, _ := c.MeasureText(0, ui.Span{Text: lang.T(p.label), Size: 12.5, Weight: 500})
			if room -= w + 18; row.Bounds().W > 0 && room < 0 {
				break
			}
			b := ui.ButtonBase(c.Key("range-" + p.key)).Height(22).PaddingX(8).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).Label(lang.T(p.label))
			col := t.TextMuted
			if b.Hovered() {
				b.Background(k.hover)
				col = t.Text
			}
			b.Children(func() { fixedText(c, ui.Span{Text: lang.T(p.label), Size: 12.5, Weight: 500, Color: col}) })
			if b.Clicked() {
				a.later = append(a.later, func() { a.pickRange(p) })
			}
		}
		ui.Box(c).Width(1).Height(16).Shrink(0).Margin(0, 6).Background(k.line)
		g := ui.ButtonBase(c.Key("goto-date")).Size(26, 22).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).
			Label(lang.T("转到日期")).Tooltip(lang.T("转到日期（Alt+G）"))
		ink := t.TextMuted
		if g.Hovered() || a.gotoOpen {
			g.Background(k.hover)
			ink = t.Text
		}
		if g.Children(func() { ui.Icon(c, calendarIcon).Size(15, 15).TextColor(ink) }).Clicked() {
			a.openGoto()
		}
		ui.Box(c).Grow(1).MinWidth(0)
		a.clockButton(c, t, k, clock)
	})
}

// pickRange shows the newest bars back to p's start: in the chart's bars
// when they fit it, twenty to five hundred of them, else in p's, fitted as
// they come.
func (a *application) pickRange(p rangePreset) {
	if a.rangeFits(p) {
		a.fitRange(p)
		return
	}
	a.openSynced(a.symbol, p.iv)
	a.pendingFit = p.key
}

func (a *application) rangeFits(p rangePreset) bool {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.loading {
		return false
	}
	if a.interval == p.iv {
		return true
	}
	ivMs := a.intervalMs()
	if p.start == nil {
		want, _ := intervalOf(p.iv)
		return ivMs >= want.ms
	}
	end := time.UnixMilli(bars[n-1].T).In(a.set.Chart.loc())
	from := p.start(end).UnixMilli()
	if a.set.Chart.Type == "renko" && bars[0].T <= from {
		i0 := sort.Search(n, func(i int) bool { return bars[i].T >= from })
		if n-i0 >= 2 {
			return true
		}
	}
	count := (end.UnixMilli() - from) / ivMs
	return count >= 20 && count <= 500
}

// fitRange fits the bars from p's start to the newest into the chart, the
// room on the right kept, the prices fitted to them.
func (a *application) fitRange(p rangePreset) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.plotW <= 0 {
		return
	}
	i0 := 0
	if p.start != nil {
		end := time.UnixMilli(bars[n-1].T).In(a.set.Chart.loc())
		from := p.start(end).UnixMilli()
		i0 = sort.Search(n, func(i int) bool { return bars[i].T >= from })
	}
	a.view.spacing = min(max(a.plotW/(float32(n-i0)+a.home()), minSpacing), maxSpacing)
	a.view.offset = a.home()
	a.clampView(&a.view, a.plotW, n)
	a.scale = prices{}
	a.syncTime()
}

// seekPending does, on the chart being built, what waited for its bars: a
// range picked, fitted once they come, and a date gone to.
func (a *application) seekPending() {
	bars, _ := a.displayBars()
	if a.loading || len(bars) == 0 || a.plotW <= 0 {
		if a.err != "" {
			a.pendingFit, a.gotoAt = "", 0
		}
		return
	}
	if p, ok := rangeOf(a.pendingFit); ok {
		a.pendingFit = ""
		a.fitRange(p)
	}
	if a.gotoAt != 0 {
		a.seekDate()
	}
}

// seekDate centers the bar holding gotoAt. One older than the bars loaded
// waits while the pages before them come, the first bar centered so that
// loadOlder asks for them; older than the market's first, it is the first.
func (a *application) seekDate() {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return
	}
	if a.gotoAt < bars[0].T && !a.atStart {
		a.centerOn(0)
		return
	}
	i := max(sort.Search(n, func(i int) bool { return bars[i].T > a.gotoAt })-1, 0)
	a.gotoAt = 0
	a.centerOn(i)
	a.scale = prices{}
	a.syncTime()
}

// centerOn scrolls bar i to the middle of the chart.
func (a *application) centerOn(i int) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return
	}
	right := float32(i) + (a.plotW/2-a.view.spacing/2)/a.view.spacing
	a.view.offset = right - float32(n-1)
	a.clampView(&a.view, a.plotW, n)
}

// The layouts 转到日期 reads, with a time for bars under a day.
var gotoLayouts = []string{"2006-01-02 15:04", "2006-01-02", "2006/01/02 15:04", "2006/01/02", "20060102"}

// openGoto opens 转到日期, the date of the bar in the middle of the chart
// in it.
func (a *application) openGoto() {
	at := time.Now()
	if bars, _ := a.displayBars(); len(bars) > 0 && a.plotW > 0 {
		n := len(bars)
		v := a.view
		a.clampView(&v, a.plotW, n)
		i := min(max(int(v.index(a.plotW/2, a.plotW, n)+0.5), 0), n-1)
		at = time.UnixMilli(bars[i].T)
	}
	layout := gotoLayouts[1]
	if a.intervalMs() < 86_400_000 {
		layout = gotoLayouts[0]
	}
	a.gotoOpen, a.gotoErr, a.gotoFocus = true, "", true
	a.gotoText = at.In(a.set.Chart.loc()).Format(layout)
}

// submitGoto goes to the date typed, in the chart's zone, or says how to
// write one.
func (a *application) submitGoto() {
	s := strings.Join(strings.Fields(a.gotoText), " ")
	for _, l := range gotoLayouts {
		if t, err := time.ParseInLocation(l, s, a.set.Chart.loc()); err == nil {
			a.gotoOpen, a.gotoErr = false, ""
			a.gotoAt = t.UnixMilli()
			if len(a.bars) > 0 && !a.loading && a.plotW > 0 {
				a.seekDate()
			}
			return
		}
	}
	a.gotoErr = lang.T("日期要写成 2026-12-02，或带上时间 2026-12-02 09:30")
}

func (a *application) gotoDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.gotoOpen {
		return
	}
	dialogBase(c.Key("goto-dialog"), &a.gotoOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(340).Radius(10).Background(k.bg).Border(1, k.line).Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("转到日期"))
		ui.Column(c).FillWidth().Children(func() {
			dialogHeader(c, t, k, "转到日期", "关闭", func() { a.gotoOpen = false })
			ui.Column(c).FillWidth().Padding(0, 20, 18, 20).Gap(8).Children(func() {
				in := ui.TextInput(c.Key("goto-input"), &a.gotoText).FillWidth().Height(34).FontSize(14).FontFeatures("tnum").Background(k.field).Label(lang.T("日期"))
				if a.gotoFocus {
					in.Focus()
					a.gotoFocus = false
				}
				if a.gotoErr != "" {
					ui.Text(c, a.gotoErr).FontSize(12).TextColor(k.down)
				} else {
					ui.Text(c, lang.F("%s时间，如 2026-12-02 09:30", zoneLabel(a.set.Chart.loc(), time.Now()))).FontSize(12).TextColor(t.TextMuted)
				}
				ui.Row(c).FillWidth().Gap(8).Margin(6, 0, 0, 0).Children(func() {
					ui.Box(c).Grow(1)
					if ui.Button(c.Key("goto-cancel"), lang.T("取消")).Clicked() {
						a.gotoOpen = false
					}
					if ui.PrimaryButton(c.Key("goto-go"), lang.T("转到")).Label(lang.T("转到")).Clicked() || in.Submitted() {
						a.later = append(a.later, a.submitGoto)
					}
				})
			})
		})
	})
}

// clockLabel is the time at now in the chart's zone, as TradingView's
// clock reads it: 15:04:05 UTC+8, or 下午3:04:05 UTC+8 on a 12-hour clock.
func (a *application) clockLabel(now time.Time) string {
	st := &a.set.Chart
	now = now.In(st.loc())
	text := now.Format("15:04:05")
	if st.Clock12 {
		text = strings.Replace(clockText(now, true), now.Format("3:04"), now.Format("3:04:05"), 1)
	}
	return text + " " + zoneLabel(st.loc(), now)
}

// clockButton is text, the time now in the chart's zone, every second. A
// click picks another zone.
func (a *application) clockButton(c *ui.Context, t *ui.Theme, k palette, text string) {
	st := &a.set.Chart
	now := time.Now()
	b := ui.ButtonBase(c.Key("clock")).Height(22).PaddingX(8).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).
		Label(lang.T("时区")).Tooltip(lang.F("时区：%s", lang.T(labelOf(timeZones, st.Zone))))
	col := t.TextMuted
	switch {
	case a.zoneMenu:
		b.Background(k.chosen)
		col = t.Text
	case b.Hovered():
		b.Background(k.hover)
		col = t.Text
	}
	b.Children(func() { fixedText(c, ui.Span{Text: text, Size: 12.5, Weight: 500, Color: col, Features: "tnum"}) })
	if b.Clicked() {
		a.zoneMenu = !a.zoneMenu
	}
	c.After(now.Truncate(time.Second).Add(time.Second).Sub(time.Now()) + 5*time.Millisecond)
	ui.Popover(c, b, &a.zoneMenu, func() {
		ui.Column(c).Width(220).Padding(4).Gap(2).Children(func() {
			for _, o := range timeZones {
				chosen := st.Zone == o.key
				row := ui.Row(c.Key("zone-"+o.key)).FillWidth().Height(32).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(4).
					Cursor(ui.CursorPointer).Label(lang.T(o.label))
				ink := t.Text
				switch {
				case chosen:
					row.Background(k.chosen)
					ink = k.accent
				case row.Hovered():
					row.Background(k.hover)
				}
				z := zoneOf(o.key)
				row.Children(func() {
					ui.Text(c, lang.T(o.label)).FontSize(13).TextColor(ink).Grow(1).SingleLine()
					ui.Text(c, zoneLabel(z, now)).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
					ui.Box(c).Size(14, 14).Shrink(0).Children(func() {
						if chosen {
							ui.Icon(c, checkIcon).Size(14, 14).TextColor(ink)
						}
					})
				})
				if row.Clicked() {
					a.zoneMenu = false
					st.Zone = o.key
					a.save()
				}
			}
		})
	})
}

// zoneOf is the zone a key of timeZones names.
func zoneOf(key string) *time.Location { return style{Zone: key}.loc() }

// zoneLabel is loc's offset from UTC at t: UTC, UTC+8, UTC-5, UTC+5:30.
func zoneLabel(loc *time.Location, t time.Time) string {
	_, off := t.In(loc).Zone()
	if off == 0 {
		return "UTC"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	if m := off % 3600 / 60; m != 0 {
		return fmt.Sprintf("UTC%s%d:%02d", sign, off/3600, m)
	}
	return fmt.Sprintf("UTC%s%d", sign, off/3600)
}
