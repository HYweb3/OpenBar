package trading

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Independent implementation of the Kraken Futures MAC for the signature vector.
func krakenFuturesVectorMAC(secret []byte, preimage string) string {
	h := sha256.Sum256([]byte(preimage))
	m := hmac.New(sha512.New, secret)
	_, _ = m.Write(h[:])
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

// Kraken Futures signs a form body with HMAC-SHA512 over
// SHA256(postData + "/api/" + endpoint), using the base64-decoded secret.
// The vector below reproduces that algorithm independently of the adapter.
func TestKrakenFuturesSignaturePreimageLocal(t *testing.T) {
	const secretRaw = "kraken-futures-test-secret-0123456789"
	secret := base64.StdEncoding.EncodeToString([]byte(secretRaw))
	const endpoint = "v3/sendorder"

	var capturedAuth, capturedAPIKey, capturedBody string
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			capturedAuth = r.Header.Get("Authent")
			capturedAPIKey = r.Header.Get("APIKey")
			b, _ := io.ReadAll(r.Body)
			capturedBody = string(b)
			return 200, `{"result":"success","sendStatus":{"order_id":"oid-1","status":"placed","orderEvents":[{"order":{"orderId":"oid-1","cliOrdId":"ob1","type":"lmt","symbol":"PF_XBTUSD","side":"buy","quantity":"1","filled":"0","limitPrice":"60000","reduceOnly":false}}]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "limit", Amount: "1", Price: "60000", ClientID: "ob1"})
	if e != nil {
		t.Fatalf("place: %v", e)
	}
	if capturedAPIKey != "api-key" {
		t.Errorf("APIKey = %q", capturedAPIKey)
	}
	// Recompute the expected signature from the exact body the adapter sent,
	// using an algorithm independent of the adapter code.
	expected := krakenFuturesSignatureVector(secret, endpoint, capturedBody)
	if capturedAuth != expected {
		t.Errorf("Authent = %q, want %q (body %q)", capturedAuth, expected, capturedBody)
	}
	if !strings.Contains(capturedBody, "symbol=PF_XBTUSD") || !strings.Contains(capturedBody, "orderType=lmt") {
		t.Errorf("body = %q", capturedBody)
	}
}

// Independent implementation of Kraken Futures signing (not shared with the adapter).
func krakenFuturesSignatureVector(secretB64, endpoint, postData string) string {
	secret, _ := base64.StdEncoding.DecodeString(secretB64)
	preimage := postData + "/api/" + endpoint
	return krakenFuturesVectorMAC(secret, preimage)
}

func TestKrakenFuturesFullFlowLocal(t *testing.T) {
	const secret = "dGVzdC1zZWNyZXQ=" // base64("test-secret")
	routes := map[string]func(*http.Request) (int, string){
		"GET /derivatives/api/v3/accounts": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","accounts":{"cash":{"type":"cashAccount","balances":{"usd":"0","usdt":"0"}},"flex":{"type":"multiCollateralMarginAccount","availableMargin":"40.8786","currencies":{"USD":{"available":"20","quantity":"20","value":"20"},"USDT":{"available":"20","quantity":"20","value":"19.98"},"USDC":{"available":"1","quantity":"1"}}},"pf_xbtusd":{"type":"marginAccount","currency":"xbt","auxiliary":{"af":"0.5"},"balances":{"xbt":"0.5"}}}}`
		},
		"GET /derivatives/api/v3/openpositions": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","openPositions":[{"symbol":"PF_XBTUSD","side":"long","size":"1","price":"60000","markPrice":"61000","unrealizedPnl":"1000","leverage":"5"}]}`
		},
		"GET /derivatives/api/v3/openorders": func(r *http.Request) (int, string) {
			// Kraken Futures rejects a symbol query param on this account-wide
			// endpoint with authenticationError; filtering is client-side.
			if r.URL.Query().Has("symbol") {
				t.Error("openorders must not send a symbol query parameter")
			}
			return 200, `{"result":"success","openOrders":[{"order_id":"o1","cliOrdId":"ob1","symbol":"PF_XBTUSD","direction":"Buy","quantity":"1","filled":"0","limitPrice":"60000","orderType":"lmt","status":"placed","timestamp":"1700000000000","reduceOnly":false}]}`
		},
		"GET /api/history/v3/orders": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("sort") != "desc" || r.URL.Query().Get("count") == "" {
				t.Error("history request missing sort/count")
			}
			if r.Header.Get("Authent") == "" {
				t.Error("history request missing signature")
			}
			return 200, `{"elements":[{"uid":"ev1","timestamp":1700000000000,"event":{"OrderPlaced":{"order":{"uid":"o1","clientId":"ob1","tradeable":"PF_XBTUSD","direction":"Buy","quantity":"1","filled":"1","limitPrice":"60000","orderType":"lmt","reduceOnly":false,"timestamp":"1700000000000"}}}}]}`
		},
		"GET /derivatives/api/v3/leveragepreferences": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","leveragePreferences":[{"symbol":"PF_XBTUSD","leverage":5}]}`
		},
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "orderType=mkt") && !strings.Contains(string(b), "orderType=stp") {
				t.Errorf("sendorder body missing order type: %q", string(b))
			}
			return 200, `{"result":"success","sendStatus":{"order_id":"oid-2","status":"placed","orderEvents":[{"order":{"orderId":"oid-2","type":"mkt","symbol":"PF_XBTUSD","side":"buy","quantity":"1","filled":"0"}}]}}`
		},
		"POST /derivatives/api/v3/cancelorder": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","cancelStatus":{"order_id":"o1","status":"cancelled"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: secret}, routes)

	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) == 0 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	foundUSD, foundUSDT, foundXBT := false, false, false
	for _, b := range bs {
		switch b.Asset {
		case "USD":
			foundUSD = b.Free == "20" && b.Total == "20"
		case "USDT":
			foundUSDT = b.Free == "20" && b.Total == "20"
		case "XBT":
			foundXBT = b.Free == "0.5"
		}
	}
	if !foundUSD || !foundUSDT || !foundXBT {
		t.Errorf("flex/margin balances missing: %+v", bs)
	}

	ps, e := c.Positions(context.Background(), "PF_XBTUSD")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].Amount != "1" {
		t.Fatalf("positions: %v %+v", e, ps)
	}

	os, e := c.Orders(context.Background(), "PF_XBTUSD", false)
	if e != nil || len(os) != 1 || os[0].ID != "o1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "PF_XBTUSD", true)
	if e != nil || len(hs) != 1 || hs[0].Filled != "1" {
		t.Fatalf("history: %v %+v", e, hs)
	}

	o, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "market", Amount: "1", ClientID: "ob2"})
	if e != nil || o.ID != "oid-2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}

	lv, e := c.AccountLeverages(context.Background(), "PF_XBTUSD")
	if e != nil || len(lv) != 1 || lv[0].Value != 5 {
		t.Fatalf("leverage: %v %+v", e, lv)
	}

	// Protect needs a mark price on the position; the mock position has one.
	prot, e := c.Protect(context.Background(), ps[0], "55000", "")
	if e != nil || len(prot) != 1 || !prot[0].Algo {
		t.Fatalf("protect: %v %+v", e, prot)
	}
}

