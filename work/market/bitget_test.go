package market

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBitgetExchangeOf(t *testing.T) {
	for id, want := range map[string]struct{ ex, feed, code string }{
		"BITGET:BTCUSDT":      {"Bitget", "market.Bitget", "BTCUSDT"},
		"BITGET:BTCUSDT.P":    {"Bitget", "market.Bitget", "BTCUSDT"},
		"BITGET:1000PEPEUSDT": {"Bitget", "market.Bitget", "1000PEPEUSDT"},
	} {
		ex, ok := ExchangeOf(id)
		feed := ex.Feed(nil, id)
		if !ok || ex.Name != want.ex || reflect.TypeOf(feed).String() != want.feed || Code(id) != want.code {
			t.Errorf("%s: %s %T %s, want %+v", id, ex.Name, feed, Code(id), want)
		}
	}
}

func TestBitgetGranularity(t *testing.T) {
	spot := map[string]string{"1m": "1min", "3m": "3min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "1h", "4h": "4h", "6h": "6h", "12h": "12h", "1d": "1day", "1w": "1week", "1M": "1M"}
	perp := map[string]string{"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1H", "4h": "4H", "6h": "6H", "12h": "12H", "1d": "1D", "1w": "1W", "1M": "1M"}
	for in, want := range spot {
		if got := bitgetGranularity(in, false); got != want {
			t.Errorf("spot %s = %s, want %s", in, got, want)
		}
	}
	for in, want := range perp {
		if got := bitgetGranularity(in, true); got != want {
			t.Errorf("perp %s = %s, want %s", in, got, want)
		}
	}
	// The supported sizes cover every interval OpenBar's chart offers: the
	// rest are grouped from them.
	for _, iv := range []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "12h", "1d", "1w", "1M"} {
		for _, p := range []bool{false, true} {
			if _, _, err := groupingOf(iv, bitgetLengths(p), UTCForTest); err != nil {
				t.Errorf("%v %s: %v", p, iv, err)
			}
		}
	}
}

