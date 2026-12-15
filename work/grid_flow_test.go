package main

import (
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

// The last feed bar is still forming. It must never take part in range or
// breakout detection: a single wick could otherwise widen the band and hide
// that price already left the old one.
func TestGridFlowClosedBarsDropForming(t *testing.T) {
	if gridClosedBars(nil) != nil || gridClosedBars(make([]market.Bar, 1)) != nil {
		t.Fatal("fewer than two bars must not yield closed bars")
	}
	bars := []market.Bar{{T: 1}, {T: 2}, {T: 3}}
	closed := gridClosedBars(bars)
	if len(closed) != 2 || closed[1].T != 2 {
		t.Fatalf("closed bars = %+v, want the first two", closed)
	}
}

// Restarting a stopped task must keep its live protection leg, pending cancel
// and sequence number instead of wiping them from the ladder map.
func TestGridFlowStartPreservesTrackedOrders(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	a.grid.On = false
	a.grid.Reconciled = true
	a.grid.seq = 7
	a.grid.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual}
	tp := &gridOrder{Slot: "t", ClientID: "obgt9", JournalSig: "obgt9", Side: gridSell, Price: 102, Amount: "0.25", Status: "live", Submitted: true, ReduceOnly: true, Adopted: true}
	opening := &gridOrder{Slot: "x", PrevSlot: "b1", ClientID: "obgb9", JournalSig: "obgb9", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, CancelAt: time.Now()}
	a.grid.Orders = map[string]*gridOrder{tp.ClientID: tp, opening.ClientID: opening}
	cfg := gridDefaults(gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25"})
	a.set.Grid = cfg
	// gridStart launches a background feed; run spawned jobs concurrently so
	// the test does not block inside the feed pump.
	prevSpawn := a.spawn
	a.spawn = func(f func()) { go f() }
	err := a.gridStart()
	a.spawn = prevSpawn
	if err != "" {
		t.Fatalf("start refused same identity: %q", err)
	}
	if a.grid.feed != nil {
		a.grid.feed.stop()
	}
	if a.grid.Orders[tp.ClientID] == nil || a.grid.Orders[opening.ClientID] == nil {
		t.Fatalf("restart dropped tracked orders: %+v", a.grid.Orders)
	}
	if a.grid.seq < 7 || !a.grid.Range.Valid {
		t.Fatalf("restart lost seq/range: seq=%d range=%+v", a.grid.seq, a.grid.Range)
	}
}

// Leftover orders from another symbol/account must block a start on this
// task: retargeting would query the wrong open-order list and strand them.
func TestGridFlowStartRejectsDifferentIdentityWithLeftovers(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	a.grid.On = false
	a.grid.TaskID = "gOTHER"
	a.grid.TaskName = "other"
	a.grid.Identity = realIdentity{Config: p, Symbol: "SOLUSDT", Chart: "SOLUSDT.P"}
	a.grid.Orders = map[string]*gridOrder{
		"obggOTHERb11": {Slot: "x", ClientID: "obggOTHERb11", Side: gridBuy, Price: 50, Amount: "0.1", Status: "live", Submitted: true},
	}
	a.grid.Cleanup = true
	a.set.Grid = gridDefaults(gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25"})
	if err := a.gridStart(); err == "" {
		t.Fatal("start on another symbol was allowed with leftover orders")
	}
	if a.grid.On || len(a.grid.Orders) == 0 {
		t.Fatalf("refused start changed state: on=%v orders=%d", a.grid.On, len(a.grid.Orders))
	}
}

// Editing the range keeps reduce-only protection legs, pending-opposite
// placeholders and in-flight fill checks; only obsolete opening rungs are
// marked for cancel and kept tracked in slot "x".
func TestGridFlowPruneKeepsProtectionAndPlaceholder(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	tp := &gridOrder{Slot: "t", ClientID: "obgt1", Side: gridSell, Price: 120, Amount: "0.25", Status: "live", Submitted: true, ReduceOnly: true}
	pending := &gridOrder{Slot: "p", ClientID: "obgp1", Side: gridBuy, Price: 98, Amount: "0.25", Status: "pending", Submitted: true, PendingOpposite: true}
	old := &gridOrder{Slot: "b1", ClientID: "obgb1", Side: gridBuy, Price: 96, Amount: "0.25", Status: "live", Submitted: true}
	a.grid.Orders = map[string]*gridOrder{tp.ClientID: tp, pending.ClientID: pending, old.ClientID: old}
	cfg := gridDefaults(a.grid.Cfg)
	a.gridPruneLadder(gridRange{Low: 70, High: 90, Mid: 80, Step: 2, Valid: true, Source: gridManual}, cfg, a.grid.Identity)
	if a.grid.Orders[tp.ClientID] != tp || tp.Slot != "t" {
		t.Fatalf("prune touched reduce-only protection: %+v", a.grid.Orders[tp.ClientID])
	}
	if a.grid.Orders[pending.ClientID] != pending {
		t.Fatal("prune dropped pending-opposite placeholder")
	}
	if got := a.grid.Orders[old.ClientID]; got != nil && got.Slot != "x" {
		t.Fatalf("obsolete opening not marked for cancel: %+v", got)
	}
	cancelled := false
	for _, row := range a.autoOrders {
		if row.Sig == old.ClientID && (strings.Contains(row.Status, "撤销") || strings.Contains(row.Status, "已撤销")) {
			cancelled = true
		}
	}
	if !cancelled {
		t.Fatalf("obsolete opening neither tracked in x nor journalled as cancelled: %+v", a.autoOrders)
	}
}

// A partially filled order that is still live on the venue must not be
// treated as a complete fill; its remainder can still fill later.
func TestGridFlowLivePartialFillNotConfirmed(t *testing.T) {
	a, _, st, _ := gridAuditFixture()
	o := &gridOrder{Slot: "b1", ClientID: "obgb44", Side: gridBuy, Price: 98, Amount: "1", Status: "live", Submitted: true, PlacedAt: time.Now()}
	a.grid.Orders = map[string]*gridOrder{o.ClientID: o}
	st.Orders = []trading.Order{{ClientID: o.ClientID, Amount: "1", Filled: "0.4", Status: "live"}}
	a.gridReconcileFills(st)
	if o.HasFill || o.PendingOpposite || o.Status == "filling" {
		t.Fatalf("live partial fill was confirmed early: %+v", o)
	}
	if o.SnapFilled != 0.4 {
		t.Fatalf("partial fill snapshot not remembered: %v", o.SnapFilled)
	}
}

// Without a trustworthy position snapshot the net exposure cap is unknown, so
// new opening orders must be refused instead of over-committing.
func TestGridFlowPositionErrBlocksOpening(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	st.PositionErr = "positions endpoint unavailable"
	o := &gridOrder{Slot: "b1", Side: gridBuy, Price: 98, Amount: "0.25"}
	if a.gridDispatch(o, st) {
		t.Fatal("opening dispatched while positions were unknown")
	}
	if len(api.places) != 0 {
		t.Fatalf("venue received an order: %+v", api.places)
	}
	if !strings.Contains(a.grid.Error, "持仓刷新失败") {
		t.Fatalf("missing refusal reason: %q", a.grid.Error)
	}
}

// Editing the symbol while running stops the task instead of retargeting the
// frozen identity while old-symbol orders may still be live.
func TestGridFlowSymbolEditStopsRunningTask(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	a.grid.Cfg = gridDefaults(a.set.Grid)
	a.grid.On = true
	o := &gridOrder{Slot: "b1", ClientID: "obgb77", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now()}
	a.grid.Orders = map[string]*gridOrder{o.ClientID: o}
	a.set.Grid = gridDefaults(gridSettings{Symbol: "SOLUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25"})
	a.gridApplyRunningSettings()
	if a.grid.On {
		t.Fatal("running task kept running after symbol change")
	}
	if a.grid.Identity.Symbol != "BTCUSDT" {
		t.Fatalf("identity retargeted while cleaning up: %s", a.grid.Identity.Symbol)
	}
	if o.Slot != "x" {
		t.Fatalf("old opening order not marked for cancel: %+v", o)
	}
	if !strings.Contains(a.grid.Status, "品种已变更") {
		t.Fatalf("status = %q", a.grid.Status)
	}
}

// A task stopped/restarted with old obg* orders on the venue reconciles them
// once even while the engine is off, adopting orphan protection legs and
// queueing the opening leftovers for cancel.
func TestGridFlowStoppedTaskReconcilesLeftovers(t *testing.T) {
	a, p, st, _ := gridAuditFixture()
	a.grid = gridRuntime{
		TaskID: "gSTOP", TaskName: "stopped",
		Cfg:    gridDefaults(gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25"}),
		On:     false,
		Orders: map[string]*gridOrder{},
	}
	a.set.GridTasks = []gridTaskConfig{{ID: "gSTOP", Name: "stopped"}}
	a.gridTaskConfigs = map[string]gridSettings{"gSTOP": a.grid.Cfg}
	a.gridTaskOrder = []string{"gSTOP"}
	a.gridTasks = map[string]*gridRuntime{"gSTOP": &a.grid}
	a.activeGridTask = "gSTOP"
	a.gridBound = &a.grid
	st.Orders = []trading.Order{
		{ClientID: "obggSTOPb11", Symbol: "BTCUSDT", Side: "buy", Price: "98", Amount: "0.25"},
		{ClientID: "obggSTOPt11", Symbol: "BTCUSDT", Side: "sell", Price: "104", Amount: "0.25", ReduceOnly: true},
	}
	st.Updated = time.Now()
	if !a.gridReconcileStoppedTask() {
		t.Fatalf("stopped task was not reconciled: %s", a.grid.Error)
	}
	if !a.grid.Reconciled || !a.grid.Cleanup {
		t.Fatalf("cleanup state not set: reconciled=%v cleanup=%v", a.grid.Reconciled, a.grid.Cleanup)
	}
	left := a.grid.Orders["obggSTOPb11"]
	if left != nil && left.Slot != "x" {
		t.Fatalf("opening leftover not queued for cancel: %+v", left)
	}
	queued := false
	for _, row := range a.autoOrders {
		if row.Sig == "obggSTOPb11" && strings.Contains(row.Status, "撤销") {
			queued = true
		}
	}
	if left == nil && !queued {
		t.Fatal("opening leftover vanished without a cancel/audit row")
	}
	tp := a.grid.Orders["obggSTOPt11"]
	if tp == nil || !tp.Adopted || !tp.ReduceOnly || tp.Slot != "t" {
		t.Fatalf("orphan TP not adopted: %+v", tp)
	}
	if a.grid.On {
		t.Fatal("reconciliation started the stopped task")
	}
}

func TestRealChartSymbolHyperliquidHIP3(t *testing.T) {
	hl := trading.Config{Exchange: trading.Hyperliquid, Market: trading.Perpetual}
	for chart, want := range map[string]string{
		"HYPERLIQUID:xyz:GOLDUSDC.P": "xyz:GOLDUSDC",
		"HYPERLIQUID:xyz:GOLDUSDT.P": "xyz:GOLDUSDC",
		"HYPERLIQUID:kPEPEUSDC.P":    "kPEPEUSDC",
		"HYPERLIQUID:BTCUSDC.P":      "BTCUSDC",
		"HYPERLIQUID:BTCUSDT.P":      "BTCUSDC",
	} {
		got, err := realChartSymbol(hl, chart)
		if err != nil || got != want {
			t.Fatalf("realChartSymbol(%q) = %q, %v; want %q", chart, got, err, want)
		}
	}
	bin := trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	if _, err := realChartSymbol(bin, "HYPERLIQUID:xyz:GOLDUSDC.P"); err == nil {
		t.Fatal("non-Hyperliquid account accepted a HIP-3 dex prefix")
	}
}

func TestGridIdentityAcceptsHIP3Perp(t *testing.T) {
	a := testApp()
	p := trading.Config{ID: "hl-hip3", Name: "hl-hip3", Default: true, Exchange: trading.Hyperliquid, Market: trading.Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: "012345678901234567890123456789012345678901234567890123456789abcd"}
	a.trading.Profiles = []trading.Config{p}
	cfg := gridSettings{Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P", Interval: "5m", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3, SizeMode: gridFixed, Amount: "0.25"}
	id, err := a.gridIdentity(cfg)
	if err != nil {
		t.Fatalf("HIP-3 grid identity failed: %v", err)
	}
	if id.Symbol != "xyz:GOLDUSDC" || id.Chart != cfg.Symbol {
		t.Fatalf("identity = %+v", id)
	}
}
