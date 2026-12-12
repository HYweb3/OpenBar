package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/trading"
)

// portfolioFakeAPI deliberately does not write shared state from Positions:
// the overview queries accounts concurrently.
type portfolioFakeAPI struct {
	*fakeTradingAPI
	positions []trading.Position
	err       error
	queried   int32
}

func (f *portfolioFakeAPI) Positions(_ context.Context, symbol string) ([]trading.Position, error) {
	if symbol != "" {
		return nil, errors.New("overview must query all symbols")
	}
	atomic.AddInt32(&f.queried, 1)
	return f.positions, f.err
}

func portfolioTestApp(t *testing.T, profiles []trading.Config, clients map[string]tradingAPI) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.spawn = func(fn func()) { fn() }
	a.trading.Open = true
	a.trading.Profiles = profiles
	a.trading.makeClient = func(cfg trading.Config, _ *http.Client) (tradingAPI, error) {
		c, ok := clients[cfg.ID]
		if !ok {
			return nil, errors.New("invalid API key")
		}
		return c, nil
	}
	a.trading.Tab = "portfolio"
	return a, newTester(a, true)
}

func TestAllPositionsAggregatesEverySavedAccount(t *testing.T) {
	profiles := []trading.Config{
		{ID: "acct-binance", Name: "币安账户", Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "k1"},
		{ID: "acct-bitget", Name: "Bitget账户", Exchange: trading.Bitget, Market: trading.Perpetual, APIKey: "k2"},
		{ID: "acct-spot", Name: "现货账户", Exchange: trading.Kraken, Market: trading.Spot, APIKey: "k3"},
	}
	binance := &portfolioFakeAPI{fakeTradingAPI: &fakeTradingAPI{}, positions: []trading.Position{
		{Symbol: "BTCUSDT.P", Side: "long", Amount: "0.01", EntryPrice: "60000", MarkPrice: "61000", UnrealizedPnL: "12.5"},
	}}
	bitget := &portfolioFakeAPI{fakeTradingAPI: &fakeTradingAPI{}, positions: []trading.Position{
		{Symbol: "ETHUSDT", Side: "short", Amount: "1", UnrealizedPnL: "-3.25"},
	}}
	spot := &portfolioFakeAPI{fakeTradingAPI: &fakeTradingAPI{}}
	a, tt := portfolioTestApp(t, profiles, map[string]tradingAPI{
		"acct-binance": binance, "acct-bitget": bitget, "acct-spot": spot,
	})

	if !a.trading.AllPositionDone {
		t.Fatal("all-positions page did not finish its automatic query")
	}
	if len(a.trading.AllPositionErrs) != 0 {
		t.Fatalf("unexpected query errors: %v", a.trading.AllPositionErrs)
	}
	rows := a.trading.AllPositionRows
	if len(rows) != 2 {
		t.Fatalf("got %d positions across accounts, want 2: %+v", len(rows), rows)
	}
	if rows[0].Config.ID != "acct-binance" || rows[1].Config.ID != "acct-bitget" {
		t.Fatalf("positions lost their account: %+v", rows)
	}
	for name, f := range map[string]*portfolioFakeAPI{"binance": binance, "bitget": bitget, "spot": spot} {
		if got := atomic.LoadInt32(&f.queried); got != 1 {
			t.Errorf("%s queried %d times, want 1", name, got)
		}
	}
	if !tt.HasText("全部持仓") || !tt.HasText("币安账户") || !tt.HasText("Bitget账户") || !tt.HasText("BTCUSDT.P") {
		t.Fatalf("overview does not show every account's position: %v", tt.Texts())
	}
	if !tt.HasText("未实现盈亏合计（按计价币）") {
		t.Fatalf("missing PnL totals: %v", tt.Texts())
	}
	// The dialog footer mentions 平仓 in its safety hint; what matters is that
	// nothing on this page can arm a cross-account order.
	a.trading.Enabled = true
	a.publishUI()
	tt.Frame()
	if err := tt.Click("平仓"); err == nil && a.trading.Pending != nil {
		t.Fatal("overview triggered an order confirmation")
	}
	if a.trading.Pending != nil {
		t.Fatal("overview must be read-only: cross-account actions belong on the account's own page")
	}

	// A second frame and a manual refresh are the only ways to re-query.
	tt.Frame()
	if got := atomic.LoadInt32(&binance.queried); got != 1 {
		t.Fatalf("second frame re-queried automatically: %d", got)
	}
	if err := tt.Click("刷新查询"); err != nil {
		t.Fatalf("refresh button unavailable: %v", err)
	}
	if got := atomic.LoadInt32(&binance.queried); got != 2 {
		t.Fatalf("refresh button did not re-query every account: %d", got)
	}
}

func TestAllPositionsPartialFailureKeepsOtherAccounts(t *testing.T) {
	profiles := []trading.Config{
		{ID: "bad-account", Name: "坏账户", Exchange: trading.OKX, Market: trading.Perpetual, APIKey: "bad"},
		{ID: "good-account", Name: "好账户", Exchange: trading.Bybit, Market: trading.Perpetual, APIKey: "good"},
	}
	good := &portfolioFakeAPI{fakeTradingAPI: &fakeTradingAPI{}, positions: []trading.Position{{Symbol: "XBTUSDT", UnrealizedPnL: "1"}}}
	a, tt := portfolioTestApp(t, profiles, map[string]tradingAPI{"good-account": good})

	if !a.trading.AllPositionDone {
		t.Fatal("query did not finish")
	}
	if len(a.trading.AllPositionRows) != 1 || a.trading.AllPositionRows[0].Config.ID != "good-account" {
		t.Fatalf("one bad account hid the good account's positions: %+v", a.trading.AllPositionRows)
	}
	if len(a.trading.AllPositionErrs) != 1 || !strings.Contains(a.trading.AllPositionErrs[0], "坏账户") {
		t.Fatalf("failure must name the account: %v", a.trading.AllPositionErrs)
	}
	if !tt.HasText("查询不完整：") || !tt.HasText("好账户") {
		t.Fatalf("partial failure not shown while keeping data: %v", tt.Texts())
	}
}

func TestPositionQuoteAsset(t *testing.T) {
	cases := map[string]string{
		"BTCUSDT.P":          "USDT",
		"BTC-USDT-SWAP":      "USDT",
		"BTC_USDC_PERPETUAL": "USDC",
		"BTC/USDT":           "USDT",
		"PF_XBTUSD":          "USD",
		"ETHUSDT":            "USDT",
		"MYSTERY":            "",
	}
	for symbol, want := range cases {
		if got := positionQuoteAsset(symbol); got != want {
			t.Errorf("quote(%q) = %q, want %q", symbol, got, want)
		}
	}
}

func TestAllPositionTotalsSeparateQuoteCoins(t *testing.T) {
	rows := []allPositionRow{
		{Position: trading.Position{Symbol: "BTCUSDT.P", UnrealizedPnL: "12.5"}},
		{Position: trading.Position{Symbol: "ETHUSDT", UnrealizedPnL: "2.25"}},
		{Position: trading.Position{Symbol: "BTC-USDC-SWAP", UnrealizedPnL: "-3.5"}},
		{Position: trading.Position{Symbol: "BTCUSDT.P", UnrealizedPnL: "not a number"}},
	}
	got := map[string]float64{}
	for _, total := range allPositionTotals(rows) {
		got[total.quote] = total.value
	}
	if len(got) != 2 || got["USDT"] != 14.75 || got["USDC"] != -3.5 {
		t.Fatalf("totals = %+v, want USDT 14.75 / USDC -3.5", got)
	}
}
