package main

import (
	"strings"
	"testing"

	"candle/trading"
)

func orderProfileExchange(id string) trading.Exchange {
	switch {
	case strings.HasPrefix(id, "binance"):
		return trading.Binance
	case strings.HasPrefix(id, "hyper"):
		return trading.Hyperliquid
	case strings.HasPrefix(id, "okx"):
		return trading.OKX
	case strings.HasPrefix(id, "bitget"):
		return trading.Bitget
	case strings.HasPrefix(id, "bybit"):
		return trading.Bybit
	case strings.HasPrefix(id, "gate"):
		return trading.Gate
	case strings.HasPrefix(id, "coinbaseint"):
		return trading.CoinbaseInt
	case strings.HasPrefix(id, "coinbase"):
		return trading.Coinbase
	case strings.HasPrefix(id, "krakenfut"):
		return trading.KrakenFutures
	case strings.HasPrefix(id, "kraken"):
		return trading.Kraken
	}
	return trading.Exchange(id)
}

func orderProfiles(ids ...string) []trading.Config {
	out := make([]trading.Config, 0, len(ids))
	for _, id := range ids {
		out = append(out, trading.Config{ID: id, Exchange: orderProfileExchange(id), Market: trading.Perpetual, APIKey: id + "-key", Secret: "s"})
	}
	return out
}

func profileIDs(cfgs []trading.Config) []string {
	ids := make([]string, 0, len(cfgs))
	for _, c := range cfgs {
		ids = append(ids, c.ID)
	}
	return ids
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSortedProfilesDefaultExchangeTabOrder(t *testing.T) {
	a := testApp()
	a.trading.Profiles = orderProfiles("kraken", "gate", "okx", "binance", "coinbase", "bitget", "hyper", "bybit", "coinbaseint", "krakenfut")
	got := profileIDs(a.sortedTradeProfiles())
	want := []string{"binance", "hyper", "okx", "bitget", "bybit", "gate", "coinbase", "coinbaseint", "kraken", "krakenfut"}
	if !equalStrings(got, want) {
		t.Fatalf("default order = %v, want %v", got, want)
	}
}

func TestSortedProfilesStableWithinExchange(t *testing.T) {
	a := testApp()
	a.trading.Profiles = orderProfiles("gate-b", "binance-b", "gate-a", "binance-a")
	got := profileIDs(a.sortedTradeProfiles())
	want := []string{"binance-b", "binance-a", "gate-b", "gate-a"}
	if !equalStrings(got, want) {
		t.Fatalf("stable order = %v, want %v", got, want)
	}
}

func TestMoveTradeProfilePersistsOrder(t *testing.T) {
	a := testApp()
	a.trading.Profiles = orderProfiles("binance", "hyper", "okx", "bitget")
	a.moveTradeProfile("bitget", "binance")
	got := profileIDs(a.sortedTradeProfiles())
	want := []string{"bitget", "binance", "hyper", "okx"}
	if !equalStrings(got, want) {
		t.Fatalf("after drag = %v, want %v", got, want)
	}
	if !equalStrings(a.set.TradeProfileOrder, want) {
		t.Fatalf("persisted order = %v, want %v", a.set.TradeProfileOrder, want)
	}
	if key := a.profileOrderKey(); !containsAll(key, want) {
		t.Fatalf("repaint key missing accounts: %q", key)
	}
}

func containsAll(key string, ids []string) bool {
	for _, id := range ids {
		if !contains(key, id+"|") {
			return false
		}
	}
	return true
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestChooseTabUsesSortedFirstAccount(t *testing.T) {
	a := testApp()
	// Two accounts on the same exchange, identical market/environment, so
	// the preference tie resolves to whichever appears first in display order.
	a.trading.Profiles = []trading.Config{
		{ID: "gate-second", Exchange: trading.Gate, Market: trading.Perpetual, APIKey: "b", Secret: "s"},
		{ID: "gate-first", Exchange: trading.Gate, Market: trading.Perpetual, APIKey: "a", Secret: "s"},
	}
	a.trading.Config = a.trading.Profiles[0]
	a.chooseTradingProfileByTab(trading.Gate, trading.Perpetual, false)
	if a.trading.Config.ID != "gate-second" {
		t.Fatalf("default tab pick = %q, want first saved account gate-second", a.trading.Config.ID)
	}

	// After dragging gate-first to the top, switching tabs picks it instead.
	a.moveTradeProfile("gate-first", "gate-second")
	a.trading.Config = a.trading.Profiles[0]
	a.chooseTradingProfileByTab(trading.Gate, trading.Perpetual, false)
	if a.trading.Config.ID != "gate-first" {
		t.Fatalf("dragged tab pick = %q, want gate-first", a.trading.Config.ID)
	}
}
