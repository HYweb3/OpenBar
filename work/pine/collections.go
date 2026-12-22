package pine

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// Maps are kept as arrays are, among the machine's arrays, so that they
// roll back, are swept and are capped as arrays are: their keys and values
// in turn, [k0, v0, k1, v1, …], in the order put, as Pine keeps them.

// mapAt is the place of key's pair in the map a, -1 for none.
func mapAt(a []float64, key float64) int {
	for i := 0; i < len(a); i += 2 {
		if eqNa(a[i], key) {
			return i
		}
	}
	return -1
}

// mapParams are what the map functions take after the map.
var mapParams = map[string][]string{
	"put": {"key", "value"}, "get": {"key"}, "contains": {"key"}, "remove": {"key"}, "put_all": {"id2"},
	"size": nil, "keys": nil, "values": nil, "clear": nil, "copy": nil,
}

// mapCall compiles map.name(…), or recv.name(…) for a map recv;
// map.new<string,float>() comes as name new<string,float>.
func (c *compiler) mapCall(name string, recv *cx, x *callX, sc *scope) (cx, error) {
	c.s.arrays = true
	fn := "map." + name
	if types, ok := strings.CutPrefix(name, "new"); ok && recv == nil && (types == "" || types[0] == '<') {
		if types == "" {
			return cx{}, errAt(x.t, "map.new 要写明键和值的类型，如 map.new<string, float>()")
		}
		r, _, err := c.typeRef("map"+types, x.t)
		if err != nil {
			return cx{}, err
		}
		if _, err := c.args(x, nil, sc); err != nil {
			return cx{}, err
		}
		refs := r.elem == objPoint || c.types[r.elem] != nil
		out := numX(func(m *Machine) float64 { return m.newArray([]float64{}, refs) })
		out.ref = r
		return out, nil
	}
	params, ok := mapParams[name]
	if !ok {
		return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", fn)
	}
	all := params
	if recv == nil {
		all = append([]string{"id"}, params...)
	}
	a, err := c.args(x, all, sc)
	if err != nil {
		return cx{}, err
	}
	if recv != nil {
		a = append([]cx{*recv}, a...)
	}
	id := a[0]
	if !given(id) || (!id.arr || id.coll != collMap) && !isNaX(id) {
		return cx{}, errAt(x.t, "%s 的第一个参数要是 map", fn)
	}
	rest := a[1:]
	for i, p := range params {
		switch p {
		case "key":
			rest[i], err = elemIn(id.key, rest[i], fn)
		case "value":
			rest[i], err = elemIn(id.elem, rest[i], fn)
		case "id2":
			if given(rest[i]) && (!rest[i].arr || rest[i].coll != collMap) {
				err = errAt(rest[i].tok, "%s 的参数 %s 不对", fn, p)
			}
		}
		if err != nil {
			return cx{}, err
		}
	}
	if err := need(x, rest, params, params...); err != nil {
		return cx{}, err
	}
	var key, val cx
	if len(rest) > 0 {
		key = rest[0]
	}
	if len(rest) > 1 || name == "put_all" {
		val = rest[len(rest)-1]
	}
	h, value := id.f, ref{elem: id.elem}
	switch name {
	case "size":
		return numX(func(m *Machine) float64 { return float64(len(m.array(h(m))) / 2) }), nil
	case "contains":
		return numX(func(m *Machine) float64 { return boolF(mapAt(m.array(h(m)), key.f(m)) >= 0) }), nil
	case "get":
		return elemOut(value, func(m *Machine) float64 {
			a := m.array(h(m))
			if i := mapAt(a, key.f(m)); i >= 0 {
				return a[i+1]
			}
			return nan
		}), nil
	case "put": // the value it replaced, na for none
		return elemOut(value, func(m *Machine) float64 {
			id := h(m)
			k, v := key.f(m), val.f(m)
			return m.mapPut(id, k, v)
		}), nil
	case "remove": // the value it held, na for none
		return elemOut(value, func(m *Machine) float64 {
			id := h(m)
			a := m.array(id)
			i := mapAt(a, key.f(m))
			if i < 0 {
				return nan
			}
			old := a[i+1]
			m.arrs.changing(int(id), -1, true)
			store(m, id, slices.Delete(a, i, i+2))
			return old
		}), nil
	case "clear":
		return cx{k: kVoid, f: func(m *Machine) float64 {
			id := h(m)
			m.arrs.changing(int(id), -1, true)
			store(m, id, m.array(id)[:0])
			return nan
		}}, nil
	case "put_all":
		return cx{k: kVoid, f: func(m *Machine) float64 {
			id, from := h(m), m.array(val.f(m))
			for i := 0; i < len(from); i += 2 {
				m.mapPut(id, from[i], from[i+1])
			}
			return nan
		}}, nil
	case "copy":
		out := numX(func(m *Machine) float64 {
			id := h(m)
			return m.newArray(slices.Clone(m.array(id)), m.arrs.refs[int(id)])
		})
		out.ref = id.ref
		return out, nil
	}
	// keys and values: arrays of them, in the order put.
	at, elem := 0, id.key
	if name == "values" {
		at, elem = 1, id.elem
	}
	refs := elem == objPoint || c.types[elem] != nil
	out := numX(func(m *Machine) float64 {
		a := m.array(h(m))
		v := make([]float64, 0, len(a)/2)
		for i := at; i < len(a); i += 2 {
			v = append(v, a[i])
		}
		return m.newArray(v, refs)
	})
	out.ref = ref{arr: true, elem: elem}
	return out, nil
}

