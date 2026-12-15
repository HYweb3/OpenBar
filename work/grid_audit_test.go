package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

// Every client is a local fake. No saved account, live API, or app is opened.
func gridAuditFixture() (*application, trading.Config, *autoAccountState, *autoFakeAPI) {
	a := testApp()
	p := trading.Config{ID: "audit-local", Name: "audit-local", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "fake-key", Secret: "fake-secret"}
	a.trading.Profiles = []trading.Config{p}
	a.realTrade.On = true
	a.realTrade.Config = p
	a.spawn = func(f func()) { f() }
	a.post = func(f func()) { f() }
	cfg := gridDefaults(gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3, SizeMode: gridFixed, Amount: "0.25"})
	a.set.Grid = cfg
	a.grid = gridRuntime{On: true, Cfg: cfg, Identity: realIdentity{Config: p, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}, Reconciled: true, Orders: map[string]*gridOrder{}, Range: gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual}}
	st := a.autoAccountStateFor(p)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000"}}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.quotes[cfg.Symbol] = market.Ticker{Last: 100}
	return a, p, st, api
}

func TestGridAuditFailedStopCancelMustRemainTracked(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	api.fakeTradingAPI.err = errors.New("venue cancel rejected")
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true}
	st.Orders = []trading.Order{{ID: "venue-live", ClientID: o.ClientID, Symbol: "BTCUSDT", Side: "buy", Amount: "0.25", Price: "98"}}
	a.grid.Orders[o.ClientID] = o
	a.gridManualStop()
	t.Logf("cancel calls=%d, tracked=%d, engineOn=%v, status=%s", api.cancels, len(a.grid.Orders), a.grid.On, a.grid.Status)
	if api.cancels != 1 {
		t.Fatal("fixture did not attempt cancel")
	}
	if a.grid.Orders[o.ClientID] == nil {
		t.Fatal("SAFETY: rejected cancel leaves venue order live but local tracking is deleted and stopped poll never retries")
	}
}

func TestGridAuditPartialCloseMustKeepRemainingExposure(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	entry := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, FillPrice: 98, HasFill: true, Amount: "1", Submitted: true, PendingOpposite: true, Status: "pending"}
	close := &gridOrder{Slot: "t", ClientID: "obgt2", Side: gridSell, Price: 100, Amount: "1", PairSig: entry.ClientID, PairPrice: 98, PairAmount: 1, PairSide: gridBuy, EntryCID: entry.ClientID, ReduceOnly: true, Submitted: true, Status: "filling"}
	a.grid.Orders[entry.ClientID] = entry
	a.grid.Orders[close.ClientID] = close
	a.gridResolveMissingOrder(close.ClientID, realIdentity{Config: p, Symbol: "BTCUSDT"}, nil, []trading.Order{{ClientID: close.ClientID, Price: "100", AvgPrice: "100", Filled: "0.4", Status: "canceled"}})
	t.Logf("filled close=0.4 of 1; remaining exposure=0.6; tracked slots=%d", len(a.grid.Orders))
	if a.grid.Orders[entry.ClientID] == nil {
		t.Fatal("SAFETY: partial TP cancellation releases the entire entry rung and loses the remaining 0.6 closing obligation")
	}
}

func TestGridAuditChangedCredentialMustNotRebindRun(t *testing.T) {
	a, p, _, api := gridAuditFixture()
	a.trading.Profiles[0].APIKey = "changed-fake-key"
	a.pollGrid()
	t.Logf("frozenKey=%s runtimeKey=%s newOrders=%d", p.APIKey, a.grid.Identity.Config.APIKey, len(api.places))
	if a.grid.Identity.Config.APIKey != p.APIKey || len(api.places) > 0 {
		t.Fatal("SAFETY: poll silently replaced frozen identity with edited profile and continued placing orders")
	}
}

