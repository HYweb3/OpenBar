package main

import (
	"context"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/pine"
	"candle/trading"
)

// order logs are written newest-first and survive a reload from disk.
func TestAutoOrderLogPersistence(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.file = filepath.Join(dir, "settings.json")

	a.appendAutoOrder(autoOrderLog{Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT.P", Interval: "1h", Amount: 0.002, Price: 100})
	a.appendAutoOrder(autoOrderLog{Strategy: "MA", Signal: "Long", Action: "平仓", Symbol: "BTCUSDT.P", Interval: "1h", Amount: 0.002, Price: 110})

	if len(a.autoOrders) != 2 {
		t.Fatalf("orders = %d, want 2", len(a.autoOrders))
	}
	if !strings.Contains(a.autoOrders[0].Time, "T") {
		t.Fatalf("order time not RFC3339: %q", a.autoOrders[0].Time)
	}
	b, err := filepath.Glob(filepath.Join(dir, "trading", "auto-orders.json"))
	if err != nil || len(b) != 1 {
		t.Fatalf("order log not written: %v %v", b, err)
	}

	// A fresh app reading the same file must see both, newest first.
	b2 := testApp()
	b2.file = a.file
	b2.loadAutoOrders()
	if len(b2.autoOrders) != 2 {
		t.Fatalf("reloaded orders = %d, want 2", len(b2.autoOrders))
	}
	if b2.autoOrders[0].Action != b2.autoOrders[1].Action && b2.autoOrders[0].Time < b2.autoOrders[1].Time {
		t.Fatalf("reloaded orders not newest first: %v", b2.autoOrders)
	}
}

// sortAutoOrders puts a mixed-up list in descending time order stably.
func TestAutoOrderSortNewestFirst(t *testing.T) {
	a := testApp()
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Signal: "old"},
		{Time: "2026-03-01T00:00:00Z", Signal: "new"},
		{Time: "2026-02-01T00:00:00Z", Signal: "mid"},
	}
	a.sortAutoOrders()
	if a.autoOrders[0].Signal != "new" || a.autoOrders[2].Signal != "old" {
		t.Fatalf("sort = %v", a.autoOrders)
	}
}

// armRun / stopRun drive an extra run independently of the primary one.
func TestAutoExtraRunStartStop(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.newAutoRun(999, "RSI 策略")
	a.registerRun(run)
	stored := a.findAutoRun(run.Key)
	if stored == nil {
		t.Fatalf("run not registered: %v", a.autoRuns)
	}
	a.startRun(stored)
	if !stored.On {
		t.Fatalf("extra run did not arm: %s", stored.Error)
	}
	runs := a.runningAutoRuns()
	if len(runs) != 2 {
		t.Fatalf("running runs = %d, want 2 (primary + extra)", len(runs))
	}
	a.stopRun(stored)
	if a.findAutoRun(run.Key).On {
		t.Fatal("extra run still on after stop")
	}
}

// runSignals recomputes a run's own chart strategy, so parked runs keep
// producing signals even though they are not the active vm result.
func TestRunSignalsRecomputesFromChart(t *testing.T) {
	a, _ := armedAuto(t)
	run := a.newAutoRun(a.set.AutoTrade.IndID, "MA")
	if got := a.runSignals(run); got == nil {
		t.Fatal("runSignals returned nil for a chart with a strategy")
	}
	// A run on a market with no cell has no bars and no signals.
	missing := &autoTradeRuntime{IndID: 1, Symbol: "NOPE", Interval: "1h"}
	if got := a.runSignals(missing); got != nil {
		t.Fatalf("runSignals for absent market = %v, want nil", got)
	}
}

