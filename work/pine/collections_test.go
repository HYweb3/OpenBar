package pine

import (
	"strings"
	"testing"
)

const textArrayScript = `//@version=6
indicator("x")
var array<string> seen = array.new<string>()
seen.push(close > 2 ? "up" : "down")
string[] parts = str.split("b,a,c", ",")
parts.sort()
names = array.from("x", "y")
string joined = parts.join("-")
string first = seen.first()
n = 0
for s in names
    n += str.length(s)
plot(joined == "a-b-c" ? 1 : 0, "join")
plot(seen.indexof("up"), "indexof")
plot(first == "down" ? 1 : 0, "first")
plot(n, "loop")
plot(seen.size(), "size")
`

// Arrays hold text: made, split, pushed, sorted, joined, searched and
// looped over, as Pine's array<string>.
func TestTextArrays(t *testing.T) {
	_, m := run(t, textArrayScript, closes(1, 2, 3, 4))
	checkPlot(t, m, 0, 1, 1, 1, 1)
	checkPlot(t, m, 1, -1, -1, 2, 2)
	checkPlot(t, m, 2, 1, 1, 1, 1)
	checkPlot(t, m, 3, 2, 2, 2, 2)
	checkPlot(t, m, 4, 1, 2, 3, 4)
}

func TestTextArraysRunAgain(t *testing.T) {
	checkIncremental(t, "text arrays", textArrayScript)
}

const mapScript = `//@version=6
indicator("x")
var map<string, float> last = map.new<string, float>()
var counts = map.new<int, int>()
dir = close > close[1] ? "up" : "down"
prev = last.put(dir, close)
counts.put(dayofweek, nz(counts.get(dayofweek)) + 1)
copied = last.copy()
copied.remove("down")
total = 0.0
string ks = ""
for [k, v] in last
    total += v
    ks += k
plot(last.get("up"), "up")
plot(nz(prev, -1), "prev")
plot(last.size(), "size")
plot(copied.contains("down") ? 1 : 0, "copy")
plot(total, "loop")
plot(str.length(ks), "keys")
plot(array.sum(counts.values()), "counts")
`

// Maps keep pairs by key from bar to bar in the order put, and their
// functions and loops see them; a copy is a map of its own.
func TestMaps(t *testing.T) {
	_, m := run(t, mapScript, closes(5, 6, 4, 7))
	checkPlot(t, m, 0, nan, 6, 6, 7)
	checkPlot(t, m, 1, -1, -1, 5, 6)
	checkPlot(t, m, 2, 1, 2, 2, 2)
	checkPlot(t, m, 3, 0, 0, 0, 0)
	checkPlot(t, m, 4, 5, 11, 10, 11)
	checkPlot(t, m, 5, 4, 6, 6, 6)
	checkPlot(t, m, 6, 1, 2, 3, 4)
}

func TestMapsRunAgain(t *testing.T) {
	checkIncremental(t, "maps", mapScript)
}

const matrixScript = `//@version=6
indicator("x")
var matrix<float> hist = matrix.new<float>(0, 2)
hist.add_row(hist.rows(), array.from(close, volume))
m = matrix.new<float>(2, 2, 0)
m.set(0, 0, 1), m.set(0, 1, 2), m.set(1, 0, 3), m.set(1, 1, 4)
inv = m.inv()
sq = matrix.mult(m, m)
t = m.transpose()
s = matrix.sum(m, 10)
m.add_col(2, array.from(5, 6))
gone = m.remove_row(0)
names = matrix.new<string>(1, 2, "a")
names.set(0, 1, "b")
plot(m.rows(), "rows after")
plot(matrix.det(t), "det")
plot(inv.get(1, 0), "inv")
plot(sq.get(1, 1), "mult")
plot(t.get(0, 1), "transpose")
plot(s.avg(), "sum")
plot(m.columns() * 10 + gone.sum(), "shape")
plot(hist.rows(), "rows")
plot(hist.col(0).sum(), "col")
plot(names.get(0, 1) == "b" ? str.length(names.row(0).join("")) : -1, "text")
`

// Matrices are made, set, shaped, combined and worked out as Pine's: a
// var matrix keeps its rows from bar to bar.
func TestMatrices(t *testing.T) {
	_, m := run(t, matrixScript, closes(1, 2, 3))
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	checkPlot(t, m, 0, 1, 1, 1)
	checkPlot(t, m, 1, -2, -2, -2)
	checkPlot(t, m, 2, 1.5, 1.5, 1.5)
	checkPlot(t, m, 3, 22, 22, 22)
	checkPlot(t, m, 4, 3, 3, 3)
	checkPlot(t, m, 5, 12.5, 12.5, 12.5)
	checkPlot(t, m, 6, 38, 38, 38)
	checkPlot(t, m, 7, 1, 2, 3)
	checkPlot(t, m, 8, 1, 3, 6)
	checkPlot(t, m, 9, 2, 2, 2)
}

func TestMatricesRunAgain(t *testing.T) {
	checkIncremental(t, "matrices", matrixScript)
}

const enumScript = `//@version=6
indicator("我的指标", overlay = true)
enum tz
    utc  = "UTC"
    exch = ""
    ny
enum Side
    long
    short
tz zone = input.enum(tz.exch, "Zone")
side = close > open ? Side.long : Side.short
var hits = map.new<Side, int>()
hits.put(side, nz(hits.get(side)) + 1)
code = switch zone
    tz.utc  => 1
    tz.exch => 2
    => 3
plot(code, "zone")
plot(str.length(str.tostring(zone)), "title")
plot(str.tostring(tz.ny) == "ny" ? 1 : 0, "name")
plot(side == Side.long ? 1 : 0, "side")
plot(nz(hits.get(Side.long)), "long")
`

// An enum's fields are values compared, switched on and kept in maps,
// written as their titles, and picked in the settings by input.enum.
func TestEnums(t *testing.T) {
	bars := closes(1, 2, 3)
	bars[0].O, bars[2].O = 0, 2 // up bars: long
	s, m := run(t, enumScript, bars)
	if in := s.Inputs[0]; in.Kind != "string" || in.Def != 1 || strings.Join(in.Options, "|") != "UTC|exch|ny" {
		t.Fatalf("input.enum lists %+v", in)
	}
	checkPlot(t, m, 0, 2, 2, 2)
	checkPlot(t, m, 1, 0, 0, 0)
	checkPlot(t, m, 2, 1, 1, 1)
	checkPlot(t, m, 3, 1, 0, 1)
	checkPlot(t, m, 4, 1, 1, 2)
	m = s.Run(nil, bars, []float64{0}, 0, m.env)
	checkPlot(t, m, 0, 1, 1, 1)
	checkPlot(t, m, 1, 3, 3, 3)
}

func TestEnumInputOptionsAreFields(t *testing.T) {
	_, err := Compile("//@version=6\nindicator(\"x\")\nenum E\n    a\n    b\nv = input.enum(E.a, \"E\", options = [E.a, 7])\nplot(0)")
	if err == nil || !strings.Contains(err.Error(), "options") {
		t.Fatalf("options of another enum's fields: %v", err)
	}
}
