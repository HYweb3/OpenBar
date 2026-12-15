package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A protected Hyperliquid entry must be submitted as one normalTpsl bracket:
// the entry leg plus an exchange-hosted take-profit trigger with the closure
// side, reduce-only flag and a distinct client id. The venue activates the
// exit only after the entry fills, which removes the fill-to-take-profit gap.
func TestHLPlaceEntryTakeProfitBracket(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	var sent map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.UseNumber()
			if e := dec.Decode(&sent); e != nil {
				t.Fatal(e)
			}
			// Real Hyperliquid normalTpsl response: the entry rests and the
			// dependent TP leg reports waitingForFill (accepted, armed). Both
			// are success states; waitingForFill must not be read as a rejection.
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":9,"status":"new"}},"waitingForFill"]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	res, e := c.PlaceEntry(context.Background(), OrderRequest{
		Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "23000", ClientID: "gridb1",
	}, "", "23500")
	if e != nil {
		t.Fatal(e)
	}
	if res.Pending {
		t.Fatal("Hyperliquid attaches protection to the entry; it must not be reported as pending local protection")
	}
	action, _ := sent["action"].(map[string]any)
	if action == nil || str(action, "type") != "order" {
		t.Fatalf("unexpected action: %+v", sent)
	}
	if got := str(action, "grouping"); got != "normalTpsl" {
		t.Fatalf("grouping = %q, want normalTpsl", got)
	}
	orders, _ := action["orders"].([]any)
	if len(orders) != 2 {
		t.Fatalf("bracket legs = %d, want 2", len(orders))
	}
	entry, _ := orders[0].(map[string]any)
	tp, _ := orders[1].(map[string]any)
	if entry == nil || tp == nil {
		t.Fatalf("bracket legs not objects: %+v", orders)
	}
	if entry["b"] != true || tp["b"] != false {
		t.Fatalf("entry must buy and take-profit must sell: entry.b=%v tp.b=%v", entry["b"], tp["b"])
	}
	if tp["r"] != true {
		t.Fatalf("take-profit leg must be reduce-only: %+v", tp)
	}
	if str(tp, "s") != str(entry, "s") {
		t.Fatalf("normalTpsl requires exit size equal to entry size: entry=%v tp=%v", entry["s"], tp["s"])
	}
	tType, _ := tp["t"].(map[string]any)
	if tType == nil {
		t.Fatalf("take-profit leg missing order type: %+v", tp)
	}
	trigger, _ := tType["trigger"].(map[string]any)
	if trigger == nil {
		t.Fatalf("take-profit leg must be a trigger order: %+v", tType)
	}
	if str(trigger, "tpsl") != "tp" || trigger["isMarket"] != true {
		t.Fatalf("take-profit trigger wrong: %+v", trigger)
	}
	if str(trigger, "triggerPx") == "" {
		t.Fatalf("take-profit trigger price missing: %+v", trigger)
	}
	if str(tp, "c") == str(entry, "c") || str(tp, "c") == "" {
		t.Fatalf("take-profit leg needs a distinct client id: entry=%v tp=%v", entry["c"], tp["c"])
	}
	if res.Order.TakeProfit != "23500" {
		t.Fatalf("entry result must carry the attached take-profit: %+v", res.Order)
	}
}

// Without a take-profit or stop, an ordinary entry stays a plain single
// order with grouping "na"; the bracket path must not change normal trades.
func TestHLPlacePlainEntryStaysSingleOrder(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	var sent map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.UseNumber()
			_ = dec.Decode(&sent)
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "limit", Amount: "0.01", Price: "25000", ClientID: "grids1"})
	if e != nil {
		t.Fatal(e)
	}
	action, _ := sent["action"].(map[string]any)
	if str(action, "grouping") != "na" {
		t.Fatalf("plain entry grouping = %q, want na", str(action, "grouping"))
	}
	orders, _ := action["orders"].([]any)
	if len(orders) != 1 {
		t.Fatalf("plain entry legs = %d, want 1", len(orders))
	}
}

// Hyperliquid echoes a hashed cloid for OpenBar's short grid ids. The
// normalization must map the wire form back to the tracked id so a filled
// bracket leg can be reconciled instead of leaving its rung reserved forever.
func TestSameClientIDNormalizesHashedWireCloid(t *testing.T) {
	local := "obgb11-tp"
	wire := *hlCloid(local)
	if wire == local {
		t.Fatalf("expected wire cloid to differ from local id")
	}
	if !SameClientID(local, wire) {
		t.Fatalf("SameClientID(%q, %q) = false", local, wire)
	}
	if SameClientID("obgb12", wire) {
		t.Fatalf("different local id must not match the same wire cloid")
	}
	if !SameClientID("obgb11", "obgb11") {
		t.Fatalf("identical ids must match")
	}
}

// Hyperliquid reports the dependent legs of an accepted normalTpsl bracket as
// the string "waitingForFill". It is a success acknowledgement, not an error.
// A rejection is an object with an "error" field; every other known success
// string must pass and genuine failures must still surface.
func TestHLBracketStatusStrings(t *testing.T) {
	for _, s := range []string{"success", "waiting", "ok", "waitingForTrigger", "triggered", "waitingForFill", "WAITINGFORFILL"} {
		o := map[string]any{"status": "ok", "response": map[string]any{
			"type": "order", "data": map[string]any{"statuses": []any{s}},
		}}
		if e := hlOrderStatus(o); e != nil {
			t.Errorf("status %q must be accepted as success: %v", s, e)
		}
	}
	rejected := map[string]any{"status": "ok", "response": map[string]any{
		"type": "order", "data": map[string]any{"statuses": []any{map[string]any{"error": "Insufficient margin to place order."}}},
	}}
	if e := hlOrderStatus(rejected); e == nil || !strings.Contains(e.Error(), "Insufficient margin") {
		t.Fatalf("genuine rejection must surface: %v", e)
	}
}