// mapPut puts v at k in the map id, and gives the value it replaced.
func (m *Machine) mapPut(id, k, v float64) float64 {
	a := m.array(id)
	if i := mapAt(a, k); i >= 0 {
		old := a[i+1]
		m.arrs.changing(int(id), i+1, false)
		a[i+1] = v
		return old
	}
	m.arrs.changing(int(id), -1, false)
	store(m, id, append(a, k, v))
	return nan
}

// Matrices are kept among the arrays too: their rows and columns, then
// their elements row by row.

// mat is a matrix as kept: its size, and its elements, row by row.
type mat struct {
	rows, cols int
	data       []float64
}

func (a mat) at(r, c int) float64 { return a.data[r*a.cols+c] }

func (m *Machine) matrix(id float64) mat {
	s := m.array(id)
	return mat{rows: int(s[0]), cols: int(s[1]), data: s[2:]}
}

// newMatrix keeps a matrix of rows and cols, its elements data.
func (m *Machine) newMatrix(rows, cols int, data []float64) float64 {
	return m.newArray(append([]float64{float64(rows), float64(cols)}, data...), false)
}

// setMatrix keeps a as the matrix id now is, after a bulk change.
func (m *Machine) setMatrix(id float64, a mat) {
	m.arrs.changing(int(id), -1, true)
	store(m, id, append([]float64{float64(a.rows), float64(a.cols)}, a.data...))
}

// matParams are what each matrix function takes after the matrix, and how
// many of them a call must give.
var matParams = map[string]struct {
	params   []string
	required int
}{
	"get": {[]string{"row", "column"}, 2}, "set": {[]string{"row", "column", "value"}, 3},
	"rows": {}, "columns": {}, "elements_count": {}, "is_square": {},
	"row": {[]string{"row"}, 1}, "col": {[]string{"column"}, 1},
	"add_row": {[]string{"row", "array_id"}, 0}, "add_col": {[]string{"column", "array_id"}, 0},
	"remove_row": {[]string{"row"}, 0}, "remove_col": {[]string{"column"}, 0},
	"fill": {[]string{"value", "from_row", "to_row", "from_column", "to_column"}, 1},
	"copy": {}, "reverse": {}, "transpose": {},
	"submatrix": {[]string{"from_row", "to_row", "from_column", "to_column"}, 0},
	"reshape":   {[]string{"rows", "columns"}, 2},
	"swap_rows": {[]string{"row1", "row2"}, 2}, "swap_columns": {[]string{"column1", "column2"}, 2},
	"concat": {[]string{"id2"}, 1}, "sum": {[]string{"id2"}, 1}, "diff": {[]string{"id2"}, 1}, "mult": {[]string{"id2"}, 1},
	"avg": {}, "min": {}, "max": {}, "median": {}, "det": {}, "inv": {}, "trace": {},
	"sort": {[]string{"column", "order"}, 0},
}

// matNumeric are the matrix functions of numbers only.
var matNumeric = map[string]bool{"sum": true, "diff": true, "mult": true, "avg": true, "min": true, "max": true,
	"median": true, "det": true, "inv": true, "trace": true, "sort": true}

