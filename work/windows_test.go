package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

type testWindow struct {
	*ui.Tester
	o      osWindowOptions
	title  string
	closed bool
}

func (w *testWindow) Focus()            { w.o.focused() }
func (w *testWindow) SetTitle(t string) { w.title = t }
func (w *testWindow) Destroy() {
	if !w.closed {
		w.closed = true
		w.Close()
		w.o.closed()
	}
}

// windowsApp is testApp in a main window, the windows it opens kept by key.
func windowsApp(t *testing.T, set settings) (*application, *ui.Tester, map[string]*testWindow) {
	t.Helper()
	a := testAppFrom(set)
	opened := map[string]*testWindow{}
	a.openOS = func(o osWindowOptions) osWindow {
		w := &testWindow{o: o, title: o.title}
		opened[o.key] = w
		w.Tester = ui.NewTester(o.view, float32(o.width), float32(o.height))
		w.Frame()
		return w
	}
	main := ui.NewTester(a.render, 1320, 820)
	main.Frame()
	main.Frame()
	return a, main, opened
}

func shoot(t *testing.T, name string, tt *ui.Tester) {
	dir := os.Getenv("WINDOWS_PNG")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func fill(a *application, c *cell) {
	a.on(c, func() { a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live })
}

// A chart opened in a window of its own goes its own way: its market, its
// bar size and what is traded stay apart from the main window's.
func TestChartInItsOwnWindow(t *testing.T) {
	a, tt, opened := windowsApp(t, defaultSettings())
	mainCell := a.activeCell()
	tt.PressButton(testPoint(chartLeft(a)+300, 300), 1, 1)
	tt.ReleaseButton(testPoint(chartLeft(a)+300, 300), 1)
	tt.Frame()
	if err := tt.ChooseMenuItem("在新窗口打开这个图表"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	w := opened["chart-1"]
	if w == nil || len(a.windows) != 2 {
		t.Fatalf("no window opened: %v, %d windows", opened, len(a.windows))
	}
	other := a.windows[1]
	fill(a, other.cells[0])
	w.Frame()
	w.Focus()
	if a.front != other || a.activeCell() != other.cells[0] {
		t.Fatal("the window did not come to the front")
	}
	click(t, w.Tester, "切换品种")
	w.Frame()
	tt.Frame()
	if !w.HasText("纳指 E-mini") || tt.HasText("纳指 E-mini") {
		t.Fatalf("the search is not in the window alone: open=%v", a.symSearch)
	}
	shoot(t, "search", w.Tester)
	a.choose("ETHUSDT")
	fill(a, other.cells[0])
	w.Frame()
	tt.Frame()
	if other.cells[0].symbol != "ETHUSDT" || mainCell.symbol != "BTCUSDT" {
		t.Fatalf("window shows %s, main %s", other.cells[0].symbol, mainCell.symbol)
	}
	if w.title != "ETH · 1小时 — OpenBar" {
		t.Errorf("title %q", w.title)
	}
	// Orders go by the main window's chart whichever is in front.
	a.on(other.cells[0], func() {
		if a.trades() {
			t.Error("a chart outside the main window trades")
		}
	})
	a.post(func() {
		if a.symbol != "BTCUSDT" || !a.trades() {
			t.Errorf("work behind the user's back runs on %s", a.symbol)
		}
	})
	shoot(t, "window", w.Tester)
	shoot(t, "main", tt)

	got := a.current()
	if got.Charts[0].Symbol != "BTCUSDT" || len(got.Windows) != 1 || got.Windows[0].Charts[0].Symbol != "ETHUSDT" {
		t.Fatalf("saved main %s, windows %+v", got.Charts[0].Symbol, got.Windows)
	}
	b, _, again := windowsApp(t, got)
	for _, w := range b.windows[1:] {
		b.showWindow(w)
	}
	if len(b.windows) != 2 || b.windows[1].cells[0].symbol != "ETHUSDT" || again["chart-1"] == nil {
		t.Fatal("the window did not come back at the next start")
	}

	w.Destroy()
	if len(a.windows) != 1 || a.front != a.mainWindow() || a.activeCell() != mainCell || len(a.current().Windows) != 0 {
		t.Fatal("closing the window did not leave the main one alone")
	}
}

// A tab moved to a window keeps its layout, bars and feeds, and comes back
// as a tab.
func TestTabToWindowAndBack(t *testing.T) {
	a, tt, opened := windowsApp(t, defaultSettings())
	a.addTab(tabSettings{Layout: "2h", Charts: []chartSettings{{Symbol: "ETHUSDT", Interval: "1h"}, {Symbol: "SOLUSDT", Interval: "4h"}}})
	cells := a.cells
	for _, c := range cells {
		fill(a, c)
	}
	tt.Frame()
	a.openTabInWindow(1)
	w := opened["chart-1"]
	if w == nil || len(a.tabs) != 1 || a.set.Layout != "" || a.symbol != "BTCUSDT" {
		t.Fatalf("tabs %d, main layout %q on %s", len(a.tabs), a.set.Layout, a.symbol)
	}
	other := a.windows[1]
	if other.cells[1] != cells[1] || len(cells[1].bars) != 600 {
		t.Fatal("the charts were not moved as they were")
	}
	w.Frame()
	tt.Frame()
	shoot(t, "layout", w.Tester)
	a.in(other, func() {
		if a.shownCells() != 2 {
			t.Errorf("the window shows %d charts", a.shownCells())
		}
	})
	if err := w.Click("放回主窗口"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !w.closed || len(a.windows) != 1 || len(a.tabs) != 2 || a.set.Layout != "2h" || a.cells[1] != cells[1] {
		t.Fatalf("closed=%v windows=%d tabs=%d layout=%q", w.closed, len(a.windows), len(a.tabs), a.set.Layout)
	}
}

// A dialog edits a chart of the window it is in: another window waits.
func TestDialogHoldsTheFront(t *testing.T) {
	a, tt, opened := windowsApp(t, defaultSettings())
	a.openChartInWindow(a.activeCell())
	w := opened["chart-1"]
	fill(a, a.windows[1].cells[0])
	a.openSettings()
	tt.Frame()
	w.Frame()
	if _, ok := w.Find("先关闭另一个窗口里的对话框"); !ok {
		t.Fatal("the other window is not covered")
	}
	w.Focus()
	if a.front != a.mainWindow() {
		t.Fatal("the front changed under an open dialog")
	}
}

func TestLinkedWindowFollows(t *testing.T) {
	a, _, opened := windowsApp(t, defaultSettings())
	a.openChartInWindow(a.activeCell())
	other := a.windows[1]
	a.openSynced("SOLUSDT", "1h")
	if other.cells[0].symbol != "BTCUSDT" {
		t.Fatal("a window not linked followed")
	}
	if err := opened["chart-1"].Click("联动品种"); err != nil {
		t.Fatal(err)
	}
	if other.cells[0].symbol != "SOLUSDT" {
		t.Fatal("linking did not take the main window's market")
	}
	a.in(other, func() { a.openSynced("ETHUSDT", "1h") })
	if got := a.mainWindow().cells[0].symbol; got != "ETHUSDT" {
		t.Fatalf("the main window shows %s", got)
	}
}

// The watchlist and the scanner in windows of their own act on the chart
// window used last, and go back as they close.
func TestPanelWindows(t *testing.T) {
	a, tt, opened := windowsApp(t, defaultSettings())
	a.openScreener()
	tt.Frame()
	click(t, tt, "独立窗口")
	a.set.Chart.Watchlist = "window"
	a.save()
	scr, watch := opened["screener"], opened["watchlist"]
	if scr == nil || watch == nil || a.modalOpen() {
		t.Fatalf("panels %v, modal %v", opened, a.modalOpen())
	}
	a.openChartInWindow(a.activeCell())
	other := a.windows[1]
	opened["chart-1"].Focus()
	for _, w := range []*testWindow{scr, watch} {
		w.Frame()
	}
	shoot(t, "screener", scr.Tester)
	shoot(t, "watchlist", watch.Tester)
	if err := watch.Click("ETH"); err != nil {
		t.Fatal(err)
	}
	if other.cells[0].symbol != "ETHUSDT" || a.mainWindow().cells[0].symbol != "BTCUSDT" {
		t.Fatalf("the row went to main=%s window=%s", a.mainWindow().cells[0].symbol, other.cells[0].symbol)
	}
	watch.Destroy()
	scr.Destroy()
	if a.set.Chart.Watchlist != "" || a.set.Screener.Window || len(a.panels) != 0 {
		t.Fatalf("watchlist %q, screener %v, panels %d", a.set.Chart.Watchlist, a.set.Screener.Window, len(a.panels))
	}
}

// A window focused while another is entered still gets the first period click
// after the nested work unwinds.
func TestWindowFocusedWhileNestedGetsFirstClick(t *testing.T) {
	a, main, opened := windowsApp(t, defaultSettings())
	defer main.Close()
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "ETHUSDT", Interval: "1h"}}})
	main.Frame()
	a.openTabInWindow(1)
	w := opened["chart-1"]
	if w == nil {
		t.Fatal("no window opened")
	}
	defer w.Destroy()
	detached := a.windows[1]
	a.in(detached, func() { a.activate(detached) })
	if a.front != detached || a.chartWindow != detached {
		t.Fatalf("after nested focus front=%t embedded=%t", a.front == detached, a.chartWindow == detached)
	}
	w.Frame()
	main.Frame()
	if err := w.Click("顶栏周期 5分"); err != nil {
		t.Fatal(err)
	}
	w.Frame()
	main.Frame()
	if mainCell := a.mainWindow().cells[0]; mainCell.interval != "1h" {
		t.Fatalf("the main window changed to %s", mainCell.interval)
	}
	if detached.cells[0].interval != "5m" {
		t.Fatalf("the focused window is on %s", detached.cells[0].interval)
	}
}
