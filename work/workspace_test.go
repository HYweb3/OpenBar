package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 存为模板 keeps the chart's indicators by name; on a chart with none, a
// click on the template puts them all back as they were set, and the file
// keeps the template.
func TestIndicatorTemplate(t *testing.T) {
	a := withIndicators("ma", "macd")
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.indicators[0].Params[0] = 33
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "指标模板")
	click(t, tt, "把图上的指标存为模板")
	shot(t, tt, "template-naming")
	click(t, tt, "保存")
	shot(t, tt, "templates")
	if len(a.set.Templates) != 1 || a.set.Templates[0].Name != "MA + MACD" {
		t.Fatalf("templates after 存为模板: %+v", a.set.Templates)
	}
	for _, ind := range append([]indicator(nil), a.indicators...) {
		a.deleteIndicator(ind.ID)
	}
	tt.Frame()
	click(t, tt, "套用模板 MA + MACD")
	if len(a.indicators) != 2 || a.indicators[0].Kind != "ma" || a.indicators[0].Params[0] != 33 || a.indicators[1].Kind != "macd" {
		t.Fatalf("after applying: %+v", a.indicators)
	}
	a.indicators[0].Params[0] = 7
	if a.set.Templates[0].Indicators[0].Params[0] != 33 {
		t.Fatal("the chart shares its indicators with the template")
	}
	if s := loadSettings(a.file); len(s.Templates) != 1 || len(s.Templates[0].Indicators) != 2 {
		t.Fatalf("read back %+v", s.Templates)
	}
	// The + on a template adds its indicators after the chart's own.
	click(t, tt, "追加模板 MA + MACD")
	if n := len(a.indicators); n != 4 || a.indicators[0].Params[0] != 7 || a.indicators[2].Params[0] != 33 {
		t.Fatalf("after adding: %+v", a.indicators)
	}
	ids := map[int64]bool{}
	for _, ind := range a.indicators {
		ids[ind.ID] = true
	}
	if len(ids) != 4 {
		t.Fatalf("indicators share ids: %+v", a.indicators)
	}
}

// 保存当前布局 keeps the layout and its charts; after another layout and
// market, a click on it brings both back, the charts loading their bars.
func TestSavedLayout(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.file = filepath.Join(t.TempDir(), "settings.json")
	k, _ := kindOf("rsi")
	a.on(a.cells[1], func() { a.addIndicator(k) })
	tt := newTester(a, true)
	click(t, tt, "选择布局")
	click(t, tt, "把当前布局和每个图表的标的、周期、指标、策略一起存下来")
	shot(t, tt, "layout-naming")
	click(t, tt, "保存")
	shot(t, tt, "saved-layouts")
	if len(a.set.Workspaces) != 1 || a.set.Workspaces[0].Name != "我的布局 1" || len(a.set.Workspaces[0].Charts) != 2 {
		t.Fatalf("workspaces after saving: %+v", a.set.Workspaces)
	}
	a.setLayout("s")
	a.open("SOLUSDT", "1d")
	tt.Frame()
	if !a.layoutMenu {
		click(t, tt, "选择布局")
	}
	tt.Advance(time.Second)
	click(t, tt, "打开布局 我的布局 1")
	if a.set.Layout != "2h" || a.shownCells() != 2 || len(a.cells) != 2 {
		t.Fatalf("layout %q, %d charts", a.set.Layout, len(a.cells))
	}
	if c := a.cells[0]; c.symbol != "BTCUSDT" || c.interval != "1h" {
		t.Fatalf("first chart %s %s", c.symbol, c.interval)
	}
	if c := a.cells[1]; c.symbol != "ETHUSDT" || c.interval != "5m" || len(c.indicators) != 1 || c.indicators[0].Kind != "rsi" || c.share == nil {
		t.Fatalf("second chart %s %s %+v, feed %v", c.symbol, c.interval, c.indicators, c.share)
	}
	if _, ok := a.feeds[a.feedKey("SOLUSDT", "1d")]; ok || len(a.feeds) != 2 {
		t.Fatalf("%d feeds, SOL's still asked for", len(a.feeds))
	}
	if s := loadSettings(a.file); s.Layout != "2h" || len(s.Workspaces) != 1 || s.Workspaces[0].Charts[1].Symbol != "ETHUSDT" || s.Workspace != "我的布局 1" {
		t.Fatalf("read back %q %+v, current %q", s.Layout, s.Workspaces, s.Workspace)
	}
	// Changed and saved again, the layout opened is saved over, not twice.
	a.on(a.cells[1], func() { a.open("SOLUSDT", "4h") })
	tt.Frame()
	if !a.layoutMenu {
		click(t, tt, "选择布局")
	}
	click(t, tt, "把当前布局和每个图表的标的、周期、指标、策略一起存下来")
	shot(t, tt, "layout-overwrite")
	click(t, tt, "覆盖")
	if len(a.set.Workspaces) != 1 || a.set.Workspaces[0].Charts[1].Symbol != "SOLUSDT" {
		t.Fatalf("saved over: %+v", a.set.Workspaces)
	}
}

