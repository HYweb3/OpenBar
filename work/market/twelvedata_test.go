package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTwelve stands in for Twelve Data's REST API: its time series, newest
// first, up to end_date and outputsize; its quotes, search and usage; its
// errors in the body, as Twelve Data sends them.
type fakeTwelve struct {
	series map[string][]Bar // by symbol, MIC and interval: "EUR/USD//1h", "SAP/XETR/1day"
	mu     sync.Mutex
	asked  []url.Values // each request's query, the path under "path"
}

func newFakeTwelve(t *testing.T, series map[string][]Bar) (*fakeTwelve, TwelveData) {
	f := &fakeTwelve{series: series}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, TwelveData{HTTP: srv.Client(), Base: srv.URL, Key: "good"}
}

func (f *fakeTwelve) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	q.Set("path", r.URL.Path)
	f.mu.Lock()
	f.asked = append(f.asked, q)
	f.mu.Unlock()
	switch q.Get("apikey") {
	case "good":
	case "spent": // as Twelve Data answers a key out of credits: 200, the error in the body
		fmt.Fprint(w, `{"code":429,"message":"You have run out of API credits for the current minute.","status":"error"}`)
		return
	case "basic":
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"code":403,"message":"This symbol is available starting with Pro plan","status":"error"}`)
		return
	default:
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"code":401,"message":"**apikey** parameter is incorrect or not specified.","status":"error"}`)
		return
	}
	switch r.URL.Path {
	case "/time_series":
		bars := f.series[q.Get("symbol")+"/"+q.Get("mic_code")+"/"+q.Get("interval")]
		if q.Get("timezone") != "UTC" {
			http.Error(w, "times in UTC only", http.StatusBadRequest)
			return
		}
		if e := q.Get("end_date"); e != "" {
			end, _ := time.Parse(time.DateTime, e)
			bars = slices.DeleteFunc(slices.Clone(bars), func(b Bar) bool { return b.T > end.UnixMilli() })
		}
		size, _ := strconv.Atoi(q.Get("outputsize"))
		bars = bars[max(len(bars)-size, 0):]
		if len(bars) == 0 {
			fmt.Fprint(w, `{"code":400,"message":"No data is available on the specified dates. Try setting different start/end dates.","status":"error"}`)
			return
		}
		daily := strings.HasSuffix(q.Get("interval"), "day")
		var values []map[string]string
		for i := len(bars) - 1; i >= 0; i-- { // newest first
			b := bars[i]
			at := time.UnixMilli(b.T).UTC().Format(time.DateTime)
			if daily {
				at = time.UnixMilli(b.T).UTC().Format(time.DateOnly)
			}
			v := map[string]string{"datetime": at, "open": fmt.Sprint(b.O), "high": fmt.Sprint(b.H), "low": fmt.Sprint(b.L), "close": fmt.Sprint(b.C)}
			if b.V > 0 {
				v["volume"] = fmt.Sprint(b.V)
			}
			values = append(values, v)
		}
		json.NewEncoder(w).Encode(map[string]any{"meta": map[string]string{"symbol": q.Get("symbol")}, "values": values, "status": "ok"})
	case "/quote":
		quote := func(sym string) map[string]string {
			return map[string]string{"symbol": sym, "close": map[string]string{"EUR/USD": "1.0850", "GBP/USD": "1.2700", "SAP": "242.5"}[sym],
				"previous_close": map[string]string{"EUR/USD": "1.0800", "GBP/USD": "1.2750", "SAP": "240"}[sym]}
		}
		syms := strings.Split(q.Get("symbol"), ",")
		if len(syms) == 1 {
			json.NewEncoder(w).Encode(quote(syms[0]))
			return
		}
		all := map[string]any{}
		for _, s := range syms {
			all[s] = quote(s)
		}
		json.NewEncoder(w).Encode(all)
	case "/symbol_search":
		fmt.Fprint(w, `{"data":[
			{"symbol":"SAP","instrument_name":"SAP SE","mic_code":"XETR"},
			{"symbol":"SAP","instrument_name":"SAP SE ADR","mic_code":"XNYS"},
			{"symbol":"BT.A","instrument_name":"BT Group plc","mic_code":"XLON"},
			{"symbol":"SAP","instrument_name":"SAP SE","mic_code":"XWBO"},
			{"symbol":"7203","instrument_name":"Toyota Motor Corp","mic_code":"XJPX"}],"status":"ok"}`)
	case "/api_usage":
		fmt.Fprint(w, `{"timestamp":"2026-12-19 09:00:00","current_usage":2,"plan_limit":8,"daily_usage":12,"plan_daily_limit":800,"plan_category":"basic"}`)
	}
}

