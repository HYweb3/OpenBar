package pine

import (
	"strconv"
	"strings"
)

// LogEntry is what log.info, log.warning or log.error wrote, on a bar.
type LogEntry struct {
	Bar   int
	Level string // "info", "warning" or "error"
	Msg   string
}

// maxLogs are the newest log entries a run keeps.
const maxLogs = 500

// formatText is format with {0}, {1}… put in for args, as str.format.
func formatText(m *Machine, format string, args []cx) string {
	for j, v := range args {
		t := ""
		switch v.k {
		case kStr:
			t = v.s(m)
		case kFloat:
			t = numText(v.f(m))
		}
		format = strings.ReplaceAll(format, "{"+strconv.Itoa(j)+"}", t)
	}
	return format
}

func init() {
	builtinFuncs["runtime.error"] = &bfn{params: []string{"message"}, compile: func(c *compiler, a []cx, x *callX) (cx, error) {
		if !given(a[0]) || a[0].k != kStr {
			return cx{}, errAt(x.t, "runtime.error 要一段文字，说出了什么错")
		}
		msg := a[0].s
		return cx{k: kVoid, f: func(m *Machine) float64 {
			panic(&RunError{Bar: m.i, Msg: msg(m)})
		}}, nil
	}}
	for _, level := range []string{"info", "warning", "error"} {
		builtinFuncs["log."+level] = &bfn{params: []string{"message", "arg…"}, compile: func(c *compiler, a []cx, x *callX) (cx, error) {
			if !given(a[0]) || a[0].k != kStr {
				return cx{}, errAt(x.t, "%s 的第一个参数要是文字", x.fn)
			}
			format, args := a[0].s, a[1:]
			return cx{k: kVoid, f: func(m *Machine) float64 {
				m.Logs = append(m.Logs, LogEntry{Bar: m.i, Level: level, Msg: formatText(m, format(m), args)})
				if len(m.Logs) > maxLogs {
					m.Logs = m.Logs[len(m.Logs)-maxLogs:]
				}
				return nan
			}}, nil
		}}
	}
}