// The auth exchange is mocked with a fixed JWT check; private calls reuse the
// cached bearer token. Both auth and private routes are exercised.
func TestCoinbaseIntAuthAndFullFlowLocal(t *testing.T) {
	authCalls := 0
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			authCalls++
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if str(m, "method") != "public/auth" {
				t.Errorf("auth method = %q", str(m, "method"))
			}
			params := obj(m["params"])
			if str(params, "grant_type") != "coinbase_cdp" || !strings.HasPrefix(str(params, "token"), "ey") {
				t.Errorf("auth params = %+v", params)
			}
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_account_summaries": func(r *http.Request) (int, string) {
			if r.Header.Get("Authorization") != "Bearer gateway-token" {
				t.Errorf("bearer token missing")
			}
			return 200, `{"jsonrpc":"2.0","result":{"summaries":[{"currency":"USD","available_funds":"1000","margin_balance":"1100"},{"currency":"BTC","available_funds":"0.5","equity":"0.5"}]}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.5","size_currency":"0.5","average_price":"60000","mark_price":"61000","floating_profit_loss":"500","leverage":5}]}`
		},
		"GET /api/v2/private/get_open_orders_by_instrument": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o1","label":"ob1","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"limit","amount":"0.1","filled_amount":"0","price":"60000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_order_history_by_instrument": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o1","label":"ob1","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"limit","amount":"0.1","filled_amount":"0.1","price":"60000","order_state":"filled","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_leverage": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"instrument_name":"BTC-USD-PERP","leverage":5}}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			q := r.URL.Query()
			if q.Get("instrument_name") != "BTC-USD-PERP" || q.Get("label") == "" {
				t.Errorf("buy params = %v", q)
			}
			label := q.Get("label")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o2","label":"` + label + `","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","filled_amount":"0","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			label := r.URL.Query().Get("label")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o3","label":"` + label + `","instrument_name":"BTC-USD-PERP","direction":"sell","order_type":"stop_market","amount":"0.1","filled_amount":"0","trigger_price":"55000","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
		"GET /api/v2/private/get_order_state_by_label": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"order_id":"o2","label":"ob2","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","order_state":"open"}}`
		},
		"GET /api/v2/private/cancel": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("order_id") != "o2" {
				t.Errorf("cancel order_id = %q", r.URL.Query().Get("order_id"))
			}
			return 200, `{"jsonrpc":"2.0","result":{"order_id":"o2","order_state":"cancelled"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)

	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 2 {
		t.Fatalf("balances: %v %+v", e, bs)
	}
	ps, e := c.Positions(context.Background(), "BTC-USD-PERP")
	if e != nil || len(ps) != 1 || ps[0].Side != "long" || ps[0].Leverage != "5" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	os, e := c.Orders(context.Background(), "BTC-USD-PERP", false)
	if e != nil || len(os) != 1 || os[0].ID != "o1" {
		t.Fatalf("orders: %v %+v", e, os)
	}
	hs, e := c.Orders(context.Background(), "BTC-USD-PERP", true)
	if e != nil || len(hs) != 1 || hs[0].Filled != "0.1" {
		t.Fatalf("history: %v %+v", e, hs)
	}
	lv, e := c.AccountLeverages(context.Background(), "BTC-USD-PERP")
	if e != nil || len(lv) != 1 || lv[0].Value != 5 {
		t.Fatalf("leverage: %v %+v", e, lv)
	}
	o, e := c.Place(context.Background(), OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "market", Amount: "0.1", ClientID: "ob2"})
	if e != nil || o.ID != "o2" {
		t.Fatalf("place: %v %+v", e, o)
	}
	if e = c.Cancel(context.Background(), o); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	prot, e := c.Protect(context.Background(), ps[0], "55000", "")
	if e != nil || len(prot) != 1 || !prot[0].Algo || prot[0].TriggerPrice != "55000" {
		t.Fatalf("protect: %v %+v", e, prot)
	}
	if authCalls != 1 {
		t.Errorf("auth called %d times, want 1 (token should be cached)", authCalls)
	}
}

