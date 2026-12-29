package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"

	"candle/lang"
	"candle/market"
)

// quarters are four 15-minute bars to each of bars, making it exactly: the
// first opens at its open, the second reaches its high, the third its low,
// the last closes at its close.
func quarters(bars []market.Bar) []market.Bar {
	var out []market.Bar
	for _, b := range bars {
		m1, m2, m3 := b.O+(b.C-b.O)/4, b.O+(b.C-b.O)/2, b.O+3*(b.C-b.O)/4
		path := [][2]float64{{b.O, m1}, {m1, m2}, {m2, m3}, {m3, b.C}}
		for i, p := range path {
			q := market.Bar{T: b.T + int64(i)*900_000, O: p[0], C: p[1], H: max(p[0], p[1]), L: min(p[0], p[1]), V: b.V / 4}
			if i == 1 {
				q.H = b.H
			}
			if i == 2 {
				q.L = b.L
			}
			out = append(out, q)
		}
	}
	return out
}

// klineServer answers Binance's klines of iv, 15 minutes unless set, from
// bars, as Binance does: up to limit of them opening at or before endTime.
type klineServer struct {
	bars  []market.Bar
	iv    string
	mu    sync.Mutex
	asked []string
}

func (s *klineServer) RoundTrip(r *http.Request) (*http.Response, error) {
	q := r.URL.Query()
	s.mu.Lock()
	s.asked = append(s.asked, q.Get("interval")+" "+q.Get("endTime"))
	s.mu.Unlock()
	end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	rows := [][]any{}
	if q.Get("interval") == cmp.Or(s.iv, "15m") {
		var got []market.Bar
		for _, b := range s.bars {
			if b.T <= end {
				got = append(got, b)
			}
		}
		for _, b := range got[max(len(got)-limit, 0):] {
			f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
			rows = append(rows, []any{b.T, f(b.O), f(b.H), f(b.L), f(b.C), f(b.V)})
		}
	}
	body, _ := json.Marshal(rows)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func barsNear(a, b market.Bar) bool {
	return a.T == b.T && a.O == b.O && a.H == b.H && a.L == b.L && a.C == b.C && almostEq(a.V, b.V, 1e-6)
}

// Stepping by 15 minutes on an hour chart: the hour forms quarter by
// quarter, back and forth across hours; an order fills inside an hour, at
// a quarter's price; back to the chart's bars shows the hour whole.
func TestReplayStepsSmallerBars(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	full := slices.Clone(a.bars)
	at := len(full) - 80
	sub := quarters(full)
	sell := full[at+1].H * 1.01 // a quarter of the next hour spikes past it
	sub[4*(at+1)+3].H = full[at+1].H * 1.02
	srv := &klineServer{bars: sub}
	a.bin.HTTP = &http.Client{Transport: srv}
	tt := newTester(a, true)
	click(t, tt, "回放")
	tt.ClickAt(testPoint(barX(a, at), chartTop(a)+200))
	tt.Frame()
	r := &a.replay
	if !r.active || r.cut != at {
		t.Fatalf("replay at %d: %+v", r.cut, r.active)
	}

	a.spawn = func(f func()) { f() }
	click(t, tt, "步进周期")
	quarter, _ := intervalOf("15m")
	click(t, tt, quarter.name())
	a.spawn = func(func()) {}
	if !r.subbed() || r.step != "15m" || r.cut != at || len(a.bars) != at+1 || !barsNear(a.bars[at], full[at]) {
		t.Fatalf("stepping by quarters: subbed %v cut %d bars %d last %+v want %+v", r.subbed(), r.cut, len(a.bars), a.bars[len(a.bars)-1], full[at])
	}
	if len(srv.asked) == 0 || len(srv.asked) > replayStepPages || srv.asked[0] != "15m "+strconv.FormatInt(full[len(full)-1].T+hourMs-1, 10) {
		t.Fatalf("asked %v", srv.asked)
	}
	q := sub[4*(at+1) : 4*(at+3)] // the next two hours'
	develop := func(n int) market.Bar {
		b := market.Bar{T: full[at+1].T, O: q[0].O, H: q[0].H, L: q[0].L}
		for _, s := range q[:n] {
			b.H, b.L, b.V = max(b.H, s.H), min(b.L, s.L), b.V+s.V
		}
		b.C = q[n-1].C
		return b
	}
	for n := 1; n <= 3; n++ {
		click(t, tt, "步进")
		if r.cut != at+1 || len(a.bars) != at+2 || !barsNear(a.bars[at+1], develop(n)) {
			t.Fatalf("%d quarters in: cut %d, bars %d, forming %+v want %+v", n, r.cut, len(a.bars), a.bars[len(a.bars)-1], develop(n))
		}
	}
	shot(t, tt, "replay-substep-dark")
	click(t, tt, "退一步")
	if !barsNear(a.bars[at+1], develop(2)) {
		t.Fatalf("back a quarter: %+v", a.bars[at+1])
	}

	click(t, tt, "买入")
	if p := r.sim.only(); p.Side != 1 || p.Entry != q[1].C || p.Time != q[1].T {
		t.Fatalf("bought inside the hour: %+v, want %v at %d", p, q[1].C, q[1].T)
	}
	if a.replayStep(-1) || r.subCut != slices.IndexFunc(r.sub, func(b market.Bar) bool { return b.T == q[1].T }) {
		t.Fatal("stepped back before the buy")
	}
	if !r.sim.setStop(r.sim.only().ID, false, sell, q[1].C) {
		t.Fatal("no take-profit on the long")
	}
	click(t, tt, "步进")
	if len(r.sim.Trades) != 0 {
		t.Fatalf("sold before reaching %v: %+v", sell, r.sim.Trades)
	}
	click(t, tt, "步进")
	if len(r.sim.Trades) != 1 || r.sim.Trades[0].ExitTime != q[3].T || r.sim.Trades[0].Exit != max(q[3].O, sell) {
		t.Fatalf("the limit inside the hour: %+v", r.sim.Trades)
	}

	click(t, tt, "步进") // into the next hour
	if r.cut != at+2 || len(a.bars) != at+3 || !barsNear(a.bars[at+1], full[at+1]) || !barsNear(a.bars[at+2], market.Bar{T: q[4].T, O: q[4].O, H: q[4].H, L: q[4].L, C: q[4].C, V: q[4].V}) {
		t.Fatalf("across the hour: cut %d bars %d", r.cut, len(a.bars))
	}

	click(t, tt, "步进周期")
	click(t, tt, "逐根（图表周期）")
	if r.subbed() || r.step != "" || len(a.bars) != at+3 || !barsNear(a.bars[at+2], full[at+2]) {
		t.Fatalf("back to hours: subbed %v bars %d last %+v", r.subbed(), len(a.bars), a.bars[len(a.bars)-1])
	}
	click(t, tt, "步进")
	if r.cut != at+3 || !barsNear(a.bars[at+3], full[at+3]) {
		t.Fatalf("an hour's step: cut %d", r.cut)
	}

	click(t, tt, "退出回放")
	if r.active || r.subbed() || r.step != "" || len(a.bars) != len(full) {
		t.Fatalf("exit left %d bars, replay %+v", len(a.bars), r.active)
	}
}

// Where the feed has none of the smaller bars for the cut's bar, the replay
// keeps to the chart's and says so.
func TestReplayStepsFallBack(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	a.bin.HTTP = &http.Client{Transport: &klineServer{}}
	tt := newTester(a, true)
	a.bars = a.bars[:len(a.bars):len(a.bars)]
	a.cutAt(len(a.bars) - 50)
	tt.Frame()
	a.spawn = func(f func()) { f() }
	a.setReplayStep("15m")
	a.spawn = func(func()) {}
	tt.Frame()
	quarter, _ := intervalOf("15m")
	if a.replay.subbed() || a.replay.step != "" || !tt.HasText(lang.F("取不到这段时间的%s K 线，仍按图表周期回放", quarter.name())) {
		t.Fatalf("fell back: subbed %v step %q", a.replay.subbed(), a.replay.step)
	}
	if !a.replayStep(1) || a.replay.cut != len(a.bars)-1 {
		t.Fatal("the chart's steps stopped")
	}

	a.notices = nil // told in Chinese before the switch
	lang.Set("en")
	a.publishUI()
	t.Cleanup(func() { lang.Set("") })
	tt.Frame()
	tt.Frame()
	click(t, tt, "Step size")
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("English step menu showed Chinese: %q", s)
		}
	}
}
