package main

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
	"candle/pine"
	"candle/trading"
)

// armedAuto sets up an armed strategy → live bridge on the test app with a
// strategy whose latest signal has already been consumed, so tests can add
// one specific signal and check what the bridge does with it.
func armedAuto(t *testing.T) (*application, *pine.StrategyResult) {
	t.Helper()
	a := testApp()
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	res := &pine.StrategyResult{Signals: []pine.StrategySignal{}}
	a.indicators[0].Kind = "strat_ma_cross"
	a.set.AutoTrade.IndID = a.indicators[0].ID
	a.set.AutoTrade.SizeMode = "percent"
	a.set.AutoTrade.SizePct = 0.5
	a.set.AutoTrade.AllowShort = true
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Default: true, Exchange: trading.Binance,
		Market: trading.Spot, APIKey: "key", Secret: "secret",
	}}
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Spot}
	s.Kind = "market"
	s.QuantityUnit = "base"
	s.Updated = time.Now()
	id, _ := a.realIdentity()
	a.bindRealIdentity(id)
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	// The series is fake: inject a result by replacing the vm's strategy.
	at := a.autoState()
	at.On = true
	at.Symbol, at.Interval = a.symbol, a.interval
	return a, res
}

// A forming bar must never fire an order: only the last CLOSED bar counts,
// and only once, even when the same signal is seen on later frames.
func TestAutoTradeOnlyNewClosedBars(t *testing.T) {
	a, res := armedAuto(t)
	at := a.autoState()
	bars, _ := a.displayBars()
	last := bars[len(bars)-1]
	at.LastBarT = bars[len(bars)-2].T
	// Two signals: an old one and one on the bar that just closed. Only the
	// latter may be marked seen, and the cursor advances exactly once.
	res.Signals = []pine.StrategySignal{
		{Bar: len(bars) - 4, Time: bars[len(bars)-4].T, Kind: "entry", ID: "old", Side: 1, Price: 1},
		{Bar: len(bars) - 1, Time: last.T, Kind: "exit", ID: "new", Side: 1, Price: 1},
	}
	a.clock = 4_000_000
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if at.LastBarT != last.T {
		t.Fatalf("cursor = %d, want %d", at.LastBarT, last.T)
	}
	if len(at.Seen) != 1 {
		t.Fatalf("seen = %v, want exactly one signal", at.Seen)
	}
	found := false
	for k := range at.Seen {
		if strings.HasSuffix(k, "|exit|new|1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("wrong signal marked seen: %v", at.Seen)
	}
	// A second poll on the same frame must not reprocess it.
	a.pollAutoTrade()
	if len(at.Seen) != 1 {
		t.Fatalf("signal reprocessed: %v", at.Seen)
	}
}

// Arming refuses to run without live trading, and a different chart stops it.
func TestAutoTradeArmingGuards(t *testing.T) {
	a := testApp()
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.set.AutoTrade.IndID = a.indicators[0].ID
	a.armAutoTrade()
	if a.autoState().On {
		t.Fatal("armed without live trading")
	}
	a.trading.Profiles = []trading.Config{{
		ID: "acct", Name: "acct", Default: true, Exchange: trading.Binance,
		Market: trading.Spot, APIKey: "key", Secret: "secret",
	}}
	a.realTrade.On = true
	a.realTrade.Symbol = "BTCUSDT"
	a.armAutoTrade()
	if !a.autoState().On {
		t.Fatalf("did not arm: %q", a.autoState().Error)
	}
	// Different account symbol must not be armed.
	a.disarmAutoTrade()
	a.realTrade.Symbol = "ETHUSDT"
	a.armAutoTrade()
	if a.autoState().On {
		t.Fatal("armed across a different live symbol")
	}
}

// Short signals are skipped when 允许做空 is off.
func TestAutoTradeShortGuard(t *testing.T) {
	a, res := armedAuto(t)
	at := a.autoState()
	a.set.AutoTrade.AllowShort = false
	bars, _ := a.displayBars()
	last := bars[len(bars)-1]
	at.LastBarT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "short", Side: -1, Price: last.C}}
	a.clock = 4_000_000
	injectAutoResult(t, a, res)
	a.pollAutoTrade()
	if at.Orders != 0 {
		t.Fatalf("short signal produced %d orders with 做空 disabled", at.Orders)
	}
	if at.Error == "" {
		t.Fatal("no reason recorded for the skipped short signal")
	}
}