// Settings that fail to save say so on the chart till they do.
func TestSaveFailureShows(t *testing.T) {
	a := testApp()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	os.WriteFile(blocker, nil, 0o644)
	a.file = filepath.Join(blocker, "settings.json") // its folder is a file
	tt := newTester(a, true)
	a.save()
	tt.Frame()
	shot(t, tt, "save-failed")
	if a.saveErr == "" || !tt.HasText("设置没存上") {
		t.Fatalf("a failed save shows nothing: %q", a.saveErr)
	}
	a.file = filepath.Join(dir, "settings.json")
	a.save()
	tt.Frame()
	if a.saveErr != "" || tt.HasText("设置没存上") {
		t.Fatal("the notice stays after the settings saved")
	}
}

// A saved template carries the strategy with its charts: its indicator,
// parameters and run bindings come back stopped, never armed by the click.
func TestSavedLayoutRestoresStrategy(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.AutoTrade.AutoStart = true
	a.set.AutoTrade.IndID = 42
	a.set.AutoTrade.SizeMode = "fixed"
	a.set.AutoTrade.Amount = "0.01"
	a.autoTrade = autoTradeRuntime{RunID: "run-1", Key: "42|BTCUSDT|1h|acct",
		IndID: 42, Symbol: "BTCUSDT", Interval: "1h", Strategy: "MA", On: true}
	a.saveWorkspace("策略模板")
	if w := a.set.Workspaces[0]; w.Auto == nil || w.Auto.IndID != 42 || w.Auto.Amount != "0.01" || len(w.Auto.Runs) != 1 {
		t.Fatalf("template did not keep the strategy: %+v", w.Auto)
	}
	a.set.AutoTrade.IndID = 0
	a.set.AutoTrade.Amount = ""
	a.set.AutoTrade.Runs = nil
	a.autoTrade = autoTradeRuntime{}
	a.loadWorkspace(a.set.Workspaces[0])
	if a.set.AutoTrade.IndID != 42 || a.set.AutoTrade.SizeMode != "fixed" || a.set.AutoTrade.Amount != "0.01" {
		t.Fatalf("strategy settings not restored: %+v", a.set.AutoTrade)
	}
	if len(a.set.AutoTrade.Runs) != 1 || a.set.AutoTrade.Runs[0].On {
		t.Fatalf("restored runs must be stopped: %+v", a.set.AutoTrade.Runs)
	}
	if a.autoTrade.On || a.autoTrade.IndID != 42 || !a.set.AutoTrade.AutoStart {
		t.Fatalf("restored runtime %+v, autoStart %v", a.autoTrade, a.set.AutoTrade.AutoStart)
	}
}

// Opening a saved template must never rebind a strategy that is already
// trading: the charts change, the run keeps its account, symbol and settings,
// and the user is told why the template's strategy was left alone.
func TestSavedLayoutLeavesRunningStrategyAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(*application, workspace)
	}{
		{"apply to current window", func(a *application, w workspace) { a.loadWorkspace(w) }},
		{"open as a new tab", func(a *application, w workspace) { a.tabAddAs(w) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := layoutApp("2h", [2]string{"ETHUSDT", "5m"})
			a.file = filepath.Join(t.TempDir(), "settings.json")
			a.set.AutoTrade.AutoStart = true
			a.set.AutoTrade.IndID = 7
			a.set.AutoTrade.Amount = "0.01"
			a.autoTrade = autoTradeRuntime{RunID: "run-7", Key: "7|ETHUSDT|5m|acct",
				IndID: 7, Symbol: "ETHUSDT", Interval: "5m", Strategy: "MA", On: true}
			a.saveWorkspace("运行模板")
			w := a.set.Workspaces[0]
			if w.Auto == nil || w.Auto.IndID != 7 {
				t.Fatalf("template did not keep the running strategy: %+v", w.Auto)
			}
			// The user changed the current strategy after saving the template.
			a.set.AutoTrade.IndID = 9
			a.set.AutoTrade.Amount = "0.02"
			a.autoAlert, a.notices = "", nil
			tc.open(a, w)
			if a.set.AutoTrade.IndID != 9 || a.set.AutoTrade.Amount != "0.02" {
				t.Fatalf("template overwrote the live strategy: %+v", a.set.AutoTrade)
			}
			if !a.autoTrade.On || a.autoTrade.IndID != 7 || a.autoTrade.Symbol != "ETHUSDT" {
				t.Fatalf("template stopped or rebound the run: %+v", a.autoTrade)
			}
			if len(a.set.AutoTrade.Runs) == 0 || !a.set.AutoTrade.Runs[0].On {
				t.Fatalf("template lost the running binding: %+v", a.set.AutoTrade.Runs)
			}
			if !strings.Contains(a.autoAlert, "已保留当前策略") || len(a.notices) == 0 {
				t.Fatalf("no visible reason for skipping the template strategy: %q, %+v", a.autoAlert, a.notices)
			}
		})
	}
}
