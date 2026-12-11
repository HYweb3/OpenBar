package pine

import (
	"fmt"
	"math"
	"reflect"
	"testing"
)

// DeepEqual treats NaNs as unequal and signed zeros as equal. Compare the
// float bits, including those in drawings and strategy trade records.
func equalPineValue(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Float64:
		return math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !equalPineValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
	case reflect.Slice:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !equalPineValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return equalPineValue(a.Elem(), b.Elem())
	case reflect.Int, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint32:
		return a.Uint() == b.Uint()
	case reflect.String:
		return a.String() == b.String()
	case reflect.Bool:
		return a.Bool() == b.Bool()
	default:
		return reflect.DeepEqual(a.Interface(), b.Interface())
	}
	return true
}

func compareMachines(t *testing.T, m, want *Machine) {
	t.Helper()
	if m.Err != nil || want.Err != nil {
		t.Fatalf("execution failed: %v / %v", m.Err, want.Err)
	}
	a, b := reflect.ValueOf(m).Elem(), reflect.ValueOf(want).Elem()
	for i := 0; i < a.NumField(); i++ {
		f := a.Type().Field(i)
		if f.IsExported() && !equalPineValue(a.Field(i), b.Field(i)) {
			t.Fatalf("%s differs after replay from %d", f.Name, m.lastFrom)
		}
	}
	for _, pair := range [][2]any{{m.Labels(), want.Labels()}, {m.Lines(), want.Lines()}, {m.Boxes(), want.Boxes()}, {m.LineFills(), want.LineFills()}, {m.Polylines(), want.Polylines()}, {m.Tables(), want.Tables()}} {
		if !equalPineValue(reflect.ValueOf(pair[0]), reflect.ValueOf(pair[1])) {
			t.Fatalf("%T differs after replay from %d", pair[0], m.lastFrom)
		}
	}
}

func TestLiveCloseParity(t *testing.T) {
	scripts := map[string]*Script{}
	for _, name := range []string{"chan", "smc", "linreg", "rsi_div", "supertrend", "strat_ma_cross", "strat_supertrend", "strat_trend"} {
		scripts[name] = shippedScript(t, name)
	}
	for name, body := range map[string]string{
		"confirmed":    "plot(barstate.isconfirmed ? close : open)",
		"last-history": "plot(barstate.islastconfirmedhistory ? close : na)\nplot(last_bar_index)",
		"security":     "[c,h] = request.security(syminfo.tickerid, \"4H\", [close, ta.ema(high, 3)])\nplot(c)\nplot(h)\nplot(request.security(syminfo.tickerid, \"60\", barstate.isconfirmed ? close : open))",
		"lookahead":    "plot(request.security(ticker.heikinashi(syminfo.tickerid), \"4H\", close, lookahead=barmerge.lookahead_on))",
		"locals": `var float a = na
a := nz(a[1]) + close
plot(a[6])
plot(a[bar_index % 17])
var p = array.from(1, 2, 3)
if barstate.islast
    x = p.pop()
    p.push(close)
    p.set(0, x)
    p.reverse()
plot(p.first())`,
		"objects": `var t = table.new(position.top_right, 1, 1)
var a = array.new<chart.point>()
if barstate.islast
    a.push(chart.point.from_index(bar_index - 1, high))
    a.push(chart.point.from_index(bar_index, close))
    polyline.new(a)
    table.cell(t, 0, 0, str.tostring(close))
    label.new(bar_index, close, str.tostring(a.size()))`,
	} {
		s, err := Compile("//@version=6\nindicator(\"test\")\n" + body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		scripts[name] = s
	}
	for name, s := range scripts {
		t.Run(name, func(t *testing.T) {
			bars := testBars(264)
			env := Env{IntervalMs: 3600000, Period: "60"}
			var m *Machine
			for n := 258; n <= len(bars); n++ {
				for _, closed := range []bool{false, true} {
					env.LastClosed = closed
					bars[n-1].C += 0.125
					m = s.Run(m, bars[:n], nil, 0, env)
					want := s.Run(nil, bars[:n], nil, 0, env)
					t.Run(fmt.Sprintf("%d-%t", n, closed), func(t *testing.T) { compareMachines(t, m, want) })
					if closed || n > 258 {
						if (name == "chan" || name == "smc") && m.lastFrom == 0 {
							t.Fatal("unexpected full replay")
						}
						if name == "security" || name == "lookahead" {
							for _, request := range m.secs {
								if request.sub.lastFrom == 0 {
									t.Fatal("security expression rebuilt its closed history")
								}
							}
						}
					}
				}
			}
		})
	}
}

func TestLiveCalendarInvalidation(t *testing.T) {
	s, err := Compile("//@version=6\nindicator(\"dates\")\nplot(time(\"D\"))")
	if err != nil {
		t.Fatal(err)
	}
	bars := testBars(200)
	day := int64(86400000)
	calendar := func(offset int64) func(int64) int64 {
		return func(ts int64) int64 { return (ts+offset)/day*day - offset }
	}
	env := Env{Period: "60", IntervalMs: 3600000, DayOf: calendar(0)}
	m := s.Run(nil, bars, nil, 0, env)
	env.DayOf = calendar(0)
	env.LastClosed = true
	m = s.Run(m, bars, nil, 0, env)
	if m.lastFrom != len(bars)-1 {
		t.Fatal("equivalent calendar replayed history")
	}
	env.DayOf = calendar(3600000)
	env.LastClosed = false
	m = s.Run(m, bars, nil, 0, env)
	compareMachines(t, m, s.Run(nil, bars, nil, 0, env))
	if m.lastFrom != 0 {
		t.Fatal("calendar change missed")
	}
}

func TestLiveCloseInvalidation(t *testing.T) {
	s, err := Compile("//@version=6\nindicator(\"test\")\np=input.float(2)\nplot(ta.cum(close*p))")
	if err != nil {
		t.Fatal(err)
	}
	bars := testBars(200)
	params := []float64{3}
	env := Env{}
	m := s.Run(nil, bars, params, 0, env)
	bars[42].C++
	env.LastClosed = true
	m = s.Run(m, bars, params, 0, env)
	compareMachines(t, m, s.Run(nil, bars, params, 0, env))
	params[0] = 4
	env.LastClosed = false
	m = s.Run(m, bars, params, 0, env)
	compareMachines(t, m, s.Run(nil, bars, params, 0, env))
}
