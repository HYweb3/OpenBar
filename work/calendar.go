package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The 财经日历 dialog: the week's macro events from ForexFactory's public
// JSON, no key needed, by day in the chart's time zone, filtered to the
// high-impact ones or a currency.

const (
	calendarURL = "https://nfs.faireconomy.media/ff_calendar_thisweek.json"
	calendarTTL = 30 * time.Minute
)

type impact int

const (
	impactNone impact = iota // a holiday, a speech of no rating
	impactLow
	impactMedium
	impactHigh
)

func impactOf(s string) impact {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "high":
		return impactHigh
	case "medium":
		return impactMedium
	case "low":
		return impactLow
	}
	return impactNone
}

type econEvent struct {
	At                         time.Time
	Currency, Title            string
	Impact                     impact
	Actual, Forecast, Previous string
}

type calendarState struct {
	Open     bool
	Events   []econEvent
	Loading  bool
	Err      string
	HighOnly bool
	Currency string // "" every one
	at       time.Time
	rev      int
	gen      int
	HTTP     *http.Client
	URL      string
}

// fetchCalendar is the feed's events in time order; one it cannot place in
// time is left out.
func fetchCalendar(ctx context.Context, client *http.Client, u string) ([]econEvent, error) {
	var raw []struct {
		Title    string `json:"title"`
		Country  string `json:"country"`
		Date     string `json:"date"`
		Impact   string `json:"impact"`
		Actual   string `json:"actual"`
		Forecast string `json:"forecast"`
		Previous string `json:"previous"`
	}
	if err := getJSON(ctx, client, u, &raw); err != nil {
		return nil, err
	}
	var out []econEvent
	for _, r := range raw {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(r.Date))
		if err != nil || strings.TrimSpace(r.Title) == "" {
			continue
		}
		out = append(out, econEvent{At: at, Currency: strings.ToUpper(strings.TrimSpace(r.Country)), Title: strings.TrimSpace(r.Title), Impact: impactOf(r.Impact),
			Actual: strings.TrimSpace(r.Actual), Forecast: strings.TrimSpace(r.Forecast), Previous: strings.TrimSpace(r.Previous)})
	}
	slices.SortStableFunc(out, func(x, y econEvent) int { return x.At.Compare(y.At) })
	return out, nil
}

func (a *application) openCalendar() {
	defer a.publishUI()
	a.cal.Open = true
	a.cal.rev++
	if a.cal.Loading || a.cal.Events != nil && time.Since(a.cal.at) < calendarTTL {
		return
	}
	a.refreshCalendar()
}

func (a *application) refreshCalendar() {
	s := &a.cal
	s.gen++
	gen, client, u := s.gen, s.HTTP, s.URL
	s.Loading, s.Err = true, ""
	s.rev++
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), feedTimeout)
		defer cancel()
		events, err := fetchCalendar(ctx, client, u)
		a.post(func() {
			if gen != s.gen {
				return
			}
			s.Loading = false
			if err != nil {
				s.Err = err.Error()
			} else {
				s.Events, s.at = events, time.Now()
				if s.Events == nil {
					s.Events = []econEvent{}
				}
			}
			s.rev++
			a.publishUI()
		})
	})
}

// shownEvents are the events the filters let through.
func (s *calendarState) shownEvents() []econEvent {
	return slices.DeleteFunc(slices.Clone(s.Events), func(e econEvent) bool {
		return s.HighOnly && e.Impact != impactHigh || s.Currency != "" && e.Currency != s.Currency
	})
}

func (s *calendarState) currencies() []string {
	var out []string
	for _, e := range s.Events {
		if e.Currency != "" && !slices.Contains(out, e.Currency) {
			out = append(out, e.Currency)
		}
	}
	slices.Sort(out)
	return out
}

