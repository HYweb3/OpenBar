package market

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"
)

func secondBars(n int, step int64) []Bar {
	start := time.Date(2026, 6, 1, 9, 0, 0, 0, shanghai).UnixMilli()
	var bars []Bar
	for i := range n {
		p := float64(500 + i)
		bars = append(bars, Bar{T: start + int64(i)*step, O: p, H: p + 1, L: p - 1, C: p + 0.5, V: 2})
	}
	return bars
}

// TqSdk has bars of seconds as of any length: set_chart asks for 5, 15 and
// 30 seconds by their nanoseconds, the newest come and the page before them,
// and the newest bar streams as it changes (#113).
func TestTqSdkSeconds(t *testing.T) {
	series := map[string][]Bar{}
	for _, s := range []int64{5, 15, 30} {
		series["KQ.m@SHFE.au/"+strconv.FormatInt(s*1_000_000_000, 10)] = secondBars(40, s*1000)
	}
	f := newFakeTq(t, series)
	tq := &TqSdk{}
	tq.SetLogin("me", "secret")
	for _, c := range []struct {
		iv  string
		ns  int64
		ms  int64
		key string
	}{
		{"5s", 5_000_000_000, 5_000, "KQ.m@SHFE.au/5000000000"},
		{"15s", 15_000_000_000, 15_000, "KQ.m@SHFE.au/15000000000"},
		{"30s", 30_000_000_000, 30_000, "KQ.m@SHFE.au/30000000000"},
	} {
		want := series[c.key]
		got, err := tq.Klines(t.Context(), "SHFE:au", c.iv, 0, 10)
		if err != nil || len(got) != 10 || got[9] != want[39] || got[1].T-got[0].T != c.ms {
			t.Fatalf("%s newest: %v %v", c.iv, got, err)
		}
		older, err := tq.Klines(t.Context(), "SHFE:au", c.iv, want[20].T, 5)
		if err != nil || len(older) != 5 || older[4] != want[20] || older[0] != want[16] {
			t.Fatalf("%s up to bar 20: %v %v", c.iv, older, err)
		}
		f.mu.Lock()
		asked := slices.Clone(f.durations)
		f.durations = nil
		f.mu.Unlock()
		if len(asked) != 2 || asked[0] != c.ns || asked[1] != c.ns {
			t.Fatalf("%s: set_chart asked for durations %v, want %d", c.iv, asked, c.ns)
		}
	}

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	got := make(chan Bar, 8)
	go tq.Stream(ctx, "SHFE:au", "15s", func(b Bar, _ bool, _ int64) { got <- b })
	newest := series["KQ.m@SHFE.au/15000000000"][39]
	for {
		select {
		case b := <-got:
			if b == newest {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the newest 15-second bar did not stream")
		}
	}
}
