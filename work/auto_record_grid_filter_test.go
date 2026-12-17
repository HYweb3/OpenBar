package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// gridFilterFixture builds an auto-order journal with a mix of strategy rows
// and oscillation-grid rows. Grid rows use the "grid" journal key prefix;
// strategy rows use a run key, exactly as in production.
func gridFilterFixture(t *testing.T) (*application, *ui.Tester, []autoOrderLog) {
	t.Helper()
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	rows := []autoOrderLog{
		// newest first
		{Time: "2026-12-16T10:00:00Z", Sig: "g1", Key: "grid", Strategy: "震荡网格 · b1", Action: "买入", Symbol: "XAUUSDT.P", Interval: "5m", Amount: 0.01, Price: 3600, HasPnL: true, PnL: 0.03, Fee: 0.01},
		{Time: "2026-12-16T09:00:00Z", Sig: "s2", Key: "run|1", Strategy: "MA", Signal: "Exit", Action: "平仓", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 110, HasPnL: true, PnL: 0.02, Fee: 0.005},
		{Time: "2026-12-16T08:00:00Z", Sig: "g2", Key: "grid-gdnlbzvfgr5fs", Strategy: "震荡网格 · t", Action: "卖出", Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P", Interval: "5m", Amount: 0.01, Price: 3680, HasPnL: true, PnL: -0.05, Fee: 0.02},
		{Time: "2026-12-16T07:00:00Z", Sig: "s1", Key: "run|1", Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100},
	}
	a.autoOrdersLoaded, a.autoOrders = true, rows
	a.saveAutoOrders()
	a.autoState().Dialog = true
	a.autoTab = 2
	return a, newTester(a, true), rows
}

// By default the records tab excludes oscillation-grid rows: the count shows
// only strategy rows, and the toggle is offered to bring grid rows back.
func TestAutoRecordGridHiddenByDefault(t *testing.T) {
	a, tt, _ := gridFilterFixture(t)
	if a.autoShowGrid {
		t.Fatal("autoShowGrid should default to false")
	}
	visible := a.autoOrdersVisibleRows(a.autoOrders)
	if len(visible) != 2 {
		t.Fatalf("default visible rows = %d, want 2 strategy rows: %+v", len(visible), visible)
	}
	for _, o := range visible {
		if strings.HasPrefix(o.Key, gridJournalKey) {
			t.Fatalf("grid row leaked into default view: %+v", o)
		}
	}
	if !tt.HasText(lang.T("显示震荡网格")) {
		t.Fatalf("missing show-grid toggle: %v", tt.Texts())
	}
	if tt.HasText(lang.T("隐藏震荡网格")) {
		t.Fatalf("hide-grid toggle shown while grid hidden: %v", tt.Texts())
	}
	if tt.HasText("震荡网格 · b1") {
		t.Fatalf("grid strategy leaked into default table: %v", tt.Texts())
	}
}

// Clicking the toggle includes grid rows; the count and the table both grow.
func TestAutoRecordGridToggleShowsGrid(t *testing.T) {
	a, tt, _ := gridFilterFixture(t)
	click(t, tt, lang.T("显示震荡网格"))
	if !a.autoShowGrid {
		t.Fatal("autoShowGrid not flipped on")
	}
	visible := a.autoOrdersVisibleRows(a.autoOrders)
	if len(visible) != 4 {
		t.Fatalf("visible rows after toggle = %d, want 4", len(visible))
	}
	if !tt.HasText(lang.T("隐藏震荡网格")) {
		t.Fatalf("missing hide-grid toggle after showing grid: %v", tt.Texts())
	}
	if !tt.HasText("震荡网格 · b1") {
		t.Fatalf("grid strategy not visible after toggle: %v", tt.Texts())
	}
}

// The CSV export must contain exactly the visible rows, both with grid hidden
// (default) and after the toggle — never silently fall back to the full journal.
func TestAutoRecordExportMatchesVisibleRows(t *testing.T) {
	a, tt, _ := gridFilterFixture(t)
	var saved []byte
	a.saveCSV = func(name string, data []byte) (string, error) {
		saved = data
		return "/tmp/" + name, nil
	}

	// Default: only the two strategy rows, no grid sigs.
	click(t, tt, "导出 CSV")
	text := string(saved)
	if strings.Contains(text, "g1") || strings.Contains(text, "g2") || strings.Contains(text, "震荡网格") {
		t.Fatalf("default export leaked grid rows: %q", text)
	}
	if !strings.Contains(text, "s2") || !strings.Contains(text, "BTCUSDT,1h,MA,Exit") {
		t.Fatalf("default export missing strategy rows: %q", text)
	}

	// After toggling grid on, the export includes the grid rows too.
	click(t, tt, lang.T("显示震荡网格"))
	click(t, tt, "导出 CSV")
	text = string(saved)
	if !strings.Contains(text, "g1") || !strings.Contains(text, "g2") {
		t.Fatalf("export after toggle missing grid rows: %q", text)
	}
}

// When the filter hides every row (a grid-only journal), the export must not
// silently fall back to the full journal: no file is written. That matches the
// empty table on screen.
func TestAutoRecordExportEmptyWhenAllRowsHidden(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrdersLoaded = true
	a.autoOrders = []autoOrderLog{{Time: "2026-12-16T10:00:00Z", Sig: "g1", Key: "grid", Strategy: "震荡网格 · b1", Action: "买入", Symbol: "XAUUSDT.P"}}
	called := false
	a.saveCSV = func(name string, data []byte) (string, error) {
		called = true
		return "/tmp/" + name, nil
	}
	visible := a.autoOrdersVisibleRows(a.autoOrders)
	if len(visible) != 0 {
		t.Fatalf("grid-only journal visible rows = %d, want 0", len(visible))
	}
	a.exportAutoOrdersCSV(visible)
	if called {
		t.Fatal("export with all rows hidden must not write a file (no fallback to full journal)")
	}
}
