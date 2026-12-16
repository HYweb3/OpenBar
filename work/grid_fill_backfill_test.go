package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/trading"
)

// Known Hyperliquid local-client-id -> wire-cloid pairs, taken from the
// production audit of the GOLD grid. A local id that starts with "obg" but is
// not "0x..." is hashed to a cloid by the venue; using real pairs makes these
// tests exercise the exact matching path that failed in production.
var backfillCloidPairs = map[string]string{
	"obggdnlbzvfgr5fsXb3682X267046": "0xab6bb113a44299a20059756a1f21a8f6",
	"obggdnlbzvfgr5fsXb3676X267054": "0x64fa12714819cce9ae3f7e2c03c36f0a",
	"obggdnlbzvfgr5fsb3682267037":   "0x6cc85dcce2298b2bf237a55a3ce4be0c",
	"obggdnlbzvfgr5fsXb3679X267060": "0xb8c3037bed869b1ad88fca736960c049",
	"obggdnlbzvfgr5fsXb3682X267059": "0x6d1679de26989e884f01fd8dd3313e90",
}

func backfillFixture(t *testing.T, taskID string) (*application, trading.Config, *fakeTradingAPI) {
	t.Helper()
	a := testApp()
	prof := trading.Config{
		ID: "hl-grid", Name: "hl-grid", Exchange: trading.Hyperliquid, Market: trading.Perpetual,
		APIKey: "0x65e011c068b33223714b3946e66766694c990e79", Secret: strings.Repeat("1", 64),
	}
	a.trading.Profiles = []trading.Config{prof}
	a.grid = gridRuntime{
		TaskID: taskID, TaskName: "GOLD", On: true,
		Cfg:      gridDefaults(gridSettings{Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P", AccountID: prof.ID}),
		Identity: realIdentity{Config: prof, Symbol: "xyz:GOLDUSDC", Chart: "HYPERLIQUID:xyz:GOLDUSDC.P"},
		Orders:   map[string]*gridOrder{}, // restarted: no in-memory order for the filled entry
	}
	f := &fakeTradingAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.realTrade.On = true
	return a, prof, f
}

// TestGridBackfillConfirmsSubmittedFillAfterRestart reproduces the restart
// case: the venue has a real fill, but the in-memory ladder no longer tracks
// the order (gridCleanStartupOrders only rebuilds live orders), so the journal
// row stays "挂单已提交" with no HasFill. The backfill must confirm it from the
// venue history so both the task record's filled filter and the running-status
// fill table show the trade.
func TestGridBackfillConfirmsSubmittedFillAfterRestart(t *testing.T) {
	for sig, wire := range backfillCloidPairs {
		if !trading.SameClientID(sig, wire) {
			t.Fatalf("test vector does not match: %s -> %s", sig, wire)
		}
	}

	a, _, f := backfillFixture(t, "42")
	const sig = "obggdnlbzvfgr5fsXb3682X267046"
	key := "grid-42"
	a.autoOrders = []autoOrderLog{{
		Key: key, Sig: sig, Time: "2026-12-16T10:00:00Z", Action: "买入", Price: 3682, Amount: 0.01,
		Status: lang.F("挂单已提交，止盈由交易所托管 %s（%s），等待成交", "3685", sig+"-tp"),
	}}
	f.orders = []trading.Order{{
		ClientID: backfillCloidPairs[sig], Filled: "0.01", AvgPrice: "3682", Time: "2026-12-16T10:05:00Z", Status: "filled",
	}}

	a.gridBackfillJournalFills()

	if len(a.autoOrders) != 1 {
		t.Fatalf("backfill duplicated the journal row: %+v", a.autoOrders)
	}
	row := a.autoOrders[0]
	if !row.HasFill || !gridExchangeConfirmed(row) {
		t.Fatalf("submitted row was not confirmed as a fill: %+v", row)
	}
	if row.FillPrice != 3682 || row.FillTime != "2026-12-16T10:05:00Z" {
		t.Fatalf("fill price/time not taken from venue history: %+v", row)
	}
	if !strings.Contains(row.Status, lang.T("已成交")) || !strings.Contains(row.Status, "3685") {
		t.Fatalf("status lost the fill verb or hosted-TP price: %q", row.Status)
	}
	// No live order was placed or cancelled: this is audit-only.
	if f.places != 0 || f.cancels != 0 || f.closes != 0 {
		t.Fatalf("backfill touched live orders: places=%d cancels=%d closes=%d", f.places, f.cancels, f.closes)
	}
	if !f.orderHistory || f.orderSymbol != "xyz:GOLDUSDC" {
		t.Fatalf("wrong history query: symbol=%q history=%v", f.orderSymbol, f.orderHistory)
	}
}

// TestGridBackfillIdempotentAndScoped verifies repeat runs are safe and that
// one task's backfill never writes another task's journal rows.
func TestGridBackfillIdempotentAndScoped(t *testing.T) {
	a, prof, f := backfillFixture(t, "42")
	key, other := "grid-42", "grid-43"
	sigA, sigB := "obggdnlbzvfgr5fsXb3682X267046", "obggdnlbzvfgr5fsXb3676X267054"
	otherSig, zeroSig := "obggdnlbzvfgr5fsXb3679X267060", "obggdnlbzvfgr5fsXb3682X267059"
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: sigA, Time: "1", Action: "买入", Price: 3682, Amount: 1, Status: lang.T("挂单已提交，等待成交")},
		{Key: key, Sig: sigB, Time: "2", Action: "买入", Price: 3676, Amount: 1, Status: lang.T("下单结果未知，按原编号核对中")},
		{Key: other, Sig: otherSig, Time: "3", Action: "买入", Price: 3679, Amount: 1, Status: lang.T("挂单已提交，等待成交")},
		// A row with no filled quantity must never be treated as a fill.
		{Key: key, Sig: zeroSig, Time: "4", Action: "买入", Price: 3682, Amount: 1, Status: lang.T("挂单已提交，等待成交")},
	}
	f.orders = []trading.Order{
		{ClientID: backfillCloidPairs[sigA], Filled: "1", AvgPrice: "3682", Time: "5", Status: "filled"},
		{ClientID: backfillCloidPairs[sigB], Filled: "1", AvgPrice: "3676", Time: "6", Status: "filled"},
		{ClientID: backfillCloidPairs[otherSig], Filled: "1", AvgPrice: "3679", Time: "7", Status: "filled"},
		// A zero-quantity "filled" row must stay unconfirmed.
		{ClientID: backfillCloidPairs[zeroSig], Filled: "0", AvgPrice: "3682", Time: "8", Status: "filled"},
	}

	a.gridBackfillJournalFills()
	// Force a second apply to prove idempotency even if the throttle changes.
	a.gridApplyJournalFillBackfill(key, prof.Exchange, []string{sigA, sigB, zeroSig}, f.orders)

	if len(a.autoOrders) != 4 {
		t.Fatalf("journal row count changed: %d", len(a.autoOrders))
	}
	bySig := map[string]autoOrderLog{}
	for _, o := range a.autoOrders {
		bySig[o.Sig] = o
	}
	if !bySig[sigA].HasFill || !bySig[sigB].HasFill {
		t.Fatalf("eligible rows not confirmed: A=%+v B=%+v", bySig[sigA], bySig[sigB])
	}
	if bySig[otherSig].HasFill {
		t.Fatal("backfill wrote another task's journal row")
	}
	if bySig[zeroSig].HasFill {
		t.Fatal("zero-quantity fill was wrongly confirmed")
	}
}

