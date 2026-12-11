package market

import (
	"testing"
	"time"
)

// cnDate is a day of China's, at h:m, as the Unix ms a bar carries.
func cnDate(y int, mo time.Month, d, h, m int) int64 {
	return time.Date(y, mo, d, h, m, 0, 0, shanghai).UnixMilli()
}

// cnClock is a time as China reads it, for a test's failure to be read.
func cnClock(ms int64) string {
	return time.UnixMilli(ms).In(shanghai).Format("2006-01-02 15:04")
}

// A night's minutes are the day after its own: the evening that begins at
// 21:00 on a trading day belongs to the trading day that follows it, so
// Friday's evening, Saturday's small hours and Monday's three sessions all
// begin at the same 21:00, and 21:00 itself begins the day it opens — a day
// line drawn there is the one the daily candle is made of, and no line is
// drawn in the middle of a night.
func TestCnFutureNightIsTheTradingDaysEve(t *testing.T) {
	au, _ := InstrumentOf("SHFE:au")
	friday := cnDate(2026, 6, 5, 21, 0)
	for _, c := range []struct{ at, want int64 }{
		{friday, friday},
		{cnDate(2026, 6, 5, 21, 1), friday},
		{cnDate(2026, 6, 5, 23, 59), friday},
		{cnDate(2026, 6, 6, 0, 0), friday}, // Saturday's small hours: Friday's night
		{cnDate(2026, 6, 6, 2, 30), friday},
		{cnDate(2026, 6, 8, 0, 0), friday}, // Monday's midnight...
		{cnDate(2026, 6, 8, 9, 5), friday},
		{cnDate(2026, 6, 8, 14, 59), friday},
		{cnDate(2026, 6, 8, 15, 0), friday},
		{cnDate(2026, 6, 8, 21, 0), cnDate(2026, 6, 8, 21, 0)}, // Monday's evening: Tuesday's day
	} {
		if got := au.SessionStart(c.at); got != c.want {
			t.Errorf("the minute at %s begins %s, want %s", cnClock(c.at), cnClock(got), cnClock(c.want))
		}
	}
}

// The days either side of a holiday are days of their own, each held as one:
// the exchange held no night on the evening before, but the day still begins
// where a day line can be drawn, and no minute of one day is filed under
// another.
func TestCnFutureEachDayAroundAHolidayIsOneDay(t *testing.T) {
	au, _ := InstrumentOf("SHFE:au")
	before := cnDate(2026, 9, 30, 15, 0) // the last day before National Day...
	back := cnDate(2026, 10, 8, 9, 0)    // ...and the day the exchange reopened
	after := cnDate(2026, 10, 9, 9, 0)   //
	night := cnDate(2026, 10, 8, 21, 0)  // the first evening back, which trades
	for _, c := range []struct {
		at, want int64
	}{
		{before, au.SessionStart(cnDate(2026, 9, 29, 21, 0))},
		{back, au.SessionStart(back)},
		{cnDate(2026, 10, 8, 14, 59), au.SessionStart(back)},
		{after, night},
		{cnDate(2026, 10, 9, 14, 59), night},
	} {
		if got := au.SessionStart(c.at); got != c.want {
			t.Errorf("the minute at %s begins %s, want %s", cnClock(c.at), cnClock(got), cnClock(c.want))
		}
	}
	// One day each, and no two the same: 09-30's, 10-08's, 10-09's.
	keys := []int64{au.SessionStart(before), au.SessionStart(back), au.SessionStart(after)}
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if keys[i] == keys[j] {
				t.Errorf("the days at %s and %s are the same day", cnClock(keys[i]), cnClock(keys[j]))
			}
		}
	}
}

// A product trading no night begins its day at its own open, and a midnight
// is its date's day: the day bar TqSdk stamps at a midnight is the trading
// day's own, not the evening's before.
func TestCnFutureNoNightOpensAtItsDay(t *testing.T) {
	for _, c := range []struct {
		id    string
		opens time.Duration
	}{
		{"CZCE:AP", 9 * time.Hour},
		{"CFFEX:IF", 9*time.Hour + 30*time.Minute},
	} {
		in, _ := InstrumentOf(c.id)
		monday := cnDate(2026, 6, 1, 0, 0)
		want := monday + int64(c.opens/time.Millisecond)
		for _, at := range []int64{monday, want, want + 3*3_600_000, want + 5*3_600_000} {
			if got := in.SessionStart(at); got != want {
				t.Errorf("%s: the minute at %s begins %s, want %s", c.id, cnClock(at), cnClock(got), cnClock(want))
			}
		}
	}
}
