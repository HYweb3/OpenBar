package main

import (
	"strconv"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// An alert on a line drawn on the chart names it by its market and ID. The
// line is read where a chart draws it, as the bars, their gaps and the axis
// put it, so the alert is checked on a chart's live bars, as those on
// indicators are: on its own bar size, or, while no chart shows that, on
// the first chart of the market. A line deleted, however it was, is only
// not found: undone, the alert goes on.

// alertLine is an alert's line on the chart it is read on.
type alertLine struct {
	d     *drawing
	m     mapper
	bar   alertBar
	level float64 // where it is on the newest bar
}

// alertBar is the newest bar of a chart as an alert on a line was checked.
type alertBar struct {
	chart string // whose bars, by their size and type
	t     int64
}

// alertable reports whether an alert can watch d: a line on the candles. An
// indicator's pane is each chart's own.
func alertable(d *drawing) bool {
	return (d.Kind == "trend" || d.Kind == "ray") && d.Pane == (paneRef{})
}

// lineOf is the line id on sym's charts, nil once deleted.
func (a *application) lineOf(sym string, id int64) *drawing {
	ds := a.set.Drawings[sym]
	for i := range ds {
		if ds[i].ID == id && alertable(&ds[i]) {
			return &ds[i]
		}
	}
	return nil
}

// lineChart is the chart al's line is read on, nil while none has its bars.
func (a *application) lineChart(al *priceAlert) (found *cell) {
	for _, c := range a.allCells() {
		if c.symbol != al.Symbol || c.share == nil || c.share.preview || len(c.live()) == 0 {
			continue
		}
		if c.interval == al.Interval {
			return c
		}
		if found == nil && !al.onIndicators() {
			found = c
		}
	}
	return found
}

// checkedOn is whether al, checked on a chart, is on the bars of size iv.
func (a *application) checkedOn(al *priceAlert, iv string) bool {
	if al.Drawing == 0 || al.onIndicators() {
		return al.Interval == "" || al.Interval == iv
	}
	c := a.lineChart(al)
	return c != nil && c.interval == iv
}

// alertLine is al's line now, or why there is none to cross.
func (a *application) alertLine(al *priceAlert) (l alertLine, why string) {
	if l.d = a.lineOf(al.Symbol, al.Drawing); l.d == nil {
		return l, lang.T("画线已删除")
	}
	c := a.lineChart(al)
	if c == nil {
		return l, lang.T("等待图表")
	}
	st := &a.set.Chart
	a.on(c, func() {
		bars, _ := a.displayBarsOf(a.live())
		l.m = mapper{bars: bars, iv: a.intervalMs(), sched: a.schedule(), ax: axis{log: st.Scale == "log"}}
	})
	l.bar = alertBar{c.interval + " " + st.Type, l.m.bars[len(l.m.bars)-1].T}
	var ok bool
	if l.level, ok = l.at(l.bar.t); !ok {
		return l, lang.T("画线没到最新 K 线")
	}
	return l, ""
}

// at is where the line is drawn on the bar at time t, false off its ends.
func (l alertLine) at(t int64) (float64, bool) {
	from, to := l.d.Pts[0], l.d.Pts[1]
	i0, i1, i := l.m.idx(from.T), l.m.idx(to.T), l.m.idx(t)
	left, right := extends(l.d)
	if i0 == i1 || i < min(i0, i1) && !left || i > max(i0, i1) && !right {
		return 0, false
	}
	return l.m.lineAt(from, to, t), true
}

// lineTrouble is why al, on a line, can not fire now, "" when it can.
func (a *application) lineTrouble(al *priceAlert) string {
	if al.List != "" {
		if _, ok := a.alertListSymbols(al.List); !ok {
			return lang.T("自选列表已删除")
		}
	}
	if al.Drawing == 0 {
		return ""
	}
	_, why := a.alertLine(al)
	return why
}

// crossedLine is crossed for al's line. Both prices are held against the
// line as it is now, so that moving it crosses nothing, but each on its own
// bar: a sloped line goes on past a price that stands still.
func (a *application) crossedLine(al priceAlert, prev, cur float64) bool {
	was := a.alertBars[al.ID]
	delete(a.alertBars, al.ID)
	l, why := a.alertLine(&al)
	if why != "" {
		return false
	}
	a.alertBars[al.ID] = l.bar
	if before, ok := l.at(was.t); ok && was.chart == l.bar.chart {
		prev += l.level - before
	}
	al.Price = l.level
	return al.crossed(prev, cur)
}

// lineText names the line id on sym's charts: its text, or its ends' prices,
// or with a level the price it was crossed at.
func (a *application) lineText(sym string, id int64, level float64) string {
	d := a.lineOf(sym, id)
	if d == nil {
		return lang.T("已删除的画线")
	}
	tool, _ := toolOf(d.Kind)
	name := lang.T(tool.label)
	if d.Text != "" {
		name += " “" + shorten(d.Text, 28) + "”"
	}
	switch {
	case level != 0:
		name += " " + a.commaPrice(sym, level)
	case d.Text == "":
		name += " " + a.commaPrice(sym, d.Pts[0].P) + " → " + a.commaPrice(sym, d.Pts[1].P)
	}
	return name
}

func lineTarget(id int64) string { return "line:" + strconv.FormatInt(id, 10) }

// line is the drawn line the form's alert watches, 0 for none.
func (f *alertForm) line() int64 {
	if tag, id, _ := splitAlertTarget(f.target); tag == "line" {
		return id
	}
	return 0
}

// openLineAlert opens the form for an alert on line id of the chart.
func (a *application) openLineAlert(id int64) {
	defer a.publishUI()
	a.openAlerts(0)
	a.af.target = lineTarget(id)
}

// lineLevelText is where al's line is now, or why the alert would not fire.
func (a *application) lineLevelText(t *ui.Theme, k palette, al priceAlert) {
	why := modelValue(a, func() string { return a.lineTrouble(&al) })
	text := modelValue(a, func() string {
		l, why := a.alertLine(&al)
		switch {
		case why != "" && l.bar.t != 0: // it has a chart, but ends short
			return lang.T("画线没到最新 K 线，向右延伸后才会触发")
		case why != "":
			return why
		}
		return lang.F("现在 %s", a.commaPrice(al.Symbol, l.level))
	})
	ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.SingleLine(true), mygostyle.TextColor(func() mygostyle.Color {
		if why.Get() != "" {
			return k.amber
		}
		return t.Text
	}))
}