// Starting a different strategy parks the previous primary as an extra run,
// so both remain armed.
func TestArmNewStrategyKeepsOldRunning(t *testing.T) {
	a, _ := armedAuto(t)
	first := a.autoState()
	first.IndID = a.set.AutoTrade.IndID
	first.Key = autoRunKey(first.IndID, a.symbol, a.interval)
	first.Strategy = "MA 策略"
	first.On = true
	oldID := first.IndID
	// Add a second strategy to the chart and select it.
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	secondID := a.indicators[len(a.indicators)-1].ID
	a.set.AutoTrade.IndID = secondID
	a.armAutoTrade()
	if !a.autoTrade.On || a.autoTrade.IndID != secondID {
		t.Fatalf("new primary not armed: %+v", a.autoTrade)
	}
	if len(a.autoRuns) != 1 || !a.autoRuns[0].On {
		t.Fatalf("old run not parked: %v", a.autoRuns)
	}
	if a.autoRuns[0].IndID != oldID {
		t.Fatalf("parked run lost its strategy: %+v", a.autoRuns[0])
	}
}

// The manager tab renders the run list and order records without a panic,
// and the new tab label is present.
func TestAutoDialogManagerTab(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 1
	a.autoOrders = []autoOrderLog{{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Action: "买入", Symbol: "BTCUSDT.P", Signal: "Long"}}
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"运行管理", "自动交易记录", "运行中的策略"} {
		if !tt.HasText(want) {
			t.Fatalf("manager tab missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("导出 CSV") {
		t.Fatal("manager tab must not show the order table")
	}
	shot(t, tt, "auto-manager-tab")
}

// multiAuto builds two charts (BTC 1h and ETH 4h), each with its own strategy,
// on one Binance perpetual account. Bars are cloned so each cell owns its own
// series and can produce its own signals independently.
func multiAuto(t *testing.T) (*application, *autoFakeAPI) {
	t.Helper()
	a := testApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 3_600_000), true, live
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	btcID := a.indicators[0].ID
	a.cells[0].indicators = a.indicators

	eth := newCell(a.cells[0].saved(), a.set.Chart)
	eth.symbol, eth.interval = "ETHUSDT.P", "4h"
	eth.loading, eth.bars, eth.atStart, eth.stream = false, fakeBars(600, 4*3_600_000), true, live
	ethIndicator := indicator{ID: btcID + 1, Kind: "strat_ma_cross"}
	eth.indicators = []indicator{ethIndicator}
	a.cells = append(a.cells, eth)

	a.set.AutoTrade.IndID = btcID
	a.set.AutoTrade.SizeMode, a.set.AutoTrade.Amount = "fixed", "0.002"
	a.set.AutoTrade.AllowShort = true
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Default: true, Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key", Secret: "secret",
	}}
	id, err := a.realIdentity()
	if err != nil {
		t.Fatal(err)
	}
	a.realTrade.On = true
	a.bindRealIdentity(id)
	a.realTrade.Updated = time.Now()
	a.realTrade.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	f := &autoFakeAPI{}
	f.balances = a.realTrade.Balances
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.realTrade.schedule = func(context.Context, func()) {}
	return a, f
}

// One account can arm a strategy on each of several charts. Each run carries
// its own exchange-native symbol and identity, even while another chart is
// active, so their orders go to different markets on the same credentials.
func TestAutoMultiSymbolOneAccount(t *testing.T) {
	a, _ := multiAuto(t)
	btcRun := a.autoState()
	a.armAutoTrade()
	if !btcRun.On {
		t.Fatalf("BTC run did not arm: %s", btcRun.Error)
	}
	if btcRun.Native != "BTCUSDT" {
		t.Fatalf("BTC native = %q, want BTCUSDT", btcRun.Native)
	}

	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)
	ethRun := a.findAutoRun(ethCand.Key)
	if ethRun == nil || !ethRun.On {
		t.Fatalf("ETH run did not arm: %v %q", ethRun, ethRun.Error)
	}
	if ethRun.Native != "ETHUSDT" {
		t.Fatalf("ETH native = %q, want ETHUSDT", ethRun.Native)
	}
	if ethRun.Identity.Config != btcRun.Identity.Config {
		t.Fatal("runs did not share one account config")
	}
	if ethRun.Identity.Symbol == btcRun.Identity.Symbol {
		t.Fatal("runs share a symbol; each must keep its own market")
	}
	runs := a.runningAutoRuns()
	if len(runs) != 2 {
		t.Fatalf("running runs = %d, want 2", len(runs))
	}
}

