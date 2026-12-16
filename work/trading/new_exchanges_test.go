package trading

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type routeRoundTripper struct {
	routes map[string]func(*http.Request) (int, string)
}

func (r routeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	key := req.Method + " " + req.URL.Path
	fn, ok := r.routes[key]
	if !ok && req.Method == "GET" && req.URL.RawQuery != "" {
		fn = r.routes[key+"?"+req.URL.RawQuery]
	}
	if fn == nil {
		return nil, errRouteNotFound(key)
	}
	code, body := fn(req)
	return &http.Response{StatusCode: code, Body: ioNopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

type routeError struct{ key string }

func errRouteNotFound(key string) error { return &routeError{key: key} }
func (e *routeError) Error() string     { return "route not found: " + e.key }

func ioNopCloser(r *strings.Reader) ioReadCloser { return nopCloser{r} }

type ioReadCloser interface {
	Read([]byte) (int, error)
	Close() error
}

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

func bodyField(t *testing.T, r *http.Request, key string) string {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return str(m, key)
}

func newRoutedClient(t *testing.T, cfg Config, routes map[string]func(*http.Request) (int, string)) *Client {
	t.Helper()
	c, e := NewClient(cfg, &http.Client{Transport: routeRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	return c
}

func TestBybitFullFlowLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			if r.Header.Get("X-BAPI-SIGN") == "" {
				t.Error("missing Bybit signature")
			}
			return 200, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDT","availableToWithdraw":"100","walletBalance":"120","locked":"20"}]}]}}`
		},
		"GET /v5/order/realtime": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"orderId":"1","orderLinkId":"ob1","symbol":"BTCUSDT","side":"Buy","orderType":"Limit","qty":"0.01","price":"60000","orderStatus":"New","createTime":"1700000000000"}]}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","avgPrice":"59000","markPrice":"60000","unrealisedPnl":"10","leverage":"5","marginMode":"cross","positionIdx":0}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			id := bodyField(t, r, "orderLinkId")
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
		"POST /v5/order/cancel": func(r *http.Request) (int, string) {
			id := bodyField(t, r, "orderLinkId")
			if id == "" {
				id = bodyField(t, r, "orderId")
			}
			return 200, `{"retCode":0,"result":{"orderId":"2","orderLinkId":"` + id + `"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTCUSDT", false)
	if e != nil || len(os) != 1 || os[0].ID != "1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].MarkPrice != "60000" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ID != "2" || o.ClientID != "ob2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
}

func TestGateFullFlowLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/accounts": func(r *http.Request) (int, string) {
			if r.Header.Get("SIGN") == "" {
				t.Error("missing Gate signature")
			}
			// Gate expects a seconds timestamp; milliseconds are rejected as a
			// >60s clock skew on the real venue.
			if ts := r.Header.Get("Timestamp"); len(ts) != 10 {
				t.Errorf("Gate Timestamp = %q, want 10-digit seconds", ts)
			}
			return 200, `{"total":"120","available":"100","locked":"20"}`
		},
		"GET /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			return 200, `[{"id":"1","text":"t-ob1","contract":"BTC_USDT","side":"buy","size":"1","price":"0","status":"open","create_time":"1700000000000"}]`
		},
		"GET /api/v4/futures/usdt/positions": func(r *http.Request) (int, string) {
			return 200, `[{"contract":"BTC_USDT","size":"1","entry_price":"59000","mark_price":"60000","unrealised_pnl":"1","leverage":"5","margin_mode":"cross"}]`
		},
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			return 200, `{"id":"2","text":"` + bodyField(t, r, "text") + `"}`
		},
		"DELETE /api/v4/futures/usdt/orders/2": func(r *http.Request) (int, string) {
			return 200, `{"id":"2","text":"t-ob2"}`
		},
		"GET /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			return 200, `[]`
		},
		"POST /api/v4/futures/usdt/price_orders": func(r *http.Request) (int, string) {
			return 200, `{"id":"3"}`
		},
		"DELETE /api/v4/futures/usdt/price_orders/3": func(r *http.Request) (int, string) {
			return 200, `[]`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTC_USDT", false)
	if e != nil || len(os) != 1 || os[0].Symbol != "BTCUSDT" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	ps, e := c.Positions(context.Background(), "BTC_USDT")
	if e != nil || len(ps) != 1 || ps[0].Amount != "1" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "market", Amount: "1", ClientID: "ob2"})
	if e != nil || o.ID != "2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
}

type bodyAwareRoundTripper struct {
	routes map[string]func(*http.Request) (int, string)
}

func (r bodyAwareRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// Read and restore the body so handlers can inspect it too.
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body = ioNopCloser(strings.NewReader(string(body)))
	}
	key := req.Method + " " + req.URL.Path
	var info struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(body, &info)
	if info.Type != "" {
		key += " type=" + info.Type
	}
	fn, ok := r.routes[key]
	if !ok {
		fn = r.routes[req.Method+" "+req.URL.Path]
	}
	if fn == nil {
		return nil, errRouteNotFound(key)
	}
	code, resp := fn(req)
	return &http.Response{StatusCode: code, Body: ioNopCloser(strings.NewReader(resp)), Header: http.Header{}, Request: req}, nil
}

func TestHyperliquidFullFlowLocal(t *testing.T) {
	// A deterministic test key (never used on a live venue).
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	var marketPrices []string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"120"},"withdrawable":"100","assetPositions":[{"position":{"coin":"BTC","szi":"0.01","entryPx":"59000","markPx":"60000","unrealizedPnl":"10","leverage":{"value":"5","type":"cross"}}}]}`
		},
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=allMids": func(r *http.Request) (int, string) {
			return 200, `{"BTC":"60000"}`
		},
		"POST /info type=l2Book": func(r *http.Request) (int, string) {
			return 200, `{"coin":"BTC","levels":[[{"px":"59900","sz":"2"}],[{"px":"60100","sz":"2"}]],"time":"1700000000000"}`
		},
		"POST /info type=frontendOpenOrders": func(r *http.Request) (int, string) {
			return 200, `[{"oid":7,"cloid":"0x00000000000000000000000000000001","coin":"BTC","side":"B","orderType":"limit","sz":"0.01","limitPx":"59000","timestamp":1700000000000}]`
		},
		"POST /info type=userFills": func(r *http.Request) (int, string) {
			return 200, `[{"oid":7,"coin":"BTC","side":"B","sz":"0.01","px":"60000","timestamp":1700000000000}]`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			// Verify the signature's V is a valid Ethereum recovery id and
			// capture the wire price of IOC market orders.
			var env struct {
				Signature struct {
					V int `json:"v"`
				} `json:"signature"`
				Action struct {
					Type   string `json:"type"`
					Orders []struct {
						Price string `json:"p"`
					} `json:"orders"`
					Cancels []map[string]any `json:"cancels"`
					ByCloid any              `json:"byCloid"`
				} `json:"action"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &env)
			if env.Signature.V != 27 && env.Signature.V != 28 {
				t.Errorf("invalid signature V=%d", env.Signature.V)
			}
			if len(env.Action.Orders) == 1 {
				marketPrices = append(marketPrices, env.Action.Orders[0].Price)
			}
			// Real Hyperliquid rejects a separate `byCloid` key; by-cloid
			// cancels must be carried in the `cancels` array.
			if env.Action.Type == "cancelByCloid" {
				if env.Action.ByCloid != nil {
					t.Error("cancelByCloid must not send a byCloid field")
				}
				if len(env.Action.Cancels) == 0 {
					t.Error("cancelByCloid must send the cancels array")
				}
			}
			return 200, `{"status":"ok","response":{"type":"default","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].MarkPrice != "60000" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	os, e := c.Orders(context.Background(), "BTCUSDT", false)
	if e != nil || len(os) != 1 || os[0].ID != "7" {
		t.Fatalf("open orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "BTCUSDT", true)
	if e != nil || len(hs) != 1 || hs[0].Status != "filled" {
		t.Fatalf("order history: %v %+v", e, hs)
	}
	// Market entry uses an IOC limit priced off the mid; must not be rejected.
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ClientID != "ob2" {
		t.Fatalf("place market: %v %+v", e, o)
	}
	// Close (reduceOnly market) and protection are the paths that failed with V=27.
	if _, e = c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "0.01", ReduceOnly: true, ClientID: "ob3"}); e != nil {
		t.Fatalf("close: %v", e)
	}
	if len(marketPrices) != 2 || marketPrices[0] != "60160" || marketPrices[1] != "59840" {
		t.Fatalf("market prices from l2Book = %v, want [60160 59840]", marketPrices)
	}
	if _, e = c.Protect(context.Background(), ps[0], "55000", "65000"); e != nil {
		t.Fatalf("protect: %v", e)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if _, e = c.AccountLeverages(context.Background(), "BTCUSDT"); e != nil {
		t.Fatalf("leverages: %v", e)
	}
}

func TestCoinbaseFullFlowLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Error("missing Coinbase JWT")
			}
			return 200, `{"accounts":[{"uuid":"1","currency":"USDT","available_balance":{"value":"100"},"hold":{"value":"20"}}]}`
		},
		"GET /api/v3/brokerage/orders/historical/batch": func(r *http.Request) (int, string) {
			if got := r.URL.Query().Get("product_ids"); got != "BTC-USDC" {
				t.Errorf("product_ids = %q, want BTC-USDC", got)
			}
			if got := r.URL.Query().Get("order_status"); got != "OPEN" {
				t.Errorf("order_status = %q, want OPEN", got)
			}
			return 200, `{"orders":[{"order_id":"1","client_order_id":"ob1","product_id":"BTC-USDC","side":"BUY","order_type":"LIMIT","status":"OPEN","created_time":"2023-11-14T22:13:20Z","filled_size":"0","filled_value":"0","average_filled_price":"0","order_configuration":{"limit_limit_gtc":{"base_size":"0.01","limit_price":"60000","post_only":false}}}]}`
		},
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"order":{"order_id":"2"}}`
		},
		"POST /api/v3/brokerage/orders/batch_cancel": func(r *http.Request) (int, string) {
			return 200, `{"results":[{"order_id":"2","success":true}]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Free != "100" || bs[0].Total != "120" {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "BTC-USDC", false)
	if e != nil || len(os) != 1 || os[0].ID != "1" || os[0].Amount != "0.01" || os[0].Price != "60000" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2", QuantityUnit: "base"})
	if e != nil || o.ID != "2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
}

func TestCoinbasePlaceSurfacesRejectionLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":false,"error_response":{"code":"UNKNOWN","msg":"account is not available"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rej"})
	if e == nil {
		t.Fatal("expected a Coinbase rejection")
	}
	if !strings.Contains(e.Error(), "account is not available") {
		t.Fatalf("rejection detail lost: %v", e)
	}
	if _, ok := e.(*UnknownOutcome); ok {
		t.Error("definitive rejection must not be reported as UnknownOutcome")
	}
}

