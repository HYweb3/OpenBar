package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/pine"
	"candle/trading"
)

func TestAutoPrimarySignalsStayBoundWhenAnotherChartReusesIndicatorID(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := a.runSignals(run)
	if len(want) == 0 {
		t.Fatal("bound BTC strategy produced no signals")
	}

	// Indicator IDs are local to a chart; two charts commonly both use ID 1.
	a.cells[1].indicators[0].ID = run.IndID
	a.setActive(1)
	got := a.runResultSignals(run)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal("BTC run consumed another chart's signals after switching to ETH")
	}
}

func TestAutoPrimarySignalsStayBoundWhenTimeframeReusesIndicatorID(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := a.runSignals(run)
	a.cells[1].symbol = run.Symbol
	a.cells[1].indicators[0].ID = run.IndID
	a.setActive(1)
	if got := a.runResultSignals(run); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal("1h run consumed the active 4h chart's signals")
	}
}

func TestAutoRunSyntheticSignalsDoNotChangeWhenChartLosesFocus(t *testing.T) {
	for _, chartType := range []string{"heikin", "renko"} {
		t.Run(chartType, func(t *testing.T) {
			a, _ := multiAuto(t)
			a.set.Chart.Type = chartType
			a.armAutoTrade()
			run := a.autoState()
			want := a.runResultSignals(run)
			if len(want) == 0 {
				t.Fatal("active chart produced no signals")
			}
			a.setActive(1)
			if got := a.runResultSignals(run); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatal("strategy signals changed when its chart lost focus")
			}
		})
	}
}

func TestAutoRunKeepsLiveSignalsAndBarTimesDuringChartReplay(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	want := fmt.Sprint(a.runResultSignals(run))
	wantClosed, wantPrev, ok := a.runBarTimes(run)
	if !ok {
		t.Fatal("no closed live bar")
	}
	a.replay.active, a.replay.full = true, a.bars
	a.bars = a.bars[:150]
	if got := fmt.Sprint(a.runResultSignals(run)); got != want {
		t.Error("live strategy consumed historical replay signals")
	}
	if closed, prev, ok := a.runBarTimes(run); !ok || closed != wantClosed || prev != wantPrev {
		t.Errorf("live cursor followed replay: closed=%d prev=%d ok=%v, want %d %d", closed, prev, ok, wantClosed, wantPrev)
	}
}

func TestAutoRunAmbiguousChartBindingPausesInsteadOfChoosingFirst(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	dup := newCell(a.cells[0].saved(), a.set.Chart)
	dup.bars = a.cells[0].bars
	dup.indicators[0].Params = []float64{15, 55}
	a.cells = append([]*cell{dup}, a.cells...)
	if cl := a.autoRunCell(run); cl != nil {
		t.Fatal("ambiguous strategy binding selected an arbitrary chart")
	}
	if got := a.runResultSignals(run); len(got) != 0 {
		t.Fatal("ambiguous strategy binding produced tradable signals")
	}
	a.pollOneAuto(run)
	if run.Error == "" {
		t.Fatal("ambiguous strategy binding was not surfaced as paused")
	}
	a.autoState().Dialog, a.autoTab = true, 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText(run.Error) {
		t.Fatal("manager did not show the ambiguous binding as paused")
	}
}

func TestAutoRunMissingIndicatorDoesNotUseSameMarketChart(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.autoState()
	a.cells[0].indicators = nil
	if cl := a.autoRunCell(run); cl != nil {
		t.Fatal("deleted strategy still resolved to an apparently healthy chart")
	}
}

func TestAutoRunInvalidatesChangedBitgetAccountMode(t *testing.T) {
	a, _ := multiAuto(t)
	cfg := a.trading.Profiles[0]
	cfg.Exchange, cfg.AccountMode = trading.Bitget, "classic"
	a.trading.Profiles[0] = cfg
	a.trading.Profiles[0].Name = "renamed"
	if !a.autoAccountStillValid(cfg) {
		t.Fatal("display-name change invalidated the account")
	}
	a.trading.Profiles[0].AccountMode = "unified"
	if a.autoAccountStillValid(cfg) {
		t.Fatal("classic-account run stayed valid after profile changed to UTA")
	}
}

