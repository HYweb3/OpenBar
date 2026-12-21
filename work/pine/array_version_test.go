package pine

import (
	"candle/lang"
	"fmt"
	"testing"
)

func TestArrayNegativeIndicesByVersion(t *testing.T) {
	// Version 0 is a script without //@version, which TradingView runs as v1.
	for _, version := range []int{0, 5, 6} {
		header := ""
		if version > 0 {
			header = fmt.Sprintf("//@version=%d\n", version)
		}
		for _, tc := range []struct {
			name, body string
			want       float64
		}{
			{"get", "plot(a.get(-1))", 20},
			{"set", "a.set(-1, 30)\nplot(a.get(1))", 30},
			{"insert", "a.insert(-1, 30)\nplot(a.get(1))", 30},
			{"remove", "plot(a.remove(-1))", 20},
		} {
			t.Run(fmt.Sprintf("v%d/%s", version, tc.name), func(t *testing.T) {
				s, err := Compile(header + "indicator(\"Array boundary\")\na = array.from(10, 20)\n" + tc.body)
				if err != nil {
					t.Fatal(err)
				}
				m := s.Run(nil, closes(1), nil, 0, Env{})
				if version < 6 {
					e, ok := m.Err.(*RunError)
					if !ok || e.Msg != lang.F("数组下标 %v 超出范围（数组有 %d 个元素）", -1.0, 2) {
						t.Fatalf("negative index error = %#v", m.Err)
					}
					return
				}
				if m.Err != nil {
					t.Fatal(m.Err)
				}
				checkPlot(t, m, 0, tc.want)
			})
		}
	}
}

func TestArrayLastAndPopInVersion5(t *testing.T) {
	_, m := run(t, `//@version=5
indicator("Array tail")
a = array.from(10, 20)
plot(a.last())
plot(a.pop())
plot(a.last())
`, closes(1))
	checkPlot(t, m, 0, 20)
	checkPlot(t, m, 1, 20)
	checkPlot(t, m, 2, 10)
}

func TestArrayNegativeIndicesRemainOutOfBounds(t *testing.T) {
	for _, version := range []int{5, 6} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			sc, err := Compile(fmt.Sprintf("//@version=%d\nindicator(\"Array boundary\")\na=array.from(10,20)\nplot(a.get(-3))", version))
			if err != nil {
				t.Fatal(err)
			}
			vm := sc.Run(nil, closes(1), nil, 0, Env{})
			e, ok := vm.Err.(*RunError)
			if !ok || e.Msg != lang.F("数组下标 %v 超出范围（数组有 %d 个元素）", -3.0, 2) {
				t.Fatalf("out-of-bounds index error=%#v", vm.Err)
			}
		})
	}
}
