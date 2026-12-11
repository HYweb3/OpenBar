package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// cnChina is where a Chinese future's clock stands, and the days these tests
// name are read there.
var cnChina = func() *time.Location {
	l, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return l
}()

// cnTime is a day of China's, at h:m.
func cnTime(y int, mo time.Month, d, h, m int) int64 {
	return time.Date(y, mo, d, h, m, 0, 0, cnChina).UnixMilli()
}

// cnRun is n minutes from at, at price, each trading one lot: a session read
// as 分时 reads it.
func cnRun(at int64, n int, price float64) []market.Bar {
	out := make([]market.Bar, n)
	for i := range out {
		out[i] = market.Bar{T: at + int64(i)*60_000, O: price, H: price, L: price, C: price, V: 1}
	}
	return out
}

// cnNightDay is a whole trading day of SHFE:au's as the feed gives it: the
// night from 21:00 on Friday 2026-06-05, 330 minutes at 100, then Monday
// 2026-06-08's three sessions, 225 at 200.
func cnNightDay() []market.Bar {
	bars := cnRun(cnTime(2026, 6, 5, 21, 0), 330, 100)
	for _, s := range []struct {
		h, m int
		n    int
	}{{9, 0, 75}, {10, 30, 60}, {13, 30, 90}} {
		bars = append(bars, cnRun(cnTime(2026, 6, 8, s.h, s.m), s.n, 200)...)
	}
	return bars
}

// cnHolidayDay is the minutes of the day after 2026's National Day: Thursday
// 2026-10-08's three sessions, and no night, the exchange having held none on
// the Wednesday's evening.
func cnHolidayDay() []market.Bar {
	var bars []market.Bar
	for _, s := range []struct {
		h, m int
		n    int
	}{{9, 0, 75}, {10, 30, 60}, {13, 30, 90}} {
		bars = append(bars, cnRun(cnTime(2026, 10, 8, s.h, s.m), s.n, 200)...)
	}
	return bars
}

// cnIntradayApp is a 分时 chart of a Chinese future drawn on bars as they
// come, twice: the session fitted once, drawn as it fits.
func cnIntradayApp(t *testing.T, sym string, bars []market.Bar) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.open(sym, intradayKey)
	a.loading, a.atStart, a.bars = false, true, bars
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// A Chinese future's 分时 day is the trading day its daily candle is made of:
// the minutes of Friday's night and Monday's sessions are one day, beginning
// at 21:00 — where 文华财经 begins it — so the 均价 is the night's prices too,
// and the dialog's window holds those minutes and no other.
func TestCnFutureIntradayNightIsTheDays(t *testing.T) {
	bars := cnNightDay()
	a, _ := cnIntradayApp(t, "SHFE:au", bars)
	day := a.intradayDayOf()
	want := cnTime(2026, 6, 5, 21, 0)
	if got := day(bars[0].T); got != want {
		t.Fatalf("the first minute begins %s, not %s",
			time.UnixMilli(got).In(cnChina).Format("01-02 15:04"), time.UnixMilli(want).In(cnChina).Format("01-02 15:04"))
	}
	for _, b := range bars {
		if got := day(b.T); got != want {
			t.Fatalf("the minute at %s is of the day beginning %s",
				time.UnixMilli(b.T).In(cnChina).Format("01-02 15:04"),
				time.UnixMilli(got).In(cnChina).Format("01-02 15:04"))
		}
	}

	// The 均价 at the close is the whole day's, its night's included.
	n := len(bars)
	_, avg, first := a.intradaySessionAvg(bars, n-1, n-1)
	if first != 0 {
		t.Fatalf("the 均价 begins at bar %d, not the night's first", first)
	}
	if got, want := avg[len(avg)-1], (330*100.0+225*200.0)/555; math.Abs(got-want) > 1e-9 {
		t.Errorf("the 均价 at the close is %v, not the day's %v", got, want)
	}

	// The dialog's window: the night's first minute to the day's close, 555
	// minutes of them.
	monday := cnTime(2026, 6, 8, 0, 0)
	from, open, to, minutes := dayWindow("SHFE:au", monday)
	if open != want || minutes != 555 {
		t.Fatalf("the dialog opens %s with %d minutes, want %s and 555",
			time.UnixMilli(open).In(cnChina).Format("01-02 15:04"), minutes,
			time.UnixMilli(want).In(cnChina).Format("01-02 15:04"))
	}
	for _, b := range bars {
		if b.T < from || b.T >= to {
			t.Fatalf("the minute at %s is outside the window",
				time.UnixMilli(b.T).In(cnChina).Format("01-02 15:04"))
		}
	}

	// Fitted as the day it is: 555 slots across the plot.
	if got, want := a.view.spacing*555, a.plotW; math.Abs(float64(got-want)) > float64(a.plotW)*0.01 {
		t.Errorf("the day fits %v across the plot, not %v", got, want)
	}
}

