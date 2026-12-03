package market

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

func TestSupportsDepth(t *testing.T) {
	cases := []struct {
		name string
		sym  string
		want bool
	}{
		{"Binance Spot", "BTCUSDT", true},
		{"Binance Perp", "BTCUSDT.P", true},
		{"Bybit Spot", "BYBIT:ETHUSDT", true},
		{"Bybit Perp", "BYBIT:SOLUSDT.P", true},
		{"MEXC Spot", "MEXC:BTCUSDT", false},
		{"MEXC Perp", "MEXC:BTCUSDT.P", false},
		{"CME Futures", "CME:NQ", false},
		{"China Futures", "SHFE:au", false},
		{"China A-share SSE", "SSE:600795", false},
		{"China A-share SZSE", "SZSE:000001", false},
		{"Hong Kong Stock", "HKEX:00700", false},
		{"US Stock", "US:NVDA", false},
		{"Japan Stock", "TSE:7203", false},
		{"Korea Stock", "KRX:000660", false},
		{"Index CBOE", "CBOE:VIX", false},
		{"Index Nikkei", "TVC:NI225", false},
		{"Forex", "FX:EURUSD", false},
		{"Empty", "", false},
		{"Bare Perp Suffix", ".P", false},
		{"Bare Bybit Prefix", "BYBIT:", false},
		{"Bare Bybit Perp", "BYBIT:.P", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SupportsDepth(tc.sym); got != tc.want {
				t.Errorf("SupportsDepth(%q) = %v, want %v", tc.sym, got, tc.want)
			}
		})
	}
}

func TestParseBinanceDepth(t *testing.T) {
	raw := []byte(`{
		"lastUpdateId": 1027024,
		"bids": [
			["100.00", "2.5"],
			["101.00", "1.5"],
			["99.50", "0"],
			["-5.00", "3.0"],
			["bad", "1.0"],
			["100.50", "4.0"],
			["100.25"]
		],
		"asks": [
			["103.00", "3.0"],
			["102.00", "1.0"],
			["102.50", "2.0"],
			["104.00", "-1.0"],
			["105.00", "NaN"]
		]
	}`)
	ob, err := parseBinanceDepth("BTCUSDT", raw)
	if err != nil {
		t.Fatalf("parseBinanceDepth error: %v", err)
	}
	if ob.Symbol != "BTCUSDT" || ob.UpdatedAt <= 0 {
		t.Fatalf("unexpected header: sym=%q updatedAt=%d", ob.Symbol, ob.UpdatedAt)
	}
	wantBids := []DepthLevel{
		{Price: 101.00, Qty: 1.5, Total: 1.5},
		{Price: 100.50, Qty: 4.0, Total: 5.5},
		{Price: 100.00, Qty: 2.5, Total: 8.0},
	}
	if len(ob.Bids) != len(wantBids) {
		t.Fatalf("got %d bids %+v, want %d", len(ob.Bids), ob.Bids, len(wantBids))
	}
	for i, w := range wantBids {
		if ob.Bids[i] != w {
			t.Errorf("bid[%d] = %+v, want %+v", i, ob.Bids[i], w)
		}
	}
	wantAsks := []DepthLevel{
		{Price: 102.00, Qty: 1.0, Total: 1.0},
		{Price: 102.50, Qty: 2.0, Total: 3.0},
		{Price: 103.00, Qty: 3.0, Total: 6.0},
	}
	if len(ob.Asks) != len(wantAsks) {
		t.Fatalf("got %d asks %+v, want %d", len(ob.Asks), ob.Asks, len(wantAsks))
	}
	for i, w := range wantAsks {
		if ob.Asks[i] != w {
			t.Errorf("ask[%d] = %+v, want %+v", i, ob.Asks[i], w)
		}
	}

	if _, err := parseBinanceDepth("BTCUSDT", []byte(`{not-json`)); err == nil {
		t.Error("expected error on invalid JSON")
	}
	if _, err := parseBinanceDepth("BTCUSDT", []byte(`{"code":-1121,"msg":"Invalid symbol."}`)); err == nil {
		t.Error("expected error on Binance API error payload")
	}
}

