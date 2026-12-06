package trading

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestEntryProtectionIsAttachedOrExplicitlyPending(t *testing.T) {
	for _, tc := range []struct {
		name     string
		exchange Exchange
		unified  bool
	}{
		{"binance", Binance, false}, {"okx", OKX, false}, {"bitget-classic", Bitget, false}, {"bitget-unified", Bitget, true},
	} {
		for _, kind := range []string{"market", "limit"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				writes := 0
				c := wireClient(t, tc.exchange, Perpetual, func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == "/fapi/v2/positionRisk" {
						return wireResponse(`[]`), nil
					}
					if req.URL.Path == "/fapi/v1/premiumIndex" {
						return wireResponse(`{"symbol":"BTCUSDT","markPrice":"100"}`), nil
					}
					if req.Method == "GET" {
						return wireResponse(`[{"symbol":"BTCUSDT","marginType":"CROSSED"}]`), nil
					}
					writes++
					if tc.exchange == Binance {
						if req.URL.Path != "/fapi/v1/order" || req.URL.Query().Get("quantity") != "1" {
							t.Fatal(req.URL)
						}
						return wireResponse(`{"orderId":123,"clientOrderId":"entry1","status":"NEW","executedQty":"0"}`), nil
					}
					body := requestBody(t, req)
					if tc.exchange == OKX {
						attached := body["attachAlgoOrds"].([]any)
						if len(attached) != 1 {
							t.Fatal(attached)
						}
						p := attached[0].(map[string]any)
						if p["slTriggerPx"] != "90" || p["tpTriggerPx"] != "110" || p["slOrdPx"] != "-1" || p["tpOrdPx"] != "-1" || p["slTriggerPxType"] != "mark" {
							t.Fatal(p)
						}
						return wireResponse(envelope(OKX, `[{"ordId":"123","clOrdId":"entry1","sCode":"0"}]`)), nil
					}
					if tc.unified {
						if req.URL.Path != "/api/v3/trade/place-order" || body["stopLoss"] != "90" || body["takeProfit"] != "110" || body["slOrderType"] != "market" || body["slTriggerBy"] != "mark" {
							t.Fatal(body)
						}
					} else {
						// Bitget preset TP/SL sends only trigger prices. Execute-price
						// fields must be omitted: a "0" is rejected with 40808
						// (exeTakeProfitPrice gt 0). Absence means market execution.
						if req.URL.Path != "/api/v2/mix/order/place-order" || body["presetStopLossPrice"] != "90" || body["presetStopSurplusPrice"] != "110" {
							t.Fatal(body)
						}
						if _, ok := body["presetStopLossExecutePrice"]; ok {
							t.Fatalf("unexpected presetStopLossExecutePrice: %v", body)
						}
						if _, ok := body["presetStopSurplusExecutePrice"]; ok {
							t.Fatalf("unexpected presetStopSurplusExecutePrice: %v", body)
						}
					}
					return wireResponse(envelope(Bitget, `{"orderId":"123","clientOid":"entry1"}`)), nil
				})
				if tc.unified {
					c.cfg.AccountMode = "unified"
				}
				symbol := "BTCUSDT"
				if tc.exchange == OKX {
					symbol = "BTC-USDT-SWAP"
				}
				r := OrderRequest{Symbol: symbol, Side: "buy", Type: kind, Amount: "1", MarginMode: "cross", PositionSide: "net", ClientID: "entry1"}
				if kind == "limit" {
					r.Price = "100"
				}
				result, err := c.PlaceEntry(context.Background(), r, "90", "110")
				if err != nil || writes != 1 || result.Pending != (tc.exchange == Binance) || result.Order.ID != "123" || result.Order.ClientID != "entry1" || result.Order.Amount != "1" || result.Order.Side != "buy" || result.Order.StopLoss != "90" || result.Order.TakeProfit != "110" {
					t.Fatalf("result=%+v err=%v writes=%d", result, err, writes)
				}
			})
		}
	}
}

func TestEntryRejectsInvalidProtectionBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		market       Market
		side, sl, tp string
		reduce       bool
		position     string
	}{
		{Spot, "buy", "90", "110", false, ""}, {Perpetual, "buy", "-1", "110", false, "net"},
		{Perpetual, "buy", "101", "110", false, "net"}, {Perpetual, "sell", "110", "101", false, "net"},
		{Perpetual, "buy", "90", "80", false, "net"}, {Perpetual, "buy", "90", "110", true, "net"},
		{Perpetual, "sell", "110", "90", false, "long"},
	} {
		c := wireClient(t, Binance, tc.market, func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid entry reached exchange")
			return nil, nil
		})
		r := OrderRequest{Symbol: "BTCUSDT", Side: tc.side, Type: "limit", Amount: "1", Price: "100", ReduceOnly: tc.reduce, PositionSide: tc.position}
		if _, err := c.PlaceEntry(context.Background(), r, tc.sl, tc.tp); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
}

