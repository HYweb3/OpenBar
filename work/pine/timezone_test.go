package pine

import (
	"math"
	"testing"
	"time"

	"candle/market"
)

// The calendar functions read a time in the zone they are given, as an IANA
// name or an offset, and time() its session in it: 14:30 UTC on 2 November
// 2026 is 09:30 in New York, and 23:30 of the same day in Tokyo.
func TestTimezoneArguments(t *testing.T) {
	at := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC).UnixMilli()
	na := math.NaN()
	for _, c := range []struct {
		expr string
		want float64
	}{
		{`hour(time)`, 14},
		{`hour(time, "America/New_York")`, 9},
		{`hour(time, "UTC-5")`, 9},
		{`minute(time, "GMT+0530")`, 0},
		{`dayofmonth(time + 3600000, "Asia/Tokyo")`, 3},
		{`dayofweek(time + 3600000, "Asia/Tokyo")`, 3},
		{`time("30", "0930-1600", "America/New_York")`, float64(at)},
		{`time("30", "0930-1600", "UTC-5")`, float64(at)},
		{`time("30", "0930-1600", "UTC+9")`, na},
		{`time("30", "0000-0000")`, float64(at)},
		{`time("30", "1700-1700")`, float64(at)},
		{`time("30", "0000-0000:2")`, float64(at)}, // a Monday
		{`time("30", "0000-0000:17")`, na},
		// The zone is the session's alone: the day stays the exchange's.
		{`time("D", "", "America/New_York")`, float64(at - 14*3_600_000 - 30*60_000)},
	} {
		m := runEnv(t, "//@version=6\nindicator(\"x\")\nplot("+c.expr+")", []market.Bar{{T: at, O: 1, H: 1, L: 1, C: 1}},
			Env{IntervalMs: 1_800_000, Period: "30", Loc: time.UTC, DayOf: func(t int64) int64 { return t / 86_400_000 * 86_400_000 }})
		if got := m.Plots[0][0]; got != c.want && !(math.IsNaN(got) && math.IsNaN(c.want)) {
			t.Errorf("%s = %v, want %v", c.expr, got, c.want)
		}
	}
}
