package trading

import "testing"

// Coinbase International reports resting take-profit / stop-loss triggers as
// original_order_type = take_market / stop_market. The live readback must
// normalize them onto canonical exit types and fill StopLoss/TakeProfit so the
// UI shows them as protection and ReplaceProtection accepts its own TP row.
// Regression for the live failure where a placed take-profit was invisible and
// ReplaceProtection rejected it with "Only selected protective orders ...".
func TestCoinbaseIntTriggerOrderReadbackAttribution(t *testing.T) {
	cases := []struct {
		name       string
		orderType  string
		trigger    string
		wantType   string
		wantSL     string
		wantTP     string
	}{
		{"take market", "take_market", "66986.0", "take_profit_market", "", "66986.0"},
		{"stop market", "stop_market", "22305.0", "stop_market", "22305.0", ""},
		{"take limit", "take_limit", "67000", "take_profit", "", "67000"},
		{"stop limit", "stop_limit", "22000", "stop_loss", "22000", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := map[string]any{
				"order_id":            "o1",
				"label":               "ob1",
				"instrument_name":     "BTC_USDC-PERPETUAL",
				"direction":           "sell",
				"original_order_type": tc.orderType,
				"amount":              "0.0012",
				"filled_amount":       "0",
				"price":               "0",
				"order_state":         "open",
				"trigger_price":       tc.trigger,
			}
			o := coinbaseIntOrder(r)
			if o.Type != tc.wantType {
				t.Fatalf("type = %q, want %q", o.Type, tc.wantType)
			}
			if !o.Algo {
				t.Fatal("expected Algo=true for a trigger order")
			}
			if o.StopLoss != tc.wantSL || o.TakeProfit != tc.wantTP {
				t.Fatalf("attribution SL=%q TP=%q, want SL=%q TP=%q", o.StopLoss, o.TakeProfit, tc.wantSL, tc.wantTP)
			}
			if !isProtectionType(o.Type) {
				t.Fatalf("normalized type %q is not recognized as a protection type", o.Type)
			}
			// The exact guard ReplaceProtection applies to an old row.
			if !o.Algo || !isProtectionType(o.Type) || o.Symbol == "" || o.ID == "" {
				t.Fatal("ReplaceProtection would reject this row as old protection")
			}
		})
	}
}

// Trigger-history rows must agree with live rows on TP/SL attribution.
func TestCoinbaseIntTriggerHistoryAttribution(t *testing.T) {
	for _, tc := range []struct {
		id, typ, wantType, wantSL, wantTP string
	}{
		{"USDC-TPTS-1", "market", "take_profit_market", "", "93164.4"},
		{"USDC-SLTS-2", "market", "stop_market", "23292", ""},
	} {
		r := map[string]any{
			"trigger_order_id": tc.id,
			"instrument_name":  "BTC_USDC-PERPETUAL",
			"direction":        "sell",
			"order_type":       tc.typ,
			"amount":           "0.0012",
			"order_state":      "open",
			"trigger_price":    map[string]string{"USDC-TPTS-1": "93164.4", "USDC-SLTS-2": "23292"}[tc.id],
		}
		o, ok := coinbaseIntTriggerOrder(r, "")
		if !ok {
			t.Fatalf("trigger order %s not parsed", tc.id)
		}
		if o.Type != tc.wantType || o.StopLoss != tc.wantSL || o.TakeProfit != tc.wantTP {
			t.Fatalf("%s: type=%q SL=%q TP=%q, want %q/%q/%q", tc.id, o.Type, o.StopLoss, o.TakeProfit, tc.wantType, tc.wantSL, tc.wantTP)
		}
	}
}
