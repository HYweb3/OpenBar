package pine

import (
	"strconv"
	"strings"

	"candle/lang"
)

// LogEntry is what log.info, log.warning or log.error wrote, on a bar.
type LogEntry struct {
	Bar   int
	Level string // "info", "warning" or "error"
	Msg   string
}

// maxLogs are the newest log entries a run keeps.
const maxLogs = 500

// formatText is format with {0}, {1}… put in for args, as Java's
// MessageFormat: a quote starts or ends quoted text, two are one quote,
// {i} and {i,number[,pattern]} write a number by a DecimalFormat pattern
// (#,##0.### by default). A {i,date…}, {i,time…} or {i,choice…} writes a
// number as str.tostring does, and a placeholder of no argument stays as
// it is.
func formatText(m *Machine, format string, args []cx) string {
	type value struct {
		text   string
		number float64
	}
	values := make([]value, len(args))
	for j, v := range args {
		switch v.k {
		case kStr:
			values[j].text = v.s(m)
		case kFloat:
			values[j].number = v.f(m)
		}
	}
	var out strings.Builder
	quoted := false
	for i := 0; i < len(format); {
		switch ch := format[i]; {
		case ch == '\'':
			if i+1 < len(format) && format[i+1] == '\'' {
				out.WriteByte('\'')
				i += 2
			} else {
				quoted = !quoted
				i++
			}
		case quoted:
			out.WriteByte(ch)
			i++
		case ch == '}':
			out.WriteByte(ch)
			i++
		case ch == '{':
			end := strings.IndexByte(format[i+1:], '}')
			if end < 0 {
				out.WriteString(format[i:])
				return out.String()
			}
			end += i + 1
			parts := strings.SplitN(format[i+1:end], ",", 3)
			if len(parts) == 1 || strings.TrimSpace(parts[1]) == "number" {
				innerQuote := false
				for end = i + 1; end < len(format); end++ {
					if format[end] == '\'' {
						if end+1 < len(format) && format[end+1] == '\'' {
							end++
						} else {
							innerQuote = !innerQuote
						}
					} else if !innerQuote && format[end] == '}' {
						break
					}
				}
				if end == len(format) {
					out.WriteString(format[i:])
					return out.String()
				}
				parts = strings.SplitN(format[i+1:end], ",", 3)
			}
			j, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil || j < 0 {
				out.WriteString(format[i : end+1])
				i = end + 1
				continue
			}
			numberFormat := len(parts) > 1 && strings.TrimSpace(parts[1]) == "number"
			switch {
			case j >= len(args) || !given(args[j]):
				out.WriteString(format[i : end+1])
			case args[j].k != kFloat:
				if numberFormat {
					panic(&RunError{Bar: m.i, Msg: lang.F("str.format 的 {%d,number} 要一个数字，这里给的是文字", j)})
				}
				out.WriteString(values[j].text)
			case len(parts) > 1 && !numberFormat:
				out.WriteString(numText(values[j].number))
			default:
				pattern := messageStyles[""]
				if len(parts) == 3 {
					pattern = strings.TrimSpace(parts[2])
				}
				if named, ok := messageStyles[pattern]; ok && pattern != "" {
					pattern = named
				}
				text, ok := decimalText(values[j].number, pattern)
				if !ok {
					panic(&RunError{Bar: m.i, Msg: lang.F("str.format 写不了数字格式 %q", pattern)})
				}
				out.WriteString(text)
			}
			i = end + 1
		default:
			out.WriteByte(ch)
			i++
		}
	}
	return out.String()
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
				text := format(m)
				if len(args) > 0 && given(args[0]) { // log.info(message) is message as it is
					text = formatText(m, text, args)
				}
				m.Logs = append(m.Logs, LogEntry{Bar: m.i, Level: level, Msg: text})
				if len(m.Logs) > maxLogs {
					m.Logs = m.Logs[len(m.Logs)-maxLogs:]
				}
				return nan
			}}, nil
		}}
	}
}