func prevLangTag(english bool) string {
	if english {
		return "en"
	}
	return "zh"
}

// TestGridBackfillStatusBothLanguages checks the status rewrite keeps the
// hosted take-profit price in both Chinese and English.
func TestGridBackfillStatusBothLanguages(t *testing.T) {
	prev := lang.English()
	defer lang.Set(prevLangTag(prev))

	for _, english := range []bool{false, true} {
		if english {
			lang.Set("en")
		} else {
			lang.Set("zh")
		}
		prior := lang.F("挂单已提交，止盈由交易所托管 %s（%s），等待成交", "3685", "obg-tp")
		got := gridBackfillFillStatus(prior)
		want := lang.F("已成交，止盈由交易所托管 %s", "3685")
		if got != want {
			t.Fatalf("english=%v status rewrite = %q, want %q", english, got, want)
		}
		if !strings.Contains(got, "3685") || !strings.Contains(got, lang.T("已成交")) {
			t.Fatalf("status lost fill verb or TP price: %q", got)
		}
	}
}

// The timestamp on a backfilled row is the venue's fill time, not the local
// submit time, so the detail table shows when the trade really happened.
func TestGridBackfillUsesVenueFillTime(t *testing.T) {
	a, _, f := backfillFixture(t, "7")
	a.autoOrders = []autoOrderLog{{
		Key: "grid-7", Sig: "obggdnlbzvfgr5fsb3682267037", Time: "2026-12-16T09:00:00Z",
		Action: "买入", Price: 3682, Amount: 1, Status: lang.T("挂单已提交，等待成交"),
	}}
	filledAt := time.Now().UTC().Format(time.RFC3339)
	f.orders = []trading.Order{{ClientID: backfillCloidPairs["obggdnlbzvfgr5fsb3682267037"], Filled: "1", AvgPrice: "3682", Time: filledAt}}

	a.gridBackfillJournalFills()
	if a.autoOrders[0].FillTime != filledAt {
		t.Fatalf("fill time = %q, want venue time %q", a.autoOrders[0].FillTime, filledAt)
	}
}

