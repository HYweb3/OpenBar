package trading

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type utaTransport func(*http.Request) (*http.Response, error)

func (f utaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func utaResponse(data string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":"00000","msg":"success","data":` + data + `}`))}
}

func utaTestClient(t *testing.T, market Market, f utaTransport) *Client {
	t.Helper()
	c, err := NewClient(Config{Exchange: Bitget, Market: market, AccountMode: "unified", APIKey: "test-key", Secret: "test-secret", Passphrase: "test-pass", Demo: true}, &http.Client{Transport: f})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestUTABalanceAndPositionWireShapes(t *testing.T) {
	c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("ACCESS-SIGN") == "" || r.Header.Get("paptrading") != "1" {
			t.Fatal("unsigned or live UTA request")
		}
		switch r.URL.Path {
		case "/api/v3/account/assets":
			return utaResponse(`{"accountEquity":"105","assets":[{"coin":"USDT","available":"80","locked":"20","balance":"100","equity":"105"}]}`), nil
		case "/api/v3/position/current-position":
			if r.URL.Query().Get("category") != "USDT-FUTURES" {
				t.Fatal("wrong position category")
			}
			return utaResponse(`{"list":[{"category":"USDT-FUTURES","symbol":"BTCUSDT","posSide":"short","holdMode":"one_way_mode","marginMode":"crossed","total":"0.02","avgPrice":"100000","markPrice":"99000","unrealisedPnl":"20"}]}`), nil
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
			return nil, nil
		}
	})
	bs, err := c.Balances(context.Background())
	if err != nil || len(bs) != 1 || bs[0] != (Balance{Asset: "USDT", Free: "80", Locked: "20", Total: "100"}) {
		t.Fatalf("balances=%+v err=%v", bs, err)
	}
	ps, err := c.Positions(context.Background(), "BTCUSDT")
	if err != nil || len(ps) != 1 || ps[0].PositionSide != "net" || ps[0].Side != "short" || ps[0].Amount != "0.02" || ps[0].MarginMode != "cross" || ps[0].UnrealizedPnL != "20" {
		t.Fatalf("positions=%+v err=%v", ps, err)
	}
}

func TestUTAQueriesRegularAndProtectiveOrders(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "history"}[history], func(t *testing.T) {
			c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v3/trade/unfilled-orders", "/api/v3/trade/history-orders":
					if r.URL.Query().Get("symbol") != "BTCUSDT" {
						t.Fatal("missing regular symbol filter")
					}
					return utaResponse(`{"list":[{"orderId":"normal1","symbol":"BTCUSDT","side":"buy","orderType":"limit","qty":"0.01","price":"90000","cumExecQty":"0","orderStatus":"live"}],"cursor":""}`), nil
				case "/api/v3/trade/unfilled-strategy-orders", "/api/v3/trade/history-strategy-orders":
					data := `[{"orderId":"algo1","symbol":"BTCUSDT","qty":"0.01","side":"sell","status":"pending","stopLoss":"80000"},{"orderId":"other","symbol":"ETHUSDT","qty":"1","status":"pending","stopLoss":"1000"}]`
					if r.URL.Query().Get("type") != "tpsl" {
						data = `[]`
					}
					if history {
						data = `{"list":` + data + `,"cursor":""}`
					}
					return utaResponse(data), nil
				default:
					t.Fatalf("unexpected endpoint %s", r.URL.Path)
					return nil, nil
				}
			})
			orders, err := c.Orders(context.Background(), "BTCUSDT", history)
			if err != nil || len(orders) != 2 || orders[0].ID != "normal1" || orders[1].ID != "algo1" || !orders[1].Algo || orders[1].TriggerPrice != "80000" {
				t.Fatalf("orders=%+v err=%v", orders, err)
			}
		})
	}
}

