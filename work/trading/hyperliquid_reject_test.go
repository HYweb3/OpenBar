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

// jsonDecoder keeps UseNumber so integers survive as json.Number, matching
// hlExchange's decoding path.
func jsonDecoder(body string) *json.Decoder {
	d := json.NewDecoder(io.NopCloser(strings.NewReader(body)))
	d.UseNumber()
	return d
}
