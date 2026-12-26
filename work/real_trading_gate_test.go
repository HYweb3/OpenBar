package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/trading"
)

// A Gate chart trades as the trading package's Gate symbol: perpetuals are
// normalized without Gate's underscore ("BTCUSDT"), spot pairs keep their
// native form ("BTC_USDT", "ETH_BTC"), which is what spot orders report back.
// Charts on other accounts map as their own venue expects.
func TestRealChartSymbolGate(t *testing.T) {
	gatePerp := trading.Config{Exchange: trading.Gate, Market: trading.Perpetual}
	gateSpot := trading.Config{Exchange: trading.Gate, Market: trading.Spot}
	for _, c := range []struct {
		cfg   trading.Config
		chart string
		want  string
	}{
		{gatePerp, "GATE:BTC_USDT.P", "BTCUSDT"},
		{gateSpot, "GATE:BTC_USDT", "BTC_USDT"},
		{gateSpot, "GATE:ETH_BTC", "ETH_BTC"},
		{gateSpot, "GATE:ETH_USD", "ETH_USD"},
		{gateSpot, "GATE:ETH_DAI", "ETH_DAI"},
		{gateSpot, "GATE:BTC_USD1", "BTC_USD1"},
		{gateSpot, "GATE:ETH_GUSD", "ETH_GUSD"},
		{gateSpot, "BTCUSDT", "BTC_USDT"},
		{gatePerp, "BTCUSDT.P", "BTCUSDT"},
		{gatePerp, "BYBIT:ETHUSDT.P", "ETHUSDT"},
		{trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, "GATE:BTC_USDT.P", "BTCUSDT"},
		{trading.Config{Exchange: trading.Binance, Market: trading.Spot}, "GATE:ETH_BTC", "ETHBTC"},
		{trading.Config{Exchange: trading.OKX, Market: trading.Perpetual}, "GATE:BTC_USDT.P", "BTC-USDT-SWAP"},
	} {
		got, err := realChartSymbol(c.cfg, c.chart)
		if err != nil || got != c.want {
			t.Fatalf("%s account on %s: %q, %v; want %q", c.cfg.Exchange, c.chart, got, err, c.want)
		}
	}
	if _, err := realChartSymbol(gatePerp, "GATE:BTC_USDT"); err == nil {
		t.Fatal("a perpetual account traded a spot chart")
	}
	if _, err := realChartSymbol(gateSpot, "GATE:BTC_USDT.P"); err == nil {
		t.Fatal("a spot account traded a perpetual chart")
	}
}

// A Gate pair's quote asset, however it is spelled, names the balance that
// funds the trade and the currency the amounts are shown in.
func TestRealQuoteGatePairs(t *testing.T) {
	for sym, want := range map[string]string{
		"BTC_USDT":  "USDT",
		"ETH_BTC":   "BTC",
		"ETH_USD":   "USD",
		"BTC_USD1":  "USD1",
		"ETH_GUSD":  "GUSD",
		"BTC_RLUSD": "RLUSD",
	} {
		a := testApp()
		a.realTrade.Symbol = sym
		if got := a.realQuote(); got != want {
			t.Fatalf("realQuote(%s) = %q, want %q", sym, got, want)
		}
	}
}

// gateOrderTransport answers a Gate spot account and records the order it
// was sent, so a chart order can be followed to the wire.
type gateOrderTransport struct {
	body string
}

func (t *gateOrderTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	reply := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	}
	u := r.URL.String()
	switch {
	case r.Method == "POST" && strings.Contains(u, "/api/v4/spot/orders"):
		b, _ := io.ReadAll(r.Body)
		t.body = string(b)
		var req map[string]any
		_ = json.Unmarshal(b, &req)
		text, _ := req["text"].(string)
		return reply(200, fmt.Sprintf(`{"id":"1","text":%q}`, text))
	case strings.Contains(u, "/api/v4/spot/tickers"):
		return reply(200, `[{"currency_pair":"ETH_BTC","last":"0.05"}]`)
	case strings.Contains(u, "/api/v4/spot/accounts"):
		return reply(200, `[{"currency":"ETH","available":"10","locked":"0"}]`)
	case strings.Contains(u, "/api/v4/spot/orders"):
		return reply(200, `[]`)
	}
	return reply(404, `{"label":"NOT_FOUND"}`)
}

