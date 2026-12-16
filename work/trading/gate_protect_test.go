package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Gate moved price-triggered orders to POST /futures/{settle}/price_orders with
// a nested {initial, trigger} body. The old flat price-orders body returned 404
// and silently lost every protective order. Lock in the corrected wire format.
func TestGateProtectWireFormat(t *testing.T) {
	var capturedPath string
	var captured map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/positions": func(r *http.Request) (int, string) {
			return 200, `[{"contract":"BTC_USDT","size":"1","mark_price":"60000","leverage":"5","margin_mode":"cross"}]`
		},
		"POST /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			capturedPath = r.URL.Path
			b, _ := io.ReadAll(r.Body)
			dec := json.NewDecoder(strings.NewReader(string(b)))
			dec.UseNumber()
			if e := dec.Decode(&captured); e != nil {
				t.Fatalf("body json: %v", e)
			}
			return 200, `{"id":"33"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	p := Position{Symbol: "BTCUSDT", Side: "long", Amount: "1", MarkPrice: "60000", MarginMode: "cross", PositionSide: "net"}
	orders, e := c.Protect(context.Background(), p, "55000", "")
	if e != nil || len(orders) != 1 || orders[0].ID != "33" || !orders[0].Algo {
		t.Fatalf("protect: %v %+v", e, orders)
	}
	if capturedPath != "/api/v4/futures/usdt/price_orders" {
		t.Fatalf("path = %s, want underscore price_orders", capturedPath)
	}
	initial := obj(captured["initial"])
	if initial == nil {
		t.Fatal("missing nested initial object")
	}
	if str(initial, "contract") != "BTC_USDT" || str(initial, "tif") != "ioc" || str(initial, "price") != "0" {
		t.Fatalf("initial fields wrong: %+v", initial)
	}
	// Closing a long is a sell, so the reduce-only stop must carry a negative
	// size. A positive size would be a buy and reduce_only would cancel it on
	// trigger, leaving the long unprotected.
	if size := str(initial, "size"); !strings.HasPrefix(size, "-") {
		t.Fatalf("long stop size = %q, want negative (sell to close)", size)
	}
	if _, hasClose := initial["close"]; hasClose {
		t.Fatal("close=true must not be sent (rejected on hedge accounts); use signed size")
	}
	if str(initial, "text") == "" {
		t.Fatal("initial.text must carry the client id")
	}
	trig := obj(captured["trigger"])
	if trig == nil || str(trig, "price") != "55000" {
		t.Fatalf("trigger missing/wrong: %+v", trig)
	}
	if _, ok := captured["trigger_price"]; ok {
		t.Fatal("flat trigger_price must not be sent")
	}
	if _, ok := captured["trigger_type"]; ok {
		t.Fatal("flat trigger_type must not be sent")
	}
}

// One-way Bybit accounts must receive positionIdx=0 on protective orders too,
// not a derived long/short index that the venue rejects.
func TestBybitProtectOneWayPositionIdxLocal(t *testing.T) {
	var gotIdx string
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"positionMode":0}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","positionIdx":0,"markPrice":"60000","marginMode":"cross","leverage":"5"}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			json.Unmarshal(b, &m)
			gotIdx = str(m, "positionIdx")
			return 200, `{"retCode":0,"result":{"orderId":"p1","orderLinkId":"sl1"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	p := Position{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", MarkPrice: "60000", PositionSide: "net", MarginMode: "cross"}
	_, e := c.ProtectWithClientIDs(context.Background(), p, "55000", "", "sl1", "")
	if e != nil {
		t.Fatalf("protect: %v", e)
	}
	if gotIdx != "0" {
		t.Fatalf("positionIdx = %q, want 0 for one-way account", gotIdx)
	}
}

// Gate futures orders do not carry a `side` field; the sign of `size` is the
// side. Finished market orders show a wire price of "0" and put the real fill
// in `fill_price`. Price orders nest everything under initial/trigger.
func TestGateOrderHistoryFields(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("contract") != "" {
				t.Fatal("blank symbol must not send a contract filter")
			}
			return 200, `[{"id":36028843971581099,"contract":"BTC_USDT","size":-1,"left":0,"price":"0","fill_price":"46691.1","status":"finished","finish_as":"filled","text":"t-client1","create_time":1796974640}]`
		},
		"GET /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			// A long's exits sell: the stop fires on a fall (rule 2), the
			// take-profit on a rise (rule 1).
			return 200, `[{"id":2131281870762020864,"status":"finished","finish_as":"cancelled","trigger":{"price":"23432","rule":2},"initial":{"contract":"BTC_USDT","size":-1,"price":"0","text":"t-sl1","is_reduce_only":true},"filled_size":"0","create_time":1796972169},{"id":2131281870762020865,"status":"finished","finish_as":"cancelled","trigger":{"price":"70000","rule":1},"initial":{"contract":"BTC_USDT","size":-1,"price":"0","text":"t-tp1","is_reduce_only":true},"filled_size":"0","create_time":1796972170}]`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	orders, e := c.Orders(context.Background(), "", true)
	if e != nil {
		t.Fatal(e)
	}
	if len(orders) != 3 {
		t.Fatalf("orders = %+v", orders)
	}
	o := orders[0]
	if o.Side != "sell" || o.Type != "market" || o.Filled != "1" || o.Price != "46691.1" || o.Status != "filled" || o.Symbol != "BTCUSDT" {
		t.Fatalf("regular order = %+v", o)
	}
	sl := orders[1]
	if sl.Symbol != "BTCUSDT" || sl.Side != "sell" || sl.Amount != "1" || sl.TriggerPrice != "23432" || !sl.Algo || sl.Type != "stop_loss" || !sl.ReduceOnly {
		t.Fatalf("price order = %+v", sl)
	}
	if sl.ClientID != "sl1" || sl.Filled != "0" || sl.Status != "cancelled" {
		t.Fatalf("price order detail = %+v", sl)
	}
	if tp := orders[2]; tp.Type != "take_profit" || tp.TakeProfit != "70000" || tp.StopLoss != "" {
		t.Fatalf("take-profit read back as %+v", tp)
	}
}