// matrixCall compiles matrix.name(…), or recv.name(…) for a matrix recv;
// matrix.new<float>(…) comes as name new<float>.
func (c *compiler) matrixCall(name string, recv *cx, x *callX, sc *scope) (cx, error) {
	c.s.arrays = true
	fn := "matrix." + name
	if typ, ok := strings.CutPrefix(name, "new"); ok && recv == nil && (typ == "" || typ[0] == '<') {
		elem := strings.TrimSuffix(strings.TrimPrefix(typ, "<"), ">")
		r, _, err := c.typeRef("matrix<"+cmp.Or(elem, "float")+">", x.t)
		if err != nil {
			return cx{}, err
		}
		a, err := c.args(x, []string{"rows", "columns", "initial_value"}, sc)
		if err != nil {
			return cx{}, err
		}
		if a[2], err = elemIn(r.elem, a[2], fn); err != nil {
			return cx{}, err
		}
		for i, p := range []string{"rows", "columns"} {
			if given(a[i]) && a[i].k != kFloat {
				return cx{}, errAt(a[i].tok, "%s 的参数 %s 要是数值", fn, p)
			}
		}
		rows, cols, init := or(a[0], 0), or(a[1], 0), or(a[2], nan)
		out := numX(func(m *Machine) float64 {
			r, c, v := rows.f(m), cols.f(m), init.f(m)
			if math.IsNaN(r) || math.IsNaN(c) || r < 0 || c < 0 || r*c > maxArray-2 {
				m.runErr("matrix 的大小 %v×%v 不对", r, c)
			}
			data := make([]float64, int(r)*int(c))
			for i := range data {
				data[i] = v
			}
			return m.newMatrix(int(r), int(c), data)
		})
		out.ref = r
		return out, nil
	}
	spec, ok := matParams[name]
	if !ok {
		return cx{}, errAt(x.t, "OpenBar 不认识函数 %s", fn)
	}
	all := spec.params
	if recv == nil {
		all = append([]string{"id"}, all...)
	}
	a, err := c.args(x, all, sc)
	if err != nil {
		return cx{}, err
	}
	if recv != nil {
		a = append([]cx{*recv}, a...)
	}
	id, rest := a[0], a[1:]
	if !given(id) || (!id.arr || id.coll != collMatrix) && !isNaX(id) {
		return cx{}, errAt(x.t, "%s 的第一个参数要是 matrix", fn)
	}
	if matNumeric[name] && id.elem == "string" {
		return cx{}, errAt(x.t, "%s 只算数值的 matrix", fn)
	}
	var other ref // what id2 or array_id is
	for i, p := range spec.params {
		v := rest[i]
		switch p {
		case "value":
			rest[i], err = elemIn(id.elem, v, fn)
		case "array_id":
			if given(v) && !isNaX(v) && (!v.arr || v.coll != "") {
				err = errAt(v.tok, "%s 的参数 %s 要是数组", fn, p)
			}
		case "id2": // a matrix; a number too to add, take or multiply; an array too to multiply
			other = v.ref
			if !(v.arr && v.coll == collMatrix || name != "concat" && !v.arr && v.k == kFloat || name == "mult" && v.arr && v.coll == "") {
				err = errAt(v.tok, "%s 的参数 %s 不对", fn, p)
			}
		default:
			if given(v) && v.k != kFloat {
				err = errAt(v.tok, "%s 的参数 %s 要是数值", fn, p)
			}
		}
		if err != nil {
			return cx{}, err
		}
	}
	if err := need(x, rest, spec.params, spec.params[:spec.required]...); err != nil {
		return cx{}, err
	}
	run := matRun(name, other)
	f := func(m *Machine) float64 {
		v := make([]float64, len(rest))
		for i, e := range rest {
			v[i] = nan
			if given(e) {
				v[i] = e.f(m)
			}
		}
		h := id.f(m)
		return run(m, h, m.matrix(h), v)
	}
	switch name {
	case "set", "add_row", "add_col", "fill", "reverse", "reshape", "swap_rows", "swap_columns", "sort":
		return cx{k: kVoid, f: f}, nil
	case "get":
		return elemOut(id.ref, f), nil
	case "row", "col", "remove_row", "remove_col":
		out := numX(f)
		out.ref = ref{arr: true, elem: id.elem}
		return out, nil
	case "copy", "submatrix", "transpose", "concat", "sum", "diff", "inv":
		out := numX(f)
		out.ref = id.ref
		return out, nil
	case "mult":
		out := numX(f)
		out.ref = id.ref
		if other.arr && other.coll == "" { // a matrix times a column: an array
			out.ref = ref{arr: true, elem: id.elem}
		}
		return out, nil
	}
	return numX(f), nil
}

