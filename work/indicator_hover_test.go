package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestIndicatorControlsStayHovered(t *testing.T) {
	for _, key := range []string{"ma", "macd"} {
		for _, scale := range []float32{1, 1.25, 2} {
			t.Run(fmt.Sprintf("%s/%g", key, scale), func(t *testing.T) {
				a := withIndicators(key)
				a.set.Chart.IndInputs = false
				a.set.Chart.IndLegendValues = false
				tt := newTester(a, true)
				defer tt.Close()
				tt.SetScale(scale)
				tt.Frame()
				kind, _ := kindOf(key)
				name := kind.short
				for cycle := range 3 {
					tt.MoveTo(testPoint(600, 400))
					a.cell.repaintData()
					if cycle%3 == 0 {
						a.refreshIndicator()
					}
					a.publishUI()
					tt.Frame()
					hoverRow(t, tt, name)
					for _, label := range []string{"隐藏指标", "指标设置", "删除指标"} {
						r := findBounds(t, tt, label)
						tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
						tt.Frame()
						tt.Frame()
						if !tt.HasText(label) {
							t.Fatalf("cycle %d: %s disappeared under the pointer", cycle, label)
						}
						for _, tooltip := range []bool{false, true} {
							if tooltip {
								tt.Advance(time.Second)
							}
							a.refreshIndicator()
							tt.Frame()
							tt.Frame()
							if !tt.HasText("指标设置") {
								t.Fatalf("cycle %d: controls disappeared after rebuilding with pointer on %s, tooltip=%v", cycle, label, tooltip)
							}
							if got := findBounds(t, tt, label); got != r {
								t.Fatalf("%s moved under the pointer: %+v -> %+v", label, r, got)
							}
						}
					}
					hoverRow(t, tt, name)
					click(t, tt, "隐藏指标")
					if !a.indicators[0].Hidden {
						t.Fatal("eye button did not hide the indicator")
					}
					tt.MoveTo(testPoint(600, 400))
					tt.Frame()
					tt.Frame()
					if !tt.HasText("显示指标") || tt.HasText("指标设置") {
						t.Fatal("hidden indicator should keep only its eye button away from the row")
					}
					click(t, tt, "显示指标")
					if a.indicators[0].Hidden {
						t.Fatal("eye button did not show the indicator")
					}
				}
				hoverRow(t, tt, name)
				click(t, tt, "指标设置")
				if !a.indDialog {
					t.Fatal("settings button did not open the dialog")
				}
				click(t, tt, "取消")
				hoverRow(t, tt, name)
				click(t, tt, "删除指标")
				if len(a.indicators) != 0 {
					t.Fatal("delete button did not remove the indicator")
				}
			})
		}
	}
}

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

func TestCompareControlsStayHoveredAfterRebuild(t *testing.T) {
	a := testApp()
	a.compares = []*compareSeries{{Symbol: "ETHUSDT", Hidden: true}}
	tt := newTester(a, true)
	defer tt.Close()
	hoverRow(t, tt, "对比 ETH/USDT")
	r := findBounds(t, tt, "移除对比")
	at := testPoint(r.X+r.W/2, r.Y+r.H/2)
	tt.MoveTo(at)
	tt.Advance(time.Second)
	a.refreshIndicator()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("移除对比") {
		t.Fatal("compare controls disappeared after rebuilding under the pointer")
	}
	tt.ClickAt(at)
	tt.Frame()
	tt.Frame()
	if len(a.compares) != 0 {
		t.Fatal("compare remove button did not receive the click after rebuilding")
	}
}

// A row's buttons take no room until the pointer is on it.
func TestLegendRowKeepsNoRoomForButtons(t *testing.T) {
	a := withIndicators("ma")
	a.set.Chart.IndLegendValues = false
	tt := newTester(a, true)
	defer tt.Close()
	tt.MoveTo(testPoint(600, 400))
	tt.Frame()
	idle := findBounds(t, tt, "MA 5")
	hoverRow(t, tt, "MA 5")
	if hovered := findBounds(t, tt, "MA 5"); hovered.W < idle.W+3*22 {
		t.Fatalf("the row is %g wide with its buttons, %g without: room was kept for them", hovered.W, idle.W)
	}
}

// A row the rebuilt legend puts elsewhere leaves its buttons behind.
func TestLegendRowMovedAwayDropsButtons(t *testing.T) {
	a := withIndicators("ma", "boll")
	tt := newTester(a, true)
	defer tt.Close()
	hoverRow(t, tt, "BOLL 20 2")
	if !tt.HasText("指标设置") {
		t.Fatal("no buttons on the row under the pointer")
	}
	a.deleteIndicator(a.indicators[0].ID)
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if tt.HasText("指标设置") {
		t.Fatal("the row moved up from under the pointer and kept its buttons")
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
