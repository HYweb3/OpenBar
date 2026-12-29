package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// lineApp has BTC's hours, every one at 1,000, and lines drawn on them,
// each point as many bars back from the newest as from and to say.
func lineApp(t *testing.T, lines ...drawing) *application {
	t.Helper()
	a := savedApp(t)
	a.bars = levelBars(hourMs)
	for i := range lines {
		lines[i].ID = a.newID()
	}
	a.setDrawings(lines)
	return a
}

func levelBars(iv int64) []market.Bar {
	bars := fakeBars(200, iv)
	for i := range bars {
		bars[i].O, bars[i].C, bars[i].H, bars[i].L = 1000, 1000, 1020, 980
	}
	return bars
}

// lineBack is a line on hourly bars through p0 and p1, i0 and i1 bars back.
func lineBack(kind string, i0 int, p0 float64, i1 int, p1 float64) drawing {
	bars := levelBars(hourMs)
	at := func(back int) int64 { return bars[len(bars)-1].T - int64(back)*hourMs }
	return drawing{Kind: kind, Pts: []point{{T: at(i0), P: p0}, {T: at(i1), P: p1}}}
}

// scriptedFeed loads bars, then streams what run hears.
type scriptedFeed struct {
	market.Feed
	bars []market.Bar
	run  func(hear func(market.Bar))
	stop context.CancelFunc
}

func (f scriptedFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	return slices.Clone(f.bars), nil
}

func (f scriptedFeed) Stream(_ context.Context, _, _ string, fn func(market.Bar, bool, int64)) error {
	f.run(func(b market.Bar) { fn(b, false, 0) })
	f.stop()
	return nil
}

// stream loads bars on chart c through its feed, then run gives its prices:
// hear is one at close on the bar that many past the newest loaded.
func stream(a *application, c *cell, bars []market.Bar, run func(hear func(ahead int, close float64))) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	a.postModel = func(fn func()) { fn() }
	iv, _ := intervalOf(c.interval)
	a.feed(ctx, c.share, scriptedFeed{bars: bars, stop: stop, run: func(hear func(market.Bar)) {
		run(func(ahead int, close float64) {
			hear(market.Bar{T: bars[len(bars)-1].T + int64(ahead)*iv.ms, O: 1000, C: close, H: max(1000, close), L: min(1000, close), V: 1})
		})
	}}, c.symbol, c.interval, false)
}

func (a *application) onLine(id int64) ui.Point {
	d := a.drawingByID(id)
	m := a.mapper()
	x0, y0 := m.xy(d.Pts[0])
	x1, y1 := m.xy(d.Pts[1])
	return testPoint(a.bounds.X+(x0+x1)/2, a.bounds.Y+(y0+y1)/2)
}

