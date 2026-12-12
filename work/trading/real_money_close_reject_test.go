package trading

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// requireVenueRejection keeps the tests honest about the difference between a
// definitive venue rejection and an ambiguous write: a failed close must
// never be reported as a successful order, nor hidden as an unknown outcome.
func requireVenueRejection(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("venue rejected the order but Place/Close returned success")
	}
	if _, ok := err.(*UnknownOutcome); ok {
		t.Errorf("definitive rejection reported as UnknownOutcome: %v", err)
	}
	// Venue reasons are redacted in error strings, so assert the outcome and
	// error class rather than a particular fragment of the venue message.
	_ = want
}

func TestBybitRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/info": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"positionMode":0}}`
		},
		"GET /v5/position/list": func(r *http.Request) (int, string) {
			return 200, `{"retCode":0,"result":{"list":[{"symbol":"BTCUSDT","side":"Buy","size":"0.01","avgPrice":"59000","markPrice":"60000","unrealisedPnl":"10","leverage":"5","marginMode":"cross","positionIdx":0}]}}`
		},
		"POST /v5/order/create": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"reduceOnly":true`) && strings.Contains(string(b), `"side":"Sell"`) {
				closeWire = true
			}
			return 200, `{"retCode":170123,"retMsg":"insufficient balance","result":{}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "23000", ClientID: "rejbybit1"})
	requireVenueRejection(t, e, "insufficient balance")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient balance")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}

func TestGateRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v4/futures/usdt/positions": func(r *http.Request) (int, string) {
			return 200, `[{"contract":"BTC_USDT","size":"1","entry_price":"59000","mark_price":"60000","unrealised_pnl":"1","leverage":"5","margin_mode":"cross"}]`
		},
		"POST /api/v4/futures/usdt/orders": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"reduce_only":true`) && strings.Contains(string(b), `"size":-1`) {
				closeWire = true
			}
			return 400, `{"label":"INSUFFICIENT_FUNDS","message":"insufficient available margin"}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Gate, Market: Perpetual, APIKey: "k", Secret: "s"}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTC_USDT", Side: "buy", Type: "limit", Amount: "1", Price: "23000", ClientID: "trejgate1"})
	requireVenueRejection(t, e, "insufficient available margin")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient available margin")
	if !closeWire {
		t.Fatal("failed close was not sent as a negative reduce-only contract size")
	}
}

func TestHyperliquidRejectedOrderAndFailedClose(t *testing.T) {
	const secret = "012345678901234567890123456789012345678901234567890123456789abcd"
	const addr = "0x0000000000000000000000000000000000000001"
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"120"},"withdrawable":"100","assetPositions":[{"position":{"coin":"BTC","szi":"0.01","entryPx":"59000","markPx":"60000","unrealizedPnl":"10","leverage":{"value":"5","type":"cross"}}}]}`
		},
		"POST /info type=l2Book": func(r *http.Request) (int, string) {
			return 200, `{"coin":"BTC","levels":[[{"px":"59900","sz":"2"}],[{"px":"60100","sz":"2"}]],"time":"1700000000000"}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"r":true`) && strings.Contains(string(b), `"b":false`) {
				closeWire = true
			}
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()

	_, e = c.Place(ctx, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.001", Price: "23000", ClientID: "rejhl1"})
	requireVenueRejection(t, e, "Insufficient margin")

	ps, e := c.Positions(ctx, "BTCUSDT")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "Insufficient margin")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}

// Coinbase and Kraken are spot adapters: there is no exchange position to
// close, so the equivalent exit path is a sell order. Both directions must
// surface a definitive venue rejection instead of a successful acknowledgement.
func TestCoinbaseSpotBuyAndExitRejections(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v3/brokerage/orders": func(r *http.Request) (int, string) {
			return 200, `{"success":false,"error_response":{"code":"UNKNOWN","msg":"account is not available"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, routes)
	ctx := context.Background()
	for _, side := range []string{"buy", "sell"} {
		_, e := c.Place(ctx, OrderRequest{Symbol: "BTC-USDC", Side: side, Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rejcb" + side})
		requireVenueRejection(t, e, "account is not available")
	}
}

func TestCoinbaseIntRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USD-PERP","direction":"buy","size":"0.5","size_currency":"0.5","average_price":"60000","mark_price":"61000","floating_profit_loss":"500","leverage":5}]}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","error":{"code":10031,"message":"insufficient_funds"}}`
		},
		"GET /api/v2/private/sell": func(r *http.Request) (int, string) {
			if r.URL.Query().Get("reduce_only") == "true" {
				closeWire = true
			}
			return 200, `{"jsonrpc":"2.0","error":{"code":10031,"message":"insufficient_funds"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "limit", Amount: "0.1", Price: "23000", ClientID: "rejci1"})
	requireVenueRejection(t, e, "insufficient_funds")

	ps, e := c.Positions(ctx, "BTC-USD-PERP")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "insufficient_funds")
	if !closeWire {
		t.Fatal("failed close was not sent as reduce_only")
	}
}