func TestEntryWithoutStopsUsesOrdinarySpotOrder(t *testing.T) {
	c := wireClient(t, Binance, Spot, func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Path != "/api/v3/order" {
			t.Fatal(req.URL)
		}
		return wireResponse(`{"orderId":1}`), nil
	})
	result, err := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "sell", Type: "market", Amount: "1", ClientID: "entry1"}, "", "")
	if err != nil || result.Pending || result.Order.ClientID != "entry1" || result.Order.Amount != "1" {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestReplaceProtectionCreatesEveryExitBeforeCancelingOldOnes(t *testing.T) {
	for _, fail := range []string{"", "create", "cancel"} {
		t.Run(fail, func(t *testing.T) {
			var sequence []string
			c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
				if req.Method == "GET" {
					return wireResponse(positionFixture(Binance, "long", "net", "5")), nil
				}
				if req.Method == "POST" {
					kind := req.URL.Query().Get("type")
					sequence = append(sequence, kind)
					if req.URL.Query().Get("quantity") != "1" {
						t.Fatal("replacement exceeded reviewed amount")
					}
					if fail == "create" && kind == "TAKE_PROFIT_MARKET" {
						return wireResponse(`{"code":-1100,"msg":"rejected"}`), nil
					}
					return wireResponse(fmt.Sprintf(`{"algoId":%d}`, len(sequence))), nil
				}
				sequence = append(sequence, "cancel")
				if fail == "cancel" {
					return wireResponse(`{"code":-2011,"msg":"order not found"}`), nil
				}
				return wireResponse(`{"algoId":12}`), nil
			})
			old := []Order{{ID: "12", Symbol: "BTCUSDT", Side: "sell", Type: "stop_loss", PositionSide: "net", Algo: true}}
			orders, err := c.ReplaceProtection(context.Background(), Position{Symbol: "BTCUSDT", Side: "long", Amount: "1", PositionSide: "net", MarginMode: "cross"}, old, "90", "110")
			want := []string{"STOP_MARKET", "TAKE_PROFIT_MARKET", "cancel"}
			if fail == "create" {
				want = want[:2]
			}
			if !reflect.DeepEqual(sequence, want) {
				t.Fatalf("sequence=%v want=%v", sequence, want)
			}
			if fail == "" {
				if err != nil || len(orders) != 2 {
					t.Fatalf("%+v %v", orders, err)
				}
			} else {
				var partial *PartialError
				if !errors.As(err, &partial) || len(orders) == 0 {
					t.Fatalf("partial result lost: %+v %v", orders, err)
				}
			}
		})
	}
}

func TestReplaceProtectionRejectsUnrelatedOrdersBeforeWriting(t *testing.T) {
	for _, old := range []Order{
		{ID: "1", Symbol: "BTCUSDT", Type: "limit"},
		{ID: "1", Symbol: "ETHUSDT", Type: "stop_loss", Algo: true},
		{ID: "1", Symbol: "BTCUSDT", Type: "stop_loss", Side: "buy", PositionSide: "short", Algo: true},
	} {
		c := wireClient(t, Binance, Perpetual, func(*http.Request) (*http.Response, error) {
			t.Fatal("unrelated replacement reached exchange")
			return nil, nil
		})
		if _, err := c.ReplaceProtection(context.Background(), Position{Symbol: "BTCUSDT", Side: "long", Amount: "1", PositionSide: "long"}, []Order{old}, "90", "110"); err == nil {
			t.Fatal(old)
		}
	}
}

func TestPersistedProtectionIDsReachEveryExit(t *testing.T) {
	var ids []string
	c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return wireResponse(positionFixture(Binance, "long", "net", "5")), nil
		}
		ids = append(ids, req.URL.Query().Get("clientAlgoId"))
		return wireResponse(fmt.Sprintf(`{"algoId":%d}`, len(ids))), nil
	})
	p := Position{Symbol: "BTCUSDT", Side: "long", Amount: "1", PositionSide: "net", MarginMode: "cross"}
	orders, err := c.ProtectWithClientIDs(context.Background(), p, "90", "110", "journalSL1", "journalTP1")
	if err != nil || !reflect.DeepEqual(ids, []string{"journalSL1", "journalTP1"}) || len(orders) != 2 || orders[0].Amount != "1" || orders[0].StopLoss != "90" || orders[1].TakeProfit != "110" || !orders[0].ReduceOnly {
		t.Fatalf("ids=%v orders=%+v err=%v", ids, orders, err)
	}
	if _, err := c.ProtectWithClientIDs(context.Background(), p, "90", "110", "same", "same"); err == nil {
		t.Fatal("duplicate protection ids accepted")
	}
}