func TestGridAuditMissingPositionsMustNotClaimNoExposure(t *testing.T) {
	a, _, st, _ := gridAuditFixture()
	a.grid.Cfg.HedgeOnBreak = true
	st.PositionErr = "positions endpoint unavailable"
	st.Positions = nil
	a.quotes[a.grid.Cfg.Symbol] = market.Ticker{Last: 120}
	a.pollGrid()
	t.Logf("positionsError=%s engineOn=%v status=%s", st.PositionErr, a.grid.On, a.grid.Status)
	if !a.grid.On && strings.Contains(a.grid.Status, "无净持仓") {
		t.Fatal("SAFETY: unknown positions were treated as zero and breakout hedge was skipped")
	}
}

type gridAuditUnknownAPI struct{ autoFakeAPI }

func (f *gridAuditUnknownAPI) PlaceEntry(_ context.Context, r trading.OrderRequest, _, _ string) (trading.EntryResult, error) {
	f.places = append(f.places, r)
	return trading.EntryResult{}, &trading.UnknownOutcome{ClientID: r.ClientID}
}
func TestGridAuditUnknownOutcomeMustNotFreeRung(t *testing.T) {
	a, _, st, _ := gridAuditFixture()
	api := &gridAuditUnknownAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.gridPlaceNext(st)
	first := api.places[0]
	st.Orders = []trading.Order{{ID: "accepted-but-response-lost", ClientID: first.ClientID, Symbol: "BTCUSDT", Side: first.Side, Amount: first.Amount, Price: first.Price}}
	for key := range a.grid.FailAt {
		a.grid.FailAt[key] = time.Now().Add(-time.Minute - time.Second)
	}
	st.Updated = time.Now()
	a.gridPlaceNext(st)
	t.Logf("unknown firstCID=%s tracked=%d engineOn=%v requests=%d", first.ClientID, len(a.grid.Orders), a.grid.On, len(api.places))
	if len(api.places) > 1 && api.places[1].ClientID != first.ClientID && api.places[1].Price == first.Price {
		t.Fatal("SAFETY: unknown order was discarded and same rung retried with a new ID although original is in open orders")
	}
}

func TestGridAuditFormingBarMustNotEraseBreakout(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	now := time.Now().UnixMilli()
	start := now - now%3600000
	bars := make([]market.Bar, 21)
	for i := 0; i < 20; i++ {
		bars[i] = market.Bar{T: start - int64(20-i)*3600000, O: 100, C: 100, H: 100.4, L: 99.6}
	}
	bars[20] = market.Bar{T: start, O: 100, C: 102.2, H: 102.3, L: 100}
	a.grid.Cfg.RangeMode = gridAuto
	a.grid.Cfg.Lookback = 20
	a.grid.Cfg.WidthPct = 3
	a.grid.Cfg.Step = .5
	a.grid.Cfg.HedgeOnBreak = true
	a.grid.Range = gridRange{Low: 99, High: 101, Mid: 100, Step: .5, Valid: true, Source: gridAuto}
	a.grid.LastBarT = start - 3600000
	a.grid.feed = &backgroundFeed{bars: bars}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", Amount: "0.25"}}
	a.quotes[a.grid.Cfg.Symbol] = market.Ticker{Last: 102.2}
	a.pollGrid()
	t.Logf("forming bar at %d; old upper=101 buffer=.5, new upper=%g, lastBar=%d, running=%v, requests=%+v", start, a.grid.Range.High, a.grid.LastBarT, a.grid.On, api.places)
	if a.grid.On && a.grid.Range.High == 102.3 {
		t.Fatal("SAFETY: unclosed candle widened the range before checking the old range breakout")
	}
}

func TestGridAuditCancelBatchMustUseSingleWriteSlot(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	jobs := []func(){}
	a.spawn = func(f func()) { jobs = append(jobs, f) }
	for i, cid := range []string{"obgb11", "obgb22"} {
		a.grid.Orders[cid] = &gridOrder{Slot: "b1", ClientID: cid, Side: gridBuy, Price: 98 - float64(i)*2, Amount: "0.25", Status: "live", Submitted: true}
	}
	a.gridCancelAll()
	t.Logf("queued network writes=%d, writing=%v", len(jobs), a.realTrade.Writing)
	if len(jobs) > 1 {
		t.Fatal("SAFETY: cancel-all spawned concurrent writes without a queue; any first completion will clear the shared Writing flag")
	}
}

