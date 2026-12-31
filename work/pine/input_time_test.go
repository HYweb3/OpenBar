package pine

import (
	"testing"
	"time"
)

// An input.time is not one of Inputs, whose values stay in their places: its
// own come after them. Left as the script has it, it is its default, in the
// exchange's zone.
func TestInputTimeValues(t *testing.T) {
	s, err := Compile(`//@version=6
indicator("x")
a = input.int(1, "A")
t1 = input.time(timestamp(2025, 1, 1, 0, 0), "T1", tooltip = "how", group = "G")
b = input.int(2, "B")
session = input.session("0930-1600", "S")
t2 = input.time(timestamp("2025-01-01 00:00"), "T2")
plot(a * 10 + b)
plot(t1)
plot(t2)
plot(t2[1])
plot(request.security(syminfo.tickerid, "D", t1))
plot(request.security(syminfo.tickerid, "D", t2))
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Inputs) != 2 || s.Inputs[0].Title != "A" || s.Inputs[1].Title != "B" {
		t.Fatalf("inputs %+v", s.Inputs)
	}
	ts := s.Times()
	if len(ts) != 2 || ts[0].Title != "T1" || ts[0].At != 1 || ts[0].Tooltip != "how" || ts[0].Group != "G" || ts[1].Title != "T2" || ts[1].At != 2 {
		t.Fatalf("times %+v", ts)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	utc := float64(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli())
	local := float64(time.Date(2025, 1, 1, 0, 0, 0, 0, ny).UnixMilli())
	const set = 1.75e12
	var m *Machine
	for _, c := range []struct {
		in         []float64
		ab, t1, t2 float64
	}{
		{nil, 12, local, utc},
		{[]float64{3, 4}, 34, local, utc},
		{[]float64{3, 4, DefaultTime, set}, 34, local, set},
		{[]float64{3, 4, set, DefaultTime}, 34, set, utc},
		{[]float64{3, 4, 0}, 34, 0, utc}, // 1970 is a time like another
		{[]float64{3, 4}, 34, local, utc},
	} {
		m = s.Run(m, closes(1, 2, 3), c.in, 0, Env{Loc: ny, IntervalMs: 60_000, Period: "1"})
		if m.Err != nil {
			t.Fatal(m.Err)
		}
		for j, want := range []float64{c.ab, c.t1, c.t2, c.t2, c.t1, c.t2} {
			if got := m.Plots[j][2]; got != want {
				t.Errorf("%v: plot %d is %v, want %v", c.in, j, got, want)
			}
		}
		if fixed := m.FixedInputs(); len(fixed) != 3 || fixed[0].Time != c.t1 || fixed[1].Fixed != "0930-1600" || fixed[2].Time != c.t2 {
			t.Errorf("%v: %+v", c.in, fixed)
		}
	}
}