// matRun is what the matrix function name does to the matrix id, a, with
// its other arguments v; other is what its id2 refers to.
func matRun(name string, other ref) func(m *Machine, id float64, a mat, v []float64) float64 {
	row := func(m *Machine, i float64, a mat, upto int) int { return m.index(i, a.rows, upto) }
	col := func(m *Machine, i float64, a mat, upto int) int { return m.index(i, a.cols, upto) }
	// span is the rows or columns from v[i] up to v[i+1], all of n when not given.
	span := func(m *Machine, v []float64, i, n int) (int, int) {
		from, to := 0, n
		if !math.IsNaN(v[i]) {
			from = m.index(v[i], n, n+1)
		}
		if !math.IsNaN(v[i+1]) {
			to = m.index(v[i+1], n, n+1)
		}
		if to < from {
			m.runErr("matrix 的范围 %v 到 %v 不对", v[i], v[i+1])
		}
		return from, to
	}
	// each is a new matrix of a's size, op of a's elements and b's (a
	// matrix's of the same size, or a number for every one).
	each := func(op func(x, y float64) float64) func(m *Machine, id float64, a mat, v []float64) float64 {
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			out := make([]float64, len(a.data))
			for i, x := range a.data {
				y := v[0]
				if other.arr {
					b := m.matrix(v[0])
					if b.rows != a.rows || b.cols != a.cols {
						m.runErr("两个 matrix 的大小不一样：%d×%d 和 %d×%d", a.rows, a.cols, b.rows, b.cols)
					}
					y = b.data[i]
				}
				out[i] = op(x, y)
			}
			return m.newMatrix(a.rows, a.cols, out)
		}
	}
	switch name {
	case "get":
		return func(m *Machine, _ float64, a mat, v []float64) float64 {
			return a.at(row(m, v[0], a, a.rows), col(m, v[1], a, a.cols))
		}
	case "set":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			i := row(m, v[0], a, a.rows)*a.cols + col(m, v[1], a, a.cols)
			m.arrs.changing(int(id), 2+i, false)
			a.data[i] = v[2]
			return nan
		}
	case "rows":
		return func(_ *Machine, _ float64, a mat, _ []float64) float64 { return float64(a.rows) }
	case "columns":
		return func(_ *Machine, _ float64, a mat, _ []float64) float64 { return float64(a.cols) }
	case "elements_count":
		return func(_ *Machine, _ float64, a mat, _ []float64) float64 { return float64(len(a.data)) }
	case "is_square":
		return func(_ *Machine, _ float64, a mat, _ []float64) float64 { return boolF(a.rows == a.cols) }
	case "row", "remove_row":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			r := a.rows - 1
			if !math.IsNaN(v[0]) || name == "row" {
				r = row(m, v[0], a, a.rows)
			}
			got := slices.Clone(a.data[r*a.cols : (r+1)*a.cols])
			if name == "remove_row" {
				a.data, a.rows = slices.Delete(slices.Clone(a.data), r*a.cols, (r+1)*a.cols), a.rows-1
				if a.rows == 0 {
					a.cols = 0
				}
				m.setMatrix(id, a)
			}
			return m.newArray(got, false)
		}
	case "col", "remove_col":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			c := a.cols - 1
			if !math.IsNaN(v[0]) || name == "col" {
				c = col(m, v[0], a, a.cols)
			}
			got := make([]float64, a.rows)
			kept := make([]float64, 0, len(a.data))
			for r := range a.rows {
				got[r] = a.at(r, c)
				kept = append(kept, a.data[r*a.cols:r*a.cols+c]...)
				kept = append(kept, a.data[r*a.cols+c+1:(r+1)*a.cols]...)
			}
			if name == "remove_col" {
				a.data, a.cols = kept, a.cols-1
				if a.cols == 0 {
					a.rows = 0
				}
				m.setMatrix(id, a)
			}
			return m.newArray(got, false)
		}
	case "add_row":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			r := a.rows
			if !math.IsNaN(v[0]) {
				r = row(m, v[0], a, a.rows+1)
			}
			add := m.lineOf(v[1], a.cols, a.rows == 0)
			if a.rows == 0 {
				a.cols = len(add)
			}
			a.data = slices.Insert(slices.Clone(a.data), r*a.cols, add...)
			a.rows++
			m.setMatrix(id, a)
			return nan
		}
	case "add_col":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			c := a.cols
			if !math.IsNaN(v[0]) {
				c = col(m, v[0], a, a.cols+1)
			}
			add := m.lineOf(v[1], a.rows, a.cols == 0)
			if a.cols == 0 {
				a.rows = len(add)
			}
			data := make([]float64, 0, len(a.data)+a.rows)
			for r := range a.rows {
				if a.cols > 0 {
					data = append(data, a.data[r*a.cols:r*a.cols+c]...)
				}
				data = append(data, add[r])
				if a.cols > 0 {
					data = append(data, a.data[r*a.cols+c:(r+1)*a.cols]...)
				}
			}
			a.data, a.cols = data, a.cols+1
			m.setMatrix(id, a)
			return nan
		}
	case "fill":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			r0, r1 := span(m, v, 1, a.rows)
			c0, c1 := span(m, v, 3, a.cols)
			m.arrs.changing(int(id), -1, true)
			for r := r0; r < r1; r++ {
				for c := c0; c < c1; c++ {
					a.data[r*a.cols+c] = v[0]
				}
			}
			return nan
		}
	case "copy":
		return func(m *Machine, _ float64, a mat, _ []float64) float64 {
			return m.newMatrix(a.rows, a.cols, slices.Clone(a.data))
		}
	case "submatrix":
		return func(m *Machine, _ float64, a mat, v []float64) float64 {
			r0, r1 := span(m, v, 0, a.rows)
			c0, c1 := span(m, v, 2, a.cols)
			var data []float64
			for r := r0; r < r1; r++ {
				data = append(data, a.data[r*a.cols+c0:r*a.cols+c1]...)
			}
			return m.newMatrix(r1-r0, c1-c0, data)
		}
	case "reshape":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			if v[0]*v[1] != float64(len(a.data)) {
				m.runErr("matrix 有 %d 个元素，排不成 %v×%v", len(a.data), v[0], v[1])
			}
			a.rows, a.cols = int(v[0]), int(v[1])
			m.setMatrix(id, a)
			return nan
		}
	case "reverse":
		return func(m *Machine, id float64, a mat, _ []float64) float64 {
			m.arrs.changing(int(id), -1, true)
			slices.Reverse(a.data)
			return nan
		}
	case "transpose":
		return func(m *Machine, _ float64, a mat, _ []float64) float64 {
			data := make([]float64, len(a.data))
			for r := range a.rows {
				for c := range a.cols {
					data[c*a.rows+r] = a.at(r, c)
				}
			}
			return m.newMatrix(a.cols, a.rows, data)
		}
	case "swap_rows":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			r1, r2 := row(m, v[0], a, a.rows), row(m, v[1], a, a.rows)
			m.arrs.changing(int(id), -1, true)
			for c := range a.cols {
				a.data[r1*a.cols+c], a.data[r2*a.cols+c] = a.data[r2*a.cols+c], a.data[r1*a.cols+c]
			}
			return nan
		}
	case "swap_columns":
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			c1, c2 := col(m, v[0], a, a.cols), col(m, v[1], a, a.cols)
			m.arrs.changing(int(id), -1, true)
			for r := range a.rows {
				a.data[r*a.cols+c1], a.data[r*a.cols+c2] = a.data[r*a.cols+c2], a.data[r*a.cols+c1]
			}
			return nan
		}
	case "concat": // id2's rows below id's, in id
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			b := m.matrix(v[0])
			if a.cols != b.cols && a.rows > 0 {
				m.runErr("两个 matrix 的列数不一样：%d 和 %d", a.cols, b.cols)
			}
			a.data, a.rows, a.cols = append(slices.Clone(a.data), b.data...), a.rows+b.rows, b.cols
			m.setMatrix(id, a)
			return id
		}
	case "sum":
		return each(func(x, y float64) float64 { return x + y })
	case "diff":
		return each(func(x, y float64) float64 { return x - y })
	case "mult":
		if !other.arr {
			return each(func(x, y float64) float64 { return x * y })
		}
		return func(m *Machine, _ float64, a mat, v []float64) float64 {
			b := mat{rows: a.cols, cols: 1, data: nil}
			if other.coll == collMatrix {
				b = m.matrix(v[0])
			} else {
				b.data = m.array(v[0])
				b.rows = len(b.data)
			}
			if a.cols != b.rows {
				m.runErr("matrix.mult：左边的列数 %d 要等于右边的行数 %d", a.cols, b.rows)
			}
			data := make([]float64, a.rows*b.cols)
			for r := range a.rows {
				for c := range b.cols {
					t := 0.0
					for k := range a.cols {
						t += a.at(r, k) * b.at(k, c)
					}
					data[r*b.cols+c] = t
				}
			}
			if other.coll == "" {
				return m.newArray(data, false)
			}
			return m.newMatrix(a.rows, b.cols, data)
		}
	case "avg", "min", "max", "median":
		op := map[string]string{"avg": "avg", "min": "min", "max": "max", "median": "median"}[name]
		return func(m *Machine, id float64, a mat, _ []float64) float64 {
			return arrOps[op].run(m, id, a.data, [3]float64{})
		}
	case "trace":
		return func(m *Machine, _ float64, a mat, _ []float64) float64 {
			m.square(a, "matrix.trace")
			t := 0.0
			for i := range a.rows {
				t += a.at(i, i)
			}
			return t
		}
	case "det":
		return func(m *Machine, _ float64, a mat, _ []float64) float64 {
			m.square(a, "matrix.det")
			_, det := invert(a)
			return det
		}
	case "inv":
		return func(m *Machine, _ float64, a mat, _ []float64) float64 {
			m.square(a, "matrix.inv")
			inv, det := invert(a)
			if det == 0 || math.IsNaN(det) {
				inv.data = slices.Repeat([]float64{nan}, len(a.data))
			}
			return m.newMatrix(a.rows, a.cols, inv.data)
		}
	case "sort": // the rows, by the elements of column
		return func(m *Machine, id float64, a mat, v []float64) float64 {
			c := 0
			if !math.IsNaN(v[0]) {
				c = col(m, v[0], a, a.cols)
			}
			rows := make([][]float64, a.rows)
			for r := range rows {
				rows[r] = a.data[r*a.cols : (r+1)*a.cols]
			}
			desc := v[1] < 0
			slices.SortStableFunc(rows, func(x, y []float64) int {
				switch {
				case math.IsNaN(x[c]) || math.IsNaN(y[c]):
					return boolInt(math.IsNaN(x[c])) - boolInt(math.IsNaN(y[c]))
				case desc:
					return cmpF(y[c], x[c])
				}
				return cmpF(x[c], y[c])
			})
			a.data = slices.Concat(rows...)
			m.setMatrix(id, a)
			return nan
		}
	}
	panic("matrix." + name)
}

