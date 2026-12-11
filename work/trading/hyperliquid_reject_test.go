package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Hyperliquid wraps a rejected order in an HTTP-200 envelope whose top-level
// "status" is "ok"; the real failure is under response.data.statuses[].error.
// The adapter must turn that into an APIError, never a successful order.
func TestHLOrderStatusParsesRejections(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"resting order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":9,"status":"new"}}]}}}`, false},
		{"filled order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"filled":{"oid":9,"totalSz":"0.01"}}]}}}`, false},
		{"rejected order", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Order price cannot be more than 95% away from the reference price"}]}}}`, true},
		{"insufficient margin", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`, true},
		{"cancel success string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["success"]}}}`, false},
		{"cancel waiting string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["waiting"]}}}`, false},
		{"cancel error string", `{"status":"ok","response":{"type":"cancel","data":{"statuses":["Order not found"]}}}`, true},
		{"no statuses wrapper", `{"status":"ok","response":{"type":"default"}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var env map[string]any
			dec := jsonDecoder(tc.body)
			if e := dec.Decode(&env); e != nil {
				t.Fatal(e)
			}
			err := hlOrderStatus(env)
			if tc.wantErr && err == nil {
				t.Fatalf("expected rejection error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

func TestHLPlaceRejectedOrderReturnsError(t *testing.T) {
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=meta": func(r *http.Request) (int, string) {
			return 200, `{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":50}]}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin"}]}}}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.001", Price: "23000", ClientID: "rejecttest123"})
	if e == nil {
		t.Fatal("a rejected order must not be reported as placed")
	}
	if _, ok := e.(*APIError); !ok {
		t.Fatalf("expected *APIError, got %T: %v", e, e)
	}
	if !strings.Contains(e.Error(), "Insufficient margin") {
		t.Fatalf("error must carry venue reason, got %v", e)
	}
}

// An API wallet signs actions but the venue keeps the account under its
// master address. A unified account keeps its spendable USDC in the spot
// state, with clearinghouseState's withdrawable at 0.
func TestHLAccountResolutionAndUnifiedBalance(t *testing.T) {
	const agent = "0x0000000000000000000000000000000000000001"
	const master = "0x0000000000000000000000000000000000000002"
	var asked []string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=userRole": func(r *http.Request) (int, string) {
			asked = append(asked, "userRole")
			return 200, `{"role":"agent","data":{"user":"` + master + `"}}`
		},
		"POST /info type=userAbstraction": func(r *http.Request) (int, string) {
			asked = append(asked, "userAbstraction")
			return 200, `"unifiedAccount"`
		},
		"POST /info type=spotClearinghouseState": func(r *http.Request) (int, string) {
			asked = append(asked, "spotClearinghouseState")
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), master) || strings.Contains(string(b), agent+`"}`) {
				t.Errorf("spot state queried for the wrong user: %s", b)
			}
			return 200, `{"balances":[{"coin":"USDC","token":0,"total":"11.74","hold":"2.78"}],"tokenToAvailableAfterMaintenance":[[0,"11.394094"]]}`
		},
		"POST /info type=userFills": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), master) {
				t.Errorf("fills queried for the wrong user: %s", b)
			}
			return 200, `[{"oid":7,"coin":"BTC","side":"A","sz":"0.0003","px":"46383","time":1796976691280}]`
		},
		"POST /info type=clearinghouseState": func(r *http.Request) (int, string) {
			return 200, `{"marginSummary":{"accountValue":"2.77"},"withdrawable":"0","assetPositions":[{"position":{"coin":"BTC","szi":"0.0003","entryPx":"46383.5","leverage":{"type":"cross","value":"20"}}}]}`
		},
		"POST /info type=allMids": func(r *http.Request) (int, string) {
			return 200, `{"BTC":"46390"}`
		},
	}
	c, e := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: agent, Secret: "012345678901234567890123456789012345678901234567890123456789abcd"}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if e != nil {
		t.Fatal(e)
	}
	bs, e := c.Balances(context.Background())
	if e != nil || len(bs) != 1 || bs[0].Asset != "USDC" || bs[0].Free != "11.394094" || bs[0].Locked != "2.78" || bs[0].Total != "11.74" {
		t.Fatalf("unified balance: %v %+v", e, bs)
	}
	if c.hlAccount != master {
		t.Fatalf("account = %s, want master %s", c.hlAccount, master)
	}
	hs, e := c.Orders(context.Background(), "BTCUSDT", true)
	if e != nil || len(hs) != 1 || hs[0].Side != "sell" || hs[0].Time != "1796976691280" || hs[0].Status != "filled" {
		t.Fatalf("fills: %v %+v", e, hs)
	}
	ps, e := c.Positions(context.Background(), "BTCUSDT")
	if e != nil || len(ps) != 1 || ps[0].MarkPrice != "46390" {
		t.Fatalf("positions: %v %+v", e, ps)
	}
	if len(asked) < 3 || asked[0] != "userRole" {
		t.Fatalf("queries = %v", asked)
	}
}

// Hyperliquid's BTC tick on the live venue is 1. A market order's aggressive
// buffer must be rounded onto it, or the venue rejects it as an invalid price
// even though the account has funds.
func TestHLWirePriceTick(t *testing.T) {
	cases := map[string]string{
		"46246.462": "46246",
		"59840.1":   "59840",
		"1430.37":   "1430.4",
		"56.7082":   "56.708",
		"0.0467234": "0.046723",
	}
	for in, want := range cases {
		got, e := hlWirePrice(in)
		if e != nil || got != want {
			t.Errorf("hlWirePrice(%s) = %s, %v; want %s", in, got, e, want)
		}
	}
	if _, e := hlWirePrice("0"); e == nil {
		t.Error("zero price accepted")
	}
}

// jsonDecoder keeps UseNumber so integers survive as json.Number, matching
// hlExchange's decoding path.
func jsonDecoder(body string) *json.Decoder {
	d := json.NewDecoder(io.NopCloser(strings.NewReader(body)))
	d.UseNumber()
	return d
}