func (f *fakeTwelve) took() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

func hourly(n int) []Bar {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var bars []Bar
	for i := range n {
		p := 1.08 + float64(i)/1e4
		bars = append(bars, Bar{T: start + int64(i)*3_600_000, O: p, H: p + 0.001, L: p - 0.001, C: p + 0.0005})
	}
	return bars
}

// Twelve Data is asked for the currency pairs and the markets Yahoo has
// late, by its own names: EUR/USD; SAP on XETR, BT.A on XLON (#136).
func TestTwelveSymbol(t *testing.T) {
	for id, want := range map[string][2]string{
		"FX:EURUSD": {"EUR/USD", ""}, "FX:USDJPY": {"USD/JPY", ""},
		"XETR:SAP": {"SAP", "XETR"}, "EURONEXT:MC": {"MC", "XPAR"}, "LSE:BT-A": {"BT.A", "XLON"}, "SIX:NESN": {"NESN", "XSWX"},
		"MIL:RACE": {"RACE", "XMIL"}, "BME:SAN": {"SAN", "XMAD"}, "XAMS:ASML": {"ASML", "XAMS"}, "BVB:TLV": {"TLV", "XBSE"},
		"XDUB:RYA": {"RYA", "XDUB"}, "XOSL:EQNR": {"EQNR", "XOSL"}, "ATHEX:ETE": {"ETE", "ASEX"},
		"TSE:7203": {"7203", "XJPX"}, "KRX:000660": {"000660", "XKRX"}, "BMFBOVESPA:PETR4": {"PETR4", "BVMF"},
	} {
		if sym, mic, ok := TwelveSymbol(id); !ok || sym != want[0] || mic != want[1] {
			t.Errorf("%s: %q %q %v, want %v", id, sym, mic, ok, want)
		}
	}
	for _, id := range []string{"CME:NQ", "US:AAPL", "TVC:SPX", "CBOE:VIX", "SSE:600795", "NSE:RELIANCE", "SHFE:au", "BTCUSDT", "BTCUSDT.P"} {
		if TwelveServes(id) {
			t.Errorf("Twelve Data asked for %s", id)
		}
	}
}

// The newest bars, the page before a time, none before the first; bars of
// a size Twelve Data has not made of its own; a day opening at its
// exchange's open.
func TestTwelveDataKlines(t *testing.T) {
	hours := hourly(300)
	minutes := hourly(9)
	for i := range minutes {
		minutes[i].T = hours[0].T + int64(i)*60_000
	}
	days := []Bar{{T: time.Date(2026, 1, 13, 0, 0, 0, 0, time.UTC).UnixMilli(), O: 240, H: 243, L: 239, C: 242, V: 1e6}, {T: time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC).UnixMilli(), O: 242, H: 244, L: 241, C: 243, V: 2e6}}
	f, td := newFakeTwelve(t, map[string][]Bar{"EUR/USD//1h": hours, "EUR/USD//1min": minutes, "SAP/XETR/1day": days})
	ctx := t.Context()

	got, err := td.Klines(ctx, "FX:EURUSD", "1h", 0, 10)
	if err != nil || len(got) != 10 || got[9] != hours[299] || got[0] != hours[290] {
		t.Fatalf("newest: %v %v", got, err)
	}
	q := f.took()[0]
	if q.Get("path") != "/time_series" || q.Get("symbol") != "EUR/USD" || q.Get("interval") != "1h" || q.Get("outputsize") != "10" || q.Get("apikey") != "good" || q.Has("mic_code") {
		t.Fatalf("asked %v", q)
	}
	got, err = td.Klines(ctx, "FX:EURUSD", "1h", hours[20].T, 5)
	if err != nil || len(got) != 5 || got[4] != hours[20] || got[0] != hours[16] {
		t.Fatalf("up to bar 20: %v %v", got, err)
	}
	if got, err := td.Klines(ctx, "FX:EURUSD", "1h", hours[0].T-1, 5); err != nil || len(got) != 0 {
		t.Fatalf("before the first: %v %v", got, err)
	}

	threes, err := td.Klines(ctx, "FX:EURUSD", "3m", 0, 3)
	if err != nil || len(threes) != 3 || threes[0].T != minutes[0].T || threes[0].C != minutes[2].C || threes[2].T != minutes[6].T {
		t.Fatalf("3 minutes of 1: %v %v", threes, err)
	}

	f.took()
	sap, err := td.Klines(ctx, "XETR:SAP", "1d", 0, 5)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	if err != nil || len(sap) != 2 || sap[1].T != time.Date(2026, 1, 14, 9, 0, 0, 0, berlin).UnixMilli() || sap[1].C != 243 || sap[1].V != 2e6 {
		t.Fatalf("SAP's days: %v %v", sap, err)
	}
	if q := f.took()[0]; q.Get("symbol") != "SAP" || q.Get("mic_code") != "XETR" || q.Get("interval") != "1day" {
		t.Fatalf("asked %v", q)
	}
}

