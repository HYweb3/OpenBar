package pine

import (
	"testing"
	"time"
)

// runTZ compiles a timestamp script and runs it in the given chart location.
func runTZ(t *testing.T, src string, loc *time.Location) float64 {
	t.Helper()
	s, err := Compile(src)
	if err != nil {
		t.Fatalf("compile %q: %v", src, err)
	}
	bars := closes(1)
	m := s.Run(nil, bars, nil, 0, Env{IntervalMs: 3_600_000, Period: "60", Loc: loc})
	if m.Err != nil {
		t.Fatalf("run %q: %v", src, m.Err)
	}
	return m.Plots[0][0]
}

// timestamp() accepts a leading time-zone string, as Pine does, and resolves
// the wall-clock date in that zone. Each case states the expected UTC instant.
func TestTimestampWithTimezone(t *testing.T) {
	t.Skip("superseded by upstream v0.20.3 compileTimestamp: timestamp(timezone, year, ...) is rejected at compile time; use a zone inside the date string instead")
	utc := time.UTC
	cases := []struct {
		name string
		src  string
		loc  *time.Location // chart zone, used by the no-zone overload
		want time.Time      // expected instant in UTC
	}{
		{
			name: "no zone uses chart location",
			src:  `indicator("x")` + "\nplot(timestamp(2024, 1, 2, 3, 4, 5))",
			loc:  time.FixedZone("chart", 2*3600), // UTC+2
			want: time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("chart", 2*3600)),
		},
		{
			name: "timezone overload GMT+8",
			src:  `indicator("x")` + "\nplot(timestamp(\"GMT+8\", 2024, 1, 2, 3, 4, 5))",
			loc:  utc,
			want: time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("+8", 8*3600)),
		},
		{
			name: "timezone overload GMT-5",
			src:  `indicator("x")` + "\nplot(timestamp(\"GMT-5\", 2024, 6, 15, 12, 0, 0))",
			loc:  utc,
			want: time.Date(2024, 6, 15, 12, 0, 0, 0, time.FixedZone("-5", -5*3600)),
		},
		{
			name: "timezone with minutes GMT+5:30",
			src:  `indicator("x")` + "\nplot(timestamp(\"GMT+5:30\", 2024, 3, 10, 8, 0, 0))",
			loc:  utc,
			want: time.Date(2024, 3, 10, 8, 0, 0, 0, time.FixedZone("+5:30", 5*3600+30*60)),
		},
		{
			name: "UTC keyword",
			src:  `indicator("x")` + "\nplot(timestamp(\"UTC\", 2024, 1, 1, 0, 0, 0))",
			loc:  time.FixedZone("chart", 9*3600),
			want: time.Date(2024, 1, 1, 0, 0, 0, 0, utc),
		},
		{
			name: "IANA name",
			src:  `indicator("x")` + "\nplot(timestamp(\"Asia/Shanghai\", 2024, 1, 1, 0, 0, 0))",
			loc:  utc,
			want: time.Date(2024, 1, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600)),
		},
		{
			name: "named timezone argument",
			src:  `indicator("x")` + "\nplot(timestamp(timezone = \"GMT+8\", year = 2024, month = 1, day = 2, hour = 3, minute = 4, second = 5))",
			loc:  utc,
			want: time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("+8", 8*3600)),
		},
		{
			name: "unknown zone falls back to chart",
			src:  `indicator("x")` + "\nplot(timestamp(\"Not/AZone\", 2024, 1, 2, 3, 4, 5))",
			loc:  time.FixedZone("chart", 3*3600),
			want: time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("chart", 3*3600)),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runTZ(t, tc.src, tc.loc)
			want := float64(tc.want.UnixMilli())
			if got != want {
				t.Fatalf("timestamp = %v (%s), want %v (%s)", got,
					time.UnixMilli(int64(got)).UTC().Format(time.RFC3339),
					want, tc.want.UTC().Format(time.RFC3339))
			}
		})
	}
}

// The single date-string overload, as used by saved strategies for backtest
// boundaries: timestamp("01 Jan 2024 00:00 +0000").
func TestTimestampDateStringLocal(t *testing.T) {
	t.Skip("superseded by upstream v0.20.3 TestTimestampDateString: date strings are compile-time constants in UTC by default")
	cases := []struct {
		name string
		src  string
		loc  *time.Location
		want time.Time
	}{
		{
			name: "Pine dd MMM yyyy with offset",
			src:  `indicator("x")` + "\nplot(timestamp(\"01 Jan 2024 00:00 +0000\"))",
			loc:  time.FixedZone("chart", 8*3600),
			want: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name: "Pine dd MMM yyyy non-zero offset",
			src:  `indicator("x")` + "\nplot(timestamp(\"15 Jun 2024 12:30 +0530\"))",
			loc:  time.UTC,
			want: time.Date(2024, 6, 15, 12, 30, 0, 0, time.FixedZone("+5:30", 5*3600+30*60)),
		},
		{
			name: "ISO with offset",
			src:  `indicator("x")` + "\nplot(timestamp(\"2024-03-10T08:00:00+08:00\"))",
			loc:  time.UTC,
			want: time.Date(2024, 3, 10, 8, 0, 0, 0, time.FixedZone("+8", 8*3600)),
		},
		{
			name: "date only uses UTC, as TradingView has it",
			src:  `indicator("x")` + "\nplot(timestamp(\"2024-01-02\"))",
			loc:  time.FixedZone("chart", 2*3600),
			want: time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runTZ(t, tc.src, tc.loc)
			want := float64(tc.want.UnixMilli())
			if got != want {
				t.Fatalf("timestamp = %v (%s), want %v (%s)", got,
					time.UnixMilli(int64(got)).UTC().Format(time.RFC3339),
					want, tc.want.UTC().Format(time.RFC3339))
			}
		})
	}
}

// pineLocation directly covers offset parsing and fallback boundaries.
func TestPineLocation(t *testing.T) {
	fallback := time.FixedZone("fallback", 7*3600)
	cases := []struct {
		spec string
		want int // offset seconds; fallback marker -99999
	}{
		{"", -99999},
		{"UTC", 0},
		{"GMT", 0},
		{"GMT+8", 8 * 3600},
		{"GMT-5", -5 * 3600},
		{"UTC+5:30", 5*3600 + 30*60},
		{"GMT+0", 0},
		{"gmt+3", 3 * 3600},
		{" Asia/Shanghai ", 8 * 3600},
		{"Nonsense", -99999},
	}
	for _, tc := range cases {
		loc := pineLocation(tc.spec, fallback)
		if tc.want == -99999 {
			if loc != fallback {
				t.Fatalf("pineLocation(%q) = %v, want fallback", tc.spec, loc)
			}
			continue
		}
		_, off := time.Date(2024, 1, 1, 0, 0, 0, 0, loc).Zone()
		if off != tc.want {
			t.Fatalf("pineLocation(%q) offset = %d, want %d", tc.spec, off, tc.want)
		}
	}
}
