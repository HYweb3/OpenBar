package pine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"candle/market"
)

func TestFormatTimeDateText(t *testing.T) {
	for _, tt := range []struct {
		name, period, want string
		dateFormat         float64
	}{
		{"intraday European", "60", " • 29.02.2024 20:05", 1},
		{"intraday American", "60", " • 02/29/2024 20:05", 0},
		{"daily European", "D", " • 29.02.2024", 1},
		{"daily American", "D", " • 02/29/2024", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Compile(`//@version=6
indicator("format time")
dateFormat = input.bool(true)
f_dateText(int t) =>
    dFmt = dateFormat ? "dd.MM.yyyy" : "MM/dd/yyyy"
    tFmt = timeframe.isintraday ? " HH:mm" : ""
    " • " + str.format_time(t, dFmt + tFmt, syminfo.timezone)
text = f_dateText(time)
label.new(bar_index, high, text)
log.info(text)
`)
			if err != nil {
				t.Fatal(err)
			}
			bars := []market.Bar{{T: time.Date(2024, 2, 29, 12, 5, 6, 0, time.UTC).UnixMilli(), H: 1}}
			env := Env{Loc: time.FixedZone("UTC+8", 8*3600), Period: tt.period, IntervalMs: 3_600_000}
			if tt.period == "D" {
				env.IntervalMs = 86_400_000
			}
			m := s.Run(nil, bars, []float64{tt.dateFormat}, 0, env)
			checkFormatTimeOutput(t, m, tt.want)
		})
	}
}

func checkFormatTimeOutput(t *testing.T, m *Machine, want ...string) {
	t.Helper()
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	labels := m.Labels()
	if len(labels) != len(want) || len(m.Logs) != len(want) {
		t.Fatalf("labels = %+v, logs = %+v, want %q", labels, m.Logs, want)
	}
	for i, text := range want {
		if labels[i].Text != text || m.Logs[i].Msg != text || m.Logs[i].Bar != i {
			t.Errorf("bar %d: label = %q, log = %+v, want %q", i, labels[i].Text, m.Logs[i], text)
		}
	}
}

func TestFormatTimeLabels(t *testing.T) {
	for _, tt := range []struct {
		name, args, want string
	}{
		{"default", `0`, "1970-01-01T00:00:00+0000"},
		{"default named", `time = 0`, "1970-01-01T00:00:00+0000"},
		{"default format named zone", `timezone = "UTC+8", time = 0`, "1970-01-01T08:00:00+0800"},
		{"named reordered", `timezone = "UTC+8", format = "dd.MM.yyyy HH:mm", time = 0`, "01.01.1970 08:00"},
		{"format only", `0, "MM/dd/yyyy"`, "01/01/1970"},
		{"zero GMT", `0, "yyyy-MM-dd HH:mm Z z", "GMT"`, "1970-01-01 00:00 +0000 GMT"},
		{"UTC positive hour", `0, "HH:mm Z z", "UTC+8"`, "08:00 +0800 GMT+08:00"},
		{"UTC is Java's GMT", `0, "z", "UTC"`, "GMT"},
		{"IANA offset name", `0, "z", "Asia/Kathmandu"`, "GMT+05:30"},
		{"empty zone is the exchange's", `0, "HH:mm z", ""`, "00:00 UTC"},
		{"GMT negative minutes", `0, "yyyy-MM-dd HH:mm Z", "GMT-03:30"`, "1969-12-31 20:30 -0330"},
		{"UTC compact minutes", `0, "HH:mm Z", "UTC+0530"`, "05:30 +0530"},
		{"UTC negative compact", `0, "yyyy-MM-dd HH:mm Z", "UTC-0330"`, "1969-12-31 20:30 -0330"},
		{"UTC one digit minutes", `0, "HH:mm Z", "UTC+5:45"`, "05:45 +0545"},
		{"UTC negative zero", `0, "HH:mm Z", "UTC-0"`, "00:00 +0000"},
		{"GMT padded hours", `0, "HH:mm Z", "GMT+08"`, "08:00 +0800"},
		{"IANA GMT alias", `0, "HH:mm Z", "GMT0"`, "00:00 +0000"},
		{"IANA Etc offset sign", `0, "yyyy-MM-dd HH:mm Z", "Etc/GMT+5"`, "1969-12-31 19:00 -0500"},
		{"IANA Kathmandu", `0, "HH:mm Z", "Asia/Kathmandu"`, "05:30 +0530"},
		{"negative timestamp", `-1, "yyyy-MM-dd HH:mm:ss.SSS", "UTC"`, "1969-12-31 23:59:59.999"},
		{"millisecond padding", `7, "s S SS SSS SSSS", "UTC"`, "0 7 07 007 0007"},
		{"millisecond no truncation", `777, "S SS SSS", "UTC"`, "777 777 777"},
		{"numeric timestamp", `7.9, "ss.SSS", "UTC"`, "00.007"},
		{"midnight twelve hour", `0, "h hh a H HH", "UTC"`, "12 12 AM 0 00"},
		{"noon twelve hour", `43200000, "h hh a H HH", "UTC"`, "12 12 PM 12 12"},
		{"afternoon twelve hour", `46800000, "h hh a H HH", "UTC"`, "1 01 PM 13 13"},
		{"na default", `na`, "1970-01-01T00:00:00+0000"},
		{"na numeric", `float(na), "yyyy-MM-dd HH:mm:ss Z", "America/New_York"`, "1969-12-31 19:00:00 -0500"},
		{"quoted literal", `0, "'Date and time:' yyyy-MM-dd'T'HH:mm:ss 'o''clock' ''", "UTC"`, "Date and time: 1970-01-01T00:00:00 o'clock '"},
		{"all quoted", `0, "'yyyy 中午 z'", "UTC"`, "yyyy 中午 z"},
		{"punctuation", `0, "(yyyy)/MM/dd • HH:mm [ss]", "UTC"`, "(1970)/01/01 • 00:00 [00]"},
		{"empty format", `0, "", "UTC"`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, m := run(t, fmt.Sprintf("//@version=6\nindicator(\"format time\")\ntext = str.format_time(%s)\nlabel.new(bar_index, high, text)\nlog.info(text)\n", tt.args), closes(1))
			checkFormatTimeOutput(t, m, tt.want)
		})
	}
}

