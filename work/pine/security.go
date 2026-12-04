package pine

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"candle/market"
)

// request.security on the chart's own market at a longer bar size: the
// chart's bars merged into those of that size, the expression worked out
// on them by a script of its own, and each of the chart's bars given the
// value of the longer bar it is in, as TradingView gives it on bars past.
// Another market, or a shorter bar size, would take bars the chart does
// not have.

// secCall is one request.security in the script.
type secCall struct {
	id        int
	sub       *Script // the expression, run on the longer bars
	tf        string
	slots     []int // the sub script's buffers of its values: 1, or a tuple's size
	lookahead bool  // barmerge.lookahead_on: a bar has its longer bar's last values
	gaps      bool  // barmerge.gaps_on: na but on the bar a longer bar's values first show
}

// secRun is a secCall worked out on the bars of a run.
type secRun struct {
	of   []int       // by chart bar, the longer bar it is in
	vals [][]float64 // by value, by longer bar
	// the chart's bars it was worked out on: how many, and the newest
	n      int
	newest market.Bar
}

func (c *compiler) security(x *callX, sc *scope) (cx, error) {
	get := func(name string, at int) expr {
		for i, a := range x.args {
			if a.name == name || a.name == "" && i == at {
				return a.x
			}
		}
		return nil
	}
	sym, tfX, ex := get("symbol", 0), get("timeframe", 1), get("expression", 2)
	if sym == nil || tfX == nil || ex == nil {
		return cx{}, errAt(x.t, "request.security 要有品种、周期和表达式")
	}
	if n, ok := sym.(*nameRef); !ok || n.t.text != "syminfo.tickerid" && n.t.text != "syminfo.ticker" {
		return cx{}, errAt(sym.at(), "OpenBar 拿不到别的品种的数据（request.security 只支持 syminfo.tickerid）")
	}
	tfv, err := c.expr(tfX, sc)
	if err != nil {
		return cx{}, err
	}
	if tfv.k != kStr || !tfv.konst {
		return cx{}, errAt(tfX.at(), "request.security 的周期要是固定的，如 \"D\"、\"240\"")
	}
	call := &secCall{id: c.s.nsec, tf: tfv.ks}
	c.s.nsec++
	for _, p := range []struct {
		name string
		at   int
		on   *bool
	}{{"gaps", 3, &call.gaps}, {"lookahead", 4, &call.lookahead}} {
		if a := get(p.name, p.at); a != nil {
			v, err := c.expr(a, sc)
			if err != nil {
				return cx{}, err
			}
			*p.on = v.konst && truth(v.kv)
		}
	}
	// The expression, compiled as a script of its own: its buffers are of
	// the longer bars. What it reads of this script's it reads in outer.
	sub := &Script{Precision: -1, Format: "inherit", MaxLabels: defaultObjects, MaxLines: defaultObjects, MaxBoxes: defaultObjects, MaxPolylines: defaultObjects,
		src: c.s.src, declared: true, Version: c.s.Version}
	cc := &compiler{s: sub, funcs: c.funcs, methods: c.methods, types: c.types, global: &scope{vars: map[string]*variable{}},
		lazy: c.lazy, version: c.version, assigned: c.assigned, outer: sc}
	var v cx
	if tu, ok := ex.(*tupleX); ok { // [close[1], time[1]]
		xs := make([]cx, len(tu.xs))
		for j, e := range tu.xs {
			if xs[j], err = cc.expr(e, cc.global); err != nil {
				return cx{}, err
			}
			if xs[j].k != kFloat {
				return cx{}, errAt(e.at(), "request.security 的表达式要是数或 [a, b] 这样的几个数")
			}
		}
		v = cx{k: kTuple, n: len(xs), tu: func(m *Machine) []float64 {
			out := make([]float64, len(xs))
			for j, x := range xs {
				out[j] = x.f(m)
			}
			return out
		}}
	} else if v, err = cc.expr(ex, cc.global); err != nil {
		return cx{}, err
	}
	switch v.k {
	case kFloat:
		slot := cc.newBuf(false)
		call.slots = []int{slot}
		sub.run = []func(*Machine){func(m *Machine) { m.buf[slot][m.i] = v.f(m) }}
	case kTuple:
		slots := make([]int, v.n)
		for j := range slots {
			slots[j] = cc.newBuf(false)
		}
		call.slots = slots
		sub.run = []func(*Machine){func(m *Machine) {
			for j, t := range v.tu(m) {
				m.buf[slots[j]][m.i] = t
			}
		}}
	default:
		return cx{}, errAt(ex.at(), "request.security 的表达式要是数或 [a, b] 这样的几个数")
	}
	cc.finish()
	for _, w := range sub.Warnings {
		c.s.Warnings = append(c.s.Warnings, w)
	}
	call.sub = sub
	if v.k == kFloat {
		out := numX(func(m *Machine) float64 { return m.secValue(call, 0) })
		out.ref = v.ref
		return out, nil
	}
	return cx{k: kTuple, n: v.n, tu: func(m *Machine) []float64 {
		out := make([]float64, v.n)
		for j := range out {
			out[j] = m.secValue(call, j)
		}
		return out
	}}, nil
}