func TestBitgetKlines(t *testing.T) {
	// Rows are newest first; the times are the bar opens in milliseconds.
	body := `{"code":"00000","msg":"success","data":[
		["1796655600000","3","4","2","3.5","10","35","35"],
		["1796652000000","2","3","1","2.5","20","50","50"],
		["1796648400000","1","2","0.5","1.5","30","45","45"]
	]}`
	var asked []string
	c := answers(&asked, "market/candles", body)
	got, err := (Bitget{HTTP: c}).Klines(context.Background(), "BITGET:BTCUSDT", "1h", 1796655600000, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []Bar{
		{T: 1796648400000, O: 1, H: 2, L: 0.5, C: 1.5, V: 30},
		{T: 1796652000000, O: 2, H: 3, L: 1, C: 2.5, V: 20},
		{T: 1796655600000, O: 3, H: 4, L: 2, C: 3.5, V: 10},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bars = %+v, want %+v", got, want)
	}
	u := asked[0]
	for _, part := range []string{"granularity=1h", "endTime=1796655600000", "symbol=BTCUSDT", "limit=3"} {
		if !contains(u, part) {
			t.Errorf("klines URL %q missing %q", u, part)
		}
	}
}

func TestBitgetKlinesPerp(t *testing.T) {
	body := `{"code":"00000","data":[["1796655600000","3","4","2","3.5","10","35"]]}`
	var asked []string
	c := answers(&asked, "candles", body)
	_, err := (Bitget{HTTP: c, Market: "USDT-FUTURES"}).Klines(context.Background(), "BITGET:BTCUSDT.P", "1h", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	u := asked[0]
	for _, part := range []string{"granularity=1H", "productType=USDT-FUTURES"} {
		if !contains(u, part) {
			t.Errorf("perp klines URL %q missing %q", u, part)
		}
	}
}

func TestBitgetSymbols(t *testing.T) {
	body := `{"code":"00000","data":[
		{"symbol":"BTCUSDT","baseCoin":"BTC","quoteCoin":"USDT","status":"online","pricePrecision":"2"},
		{"symbol":"BONUSUSDT","baseCoin":"BONUS","quoteCoin":"USDT","status":"offline","pricePrecision":"2"}
	]}`
	var asked []string
	c := answers(&asked, "spot/public/symbols", body)
	got, err := (Bitget{HTTP: c}).Symbols(context.Background(), "BITGET:BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	want := []Symbol{{Name: "BITGET:BTCUSDT", Base: "BTC", Quote: "USDT", Tick: 0.01}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("symbols = %+v, want %+v", got, want)
	}
	if _, err := (Bitget{HTTP: c}).Symbols(context.Background(), "BITGET:NOPEUSDT"); err == nil {
		t.Fatal("unknown symbol was accepted")
	}
}

func TestBitgetPerpSymbolsAndFunding(t *testing.T) {
	symbols := `{"code":"00000","data":[
		{"symbol":"BTCUSDT","baseCoin":"BTC","quoteCoin":"USDT","symbolStatus":"normal","symbolType":"perpetual","priceEndStep":"1"},
		{"symbol":"BTCUSD_250326","baseCoin":"BTC","quoteCoin":"USD","symbolStatus":"normal","symbolType":"futures","priceEndStep":"1"}
	]}`
	tickers := `{"code":"00000","data":[{"symbol":"BTCUSDT","open":"100","lastPr":"110","quoteVolume":"1000","markPrice":"109","fundingRate":"-0.0001"}]}`
	rates := `{"code":"00000","data":[{"symbol":"BTCUSDT","fundingRate":"0.0001","nextUpdate":"1796659200000"}]}`
	var asked []string
	c := answers(&asked, "market/contracts", symbols, "market/tickers", tickers, "current-fund-rate", rates)
	b := Bitget{HTTP: c, Market: "USDT-FUTURES"}
	syms, err := b.Symbols(context.Background(), "BITGET:BTCUSDT.P")
	if err != nil {
		t.Fatal(err)
	}
	want := []Symbol{{Name: "BITGET:BTCUSDT.P", Base: "BTC", Quote: "USDT", Tick: 0.1}}
	if !reflect.DeepEqual(syms, want) {
		t.Fatalf("perp symbols = %+v, want %+v", syms, want)
	}
	f, err := b.Funding(context.Background(), "BITGET:BTCUSDT.P")
	if err != nil {
		t.Fatal(err)
	}
	if f.Mark != 109 || f.Rate != 0.0001 || f.Next != 1796659200000 {
		t.Fatalf("funding = %+v", f)
	}
}

func TestBitgetTickers(t *testing.T) {
	body := `{"code":"00000","data":[
		{"symbol":"BTCUSDT","open":"100","lastPr":"110","quoteVolume":"1000"},
		{"symbol":"ZEROUSDT","open":"1","lastPr":"2","quoteVolume":"0"}
	]}`
	var asked []string
	c := answers(&asked, "spot/market/tickers", body)
	got, err := (Bitget{HTTP: c}).Tickers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "BITGET:BTCUSDT" || got[0].Open != 100 || got[0].Last != 110 || got[0].QuoteVolume != 1000 {
		t.Fatalf("tickers = %+v", got)
	}
}

func TestBitgetError(t *testing.T) {
	var asked []string
	c := answers(&asked, "spot/market/tickers", `{"code":"400172","msg":"bad parameter","data":null}`)
	if _, err := (Bitget{HTTP: c}).Tickers(context.Background()); err == nil {
		t.Fatal("an error answer was accepted")
	}
}

// helpers local to these tests, to keep market_test.go untouched.
var UTCForTest = time.UTC

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestBitgetCandleChannel(t *testing.T) {
	for in, want := range map[string]string{"1m": "candle1m", "1h": "candle1H", "4h": "candle4H", "1d": "candle1D", "1w": "candle1W"} {
		if got := candleChannel(in); got != want {
			t.Errorf("candleChannel(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestBitgetParseMessages(t *testing.T) {
	// A subscription ack: no data, must not be treated as a bar.
	m, err := parseBitgetMessage([]byte(`{"event":"subscribe","arg":{"instType":"SPOT","channel":"candle1H","instId":"BTCUSDT"}}`))
	if err != nil || m.Action != "" {
		t.Fatalf("ack: %+v %v", m, err)
	}
	// A candle push, newest row in an array.
	m, err = parseBitgetMessage([]byte(`{"action":"update","arg":{"channel":"candle1H","instId":"BTCUSDT"},"data":[["1796655600000","3","4","2","3.5","10","35"]],"ts":1796656356693}`))
	if err != nil {
		t.Fatal(err)
	}
	bar, at, err := parseBitgetCandle(m.Data)
	if err != nil || at != 1796655600000 || bar.C != 3.5 || bar.V != 10 {
		t.Fatalf("candle: %+v at=%d err=%v", bar, at, err)
	}
	// An error frame is surfaced.
	if _, err := parseBitgetMessage([]byte(`{"event":"error","code":30016,"msg":"Param error"}`)); err == nil {
		t.Fatal("an error frame was accepted")
	}
	// A ticker push may omit the symbol; the subscribed instId names it.
	m, err = parseBitgetMessage([]byte(`{"action":"snapshot","arg":{"channel":"ticker","instId":"BTCUSDT"},"data":[{"lastPr":"110","open24h":"100","quoteVolume":"1000"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tk, err := parseBitgetTickerEvent(m.Data, m.Arg.InstID)
	if err != nil || tk.Symbol != "BITGET:BTCUSDT" || tk.Open != 100 || tk.Last != 110 {
		t.Fatalf("ticker: %+v err=%v", tk, err)
	}
}
