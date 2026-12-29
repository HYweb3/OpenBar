package pine

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// compileFormatTime is str.format_time(time, format, timezone): time, in
// the exchange's zone where timezone is not given or empty, written by a
// Java SimpleDateFormat pattern, as TradingView writes it.
func compileFormatTime(c *compiler, a []cx, x *callX) (cx, error) {
	params := []string{"time", "format", "timezone"}
	if err := need(x, a, params, "time"); err != nil {
		return cx{}, err
	}
	for i := 1; i < len(params); i++ {
		if given(a[i]) && a[i].k != kStr {
			return cx{}, errAt(a[i].tok, "%s 的参数 %s 要是文字", x.fn, params[i])
		}
	}
	return cx{k: kStr, s: func(m *Machine) string {
		value := a[0].f(m)
		pattern := "yyyy-MM-dd'T'HH:mm:ssZ"
		if given(a[1]) {
			pattern = a[1].s(m)
		}
		loc := m.env.Loc
		if given(a[2]) {
			if zone := a[2].s(m); zone != "" {
				var ok bool
				if loc, ok = formatTimeLocation(zone); !ok {
					m.runErr("str.format_time 认不出时区 %q", zone)
				}
			}
		}
		if math.IsNaN(value) { // na is the Unix epoch, as on TradingView
			value = 0
		}
		if math.IsInf(value, 0) || value < -0x1p63 || value >= 0x1p63 {
			m.runErr("str.format_time 的时间 %v 超出了能写的范围", value)
		}
		return formatTimeText(m, time.UnixMilli(int64(value)).In(loc), pattern)
	}}, nil
}

// formatTimeLocation is the zone of an IANA name or of UTC/GMT and an
// offset: H, HH, H:mm, HH:mm or HHmm after its sign. A zone of an offset
// alone is named as Java names it, GMT+05:30, and one of no offset GMT.
func formatTimeLocation(zone string) (*time.Location, bool) {
	if zone == "UTC" || zone == "GMT" {
		return time.FixedZone("GMT", 0), true
	}
	if offset, ok := strings.CutPrefix(zone, "UTC"); ok && offset != "" {
		return offsetZone(offset)
	}
	if offset, ok := strings.CutPrefix(zone, "GMT"); ok && (strings.HasPrefix(offset, "+") || strings.HasPrefix(offset, "-")) {
		return offsetZone(offset)
	}
	if zone == "Local" { // the machine's zone: a script's text would differ by who runs it
		return nil, false
	}
	if loc, ok := zones.Load(zone); ok {
		return loc.(*time.Location), true
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" { // "" loads as UTC, but names no zone
		return nil, false
	}
	zones.Store(zone, loc)
	return loc, true
}

// zones are the zones loaded by name: a script asks for its own on every
// bar, and each load reads the zone's file.
var zones sync.Map

// offsetZone is the zone of offset, a sign and H, HH, H:mm, HH:mm or HHmm.
func offsetZone(offset string) (*time.Location, bool) {
	if len(offset) < 2 || offset[0] != '+' && offset[0] != '-' {
		return nil, false
	}
	hours, minutes, colon := strings.Cut(offset[1:], ":")
	switch {
	case colon && len(minutes) != 2, len(hours) > 2 && (colon || len(hours) != 4):
		return nil, false
	case len(hours) == 4:
		hours, minutes = hours[:2], hours[2:]
	case !colon:
		minutes = "00"
	}
	h, errH := strconv.ParseUint(hours, 10, 8)
	mi, errM := strconv.ParseUint(minutes, 10, 8)
	if errH != nil || errM != nil || hours == "" || h > 23 || mi > 59 {
		return nil, false
	}
	seconds := int(h*3600 + mi*60)
	if seconds == 0 {
		return time.FixedZone("GMT", 0), true
	}
	if offset[0] == '-' {
		seconds = -seconds
	}
	return time.FixedZone(fmt.Sprintf("GMT%c%02d:%02d", offset[0], h, mi), seconds), true
}

// formatTimeText is at written by pattern: a run of one letter is a field,
// text in quotes and what is no letter is as it is.
func formatTimeText(m *Machine, at time.Time, pattern string) string {
	var out strings.Builder
	quoted := false
	for i := 0; i < len(pattern); {
		ch := pattern[i]
		if ch == '\'' {
			if i+1 < len(pattern) && pattern[i+1] == '\'' {
				out.WriteByte('\'')
				i += 2
			} else {
				quoted = !quoted
				i++
			}
			continue
		}
		if quoted || !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z') {
			out.WriteByte(ch)
			i++
			continue
		}
		end := i + 1
		for end < len(pattern) && pattern[end] == ch {
			end++
		}
		width := end - i
		number := -1
		switch ch {
		case 'y':
			number = at.Year()
			if width == 2 {
				number %= 100
			}
		case 'M':
			if width < 3 {
				number = int(at.Month())
			} else if width == 3 {
				out.WriteString(at.Month().String()[:3])
			} else {
				out.WriteString(at.Month().String())
			}
		case 'd':
			number = at.Day()
		case 'D':
			number = at.YearDay()
		case 'E':
			name := at.Weekday().String()
			if width < 4 {
				name = name[:3]
			}
			out.WriteString(name)
		case 'w': // the US week: from Sunday, the one of 1 January the first, in late December too
			number = 1
			if wd := int(at.Weekday()); at.Month() != time.December || at.Day()+6-wd <= 31 {
				jan1 := int(time.Date(at.Year(), 1, 1, 0, 0, 0, 0, at.Location()).Weekday())
				number = (at.YearDay()-1+jan1)/7 + 1
			}
		case 'W': // weeks from Sunday, the one of the 1st the first
			first := int(time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, at.Location()).Weekday())
			number = (at.Day()-1+first)/7 + 1
		case 'a':
			if at.Hour() < 12 {
				out.WriteString("AM")
			} else {
				out.WriteString("PM")
			}
		case 'h':
			number = (at.Hour()+11)%12 + 1
		case 'H':
			number = at.Hour()
		case 'm':
			number = at.Minute()
		case 's':
			number = at.Second()
		case 'S':
			number = at.Nanosecond() / 1_000_000
		case 'Z':
			out.WriteString(at.Format("-0700"))
		case 'z':
			if width >= 4 {
				m.runErr("str.format_time 不支持时区全名 %q，请用 z 或 Z", pattern[i:end])
			}
			name, _ := at.Zone()
			if strings.HasPrefix(name, "+") || strings.HasPrefix(name, "-") { // Etc/GMT-3's +03
				name = "GMT" + at.Format("-07:00")
			}
			out.WriteString(name)
		default:
			m.runErr("str.format_time 不支持格式符 %q", pattern[i:end])
		}
		if number >= 0 {
			text := strconv.Itoa(number)
			if width > len(text) {
				out.WriteString(strings.Repeat("0", width-len(text)))
			}
			out.WriteString(text)
		}
		i = end
	}
	if quoted {
		m.runErr("str.format_time 的格式 %q 里有引号没配对", pattern)
	}
	return out.String()
}
