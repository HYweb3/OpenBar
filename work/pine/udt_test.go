package pine

import (
	"testing"
)

const typeScript = `//@version=6
indicator("x")
type pivot
    float price
    int bar = bar_index
    bool crossed
    string tag = "p"

type zone
    pivot top
    array<float> touches

var pivot last = pivot.new(close)
var zone z = zone.new(pivot.new(high), array.new<float>())
if close > last.price
    last.price := close
    last.tag += "+"
z.touches.push(close)
z.top.price := math.max(z.top.price, high)
p = pivot.new(price = low)
plot(last.price, "last")
plot(last.bar, "bar")
plot(last.crossed ? 1 : 0, "crossed")
plot(str.length(last.tag), "tag")
plot(z.touches.size(), "touches")
plot(z.top.price, "top")
plot(p.bar, "p")
`

// Objects of a script's own types keep their fields from bar to bar while
// a var holds them, those of a field's object and array too, and a field's
// default is worked out as new runs.
func TestTypes(t *testing.T) {
	_, m := run(t, typeScript, closes(3, 1, 4, 5))
	checkPlot(t, m, 0, 3, 3, 4, 5)
	checkPlot(t, m, 1, 0, 0, 0, 0)
	checkPlot(t, m, 2, 0, 0, 0, 0)
	checkPlot(t, m, 3, 1, 1, 2, 3)
	checkPlot(t, m, 4, 1, 2, 3, 4)
	checkPlot(t, m, 5, 4, 4, 5, 6)
	checkPlot(t, m, 6, 0, 1, 2, 3)
	if n := len(m.obj.udts.byID); n != 3 { // last, z and z.top: each bar's p went as its bar ended
		t.Fatalf("%d objects kept", n)
	}
}

// The newest bar, run again as it changes, starts from the objects as they
// were before it.
func TestTypesRunAgain(t *testing.T) {
	s, err := Compile(typeScript)
	if err != nil {
		t.Fatal(err)
	}
	bars := closes(3, 1, 4, 5)
	m := s.Run(nil, bars[:3], nil, 0, Env{})
	for _, c := range []float64{6, 7, 2} {
		bars[3] = closes(0, 0, 0, c)[3]
		m = s.Run(m, bars, nil, 3, Env{})
	}
	whole := s.Run(nil, bars, nil, 0, Env{})
	for j := range whole.Plots {
		checkPlot(t, m, j, whole.Plots[j]...)
	}
}

// Methods of a type, and of an array of them, are called on objects held
// in variables, loops and what calls give; objects in an array live while
// the array holds them.
func TestMethods(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("x")
type level
    float price
    int hits = 0
    line ln

method touch(level this, float x) =>
    if math.abs(x - this.price) <= 1
        this.hits += 1
    this

method total(array<level> ls) =>
    int n = 0
    for l in ls
        n += l.hits
    n

var levels = array.new<level>()
if bar_index % 2 == 0
    levels.unshift(level.new(close, ln = line.new(bar_index, close, bar_index + 1, close)))
    if levels.size() > 2
        levels.pop().ln.delete()
for l in levels
    l.touch(close)
plot(levels.total(), "total")
plot(levels.size(), "size")
plot(levels.first().price, "first")
plot(levels.get(0).touch(close + 100).hits, "chained")
`, closes(10, 10.5, 11, 30, 31))
	checkPlot(t, m, 0, 1, 2, 4, 4, 2)
	checkPlot(t, m, 1, 1, 1, 2, 2, 2)
	checkPlot(t, m, 2, 10, 10, 11, 11, 31)
	checkPlot(t, m, 3, 1, 2, 1, 1, 1)
	if n := len(m.Lines()); n != 2 {
		t.Fatalf("%d lines: the popped level's should be deleted", n)
	}
	if n := len(m.obj.udts.byID); n != 2 {
		t.Fatalf("%d objects kept: the popped level should be gone", n)
	}
}
