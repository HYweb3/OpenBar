package trading

import (
	"errors"
	"testing"
)

func TestRWAOrderSpecs(t *testing.T) {
	cases := []struct {
		ex                     Exchange
		symbol                 string
		step, minQty, notional float64
	}{
		{Binance, "QQQUSDT", 0.01, 0.01, 5},
		{Binance, "SPYUSDT", 0.01, 0.01, 5},
		{Binance, "TQQQUSDT", 0.01, 0.01, 5},
		{Binance, "SQQQUSDT", 0.01, 0.01, 5},
		{Binance, "NVDAUSDT", 0.01, 0.01, 5},
		{Binance, "XAUUSDT", 0.001, 0.001, 5},
		{Binance, "COPPERUSDT", 0.1, 0.1, 5},
		{Bitget, "QQQUSDT", 0.01, 0.01, 5},
		{Bitget, "SPYUSDT", 0.01, 0.01, 5},
		{Bitget, "TQQQUSDT", 0.01, 0.01, 5},
		{Bitget, "SQQQUSDT", 0.01, 0.01, 5},
		{Bitget, "NVDAUSDT", 0.01, 0.01, 5},
		{Bitget, "XPTUSDT", 0.001, 0.001, 5},
		{Bitget, "SP500USDT", 0.0001, 0.0001, 5},
		// Bitget quotes SNXX at a 0.00001 step, unlike the other equity perps.
		{Bitget, "SNXXUSDT", 0.00001, 0.00001, 5},
	}
	for _, c := range cases {
		sp, ok := OrderSpec(c.ex, c.symbol)
		if !ok {
			t.Errorf("no order spec for %s %s", c.ex, c.symbol)
			continue
		}
		if sp.Step != c.step || sp.MinQty != c.minQty || sp.MinNotional != c.notional {
			t.Errorf("%s %s = %+v, want step=%v min=%v notional=%v", c.ex, c.symbol, sp, c.step, c.minQty, c.notional)
		}
	}
}

func TestRWASpecsDoNotOverrideCrypto(t *testing.T) {
	for _, c := range []struct {
		ex     Exchange
		symbol string
		step   float64
	}{
		{Binance, "BTCUSDT", 0.001},
		{Binance, "ETHUSDT", 0.001},
		{Bitget, "BTCUSDT", 0.0001},
		{Bitget, "ETHUSDT", 0.01},
	} {
		sp, ok := OrderSpec(c.ex, c.symbol)
		if !ok || sp.Step != c.step {
			t.Errorf("%s %s = %+v (ok=%v), want step %v", c.ex, c.symbol, sp, ok, c.step)
		}
	}
}

func TestRWAPercentAmount(t *testing.T) {
	// 1000 USDT free, 50% at 1x and ~647 per QQQ -> 0.77 QQQ at step 0.01.
	for _, ex := range []Exchange{Binance, Bitget} {
		amount, unit, notional, err := PercentAmount(ex, "QQQUSDT", 647, 1000, 0.5, 1)
		if err != nil {
			t.Fatalf("%s QQQ percent sizing: %v", ex, err)
		}
		if amount != "0.77" || unit != "base" || notional < 490 || notional > 510 {
			t.Errorf("%s QQQ = %s %s (%.2f USDT)", ex, amount, unit, notional)
		}
		// 1 USDT of SPY clears the 0.01 minimum quantity but not the 5 USDT
		// notional floor, so the refusal must name the notional rule.
		if _, _, _, err := PercentAmount(ex, "SPYUSDT", 100, 100, 0.01, 1); !errors.Is(err, ErrBelowNotional) {
			t.Errorf("%s SPY tiny order: want ErrBelowNotional, got %v", ex, err)
		}
	}
}
