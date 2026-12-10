package market

import (
	"context"
	"fmt"
	"io"
	"net/http"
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
	// The utc variants open at 00:00 UTC, unlike 1day/1D which open at
	// 16:00 UTC (Beijing midnight).
	spot := map[string]string{"1m": "1min", "3m": "3min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "1h", "4h": "4h", "6h": "6Hutc", "12h": "12Hutc", "1d": "1Dutc", "1w": "1Wutc", "1M": "1Mutc"}
	perp := map[string]string{"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "1h": "1H", "4h": "4H", "6h": "6Hutc", "12h": "12Hutc", "1d": "1Dutc", "1w": "1Wutc", "1M": "1Mutc"}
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
	// The v2 candles endpoint returns rows oldest first; the times are the
	// bar opens in milliseconds, as in Binance's answer.
	body := `{"code":"00000","msg":"success","data":[
		["1796648400000","1","2","0.5","1.5","30","45","45"],
		["1796652000000","2","3","1","2.5","20","50","50"],
		["1796655600000","3","4","2","3.5","10","35","35"]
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

// /candles may return fewer bars than asked on long intervals (e.g. 4h gives
// ~540 of 1000). The initial load must top up from history so the app does
// not treat a short answer as "reached the start" and stop scrolling.
func TestBitgetKlinesInitialTopsUpFromHistory(t *testing.T) {
	ctx := context.Background()
	const iv = 4 * 3600_000
	recent := []string{`["1796652000000","2","3","1","2.5","20"]`, `["1796655600000","3","4","2","3.5","10"]`}
	older := []string{`["1796644800000","1","2","0.5","1.5","30"]`}
	var asked []string
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		u := r.URL.String()
		asked = append(asked, u)
		var rows []string
		if strings.Contains(u, "history-candles") {
			rows = older
		} else {
			rows = recent
		}
		body := `{"code":"00000","data":[` + strings.Join(rows, ",") + `]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	got, err := (Bitget{HTTP: c, Market: "USDT-FUTURES"}).Klines(ctx, "BITGET:BTCUSDT.P", "4h", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("initial bars = %d, want 3 (2 recent + 1 history)", len(got))
	}
	if got[0].T != 1796644800000 || got[2].T != 1796655600000 {
		t.Fatalf("bars not oldest-first with history in front: %+v", got)
	}
	if !strings.Contains(asked[1], "history-candles") {
		t.Fatalf("initial top-up did not call history: %v", asked)
	}
}

// Older than about 30 days /candles answers nothing: the history endpoint
// serves those bars on both product lines.
func TestBitgetHistoryKlines(t *testing.T) {
	old := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	body := fmt.Sprintf(`{"code":"00000","data":[["%d","1","2","0.5","1.5","30"]]}`, old)
	for _, tc := range []struct {
		perp       bool
		path, gran string
		symbol     string
	}{
		{false, "/spot/market/history-candles", "1h", "BITGET:BTCUSDT"},
		{true, "/mix/market/history-candles", "1H", "BITGET:BTCUSDT.P"},
	} {
		var asked []string
		c := answers(&asked, "history-candles", body, "candles", `{"code":"00000","data":[]}`)
		b := Bitget{HTTP: c}
		if tc.perp {
			b.Market = "USDT-FUTURES"
		}
		got, err := b.Klines(context.Background(), tc.symbol, "1h", old, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].T != old || got[0].C != 1.5 {
			t.Fatalf("%s: history bars = %+v", tc.symbol, got)
		}
		if len(asked) == 0 {
			t.Fatalf("%s: no request", tc.symbol)
		}
		u := asked[0]
		for _, part := range []string{tc.path, "granularity=" + tc.gran, "endTime=" + fmt.Sprint(old), "startTime=", "limit=3"} {
			if !contains(u, part) {
				t.Errorf("%s history URL %q missing %q", tc.symbol, u, part)
			}
		}
	}
}

// loadOlder asks for 1000 bars, but /history-candles caps its limit at 200.
// The feed must page until it has them all, oldest first, and stop if a page
// comes back empty or the endpoint repeats a page (ignores endTime).
func TestBitgetHistoryKlinesPaging(t *testing.T) {
	const iv = 3600_000
	ctx := context.Background()
	oldest := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	// Serve one fixed, contiguous history grid so paging can be asserted.
	// Each request answers the page ending at its asked endTime: 200, then
	// 200, then 100 for a limit of 500. Bars open every iv, oldest first.
	var asked []string
	page := 0
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		u := r.URL.String()
		asked = append(asked, u)
		if !strings.Contains(u, "history-candles") {
			t.Fatalf("paged request went to %s, want history-candles", u)
		}
		limit := 200
		if v := r.URL.Query().Get("limit"); v != "" {
			fmt.Sscan(v, &limit)
		}
		if limit > 200 {
			t.Errorf("page limit %d exceeds Bitget's 200 cap: %s", limit, u)
		}
		var end int64
		fmt.Sscan(r.URL.Query().Get("endTime"), &end)
		sizes := []int{200, 200, 100}
		n := sizes[page]
		page++
		// All bars are on the same grid anchored at 'oldest'; hand back the
		// n most recent ones not opening after end, oldest first.
		last := (end - oldest) / iv
		var rows []string
		for k := last - int64(n) + 1; k <= last; k++ {
			tm := oldest + k*iv
			rows = append(rows, fmt.Sprintf(`["%d","1","2","0.5","1.5","10"]`, tm))
		}
		body := `{"code":"00000","data":[` + strings.Join(rows, ",") + `]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	got, err := (Bitget{HTTP: c}).Klines(ctx, "BITGET:BTCUSDT", "1h", oldest+500*iv, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 500 {
		t.Fatalf("paged bars = %d, want 500", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].T != got[i-1].T+iv {
			t.Fatalf("bars not contiguous/oldest-first at %d: %d then %d", i, got[i-1].T, got[i].T)
		}
	}
	if len(asked) != 3 {
		t.Fatalf("asked %d pages, want 3: %v", len(asked), asked)
	}
	// times near 2026-01-01 are older than 30 days, so all went to history.
	for i, u := range asked {
		if !strings.Contains(u, "startTime=") || !strings.Contains(u, "endTime=") {
			t.Errorf("page %d missing time bounds: %s", i, u)
		}
		if !strings.Contains(u, fmt.Sprintf("limit=%d", []int{200, 200, 100}[i])) {
			t.Errorf("page %d wrong limit: %s", i, u)
		}
	}
}

// Long intervals (daily, weekly) must cap the startTime..endTime window:
// Bitget rejects spans over ~90 days with 40017. A naive (n+2)-bars window
// is 202+ days for 1d and would never load any earlier bars.
func TestBitgetHistoryKlinesCapsWindowForDaily(t *testing.T) {
	const day = 86400_000
	ctx := context.Background()
	oldest := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var asked []string
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		u := r.URL.String()
		asked = append(asked, u)
		var end, start int64
		fmt.Sscan(r.URL.Query().Get("endTime"), &end)
		fmt.Sscan(r.URL.Query().Get("startTime"), &start)
		if span := end - start; span > bitgetHistoryWindow.Milliseconds() {
			t.Errorf("span %dms exceeds Bitget's ~90d cap (%dms): %s", span, bitgetHistoryWindow.Milliseconds(), u)
		}
		// Answer with one day per day of the window, oldest first, capped
		// by the page limit so paging must issue more than one request.
		limit := 200
		fmt.Sscan(r.URL.Query().Get("limit"), &limit)
		n := int((end - start) / day)
		if n > limit {
			n = limit
		}
		if n < 1 {
			n = 1
		}
		var rows []string
		for k := n - 1; k >= 0; k-- {
			tm := end - int64(k)*day
			rows = append(rows, fmt.Sprintf(`["%d","1","2","0.5","1.5","10"]`, tm))
		}
		body := `{"code":"00000","data":[` + strings.Join(rows, ",") + `]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	got, err := (Bitget{HTTP: c}).Klines(ctx, "BITGET:BTCUSDT.P", "1d", oldest+150*day, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 {
		t.Fatalf("daily paged bars = %d, want 100", len(got))
	}
	if len(asked) < 2 {
		t.Fatalf("daily window capped, so paging needs >1 request; got %d: %v", len(asked), asked)
	}
}

// A page that ignores endTime (repeats its oldest bar) must end paging
// instead of prepending the same bars forever.
func TestBitgetHistoryKlinesRepeatedPage(t *testing.T) {
	const iv = 3600_000
	oldest := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var asked []string
	c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		u := r.URL.String()
		asked = append(asked, u)
		// Always answer the same 200 bars regardless of endTime.
		var rows []string
		for i := 199; i >= 0; i-- {
			tm := oldest + int64(i)*iv
			rows = append(rows, fmt.Sprintf(`["%d","1","2","0.5","1.5","10"]`, tm))
		}
		body := `{"code":"00000","data":[` + strings.Join(rows, ",") + `]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	got, err := (Bitget{HTTP: c}).Klines(context.Background(), "BITGET:BTCUSDT", "1h", oldest+1000*iv, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 200 {
		t.Fatalf("repeated page gave %d bars, want 200", len(got))
	}
	if len(asked) != 2 {
		t.Fatalf("asked %d times on repeat, want 2", len(asked))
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
	for in, want := range map[string]string{"1m": "candle1m", "1h": "candle1H", "4h": "candle4H", "6h": "candle6Hutc", "12h": "candle12Hutc", "1d": "candle1Dutc", "1w": "candle1Wutc", "1M": "candle1Mutc"} {
		if got := candleChannel(in); got != want {
			t.Errorf("candleChannel(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestBitgetPingIsText(t *testing.T) {
	if bitgetPing != "ping" {
		t.Fatalf("bitget ping = %q, want plain text ping", bitgetPing)
	}
}

func TestBitgetParseMessages(t *testing.T) {
	// A subscription ack: no data, must not be treated as a bar.
	m, err := parseBitgetMessage([]byte(`{"event":"subscribe","arg":{"instType":"SPOT","channel":"candle1H","instId":"BTCUSDT"}}`))
	if err != nil || m.Action != "" {
		t.Fatalf("ack: %+v %v", m, err)
	}
	// A text pong answers the text ping; it must not reach the JSON parser.
	m, err = parseBitgetMessage([]byte("pong"))
	if err != nil || m.Action != "" {
		t.Fatalf("pong: %+v %v", m, err)
	}
	// A candle push may carry two rows; every row is a bar update.
	m, err = parseBitgetMessage([]byte(`{"action":"update","arg":{"channel":"candle1m","instId":"BTCUSDT"},"data":[["1796655600000","3","4","2","3.5","10","35"],["1796655660000","3.5","4.5","3","4","12","37"]],"ts":1796656356693}`))
	if err != nil {
		t.Fatal(err)
	}
	bars, times, err := parseBitgetCandles(m.Data)
	if err != nil || len(bars) != 2 || times[1] != 1796655660000 || bars[0].C != 3.5 || bars[1].C != 4 {
		t.Fatalf("candles: %+v %v err=%v", bars, times, err)
	}
	bar, at, err := parseBitgetCandle(m.Data)
	if err != nil || at != 1796655660000 || bar.C != 4 || bar.V != 12 {
		t.Fatalf("newest candle: %+v at=%d err=%v", bar, at, err)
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
	tk, err := (Bitget{}).parseBitgetTickerEvent(m.Data, m.Arg.InstID)
	if err != nil || tk.Symbol != "BITGET:BTCUSDT" || tk.Open != 100 || tk.Last != 110 {
		t.Fatalf("spot ticker: %+v err=%v", tk, err)
	}
	// A perpetual's pushed ticker must keep its .P so it matches the name
	// the watchlist and top tabs quote by; otherwise prices stay blank.
	tk, err = (Bitget{Market: "USDT-FUTURES"}).parseBitgetTickerEvent(m.Data, m.Arg.InstID)
	if err != nil || tk.Symbol != "BITGET:BTCUSDT.P" || tk.Last != 110 {
		t.Fatalf("perp ticker: %+v err=%v", tk, err)
	}
}