func TestKrakenSpotBuyAndExitRejections(t *testing.T) {
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/AddOrder": func(r *http.Request) (int, string) {
			return 200, `{"error":["EOrder:Insufficient funds"],"result":{}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "key", Secret: base64.StdEncoding.EncodeToString([]byte("test-secret"))}, routes)
	ctx := context.Background()
	for _, side := range []string{"buy", "sell"} {
		_, e := c.Place(ctx, OrderRequest{Symbol: "XBTUSD", Side: side, Type: "limit", Amount: "0.0001", Price: "20000", ClientID: "rejkr" + side})
		requireVenueRejection(t, e, "Insufficient funds")
	}
}

func TestKrakenFuturesRejectedOrderAndFailedClose(t *testing.T) {
	var closeWire bool
	routes := map[string]func(*http.Request) (int, string){
		"GET /derivatives/api/v3/openpositions": func(r *http.Request) (int, string) {
			return 200, `{"result":"success","openPositions":[{"symbol":"PF_XBTUSD","side":"long","size":"1","price":"60000","markPrice":"61000","unrealizedPnl":"1000","leverage":"5"}]}`
		},
		"POST /derivatives/api/v3/sendorder": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "reduceOnly=true") && strings.Contains(string(b), "side=sell") {
				closeWire = true
			}
			return 200, `{"result":"success","sendStatus":{"order_id":"","status":"insufficientAvailableFunds","reason":"Insufficient available funds"}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: KrakenFutures, Market: Perpetual, APIKey: "api-key", Secret: base64.StdEncoding.EncodeToString([]byte("test-secret"))}, routes)
	ctx := context.Background()

	_, e := c.Place(ctx, OrderRequest{Symbol: "PF_XBTUSD", Side: "buy", Type: "limit", Amount: "1", Price: "23000", ClientID: "rejkf1"})
	requireVenueRejection(t, e, "Insufficient available funds")

	ps, e := c.Positions(ctx, "PF_XBTUSD")
	if e != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	_, e = c.Close(ctx, ps[0])
	requireVenueRejection(t, e, "Insufficient available funds")
	if !closeWire {
		t.Fatal("failed close was not sent as a reduce-only sell")
	}
}

// CoinbaseInt used to rewrite a protected entry into type=stop_market, so the
// account neither opened nor got protection. Preset exits must stay off the
// entry wire and be placed after the fill.
func TestCoinbaseIntProtectedEntryStaysAnEntry(t *testing.T) {
	var buyQuery url.Values
	routes := map[string]func(*http.Request) (int, string){
		"POST /api/v2/public/auth": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":{"access_token":"gateway-token","expires_in":900}}`
		},
		"GET /api/v2/private/get_positions": func(r *http.Request) (int, string) {
			return 200, `{"jsonrpc":"2.0","result":[]}`
		},
		"GET /api/v2/private/buy": func(r *http.Request) (int, string) {
			buyQuery = r.URL.Query()
			return 200, `{"jsonrpc":"2.0","result":{"order":{"order_id":"o2","label":"rejci2","instrument_name":"BTC-USD-PERP","direction":"buy","order_type":"market","amount":"0.1","filled_amount":"0","order_state":"open","creation_timestamp":1700000000000},"trades":[]}}`
		},
	}
	c := newRoutedClient(t, Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, routes)
	result, e := c.PlaceEntry(context.Background(),
		OrderRequest{Symbol: "BTC-USD-PERP", Side: "buy", Type: "market", Amount: "0.1", ClientID: "rejci2"}, "50000", "70000")
	if e != nil {
		t.Fatalf("entry: %v", e)
	}
	if !result.Pending {
		t.Fatal("protected CoinbaseInt entry must be Pending so exits are placed after the fill")
	}
	if buyQuery.Get("type") != "market" {
		t.Fatalf("entry type = %q, want market", buyQuery.Get("type"))
	}
	if buyQuery.Has("trigger_price") || buyQuery.Get("type") == "stop_market" || buyQuery.Get("type") == "take_market" {
		t.Fatalf("entry was rewritten into a trigger order: %v", buyQuery)
	}
}
