package pine

import (
	"math"
	"slices"
	"strings"

	"candle/lang"
)

// arrays are a machine's arrays by id. A variable holding an array holds
// its id; ids are never used again, so an id kept from a bar whose arrays
// are gone finds nothing. An array lives while a var reaches it (see
// sweep).
type arrays struct {
	byID      map[int][]float64
	refs      map[int]bool // those of chart.points or objects of the script's own types, which live while they do
	next      int
	recording bool
	cutoff    int
	before    []arrayPrior
	// The texts they hold, each held as its place here: one text, one
	// number, so that comparing the numbers compares the texts.
	texts   []string
	textIDs map[string]float64
}

// intern is the number a container holds s as.
func (m *Machine) intern(s string) float64 {
	if id, ok := m.arrs.textIDs[s]; ok {
		return id
	}
	if m.arrs.textIDs == nil {
		m.arrs.textIDs = map[string]float64{}
	}
	id := float64(len(m.arrs.texts))
	m.arrs.textIDs[s] = id
	m.arrs.texts = append(m.arrs.texts, s)
	return id
}

// text is the text a container holds as id; na, "".
func (m *Machine) text(id float64) string {
	if math.IsNaN(id) || id < 0 || int(id) >= len(m.arrs.texts) {
		return ""
	}
	return m.arrs.texts[int(id)]
}

// elemIn is v as a container of elem holds it: a text by its number.
func elemIn(elem string, v cx, fn string) (cx, error) {
	switch {
	case !given(v) || isNaX(v):
		return v, nil
	case elem == "string" && v.k == kStr:
		s := v.s
		return numX(func(m *Machine) float64 { return m.intern(s(m)) }), nil
	case elem == "string":
		return cx{}, errAt(v.tok, "%s 这里要文字", fn)
	case v.k != kFloat:
		return cx{}, errAt(v.tok, "%s 这里要数值", fn)
	}
	return v, nil
}

// elemOut is an element of a container r, f its number, as a value.
func elemOut(r ref, f func(*Machine) float64) cx {
	if r.elem == "string" {
		return cx{k: kStr, s: func(m *Machine) string { return m.text(f(m)) }}
	}
	out := numX(f)
	out.ref = r.elemRef()
	return out
}

// elemText is an element of a container of elem as text, as str.tostring
// writes a number.
func (m *Machine) elemText(elem string, v float64) string {
	if elem == "string" {
		return m.text(v)
	}
	return numText(v)
}

type arrayPrior struct {
	id, index      int
	old            float64
	values, backup []float64
	refs           bool
}

func (a *arrays) checkpoint(restore bool) {
	if restore {
		for id := a.cutoff + 1; id <= a.next; id++ {
			delete(a.byID, id)
			delete(a.refs, id)
		}
		for i := len(a.before) - 1; i >= 0; i-- {
			p := a.before[i]
			id := p.id
			copy(p.values, p.backup)
			if p.index >= 0 {
				p.values[p.index] = p.old
			}
			a.byID[id] = p.values
			if p.refs {
				a.refs[id] = true
			}
		}
		a.next = a.cutoff
	}
	clear(a.before)
	a.before = a.before[:0]
	a.cutoff = a.next
	a.recording = !restore
}
func (a *arrays) changing(id, index int, bulk bool) {
	if !a.recording || id > a.cutoff {
		return
	}
	p := arrayPrior{id: id, values: a.byID[id], index: index, refs: a.refs[id]}
	if index >= 0 {
		p.old = p.values[index]
	}
	if bulk {
		p.backup = slices.Clone(p.values)
	}
	a.before = append(a.before, p)
}

// maxArray is Pine's limit on an array's size.
const maxArray = 100_000

func (m *Machine) runErr(format string, args ...any) {
	panic(&RunError{Bar: m.i, Msg: lang.F(format, args...)})
}

