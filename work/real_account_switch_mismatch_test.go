package main

import (
	"path/filepath"
	"strings"
	"testing"

	"candle/trading"
)

// Switching the live account must follow the account the user picked even
// when the current chart cannot be mapped to it. A HIP-3 xyz:* chart with a
// Binance account used to keep the old Hyperliquid identity, so the toolbar
// pill and the 真实交易统计 dialog kept showing the previous account.
func TestRealAccountSwitchWithUnmappableChartFollowsNewAccount(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	hl := trading.Config{
		ID: "acct-hl", Name: "账户HL", Default: true,
		Exchange: trading.Hyperliquid, Market: trading.Perpetual,
		APIKey: "0x0000000000000000000000000000000000000001",
		Secret: strings.Repeat("0", 64),
	}
	bin := trading.Config{
		ID: "acct-bin", Name: "账户BN", Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key-bn", Secret: "secret-bn",
	}
	a.trading.Profiles = []trading.Config{hl, bin}
	a.trading.Config = hl
	// The chart is a HIP-3 perp: it maps only to Hyperliquid.
	a.open("HYPERLIQUID:xyz:XYZ100USDC.P", "1h")
	a.toggleRealTrading()
	if !a.realTrade.On {
		t.Fatalf("live trading did not start: %q", a.realTrade.Message)
	}
	if got := trading.ProfileID(a.realTrade.Config); got != trading.ProfileID(hl) {
		t.Fatalf("initial account = %q, want HL", got)
	}

	// Switch to the Binance account from the same chart.
	a.switchRealTradingAccount(bin)

	s := &a.realTrade
	if got := trading.ProfileID(s.Config); got != trading.ProfileID(bin) {
		t.Fatalf("toolbar still bound to %q, want Binance account", got)
	}
	if got := trading.ProfileID(s.identity.Config); got != trading.ProfileID(bin) {
		t.Fatalf("identity still bound to %q, want Binance account", got)
	}
	if s.ChartMismatch == "" {
		t.Fatal("missing chart mismatch notice; manual orders must stay disabled")
	}
	if a.realCanWrite() {
		t.Fatal("manual orders must be disabled while chart cannot map to account")
	}
	if a.realHere() {
		t.Fatal("切过去 must be offered until a matching chart is opened")
	}
	if s.Symbol != "BTCUSDT" || s.Chart != "BTCUSDT.P" {
		t.Fatalf("fallback identity = %s/%s, want BTCUSDT/BTCUSDT.P", s.Symbol, s.Chart)
	}

	// Opening a compatible chart clears the fallback and binds the real symbol.
	a.open("BTCUSDT.P", "1h")
	a.syncRealIdentity()
	if s.ChartMismatch != "" {
		t.Fatalf("chart mismatch not cleared on a matching chart: %q", s.ChartMismatch)
	}
	if s.Symbol != "BTCUSDT" || s.Chart != "BTCUSDT.P" {
		t.Fatalf("proper identity = %s/%s", s.Symbol, s.Chart)
	}
}

// Opening the live bar on an unmappable chart must also follow the selected
// account instead of refusing to start with a mapping error.
func TestRealTradingOpensOnUnmappableChartWithFallbackAccount(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	bin := trading.Config{
		ID: "acct-bin", Name: "账户BN", Default: true,
		Exchange: trading.Binance, Market: trading.Perpetual,
		APIKey: "key-bn", Secret: "secret-bn",
	}
	a.trading.Profiles = []trading.Config{bin}
	a.trading.Config = bin
	a.open("HYPERLIQUID:xyz:XYZ100USDC.P", "1h")

	a.toggleRealTrading()
	s := &a.realTrade
	if !s.On {
		t.Fatalf("live bar did not open: %q", s.Message)
	}
	if got := trading.ProfileID(s.Config); got != trading.ProfileID(bin) {
		t.Fatalf("bar bound to %q, want Binance account", got)
	}
	if s.ChartMismatch == "" {
		t.Fatal("missing chart mismatch notice")
	}
	if a.realCanWrite() {
		t.Fatal("manual orders must be disabled on an unmappable chart")
	}
}
