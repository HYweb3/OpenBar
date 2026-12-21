package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestIndicatorHoverEndsAfterLastButton(t *testing.T) {
	a := withIndicators("ma", "macd")
	for i := range a.indicators {
		a.indicators[i].LegendInputs = "hide"
		a.indicators[i].NoStatusValues = true
	}
	tt := newTester(a, true)
	defer tt.Close()
	for _, name := range []string{"MA", "MACD"} {
		hoverRow(t, tt, name)
		row := findBounds(t, tt, name)
		del := findBounds(t, tt, "删除指标")
		if gap := row.X + row.W - (del.X + del.W); gap < 0 || gap >= del.W {
			t.Errorf("%s legend extends %g past the delete button", name, gap)
		}
		tt.MoveTo(testPoint(del.X+2*del.W, del.Y+del.H/2))
		tt.Frame()
		tt.Frame()
		if tt.HasText("指标设置") {
			t.Errorf("%s controls still visible over empty chart space", name)
		}
	}
}

// The chart beside a short legend row is the chart's: the crosshair follows
// the pointer there and a right click opens the chart's menu.
func TestChartBesideShortLegendRow(t *testing.T) {
	a := withIndicators("ma", "macd")
	tt := newTester(a, true)
	defer tt.Close()
	hoverRow(t, tt, "MA 5")
	del := findBounds(t, tt, "删除指标")
	at := testPoint(del.X+del.W+40, del.Y+del.H/2)
	tt.MoveTo(at)
	tt.Frame()
	before := a.hoveredBar.Peek()
	at.X += 40
	tt.MoveTo(at)
	tt.Frame()
	if a.hoveredBar.Peek() == before {
		t.Errorf("crosshair stayed on bar %d beside the MA row", before)
	}
	tt.RightClickAt(at)
	tt.Frame()
	if !slices.Contains(tt.Menu(), "重置图表") {
		t.Errorf("right click beside the MA row opened %v, want the chart's menu", tt.Menu())
	}
	tt.CloseMenu()
}

// A script with a long name keeps its buttons on the chart.
func TestLegendLongNameKeepsButtons(t *testing.T) {
	a, dir := customApp(t)
	long := "Smart Money Concepts with Order Blocks, Fair Value Gaps, Liquidity Sweeps and Market Structure Breaks"
	write(t, filepath.Join(dir, "smc.pine"), "//@version=6\nindicator(\""+long+"\", overlay = true)\nplot(close)\n")
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	k := customs["pine:smc"]
	if k == nil {
		t.Fatal("smc.pine did not load")
	}
	a.addIndicator(k)
	tt := newTester(a, true)
	defer tt.Close()
	hoverRow(t, tt, long)
	edge := a.cell.chartEl.Bounds().X + a.cell.chartEl.Bounds().W - axisW
	for _, label := range []string{"隐藏指标", "指标设置", "删除指标"} {
		if b := findBounds(t, tt, label); b.X+b.W > edge {
			t.Errorf("%s at %+v, past the chart's edge at %v", label, b, edge)
		}
	}
	shot(t, tt, "legend-long-name")
	click(t, tt, "删除指标")
	if len(a.indicators) != 0 {
		t.Fatalf("删除指标 left %+v", a.indicators)
	}
}