func TestFormatTimeCalendarTokens(t *testing.T) {
	for _, tt := range []struct {
		name, format, want string
		at                 time.Time
	}{
		{
			"leap day", "y yy yyy yyyy yyyyy | M MM MMM MMMM | d dd D DD DDD | E EE EEE EEEE | w ww W WW",
			"2024 24 2024 2024 02024 | 2 02 Feb February | 29 29 60 60 060 | Thu Thu Thu Thursday | 9 09 5 05",
			time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC),
		},
		{"year end", "yyyy-MM-dd DDD EEEE", "2024-12-31 366 Tuesday", time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC)},
		{"single digits", "d dd D DD DDD m mm s ss", "1 01 1 01 001 5 05 6 06", time.Date(2024, 1, 1, 0, 5, 6, 0, time.UTC)},
		// Java's US weeks start on Sunday: TradingView's w is not the ISO week.
		{"first Sunday", "EEE w W", "Sun 2 2", time.Date(2024, 1, 7, 0, 0, 0, 0, time.UTC)},
		{"week of 1 January in December", "w", "1", time.Date(2024, 12, 29, 0, 0, 0, 0, time.UTC)},
		{"Sunday 1 January", "w W", "1 1", time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"sixth week of a month", "W", "6", time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := fmt.Sprintf("//@version=6\nindicator(\"calendar\")\ntext = str.format_time(%d, %s, \"UTC\")\nlabel.new(bar_index, high, text)\nlog.info(text)\n", tt.at.UnixMilli(), strconv.Quote(tt.format))
			_, m := run(t, src, closes(1))
			checkFormatTimeOutput(t, m, tt.want)
		})
	}
}

func TestFormatTimeDefaultLocationAndDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Compile(`//@version=6
indicator("DST")
text = str.format_time(time) + " | " + str.format_time(time, "yyyy-MM-dd HH:mm Z z", "America/New_York")
label.new(bar_index, high, text)
log.info(text)
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC), "2024-01-15T07:00:00-0500 | 2024-01-15 07:00 -0500 EST"},
		{time.Date(2024, 7, 15, 12, 0, 0, 0, time.UTC), "2024-07-15T08:00:00-0400 | 2024-07-15 08:00 -0400 EDT"},
		{time.Date(2024, 3, 10, 6, 59, 0, 0, time.UTC), "2024-03-10T01:59:00-0500 | 2024-03-10 01:59 -0500 EST"},
		{time.Date(2024, 3, 10, 7, 0, 0, 0, time.UTC), "2024-03-10T03:00:00-0400 | 2024-03-10 03:00 -0400 EDT"},
		{time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC), "2024-11-03T01:30:00-0400 | 2024-11-03 01:30 -0400 EDT"},
		{time.Date(2024, 11, 3, 6, 30, 0, 0, time.UTC), "2024-11-03T01:30:00-0500 | 2024-11-03 01:30 -0500 EST"},
	} {
		t.Run(tt.at.String(), func(t *testing.T) {
			m := s.Run(nil, []market.Bar{{T: tt.at.UnixMilli(), H: 1}}, nil, 0, Env{Loc: loc})
			checkFormatTimeOutput(t, m, tt.want)
		})
	}
}

func TestFormatTimeDynamicArguments(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("dynamic time")
fmt = bar_index % 2 == 0 ? "yyyy-MM-dd HH:mm" : "HH:mm z"
zone = bar_index == 1 ? "UTC+8" : "GMT-03:30"
text = str.format_time(time, fmt, zone)
label.new(bar_index, high, text)
log.info(text)
`, closes(1, 2, 3))
	checkFormatTimeOutput(t, m, "1969-12-31 20:30", "09:00 GMT+08:00", "1969-12-31 22:30")
}

