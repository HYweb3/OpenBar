package pine

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"candle/lang"
	"candle/market"
)

// request.security on bars the chart has not: another market's at any bar
// size, or the chart's own market at a shorter one. Env.Security gives the
// bars; the expression is worked out on them by a script of its own, and
// each chart bar is given the value of the bar closed by the time it
// closes, never one still forming (lookahead off). With lookahead on, a
// chart bar takes the bar holding its open, as TradingView does; with gaps
// on, a value shows on the chart bar where a new bar of the request comes
// in only, na on the others.

// extRun is what a request.security took from Env.Security on a run.
type extRun struct {
	sym, tf   string // as asked of Env.Security
	pending   bool
	n         int
	first     int64
	prev      market.Bar // the bars as given: their count, first open, last two
	last      market.Bar
	off, on   []int // by chart bar: the newest bar closed as it closes; the one holding its open
	lookahead bool  // a value was read with lookahead: the newest bar's changes matter
	lower     bool
	start     []int        // first intrabar opening inside each chart bar
	raw       []market.Bar // lower_tf's complete source snapshot, before Heikin-Ashi
}

// externalOf is the market and the bar size request.security asks for when
// the chart's bars cannot give them; ok is false for the chart's own market
// at its bar size or a longer one.
func (m *Machine) externalOf(rawSym, rawTF string) (sym, tf string, ok bool) {
	sym = market.FromTradingView(strings.TrimPrefix(rawSym, "__ha__:"))
	tf = rawTF
	if tf == "" {
		tf = m.env.Period
	}
	if sym == "" || sym == m.env.Ticker || sym == market.FromTradingView(m.env.Ticker) {
		if tf == m.env.Period || tfMillis(tf, m.env) >= m.env.IntervalMs {
			return "", "", false
		}
		sym = m.env.Ticker
	}
	return sym, tf, true
}

// secExternal works call out on the bars Env.Security gives for sym and tf.
func (m *Machine) secExternal(call *secCall, r *secRun, rawTF, rawSym, sym, tf string) *secRun {
	if m.env.Security == nil {
		m.runErr("%s 要 %s 的 %s K 线，这里没有能取数据的行情源（如 pinecheck 离线检查），OpenBar 不会拿别的 K 线顶替", call.kind.name(), sym, tf)
	}
	got, err := m.env.Security(sym, tf)
	if r == nil || r.ext == nil || r.tf != rawTF || r.sym != rawSym {
		r = &secRun{tf: rawTF, sym: rawSym, sub: &Machine{s: call.sub, parent: m}, ext: &extRun{sym: sym, tf: tf}}
	}
	r.generation = m.generation
	e := r.ext
	lower := call.kind == secLowerTF
	e.lower = lower
	switch {
	case errors.Is(err, ErrSecurityPending):
		*e = extRun{sym: sym, tf: tf, pending: true, lower: lower}
		return r
	case lower && (err != nil && call.ignoreSymbol(m) || err == nil && len(got) == 0):
		*e = extRun{sym: sym, tf: tf, pending: err != nil, lower: true}
		e.align(m, nil)
		return r
	case err != nil:
		m.runErr("%s 取不到 %s 的 %s K 线：%s", call.kind.name(), sym, tf, err.Error())
	case len(got) == 0:
		m.runErr("%s 取不到 %s 的 %s K 线：%s", call.kind.name(), sym, tf, lang.T("没有 K 线"))
	}
	if lower {
		got = sortedIntrabars(got)
	}
	from := 0
	switch {
	case e.pending || e.n == 0:
	case len(got) == e.n && got[0].T == e.first && (e.n < 2 || got[e.n-2] == e.prev) && got[e.n-1].T == e.last.T:
		from = e.n - 1
		if got[e.n-1] == e.last {
			from = e.n // nothing new
		}
	}
	if from < len(got) {
		long := append(r.long[:from], got[from:]...)
		if strings.HasPrefix(rawSym, "__ha__:") {
			heikinAshi(long, got, from)
		}
		env := m.env
		env.Ticker, env.Period, env.IntervalMs, env.LastClosed = sym, tf, tfMillis(tf, m.env), false
		sub := call.sub.Run(r.sub, long, nil, from, env)
		if sub.Err != nil {
			panic(&RunError{Bar: m.i, Msg: "request.security: " + sub.Err.Error()})
		}
		r.sub, r.long = sub, long
	}
	e.pending, e.n, e.first, e.last = false, len(got), got[0].T, got[len(got)-1]
	if len(got) > 1 {
		e.prev = got[len(got)-2]
	}
	if lower {
		e.raw = slices.Clone(got)
	}
	e.align(m, r.long)
	return r
}