func TestParseBybitDepth(t *testing.T) {
	raw := []byte(`{
		"retCode": 0,
		"retMsg": "OK",
		"result": {
			"s": "BTCUSDT",
			"b": [
				["65480.00", "2.0"],
				["65485.50", "1.25"],
				["65470.00", "0"],
				["bad", "1.0"]
			],
			"a": [
				["65500.00", "5.0"],
				["65490.00", "0.75"],
				["65495.00", "1.25"]
			],
			"ts": 1716863719031
		}
	}`)
	ob, err := parseBybitDepth("BYBIT:BTCUSDT", raw)
	if err != nil {
		t.Fatalf("parseBybitDepth error: %v", err)
	}
	if ob.Symbol != "BYBIT:BTCUSDT" || ob.UpdatedAt != 1716863719031 {
		t.Fatalf("unexpected header: sym=%q updatedAt=%d", ob.Symbol, ob.UpdatedAt)
	}
	if len(ob.Bids) != 2 || ob.Bids[0].Price != 65485.50 || ob.Bids[1].Price != 65480.00 || math.Abs(ob.Bids[1].Total-3.25) > 1e-9 {
		t.Fatalf("unexpected bids: %+v", ob.Bids)
	}
	if len(ob.Asks) != 3 || ob.Asks[0].Price != 65490.00 || ob.Asks[2].Price != 65500.00 || math.Abs(ob.Asks[2].Total-7.0) > 1e-9 {
		t.Fatalf("unexpected asks: %+v", ob.Asks)
	}

	if _, err := parseBybitDepth("BYBIT:BTCUSDT", []byte(`{"retCode":10001,"retMsg":"params error","result":{}}`)); err == nil {
		t.Error("expected error on non-zero Bybit retCode")
	}
	if _, err := parseBybitDepth("BYBIT:BTCUSDT", []byte(`not-json`)); err == nil {
		t.Error("expected error on invalid JSON")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestFetchDepth(t *testing.T) {
	// Unsupported symbols fail immediately without invoking HTTP.
	called := false
	noCallClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return nil, context.Canceled
	})}
	for _, sym := range []string{"US:NVDA", "CME:NQ", "SSE:600795", "FX:EURUSD", "MEXC:BTCUSDT"} {
		if _, err := FetchDepth(context.Background(), noCallClient, sym, 20); err == nil {
			t.Errorf("FetchDepth(%q): expected error for unsupported symbol", sym)
		}
	}
	if called {
		t.Fatal("HTTP client was called for unsupported symbol")
	}

	// Verify URL routing across all 4 supported venue types.
	cases := []struct {
		sym        string
		limit      int
		wantPrefix string
		wantQuery  []string
		body       string
	}{
		{
			sym:        "BTCUSDT",
			limit:      20,
			wantPrefix: binanceREST + "/api/v3/depth?",
			wantQuery:  []string{"symbol=BTCUSDT", "limit=20"},
			body:       `{"bids":[["80000","1.5"]],"asks":[["80010","2.5"]]}`,
		},
		{
			sym:        "ETHUSDT.P",
			limit:      15, // snapped to valid futures limit 20
			wantPrefix: perpREST + "/fapi/v1/depth?",
			wantQuery:  []string{"symbol=ETHUSDT", "limit=20"},
			body:       `{"bids":[["3000","10"]],"asks":[["3001","12"]]}`,
		},
		{
			sym:        "BYBIT:SOLUSDT",
			limit:      20,
			wantPrefix: bybitREST + "/v5/market/orderbook?",
			wantQuery:  []string{"category=spot", "symbol=SOLUSDT", "limit=20"},
			body:       `{"retCode":0,"result":{"b":[["180","5"]],"a":[["181","4"]],"ts":1700000000000}}`,
		},
		{
			sym:        "BYBIT:BTCUSDT.P",
			limit:      20,
			wantPrefix: bybitREST + "/v5/market/orderbook?",
			wantQuery:  []string{"category=linear", "symbol=BTCUSDT", "limit=20"},
			body:       `{"retCode":0,"result":{"b":[["80000","3"]],"a":[["80005","2"]],"ts":1700000000000}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.sym, func(t *testing.T) {
			var gotURL string
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				gotURL = req.URL.String()
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Body:       io.NopCloser(strings.NewReader(tc.body)),
					Header:     make(http.Header),
				}, nil
			})}
			ob, err := FetchDepth(context.Background(), client, tc.sym, tc.limit)
			if err != nil {
				t.Fatalf("FetchDepth(%q) error: %v", tc.sym, err)
			}
			if !strings.HasPrefix(gotURL, tc.wantPrefix) {
				t.Errorf("URL = %q, want prefix %q", gotURL, tc.wantPrefix)
			}
			for _, q := range tc.wantQuery {
				if !strings.Contains(gotURL, q) {
					t.Errorf("URL = %q, missing query param %q", gotURL, q)
				}
			}
			if ob.Symbol != tc.sym || len(ob.Bids) != 1 || len(ob.Asks) != 1 {
				t.Fatalf("unexpected parsed OrderBook: %+v", ob)
			}
		})
	}
}