func TestUTAPlaceQuoteBuyAndHedgeClose(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		market                 Market
		request                OrderRequest
		side, pos, reduce, qty string
	}{
		{"spot quote buy", Spot, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "100", QuantityUnit: "quote"}, "buy", "", "", "100"},
		{"close hedge long", Perpetual, OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "0.01", PositionSide: "long", MarginMode: "cross", ReduceOnly: true}, "sell", "long", "", "0.01"},
		{"close hedge short", Perpetual, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "100000", PositionSide: "short", MarginMode: "isolated", ReduceOnly: true}, "buy", "short", "", "0.01"},
		{"close net short", Perpetual, OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", PositionSide: "net", ReduceOnly: true}, "buy", "", "yes", "0.01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := utaTestClient(t, tc.market, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/v3/trade/place-order" {
					t.Fatalf("wrong endpoint %s", r.URL.Path)
				}
				var b map[string]string
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Fatal(err)
				}
				if b["side"] != tc.side || b["posSide"] != tc.pos || b["reduceOnly"] != tc.reduce || b["qty"] != tc.qty || b["tradeSide"] != "" {
					t.Fatalf("wrong v3 order %+v", b)
				}
				if tc.market == Spot && b["autoBorrow"] != "no" {
					t.Fatal("spot order may borrow")
				}
				if tc.request.Type == "limit" && (b["price"] != "100000" || b["timeInForce"] != "gtc") {
					t.Fatalf("bad limit order %+v", b)
				}
				return utaResponse(`{"orderId":"order1","clientOid":"` + b["clientOid"] + `"}`), nil
			})
			o, err := c.Place(context.Background(), tc.request)
			if err != nil || o.ID != "order1" {
				t.Fatalf("order=%+v err=%v", o, err)
			}
		})
	}
}

func TestUTACancelNormalAndStrategy(t *testing.T) {
	for _, algo := range []bool{false, true} {
		c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b["orderId"] != "order1" {
				t.Fatalf("wrong target %+v", b)
			}
			if algo {
				if r.URL.Path != "/api/v3/trade/cancel-strategy-order" {
					t.Fatal(r.URL.Path)
				}
				return utaResponse(`null`), nil
			}
			if r.URL.Path != "/api/v3/trade/cancel-order" || b["category"] != "USDT-FUTURES" {
				t.Fatal("wrong regular cancellation")
			}
			return utaResponse(`{"orderId":"order1"}`), nil
		})
		if err := c.Cancel(context.Background(), Order{ID: "order1", Symbol: "BTCUSDT", Algo: algo}); err != nil {
			t.Fatalf("algo=%v err=%v", algo, err)
		}
	}
}

func TestUTAProtectionIsFixedSizeAndReportsPartialFailure(t *testing.T) {
	posts := 0
	c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v3/position/current-position" {
			return utaResponse(`{"list":[{"category":"USDT-FUTURES","symbol":"BTCUSDT","posSide":"long","holdMode":"one_way_mode","marginMode":"crossed","total":"2","avgPrice":"100000","markPrice":"100000","unrealisedPnl":"0"}]}`), nil
		}
		if r.URL.Path != "/api/v3/trade/place-strategy-order" {
			t.Fatal(r.URL.Path)
		}
		posts++
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["tpslMode"] != "partial" || b["qty"] != "1" || b["reduceOnly"] != "yes" || b["side"] != "sell" || b["posSide"] != "" {
			t.Fatalf("unsafe protection %+v", b)
		}
		if posts == 1 {
			if b["stopLoss"] != "90000" || b["slTriggerBy"] != "mark" || b["slOrderType"] != "market" {
				t.Fatal(b)
			}
			return utaResponse(`{"orderId":"sl1","clientOid":"` + b["clientOid"] + `"}`), nil
		}
		if b["takeProfit"] != "110000" || b["tpTriggerBy"] != "mark" {
			t.Fatal(b)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":"40017","msg":"price rejected","data":null}`))}, nil
	})
	orders, err := c.Protect(context.Background(), Position{Symbol: "BTCUSDT", Side: "long", Amount: "1", MarginMode: "cross", PositionSide: "net"}, "90000", "110000")
	var partial *PartialError
	if !errors.As(err, &partial) || len(orders) != 1 || orders[0].ID != "sl1" || posts != 2 {
		t.Fatalf("orders=%+v err=%v posts=%d", orders, err, posts)
	}
}