func (a *application) calendarDialog(t *ui.Theme, k palette) {
	if !a.cal.Open {
		return
	}
	size := ui.Current().Size()
	closeCal := func() { a.cal.Open = false; a.publishUI() }
	dialogBase(&a.cal.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panel.Style(mygostyle.Width(720), mygostyle.Height(func() float32 { return min(680, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("财经日历"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "财经日历", "关闭财经日历", closeCal)
			ui.DynamicOn(modelValue(a, func() int { return a.cal.rev }).Get, func(int) { a.calendarBody(t, k) })
		})
	}, closeCal)
}

func (a *application) calendarBody(t *ui.Theme, k palette) {
	s := &a.cal
	choose := func(f func()) func() {
		return func() { f(); s.rev++; a.publishUI() }
	}
	ui.Row().Key("cal-filters").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 8, 20), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
		a.notesFilterPill(t, k, "cal-all", "全部", 0, !s.HighOnly, choose(func() { s.HighOnly = false }))
		a.notesFilterPill(t, k, "cal-high", "高重要性", 0, s.HighOnly, choose(func() { s.HighOnly = true }))
		ui.Box().Style(mygostyle.Grow(1))
		ui.Text(lang.T("本周 · ForexFactory")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		ui.Button(lang.T("刷新")).Key("cal-refresh").Disabled(s.Loading).OnClick(func() {
			a.refreshCalendar()
			a.publishUI()
		})
	})
	ui.Row().Key("cal-currencies").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 10, 20), mygostyle.Gap(6), mygostyle.Wrap(true)).Children(func() {
		a.notesFilterPill(t, k, "cal-cur-all", "全部货币", 0, s.Currency == "", choose(func() { s.Currency = "" }))
		for _, c := range s.currencies() {
			a.notesFilterPill(t, k, "cal-cur-"+c, c, 0, s.Currency == c, choose(func() { s.Currency = c }))
		}
	})
	ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
	hint := func(title, detail string) {
		ui.Column().Key("cal-state").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(24), mygostyle.Gap(6)).Children(func() {
			ui.Icon(calendarIcon).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.TextColor(t.TextMuted.Alpha(0.5)))
			ui.Text(title).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.TextAlign(mygostyle.Center))
			if detail != "" {
				ui.Text(detail).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
			}
		})
	}
	events := s.shownEvents()
	switch {
	case s.Loading && s.Events == nil:
		hint(lang.T("正在加载财经日历…"), "")
	case s.Err != "" && s.Events == nil:
		hint(lang.T("财经日历加载失败"), lang.F("%s。检查网络后点「刷新」重试。", s.Err))
	case len(events) == 0:
		hint(lang.T("没有符合筛选的事件"), "")
	default:
		loc := a.set.Chart.loc()
		ui.ScrollView().Key("cal-list").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 0, 16, 0)).Children(func() {
				day := ""
				for i, e := range events {
					at := e.At.In(loc)
					if d := at.Format(a.set.Chart.DateFormat); d != day {
						day = d
						ui.Text(weekday(at)+" "+d).Key("cal-day-"+d).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(10, 20, 6, 20), mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.TextMuted), mygostyle.Background(k.field))
					}
					a.eventRow(t, k, i, e, at)
				}
			})
		})
	}
}

func (a *application) eventRow(t *ui.Theme, k palette, i int, e econEvent, at time.Time) {
	dot, weight := t.TextMuted.Alpha(0.4), 400
	switch e.Impact {
	case impactHigh:
		dot, weight = k.down, 600
	case impactMedium:
		dot = k.amber
	case impactLow:
		dot = k.amber.Alpha(0.45)
	}
	ui.Row().Key("cal-row-"+strconv.Itoa(i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(8, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.6)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(clockText(at, a.set.Chart.Clock12)).Style(mygostyle.Width(52), mygostyle.NoShrink(true), mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted))
		ui.Text(e.Currency).Style(mygostyle.Width(36), mygostyle.NoShrink(true), mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
		ui.Box().Style(mygostyle.Width(8), mygostyle.Height(8), mygostyle.Radius(4), mygostyle.NoShrink(true), mygostyle.Background(dot))
		ui.Text(lang.Hant(calendarTitle(e.Title))).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.FontSize(13), mygostyle.FontWeight(weight), mygostyle.TextColor(t.Text))
		if e.Impact == impactHigh {
			pill(lang.T("高|重要性"), k.down, 18)
		}
		dash := func(v string) string {
			if v == "" {
				return "—"
			}
			return v
		}
		ui.Text(lang.F("实际 %s · 预期 %s · 前值 %s", dash(e.Actual), dash(e.Forecast), dash(e.Previous))).Style(mygostyle.NoShrink(true), mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
}