// A right-click on a trend line, or the bell on its bar, opens the form for
// an alert on it; the line's right-click changes and deletes the alert.
func TestLineAlertMadeAndEdited(t *testing.T) {
	for _, code := range []string{"", "en"} {
		t.Run("lang="+code, func(t *testing.T) {
			lang.Set(code)
			t.Cleanup(func() { lang.Set("") })
			a := lineApp(t, lineBack("trend", 60, 985, 20, 1010))
			a.set.Drawings[a.symbol][0].ExtR = true
			tt := newTester(a, true)
			id := drawings(a)[0].ID
			choose := func(item string) {
				t.Helper()
				tt.RightClickAt(a.onLine(id))
				if err := tt.ChooseMenuItem(item); err != nil {
					t.Fatalf("%v in %q", err, tt.Menu())
				}
				tt.Frame()
				tt.Frame()
			}
			choose(lang.T("给这条线添加警报…"))
			if !tt.HasText(lang.F("现在 %s", "1,022.50")) {
				t.Fatalf("the form does not say where the line is: %q", tt.Texts())
			}
			click(t, tt, lang.T("上穿"))
			a.af.note = "{{ticker}} over {{price}}"
			shot(t, tt, "line-alert-form"+code)
			click(t, tt, lang.T("创建警报"))
			shot(t, tt, "line-alert-list"+code)
			if len(a.set.Alerts) != 1 {
				t.Fatalf("alerts %+v", a.set.Alerts)
			}
			al := a.set.Alerts[0]
			if al.Drawing != id || al.Cond != "up" || al.Interval != "1h" || !al.Active || !tt.HasText(lang.T("监控中")) {
				t.Fatalf("made %+v", al)
			}
			if kept := loadSettings(a.file).Alerts; len(kept) != 1 || kept[0] != al {
				t.Fatalf("kept %+v", kept)
			}
			if code == "en" {
				for _, s := range tt.Texts() {
					if han(s) {
						t.Errorf("Chinese: %q", s)
					}
				}
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()

			text := a.alertCondsText(al)
			choose(lang.F("编辑警报 %s…", shorten(text, 40)))
			click(t, tt, lang.T("下穿"))
			click(t, tt, lang.T("添加条件"))
			shot(t, tt, "line-alert-edit"+code)
			click(t, tt, lang.T("删除条件"))
			click(t, tt, lang.T("保存警报"))
			if got := a.set.Alerts[0]; got.Cond != "down" || got.Drawing != id || got.Note != al.Note || got.multi() {
				t.Fatalf("edited %+v", got)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()

			tt.RightClickAt(a.onLine(id))
			shot(t, tt, "line-alert-chart"+code)
			tt.CloseMenu()
			click(t, tt, lang.T("添加警报"))
			if a.af.line() != id || !a.alertsOpen {
				t.Fatalf("from the bar: open %v, %+v", a.alertsOpen, a.af)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			choose(lang.F("删除警报 %s", shorten(a.alertCondsText(a.set.Alerts[0]), 40)))
			if len(a.set.Alerts) != 0 {
				t.Fatalf("still there: %+v", a.set.Alerts)
			}
		})
	}
}

// watchLine puts an alert on the first line, as its form does.
func watchLine(a *application, cond string) *priceAlert {
	a.openLineAlert(drawings(a)[0].ID)
	a.af.cond, a.af.repeat = cond, true
	a.submitAlert()
	a.alertsOpen = false
	return &a.set.Alerts[len(a.set.Alerts)-1]
}

// The price crossing the line fires it, at the line's price on the bar it
// is on; loading the bars, and moving the line over the price, do not.
func TestLineAlertFollowsTheSlope(t *testing.T) {
	a := lineApp(t, lineBack("ray", 40, 970, 20, 990)) // 1,010 now, a dollar more every bar
	desk := deskOf(a)
	al := watchLine(a, "cross")
	al.Note = "at {{price}}"
	stream(a, a.cell, a.bars, func(hear func(int, float64)) {
		hear(0, 1009)
		hear(1, 1010.5)
		if len(*desk) != 0 {
			t.Fatalf("under the line, at 1,011 by now: %q", *desk)
		}
		hear(1, 1011.5)
		if len(*desk) != 1 || !strings.HasSuffix((*desk)[0], "射线 1,011.00\nat 1011.00") {
			t.Fatalf("over it: %q", *desk)
		}
		a.set.Alerts[0].TriggeredAt = 0
		for _, by := range []float64{50, -50} {
			for i := range drawings(a)[0].Pts {
				drawings(a)[0].Pts[i].P += by
			}
			hear(1, 1011.6)
		}
		if len(*desk) != 1 {
			t.Fatalf("the line moved, not the price: %q", *desk)
		}
		// The line, hidden or not, goes on past a price standing still.
		drawings(a)[0].Hidden = true
		hear(2, 1011.6)
		if len(*desk) != 2 {
			t.Fatalf("now under the line: %q", *desk)
		}
	})
}

// A line with an end short of the newest bar has no price there, and the
// form and the list say so. Extended it has.
func TestLineAlertPastItsEnd(t *testing.T) {
	a := lineApp(t, lineBack("trend", 40, 970, 20, 990))
	desk := deskOf(a)
	watchLine(a, "cross")
	tt := newTester(a, true)
	shot(t, tt, "line-alert-ended-chart")
	a.openLineAlert(drawings(a)[0].ID)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "line-alert-ended")
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "画线没到最新 K 线"); n != 2 || !tt.HasText("0 个监控中") {
		t.Fatalf("said %d times in %q", n, tt.Texts())
	}
	stream(a, a.cell, a.bars, func(hear func(int, float64)) {
		hear(0, 1005)
		hear(0, 1015)
		if len(*desk) != 0 {
			t.Fatalf("past its end: %q", *desk)
		}
		drawings(a)[0].ExtR = true
		hear(0, 1016)
		hear(0, 1005)
		if len(*desk) != 1 {
			t.Fatalf("extended: %q", *desk)
		}
	})
}

// On a log axis the line is straight on it, and so is the alert's price;
// going over to it fires nothing.
func TestLineAlertLogAxis(t *testing.T) {
	a := lineApp(t, lineBack("ray", 20, 500, 10, 1000)) // 1,500 now, 2,000 on a log axis
	desk := deskOf(a)
	watchLine(a, "cross")
	stream(a, a.cell, a.bars, func(hear func(int, float64)) {
		hear(0, 1700)
		*desk = nil
		a.set.Alerts[0].TriggeredAt = 0
		a.set.Chart.Scale = "log"
		hear(0, 1701)
		hear(0, 1999)
		if len(*desk) != 0 {
			t.Fatalf("under the line: %q", *desk)
		}
		hear(0, 2001)
		if len(*desk) != 1 || !strings.HasSuffix((*desk)[0], "射线 2,000.00") {
			t.Fatalf("over it: %q", *desk)
		}
	})
}

// Deleted, however it was, the line's alert waits, and says why; undone,
// both are back. No later drawing takes the line's place.
func TestLineAlertDeletedLine(t *testing.T) {
	a := lineApp(t, lineBack("ray", 40, 970, 20, 990))
	desk := deskOf(a)
	watchLine(a, "cross")
	tt := newTester(a, true)
	id := drawings(a)[0].ID
	stream(a, a.cell, a.bars, func(hear func(int, float64)) {
		hear(0, 1000)
		tt.RightClickAt(a.onLine(id))
		if err := tt.ChooseMenuItem("删除全部画线（1）"); err != nil {
			t.Fatal(err)
		}
		hear(0, 1015)
		click(t, tt, "警报")
		shot(t, tt, "line-alert-deleted")
		if len(*desk) != 0 || !tt.HasText("画线已删除") || !tt.HasText("已删除的画线") {
			t.Fatalf("told %q, shown %q", *desk, tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()

		if b := testAppFrom(loadSettings(a.file)); b.newID() == id {
			t.Fatal("restarted, a new drawing gets the deleted line's alert")
		}

		press(tt, ui.Cmd, ui.KeyZ)
		hear(0, 1015)
		if len(*desk) != 0 {
			t.Fatalf("undoing the deletion fired it: %q", *desk)
		}
		hear(0, 1005)
		if len(*desk) != 1 {
			t.Fatalf("back, it did not fire: %q", *desk)
		}
	})
}

// The line is read on the chart of the alert's bar size, else on another of
// its market; with none open it is not checked, and the list says so.
func TestLineAlertCharts(t *testing.T) {
	a := lineApp(t, lineBack("ray", 40, 970, 20, 990)) // 1,010 at the newest hour
	desk := deskOf(a)
	watchLine(a, "cross")
	a.setLayout("2h")
	other, own := a.cells[0], a.cells[1]
	hours, fours := levelBars(hourMs), levelBars(4*hourMs)
	a.on(own, func() { a.open("BTCUSDT", "1h"); a.bars = slices.Clone(hours) })
	a.on(other, func() { a.open("BTCUSDT", "4h") })
	hours[len(hours)-1].C = 1100
	stream(a, other, fours, func(hear func(int, float64)) {
		hear(0, 1000)
		hear(0, 1100)
		if len(*desk) != 0 {
			t.Fatalf("the hours are open, the 4 hours' chart fired it: %q", *desk)
		}
		hear(0, 1000)
	})
	a.on(own, func() { a.open("ETHUSDT", "1h") })
	stream(a, other, fours, func(hear func(int, float64)) {
		hear(0, 1000)
		hear(0, 1100)
		if len(*desk) != 1 {
			t.Fatalf("on the 4 hours alone: %q", *desk)
		}
	})
	a.on(other, func() { a.open("ETHUSDT", "4h") })
	a.set.Alerts[0].TriggeredAt = 0
	a.checkAlerts("BTCUSDT", 900) // its quotes go on
	a.checkAlerts("BTCUSDT", 1100)
	a.set.AlertsEvery = true
	tt := newTester(a, true)
	click(t, tt, "警报")
	if len(*desk) != 1 || !tt.HasText("等待图表") {
		t.Fatalf("no chart: told %q, shown %q", *desk, tt.Texts())
	}
	a.on(own, func() { a.open("BTCUSDT", "1h") })
	stream(a, own, hours, func(hear func(int, float64)) {
		hear(0, 1100)
		if len(*desk) != 1 {
			t.Fatalf("opening the chart fired it: %q", *desk)
		}
	})
}

// A replay's bars cross nothing; the market's, behind its cut, do.
func TestLineAlertInReplay(t *testing.T) {
	a := lineApp(t, lineBack("ray", 40, 970, 20, 990))
	desk := deskOf(a)
	watchLine(a, "cross")
	stream(a, a.cell, a.bars, func(hear func(int, float64)) {
		hear(0, 1000)
		a.replay.picking = true
		a.cutAt(len(a.bars) - 30)
		for range 25 { // the line goes from 980 past the bars' 1,000
			a.replayStep(1)
		}
		if len(*desk) != 0 {
			t.Fatalf("the replay fired it: %q", *desk)
		}
		hear(0, 1008) // past the line where the replay is, not where the market is
		if len(*desk) != 0 {
			t.Fatalf("read on the replay's bars: %q", *desk)
		}
		hear(0, 1015)
		if len(*desk) != 1 {
			t.Fatalf("the market did not: %q", *desk)
		}
	})
}

// Only a line on the candles takes an alert, and its copy has none.
func TestLineAlertOffered(t *testing.T) {
	a := lineApp(t, lineBack("trend", 60, 985, 20, 1010), lineBack("rect", 60, 985, 20, 1010))
	rsi, _ := kindOf("rsi")
	a.addIndicator(rsi)
	tt := newTester(a, true)
	offered := func(id int64) bool {
		a.sel = id
		a.publishUI()
		tt.Frame()
		tt.Frame()
		_, ok := tt.Find("添加警报")
		return ok
	}
	line, rect := drawings(a)[0], drawings(a)[1]
	if !offered(line.ID) || offered(rect.ID) {
		t.Fatal("the bar offers it on the wrong drawings")
	}
	watchLine(a, "cross")
	cp, ok := a.duplicate(line)
	if !ok || cp.ID == a.set.Alerts[0].Drawing || len(a.set.Alerts) != 1 {
		t.Fatalf("the copy %+v, alerts %+v", cp, a.set.Alerts)
	}
	a.drawingByID(line.ID).Pane = a.paneRefOf(a.indicators[0].ID)
	if offered(line.ID) {
		t.Fatal("offered in an indicator's pane")
	}
}
