package pine

import (
	"candle/lang"
	"fmt"
	"math"
	"testing"
)

func TestArrayIndexOutOfBoundsClassification(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		index      float64
		size       int
		bounds     bool
		version    int
	}{
		{"get", "a = array.new_float(2)\nplot(a.get(2))", 2, 2, true, 0},
		{"set", "a = array.new_float(2)\na.set(2, 7)", 2, 2, true, 0},
		{"negative get", "a = array.new_float(2)\nplot(a.get(-3))", -3, 2, true, 0},
		{"negative set", "a = array.new_float(2)\na.set(-3, 7)", -3, 2, true, 0},
		{"empty", "a = array.new_float()\nplot(a.get(0))", 0, 0, true, 0},
		{"na index", "a = array.new_float(2)\nplot(a.get(na))", math.NaN(), 2, false, 0},
		{"empty pop", "a = array.new_float()\nplot(a.pop())", -1, 0, true, 0},
		{"v5 negative get", "a = array.new_float(2)\nplot(a.get(-1))", -1, 2, false, 5},
		{"v5 empty pop", "a = array.new_float()\nplot(a.pop())", -1, 0, true, 5},
		{"v5 get past end", "a = array.new_float(2)\nplot(a.get(2))", 2, 2, true, 5},
		{"invalid size", "a = array.new_float(-1)\nplot(a.size())", 0, 0, false, 0},
		{"na array", "a = array.new_float(2)\na := na\nplot(a.get(0))", 0, 0, false, 0},
		{"array limit", "a = array.new_float(100001)\nplot(a.size())", 0, 0, false, 0},
		{"runtime error", "runtime.error(\"数组下标 2 超出范围（数组有 2 个元素）\")", 0, 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version := 6
			if tc.version != 0 {
				version = tc.version
			}
			s, err := Compile(fmt.Sprintf("//@version=%d\nindicator(\"x\")\n%s", version, tc.body))
			if err != nil {
				t.Fatal(err)
			}
			m := s.Run(nil, closes(1), nil, 0, Env{})
			e, ok := m.Err.(*RunError)
			if !ok || e.ArrayIndexOutOfBounds != tc.bounds || e.Bar != 0 {
				t.Fatalf("error = %#v, want bounds=%v on bar 0", m.Err, tc.bounds)
			}
			if tc.index != 0 || tc.size != 0 || tc.bounds {
				want := lang.F("数组下标 %v 超出范围（数组有 %d 个元素）", tc.index, tc.size)
				if e.Msg != want || e.Error() != want {
					t.Fatalf("array error changed: %q, want %q", e.Msg, want)
				}
			}
		})
	}
}
