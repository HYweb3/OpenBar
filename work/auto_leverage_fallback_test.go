package main

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"candle/trading"
)

// autoLeverage must keep every exchange-reported figure it can read. Hedge
// venues often report one setting per side; when the figures agree there is
// no ambiguity and the account does not need a 10x estimate.
func TestAutoLeverageAcceptsAgreeingHedgeSettings(t *testing.T) {
	st := &autoAccountState{
		Config:     trading.Config{Market: trading.Perpetual},
		MarginMode: "cross",
		AccountLeverages: []trading.LeverageSetting{
			{Symbol: "BTCUSDT", MarginMode: "isolated", PositionSide: "long", Value: 20},
			{Symbol: "BTCUSDT", MarginMode: "isolated", PositionSide: "short", Value: 20},
		},
	}
	v, known := (&application{}).autoLeverage(st, "BTCUSDT")
	if !known || v != 20 {
		t.Fatalf("agreeing hedge settings: leverage=%v known=%v, want 20 true", v, known)
	}
}

// Conflicting settings must not be guessed between: only the caller's
// disclosed 10x fallback applies when the exchange gives two different values.
func TestAutoLeverageLeavesConflictingSettingsUnknown(t *testing.T) {
	st := &autoAccountState{
		Config:     trading.Config{Market: trading.Perpetual},
		MarginMode: "cross",
		AccountLeverages: []trading.LeverageSetting{
			{Symbol: "BTCUSDT", MarginMode: "isolated", PositionSide: "long", Value: 5},
			{Symbol: "BTCUSDT", MarginMode: "isolated", PositionSide: "short", Value: 20},
		},
	}
	v, known := (&application{}).autoLeverage(st, "BTCUSDT")
	if known || v != 0 {
		t.Fatalf("conflicting settings: leverage=%v known=%v, want 0 false", v, known)
	}
}

// The 10x fallback is for perpetuals only. Spot has no leverage and must
// keep sizing from cash, never from a 10x multiplier.
func TestAutoSpotSizingIgnoresPerpetualFallback(t *testing.T) {
	cfg := trading.Config{Market: trading.Spot}
	st := &autoAccountState{
		Config:   cfg,
		Balances: []trading.Balance{{Asset: "USDT", Total: "47400", Free: "47400"}},
		Updated:  time.Now(),
	}
	run := autoRunCfg{SizeMode: "percent", SizePct: 0.01, Account: cfg}
	amount, note := (&application{}).autoOrderAmount(&run, st, "BTCUSDT", "47400")
	if got := realValue(amount); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("spot amount = %s (%v), want 0.01 from cash only", amount, got)
	}
	if strings.Contains(note, "10x") {
		t.Fatalf("spot sizing disclosed a leverage fallback: %q", note)
	}
}

type leverageRetryAPI struct {
	fakeTradingAPI
	calls     int
	failFirst bool
}

func (f *leverageRetryAPI) AccountLeverages(_ context.Context, symbol string) ([]trading.LeverageSetting, error) {
	f.calls++
	if f.failFirst && f.calls == 1 {
		return nil, errors.New("temporary leverage query failure")
	}
	return []trading.LeverageSetting{{Symbol: symbol, Value: 10}}, nil
}

// One transient leverage failure must not turn an exchange-reported figure
// into the estimated 10x fallback.
func TestQueryAccountLeveragesRetriesOnce(t *testing.T) {
	f := &leverageRetryAPI{failFirst: true}
	got, err := queryAccountLeverages(context.Background(), f, "BTCUSDT")
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if f.calls != 2 || len(got) != 1 || got[0].Value != 10 {
		t.Fatalf("calls=%d leverages=%+v, want one retry returning 10x", f.calls, got)
	}
}

// A stopped account must not keep retrying against the venue.
func TestQueryAccountLeveragesStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &leverageRetryAPI{failFirst: true}
	if _, err := queryAccountLeverages(ctx, f, "BTCUSDT"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if f.calls != 0 {
		t.Fatalf("canceled query called the exchange %d times", f.calls)
	}
}
