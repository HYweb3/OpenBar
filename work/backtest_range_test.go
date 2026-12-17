package main

// The backtest range's right-hand presets: "最近3年" (3y) and "全部" (all).
// "3y" counts back 3*365 days from the newest bar and clamps to the first bar
// when history is shorter; "all" spans every loaded bar. Both rerun the
// strategy over their window and stay in sync with the From/To fields.

import (
	"testing"
	"time"

	"candle/market"
)

// longBars gives more than three years of daily bars so "3y" is not clamped,
// while shortBars holds fewer so it is. Both end on the same local day.
func longBars() []market.Bar { return fakeBars(4*365+30, 86_400_000) }
func shortBars() []market.Bar { return fakeBars(200, 86_400_000) }

func TestStrategyRange3yCountsBackThreeYears(t *testing.T) {
	a := testApp()
	a.bars = longBars()
	a.stratRange = strategyRangeState{Preset: "3y"}

	from, to, ok := a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatalf("3y range refused: %q", a.stratRange.invalid)
	}
	loc := time.Local
	endDay := dayIn(a.bars[len(a.bars)-1].T, loc)
	first := dayIn(a.bars[0].T, loc)
	want := endDay.AddDate(0, 0, -3*365)
	if !from.Equal(want) || !to.After(endDay) {
		t.Fatalf("3y = %v .. %v, want from %v (first %v, end %v)", from, to, want, first, endDay)
	}
	if a.stratRange.From != want.Format(strategyDateLayout) || a.stratRange.To != endDay.Format(strategyDateLayout) {
		t.Fatalf("3y fields not in sync with bounds: %+v", a.stratRange)
	}
}

func TestStrategyRange3yClampsShortHistory(t *testing.T) {
	a := testApp()
	a.bars = shortBars()
	a.stratRange = strategyRangeState{Preset: "3y"}

	from, _, ok := a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatalf("3y range refused: %q", a.stratRange.invalid)
	}
	first := dayIn(a.bars[0].T, time.Local)
	// Less than three years of data: 3y shows the whole history.
	if !from.Equal(first) {
		t.Fatalf("3y should clamp to first bar %v, got %v", first, from)
	}
	if a.stratRange.From != first.Format(strategyDateLayout) {
		t.Fatalf("3y From not clamped in fields: %+v", a.stratRange)
	}
}

func TestStrategyRangeAllSpansEveryBar(t *testing.T) {
	a := testApp()
	a.bars = longBars()
	a.stratRange = strategyRangeState{Preset: "all"}

	from, to, ok := a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatalf("all range refused: %q", a.stratRange.invalid)
	}
	first, last := a.bars[0].T, a.bars[len(a.bars)-1].T
	if from.UnixMilli() > first || to.UnixMilli() < last {
		t.Fatalf("all = %v .. %v does not cover bars %v .. %v", from, to, first, last)
	}
	if a.stratRange.From != dayIn(first, time.Local).Format(strategyDateLayout) ||
		a.stratRange.To != dayIn(last, time.Local).Format(strategyDateLayout) {
		t.Fatalf("all fields not in sync: %+v", a.stratRange)
	}
	// Unlike "3y", "all" is never clamped: it starts exactly at the first bar
	// even when history is long.
	wanted := dayIn(a.bars[0].T, time.Local)
	if !from.Equal(wanted) {
		t.Fatalf("all from %v, want first bar day %v", from, wanted)
	}
}

// Both new presets must rerun the backtest, not just relabel the same result.
func TestStrategyRange3yAndAllRerunBacktest(t *testing.T) {
	a := testApp()
	a.bars = longBars()
	a.interval = "1d"
	kind, _ := kindOf("strat_ma_cross")
	a.addIndicator(kind)
	entries := a.strategyEntries()
	if len(entries) == 0 {
		t.Fatal("no strategy entry")
	}
	e := entries[0]
	a.stratRange = strategyRangeState{}

	a.stratRange.Preset = "3y"
	f3, t3, ok := a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatal("3y did not resolve")
	}
	res3 := a.strategyRangedResult(e, f3, t3)

	a.stratRange.Preset = "all"
	fa, ta, ok := a.strategyRangeBounds(a.bars)
	if !ok {
		t.Fatal("all did not resolve")
	}
	resAll := a.strategyRangedResult(e, fa, ta)

	if res3 == nil || resAll == nil {
		t.Fatalf("missing ranged results: 3y=%+v all=%+v", res3, resAll)
	}
	if len(res3.EquityCurve) >= len(resAll.EquityCurve) {
		t.Fatalf("3y window not narrower than all: 3y=%d all=%d",
			len(res3.EquityCurve), len(resAll.EquityCurve))
	}
}

// Clicking the two new buttons switches the preset and refreshes the fields;
// the labels exist in the report so users can find them.
func TestStrategyRangeNewPresetButtons(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(400, 3_600_000)
	a.set.DrawTools = false
	kind, _ := kindOf("strat_ma_cross")
	a.addIndicator(kind)
	a.stratOpen = true
	tt := newTester(a, true)

	for _, label := range []string{"最近3年", "全部"} {
		if !tt.HasText(label) {
			t.Errorf("backtest range missing %q among %v", label, tt.Texts())
		}
	}
	click(t, tt, "最近3年")
	if a.stratRange.Preset != "3y" || a.stratRange.From == "" {
		t.Fatalf("click 最近3年 did not apply: %+v", a.stratRange)
	}
	// The strategy report is a modal above the main window, so "全部" here
	// resolves to the range button rather than a main-window pill.
	click(t, tt, "全部")
	if a.stratRange.Preset != "all" || a.stratRange.From == "" {
		t.Fatalf("click 全部 did not apply: %+v", a.stratRange)
	}
}
