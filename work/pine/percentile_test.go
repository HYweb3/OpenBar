package pine

import "testing"

func TestPercentileNearestRank(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Percentiles")
plot(ta.percentile_nearest_rank(close, 4, 0))
plot(ta.percentile_nearest_rank(close, 4, 25))
plot(ta.percentile_nearest_rank(close, 4, 50))
plot(ta.percentile_nearest_rank(close, 4, 75))
plot(ta.percentile_nearest_rank(close, 4, 97))
plot(ta.percentile_nearest_rank(close, 4, 100))
plot(ta.percentile_nearest_rank(percentage=50, length=4, source=close))
plot(ta.percentile_nearest_rank(close, 1, 97))
`, closes(8, 2, 6, 4, 10))
	// Sorted windows: 2 4 6 8 at bar 3, 2 4 6 10 at bar 4.
	checkPlot(t, m, 0, na, na, na, 2, 2)
	checkPlot(t, m, 1, na, na, na, 2, 2)
	checkPlot(t, m, 2, na, na, na, 4, 4)
	checkPlot(t, m, 3, na, na, na, 6, 6)
	checkPlot(t, m, 4, na, na, na, 8, 10)
	checkPlot(t, m, 5, na, na, na, 8, 10)
	checkPlot(t, m, 6, na, na, na, 4, 4)
	checkPlot(t, m, 7, 8, 2, 6, 4, 10)
}

func TestPercentileNearestRankMissingValues(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Missing values")
plot(ta.percentile_nearest_rank(close, 3, 50))
plot(ta.percentile_nearest_rank(close, 3, 100))
`, closes(na, na, na, 8, na, 2, 6, 4))
	checkPlot(t, m, 0, na, na, na, 8, 8, 2, 2, 4)
	checkPlot(t, m, 1, na, na, na, 8, 8, 8, 6, 6)
}

func TestPercentileNearestRankIntegerBoundary(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Integer rank")
plot(ta.percentile_nearest_rank(bar_index, 100, 100 - 93))
`, testBars(100))
	if got := m.Plots[0][99]; got != 6 {
		t.Fatalf("seventh percentile of 0..99 = %v, want 6", got)
	}
}

func TestPercentileNearestRankConditionalAndDynamic(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Dynamic percentiles")
float conditional = na
if bar_index == 4
    conditional := ta.percentile_nearest_rank(close, 3, 50)
plot(conditional)
plot(ta.percentile_nearest_rank(close, bar_index % 2 + 2, bar_index % 2 == 0 ? 25 : 100))
`, closes(8, 2, 6, 4, 10))
	checkPlot(t, m, 0, na, na, na, na, 6)
	checkPlot(t, m, 1, na, na, 2, 6, 4)
}

func TestPercentileNearestRankIncremental(t *testing.T) {
	checkIncremental(t, "percentile", `//@version=6
indicator("Percentile replay")
f(source, length, percentage) => ta.percentile_nearest_rank(source, length, percentage)
plot(f(close, 7, 97))
plot(f(high, 5, 3))
plot(ta.percentile_nearest_rank(close, bar_index % 5 + 2, bar_index % 101))
`)
}

func TestPercentileNearestRankArguments(t *testing.T) {
	for _, call := range []string{
		`ta.percentile_nearest_rank(close, 5)`,
		`ta.percentile_nearest_rank("close", 5, 50)`,
		`ta.percentile_nearest_rank(close, "5", 50)`,
		`ta.percentile_nearest_rank(close, 5, "50")`,
	} {
		if _, err := Compile("indicator(\"x\")\nplot(" + call + ")"); err == nil {
			t.Errorf("compiled invalid call %s", call)
		}
	}
}