func (m *Machine) newArray(v []float64, refs bool) float64 {
	if len(v) > maxArray {
		m.runErr("数组最多 %d 个元素", maxArray)
	}
	m.arrs.next++
	m.arrs.byID[m.arrs.next] = v
	if refs {
		if m.arrs.refs == nil {
			m.arrs.refs = map[int]bool{}
		}
		m.arrs.refs[m.arrs.next] = true
	}
	return float64(m.arrs.next)
}

func (m *Machine) array(id float64) []float64 {
	v, ok := m.arrs.byID[int(id)]
	if math.IsNaN(id) || !ok {
		m.runErr("数组是 na")
	}
	return v
}

// index is i of an array of n elements, from the end when negative from
// v6 on; before v6 a negative i is out of range.
func (m *Machine) index(i float64, n int, upto int) int {
	k := int(i)
	if k < 0 && m.s.Version >= 6 {
		k += n
	}
	if math.IsNaN(i) || k < 0 || k >= upto {
		// More elements fit any index but na, and a negative one before v6
		// unless the array is empty, as for pop or last.
		short := !math.IsNaN(i) && (i >= 0 || m.s.Version >= 6 || n == 0)
		panic(&RunError{Bar: m.i, Msg: lang.F("数组下标 %v 超出范围（数组有 %d 个元素）", i, n), ArrayIndexOutOfBounds: short})
	}
	return k
}

// arrOp is a function on an array: what it is given after the array, and
// what it does with the array and those values.
type arrOp struct {
	params   []string
	required int   // how many of params a call must give
	gives    vkind // kFloat a value, kVoid nothing
	newArr   bool  // the value is an array's id, of what the array holds
	elem     bool  // the value is one of its elements
	run      func(m *Machine, id float64, a []float64, v [3]float64) float64
}

func store(m *Machine, id float64, a []float64) {
	if len(a) > maxArray {
		m.runErr("数组最多 %d 个元素", maxArray)
	}
	m.arrs.byID[int(id)] = a
}

func numbers(a []float64) []float64 {
	out := make([]float64, 0, len(a))
	for _, v := range a {
		if !math.IsNaN(v) {
			out = append(out, v)
		}
	}
	return out
}

func sorted(a []float64) []float64 {
	s := numbers(a)
	slices.Sort(s)
	return s
}

// percentileLinear is TradingView's percentile p of a by linear
// interpolation, as PyneCore measured it: the 1-based rank n·p/100 + 0.5
// of a sorted with its na last, held to the ends. A rank between two
// values is na where a holds any na; an empty a or na p is na.
func percentileLinear(a []float64, p float64) float64 {
	n := len(a)
	if n == 0 || math.IsNaN(p) {
		return nan
	}
	s := sorted(a)
	pos := float64(n)*p/100 + 0.5
	if r := math.Round(pos); math.Abs(pos-r) < 1e-9 {
		pos = r
	}
	switch {
	case pos <= 1:
		if len(s) == 0 {
			return nan
		}
		return s[0]
	case pos >= float64(n):
		if len(s) < n {
			return nan
		}
		return s[n-1]
	}
	lo := int(pos)
	frac := pos - float64(lo)
	switch {
	case frac == 0 && lo <= len(s):
		return s[lo-1]
	case frac == 0 || len(s) < n:
		return nan
	}
	return s[lo-1]*(1-frac) + s[lo]*frac
}

func variance(a []float64, biased float64) float64 {
	s := numbers(a)
	n := float64(len(s))
	if n == 0 || biased == 0 && n < 2 {
		return nan
	}
	mean := 0.0
	for _, v := range s {
		mean += v
	}
	mean /= n
	sq := 0.0
	for _, v := range s {
		sq += (v - mean) * (v - mean)
	}
	if biased == 0 {
		return sq / (n - 1)
	}
	return sq / n
}

func eqNa(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }

