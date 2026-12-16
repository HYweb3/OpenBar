package main

import (
	"context"
	"net/http"
	"testing"

	"candle/trading"
)

// realHIP3PositionAPI emulates a Hyperliquid account where the main
// clearinghouse is empty but a builder-deployed (HIP-3) dex holds a position.
// The whole-account Positions("") call cannot see xyz:* coins; only an explicit
// per-dex query can, mirroring the venue's separate clearinghouses.
type realHIP3PositionAPI struct {
	fakeTradingAPI
	queried []string
}

func (f *realHIP3PositionAPI) Positions(_ context.Context, symbol string) ([]trading.Position, error) {
	f.queried = append(f.queried, symbol)
	switch symbol {
	case "":
		return nil, nil // main dex: no positions
	case "xyz:XYZ100USDC":
		return []trading.Position{{Symbol: "xyz:XYZ100", Side: "long", Amount: "0.001", EntryPrice: "26045"}}, nil
	default:
		return nil, nil
	}
}

// TestRealTradePanelIncludesHIP3Position is the regression for the case where
// an open HIP-3 position (e.g. xyz:XYZ100) was opened successfully but the
// real-trade statistics panel showed "没有持仓". The panel used a single
// whole-account Positions("") query that only reads the main dex; HIP-3 coins
// live in a separate clearinghouse, so the position was silently hidden and
// the protective-order read-back had nothing to prefill. The fix re-queries
// each dex-backed symbol and merges, so the panel now sees the position.
func TestRealTradePanelIncludesHIP3Position(t *testing.T) {
	a := testApp()
	a.spawn = func(fn func()) { fn() }
	api := &realHIP3PositionAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }

	p := trading.Config{
		ID: "hl-hip3", Name: "hl-hip3", Default: true,
		Exchange: trading.Hyperliquid, Market: trading.Perpetual,
		APIKey: "0x0000000000000000000000000000000000000001",
		Secret: "012345678901234567890123456789012345678901234567890123456789abcd",
	}
	a.trading.Profiles = []trading.Config{p}
	chart := "HYPERLIQUID:xyz:XYZ100USDC.P"
	a.symbol = chart
	id, err := a.realIdentity()
	if err != nil {
		t.Fatalf("realIdentity: %v", err)
	}
	if id.Symbol != "xyz:XYZ100USDC" {
		t.Fatalf("identity symbol = %q, want xyz:XYZ100USDC", id.Symbol)
	}
	a.realTrade.On = true
	a.bindRealIdentity(id)
	a.refreshRealTrading(false)

	// The dex-backed symbol must have been queried explicitly.
	dexQueried := false
	for _, s := range api.queried {
		if s == "xyz:XYZ100USDC" {
			dexQueried = true
		}
	}
	if !dexQueried {
		t.Fatalf("HIP-3 dex symbol never queried: %v", api.queried)
	}
	if a.realTrade.PositionErr != "" {
		t.Fatalf("position error = %q", a.realTrade.PositionErr)
	}
	found := false
	for _, pos := range a.realTrade.Positions {
		if pos.Symbol == "xyz:XYZ100" && pos.Amount == "0.001" {
			found = true
		}
	}
	if !found {
		t.Fatalf("HIP-3 position missing from real-trade panel: %+v", a.realTrade.Positions)
	}
}
