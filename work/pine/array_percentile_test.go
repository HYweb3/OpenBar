package pine

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestArrayPercentileLinearInterpolation(t *testing.T) {
	for _, tt := range []struct {
		name, values, percentage string
		want                     float64
	}{
		// TradingView's 1-based rank n*p/100 + 0.5, as PyneCore measured it.
		{"minimum", "30.0, 10.0, 20.0", "0", 10},
		{"maximum", "30.0, 10.0, 20.0", "100", 30},
		{"median", "30.0, 10.0, 20.0", "50", 20},
		{"lower quartile", "30.0, 10.0, 20.0", "25", 12.5},
		{"upper quartile", "30.0, 10.0, 20.0", "75", 27.5},
		{"below the first rank", "10.0, 20.0", "12.5", 10},
		{"even median", "10.0, 20.0, 30.0, 40.0", "50", 25},
		{"negative values", "-10.0, -30.0", "50", -20},
		{"integer array", "30, 10, 20", "25", 12.5},
		{"single value", "7.0", "25", 7},
		{"na between ranks", "30.0, float(na), 10.0", "25", nan},
		{"na sorts last", "30.0, float(na), 10.0", "50", 30},
		{"na at the top", "30.0, float(na), 10.0", "100", nan},
		{"all na", "float(na)", "50", nan},
		{"na percentage", "10.0, 20.0", "na", nan},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := fmt.Sprintf("//@version=6\nindicator(\"percentile\")\na = array.from(%s)\nplot(array.percentile_linear_interpolation(a, %s))\nplot(a.percentile_linear_interpolation(percentage = %s))\nplot(array.get(a, 0))\n", tt.values, tt.percentage, tt.percentage)
			_, m := run(t, src, closes(1))
			checkPlot(t, m, 0, tt.want)
			checkPlot(t, m, 1, tt.want)
		})
	}
}

func TestArrayPercentileKeepsSourceOrder(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("percentile order")
a = array.from(30.0, 10.0, 20.0)
plot(array.percentile_linear_interpolation(percentage=25, id=a))
plot(a.get(0))
plot(a.get(1))
plot(a.get(2))
empty = array.new<float>()
plot(empty.percentile_linear_interpolation(50))
`, closes(1))
	checkPlot(t, m, 0, 12.5)
	checkPlot(t, m, 1, 30)
	checkPlot(t, m, 2, 10)
	checkPlot(t, m, 3, 20)
	checkPlot(t, m, 4, nan)
}

func TestArrayPercentileRequiresPercentage(t *testing.T) {
	for _, call := range []string{"array.percentile_linear_interpolation(a)", "a.percentile_linear_interpolation()"} {
		_, err := Compile("//@version=6\nindicator(\"percentile\")\na = array.from(10.0, 20.0)\nplot(" + call + ")\n")
		if err == nil || !strings.Contains(err.Error(), "percentage") {
			t.Fatalf("%s: error = %v, want missing percentage", call, err)
		}
	}
}

func TestArrayPercentileLiveParity(t *testing.T) {
	checkIncremental(t, "array percentile", `//@version=6
indicator("live percentile")
var a = array.new<float>()
a.push(close)
if a.size() > 5
    a.shift()
plot(a.percentile_linear_interpolation(25))
plot(a.percentile_linear_interpolation(75))
`)
}

// A percentage outside 0 to 100 stops the script, as on TradingView.
func TestArrayPercentileOutOfRange(t *testing.T) {
	for _, p := range []string{"-1", "100.5"} {
		s, err := Compile("//@version=6\nindicator(\"percentile\")\na = array.from(10.0, 20.0)\nplot(a.percentile_linear_interpolation(" + p + "))\n")
		if err != nil {
			t.Fatal(err)
		}
		m := s.Run(nil, closes(1, 2), nil, 0, testEnv)
		var re *RunError
		if !errors.As(m.Err, &re) || re.Bar != 0 {
			t.Fatalf("percentage %s: error = %v, want a run error on bar 0", p, m.Err)
		}
	}
}