func TestProtectiveQueriesRetainPositionSideAndBothTriggers(t *testing.T) {
	var row map[string]any
	_ = json.Unmarshal([]byte(`{"algoId":1,"symbol":"BTCUSDT","orderType":"STOP_MARKET","positionSide":"BOTH","reduceOnly":true,"triggerPrice":"90"}`), &row)
	b := binanceOrder(row, true)
	if b.PositionSide != "net" || !b.ReduceOnly || b.StopLoss != "90" {
		t.Fatal(b)
	}
	_ = json.Unmarshal([]byte(`{"algoId":"1","instId":"BTC-USDT-SWAP","posSide":"short","slTriggerPx":"110","tpTriggerPx":"90"}`), &row)
	o := okxOrder(row, true)
	if o.PositionSide != "short" || o.StopLoss != "110" || o.TakeProfit != "90" || o.Type != "tpsl" {
		t.Fatal(o)
	}
	_ = json.Unmarshal([]byte(`{"orderId":"1","symbol":"BTCUSDT","posSide":"long","qty":"1","stopLoss":"90","takeProfit":"110"}`), &row)
	u, err := utaOrder(row, "tpsl")
	if err != nil || u.PositionSide != "long" || u.StopLoss != "90" || u.TakeProfit != "110" {
		t.Fatalf("%+v %v", u, err)
	}
}

func TestAttachedOKXOCOExitsAreVisibleAfterEntryFill(t *testing.T) {
	seen := map[string]bool{}
	c := wireClient(t, OKX, Perpetual, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/v5/trade/orders-pending" {
			return wireResponse(envelope(OKX, `[]`)), nil
		}
		kind := req.URL.Query().Get("ordType")
		seen[kind] = true
		if kind == "oco" {
			return wireResponse(envelope(OKX, `[{"algoId":"oco1","instId":"BTC-USDT-SWAP","posSide":"net","side":"sell","ordType":"oco","slTriggerPx":"90","tpTriggerPx":"110","sz":"1"}]`)), nil
		}
		return wireResponse(envelope(OKX, `[]`)), nil
	})
	orders, err := c.Orders(context.Background(), "BTC-USDT-SWAP", false)
	if err != nil || !seen["oco"] || !seen["conditional"] || len(orders) != 1 || orders[0].StopLoss != "90" || orders[0].TakeProfit != "110" || orders[0].Type != "tpsl" {
		t.Fatalf("orders=%+v seen=%v err=%v", orders, seen, err)
	}
}

func TestCancellationNeverAcceptsAnotherOrderAcknowledgment(t *testing.T) {
	for _, ex := range []Exchange{Binance, OKX, Bitget} {
		c := wireClient(t, ex, Spot, func(*http.Request) (*http.Response, error) {
			data := `{"orderId":"another"}`
			if ex == OKX {
				data = `[{"ordId":"another","sCode":"0"}]`
			}
			return wireResponse(envelope(ex, data)), nil
		})
		symbol := "BTCUSDT"
		if ex == OKX {
			symbol = "BTC-USDT"
		}
		err := c.Cancel(context.Background(), Order{ID: "reviewed", Symbol: symbol})
		var unknown *UnknownOutcome
		if !errors.As(err, &unknown) {
			t.Fatalf("%s acknowledged unrelated cancel: %v", ex, err)
		}
	}
}

func TestBinanceMarketProtectionPreflightBlocksWrongSideBeforeEntry(t *testing.T) {
	for _, tc := range []struct{ side, sl, tp string }{
		{"buy", "110", ""}, {"buy", "", "90"}, {"sell", "90", ""}, {"sell", "", "110"}, {"buy", "100", ""},
	} {
		posts, quotes := 0, 0
		c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
			if req.Method == "POST" {
				posts++
				t.Fatal("wrong-side protection submitted entry")
			}
			if req.URL.Path != "/fapi/v1/premiumIndex" || req.URL.Query().Get("symbol") != "BTCUSDT" {
				t.Fatal(req.URL)
			}
			quotes++
			if req.URL.Host != "demo-fapi.binance.com" || req.Header.Get("X-MBX-APIKEY") != "" || req.URL.Query().Has("signature") || req.URL.Query().Has("timestamp") {
				t.Fatal("mark preflight used wrong host or private authentication")
			}
			return wireResponse(`{"symbol":"BTCUSDT","markPrice":"100"}`), nil
		})
		_, err := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: tc.side, Type: "market", Amount: "1"}, tc.sl, tc.tp)
		if err == nil || posts != 0 || quotes != 1 {
			t.Fatalf("case=%+v posts=%d quotes=%d err=%v", tc, posts, quotes, err)
		}
	}
}