// drawLineBells marks the lines alerts watch with a bell, grey while the
// alert can not fire: by the right one of the line's points, clear of the
// bars floating at the chart's top, or where the line runs on in sight.
func (a *application) drawLineBells(p *ui.Painter, plot ui.Rect, m mapper, k palette) {
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.Drawing == 0 || al.Symbol != a.symbol || a.set.HideDrawings {
			continue
		}
		d := a.lineOf(al.Symbol, al.Drawing)
		if d == nil || !a.visible(d) {
			continue
		}
		x0, y0 := m.xy(d.Pts[0])
		x1, y1 := m.xy(d.Pts[1])
		if x1 < x0 {
			x0, y0, x1, y1 = x1, y1, x0, y0
		}
		box := ui.Rect{W: plot.W, H: plot.H}
		const r, back = 9, 18
		t0, t1 := clipSeg(x0, y0, x1, y1, r, r, box.W-r, box.H-r)
		if t1 <= t0 {
			x0, y0, x1, y1 = extended(d, box, 0, 0, x0, y0, x1, y1)
			t0, t1 = clipSeg(x0, y0, x1, y1, r, r, box.W-r, box.H-r)
		}
		if t1 <= t0 {
			continue
		}
		if n := distSeg(x0, y0, x1, y1, x1, y1); n > 0 { // clear of the end's grip
			t1 = max(t1-back/n, t0)
		}
		x, y := plot.X+x0+(x1-x0)*t1, plot.Y+y0+(y1-y0)*t1
		col := k.amber
		if a.lineTrouble(al) != "" {
			col = k.muted
		}
		p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, col, r)
		p.Icon(bellIcon, ui.Rect{X: x - 6, Y: y - 6, W: 12, H: 12}, alertInk)
	}
}
