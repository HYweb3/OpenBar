package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// Gate can return an order id yet cancel the order immediately. finish_as
// carries the reason (reduce_only, depth_not_enough, small, ioc, ...). Place
// must turn that into an error, not a success the user trusts.
func TestGatePlaceFinishAsReject(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v4/futures/usdt/orders": func(*http.Request) (int, string) {
			return 201, `{"id":"123","text":"t-cid","finish_as":"reduce_only"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	_, e := c.Place(context.Background(), OrderRequest{
		Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "1", ReduceOnly: true, ClientID: "cid",
	})
	var apiErr *APIError
	if !asAPIError(e, &apiErr) || apiErr.Code != "reduce_only" {
		t.Fatalf("finish_as reject = %v, want APIError(reduce_only)", e)
	}
}

// Gate does not attach preset TP/SL to the entry order. stp_act is a
// self-trade-prevention flag (needs cn/co/cb), not protection, and passing true
// gets the entry rejected. The entry body must stay free of it.
func TestGateEntryOmitsStpAct(t *testing.T) {
	var body map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			return 201, `{"id":"123","text":"t-cid"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	_, e := c.Place(context.Background(), OrderRequest{
		Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "1", ClientID: "cid", stopLoss: "55000",
	})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if _, ok := body["stp_act"]; ok {
		t.Fatalf("entry must not send stp_act: %v", body)
	}
}

// Gate spot market orders only accept ioc/fok; gtc is rejected by the venue.
func TestGateSpotMarketTIF(t *testing.T) {
	var body map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v4/spot/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			return 201, `{"id":"123","text":"t-cid"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	_, e := c.Place(context.Background(), OrderRequest{
		Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "100", ClientID: "cid", QuantityUnit: "quote",
	})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if tif := str(body, "time_in_force"); tif != "ioc" {
		t.Fatalf("spot market time_in_force = %q, want ioc", tif)
	}
}

// A cancel with no order id must never hit DELETE /spot/orders/ which would
// cancel every open order on the pair.
func TestGateSpotCancelRequiresID(t *testing.T) {
	called := false
	routes := map[string]func(*http.Request) (int, string){
		"DELETE /api/v4/spot/orders/": func(*http.Request) (int, string) {
			called = true
			return 200, `[]`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Spot, APIKey: "k", Secret: "s"}, routes)
	if e := c.Cancel(context.Background(), Order{ClientID: "cid", Symbol: "BTCUSDT"}); e == nil {
		t.Fatal("cancel with empty id returned no error")
	}
	if called {
		t.Fatal("blanket DELETE /spot/orders/ was called")
	}
}

// asAPIError mirrors errors.As without importing errors, to keep imports lean.
func asAPIError(e error, target **APIError) bool {
	for e != nil {
		if a, ok := e.(*APIError); ok {
			*target = a
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}