// A Gate spot chart on a Gate account sends its native pair to the order
// endpoint: ETH_BTC stays ETH_BTC, not ETHBTC, and a pair quoted in another
// asset (ETH_USD) reaches Gate with that same pair.
func TestGateSpotChartOrderKeepsNativePair(t *testing.T) {
	for _, c := range []struct{ chart, pair, quote string }{
		{"GATE:ETH_BTC", "ETH_BTC", "BTC"},
		{"GATE:ETH_USD", "ETH_USD", "USD"},
		{"GATE:BTC_USD1", "BTC_USD1", "USD1"},
	} {
		t.Run(c.chart, func(t *testing.T) {
			a := testApp()
			a.set.DrawTools = false
			a.file = filepath.Join(t.TempDir(), "settings.json")
			a.open(c.chart, "1h")
			a.loading, a.bars = false, fakeBars(600, 3_600_000)
			transport := &gateOrderTransport{}
			a.bin.HTTP = &http.Client{Transport: transport}
			cfg := trading.Config{ID: "gate-spot", Name: "Gate 现货", Default: true, Exchange: trading.Gate, Market: trading.Spot, APIKey: "key", Secret: "secret"}
			a.trading.Profiles = []trading.Config{cfg}
			a.trading.Config = cfg
			a.toggleRealTrading()
			s := &a.realTrade
			if !s.On {
				t.Fatalf("live trading did not start: %q", s.Message)
			}
			s.Querying = false
			s.Kind, s.SizeMode, s.Amount, s.Price = "limit", "fixed", "0.01", "0.05"
			s.Updated = time.Now()
			s.Balances = []trading.Balance{{Asset: c.quote, Total: "10", Free: "10"}}
			a.spawn = func(fn func()) { fn() }
			a.post = func(fn func()) { fn() }

			tt := newTester(a, true)
			tt.Resize(1320, 820)
			tt.Frame()
			tt.Frame()
			click(t, tt, "买入")
			if s.Pending == nil {
				t.Fatalf("buy was not reviewed: %q", s.Message)
			}
			if s.Pending.Request.Symbol != c.pair {
				t.Fatalf("chart order symbol = %q, want %s", s.Pending.Request.Symbol, c.pair)
			}
			tt.Frame()
			click(t, tt, "确认提交真实交易")
			if s.Writing || s.Pending != nil {
				t.Fatalf("order not submitted: writing=%v pending=%v msg=%q", s.Writing, s.Pending != nil, s.Message)
			}
			if !strings.Contains(transport.body, `"currency_pair":"`+c.pair+`"`) {
				t.Fatalf("order body = %s, want currency_pair %s", transport.body, c.pair)
			}
			if flat := strings.ReplaceAll(c.pair, "_", ""); strings.Contains(transport.body, `"currency_pair":"`+flat+`"`) {
				t.Fatalf("order body sent %s: %s", flat, transport.body)
			}
		})
	}
}

// Up to v0.20.4 a Gate spot account's sizes and stops were kept by BTCUSDT.
// Kept by BTC_USDT now, they still come back: without them the size is half
// the balance.
func TestGateSpotKeepsItsOldPresets(t *testing.T) {
	a := testApp()
	a.set.RealSizePresets = map[string]realSizePreset{"gate|spot|BTCUSDT": {SizeMode: "fixed", Amount: "0.001"}}
	a.set.RealStopPresets = map[string]realStopPreset{"gate|spot|BTCUSDT": {SL: "40000", TP: "60000"}}
	cfg := trading.Config{ID: "g", Exchange: trading.Gate, Market: trading.Spot, APIKey: "key", Secret: "secret"}
	bind := func(chart string) {
		t.Helper()
		symbol, err := realChartSymbol(cfg, chart)
		if err != nil {
			t.Fatal(err)
		}
		a.bindRealIdentity(realIdentity{cfg, symbol, chart})
	}
	s := &a.realTrade
	bind("BTCUSDT")
	if s.SizeMode != "fixed" || s.Amount != "0.001" || s.SL != "40000" || s.TP != "60000" {
		t.Fatalf("size %s %q, stops %q %q", s.SizeMode, s.Amount, s.SL, s.TP)
	}
	// Changed since, the new ones are what comes back.
	s.Amount, s.SL = "0.002", ""
	bind("ETHUSDT")
	bind("GATE:BTC_USDT")
	if s.Amount != "0.002" || s.SL != "" {
		t.Fatalf("after a change: size %q, stop %q", s.Amount, s.SL)
	}
}

// A Gate perpetual's size is a count of contracts, 10 XRP or 10 million PEPE
// each, and the bar says so beside the size, whether its face is known.
func TestGatePerpetualSizeIsInContracts(t *testing.T) {
	for _, c := range []struct {
		chart  string
		market trading.Market
		want   string
	}{
		{"GATE:XRP_USDT.P", trading.Perpetual, "张"},
		{"GATE:PEPE_USDT.P", trading.Perpetual, "张"},
		{"GATE:XRP_USDT", trading.Spot, "基础币"},
	} {
		a := testApp()
		a.file = filepath.Join(t.TempDir(), "settings.json")
		a.open(c.chart, "1h")
		a.loading, a.bars = false, fakeBars(600, 3_600_000)
		cfg := trading.Config{ID: "g", Name: "Gate", Default: true, Exchange: trading.Gate, Market: c.market, APIKey: "key", Secret: "secret"}
		a.trading.Profiles, a.trading.Config = []trading.Config{cfg}, cfg
		a.toggleRealTrading()
		tt := newTester(a, true)
		tt.Resize(1320, 820)
		tt.Frame()
		tt.Frame()
		other := map[string]string{"张": "基础币", "基础币": "张"}[c.want]
		if !tt.HasText(c.want) || tt.HasText(other) {
			t.Errorf("%s: the size's unit is not %s", c.chart, c.want)
		}
	}
}

// Gate's perpetual fills are contracts of 0.0001 BTC, its spot ones coins.
func TestRealStatsCountGateContracts(t *testing.T) {
	for _, c := range []struct {
		market trading.Market
		symbol string
		want   float64
	}{
		{trading.Perpetual, "BTCUSDT", 1},
		{trading.Spot, "BTC_USDT", 10_000},
	} {
		orders := []trading.Order{
			{ID: "1", Symbol: c.symbol, Side: "buy", Filled: "10", AvgPrice: "50000", Status: "filled", Time: "1700000000000"},
			{ID: "2", Symbol: c.symbol, Side: "sell", Filled: "10", AvgPrice: "51000", Status: "filled", Time: "1700000001000"},
		}
		st := computeRealStats(trading.Config{Exchange: trading.Gate, Market: c.market}, orders, 100, 0)
		if math.Abs(st.RealizedPnL-c.want) > 1e-9 {
			t.Errorf("%s: made %v, want %v", c.market, st.RealizedPnL, c.want)
		}
	}
}