func TestAutoRunRejectsDifferentFeedForSameAccountPosition(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.newAutoRunOn(2, "Other feed", "BYBIT:BTCUSDT.P", "4h")
	if a.armRun(run) {
		t.Fatal("two feeds armed strategies against the same account position")
	}
}

func TestAutoRunDifferentFeedOnDistinctAccountDoesNotConflict(t *testing.T) {
	a, _ := multiAuto(t)
	a.armAutoTrade()
	run := a.newAutoRunOn(2, "Other account", "BYBIT:BTCUSDT.P", "4h")
	run.Cfg = a.autoTrade.Cfg
	run.Cfg.Account.ID = "other-account"
	run.Cfg.Account.APIKey = "other-api-key"
	if a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("distinct API accounts were treated as the same position")
	}
	// The same market on a different API account is an independent exposure.
	run.Symbol = a.autoTrade.Symbol
	if a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("different accounts must run the same market independently")
	}
	// Two runs on one account still fight over the same native position.
	run.Cfg.Account = a.autoTrade.Cfg.Account
	if !a.autoRunsConflict(a.autoState(), run) {
		t.Fatal("same account and native position must conflict")
	}
}

func TestAutoRunUnavailableFeedPausesAndResyncsWithoutBackfill(t *testing.T) {
	for _, state := range []string{"loading", "connecting", "reconnecting"} {
		t.Run(state, func(t *testing.T) {
			a, res, f := liveAuto(t)
			run := a.autoState()
			last := closeLastBar(a)
			cursor := a.bars[len(a.bars)-2].T
			run.LastBarT = cursor
			res.Signals = []pine.StrategySignal{{Time: last.T, Kind: "entry", ID: "during-outage", Side: 1, SL: math.NaN(), TP: math.NaN()}}
			injectAutoResult(t, a, res)
			switch state {
			case "loading":
				a.loading = true
			case "connecting":
				a.stream = connecting
			case "reconnecting":
				a.stream = reconnecting
			}
			a.pollOneAuto(run)
			if run.LastBarT != cursor || len(f.places) != 0 {
				t.Fatal("unavailable feed advanced the signal cursor or submitted an order")
			}
			if run.Error == "" {
				t.Fatal("unavailable feed did not show a paused reason")
			}
			if state == "loading" {
				a.autoState().Dialog, a.autoTab = true, 1
				tt := newTester(a, true)
				tt.Frame()
				if !tt.HasText(run.Error) {
					t.Fatal("manager did not show unavailable-feed pause")
				}
			}

			a.loading, a.stream = false, live
			a.pollOneAuto(run)
			a.pollOneAuto(run)
			if run.LastBarT != last.T || len(f.places) != 0 || len(run.Queue) != 0 {
				t.Fatal("feed recovery backfilled outage signals instead of resynchronizing")
			}
			if run.Error != "" {
				t.Fatalf("feed recovery retained paused reason: %s", run.Error)
			}
			next := last
			next.T += time.Hour.Milliseconds()
			a.bars = append(a.bars, next)
			a.clock += time.Hour.Milliseconds()
			res.Signals = []pine.StrategySignal{{Time: next.T, Kind: "entry", ID: "after-recovery", Side: 1, SL: math.NaN(), TP: math.NaN()}}
			injectAutoResult(t, a, res)
			a.pollOneAuto(run)
			if len(f.places) != 1 {
				t.Fatalf("fresh post-recovery signal did not resume: orders=%d error=%s", len(f.places), run.Error)
			}
		})
	}
}