// A key Twelve Data does not know, one out of credits, one whose plan lacks
// the market: each says so; no key asks nothing.
func TestTwelveDataErrors(t *testing.T) {
	f, td := newFakeTwelve(t, nil)
	for key, want := range map[string]error{"wrong": ErrTwelveKey, "spent": ErrTwelveCredits, "basic": ErrTwelvePlan} {
		td.Key = key
		if _, err := td.Klines(t.Context(), "XETR:SAP", "1h", 0, 10); !errors.Is(err, want) {
			t.Errorf("key %q: %v, want %v", key, err, want)
		}
	}
	f.took()
	td.Key = " "
	if _, err := td.Klines(t.Context(), "FX:EURUSD", "1h", 0, 10); !errors.Is(err, ErrTwelveKey) || len(f.took()) != 0 {
		t.Fatalf("no key: %v", err)
	}
	td.Key = "good"
	if _, err := td.Klines(t.Context(), "CME:NQ", "1h", 0, 10); err == nil {
		t.Fatal("bars of a market Twelve Data is not asked for")
	}
}

// Prices from /quote, moving from the close before: the pairs in one
// request, a share in its own with its MIC; the search's finds by
// OpenBar's names; a key's usage; the newest bar polled.
func TestTwelveDataQuotesSearchUsageStream(t *testing.T) {
	f, td := newFakeTwelve(t, map[string][]Bar{"EUR/USD//1h": hourly(5)})
	got, err := td.Quotes(t.Context(), []string{"FX:EURUSD", "FX:GBPUSD", "XETR:SAP", "CME:NQ"})
	want := []Ticker{{Symbol: "FX:EURUSD", Last: 1.085, Open: 1.08}, {Symbol: "FX:GBPUSD", Last: 1.27, Open: 1.275}, {Symbol: "XETR:SAP", Last: 242.5, Open: 240}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("quotes %v %v", got, err)
	}
	if asked := f.took(); len(asked) != 2 || asked[0].Get("mic_code") != "XETR" || asked[1].Get("symbol") != "EUR/USD,GBP/USD" {
		t.Fatalf("asked %v", asked)
	}

	found, err := td.Search(t.Context(), "sap")
	var ids []string
	for _, in := range found {
		ids = append(ids, in.ID)
	}
	if err != nil || !slices.Equal(ids, []string{"XETR:SAP", "US:SAP", "LSE:BT-A", "TSE:7203"}) || found[2].Name != "BT Group plc" || found[0].Name != "思爱普" {
		t.Fatalf("found %v %+v %v", ids, found, err)
	}

	u, err := td.Usage(t.Context())
	if err != nil || u != (TwelveUsage{Plan: "basic", Used: 2, Limit: 8, UsedToday: 12, DayLimit: 800}) {
		t.Fatalf("usage %+v %v", u, err)
	}

	td.Every = 10 * time.Millisecond
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	bars := make(chan Bar, 16)
	go td.Stream(ctx, "FX:EURUSD", "1h", func(b Bar, _ bool, _ int64) { bars <- b })
	newest := hourly(5)[4]
	for range 4 {
		select {
		case b := <-bars:
			if b == newest {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no bar streamed")
		}
	}
	t.Fatal("the newest bar never streamed")
}