// outerName is name, read by request.security's expression from the script
// around it: a constant, or what is the same on every bar, as an input.
func (c *compiler) outerName(t token) (cx, bool, error) {
	if c.outer == nil {
		return cx{}, false, nil
	}
	v := c.outer.find(t.text)
	if v == nil {
		return cx{}, false, nil
	}
	if v.konst != nil {
		k := *v.konst
		k.tok = t
		return k, true, nil
	}
	if !v.simple || v.k != kFloat && v.k != kStr {
		return cx{}, true, errAt(t, "request.security 里的 %s 是按图表的 K 线算的，OpenBar 还不能把它搬到别的周期上算", t.text)
	}
	slot := v.slot
	if v.k == kStr {
		return cx{k: kStr, simple: true, s: func(m *Machine) string { return m.parent.str[slot] }}, true, nil
	}
	return cx{k: kFloat, simple: true, ref: v.ref, f: func(m *Machine) float64 { p := m.parent; return p.buf[slot][p.i] }}, true, nil
}

// secValue is value j of call on the bar m is on.
func (m *Machine) secValue(call *secCall, j int) float64 {
	r := m.secs[call.id]
	if r == nil || r.n != len(m.bars) || r.newest != m.bars[len(m.bars)-1] {
		r = m.secRun(call)
		if m.secs == nil {
			m.secs = map[int]*secRun{}
		}
		m.secs[call.id] = r
	}
	// The longer bar whose values bar i has: its own once it is done, on
	// the last of the chart's bars in it, and before that the one before,
	// but with lookahead.
	at := func(i int) int {
		if i < 0 {
			return -1
		}
		k := r.of[i]
		if !call.lookahead && i < len(m.bars)-1 && r.of[i+1] == k {
			k--
		}
		return k
	}
	k := at(m.i)
	if k < 0 || call.gaps && at(m.i-1) == k {
		return nan
	}
	return r.vals[j][k]
}

// secRun merges the chart's bars into call's longer ones and runs its
// expression on them.
func (m *Machine) secRun(call *secCall) *secRun {
	bars := m.bars
	r := &secRun{of: make([]int, len(bars)), n: len(bars), newest: bars[len(bars)-1]}
	tf := call.tf
	if tf == m.env.Period || tfMillis(tf, m.env) <= m.env.IntervalMs {
		tf = "" // the chart's own bars
	}
	var long []market.Bar
	key := int64(math.MinInt64)
	for i, b := range bars {
		k := b.T
		if tf != "" {
			k = m.periodOf(tf, b.T)
		}
		if len(long) == 0 || k != key {
			key = k
			long = append(long, b)
		} else {
			l := &long[len(long)-1]
			l.H, l.L, l.C, l.V = max(l.H, b.H), min(l.L, b.L), b.C, l.V+b.V
		}
		r.of[i] = len(long) - 1
	}
	env := m.env
	if tf != "" {
		env.Period, env.IntervalMs, env.LastClosed = tf, tfMillis(tf, m.env), false
	}
	sub := &Machine{s: call.sub, parent: m}
	sub = call.sub.Run(sub, long, nil, 0, env)
	if sub.Err != nil {
		panic(&RunError{Bar: m.i, Msg: "request.security: " + sub.Err.Error()})
	}
	r.vals = make([][]float64, len(call.slots))
	for j, slot := range call.slots {
		r.vals[j] = slices.Clone(sub.buf[slot][:len(long)])
	}
	return r
}

// tfMillis is how long a bar of tf is, as "5", "240", "D", "3D", "W", "M"
// or "30S"; the chart's for "".
func tfMillis(tf string, env Env) int64 {
	if tf == "" {
		return env.IntervalMs
	}
	num, unit := tf, byte(0)
	if last := tf[len(tf)-1]; last < '0' || last > '9' {
		num, unit = tf[:len(tf)-1], strings.ToUpper(tf[len(tf)-1:])[0]
	}
	n := int64(1)
	if num != "" {
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 {
			return env.IntervalMs
		}
		n = int64(v)
	}
	switch unit {
	case 0:
		return n * 60_000
	case 'S':
		return n * 1000
	case 'D':
		return n * 86_400_000
	case 'W':
		return n * 7 * 86_400_000
	case 'M':
		return n * 30 * 86_400_000
	}
	return env.IntervalMs
}
