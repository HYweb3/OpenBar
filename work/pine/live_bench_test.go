package pine

import (
	"os"
	"runtime"
	"testing"
)

func shippedScript(t testing.TB, name string) *Script {
	t.Helper()
	src, err := os.ReadFile("../indicators/" + name + ".pine")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Compile(string(src))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func BenchmarkLivePine(b *testing.B) {
	for _, name := range []string{"chan", "smc"} {
		for _, mode := range []string{"tick", "close"} {
			b.Run(name+"/"+mode, func(b *testing.B) {
				bars := testBars(3000)
				s := shippedScript(b, name)
				env := Env{Period: "60", IntervalMs: 3600000}
				m := s.Run(nil, bars, nil, 0, env)
				if m.Err != nil {
					b.Fatal(m.Err)
				}
				for b.Loop() {
					from := len(bars) - 1
					if mode == "close" {
						env.LastClosed = !env.LastClosed
						from = 0
					}
					bars[len(bars)-1].C = bars[len(bars)-1].O
					if env.LastClosed || bars[len(bars)-1].V == 100 {
						bars[len(bars)-1].C += 0.25
						bars[len(bars)-1].V = 101
					} else {
						bars[len(bars)-1].V = 100
					}
					m = s.Run(m, bars, nil, from, env)
					if m.Err != nil {
						b.Fatal(m.Err)
					}
				}
			})
		}
	}
}

// Each iteration includes both calls a chart makes when one bar closes and
// its successor arrives. Restart outside the timer to keep the chart size fixed.
func BenchmarkPineCloseAndAppend(b *testing.B) {
	for _, name := range []string{"chan", "smc"} {
		b.Run(name, func(b *testing.B) {
			bars := testBars(3128)
			s := shippedScript(b, name)
			env := Env{Period: "60", IntervalMs: 3600000}
			n := 3000
			m := s.Run(nil, bars[:n], nil, 0, env)
			if m.Err != nil {
				b.Fatal(m.Err)
			}
			for b.Loop() {
				if n == len(bars) {
					b.StopTimer()
					n = 3000
					m = s.Run(nil, bars[:n], nil, 0, env)
					if m.Err != nil {
						b.Fatal(m.Err)
					}
					b.StartTimer()
				}
				env.LastClosed = true
				m = s.Run(m, bars[:n], nil, 0, env)
				if m.Err != nil {
					b.Fatal(m.Err)
				}
				n++
				env.LastClosed = false
				m = s.Run(m, bars[:n], nil, 0, env)
				if m.Err != nil {
					b.Fatal(m.Err)
				}
			}
		})
	}
}

func BenchmarkResidentPine(b *testing.B) {
	names := []string{"chan", "linreg", "rsi_div", "smc", "supertrend", "ichimoku", "dmi", "patterns"}
	b.Run("all", func(b *testing.B) { benchResident(b, names) })
	for _, name := range names {
		b.Run(name, func(b *testing.B) { benchResident(b, []string{name}) })
	}
}

func benchResident(b *testing.B, names []string) {
	bars := testBars(5000)
	scripts := make([]*Script, len(names))
	for i, name := range names {
		scripts[i] = shippedScript(b, name)
	}
	for b.Loop() {
		var start, end runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&start)
		ms := make([]*Machine, len(scripts))
		for i, s := range scripts {
			ms[i] = s.Run(nil, bars, nil, 0, Env{IntervalMs: 3600000, Period: "60"})
			if ms[i].Err != nil {
				b.Fatal(ms[i].Err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&end)
		b.ReportMetric(float64(int64(end.HeapAlloc)-int64(start.HeapAlloc)), "resident-B")
		runtime.KeepAlive(ms)
	}
}
