package main

import "testing"

// A tab of three moved to a window of its own, the main window shows the
// next one's chart, not the one that left.
func TestDetachActiveMiddleTabRebindsMainChart(t *testing.T) {
	a, main, opened := windowsApp(t, defaultSettings())
	defer main.Close()
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "ETHUSDT", Interval: "1h"}}})
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "SOLUSDT", Interval: "1h"}}})
	successor := a.activeCell()
	a.showTab(1)
	moved := a.activeCell()
	fill(a, moved)
	fill(a, successor)
	main.Frame()
	main.Frame()
	oldMount := moved.chartEl
	if !oldMount.Valid() {
		t.Fatal("the active tab's chart must be mounted before detach")
	}

	tab, ok := main.Find("显示标签 " + a.tabLabel(1))
	if !ok {
		t.Fatal("the active tab is missing")
	}
	point := testPoint(tab.X+tab.W/2, tab.Y+tab.H/2)
	main.PressButton(point, 1, 1)
	main.ReleaseButton(point, 1)
	main.Frame()
	if err := main.ChooseMenuItem("移到新窗口"); err != nil {
		t.Fatal(err)
	}
	window := opened["chart-1"]
	if window == nil {
		t.Fatal("the detached window was not opened")
	}
	defer window.Destroy()
	for range 2 {
		main.Frame()
		window.Frame()
	}

	if a.set.Tab != 1 || a.mainWindow().cells[0] != successor || a.windows[1].cells[0] != moved {
		t.Fatal("the successor and detached charts did not retain their expected owners")
	}
	if !successor.chartEl.Valid() || !moved.chartEl.Valid() || oldMount.Valid() {
		t.Fatalf("successor mounted=%t, detached mounted=%t, old main mount still valid=%t",
			successor.chartEl.Valid(), moved.chartEl.Valid(), oldMount.Valid())
	}
}

// The same as the tab shown is closed: the next one, at its place, comes with
// its own chart.
func TestCloseActiveMiddleTabShowsNextChart(t *testing.T) {
	a, main, _ := windowsApp(t, defaultSettings())
	defer main.Close()
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "ETHUSDT", Interval: "1h"}}})
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "SOLUSDT", Interval: "1h"}}})
	next := a.activeCell()
	a.showTab(1)
	closed := a.activeCell()
	fill(a, closed)
	fill(a, next)
	main.Frame()
	main.Frame()
	a.closeTab(1)
	main.Frame()
	main.Frame()
	if a.activeCell() != next || !next.chartEl.Valid() || closed.chartEl.Valid() {
		t.Fatalf("the next tab's chart mounted=%t, the closed one's %t", next.chartEl.Valid(), closed.chartEl.Valid())
	}
}