var arrOps = map[string]arrOp{
	"size": {gives: kFloat, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 { return float64(len(a)) }},
	"get": {params: []string{"index"}, gives: kFloat, elem: true, run: func(m *Machine, _ float64, a []float64, v [3]float64) float64 {
		return a[m.index(v[0], len(a), len(a))]
	}},
	"set": {params: []string{"index", "value"}, gives: kVoid, run: func(m *Machine, _ float64, a []float64, v [3]float64) float64 {
		a[m.index(v[0], len(a), len(a))] = v[1]
		return nan
	}},
	"push": {params: []string{"value"}, gives: kVoid, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		store(m, id, append(a, v[0]))
		return nan
	}},
	"unshift": {params: []string{"value"}, gives: kVoid, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		store(m, id, slices.Insert(a, 0, v[0]))
		return nan
	}},
	"insert": {params: []string{"index", "value"}, gives: kVoid, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		store(m, id, slices.Insert(a, m.index(v[0], len(a), len(a)+1), v[1]))
		return nan
	}},
	"pop": {gives: kFloat, elem: true, run: func(m *Machine, id float64, a []float64, _ [3]float64) float64 {
		k := m.index(float64(len(a)-1), len(a), len(a))
		store(m, id, a[:k])
		return a[k]
	}},
	"shift": {gives: kFloat, elem: true, run: func(m *Machine, id float64, a []float64, _ [3]float64) float64 {
		x := a[m.index(0, len(a), len(a))]
		store(m, id, slices.Delete(a, 0, 1))
		return x
	}},
	"remove": {params: []string{"index"}, gives: kFloat, elem: true, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		k := m.index(v[0], len(a), len(a))
		x := a[k]
		store(m, id, slices.Delete(a, k, k+1))
		return x
	}},
	"clear": {gives: kVoid, run: func(m *Machine, id float64, a []float64, _ [3]float64) float64 {
		store(m, id, a[:0])
		return nan
	}},
	"first": {gives: kFloat, elem: true, run: func(m *Machine, _ float64, a []float64, _ [3]float64) float64 { return a[m.index(0, len(a), len(a))] }},
	"last": {gives: kFloat, elem: true, run: func(m *Machine, _ float64, a []float64, _ [3]float64) float64 {
		return a[m.index(float64(len(a)-1), len(a), len(a))]
	}},
	"indexof": {params: []string{"value"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		return float64(slices.IndexFunc(a, func(x float64) bool { return eqNa(x, v[0]) }))
	}},
	"lastindexof": {params: []string{"value"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		for k := len(a) - 1; k >= 0; k-- {
			if eqNa(a[k], v[0]) {
				return float64(k)
			}
		}
		return -1
	}},
	// On an array sorted ascending: where value is, or -1; binary_search_leftmost
	// the element left of where it would be, binary_search_rightmost right of it.
	"binary_search": {params: []string{"val"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		if i, ok := slices.BinarySearch(a, v[0]); ok {
			return float64(i)
		}
		return -1
	}},
	"binary_search_leftmost": {params: []string{"val"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		i, ok := slices.BinarySearch(a, v[0])
		if ok {
			return float64(i)
		}
		return float64(i - 1)
	}},
	"binary_search_rightmost": {params: []string{"val"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		j, _ := slices.BinarySearchFunc(a, v[0], func(x, t float64) int {
			if x <= t {
				return -1
			}
			return 1
		}) // the first greater than value
		if j > 0 && a[j-1] == v[0] {
			return float64(j - 1)
		}
		return float64(j)
	}},
	"includes": {params: []string{"value"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		return boolF(slices.ContainsFunc(a, func(x float64) bool { return eqNa(x, v[0]) }))
	}},
	"min": {params: []string{"nth"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		s, k := sorted(a), int(nzOr(v[0], 0))
		if k < 0 || k >= len(s) {
			return nan
		}
		return s[k]
	}},
	"max": {params: []string{"nth"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		s, k := sorted(a), int(nzOr(v[0], 0))
		if k < 0 || k >= len(s) {
			return nan
		}
		return s[len(s)-1-k]
	}},
	"range": {gives: kFloat, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 {
		if s := sorted(a); len(s) > 0 {
			return s[len(s)-1] - s[0]
		}
		return nan
	}},
	"sum": {gives: kFloat, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 {
		t := 0.0
		for _, x := range numbers(a) {
			t += x
		}
		return t
	}},
	"avg": {gives: kFloat, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 {
		s := numbers(a)
		if len(s) == 0 {
			return nan
		}
		t := 0.0
		for _, x := range s {
			t += x
		}
		return t / float64(len(s))
	}},
	"median": {gives: kFloat, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 {
		s := sorted(a)
		if len(s) == 0 {
			return nan
		}
		if len(s)%2 == 1 {
			return s[len(s)/2]
		}
		return (s[len(s)/2-1] + s[len(s)/2]) / 2
	}},
	"percentile_linear_interpolation": {params: []string{"percentage"}, required: 1, gives: kFloat, run: func(m *Machine, _ float64, a []float64, v [3]float64) float64 {
		p := v[0]
		if p < 0 || p > 100 {
			m.runErr("%s 的 percentage 要在 0 到 100 之间，这里是 %v", "array.percentile_linear_interpolation", p)
		}
		return percentileLinear(a, p)
	}},
	"variance": {params: []string{"biased"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		return variance(a, nzOr(v[0], 1))
	}},
	"stdev": {params: []string{"biased"}, gives: kFloat, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		return math.Sqrt(variance(a, nzOr(v[0], 1)))
	}},
	"reverse": {gives: kVoid, run: func(_ *Machine, _ float64, a []float64, _ [3]float64) float64 {
		slices.Reverse(a)
		return nan
	}},
	"sort": {params: []string{"order"}, gives: kVoid, run: func(_ *Machine, _ float64, a []float64, v [3]float64) float64 {
		desc := v[0] < 0
		slices.SortStableFunc(a, func(x, y float64) int {
			switch {
			case math.IsNaN(x) || math.IsNaN(y): // na last
				return boolInt(math.IsNaN(x)) - boolInt(math.IsNaN(y))
			case desc:
				return cmpF(y, x)
			}
			return cmpF(x, y)
		})
		return nan
	}},
	"fill": {params: []string{"value", "index_from", "index_to"}, gives: kVoid, run: func(m *Machine, _ float64, a []float64, v [3]float64) float64 {
		from, to := 0, len(a)
		if !math.IsNaN(v[1]) {
			from = m.index(v[1], len(a), len(a)+1)
		}
		if !math.IsNaN(v[2]) {
			to = m.index(v[2], len(a), len(a)+1)
		}
		for k := from; k < to; k++ {
			a[k] = v[0]
		}
		return nan
	}},
	"copy": {gives: kFloat, newArr: true, run: func(m *Machine, id float64, a []float64, _ [3]float64) float64 {
		return m.newArray(slices.Clone(a), m.arrs.refs[int(id)])
	}},
	// slice is a copy of the part: changing it leaves the array as it was,
	// where Pine's is the part itself.
	"slice": {params: []string{"index_from", "index_to"}, gives: kFloat, newArr: true, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		from, to := m.index(v[0], len(a), len(a)+1), m.index(v[1], len(a), len(a)+1)
		if to < from {
			m.runErr("数组下标 %v 超出范围（数组有 %d 个元素）", v[1], len(a))
		}
		return m.newArray(slices.Clone(a[from:to]), m.arrs.refs[int(id)])
	}},
	"concat": {params: []string{"id2"}, gives: kFloat, newArr: true, run: func(m *Machine, id float64, a []float64, v [3]float64) float64 {
		store(m, id, append(a, m.array(v[0])...))
		return id
	}},
}