// The settings dialog opens from the backtest report's apply button.
func TestStrategyReportApplyOpensAutoDialog(t *testing.T) {
	a := testApp()
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.stratOpen = true
	a.stratID = a.indicators[0].ID
	tt := newTester(a, true)
	tt.Frame()
	click(t, tt, "应用到实盘")
	if !a.autoState().Dialog {
		t.Fatal("auto dialog did not open")
	}
	if a.set.AutoTrade.IndID != a.indicators[0].ID {
		t.Fatalf("bound ind=%d, want %d", a.set.AutoTrade.IndID, a.indicators[0].ID)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("策略自动交易") {
		t.Fatalf("no auto dialog text: %v", tt.Texts())
	}
	shot(t, tt, "auto-trade-dialog")
}

// The auto-trade dialog lists all strategies, not just those on the chart,
// and switching the strategy rebinds the live bridge.
func TestAutoDialogStrategyPicker(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	tt := newTester(a, true)
	click(t, tt, "选择自动交易策略")
	for _, want := range []string{"添加 · 双均线交叉策略", "添加 · 超级趋势策略", "添加 · 趋势跟踪策略"} {
		if !tt.HasText(want) {
			t.Fatalf("auto strategy menu missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "auto-strategy-picker")
	click(t, tt, "添加 · 双均线交叉策略")
	if len(a.indicators) != 1 || a.indicators[0].Kind != "strat_ma_cross" {
		t.Fatalf("picked strategy not added: %+v", a.indicators)
	}
	first := a.indicators[0].ID
	if a.set.AutoTrade.IndID != first {
		t.Fatalf("auto strategy ind=%d, want %d", a.set.AutoTrade.IndID, first)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("策略：双均线交叉策略") {
		t.Fatalf("dialog does not show the chosen strategy: %v", tt.Texts())
	}

	click(t, tt, "选择自动交易策略")
	click(t, tt, "添加 · 趋势跟踪策略")
	if len(a.indicators) != 2 || a.set.AutoTrade.IndID != a.indicators[1].ID {
		t.Fatalf("strategy switch failed: indicators=%+v bound=%d", a.indicators, a.set.AutoTrade.IndID)
	}
	click(t, tt, "选择自动交易策略")
	click(t, tt, "双均线交叉策略")
	if a.set.AutoTrade.IndID != first || len(a.indicators) != 2 {
		t.Fatalf("chart strategy reselect failed: bound=%d indicators=%d", a.set.AutoTrade.IndID, len(a.indicators))
	}
}

// The live toolbar shows the auto button and its state.
func TestRealBarAutoButton(t *testing.T) {
	a, _ := armedAuto(t)
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("自动 0") {
		t.Fatalf("no auto button on live bar: %v", tt.Texts())
	}
	click(t, tt, "自动 0")
	if !a.autoState().Dialog {
		t.Fatal("toolbar auto button did not open settings")
	}
}

// The default trend strategy compiles, is a strategy and emits signals.
func TestDefaultTrendStrategyIsUsable(t *testing.T) {
	k, ok := kindOf("strat_trend")
	if !ok || k.script == nil {
		t.Fatal("no built-in trend strategy")
	}
	s := k.script
	if !s.IsStrategy {
		t.Fatal("trend strategy is not a strategy")
	}
	if s.Strategy.InitialCapital <= 0 {
		t.Fatal("trend strategy has no capital config")
	}
	if len(s.Inputs) < 5 {
		t.Fatalf("trend strategy inputs = %d, want the tunable set", len(s.Inputs))
	}
	// Real-history validation is in cmd/stratcheck: as shipped, the script
	// returned +41.9% net, 1.86 profit factor, 22.8% max drawdown on BTC 4h.
	// Here we only check it runs without error over synthetic bars.
	bars := make([]market.Bar, 400)
	base := time.Now().UnixMilli() - int64(len(bars))*3_600_000
	for i := range bars {
		p := 100 + float64(i)*0.2 + 4*math.Sin(float64(i)/9)
		bars[i] = market.Bar{T: base + int64(i)*3_600_000, O: p, H: p + 2, L: p - 2, C: p + 1, V: 100}
	}
	vm := s.Run(nil, bars, nil, 0, pine.Env{Tick: 0.01, IntervalMs: 3_600_000, LastClosed: true})
	if vm.Err != nil || vm.Strategy == nil {
		t.Fatalf("trend strategy failed to run: %v", vm.Err)
	}
}

var _ = ui.Center

// injectAutoResult replaces the strategy series' result without letting
// seriesFor recompute it on the next frame.
func injectAutoResult(t *testing.T, a *application, res *pine.StrategyResult) {
	t.Helper()
	ind := &a.indicators[0]
	k, _ := kindOf(ind.Kind)
	bars, _ := a.displayBars()
	s := a.seriesFor(ind)
	s.vm = &pine.Machine{Strategy: res}
	s.kind, s.src, s.params, s.gen, s.n = k.key, ind.Source, ind.Params, a.gen, len(bars)
	if len(bars) > 0 {
		s.first, s.last = bars[0].T, bars[len(bars)-1]
	}
	if len(bars) > 1 {
		s.prev = bars[len(bars)-2]
	}
	_, envKey := a.pineEnv()
	s.script, s.env = k.script, envKey
}

// Every live order's result sends a desktop notification when enabled, and
// posts a JSON webhook when set, regardless of who placed the order.
func TestNotifyRealTrade(t *testing.T) {
	a := testApp()
	a.set.TradeNotify.On = true
	var desk string
	a.notifyDesktop = func(title, body string) { desk = title + "|" + body }
	action := realAction{Kind: "entry", Request: trading.OrderRequest{Symbol: "BTCUSDT", Side: "buy"}}
	a.notifyRealTrade(action, "order 123", nil)
	if desk == "" || !strings.Contains(desk, "BTCUSDT") {
		t.Fatalf("no desktop notification: %q", desk)
	}
	if !strings.Contains(desk, "成功") {
		t.Fatalf("no success status: %q", desk)
	}
	// Failure is reported too.
	desk = ""
	a.notifyRealTrade(action, "rejected", errors.New("no balance"))
	if !strings.Contains(desk, "失败") {
		t.Fatalf("failure not reported: %q", desk)
	}
}

func TestOrderConfirmSwitches(t *testing.T) {
	a := testApp()
	for _, tc := range []struct {
		kind, side string
	}{
		{"entry", "buy"}, {"entry", "sell"}, {"close", "long"},
		{"protect", "short"}, {"cancel-protection", "long"}, {"cancel", "buy"},
	} {
		if !a.realConfirmNeeded(tc.kind, tc.side) {
			t.Fatalf("%s/%s: default must ask for confirmation", tc.kind, tc.side)
		}
	}
	c := &a.set.OrderConfirm
	c.SkipBuy = true
	if a.realConfirmNeeded("entry", "buy") || !a.realConfirmNeeded("entry", "sell") {
		t.Fatal("买入确认 did not isolate buys")
	}
	c.SkipSell, c.SkipClose, c.SkipStop, c.SkipCancel = true, true, true, true
	if a.realConfirmNeeded("entry", "sell") || a.realConfirmNeeded("close", "long") ||
		a.realConfirmNeeded("protect", "short") || a.realConfirmNeeded("cancel", "buy") {
		t.Fatal("one of the sub-switches did not skip its action")
	}
	c.SkipAll = true
	c.SkipBuy, c.SkipSell, c.SkipClose, c.SkipStop, c.SkipCancel = false, false, false, false, false
	if a.realConfirmNeeded("entry", "buy") || a.realConfirmNeeded("close", "long") {
		t.Fatal("master switch must skip every action")
	}
}

// Strategy signal alerts use TradingView's common JSON field names and are
// sent only once for a newly closed bar.
func TestStrategySignalWebhook(t *testing.T) {
	a, res := armedAuto(t)
	posts := 0
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	a.webhookHTTP = srv.Client()
	a.spawn = func(f func()) { f() }
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = srv.URL

	bars, _ := a.displayBars()
	last := bars[len(bars)-1]
	at := a.autoState()
	at.SignalT = bars[len(bars)-2].T
	res.Signals = []pine.StrategySignal{{Bar: len(bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: last.C}}
	a.clock = 4_000_000
	injectAutoResult(t, a, res)
	a.strategySignalHook()
	if posts != 1 {
		t.Fatalf("posts = %d, want 1; msg=%q", posts, at.SignalMsg)
	}
	var alert struct {
		Ticker, Action, Signal, ID, Strategy string
		Price                                float64
		Timestamp                            int64
	}
	if err := json.Unmarshal(body, &alert); err != nil {
		t.Fatalf("webhook body is not JSON: %s (%v)", body, err)
	}
	if alert.Ticker != "BTCUSDT" || alert.Action != "buy" || alert.Signal != "entry" || alert.ID != "Long" {
		t.Fatalf("unexpected alert fields: %+v", alert)
	}
	if alert.Price <= 0 || alert.Timestamp != last.T {
		t.Fatalf("unexpected price/time: %+v", alert)
	}
	a.strategySignalHook()
	if posts != 1 {
		t.Fatalf("same bar posted again: %d", posts)
	}
}

func TestTradeSettingsOrderConfirm(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	openSettings(t, tt, "交易")
	for _, want := range []string{"下单确认", "启用下单确认", "买入确认", "卖出确认", "平仓确认", "止盈止损确认", "撤单确认", "策略信号通知", "启用策略信号 Webhook"} {
		if !tt.HasText(want) {
			t.Fatalf("trade settings missing %q: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "trade-settings")
	click(t, tt, "买入确认")
	click(t, tt, "确认")
	if !a.set.OrderConfirm.SkipBuy {
		t.Fatalf("buy confirmation not saved: %+v", a.set.OrderConfirm)
	}
}

// Switching a confirmation off submits from the button in one step, with no
// review dialog; with it on, the same button only prepares the action.
func TestSkippedConfirmationSubmitsDirectly(t *testing.T) {
	a, _ := armedAuto(t)
	s := &a.realTrade
	s.SizeMode, s.Amount = "fixed", "0.001"
	a.reviewRealEntryUI("buy")
	if a.set.OrderConfirm.SkipBuy {
		t.Fatal("test setup: buy confirmation already off")
	}
	if s.Pending == nil {
		t.Fatal("default setting must hold the order for confirmation")
	}
	s.Pending, s.Writing = nil, false
	a.set.OrderConfirm.SkipBuy = true
	a.reviewRealEntryUI("buy")
	if s.Pending != nil {
		t.Fatalf("order still waiting for confirmation: %+v", s.Pending)
	}
	if !s.Writing {
		t.Fatalf("order was not submitted: writing=%v msg=%q", s.Writing, s.Message)
	}
}
