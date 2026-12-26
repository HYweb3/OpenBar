package pine

import (
	"strconv"
	"testing"
	"time"
)

// A negative sentinel distinguishes replay from two executions in the same
// millisecond without sleeping or replacing the process clock.
func checkTimenowExecution(t *testing.T, m *Machine, from int, before, after int64) {
	t.Helper()
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	for i, got := range m.Plots[0] {
		if i < from {
			if got != -1 {
				t.Fatalf("historical bar %d replayed: timenow=%v, want sentinel -1", i, got)
			}
		} else if !(got >= float64(before) && got <= float64(after)) {
			t.Fatalf("bar %d: timenow=%v, want current execution in [%d, %d]", i, got, before, after)
		}
	}
	if m.lastFrom != from {
		t.Fatalf("replayed from %d, want %d", m.lastFrom, from)
	}
}

func TestTimenowRealtimeKeepsHistory(t *testing.T) {
	const src = `//@version=6
indicator("timenow alerts")
now = timenow
plot(now)
plot(close)
if barstate.islast
    alert(str.tostring(now, "#"), alert.freq_all)
`
	for _, tc := range []struct {
		name string
		from int
	}{
		{"automatic-prefix", 0},
		{"explicit-latest", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Compile(src)
			if err != nil {
				t.Fatal(err)
			}
			bars := closes(1, 2, 3, 4)
			m := s.Run(nil, bars, nil, 0, Env{})
			if m.Err != nil {
				t.Fatal(m.Err)
			}
			for _, close := range []float64{9, 11} {
				for i := range m.Plots[0] {
					m.Plots[0][i] = -1
				}
				bars[3].C = close
				before := time.Now().UnixMilli()
				m = s.Run(m, bars, nil, tc.from, Env{})
				checkTimenowExecution(t, m, 3, before, time.Now().UnixMilli())
				checkPlot(t, m, 1, 1, 2, 3, close)
				if len(m.AlertCalls) != 1 || m.AlertCalls[0].Bar != 3 {
					t.Fatalf("alerts after tick: %+v", m.AlertCalls)
				}
				stamp, err := strconv.ParseFloat(m.AlertCalls[0].Message, 64)
				if err != nil || stamp != m.Plots[0][3] {
					t.Fatalf("alert timestamp %q, want %v: %v", m.AlertCalls[0].Message, m.Plots[0][3], err)
				}
			}
		})
	}
}

func TestTimenowRecursiveStateOnCloseAndAppend(t *testing.T) {
	const src = `//@version=6
indicator("timenow state")
plot(timenow)
var float total = na
total := nz(total[1]) + close
var values = array.new_float()
values.push(close)
plot(total)
plot(values.sum())
plot(values.size())
plot(barstate.isconfirmed ? total : -total)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	var m *Machine
	for _, tc := range []struct {
		name   string
		closes []float64
		totals []float64
		from   int
		closed bool
	}{
		{"initial", []float64{1, 2, 3}, []float64{1, 3, 6}, 0, false},
		{"tick", []float64{1, 2, 4}, []float64{1, 3, 7}, 2, false},
		{"close", []float64{1, 2, 5}, []float64{1, 3, 8}, 2, true},
		{"append", []float64{1, 2, 5, 7}, []float64{1, 3, 8, 15}, 2, false},
		{"new-bar-tick", []float64{1, 2, 5, 9}, []float64{1, 3, 8, 17}, 3, false},
		{"new-bar-close", []float64{1, 2, 5, 9}, []float64{1, 3, 8, 17}, 3, true},
		{"second-append", []float64{1, 2, 5, 9, 11}, []float64{1, 3, 8, 17, 28}, 3, false},
	} {
		if !t.Run(tc.name, func(t *testing.T) {
			if m != nil {
				for i := range m.Plots[0] {
					m.Plots[0][i] = -1
				}
			}
			before := time.Now().UnixMilli()
			m = s.Run(m, closes(tc.closes...), nil, tc.from, Env{LastClosed: tc.closed})
			checkTimenowExecution(t, m, tc.from, before, time.Now().UnixMilli())
			checkPlot(t, m, 1, tc.totals...)
			checkPlot(t, m, 2, tc.totals...)
			for i, total := range tc.totals {
				if got := m.Plots[3][i]; got != float64(i+1) {
					t.Fatalf("bar %d: array size=%v, want %d", i, got, i+1)
				}
				if i == len(tc.totals)-1 && !tc.closed {
					total = -total
				}
				if got := m.Plots[4][i]; got != total {
					t.Fatalf("bar %d: confirmed total=%v, want %v", i, got, total)
				}
			}
		}) {
			t.FailNow()
		}
	}
}

func TestTimenowFullRebuild(t *testing.T) {
	const src = `//@version=6
indicator("timenow invalidation")
scale = input.float(2)
plot(timenow)
var float total = 0
total += close * scale
plot(total)
`
	for _, tc := range []struct {
		name   string
		closes []float64
		scale  float64
		from   int
		fresh  bool
		totals []float64
	}{
		{"input-change", []float64{1, 2, 3, 4}, 3, 0, false, []float64{3, 9, 18, 30}},
		{"history-change", []float64{1, 20, 3, 4}, 2, 0, false, []float64{2, 42, 48, 56}},
		{"out-of-order", []float64{1, 2, 3, 4}, 2, 1, false, []float64{2, 6, 12, 20}},
		{"shorter-history", []float64{1, 2, 3}, 2, 0, false, []float64{2, 6, 12}},
		{"fresh-machine", []float64{1, 2, 3, 4}, 2, 0, true, []float64{2, 6, 12, 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Compile(src)
			if err != nil {
				t.Fatal(err)
			}
			bars := closes(1, 2, 3, 4)
			inputs := []float64{2}
			m := s.Run(nil, bars, inputs, 0, Env{})
			if m.Err != nil {
				t.Fatal(m.Err)
			}
			for j := range m.Plots {
				for i := range m.Plots[j] {
					m.Plots[j][i] = -1
				}
			}
			copy(bars, closes(tc.closes...))
			bars = bars[:len(tc.closes)]
			inputs[0] = tc.scale
			if tc.fresh {
				m = nil
			}
			before := time.Now().UnixMilli()
			m = s.Run(m, bars, inputs, tc.from, Env{})
			checkTimenowExecution(t, m, 0, before, time.Now().UnixMilli())
			checkPlot(t, m, 1, tc.totals...)
		})
	}
}