// armBindingRun builds a genuinely armed run on the active chart, as the
// dialog's 启动 button does, so its id, key and market match a real session.
func armBindingRun(t *testing.T) *application {
	t.Helper()
	a, _ := armedAuto(t)
	at := a.autoState()
	at.IndID = a.set.AutoTrade.IndID
	at.Symbol, at.Interval = a.symbol, a.interval
	at.Key = autoRunKeyForAccount(at.IndID, a.symbol, a.interval, "acct")
	a.armRun(at)
	if !at.On {
		t.Fatalf("could not arm run: %s", at.Error)
	}
	return a
}

// 快速创建 copies the shown tab — charts, indicators and the strategy — into
// a new tab. The copy carries the same chart-local indicator id, so both tabs
// hold a cell that matches the armed run. That must NOT read as an ambiguous
// binding: the run keeps trading on whichever tab is shown, and never pauses
// when the user switches between the original and its copy.
func TestAutoRunSurvivesQuickTabCopyAndSwitch(t *testing.T) {
	a := armBindingRun(t)
	run := &a.autoTrade
	if cl := a.autoRunCell(run); cl == nil {
		t.Fatal("armed run has no bound chart")
	}

	a.tabAdd() // copies the shown tab, including the strategy, and shows the copy
	if len(a.tabs) != 2 {
		t.Fatalf("tabAdd made %d tabs, want 2", len(a.tabs))
	}
	for _, shown := range []int{1, 0, 1} {
		a.showTab(shown)
		a.pollOneAuto(run)
		if !run.On {
			t.Fatalf("switching to tab %d stopped the run: %s", shown, run.Error)
		}
		if run.Error != "" {
			t.Fatalf("switching to tab %d paused the run: %s", shown, run.Error)
		}
		if cl := a.autoRunCell(run); cl == nil {
			t.Fatalf("switching to tab %d lost the bound chart", shown)
		}
	}
}

// A run bound to a strategy on a HIDDEN tab must keep trading while another
// tab is shown. The hidden tab's own cell is the source; a different tab with
// a different market must not be borrowed.
func TestAutoRunBindsToHiddenTabChartWhileAnotherShows(t *testing.T) {
	a := armBindingRun(t)
	run := &a.autoTrade
	indID, sym, iv := run.IndID, run.Symbol, run.Interval

	// Open a second tab on a different market and show it, hiding the bound one.
	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "ETHUSDT.P", Interval: "4h"}}})
	a.showTab(len(a.tabs) - 1)
	a.loading, a.atStart, a.stream = false, true, live
	// Give the new tab's chart the same indicator id but a different market.
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.indicators[len(a.indicators)-1].ID = indID
	a.cells[0].indicators = a.indicators

	if cl := a.autoRunCell(run); cl == nil {
		t.Fatal("hidden-tab binding was lost while another tab shows")
	} else if cl.symbol != sym || cl.interval != iv {
		t.Fatalf("run borrowed the shown tab's market %s/%s, want %s/%s", cl.symbol, cl.interval, sym, iv)
	}
	a.pollOneAuto(run)
	if !run.On || run.Error != "" {
		t.Fatalf("hidden-tab run paused while another tab shows: On=%v %s", run.On, run.Error)
	}
}

// A live run computes signals from the strategy definition frozen at arm
// time. Loading a layout, applying a template or editing the chart may change
// the bound cell's script or inputs; the run must keep trading what it was
// armed with instead of silently following the new parameters.
func TestAutoRunSignalsUseFrozenStrategyParameters(t *testing.T) {
	a := armBindingRun(t)
	run := &a.autoTrade
	if run.StratKind == "" || len(run.StratParams) == 0 {
		t.Fatalf("arm did not freeze strategy: kind=%q params=%v", run.StratKind, run.StratParams)
	}
	frozen := append([]float64(nil), run.StratParams...)
	before := a.runSignals(run)

	// Retarget the bound chart's indicator inputs, as a layout/template load
	// would, without stopping the run.
	for i := range a.cells[0].indicators {
		if a.cells[0].indicators[i].ID == run.IndID {
			p := append([]float64(nil), a.cells[0].indicators[i].Params...)
			p[0] += 100
			a.cells[0].indicators[i].Params = p
		}
	}
	after := a.runSignals(run)
	if len(before) != len(after) {
		t.Fatalf("retargeted inputs changed signal count: %d -> %d", len(before), len(after))
	}
	for i := range frozen {
		if run.StratParams[i] != frozen[i] {
			t.Fatalf("frozen parameters mutated: %v -> %v", frozen, run.StratParams)
		}
	}
	if !run.On {
		t.Fatal("retargeting the chart stopped the run")
	}
}