// The day after a holiday has no night to fill: its 分时 is 225 minutes laid
// over the plot, not 555 with an evening of emptiness before the open. The
// width is read off the day's own first bar, the evening's having held none —
// no calendar of the exchange's is kept anywhere for it.
func TestCnFutureIntradayAfterAHolidayHasNoNightToFill(t *testing.T) {
	bars := cnHolidayDay()
	a, _ := cnIntradayApp(t, "SHFE:au", bars)

	day := a.intradayDayOf()
	key := day(bars[0].T)
	for _, b := range bars {
		if got := day(b.T); got != key {
			t.Fatalf("the minute at %s is of the day beginning %s, not %s",
				time.UnixMilli(b.T).In(cnChina).Format("01-02 15:04"),
				time.UnixMilli(got).In(cnChina).Format("01-02 15:04"),
				time.UnixMilli(key).In(cnChina).Format("01-02 15:04"))
		}
	}

	// 225 slots, not 555: the day fills the plot it has.
	if got, want := a.view.spacing*225, a.plotW; math.Abs(float64(got-want)) > float64(a.plotW)*0.01 {
		t.Errorf("the day fits %v across the plot, not %v", got, want)
	}

	// The 均价 of the day back is its own.
	n := len(bars)
	_, avg, first := a.intradaySessionAvg(bars, n-1, n-1)
	if first != 0 {
		t.Fatalf("the 均价 begins at bar %d, not the day's first", first)
	}
	if got := avg[len(avg)-1]; math.Abs(got-200) > 1e-9 {
		t.Errorf("the 均价 at the close is %v, not the day's own 200", got)
	}
}

// A day's width is its minutes less its night's where its first bar is not
// the night's: the same future trades 555 minutes on a Monday and 225 on the
// day a holiday ends, and the bars say which.
func TestCnFutureDayMinutesAreItsFirstBars(t *testing.T) {
	au, _ := market.InstrumentOf("SHFE:au")
	rb, _ := market.InstrumentOf("SHFE:rb")
	for _, c := range []struct {
		in   market.Instrument
		at   int64
		want int
	}{
		{au, cnTime(2026, 6, 5, 21, 0), 555},  // a night's first bar
		{au, cnTime(2026, 10, 8, 9, 0), 225},  // the day after National Day
		{au, cnTime(2027, 2, 15, 9, 0), 225},  // and after Spring Festival
		{au, cnTime(2026, 6, 5, 22, 30), 555}, // a bar inside the night, its day's
		{au, cnTime(2026, 6, 6, 2, 0), 555},   // and one past midnight
		{rb, cnTime(2026, 6, 5, 21, 0), 345},  // its night is 21:00 to 23:00
		{rb, cnTime(2026, 10, 8, 9, 0), 225},
	} {
		if got := dayMinutesOf(c.in, c.at); got != c.want {
			t.Errorf("%s from %s trades %d minutes, want %d", c.in.ID,
				time.UnixMilli(c.at).In(cnChina).Format("2006-01-02 15:04"), got, c.want)
		}
	}
	// No night at all: a share's, and the financial futures' morning.
	for _, id := range []string{"CFFEX:IF", "CZCE:AP"} {
		in, _ := market.InstrumentOf(id)
		if got, want := dayMinutesOf(in, cnTime(2026, 10, 8, 9, 0)), in.Minutes(); got != want {
			t.Errorf("%s: %d minutes, its whole day's %d", id, got, want)
		}
	}
}