func TestUTAMalformedQueriesAndWriteAcknowledgments(t *testing.T) {
	for _, data := range []string{`{}`, `{"list":[null]}`, `{"list":[{}]}`} {
		c := utaTestClient(t, Perpetual, func(*http.Request) (*http.Response, error) { return utaResponse(data), nil })
		if _, err := c.Positions(context.Background(), "BTCUSDT"); err == nil {
			t.Fatalf("accepted malformed positions %s", data)
		}
	}
	for _, data := range []string{`{}`, `[]`, `{"clientOid":"someoneelse"}`} {
		c := utaTestClient(t, Spot, func(*http.Request) (*http.Response, error) { return utaResponse(data), nil })
		_, err := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "1"})
		var unknown *UnknownOutcome
		if !errors.As(err, &unknown) {
			t.Fatalf("missing unknown outcome %s err=%v", data, err)
		}
	}
}

func TestUTACloseCapsReviewedSizeAndPreservesHedgeDirection(t *testing.T) {
	for _, tc := range []struct{ side, action, mode string }{{"long", "sell", "hedge_mode"}, {"short", "buy", "hedge_mode"}, {"short", "buy", "one_way_mode"}} {
		t.Run(tc.side+tc.mode, func(t *testing.T) {
			posts := 0
			c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/v3/position/current-position" {
					return utaResponse(`{"list":[{"symbol":"BTCUSDT","posSide":"` + tc.side + `","holdMode":"` + tc.mode + `","marginMode":"isolated","total":"2","avgPrice":"100000","markPrice":"100000"}]}`), nil
				}
				posts++
				var b map[string]string
				_ = json.NewDecoder(r.Body).Decode(&b)
				if b["qty"] != "1" || b["side"] != tc.action || b["marginMode"] != "isolated" {
					t.Fatalf("incorrect close %+v", b)
				}
				if tc.mode == "hedge_mode" {
					if b["posSide"] != tc.side || b["reduceOnly"] != "" {
						t.Fatal(b)
					}
				} else if b["posSide"] != "" || b["reduceOnly"] != "yes" {
					t.Fatal(b)
				}
				return utaResponse(`{"orderId":null,"clientOid":"` + b["clientOid"] + `"}`), nil
			})
			ps := tc.side
			if tc.mode == "one_way_mode" {
				ps = "net"
			}
			o, err := c.Close(context.Background(), Position{Symbol: "BTCUSDT", Side: tc.side, PositionSide: ps, MarginMode: "isolated", Amount: "1"})
			if err != nil || o.ClientID == "" || posts != 1 {
				t.Fatalf("order=%+v err=%v posts=%d", o, err, posts)
			}
		})
	}
}

func TestUTAHedgeProtectionShortUsesBuyToClose(t *testing.T) {
	c := utaTestClient(t, Perpetual, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v3/position/current-position" {
			return utaResponse(`{"list":[{"symbol":"BTCUSDT","posSide":"short","holdMode":"hedge_mode","marginMode":"isolated","total":"0.02","avgPrice":"100000","markPrice":"100000"}]}`), nil
		}
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["side"] != "buy" || b["posSide"] != "short" || b["qty"] != "0.02" || b["tpslMode"] != "partial" || b["reduceOnly"] != "" || b["stopLoss"] != "110000" {
			t.Fatalf("unsafe hedge protection %+v", b)
		}
		return utaResponse(`{"orderId":"sl1","clientOid":"` + b["clientOid"] + `"}`), nil
	})
	os, err := c.Protect(context.Background(), Position{Symbol: "BTCUSDT", Side: "short", PositionSide: "short", MarginMode: "isolated", Amount: "0.02"}, "110000", "")
	if err != nil || len(os) != 1 || os[0].Side != "buy" {
		t.Fatalf("orders=%+v err=%v", os, err)
	}
}

func TestUTACancelRejectsAnotherOrderAcknowledgment(t *testing.T) {
	c := utaTestClient(t, Spot, func(*http.Request) (*http.Response, error) { return utaResponse(`{"orderId":"someoneelse"}`), nil })
	err := c.Cancel(context.Background(), Order{ID: "wanted", Symbol: "BTCUSDT"})
	var unknown *UnknownOutcome
	if !errors.As(err, &unknown) {
		t.Fatalf("accepted unrelated cancel ack: %v", err)
	}
}