// heikinAshi makes long's bars from from on the Heikin-Ashi candles of raw.
func heikinAshi(long, raw []market.Bar, from int) {
	for i := from; i < len(long); i++ {
		b := raw[i]
		haC := (b.O + b.H + b.L + b.C) / 4
		haO := (b.O + b.C) / 2
		if i > 0 {
			haO = (long[i-1].O + long[i-1].C) / 2
		}
		long[i].O, long[i].C = haO, haC
		long[i].H, long[i].L = max(b.H, haO, haC), min(b.L, haO, haC)
	}
}

// align finds, for each chart bar, the newest of ext closed by the time it
// closes, and the one holding its open. A bar closes as the next opens or
// its length after its open, whichever is first; the chart's newest bar,
// while it forms, sees only bars known closed: those a newer one followed,
// or closed by its open.
func (e *extRun) align(m *Machine, ext []market.Bar) {
	bars, n := m.bars, len(m.bars)
	e.off, e.on = resize(e.off, n), resize(e.on, n)
	if e.lower {
		e.start = resize(e.start, n)
	}
	end := func(k int) int64 {
		t := barEnd(ext[k].T, e.tf, m.env)
		if k+1 < len(ext) {
			t = min(t, ext[k+1].T)
		}
		return t
	}
	k, h, start := -1, -1, 0
	for i, b := range bars {
		closes := m.chartClose(i)
		for k+1 < len(ext) && end(k+1) <= closes {
			k++
		}
		for h+1 < len(ext) && ext[h+1].T <= b.T {
			h++
		}
		off := k
		if i == n-1 && !m.env.LastClosed && off == len(ext)-1 && off >= 0 && end(off) > b.T {
			off--
		}
		e.off[i], e.on[i] = off, h
		if e.lower {
			for start < len(ext) && ext[start].T < b.T {
				start++
			}
			e.start[i] = start
		}
	}
}

func (m *Machine) chartClose(i int) int64 {
	closes := barEnd(m.bars[i].T, m.env.Period, m.env)
	if i+1 < len(m.bars) {
		closes = min(closes, m.bars[i+1].T)
	}
	return closes
}

func sortedIntrabars(bars []market.Bar) []market.Bar {
	order := func(a, b market.Bar) int { return cmp.Compare(a.T, b.T) }
	if slices.IsSortedFunc(bars, order) {
		return bars
	}
	bars = slices.Clone(bars)
	slices.SortFunc(bars, order)
	return bars
}

func resize(s []int, n int) []int {
	if cap(s) < n {
		return make([]int, n)
	}
	return s[:n]
}

// value is the request's value in slot on chart bar i.
func (e *extRun) value(r *secRun, slot, i int, lookahead, gaps bool) float64 {
	if e.pending {
		return nan
	}
	at := e.off
	if lookahead {
		e.lookahead, at = true, e.on
	}
	k := at[i]
	if k < 0 || gaps && i > 0 && at[i-1] == k {
		return nan
	}
	return r.sub.buf[slot][k]
}

// secsChanged is whether the bars Env.Security gives a request of the last
// run have changed in a way the chart's bars before the one opening at open
// would see: then the script runs again from the first bar.
func (m *Machine) secsChanged(env Env, open int64) bool {
	for _, r := range m.secs {
		e := r.ext
		if e == nil {
			continue
		}
		if e.pending || env.Security == nil {
			return true
		}
		got, err := env.Security(e.sym, e.tf)
		if e.lower {
			if err != nil || len(got) != e.n {
				return true
			}
			if e.n == 0 {
				continue
			}
			got = sortedIntrabars(got)
			// The newest intrabar moves with every tick; only the chart bar
			// it opens in sees it.
			last := e.n - 1
			if !slices.Equal(got[:last], e.raw[:last]) || got[last] != e.raw[last] && min(got[last].T, e.raw[last].T) < open {
				return true
			}
			continue
		}
		if err != nil || len(got) != e.n || got[0].T != e.first || e.n > 1 && got[e.n-2] != e.prev {
			return true
		}
		if e.lookahead && got[e.n-1] != e.last {
			return true
		}
	}
	return false
}