func TestKrakenFuturesErrorClassificationLocal(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			return 200, `{"result":"error","error":"insufficient funds"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "dGVzdA=="}, routes)
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "market", Amount: "1", ClientID: "ob1"})
	var apiErr *APIError
	if !errors.As(e, &apiErr) {
		t.Fatalf("definitive rejection should be APIError, got %T: %v", e, e)
	}
	if apiErr.Code != "error" {
		t.Errorf("code = %q", apiErr.Code)
	}
}

func TestCoinbaseIntTokenRefreshLocal(t *testing.T) {
	authCalls := 0
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			authCalls++
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"token-` + strconv.Itoa(authCalls) + `","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, routes)
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("first positions: %v", e)
	}
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("second positions: %v", e)
	}
	if authCalls != 1 {
		t.Errorf("auth calls = %d, want 1 (token cached)", authCalls)
	}
	// Force expiry; the next call must re-authenticate.
	c.cbIntTokenExp = c.now().Add(-time.Second)
	if _, e := c.Positions(context.Background(), ""); e != nil {
		t.Fatalf("after expiry: %v", e)
	}
	if authCalls != 2 {
		t.Errorf("auth calls after expiry = %d, want 2", authCalls)
	}
}

func TestDerivativesMarketSupportAndValidationLocal(t *testing.T) {
	// Coinbase Int and Kraken Futures are perpetual-only.
	for _, ex := range []Exchange{CoinbaseInt, KrakenFutures} {
		mk := SupportedMarkets(ex)
		if len(mk) != 1 || mk[0] != Perpetual {
			t.Errorf("%s markets = %v", ex, mk)
		}
		spot := Config{Exchange: ex, Market: Spot, APIKey: "k", Secret: "s"}
		if e := spot.Validate(); e == nil {
			t.Errorf("%s spot should be rejected", ex)
		}
	}
	// Kraken Futures needs a base64 secret.
	if e := (Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "not-base64!!!"}).Validate(); e == nil {
		t.Error("Kraken Futures invalid base64 secret should be rejected")
	}
	// Symbol validation.
	c1, _ := NewClient(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, nil)
	if e := c1.validateSymbol("BTC-PERPETUAL"); e != nil {
		t.Errorf("CoinbaseInt symbol: %v", e)
	}
	if e := c1.validateSymbol("BTC-USD-PERP"); e != nil {
		t.Errorf("CoinbaseInt legacy symbol: %v", e)
	}
	if e := c1.validateSymbol("BTC_USDC-PERPETUAL"); e != nil {
		t.Errorf("CoinbaseInt USDC symbol: %v", e)
	}
	if e := c1.validateSymbol("BTCUSDT"); e == nil {
		t.Error("CoinbaseInt should reject BTCUSDT")
	}
	c2, _ := NewClient(Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "k", Secret: "dGVzdA=="}, nil)
	if e := c2.validateSymbol("PF_XBTUSD"); e != nil {
		t.Errorf("KrakenFutures symbol: %v", e)
	}
	if e := c2.validateSymbol("XBTUSD"); e == nil {
		t.Error("KrakenFutures should reject XBTUSD without prefix")
	}
	// BaseSymbol normalization for lot specs.
	if b := BaseSymbol("BTC-USD-PERP"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt legacy = %q", b)
	}
	if b := BaseSymbol("BTC-PERPETUAL"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt = %q", b)
	}
	if b := BaseSymbol("BTC_USDC-PERPETUAL"); b != "BTC" {
		t.Errorf("BaseSymbol CoinbaseInt USDC = %q", b)
	}
	if b := BaseSymbol("BTC-USDC"); b != "BTC" {
		t.Errorf("BaseSymbol Coinbase spot USDC = %q", b)
	}
	if b := BaseSymbol("PF_XBTUSD"); b != "XBT" {
		t.Errorf("BaseSymbol KrakenFutures = %q", b)
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC-USD-PERP"); !ok {
		t.Error("CoinbaseInt legacy BTC spec missing")
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC-PERPETUAL"); !ok {
		t.Error("CoinbaseInt BTC spec missing")
	}
	if _, ok := OrderSpec(CoinbaseInt, "BTC_USDC-PERPETUAL"); !ok {
		t.Error("CoinbaseInt USDC BTC spec missing")
	}
	if sp, ok := OrderSpec(KrakenFutures, "PF_XBTUSD"); !ok {
		t.Error("KrakenFutures XBT spec missing")
	} else if sp.Contracts || sp.Step != 0.0001 || sp.MinQty != 0.0001 {
		t.Errorf("KrakenFutures XBT spec = %+v, want base-unit 0.0001", sp)
	}
}

func TestCoinbaseIntWireAmountLocal(t *testing.T) {
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, nil)
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC-PERPETUAL", Amount: "0.0002", Price: "50000"}); got != "10.00" {
		t.Errorf("base-to-USD amount = %q, want 10.00", got)
	}
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC-PERPETUAL", Amount: "10", QuantityUnit: "quote"}); got != "10" {
		t.Errorf("quote amount = %q, want 10", got)
	}
	// USDC linear contracts take base coins directly; quote-unit callers
	// must be converted from USDC into base coins at the supplied price.
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC_USDC-PERPETUAL", Amount: "0.0002", Price: "50000"}); got != "0.0002" {
		t.Errorf("USDC base amount = %q, want 0.0002", got)
	}
	if got := c.coinbaseIntWireAmount(t.Context(), OrderRequest{Symbol: "BTC_USDC-PERPETUAL", Amount: "10", Price: "50000", QuantityUnit: "quote"}); got != "0.00020000" {
		t.Errorf("USDC quote-to-base amount = %q, want 0.00020000", got)
	}
}

// A blank symbol must query every instrument, and Deribit hides fully
// unfilled closed orders unless include_unfilled is set. Market orders' wire
// price is zero, so the average fill price is what the table should show.
func TestCoinbaseIntBlankSymbolOrderQueriesLocal(t *testing.T) {
	var gotInclude, gotCurrency string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_open_orders": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-open","label":"ob1","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"limit","amount":"0.0001","filled_amount":"0","price":"30000","order_state":"open","creation_timestamp":1700000000000}]}`
		},
		"GET /api/v2/private/get_order_history_by_currency": func(r *http.Request) (int, string) {
			gotInclude = r.URL.Query().Get("include_unfilled")
			gotCurrency = r.URL.Query().Get("currency")
			return 200, `{"jsonrpc":"2.0","result":[{"order_id":"o-cancel","label":"ob2","instrument_name":"BTC_USDC-PERPETUAL","direction":"buy","order_type":"market","amount":"0.0001","filled_amount":"0","price":"0","average_price":"46600","order_state":"cancelled","creation_timestamp":1700000000000}]}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "k", Secret: testPEMKey}, routes)
	open, e := c.Orders(context.Background(), "", false)
	if e != nil || len(open) != 1 || open[0].ID != "o-open" {
		t.Fatalf("open orders: %v %+v", e, open)
	}
	hist, e := c.Orders(context.Background(), "", true)
	if e != nil || len(hist) != 1 {
		t.Fatalf("history: %v %+v", e, hist)
	}
	if gotInclude != "true" || gotCurrency != "USDC" {
		t.Fatalf("history params: include_unfilled=%q currency=%q", gotInclude, gotCurrency)
	}
	o := hist[0]
	if o.ID != "o-cancel" || o.Status != "cancelled" || o.Price != "46600" || o.Symbol != "BTC_USDC-PERPETUAL" {
		t.Fatalf("history row = %+v", o)
	}
}

// Live Kraken Futures openOrders reports the resting size as unfilledSize,
// with no quantity or size key. The open-orders table must not go blank.
func TestKrakenFuturesOpenOrderUsesUnfilledSizeLocal(t *testing.T) {
	o := krakenFuturesOrder(map[string]any{
		"order_id":     "a36f7147",
		"cliOrdId":     "ob27e95086f2b74fa691a30c31",
		"symbol":       "PF_XBTUSD",
		"direction":    "buy",
		"orderType":    "lmt",
		"unfilledSize": json.Number("0.0001"),
		"filledSize":   json.Number("0"),
		"limitPrice":   json.Number("36888"),
		"status":       "untouched",
	})
	if o.Amount != "0.0001" || o.Filled != "0" || o.Price != "36888" || o.Status != "untouched" {
		t.Fatalf("open order = %+v", o)
	}
}

// Kraken rejects OpenBar's 26-character cl_ord_id format. The wire ID must be
// valid Kraken free text and decode back to the original for reconciliation.
func TestKrakenClientIDRoundTripLocal(t *testing.T) {
	for _, id := range []string{"ob3bbb8a47790e884af8b62641", "ob000000000000000000000001", "obffffffffffffffffffffffff"} {
		wire := krakenWireClientID(id)
		if len(wire) != 18 || strings.IndexByte(krakenIDAlphabet, wire[0]) < 0 {
			t.Fatalf("wire id %q is not 18-char Kraken free text", wire)
		}
		if got := krakenOriginalClientID(wire); got != id {
			t.Fatalf("round trip %q -> %q -> %q", id, wire, got)
		}
	}
	if got := krakenOriginalClientID("someone-elses-id"); got != "someone-elses-id" {
		t.Fatalf("unrelated cl_ord_id changed to %q", got)
	}

	// The validated wire shape is accepted by Kraken; the old one was not.
	if strings.Contains(krakenWireClientID("ob3bbb8a47790e884af8b62641"), "ob") {
		t.Fatal("encoded client id still contains the rejected ob prefix")
	}
}

// A take-profit on a long closes by selling above the mark. Deribit's gateway
// rejects stop_market there (10034 trigger_price_too_high); take_market is the
// order type that fires when the price rises through the trigger.
func TestCoinbaseIntTakeProfitUsesTakeMarketLocal(t *testing.T) {
	var orderType, trigger string
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(*http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.0012","size_currency":"0.0012","average_price":"46776.333","mark_price":"46866.59","leverage":5}]}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			q := r.URL.Query()
			orderType, trigger = q.Get("type"), q.Get("trigger_price")
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"tp1","label":"` + q.Get("label") + `","instrument_name":"BTC-USD-PERP","direction":"sell","order_type":"take_market","amount":"0.0012","filled_amount":"0","trigger_price":"46968","order_state":"untriggered"}}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	orders, e := c.Protect(context.Background(), Position{Symbol: "BTC-USD-PERP", Side: "long", Amount: "0.0012", PositionSide: "net"}, "", "46968")
	if e != nil || len(orders) != 1 {
		t.Fatalf("protect: %v %+v", e, orders)
	}
	if orderType != "take_market" || trigger != "46968" {
		t.Fatalf("sell params: type=%q trigger=%q", orderType, trigger)
	}
	if orders[0].ClientID == "" || orders[0].Symbol != "BTC-USD-PERP" {
		t.Fatalf("protected order = %+v", orders[0])
	}
}

// With a blank symbol filter and history checked, Binance must not degrade to
// open orders only: the account's recent trades tell us which markets to ask
// allOrders for, so cancelled and filled orders show up too.
func TestBinanceBlankSymbolHistory(t *testing.T) {
	queried := map[string]bool{}
	var queriedMu sync.Mutex // allOrders is fetched for several symbols concurrently
	routes := map[string]func(*http.Request) (int, string){
		"GET /fapi/v1/openOrders": func(*http.Request) (int, string) {
			return 200, `[{"orderId":"1","clientOrderId":"ob-open","symbol":"BTCUSDT","side":"BUY","type":"LIMIT","origQty":"0.002","price":"35888","executedQty":"0","status":"NEW","time":1796991860020}]`
		},
		"GET /fapi/v1/openAlgoOrders": func(*http.Request) (int, string) { return 200, `[]` },
		// Binance rejects account-wide userTrades with -1102: symbol is
		// mandatory. Candidate markets must come from positions instead.
		"GET /fapi/v1/userTrades": func(*http.Request) (int, string) {
			return 400, `{"code":-1102,"msg":"Mandatory parameter 'symbol' was not sent"}`
		},
		"GET /fapi/v2/positionRisk": func(*http.Request) (int, string) {
			return 200, `[{"symbol":"BTCUSDT","positionAmt":"0.01","positionSide":"BOTH"},{"symbol":"ETHUSDT","positionAmt":"0.1","positionSide":"BOTH"}]`
		},
		"GET /fapi/v1/allOrders": func(r *http.Request) (int, string) {
			sym := r.URL.Query().Get("symbol")
			queriedMu.Lock()
			queried[sym] = true
			queriedMu.Unlock()
			if sym == "BTCUSDT" {
				return 200, `[{"orderId":"1","clientOrderId":"ob-open","symbol":"BTCUSDT","side":"BUY","type":"LIMIT","origQty":"0.002","price":"35888","executedQty":"0","status":"NEW","time":1796991860020},{"orderId":"2","clientOrderId":"ob-old","symbol":"BTCUSDT","side":"BUY","type":"LIMIT","origQty":"0.003","price":"23205","executedQty":"0","status":"CANCELED","time":1796979926000}]`
			}
			return 200, `[{"orderId":"3","clientOrderId":"ob-eth","symbol":"ETHUSDT","side":"SELL","type":"LIMIT","origQty":"0.1","price":"3000","executedQty":"0.1","status":"FILLED","time":1796970000000}]`
		},
		"GET /fapi/v1/allAlgoOrders": func(*http.Request) (int, string) { return 200, `[]` },
	}
	c := newRoutedClient(t, Config{Exchange: Binance, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	os, e := c.Orders(context.Background(), "", true)
	if e != nil {
		t.Fatalf("orders: %v", e)
	}
	if len(os) != 3 {
		t.Fatalf("orders = %d, want 3 (open + BTC history + ETH history): %+v", len(os), os)
	}
	queriedMu.Lock()
	defer queriedMu.Unlock()
	if !queried["BTCUSDT"] || !queried["ETHUSDT"] {
		t.Fatalf("allOrders symbols = %v", queried)
	}
	for i := 1; i < len(os); i++ {
		if os[i-1].Time < os[i].Time {
			t.Fatalf("orders not newest first: %+v", os)
		}
	}
	ids := map[string]bool{}
	for _, o := range os {
		ids[o.ID] = true
	}
	if !ids["1"] || !ids["2"] || !ids["3"] {
		t.Fatalf("missing order ids: %v", ids)
	}
}
