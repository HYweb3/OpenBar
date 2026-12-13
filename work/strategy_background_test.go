package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"candle/market"
)

// armedBackground sets up an armed strategy → live bridge, then converts its
// primary run to a background run backed by a private feed that serves the same
// bars the chart had. It models "convert a running strategy to background".
func armedBackground(t *testing.T) (*application, []market.Bar) {
	t.Helper()
	a, _ := armedAuto(t)
	run := a.autoState()
	bars := fakeBars(600, 3_600_000)
	// armedAuto sets the global indicator id but not the run's; mirror what a
	// real arm does before freezing the definition.
	run.IndID = a.set.AutoTrade.IndID
	run.StratKind = a.indicators[0].Kind
	run.StratParams = append([]float64(nil), a.indicators[0].Params...)
	// Freeze the strategy definition exactly as a background save would.
	a.syncBackgroundDef(run, nil)
	if run.BgKind == "" {
		t.Fatal("no frozen strategy definition to run in background")
	}
	run.Background = true
	// Keep IndID stable (part of the run key); background runs ignore chart binding.
	// Give the private feed its own bars, independently of any chart.
	run.bg = &backgroundFeed{bars: append([]market.Bar(nil), bars...)}
	return a, bars
}

// A background run computes the same signals with no chart backing it at all.
func TestBackgroundRunSignalsWithoutChart(t *testing.T) {
	a, _ := armedBackground(t)
	run := a.autoState()
	// Detach every chart: a background run must not read any of them.
	a.cells = nil
	a.tabs = nil
	got := a.runSignals(run)
	if len(got) == 0 {
		t.Fatal("background run produced no signals with no chart present")
	}
	if _, _, ok := a.runBarTimes(run); !ok {
		t.Fatal("background run found no closed bar from its private feed")
	}
}

// Chart operations that would break a chart-bound run leave a background run
// untouched: changing symbol/interval on the active chart, switching tabs,
// loading a layout with a different strategy, and deleting every indicator.
func TestBackgroundRunIgnoresChartOperations(t *testing.T) {
	a, _ := armedBackground(t)
	run := a.autoState()
	want := fmt.Sprint(a.runSignals(run))
	if want == "[]" {
		t.Fatal("background run had no baseline signals")
	}

	// Change the active chart's market and period, delete all indicators, and
	// add a fresh copied tab — none of this may reach the background run.
	a.open("ETHUSDT.P", "4h")
	a.loading, a.atStart, a.stream = false, true, live
	a.bars = fakeBars(600, 14_400_000)
	for _, cl := range a.allCells() {
		cl.indicators = nil
	}
	a.tabAdd()

	if got := fmt.Sprint(a.runSignals(run)); got != want {
		t.Fatalf("background signals changed after chart operations:\n got %s\nwant %s", got, want)
	}
	if !a.autoRunStrategyStillUsable(run) {
		t.Fatal("deleting chart indicators invalidated a background strategy")
	}
	a.pollOneAuto(run)
	if run.Error != "" {
		t.Fatalf("chart operations set an error on a background run: %s", run.Error)
	}
}

// The frozen definition persists into settings and a background run re-arms at
// launch even with the global AutoStart switch off.
func TestBackgroundRunPersistsAndAutoStartsWithoutGlobalSwitch(t *testing.T) {
	a, _ := armedBackground(t)
	run := a.autoState()
	run.On = true
	a.set.AutoTrade.AutoStart = false

	a.captureAutoRuns()
	if len(a.set.AutoTrade.Runs) == 0 {
		t.Fatal("no runs saved")
	}
	st := a.set.AutoTrade.Runs[0]
	if !st.Background || !st.On {
		t.Fatalf("background run not persisted armed: bg=%v on=%v", st.Background, st.On)
	}
	if st.BgKind == "" || len(st.BgParams) == 0 {
		t.Fatal("frozen strategy definition not persisted")
	}

	// Simulate a restart with no chart open.
	a.restoreAutoRuns()
	a.cells, a.tabs = nil, nil
	restored := a.autoState()
	if !restored.Background || !restored.AutoStartPending {
		t.Fatalf("background run not pending after restore: bg=%v pending=%v", restored.Background, restored.AutoStartPending)
	}

	// Inject a deterministic feed and drive the arm through autoStartRuns.
	a.backgroundFeedFn = func(_, _ string) market.Feed {
		return bgFeedAdapter{bars: fakeBars(600, 3_600_000)}
	}
	a.spawn = func(fn func()) { go fn() }
	a.realTrade.On = true
	a.autoStartRuns()
	deadline := time.Now().Add(2 * time.Second)
	for !restored.On && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !restored.On {
		t.Fatal("background run was not re-armed at launch with AutoStart off")
	}
	if restored.StratKind == "" {
		t.Fatal("background run lost its script after restart with no chart")
	}
	if restored.bg == nil {
		t.Fatal("background run has no private feed after auto-start")
	}
	restored.bg.stop()
}

// Stopping a background run tears down its private feed.
func TestStopBackgroundRunStopsFeed(t *testing.T) {
	a, _ := armedBackground(t)
	run := a.autoState()
	feed := run.bg
	a.stopRun(run)
	if feed.cancel != nil {
		t.Fatal("background feed still running after stop")
	}
	if run.bg != nil {
		t.Fatal("stopped run still holds a background feed")
	}
}

// Background runs carry a leading star in the manager so they stand out.
func TestBackgroundRunNameStar(t *testing.T) {
	run := &autoTradeRuntime{Strategy: "EMA", Symbol: "BTCUSDT", Interval: "1h"}
	plain := nonEmpty("EMA", "BTCUSDT", "1h")
	if got := runNameText(run); got != plain {
		t.Fatalf("unexpected chart run name: %q", got)
	}
	run.Background = true
	got := runNameText(run)
	if !strings.HasPrefix(got, "★ ") {
		t.Fatalf("background run name lacks leading star: %q", got)
	}
	if !strings.HasSuffix(got, plain) {
		t.Fatalf("background run name lost its identity: %q", got)
	}
}

// bgFeedAdapter satisfies market.Feed with just Klines; unused methods are
// harmless no-ops because the background pump only calls Klines.
type bgFeedAdapter struct {
	market.Feed
	bars []market.Bar
}

func (f bgFeedAdapter) Klines(_ context.Context, _, _ string, _ int64, _ int) ([]market.Bar, error) {
	return f.bars, nil
}