// Signals on a background chart open that chart's market, not the active
// chart's, and each mirrored order is recorded with its strategy, symbol and
// interval. A later exit closes the same market.
func TestAutoMultiSymbolOrdersAndHistory(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)

	btcRun := a.autoState()
	ethRun := a.findAutoRun(ethCand.Key)
	// Drive each run with a signal on its own newest closed bar.
	btcBars := a.cells[0].live()
	btcRun.LastBarT = btcBars[len(btcBars)-2].T
	sig := pine.StrategySignal{Time: btcBars[len(btcBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(btcRun, sig)
	if len(f.places) != 1 || f.places[0].Symbol != "BTCUSDT" {
		t.Fatalf("BTC order = %+v (error %q)", f.places, btcRun.Error)
	}

	ethBars := a.cells[1].live()
	ethRun.LastBarT = ethBars[len(ethBars)-2].T
	sig2 := pine.StrategySignal{Time: ethBars[len(ethBars)-1].T, Kind: "entry", ID: "L2", Side: 1, Price: 200, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(ethRun, sig2)
	if len(f.places) != 2 || f.places[1].Symbol != "ETHUSDT" {
		t.Fatalf("ETH order = %+v (error %q)", f.places, ethRun.Error)
	}
	if len(a.autoOrders) != 2 {
		t.Fatalf("order log = %d, want 2", len(a.autoOrders))
	}
	bySymbol := map[string]autoOrderLog{}
	for _, o := range a.autoOrders {
		bySymbol[o.Symbol] = o
	}
	if o, ok := bySymbol["BTCUSDT"]; !ok || o.Interval != "1h" || o.Strategy == "" {
		t.Fatalf("BTC order log missing/wrong: %+v", o)
	}
	if o, ok := bySymbol["ETHUSDT"]; !ok || o.Interval != "4h" || o.Strategy == "" {
		t.Fatalf("ETH order log missing/wrong: %+v", o)
	}

	// An exit on the background market closes that market's position.
	pos := trading.Position{Symbol: "ETHUSDT", Side: "long", Amount: "0.002", MarkPrice: "200", PositionSide: "net", MarginMode: "cross"}
	a.realTrade.Positions = []trading.Position{pos}
	f.positions = []trading.Position{pos}
	exit := pine.StrategySignal{Time: ethBars[len(ethBars)-1].T, Kind: "exit", ID: "S2", Side: 1, Price: 210}
	a.autoExit(ethRun, exit)
	if len(f.closes) != 1 || f.closes[0].Symbol != "ETHUSDT" {
		t.Fatalf("close = %+v (error %q)", f.closes, ethRun.Error)
	}
	if got := a.autoOrders[0]; got.Symbol != "ETHUSDT" || got.Action != lang.T("平仓") {
		t.Fatalf("exit log = %+v", got)
	}
}

// A failed signal on one run leaves the other free to trade: readiness and
// errors are per-run while the account lock still serializes each order.
func TestAutoMultiSymbolIsolation(t *testing.T) {
	a, f := multiAuto(t)
	a.armAutoTrade()
	ethCand := a.newAutoRunOn(a.cells[1].indicators[0].ID, "ETH MA", "ETHUSDT.P", "4h")
	a.addCandidate(*ethCand)
	ethRun := a.findAutoRun(ethCand.Key)

	// A short entry on ETH while shorts are off fails on that run only.
	a.set.AutoTrade.AllowShort = false
	sig := pine.StrategySignal{Time: 1, Kind: "entry", ID: "S", Side: -1, Price: 200}
	a.autoEntry(ethRun, sig)
	if ethRun.Error == "" {
		t.Fatal("expected short rejection on ETH run")
	}
	btcRun := a.autoState()
	btcBars := a.cells[0].live()
	sig2 := pine.StrategySignal{Time: btcBars[len(btcBars)-1].T, Kind: "entry", ID: "L", Side: 1, Price: 100, SL: math.NaN(), TP: math.NaN()}
	a.autoEntry(btcRun, sig2)
	if len(f.sent) != 1 {
		t.Fatalf("BTC order after ETH failure = %v (error %q)", f.sent, btcRun.Error)
	}
}

// The manager finds strategies on every chart, including those not active,
// so a user can bind a different strategy/market/interval from one place.
func TestAutoCandidatesAcrossCharts(t *testing.T) {
	a, _ := multiAuto(t)
	cands := a.autoCandidates()
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want both charts' strategies", len(cands))
	}
	var c autoTradeRuntime
	found := false
	for _, cand := range cands {
		if cand.Symbol == "ETHUSDT.P" && cand.Interval == "4h" {
			c, found = cand, true
		}
	}
	if !found {
		t.Fatalf("ETH candidate missing: %+v", cands)
	}
	a.addCandidate(c)
	if len(a.autoCandidates()) != 1 {
		t.Fatalf("added candidate still listed: %+v", a.autoCandidates())
	}
}

// autoOrderPnL signs realized PnL by the position side and rejects missing prices.
func TestAutoOrderPnL(t *testing.T) {
	if pnl, ok := autoOrderPnL(100, 110, 2, "long"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("long PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if pnl, ok := autoOrderPnL(100, 90, 2, "short"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("short PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if pnl, ok := autoOrderPnL(100, 110, 2, "net"); !ok || math.Abs(pnl-20) > 1e-9 {
		t.Fatalf("net PnL = %v, ok=%v, want 20", pnl, ok)
	}
	if _, ok := autoOrderPnL(0, 110, 2, "long"); ok {
		t.Fatal("missing entry must not produce PnL")
	}
	if _, ok := autoOrderPnL(100, 110, 0, "long"); ok {
		t.Fatal("zero quantity must not produce PnL")
	}
}

// exportAutoOrdersCSV writes a header and every record, with PnL only on closes.
func TestExportAutoOrdersCSV(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100, Account: "Binance"},
		{Time: "2026-01-02T00:00:00Z", Strategy: "MA", Signal: "Exit", Action: "平仓", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 110, Entry: 100, Side: "long", PnL: 0.02, HasPnL: true, Account: "Binance"},
	}
	var savedName string
	var saved []byte
	a.saveCSV = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	a.exportAutoOrdersCSV()
	if !strings.HasPrefix(savedName, "auto-orders-") || !strings.HasSuffix(savedName, ".csv") {
		t.Fatalf("bad CSV name %q", savedName)
	}
	text := string(saved)
	if !strings.HasPrefix(text, "time,symbol,interval,strategy,signal,action,side,amount,price,entry,pnl,pnl_currency,account,status\n") {
		t.Fatalf("bad CSV header: %q", text)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 3 {
		t.Fatalf("CSV lines = %d, want header + 2: %q", len(lines), text)
	}
	if !strings.Contains(lines[1], "BTCUSDT,1h,MA,Long") {
		t.Fatalf("entry row missing fields: %q", lines[1])
	}
	// Entry row has empty pnl; close row has a numeric pnl and a currency.
	if strings.Contains(lines[1], ",USDT,") {
		t.Fatalf("entry row must not carry PnL currency: %q", lines[1])
	}
	if !strings.Contains(lines[2], ",0.02000000,USDT,") {
		t.Fatalf("close row missing PnL: %q", lines[2])
	}
}

// The trade-log tab renders a table header and a close row's PnL value.
func TestAutoDialogTradeLogTab(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 2
	a.autoOrders = []autoOrderLog{
		{Time: "2026-01-01T00:00:00Z", Strategy: "MA", Signal: "Long", Action: "买入", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 100},
		{Time: "2026-01-02T00:00:00Z", Strategy: "MA", Signal: "Exit", Action: "平仓", Symbol: "BTCUSDT", Interval: "1h", Amount: 0.002, Price: 110, Entry: 100, Side: "long", PnL: 0.02, HasPnL: true},
	}
	tt := newTester(a, true)
	tt.Frame()
	for _, want := range []string{"导出 CSV", "标的 / 策略", "盈亏", "BTCUSDT · 1h", "+0.02 USDT"} {
		if !tt.HasText(want) {
			t.Fatalf("trade-log tab missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "auto-trade-log-tab")
}