func nzOr(v, d float64) float64 {
	if math.IsNaN(v) {
		return d
	}
	return v
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func cmpF(x, y float64) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

// The element types an array.new_… can hold: every one but string is kept
// as numbers, drawings as na since OpenBar draws none.
var arrayElems = map[string]float64{"float": nan, "int": nan, "bool": 0, "color": nan,
	"line": nan, "label": nan, "box": nan, "linefill": nan, "table": nan, "polyline": nan, objPoint: nan}

func init() {
	builtinVars["order.ascending"] = func(*compiler) cx { return konstX(1) }
	builtinVars["order.descending"] = func(*compiler) cx { return konstX(-1) }
}

// elemParams are the parameters of array functions that take an element.
var elemParams = map[string]bool{"value": true, "val": true, "initial_value": true, "value…": true}

// arrayCall compiles array.name(…), or recv.name(…) for an array recv.
func (c *compiler) arrayCall(name string, recv *cx, x *callX, sc *scope) (cx, error) {
	c.s.arrays = true
	fn := "array." + name
	if elem, ok := strings.CutPrefix(name, "new_"); ok || name == "from" {
		if recv != nil {
			return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", fn)
		}
		params := []string{"size", "initial_value"}
		def, known := arrayElems[elem]
		if c.types[elem] != nil || elem == "string" {
			def, known = nan, true
		}
		if name == "from" {
			params, def, known = []string{"value…"}, nan, true
		}
		if !known {
			return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", fn)
		}
		a, err := c.args(x, params, sc)
		if err != nil {
			return cx{}, err
		}
		if name == "from" && len(a) > 0 {
			elem = a[0].obj
			if a[0].k == kStr {
				elem = "string"
			}
		}
		if a, err = c.arrayArgs(x, elem, params, a); err != nil {
			return cx{}, err
		}
		refs := elem == objPoint || c.types[elem] != nil
		out := numX(func(m *Machine) float64 {
			if name == "from" {
				v := make([]float64, len(a))
				for i, e := range a {
					v[i] = e.f(m)
				}
				return m.newArray(v, refs)
			}
			n, init := 0.0, def
			if given(a[0]) {
				n = a[0].f(m)
			}
			if given(a[1]) {
				init = a[1].f(m)
			}
			if math.IsNaN(n) || n < 0 || n > maxArray {
				m.runErr("数组的大小 %v 不对", n)
			}
			v := make([]float64, int(n))
			for i := range v {
				v[i] = init
			}
			return m.newArray(v, refs)
		})
		out.ref = ref{arr: true, elem: elem}
		return out, nil
	}
	op, ok := arrOps[name]
	if name == "join" {
		op, ok = arrOp{params: []string{"separator"}}, true
	}
	if !ok {
		return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", fn)
	}
	params := op.params
	if recv == nil {
		params = append([]string{"id"}, params...)
	}
	a, err := c.args(x, params, sc)
	if err != nil {
		return cx{}, err
	}
	if recv != nil {
		a = append([]cx{*recv}, a...)
	}
	if err := need(x, a[1:], op.params, op.params[:op.required]...); err != nil {
		return cx{}, err
	}
	if !given(a[0]) || (!a[0].arr || a[0].coll != "") && !isNaX(a[0]) {
		return cx{}, errAt(x.t, "%s 的第一个参数要是数组", fn)
	}
	id := a[0]
	rest, err := c.arrayArgs(x, id.elem, op.params, a[1:])
	if err != nil {
		return cx{}, err
	}
	for i, p := range op.params {
		if (p == "id2") != rest[i].arr && given(rest[i]) && !isNaX(rest[i]) {
			return cx{}, errAt(rest[i].tok, "%s 的参数 %s 不对", fn, p)
		}
	}
	if name == "join" {
		elem, sep := id.elem, rest[0]
		return cx{k: kStr, s: func(m *Machine) string {
			parts := make([]string, 0, 16)
			for _, v := range m.array(id.f(m)) {
				parts = append(parts, m.elemText(elem, v))
			}
			s := ""
			if given(sep) {
				s = sep.s(m)
			}
			return strings.Join(parts, s)
		}}, nil
	}
	if name == "sort" && id.elem == "string" { // by the texts, not their numbers
		op.run = func(m *Machine, _ float64, a []float64, v [3]float64) float64 {
			desc := v[0] < 0
			slices.SortStableFunc(a, func(x, y float64) int {
				if desc {
					x, y = y, x
				}
				return strings.Compare(m.text(x), m.text(y))
			})
			return nan
		}
	}
	run := func(m *Machine) float64 {
		var v [3]float64
		for i, e := range rest {
			v[i] = nan
			if given(e) {
				v[i] = e.f(m)
			}
		}
		h := id.f(m)
		a := m.array(h)
		if m.arrs.recording {
			switch name {
			case "push", "concat":
				m.arrs.changing(int(h), -1, false)
			case "pop":
				m.arrs.changing(int(h), len(a)-1, false)
			case "set":
				m.arrs.changing(int(h), m.index(v[0], len(a), len(a)), false)
			case "clear", "shift", "remove", "sort", "fill", "reverse", "insert", "unshift":
				m.arrs.changing(int(h), -1, true)
			}
		}
		return op.run(m, h, a, v)
	}
	switch {
	case op.gives == kVoid:
		return cx{k: kVoid, f: run}, nil
	case op.elem:
		return elemOut(id.ref, run), nil
	}
	out := numX(run)
	if op.newArr {
		out.ref = id.ref
	}
	return out, nil
}

// arrayArgs are a call's arguments to params as an array of elem takes
// them: an element as the array holds it, separator text, the rest numbers.
func (c *compiler) arrayArgs(x *callX, elem string, params []string, a []cx) ([]cx, error) {
	out := slices.Clone(a)
	for i, v := range out {
		p := params[min(i, len(params)-1)]
		switch {
		case elemParams[p]:
			var err error
			if out[i], err = elemIn(elem, v, x.fn); err != nil {
				return nil, err
			}
		case p == "separator":
			if given(v) && v.k != kStr {
				return nil, errAt(v.tok, "%s 的参数 %s 要是文字", x.fn, p)
			}
		case given(v) && v.k != kFloat:
			return nil, errAt(v.tok, "%s 的参数要是数值", x.fn)
		}
	}
	return out, nil
}

// forIn compiles for x in a and for [i, x] in a.
func (c *compiler) forIn(st *forInS, sc *scope) (func(*Machine), error) {
	arr, err := c.expr(st.arr, sc)
	if err != nil {
		return nil, err
	}
	isMap := arr.coll == collMap
	switch {
	case !arr.arr || arr.coll == collMatrix:
		return nil, errAt(st.arr.at(), "for … in 后面要是数组或 map")
	case isMap && st.idx == "":
		return nil, errAt(st.t, "map 要写成 for [key, value] in m")
	}
	inner := &scope{parent: sc, vars: map[string]*variable{}}
	// bind declares name, a variable of type elem, and gives what sets it.
	bind := func(name, elem string, r ref) func(m *Machine, v float64) {
		if elem == "string" {
			slot := c.newStr()
			inner.vars[name] = &variable{k: kStr, slot: slot, tok: st.t}
			return func(m *Machine, v float64) { m.str[slot] = m.text(v) }
		}
		slot := c.newLocal(false)
		inner.vars[name] = &variable{k: kFloat, slot: slot, ref: r, tok: st.t}
		return func(m *Machine, v float64) { m.regs[slot] = v }
	}
	var setIdx func(*Machine, float64)
	if st.idx != "" {
		key := ""
		if isMap {
			key = arr.key
		}
		setIdx = bind(st.idx, key, ref{})
	}
	setVal := bind(st.v, arr.elem, arr.elemRef())
	c.local++
	c.loops++
	body, err := c.block(st.body, inner)
	c.local--
	c.loops--
	if err != nil {
		return nil, err
	}
	step := 1
	if isMap { // its keys and values in turn
		step = 2
	}
	return func(m *Machine) {
		id := arr.f(m)
		for n := 0; ; n++ {
			a := m.array(id)
			at := n * step
			if at >= len(a) {
				return
			}
			m.loop(n)
			switch {
			case isMap:
				setIdx(m, a[at])
			case setIdx != nil:
				setIdx(m, float64(n))
			}
			setVal(m, a[at+step-1])
			runBlock(m, body)
			if m.jump == jumpBreak {
				m.jump = 0
				return
			}
			m.jump = 0
		}
	}, nil
}
