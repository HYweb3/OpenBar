package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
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

// Gate answers every order with an id; status and finish_as say whether it
// lived. A resting order and an IOC that filled part of its size are accepted;
// one cancelled with nothing filled is a rejection.
func TestGatePlaceReadsFinishAs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		market Market
		ack    string
		reject bool
	}{
		{"spot limit resting", Spot, `{"id":"1","text":"t-c1","status":"open","finish_as":"open","amount":"0.01","left":"0.01","filled_amount":"0"}`, false},
		{"spot no depth", Spot, `{"id":"1","text":"t-c1","status":"cancelled","finish_as":"depth_not_enough","amount":"0.01","left":"0.01","filled_amount":"0"}`, true},
		{"spot ioc part filled", Spot, `{"id":"1","text":"t-c1","status":"closed","finish_as":"ioc","amount":"0.01","left":"0.004","filled_amount":"0.006"}`, false},
		{"futures limit resting", Perpetual, `{"id":1,"text":"t-c1","status":"open","finish_as":"_new","size":2,"left":2}`, false},
		{"futures reduce-only cancelled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"reduce_only","size":-1,"left":-1}`, true},
		{"futures ioc part filled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"ioc","size":10,"left":4}`, false},
		{"futures filled", Perpetual, `{"id":1,"text":"t-c1","status":"finished","finish_as":"filled","size":10,"left":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ack := func(*http.Request) (int, string) { return 200, tc.ack }
			c := newRoutedClient(t, Config{Exchange: Gate, Market: tc.market, APIKey: "k", Secret: "s"}, map[string]func(*http.Request) (int, string){
				"POST /api/v4/spot/orders":         ack,
				"POST /api/v4/futures/usdt/orders": ack,
			})
			_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "sell", Type: "limit", Amount: "1", Price: "60000", ClientID: "c1"})
			if tc.reject {
				var apiErr *APIError
				if !asAPIError(e, &apiErr) {
					t.Fatalf("want venue rejection, got %v", e)
				}
			} else if e != nil {
				t.Fatalf("accepted order reported as %v", e)
			}
		})
	}
}

// Gate cannot carry TP/SL on the entry: the entry goes out bare and the
// result is Pending so the guardian places the exits after the fill.
func TestGateEntryTakeProfitIsPending(t *testing.T) {
	var body string
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/positions": func(*http.Request) (int, string) { return 200, `[]` },
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			return 200, `{"id":1,"text":"t-e1","status":"finished","finish_as":"filled","size":1,"left":0}`
		},
	})
	res, e := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "1", ClientID: "e1"}, "", "70000")
	if e != nil || !res.Pending {
		t.Fatalf("entry = %+v err=%v, want Pending so the take-profit is placed after the fill", res, e)
	}
	if strings.Contains(body, "stp_act") || strings.Contains(body, "70000") {
		t.Fatalf("entry body carries exits Gate ignores or rejects: %s", body)
	}
}
