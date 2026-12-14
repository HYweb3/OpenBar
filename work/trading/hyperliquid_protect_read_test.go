package trading

import "testing"

// frontendOpenOrders returns resting TP/SL with isTrigger/triggerPx/orderType;
// the adapter must mark them Algo=true with a protective type so
// ReplaceProtection can find and replace them.
func TestHLFrontendOpenOrderIsProtection(t *testing.T) {
	o := hlOrderFromInfo(map[string]any{
		"oid":        9,
		"coin":       "BTC",
		"side":       "S",
		"sz":         "0.01",
		"limitPx":    "55000",
		"orderType":  "stop",
		"isTrigger":  true,
		"triggerPx":  "56000",
		"reduceOnly": true,
	}, false)
	if !o.Algo {
		t.Fatal("trigger order read back with Algo=false")
	}
	if !isProtectionType(o.Type) {
		t.Fatalf("trigger order Type = %q, not a protective type", o.Type)
	}
	if o.TriggerPrice != "56000" || o.StopLoss != "56000" {
		t.Fatalf("trigger fields: TriggerPrice=%q StopLoss=%q", o.TriggerPrice, o.StopLoss)
	}
}

// A plain resting limit must not be misidentified as a protection order.
func TestHLFrontendOpenOrderPlainIsNotProtection(t *testing.T) {
	o := hlOrderFromInfo(map[string]any{
		"oid": 8, "coin": "BTC", "side": "B", "sz": "0.01",
		"limitPx": "59000", "orderType": "limit",
	}, false)
	if o.Algo || isProtectionType(o.Type) {
		t.Fatalf("plain limit misidentified as protection: %+v", o)
	}
}
