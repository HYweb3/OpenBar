package main

import (
	"strings"
	"testing"

	"candle/lang"
	"candle/trading"
)

// The records table shows the exchange fill time when it exists (see
// gridFillTimeText). HIP-3 take-profits are hosted on the venue, so a row's
// fill time can be hours after its signal time. Sorting the raw autoOrders
// slice (which is keyed by signal time) left the visible 时间 column out of
// order. Verify the shared row selector sorts by displayed time, newest first.
func TestGridJournalRowsSortedByDisplayTimeDesc(t *testing.T) {
	a := testApp()
	a.autoOrdersLoaded = true
	key := a.gridJournalKey()
	a.gridJournalShowAll = true // include submitted rows too
	// Signal times are strictly ascending, but fill times are deliberately not,
	// mirroring a hosted TP that filled well after an earlier signal.
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: "gA", Time: "2026-12-17T08:00:00Z", FillTime: "1797504093133", Action: "买入", Price: 100, Amount: 1, Status: "已成交", HasFill: true, FillPrice: 100},
		{Key: key, Sig: "gB", Time: "2026-12-17T09:00:00Z", FillTime: "1797503416086", Action: "卖出", Price: 102, Amount: 1, Status: "已成交", HasFill: true, FillPrice: 102},
		{Key: key, Sig: "gC", Time: "2026-12-17T10:00:00Z", FillTime: "1797506040900", Action: "买入", Price: 101, Amount: 1, Status: "已成交", HasFill: true, FillPrice: 101},
		{Key: key, Sig: "gD", Time: "2026-12-17T11:00:00Z", Action: "买入", Price: 103, Amount: 1, Status: lang.T("挂单已提交，等待成交")},
	}
	rows := a.gridTaskJournalRows()
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	// Display times: gC fill 11:14Z, gD signal 11:00Z (no fill -> fallback),
	// gA fill 10:41Z, gB fill 10:30Z. Before the sort fix the raw slice order
	// was gA,gB,gC,gD -> display times 10:41,10:30,11:14,11:00 (not descending).
	// Assert the invariant: displayed times are non-ascending.
	for i := 1; i < len(rows); i++ {
		prev, cur := gridJournalDisplayTime(rows[i-1]), gridJournalDisplayTime(rows[i])
		if prev < cur {
			t.Fatalf("journal not descending at %d: %s(%d) before %s(%d)",
				i, rows[i-1].Sig, prev, rows[i].Sig, cur)
		}
	}
	// The fill-time helper must agree with the sort key for confirmed rows.
	if got := trading.OrderTimeValue("1797506040900"); got != gridJournalDisplayTime(a.autoOrders[2]) {
		t.Fatalf("display time key mismatch: got %d want %d", gridJournalDisplayTime(a.autoOrders[2]), got)
	}
}

// gridJournalDisplayTime falls back to the signal time when there is no
// parseable fill time, so unconfirmed audit rows still sort sensibly.
func TestGridJournalDisplayTimeFallback(t *testing.T) {
	o := autoOrderLog{Time: "2026-12-17T10:00:00Z", FillTime: "not-a-timestamp"}
	want := trading.OrderTimeValue(o.Time)
	if got := gridJournalDisplayTime(o); got != want {
		t.Fatalf("fallback display time = %d, want %d", got, want)
	}
}

// A settings edit while the ladder is live must seed a bounded replan burst
// and kick an immediate poll, so a change to 每侧档数 shows up at once instead
// of one rung per 2s timer tick.
func TestGridApplyRunningSettingsSeedsReplanBurst(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	cfg := gridDefaults(gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2,
		Levels: 2, SizeMode: gridFixed, Amount: "0.25",
	})
	a.grid = gridRuntime{
		On: true, Cfg: cfg, Reconciled: true,
		Identity: realIdentity{Config: p, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Orders:   map[string]*gridOrder{},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
	}
	// Count immediate polls kicked by gridKickReplan. Do not run the posted
	// callback: the fixture's synchronous spawn would drain the whole burst
	// chain inside this call, leaving nothing to assert.
	kicks := 0
	orig := a.post
	a.post = func(f func()) { kicks++ }
	defer func() { a.post = orig }()

	// Increase the level count while running.
	a.set.Grid = gridDefaults(gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2,
		Levels: 6, SizeMode: gridFixed, Amount: "0.25",
	})
	a.gridApplyRunningSettings()

	if a.grid.Cfg.Levels != 6 {
		t.Fatalf("running config did not adopt new Levels: %d", a.grid.Cfg.Levels)
	}
	if a.grid.ReplanBurst <= 0 {
		t.Fatalf("settings edit did not seed a replan burst: %d", a.grid.ReplanBurst)
	}
	if kicks == 0 {
		t.Fatal("settings edit did not kick an immediate replan poll")
	}
	if a.grid.ReplanBurst > 16 {
		t.Fatalf("replan burst unbounded: %d", a.grid.ReplanBurst)
	}
	if !strings.Contains(a.grid.Status, lang.T("重新规划")) {
		t.Fatalf("status = %q, want replan status", a.grid.Status)
	}
}

// The burst size must cover a normal ladder but stay bounded well below rate
// limits, including the optional micro rungs and standing base.
func TestGridReplanBurstSize(t *testing.T) {
	base := gridSettings{Levels: 3}
	if got := gridReplanBurstSize(base); got != 6 {
		t.Fatalf("burst for 3 levels = %d, want 6", got)
	}
	micro := gridSettings{Levels: 3, CenterMicro: true, BaseQty: "0.01"}
	if got := gridReplanBurstSize(micro); got != 11 {
		t.Fatalf("burst for 3 levels + micro + base = %d, want 11", got)
	}
	huge := gridSettings{Levels: 50, CenterMicro: true}
	if got := gridReplanBurstSize(huge); got > 16 {
		t.Fatalf("burst must be capped at 16, got %d", got)
	}
}

// Stopping must clear a pending burst so a later restart cannot inherit it.
func TestGridStopClearsReplanBurst(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	a.grid.On = true
	a.grid.ReplanBurst = 8
	a.gridStop(lang.T("手动停止"))
	if a.grid.ReplanBurst != 0 {
		t.Fatalf("stop left a replan burst: %d", a.grid.ReplanBurst)
	}
}