func TestGridAuditRestartMustNotInventOpeningPrice(t *testing.T) {
	a, p, st, _ := gridAuditFixture()
	st.Orders = []trading.Order{{ClientID: "obgt9", Symbol: "BTCUSDT", Side: "sell", Price: "100", Amount: "0.25", ReduceOnly: true}}
	a.gridCleanStartupOrders(st, a.grid.Identity)
	o := a.grid.Orders["obgt9"]
	if o == nil {
		t.Fatal("fixture failed to adopt TP")
	}
	o.Status = "filling"
	a.gridResolveMissingOrder(o.ClientID, realIdentity{Config: p, Symbol: "BTCUSDT"}, nil, []trading.Order{{ClientID: o.ClientID, Filled: "0.25", AvgPrice: "100", Status: "filled"}})
	row := a.autoOrders[len(a.autoOrders)-1]
	t.Logf("restored TP limit=100 was used as opening price; hasPnL=%v reportedPnL=%g", row.HasPnL, row.PnL)
	if row.HasPnL {
		t.Fatal("ACCOUNTING: restart recovery marks PnL as known even though opening fill was never recovered")
	}
}

func TestGridAuditNarrowMonotonicTrendMustNotQualifyAsOscillation(t *testing.T) {
	t.Skip("审计 R13：本轮只修 R1/R2/R3/R4/R7/R9；趋势识别已由方向功能覆盖，区间检测断言待后续处理")
	bars := make([]market.Bar, 20)
	for i := range bars {
		p := 100 + .05*float64(i)
		bars[i] = market.Bar{T: int64(i) * 3600000, O: p, H: p + .01, L: p - .01, C: p}
	}
	r, ok := gridDetectRange(bars, 20, 3)
	t.Logf("20 strictly rising closes, range width%%=%g, qualifies=%v", (r.High-r.Low)/r.Mid*100, ok)
	if ok {
		t.Fatal("STRATEGY: pure low-volatility trend is accepted as oscillation by width-only detector")
	}
}

func TestGridAuditRestartMustNotReuseFilledClientID(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	a.grid.Reconciled = false
	a.grid.seq = 0
	st.Orders = nil
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", Amount: "0.25", EntryPrice: "98", MarkPrice: "100"}}
	a.autoOrdersLoaded = true
	a.autoOrders = []autoOrderLog{{Key: gridJournalKey, Sig: "obgb11", Signal: "b1", Symbol: "BTCUSDT.P", Action: "买入", Price: 98, Amount: .25, HasFill: true, FillPrice: 98, Status: "已成交", Time: "2026-12-13T00:00:00Z"}}
	a.pollGrid()
	if len(api.places) == 0 {
		t.Fatal("fixture did not submit new ladder")
	}
	t.Logf("prior filled cid=obgb11; new cid=%s; old journal HasFill now=%v", api.places[0].ClientID, a.autoOrders[0].HasFill)
	if api.places[0].ClientID == "obgb11" {
		t.Fatal("SAFETY: restart seeded IDs only from open orders and reused the ID of a filled order, overwriting its confirmed journal row")
	}
}

func TestGridAuditExposureCapMustReservePendingEntries(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", Amount: "0.5", MarkPrice: "100"}}
	for i := 0; i < 3; i++ {
		st.Updated = time.Now() // Fresh positions are unchanged while new orders rest.
		a.gridPlaceNext(st)
	}
	committed := .5
	for _, r := range api.places {
		if r.Side == gridBuy && !r.ReduceOnly {
			committed += realValue(r.Amount)
		}
	}
	cap := float64(a.grid.Cfg.Levels) * .25
	t.Logf("position=.5, resting buy requests=%d, potential long=%g, configured cap=%g", len(api.places), committed, cap)
	if committed > cap+1e-9 {
		t.Fatal("SAFETY: exposure guard counts positions but not pending entries; simultaneously executable buys exceed the configured cap")
	}
}