// lineOf is the array id as a row or a column of n elements to add: of na
// when id is na; any length when the matrix is empty.
func (m *Machine) lineOf(id float64, n int, empty bool) []float64 {
	if math.IsNaN(id) {
		return slices.Repeat([]float64{nan}, n)
	}
	a := slices.Clone(m.array(id))
	if !empty && len(a) != n {
		m.runErr("要加进 matrix 的数组有 %d 个元素，应该是 %d 个", len(a), n)
	}
	return a
}

func (m *Machine) square(a mat, fn string) {
	if a.rows != a.cols {
		m.runErr("%s 要方阵，这个是 %d×%d", fn, a.rows, a.cols)
	}
}

// invert is the inverse of the square matrix a and its determinant, by
// Gauss–Jordan elimination with partial pivoting.
func invert(a mat) (mat, float64) {
	n := a.rows
	w := slices.Clone(a.data)
	inv := make([]float64, n*n)
	for i := range n {
		inv[i*n+i] = 1
	}
	det := 1.0
	for c := range n {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(w[r*n+c]) > math.Abs(w[p*n+c]) {
				p = r
			}
		}
		if w[p*n+c] == 0 {
			return mat{rows: n, cols: n, data: inv}, 0
		}
		if p != c {
			for k := range n {
				w[p*n+k], w[c*n+k] = w[c*n+k], w[p*n+k]
				inv[p*n+k], inv[c*n+k] = inv[c*n+k], inv[p*n+k]
			}
			det = -det
		}
		d := w[c*n+c]
		det *= d
		for k := range n {
			w[c*n+k] /= d
			inv[c*n+k] /= d
		}
		for r := range n {
			if r == c {
				continue
			}
			f := w[r*n+c]
			for k := range n {
				w[r*n+k] -= f * w[c*n+k]
				inv[r*n+k] -= f * inv[c*n+k]
			}
		}
	}
	return mat{rows: n, cols: n, data: inv}, det
}