func TestCoinbasePlaceAcceptsTopLevelOrderIDLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"order_id":"top-1","client_order_id":"cid1"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "cid1"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if o.ID != "top-1" {
		t.Fatalf("order id = %q, want top-1", o.ID)
	}
}

func TestCoinbasePlaceAcceptsSuccessResponseIDLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":true,"success_response":{"order_id":"sr-1","client_order_id":"cid2","product_id":"BTC-USDC","side":"BUY"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "cid2"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if o.ID != "sr-1" {
		t.Fatalf("order id = %q, want sr-1", o.ID)
	}
}

func TestKrakenFullFlowLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/Balance": func(r *http.Request) (int, string) {
			if r.Header.Get("API-Sign") == "" {
				t.Error("missing Kraken signature")
			}
			return 200, `{"error":[],"result":{"XXBT":"1.5","ZUSD":"1000.0"}}`
		},
		"POST /0/private/OpenOrders": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"open":{"OID1":{"id":"OID1","pair":"XBTUSD","side":"buy","ordertype":"limit","vol":"0.01","price":"60000","status":"open","cl_ord_id":"ob1"}}}}`
		},
		"POST /0/private/AddOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"txid":["OID2"]}}`
		},
		"POST /0/private/CancelOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":[],"result":{"count":1}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: base64.StdEncoding.EncodeToString([]byte("secret"))}, routes)
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 2 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	os, e := c.Orders(context.Background(), "XBTUSD", false)
	if e != nil || len(os) != 1 || os[0].ID != "OID1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "XBTUSD", Side: "buy", Type: "market", Amount: "0.01", ClientID: "ob2"})
	if e != nil || o.ID != "OID2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
}

func TestValidateNewExchangesLocal(t *testing.T) {
	for _, ex := range []Exchange{Bybit, Gate} {
		c := Config{Exchange: ex, Market: Perpetual, APIKey: "k", Secret: "s"}
		if e := c.Validate(); e != nil {
			t.Fatalf("%s: %v", ex, e)
		}
	}
	c := Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("a", 64)}
	if e := c.Validate(); e != nil {
		t.Fatalf("hyperliquid: %v", e)
	}
}

// A locally generated P-256 EC key used only by Coinbase mock tests.
const testPEMKey = "-----BEGIN EC PRIVATE KEY-----\n" +
	"MHcCAQEEIOMkIjVZNTn5hM4+QcUGpnbKVK8VbZZjIwpnN1OzH19AoAoGCCqGSM49\n" +
	"AwEHoUQDQgAEC0ZzJmedh4rzNggTAb2cNYRQgSMOWSPA0tK3ftDlqCJyaKAkX48c\n" +
	"XVvnNEe7IickP0SvLRYjnohG7VYmNCg3fg==\n" +
	"-----END EC PRIVATE KEY-----\n"