// Two charts in the SAME tab reusing one indicator id remain a real conflict:
// the run must pause rather than silently trade one of two different scripts.
func TestAutoRunStillPausesOnSameTabIndicatorConflict(t *testing.T) {
	a := armBindingRun(t)
	run := &a.autoTrade
	dup := newCell(a.cells[0].saved(), a.set.Chart)
	dup.bars = a.cells[0].bars
	dup.indicators[0].Params = []float64{15, 55}
	a.cells = append([]*cell{dup}, a.cells...)

	if cl := a.autoRunCell(run); cl != nil {
		t.Fatal("same-tab conflicting binding selected an arbitrary chart")
	}
	a.pollOneAuto(run)
	if run.Error == "" {
		t.Fatal("same-tab conflicting binding did not pause the run")
	}
}

// A run trades by the script and the inputs it was started with. A script
// saved over, as by hand, an import or a sync folder, or an input changed on
// the chart shows there, and in the manager, but moves no order until the run
// is started again.
func TestAutoRunKeepsTheScriptItWasStartedWith(t *testing.T) {
	src := func(id string) string {
		return "//@version=6\nstrategy(\"S\", overlay=true)\nn = input.int(20, \"N\")\nif bar_index % n == 0\n    strategy.entry(\"" + id + "\", strategy.long)\nif bar_index % n == 5\n    strategy.close(\"" + id + "\")\n"
	}
	for _, c := range []struct {
		name   string
		change func(a *application, file string)
	}{
		{"the script saved over", func(a *application, file string) {
			write(t, file, src("changed"))
			files, _ := readScripts(filepath.Dir(file), nil)
			a.takeScripts(files, false)
		}},
		{"an input", func(a *application, _ string) { a.cells[0].indicators[0].Params = []float64{30} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, dir := customApp(t)
			file := filepath.Join(dir, "S.pine")
			write(t, file, src("first"))
			a, _ := multiAuto(t)
			files, _ := readScripts(dir, nil)
			a.takeScripts(files, true)
			a.cells[0].indicators[0].Kind, a.cells[0].indicators[0].Params = "pine:S", []float64{20}
			a.armAutoTrade()
			run := a.autoState()
			want := fmt.Sprint(a.runResultSignals(run))
			if !run.On || !strings.Contains(want, "first") {
				t.Fatalf("not started: %q, signals %.80s", run.Error, want)
			}
			const notice = "启动后改过脚本或参数，仍按启动时的运行"
			a.pollOneAuto(run)
			if got := a.autoRunStatus(run); strings.Contains(got, notice) {
				t.Fatalf("said to be changed at once: %s", got)
			}

			c.change(a, file)
			a.pollOneAuto(run)
			if got := fmt.Sprint(a.runResultSignals(run)); got != want {
				t.Fatal("the running strategy follows the change")
			}
			if got := a.autoRunStatus(run); !run.On || !strings.Contains(got, notice) {
				t.Fatalf("on %v, status %q", run.On, got)
			}

			a.stopRun(run)
			if !a.armRun(run) {
				t.Fatal(run.Error)
			}
			a.pollOneAuto(run)
			if got := fmt.Sprint(a.runResultSignals(run)); got == want {
				t.Fatal("started again, it still has the old script or input")
			}
			if got := a.autoRunStatus(run); strings.Contains(got, notice) {
				t.Fatalf("started again, status %q", got)
			}
		})
	}
}
