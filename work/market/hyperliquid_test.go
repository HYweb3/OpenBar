package market

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// hyperliquidFake answers /info by the request's "type": each reply is the
// JSON the public venue actually sends, shortened to two assets.
func hyperliquidFake(t *testing.T, asked *[]string) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		*asked = append(*asked, string(body))
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request %s: %v", body, err)
		}
		reply := ""
		switch req["type"] {
		case "candleSnapshot":
			reply = `[{"t":1796961600000,"T":1796965199999,"s":"BTC","i":"1h","o":"10","c":"12","h":"14","l":"9","v":"30","n":5},
			          {"t":1796965200000,"T":1796968799999,"s":"BTC","i":"1h","o":"12","c":"11","h":"13","l":"10","v":"20","n":4},
			          {"t":1796968800000,"T":1796972399999,"s":"BTC","i":"1h","o":"11","c":"15","h":"16","l":"10","v":"10","n":6}]`
		case "metaAndAssetCtxs":
			reply = `[{"universe":[{"szDecimals":5,"name":"BTC","maxLeverage":40},{"szDecimals":2,"name":"SOL","maxLeverage":20},{"szDecimals":0,"name":"DEAD","isDelisted":true}]},
			         [{"funding":"0.00001","prevDayPx":"46000","markPx":"47000","midPx":"46500","dayNtlVlm":"1000000"},
			          {"funding":"-0.00002","prevDayPx":"50","markPx":"55","midPx":"54","dayNtlVlm":"200000"},
			          {"funding":"0","prevDayPx":"1","markPx":"1","midPx":"1","dayNtlVlm":"1"}]]`
		case "fundingHistory":
			reply = `[{"coin":"BTC","fundingRate":"0.00001","time":1796965200000}]`
		default:
			t.Errorf("unexpected info type %v", req["type"])
			reply = `null`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}, Request: r}, nil
	})}
}

func TestHyperliquidExchangeOf(t *testing.T) {
	for _, id := range []string{"HYPERLIQUID:BTCUSDT.P", "HYPERLIQUID:ETHUSDT.P"} {
		ex, ok := ExchangeOf(id)
		feed := ex.Feed(nil, id)
		if !ok || ex.Name != "Hyperliquid" || reflect.TypeOf(feed).String() != "market.Hyperliquid" {
			t.Errorf("%s: %s %T", id, ex.Name, feed)
		}
	}
	if got := Code("HYPERLIQUID:BTCUSDT.P"); got != "BTCUSDT" {
		t.Errorf("Code = %q", got)
	}
	if got := (Hyperliquid{}).code("HYPERLIQUID:BTCUSDT.P"); got != "BTC" {
		t.Errorf("coin = %q", got)
	}
	if got := (Hyperliquid{}).id("BTC"); got != "HYPERLIQUID:BTCUSDT.P" {
		t.Errorf("id = %q", got)
	}
}

func TestHyperliquidKlines(t *testing.T) {
	var asked []string
	h := Hyperliquid{HTTP: hyperliquidFake(t, &asked)}
	got, err := h.Klines(context.Background(), "HYPERLIQUID:BTCUSDT.P", "1h", 1796965200000, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []Bar{
		{T: 1796961600000, O: 10, H: 14, L: 9, C: 12, V: 30},
		{T: 1796965200000, O: 12, H: 13, L: 10, C: 11, V: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bars = %+v, want %+v", got, want)
	}
	var req struct {
		Type string `json:"type"`
		Req  struct {
			Coin      string `json:"coin"`
			Interval  string `json:"interval"`
			StartTime int64  `json:"startTime"`
			EndTime   int64  `json:"endTime"`
		} `json:"req"`
	}
	if err := json.Unmarshal([]byte(asked[0]), &req); err != nil {
		t.Fatal(err)
	}
	if req.Type != "candleSnapshot" || req.Req.Coin != "BTC" || req.Req.Interval != "1h" || req.Req.EndTime != 1796965200001 {
		t.Fatalf("candle request %+v", req)
	}
	if req.Req.StartTime >= req.Req.EndTime {
		t.Errorf("start %d not before end %d", req.Req.StartTime, req.Req.EndTime)
	}
	// Every chart interval has either a native size or a coarser one it can
	// be grouped from (6h from 2h).
	for _, iv := range []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "12h", "1d", "1w", "1M"} {
		if _, _, err := groupingOf(iv, hyperliquidLengths(), UTCForTest); err != nil {
			t.Errorf("%s: %v", iv, err)
		}
	}
}

func TestHyperliquidSymbolsTickersFunding(t *testing.T) {
	var asked []string
	h := Hyperliquid{HTTP: hyperliquidFake(t, &asked)}
	syms, err := h.Symbols(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Symbol{
		{Name: "HYPERLIQUID:BTCUSDT.P", Base: "BTC", Quote: "USDT", Tick: 1},
		{Name: "HYPERLIQUID:SOLUSDT.P", Base: "SOL", Quote: "USDT", Tick: 0.001},
	}
	if !reflect.DeepEqual(syms, want) {
		t.Fatalf("symbols = %+v, want %+v", syms, want)
	}
	one, err := h.Symbols(context.Background(), "HYPERLIQUID:SOLUSDT.P")
	if err != nil || len(one) != 1 || one[0].Base != "SOL" {
		t.Fatalf("one symbol = %+v, %v", one, err)
	}
	if _, err := h.Symbols(context.Background(), "HYPERLIQUID:NOPEUSDT.P"); err == nil {
		t.Error("unknown symbol accepted")
	}
	ticks, err := h.Tickers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ticks) != 2 || ticks[0].Symbol != "HYPERLIQUID:BTCUSDT.P" || ticks[0].Open != 46000 || ticks[0].Last != 46500 || ticks[0].QuoteVolume != 1e6 {
		t.Fatalf("tickers = %+v", ticks)
	}
	if math.Abs(ticks[0].Change()-(46500.0/46000-1)) > 1e-9 {
		t.Errorf("change = %v", ticks[0].Change())
	}
	f, err := h.Funding(context.Background(), "HYPERLIQUID:BTCUSDT.P")
	if err != nil {
		t.Fatal(err)
	}
	if f.Mark != 47000 || math.Abs(f.Rate-0.00001) > 1e-9 || f.Next != 1796965200000+3600000 {
		t.Fatalf("funding = %+v", f)
	}
}

func TestHyperliquidTick(t *testing.T) {
	// Read off the venue's L2 books: BTC's step is 1, ETH's 0.1, SOL's 0.001
	// and DOGE's 0.000001. SzDecimals is a quantity step, not this.
	for px, want := range map[float64]float64{
		46229: 1, 1430.5: 0.1, 56.708: 0.001, 0.046722: 0.000001,
	} {
		if got := hyperliquidTick(px); math.Abs(got-want) > 1e-12 {
			t.Errorf("tick(%v) = %v, want %v", px, got, want)
		}
	}
}
