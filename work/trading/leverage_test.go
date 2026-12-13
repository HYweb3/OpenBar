package trading

import (
	"context"
	"testing"
)

func TestParseBinanceLeverage(t *testing.T) {
	rows := []map[string]any{
		{"symbol": "BTCUSDT", "positionSide": "BOTH", "leverage": "10"},
		{"symbol": "BTCUSDT", "positionSide": "LONG", "leverage": "20"},
		{"symbol": "BTCUSDT", "positionSide": "SHORT", "leverage": "5"},
		{"symbol": "ETHUSDT", "positionSide": "BOTH", "leverage": "3"},
		{"symbol": "XRPUSDT", "positionSide": "BOTH", "leverage": "0"},
	}
	got := parseBinanceLeverage(rows, "BTCUSDT")
	if len(got) != 3 {
		t.Fatalf("got %d settings: %+v", len(got), got)
	}
	if got[0].PositionSide != "net" || got[0].Value != 10 {
		t.Fatalf("BOTH row = %+v", got[0])
	}
	if got[1].PositionSide != "long" || got[1].Value != 20 {
		t.Fatalf("LONG row = %+v", got[1])
	}
	if got[2].PositionSide != "short" || got[2].Value != 5 {
		t.Fatalf("SHORT row = %+v", got[2])
	}
	if all := parseBinanceLeverage(rows, ""); len(all) != 4 {
		t.Fatalf("all symbols = %d want 4", len(all))
	}
}

func TestParseOKXLeverage(t *testing.T) {
	v := []any{
		map[string]any{"instId": "BTC-USDT-SWAP", "lever": "10", "posSide": "long"},
		map[string]any{"instId": "BTC-USDT-SWAP", "lever": "10", "posSide": "short"},
		map[string]any{"instId": "ETH-USDT-SWAP", "lever": "3", "posSide": "net"},
		map[string]any{"instId": "BTC-USDT-SWAP", "lever": "", "posSide": "net"},
	}
	got := parseOKXLeverage(v, "cross", "BTC-USDT-SWAP")
	if len(got) != 2 || got[0].Value != 10 || got[1].PositionSide != "short" {
		t.Fatalf("got %+v", got)
	}
	if got[0].MarginMode != "cross" {
		t.Fatalf("margin mode = %q", got[0].MarginMode)
	}
}

func TestParseBitgetLeverage(t *testing.T) {
	v := map[string]any{
		"symbol":                "btcusdt",
		"crossedMarginLeverage": "20",
		"isolatedLongLever":     "5",
		"isolatedShortLever":    "4",
	}
	got := parseBitgetLeverage(v, "BTCUSDT")
	if len(got) != 3 {
		t.Fatalf("got %d settings: %+v", len(got), got)
	}
	if got[0].Symbol != "BTCUSDT" || got[0].MarginMode != "cross" || got[0].Value != 20 {
		t.Fatalf("cross = %+v", got[0])
	}
	if got[1].MarginMode != "isolated" || got[1].PositionSide != "long" || got[1].Value != 5 {
		t.Fatalf("isolated long = %+v", got[1])
	}
	if got[2].PositionSide != "short" || got[2].Value != 4 {
		t.Fatalf("isolated short = %+v", got[2])
	}
	if other := parseBitgetLeverage(v, "ETHUSDT"); len(other) != 0 {
		t.Fatalf("wrong symbol returned %+v", other)
	}
}

func TestParseUTALeverage(t *testing.T) {
	v := map[string]any{
		"symbolConfigList": []any{
			map[string]any{"category": "USDT-FUTURES", "symbol": "BTCUSDT", "marginMode": "crossed", "leverage": "10"},
			map[string]any{"category": "USDT-FUTURES", "symbol": "ETHUSDT", "marginMode": "crossed", "leverage": "3"},
			map[string]any{"category": "MARGIN", "symbol": "BTCUSDT", "marginMode": "crossed", "leverage": "2"},
		},
	}
	got, err := parseUTALeverage(v, "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "BTCUSDT" || got[0].MarginMode != "cross" || got[0].Value != 10 {
		t.Fatalf("got %+v", got)
	}
}

func TestAccountLeveragesSpotIsEmpty(t *testing.T) {
	c, err := NewClient(Config{Exchange: Binance, Market: Spot, APIKey: "key", Secret: "secret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.AccountLeverages(context.Background(), "BTCUSDT")
	if err != nil || len(got) != 0 {
		t.Fatalf("spot leverage = %+v err = %v", got, err)
	}
}

// Bitget's mix account response may carry a single generic leverage instead
// of the three named fields. Missing it made flat accounts size at 1x.
func TestParseBitgetGenericLeverage(t *testing.T) {
	v := map[string]any{
		"symbol":     "BTCUSDT",
		"marginMode": "crossed",
		"holdSide":   "net",
		"leverage":   "10",
	}
	got := parseBitgetLeverage(v, "BTCUSDT")
	if len(got) != 1 || got[0].MarginMode != "cross" || got[0].Value != 10 {
		t.Fatalf("generic leverage = %+v", got)
	}
	if NormalizeMarginMode("CROSSED") != "cross" || NormalizeMarginMode("isolated") != "isolated" {
		t.Fatal("margin mode normalization failed")
	}
}