func TestBinanceFailedMarkPreflightNeverSubmitsEntry(t *testing.T) {
	for _, body := range []string{`null`, `[]`, `{"symbol":"ETHUSDT","markPrice":"100"}`, `{"symbol":"BTCUSDT"}`, `{"symbol":"BTCUSDT","markPrice":"NaN"}`, `{"symbol":"BTCUSDT","markPrice":"0"}`, `{"symbol":"BTCUSDT","markPrice":"-1"}`, `{"symbol":"BTCUSDT","markPrice":"100"} trailing`} {
		c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
			if req.Method != "GET" {
				t.Fatal("entry submitted after failed mark preflight")
			}
			return wireResponse(body), nil
		})
		if _, err := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "1"}, "90", ""); err == nil {
			t.Fatalf("accepted invalid quote %s", body)
		}
	}
	for _, status := range []int{429, 500} {
		c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
			if req.Method != "GET" {
				t.Fatal("entry submitted after quote rejection")
			}
			r := wireResponse(`{}`)
			r.StatusCode = status
			return r, nil
		})
		if _, err := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "1"}, "90", ""); err == nil {
			t.Fatal("quote rejection ignored")
		}
	}
	c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" {
			t.Fatal("entry submitted after quote connection failure")
		}
		return nil, errors.New("connection unavailable")
	})
	if _, err := c.PlaceEntry(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "1"}, "90", ""); err == nil {
		t.Fatal("quote connection failure ignored")
	}
}

func TestBitgetClassicObservedNullOrderListsAreEmpty(t *testing.T) {
	for _, history := range []bool{false, true} {
		calls := 0
		c := wireClient(t, Bitget, Perpetual, func(req *http.Request) (*http.Response, error) {
			calls++
			data := `{"entrustedList":null,"endId":null}`
			if history && req.URL.Path == "/api/v2/mix/order/orders-history" {
				data = `{"entrustedList":[{"orderId":"normal11","symbol":"BTCUSDT","side":"buy","size":"1","state":"filled"}],"endId":"normal11"}`
			}
			if history && req.URL.Query().Get("planType") == "profit_loss" {
				data = `{"entrustedList":[{"orderId":"protect1","symbol":"BTCUSDT","planType":"profit_plan","posSide":"long","size":"1","triggerPrice":"110","planStatus":"executed"}],"endId":"protect1"}`
			}
			return wireResponse(envelope(Bitget, data)), nil
		})
		orders, err := c.Orders(context.Background(), "BTCUSDT", history)
		want := 0
		if history {
			want = 2
		}
		if err != nil || len(orders) != want || calls != 3 {
			t.Fatalf("history=%v orders=%+v calls=%d err=%v", history, orders, calls, err)
		}
	}
}

func TestBitgetNullOrderListExceptionDoesNotHideMalformedResponses(t *testing.T) {
	for _, v := range []any{nil, []any{}, map[string]any{}, map[string]any{"entrustedList": ""}, map[string]any{"entrustedList": map[string]any{}}, map[string]any{"entrustedList": []any{nil}}} {
		if _, err := bitgetOrderRows(v); err == nil {
			t.Fatalf("accepted malformed Bitget response %#v", v)
		}
	}
	for _, v := range []any{map[string]any{"entrustedList": nil}, map[string]any{"entrustedList": []any{}}} {
		rows, err := bitgetOrderRows(v)
		if err != nil || len(rows) != 0 {
			t.Fatalf("valid empty response rejected: %#v %v", v, err)
		}
	}
}

func TestBinanceProtectedEntryCannotReduceOrReverseOpposingNetPosition(t *testing.T) {
	for _, tc := range []struct{ side, amount, sl, tp string }{
		{"buy", "1", "90", "110"}, {"buy", "6", "90", "110"}, {"sell", "1", "110", "90"}, {"sell", "6", "110", "90"},
	} {
		for _, kind := range []string{"market", "limit"} {
			positionSide := "short"
			if tc.side == "sell" {
				positionSide = "long"
			}
			c := wireClient(t, Binance, Perpetual, func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" {
					t.Fatal("protected entry reduced or reversed an opposing net position")
				}
				if req.URL.Path == "/fapi/v1/premiumIndex" {
					return wireResponse(`{"symbol":"BTCUSDT","markPrice":"100"}`), nil
				}
				if req.URL.Path != "/fapi/v2/positionRisk" {
					t.Fatal(req.URL)
				}
				return wireResponse(positionFixture(Binance, positionSide, "net", "5")), nil
			})
			r := OrderRequest{Symbol: "BTCUSDT", Side: tc.side, Type: kind, Amount: tc.amount, PositionSide: "net"}
			if kind == "limit" {
				r.Price = "100"
			}
			if _, err := c.PlaceEntry(context.Background(), r, tc.sl, tc.tp); err == nil {
				t.Fatalf("accepted protected reduction/reversal %+v", r)
			}
		}
	}
}