// TestGridBackfillAtStartupWithToolbarClosed reproduces the state the user
// sees after reopening OpenBar: the live-trading toolbar is off (its state is
// not persisted), no grid is armed, but the saved "网格任务 2" (legacy id
// gdnlbzvfgr5fs) still has a submitted journal row whose order filled in the
// previous session. The startup sweep must confirm it from the venue so
// "显示已成交" and the running-status fill table are no longer empty. It must
// not open the toolbar or arm any grid task.
func TestGridBackfillAtStartupWithToolbarClosed(t *testing.T) {
	a, prof, f := backfillFixture(t, "gdnlbzvfgr5fs")
	a.realTrade.On = false
	a.grid = gridRuntime{}
	a.gridTasks, a.gridTaskConfigs, a.gridTaskOrder = nil, nil, nil
	a.activeGridTask, a.gridBound = "", nil

	cfg := gridSettings{AccountID: prof.ID, Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P"}
	a.set.GridTasks = []gridTaskConfig{
		{ID: gridMainTaskID, Name: "main", Config: gridSettings{}},
		{ID: "gdnlbzvfgr5fs", Name: "网格任务 2", Config: cfg},
	}

	const sig = "obggdnlbzvfgr5fsXb3682X267046"
	a.autoOrders = []autoOrderLog{{
		Key: "grid-gdnlbzvfgr5fs", Sig: sig, Time: "2026-12-16T10:00:00Z", Action: "买入",
		Price: 3682, Amount: 0.01, Status: lang.T("挂单已提交，等待成交"),
	}}
	f.orders = []trading.Order{{
		ClientID: backfillCloidPairs[sig], Filled: "0.01", AvgPrice: "3682",
		Time: "2026-12-16T10:05:00Z", Status: "filled",
	}}

	a.autoStartRuns()

	if len(a.autoOrders) != 1 || !a.autoOrders[0].HasFill || !gridExchangeConfirmed(a.autoOrders[0]) {
		t.Fatalf("startup sweep did not confirm task 2 fill: %+v", a.autoOrders)
	}
	if !f.orderHistory || f.orderSymbol != "xyz:GOLDUSDC" {
		t.Fatalf("wrong startup history query: symbol=%q history=%v", f.orderSymbol, f.orderHistory)
	}
	if a.realTrade.On || a.grid.On {
		t.Fatalf("audit-only sweep changed live state: toolbar=%v grid=%v", a.realTrade.On, a.grid.On)
	}
	for id, rt := range a.gridTasks {
		if rt != nil && rt.On {
			t.Fatalf("startup sweep armed grid task %q", id)
		}
	}
	if f.places != 0 || f.cancels != 0 || f.closes != 0 {
		t.Fatalf("startup sweep touched live orders: places=%d cancels=%d closes=%d", f.places, f.cancels, f.closes)
	}
}