func TestFormatTimeInputRerun(t *testing.T) {
	s, err := Compile(`//@version=6
indicator("time inputs")
offset = input.int(0)
fmt = input.string("yyyy-MM-dd HH:mm", options = ["yyyy-MM-dd HH:mm", "HH:mm z"])
zone = input.string("UTC", options = ["UTC", "GMT-03:30"])
text = str.format_time(time + offset, fmt, zone)
label.new(bar_index, high, text)
log.info(text)
`)
	if err != nil {
		t.Fatal(err)
	}
	var m *Machine
	for _, tt := range []struct {
		inputs []float64
		want   string
	}{
		{[]float64{0, 0, 0}, "1970-01-01 00:00"},
		{[]float64{3_600_000, 1, 1}, "21:30 GMT-03:30"},
		{[]float64{0, 0, 0}, "1970-01-01 00:00"},
	} {
		m = s.Run(m, closes(1), tt.inputs, 0, Env{})
		checkFormatTimeOutput(t, m, tt.want)
	}
}

func TestFormatTimeCompileErrors(t *testing.T) {
	for _, tt := range []struct{ args, message string }{
		{``, "少了参数 time"},
		{`format = "yyyy"`, "少了参数 time"},
		{`"0"`, "参数 time 要是数值"},
		{`0, 1`, "参数 format 要是文字"},
		{`0, "yyyy", 1`, "参数 timezone 要是文字"},
		{`0, format = na`, "参数 format 要是文字"},
		{`0, timezone = na`, "参数 timezone 要是文字"},
		{`0, zone = "UTC"`, "没有叫 zone 的参数"},
		{`0, "yyyy", "UTC", 1`, "最多 3 个参数"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			_, err := Compile(fmt.Sprintf("//@version=6\nindicator(\"time error\")\nlabel.new(bar_index, high, str.format_time(%s))\n", tt.args))
			var ce *Error
			if !errors.As(err, &ce) || !strings.Contains(ce.Msg, tt.message) {
				t.Fatalf("error = %v, want compile error containing %q", err, tt.message)
			}
		})
	}
}

func TestFormatTimeRunErrors(t *testing.T) {
	for _, tt := range []struct{ args, message string }{
		{`0, "yyyy-MM-dd'T", "UTC"`, `"yyyy-MM-dd'T"`},
		{`0, "yyyy Q", "UTC"`, `"Q"`},
		{`0, "yyyy X", "UTC"`, `"X"`},
		{`0, "zzzz", "UTC"`, `"zzzz"`},
		{`math.pow(10, 30), "yyyy", "UTC"`, "1e+30"},
		{`-math.pow(10, 30), "yyyy", "UTC"`, "-1e+30"},
		{`math.exp(1000), "yyyy", "UTC"`, "+Inf"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			checkFormatTimeRunError(t, tt.args, tt.message)
		})
	}
	for _, zone := range []string{"Local", "Mars/Olympus", "UTC+", "UTC++8", "GMT+24", "GMT-03:60", "UTC+053", "UTC+5:3", "UTC+01:00:00", "UTC+aa", "UTC+ 8", "UTC+2360"} {
		t.Run(zone, func(t *testing.T) {
			checkFormatTimeRunError(t, `0, "yyyy", `+strconv.Quote(zone), strconv.Quote(zone))
		})
	}
}

func checkFormatTimeRunError(t *testing.T, args, message string) {
	t.Helper()
	src := fmt.Sprintf("//@version=6\nindicator(\"time error\")\nif bar_index == 2\n    label.new(bar_index, high, str.format_time(%s))\n", args)
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	m := s.Run(nil, closes(1, 2, 3), nil, 0, Env{})
	var re *RunError
	if !errors.As(m.Err, &re) || re.Bar != 2 || !strings.Contains(re.Msg, "str.format_time") || !strings.Contains(re.Msg, message) {
		t.Fatalf("error = %v, want RunError on bar 2 containing %q", m.Err, message)
	}
}

func TestFormatTimeConcurrentRuns(t *testing.T) {
	s, err := Compile(`//@version=6
indicator("concurrent time")
zone = input.string("UTC", options = ["UTC", "America/New_York", "UTC+8", "GMT-03:30"])
text = str.format_time(time, "yyyy-MM-dd HH:mm Z", zone)
label.new(bar_index, high, text)
log.info(text)
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1970-01-01 00:00 +0000", "1969-12-31 19:00 -0500", "1970-01-01 08:00 +0800", "1969-12-31 20:30 -0330"}
	for i := range 16 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			for range 8 {
				m := s.Run(nil, closes(1), []float64{float64(i % len(want))}, 0, Env{})
				checkFormatTimeOutput(t, m, want[i%len(want)])
			}
		})
	}
}
