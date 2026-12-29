package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"candle/market"
)

type historyTransport struct {
	mu    sync.Mutex
	asks  []url.Values
	reply func(*http.Request) (*http.Response, error)
}

func (f *historyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.asks = append(f.asks, r.URL.Query())
	f.mu.Unlock()
	return f.reply(r)
}

func (f *historyTransport) requests() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asks)
}

func historyBars(n int) []market.Bar {
	bars := make([]market.Bar, n)
	for i := range bars {
		bars[i] = market.Bar{T: 1_700_000_000_000 + int64(i)*60_000, O: float64(i + 1), H: float64(i + 3), L: float64(i), C: float64(i + 2), V: float64(i + 10)}
	}
	return bars
}

func historyResponse(r *http.Request, bars []market.Bar) (*http.Response, error) {
	rows := make([][]any, 0, len(bars))
	for _, b := range bars {
		rows = append(rows, []any{b.T, fmt.Sprint(b.O), fmt.Sprint(b.H), fmt.Sprint(b.L), fmt.Sprint(b.C), fmt.Sprint(b.V)})
	}
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

func historyData(bars []market.Bar, cap int) *historyTransport {
	return &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if cap > 0 {
			limit = min(limit, cap)
		}
		end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		stop := len(bars)
		if end > 0 {
			for stop > 0 && bars[stop-1].T > end {
				stop--
			}
		}
		return historyResponse(r, bars[max(0, stop-limit):stop])
	}}
}

func historyTestApp(t *testing.T, rt *historyTransport) (*application, *httptest.Server) {
	t.Helper()
	a := testApp()
	a.bin.HTTP = &http.Client{Transport: rt}
	main := make(chan func(), 32)
	done := make(chan struct{})
	a.post = func(fn func()) { main <- fn }
	go func() {
		defer close(done)
		for fn := range main {
			fn()
		}
	}()
	srv := httptest.NewServer(localAPIGuard(http.HandlerFunc(a.handleAPIHistory)))
	t.Cleanup(func() {
		srv.Close()
		if err := a.callMain(context.Background(), a.shutdown); err != nil {
			t.Error(err)
		}
		close(main)
		<-done
	})
	return a, srv
}

func getHistory(t *testing.T, srv *httptest.Server, query string) (apiHistoryResult, int, http.Header) {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + "/api/history?" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got apiHistoryResult
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got, resp.StatusCode, resp.Header
}

func checkHistoryBars(t *testing.T, got apiHistoryResult, want []market.Bar) {
	t.Helper()
	if got.Count != len(want) || len(got.Bars) != len(want) {
		t.Fatalf("count=%d bars=%d want=%d reason=%s error=%v", got.Count, len(got.Bars), len(want), got.Reason, got.Error)
	}
	for i, b := range want {
		if got.Bars[i] != (apiBar{T: b.T, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V}) {
			t.Fatalf("bar %d = %+v want %+v", i, got.Bars[i], b)
		}
	}
}

func TestAPIHistoryPagination(t *testing.T) {
	bars := historyBars(6505)
	rt := historyData(bars, 0)
	_, srv := historyTestApp(t, rt)
	first, status, _ := getHistory(t, srv, "limit=5000&interval=1m")
	if status != http.StatusOK || first.Error != nil || first.Reason != "limit" || first.NextEnd == nil || *first.NextEnd != bars[1505].T-1 {
		t.Fatalf("first page status=%d count=%d reason=%s next=%v error=%v", status, first.Count, first.Reason, first.NextEnd, first.Error)
	}
	checkHistoryBars(t, first, bars[1505:])
	second, status, _ := getHistory(t, srv, fmt.Sprintf("limit=5000&interval=1m&end=%d", *first.NextEnd))
	if status != http.StatusOK || second.Error != nil || second.Reason != "upstream_empty" {
		t.Fatalf("second page status=%d reason=%s error=%v", status, second.Reason, second.Error)
	}
	checkHistoryBars(t, second, bars[:1505])
	if second.NextEnd != nil || second.Bars[len(second.Bars)-1].T >= first.Bars[0].T {
		t.Fatal("pagination cursor or seam overlaps")
	}
	asks := rt.requests()
	if len(asks) != 8 || asks[0].Get("endTime") != "" {
		t.Fatalf("provider pages=%v", asks)
	}
	for i, q := range asks {
		n, _ := strconv.Atoi(q.Get("limit"))
		if n < 1 || n > 1000 {
			t.Fatalf("provider limit=%d", n)
		}
		if i > 1 {
			prev, _ := strconv.ParseInt(asks[i-1].Get("endTime"), 10, 64)
			end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
			if end >= prev {
				t.Fatalf("cursor did not decrease: %d >= %d", end, prev)
			}
		}
	}
}

func TestAPIHistoryInclusiveRangeAndSeams(t *testing.T) {
	bars := historyBars(30)
	for _, start := range []int64{bars[7].T, bars[7].T + 1} {
		t.Run(strconv.FormatInt(start, 10), func(t *testing.T) {
			rt := historyData(bars, 4)
			reply := rt.reply
			rt.reply = func(r *http.Request) (*http.Response, error) {
				resp, err := reply(r)
				if err != nil || r.URL.Query().Get("endTime") == "" {
					return resp, err
				}
				var rows [][]any
				_ = json.NewDecoder(resp.Body).Decode(&rows)
				_ = resp.Body.Close()
				end, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
				if len(rows) > 0 {
					rows = append(rows, rows[0], []any{end + 1, "1", "2", "0", "1", "10"})
					slices.Reverse(rows)
				}
				body, _ := json.Marshal(rows)
				resp.Body = io.NopCloser(bytes.NewReader(body))
				return resp, nil
			}
			_, srv := historyTestApp(t, rt)
			got, status, _ := getHistory(t, srv, fmt.Sprintf("interval=1m&limit=50&start=%d&end=%d", start, bars[23].T))
			if status != http.StatusOK || got.Error != nil || got.Reason != "start_reached" || got.End != bars[23].T || got.NextEnd != nil {
				t.Fatalf("status=%d reason=%s end=%d next=%v error=%v", status, got.Reason, got.End, got.NextEnd, got.Error)
			}
			first := 7
			if start > bars[7].T {
				first++
			}
			checkHistoryBars(t, got, bars[first:24])
		})
	}
	_, srv := historyTestApp(t, historyData(bars, 0))
	got, _, _ := getHistory(t, srv, fmt.Sprintf("start=%d&end=%d&limit=1", bars[9].T, bars[9].T))
	checkHistoryBars(t, got, bars[9:10])
	if got.NextEnd != nil || got.Reason != "start_reached" {
		t.Fatalf("single inclusive bar: %+v", got)
	}
}

func TestAPIHistoryDefaultsAndExplicitIdentity(t *testing.T) {
	bars := historyBars(250)
	rt := historyData(bars, 0)
	a, srv := historyTestApp(t, rt)
	before := time.Now().UnixMilli()
	got, status, _ := getHistory(t, srv, "")
	if status != http.StatusOK || got.Symbol != "BTCUSDT" || got.Interval != "1h" || got.Source != "Binance" || got.End < before || got.End > time.Now().UnixMilli() {
		t.Fatalf("default identity status=%d result=%+v", status, got)
	}
	checkHistoryBars(t, got, bars[50:])
	if rt.requests()[0].Get("limit") != "200" {
		t.Fatal("absent limit did not default to 200")
	}
	got, status, _ = getHistory(t, srv, "symbol=ETHUSDT&interval=4h&limit=2&end=0")
	if status != http.StatusOK || got.Symbol != "ETHUSDT" || got.Interval != "4h" || got.Source != "Binance" {
		t.Fatalf("explicit identity status=%d result=%+v", status, got)
	}
	checkHistoryBars(t, got, bars[248:])
	got, status, _ = getHistory(t, srv, "symbol=ETHUSDT&interval="+url.QueryEscape(intradayKey)+"&limit=2")
	if status != http.StatusOK || got.Interval != intradayKey {
		t.Fatalf("intraday identity status=%d result=%+v", status, got)
	}
	q := rt.requests()[2]
	if q.Get("interval") != "1m" || q.Get("symbol") != "ETHUSDT" || q.Get("endTime") != "" {
		t.Fatalf("explicit feed wrapper query=%v", q)
	}
	if err := a.callMain(context.Background(), func() {
		if a.activeCell().symbol != "BTCUSDT" || a.activeCell().interval != "1h" {
			t.Error("history changed active chart identity")
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAPIHistoryErrorsAndPartialData(t *testing.T) {
	bars := historyBars(5)
	for _, partial := range []bool{false, true} {
		t.Run(strconv.FormatBool(partial), func(t *testing.T) {
			var calls atomic.Int32
			rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 && partial {
					return historyResponse(r, bars[3:])
				}
				return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"7"}}, Body: io.NopCloser(strings.NewReader("slow down")), Request: r}, nil
			}}
			a, srv := historyTestApp(t, rt)
			got, status, headers := getHistory(t, srv, "symbol=ETHUSDT&interval=1m&limit=5")
			wantStatus := http.StatusTooManyRequests
			if partial {
				wantStatus = http.StatusOK
				checkHistoryBars(t, got, bars[3:])
				if got.NextEnd == nil || *got.NextEnd != bars[3].T-1 {
					t.Fatal("partial data lost its cursor")
				}
			}
			if status != wantStatus || got.Symbol != "ETHUSDT" || got.Interval != "1m" || got.Source != "Binance" || got.Error == nil || got.Error.Code != "upstream_error" || got.Error.UpstreamStatus != 429 || got.Error.RetryAfterMs != 60000 || !strings.Contains(got.Error.Message, "slow down") || headers.Get("Retry-After") != "60" {
				t.Fatalf("status=%d count=%d identity=%s/%s/%s error=%+v headers=%v", status, got.Count, got.Symbol, got.Interval, got.Source, got.Error, headers)
			}
			out, err := a.apiHistory(context.Background(), apiHistoryRequest{Symbol: "ETHUSDT", Interval: "1m", Limit: 5})
			var detail *apiHistoryError
			if !errors.As(err, &detail) || out.Error != detail || detail.Error() == "" || detail.UpstreamStatus != 429 {
				t.Fatalf("MCP error details were lost: result=%+v err=%v", out, err)
			}
		})
	}
}

func TestAPIHistoryCurrentPagePartialError(t *testing.T) {
	const body = `{"code":"00000","data":[["1700000000000","1","2","0.5","1.5","10"],["1700000060000","2","3","1","2.5","11"]]}`
	rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/history-candles") {
			return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"4"}}, Body: io.NopCloser(strings.NewReader("history unavailable")), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}}
	a, srv := historyTestApp(t, rt)
	dir := t.TempDir()
	if err := a.callMain(context.Background(), func() { a.icons.dir = dir }); err != nil {
		t.Fatal(err)
	}
	got, status, _ := getHistory(t, srv, "symbol=BITGET:BTCUSDT&interval=1m&limit=10")
	if status != http.StatusOK || got.Count != 2 || got.Error == nil || got.Error.UpstreamStatus != 429 || got.Error.RetryAfterMs != 60000 || got.Source != "Bitget" || got.Symbol != "BITGET:BTCUSDT" {
		t.Fatalf("current-page partial data status=%d result=%+v", status, got)
	}
	if got.Bars[0].T != 1_700_000_000_000 || got.Bars[1].T != 1_700_000_060_000 {
		t.Fatalf("current-page bars=%v", got.Bars)
	}
	if err := a.callMain(context.Background(), func() { a.bin.HTTP = &http.Client{Transport: rt} }); err != nil {
		t.Fatal(err)
	}
	out, err := a.apiHistory(context.Background(), apiHistoryRequest{Symbol: "BITGET:BTCUSDT", Interval: "1m", Limit: 10})
	if err == nil || out.Count != 2 || out.Error == nil || out.Error.UpstreamStatus != 429 {
		t.Fatalf("partial MCP output=%+v error=%v", out, err)
	}
}

func TestAPIHistoryEmptyAndNoProgress(t *testing.T) {
	bars := historyBars(4)
	for _, mode := range []string{"empty", "short_then_empty", "repeated", "out_of_range"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
				n := calls.Add(1)
				switch mode {
				case "empty":
					return historyResponse(r, nil)
				case "short_then_empty":
					if n == 1 {
						return historyResponse(r, bars[2:])
					}
					return historyResponse(r, nil)
				case "repeated":
					return historyResponse(r, bars[2:])
				default:
					return historyResponse(r, []market.Bar{{T: 1<<63 - 1, O: 1, H: 2, L: 0, C: 1, V: 10}})
				}
			}}
			_, srv := historyTestApp(t, rt)
			got, status, _ := getHistory(t, srv, "limit=10")
			switch mode {
			case "empty":
				if got.Count != 0 || got.Bars == nil || got.NextEnd != nil || got.Reason != "upstream_empty" || got.Error != nil || calls.Load() != 1 {
					t.Fatalf("empty result=%+v calls=%d", got, calls.Load())
				}
			case "short_then_empty":
				checkHistoryBars(t, got, bars[2:])
				if status != http.StatusOK || got.NextEnd != nil || got.Reason != "upstream_empty" || got.Error != nil || calls.Load() != 2 {
					t.Fatalf("short page status=%d reason=%s error=%v calls=%d", status, got.Reason, got.Error, calls.Load())
				}
			case "repeated":
				checkHistoryBars(t, got, bars[2:])
				if status != http.StatusOK || got.Reason != "no_progress" || got.Error == nil || calls.Load() != 2 {
					t.Fatalf("repeated page status=%d reason=%s error=%v calls=%d", status, got.Reason, got.Error, calls.Load())
				}
			default:
				if status != http.StatusBadGateway || got.Count != 0 || got.Reason != "no_progress" || got.Error == nil || calls.Load() != 1 {
					t.Fatalf("out-of-range page status=%d result=%+v calls=%d", status, got, calls.Load())
				}
			}
		})
	}
}

func TestAPIHistoryHTTPErrorOmitsRequestCredentials(t *testing.T) {
	const key = "fake-history-api-key"
	rt := &historyTransport{reply: func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection unavailable")
	}}
	a, srv := historyTestApp(t, rt)
	if err := a.callMain(context.Background(), func() {
		a.twelve.Key, a.twelve.HTTP = key, &http.Client{Transport: rt}
	}); err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Get(srv.URL + "/api/history?symbol=FX:EURUSD&interval=1h&limit=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var got apiHistoryResult
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway || got.Source != "Twelve Data" || got.Symbol != "FX:EURUSD" || got.Error == nil || !strings.Contains(got.Error.Message, "twelve data:") || !strings.Contains(got.Error.Message, "Get: connection unavailable") {
		t.Fatalf("HTTP failure lost provider or cause: status=%d result=%+v", resp.StatusCode, got)
	}
	if bytes.Contains(body, []byte(key)) || bytes.Contains(body, []byte("apikey=")) || bytes.Contains(body, []byte("api.twelvedata.com")) {
		t.Fatalf("HTTP failure exposed request credentials: %s", body)
	}
	if asks := rt.requests(); len(asks) != 1 || asks[0].Get("apikey") != key {
		t.Fatalf("test did not exercise an authenticated provider URL: %v", asks)
	}
}

func TestAPIHistoryInvalidQueries(t *testing.T) {
	rt := historyData(historyBars(5), 0)
	_, srv := historyTestApp(t, rt)
	for _, query := range []string{
		"unknown=1", "limit=", "limit=0", "limit=5001", "limit=-1", "limit=1.5", "limit=abc", "limit=9223372036854775808", "limit=2&limit=3",
		"start=-1", "end=-1", "start=abc", "end=1.5", "start=9223372036854775808", "start=2&end=1", "start=9223372036854775807", "start=1&start=2",
		"symbol=", "symbol=BTC%20USDT", "symbol=BTCUSDT&symbol=ETHUSDT", "interval=", "interval=garbage", "interval=1h&interval=1m", "interval=%201h", "end=%2B1", "end=1&end=2", "symbol=%00", "limit=%zz", "start=1;end=2",
	} {
		t.Run(query, func(t *testing.T) {
			got, status, _ := getHistory(t, srv, query)
			if status != http.StatusBadRequest || got.Error == nil || got.Error.Code != "invalid_params" || got.Source != "Binance" || got.Count != 0 || got.Bars == nil {
				t.Fatalf("query=%s status=%d result=%+v", query, status, got)
			}
		})
	}
	if len(rt.requests()) != 0 {
		t.Fatalf("invalid queries made provider requests: %v", rt.requests())
	}
	resp, err := srv.Client().Post(srv.URL+"/api/history", "application/json", strings.NewReader(`{"limit":1}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d", resp.StatusCode)
	}
	got, status, _ := getHistory(t, srv, "symbol=ETHUSDT&interval=4h&end=1700000000000&unknown=1")
	if status != http.StatusBadRequest || got.Symbol != "ETHUSDT" || got.Interval != "4h" || got.End != 1_700_000_000_000 || got.Source != "Binance" {
		t.Fatalf("invalid query lost its identity: status=%d result=%+v", status, got)
	}
}

func TestAPIHistoryTypedValidation(t *testing.T) {
	a := testApp()
	for _, req := range []apiHistoryRequest{
		{Limit: 0}, {Limit: -1}, {Limit: 5001}, {Limit: 1, Start: -1}, {Limit: 1, End: -1},
		{Limit: 1, Start: 2, End: 1}, {Limit: 1, Start: 1<<63 - 1}, {Limit: 1, Interval: "invalid"},
	} {
		out, err := a.apiHistory(context.Background(), req)
		var detail *apiHistoryError
		if !errors.As(err, &detail) || detail.Code != "invalid_params" || out.Error != detail || out.Source != "Binance" {
			t.Fatalf("request=%+v output=%+v error=%v", req, out, err)
		}
	}
	a.shutdown()
}

func TestAPIHistoryGetIgnoresBody(t *testing.T) {
	bars := historyBars(250)
	_, srv := historyTestApp(t, historyData(bars, 0))
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/history", strings.NewReader(`{"symbol":"ETHUSDT","limit":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got apiHistoryResult
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || got.Symbol != "BTCUSDT" || got.Count != 200 {
		t.Fatalf("GET body overrode query defaults: status=%d result=%+v", resp.StatusCode, got)
	}
}

func TestAPIHistoryCancellation(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(strconv.FormatBool(deadline), func(t *testing.T) {
			entered := make(chan struct{}, 1)
			rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
				entered <- struct{}{}
				<-r.Context().Done()
				return nil, r.Context().Err()
			}}
			a, _ := historyTestApp(t, rt)
			ctx, cancel := context.WithCancel(context.Background())
			want := context.Canceled
			if deadline {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
				want = context.DeadlineExceeded
			}
			defer cancel()
			done := make(chan struct{})
			var result apiHistoryResult
			var err error
			go func() {
				result, err = a.apiHistory(ctx, apiHistoryRequest{Symbol: "ETHUSDT", Interval: "1m", Limit: 10})
				close(done)
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("provider request did not start")
			}
			if !deadline {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("history ignored caller cancellation")
			}
			if !errors.Is(err, want) || result.Error == nil || result.Symbol != "ETHUSDT" || result.Interval != "1m" || result.Source != "Binance" {
				t.Fatalf("context result=%+v error=%v want=%v", result, err, want)
			}
		})
	}
	a, _ := historyTestApp(t, historyData(nil, 0))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := a.apiHistory(ctx, apiHistoryRequest{Limit: 200})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("already canceled context=%v", err)
	}
}

func TestAPIHistoryHTTPDeadlineAndPartialData(t *testing.T) {
	bars := historyBars(5)
	for _, partial := range []bool{false, true} {
		t.Run(strconv.FormatBool(partial), func(t *testing.T) {
			var calls atomic.Int32
			rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 && partial {
					return historyResponse(r, bars[3:])
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			}}
			a, _ := historyTestApp(t, rt)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			r := httptest.NewRequest(http.MethodGet, "/api/history?symbol=ETHUSDT&interval=1m&limit=5", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			a.handleAPIHistory(w, r)
			var got apiHistoryResult
			if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			wantStatus := http.StatusGatewayTimeout
			if partial {
				wantStatus = http.StatusOK
				checkHistoryBars(t, got, bars[3:])
			}
			if w.Code != wantStatus || got.Error == nil || got.Error.Code != "deadline_exceeded" || got.Symbol != "ETHUSDT" || got.Interval != "1m" || got.Source != "Binance" {
				t.Fatalf("HTTP deadline status=%d result=%+v", w.Code, got)
			}
		})
	}
}

func TestAPIHistoryPreservesChartAndReplay(t *testing.T) {
	a := testApp()
	a.replay = replayState{active: true, full: slices.Clone(a.bars), cut: 99, step: "1m"}
	a.bars = a.bars[:100]
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	beforeBars := slices.Clone(a.bars)
	beforeFull := slices.Clone(a.replay.full)
	beforeReplay := a.replay
	beforeSymbol, beforeInterval, beforeGen := a.symbol, a.interval, a.gen
	var beforeImage bytes.Buffer
	if err := png.Encode(&beforeImage, tt.Image()); err != nil {
		t.Fatal(err)
	}
	a.bin.HTTP = &http.Client{Transport: historyData(historyBars(2200), 0)}
	got, err := a.apiHistory(context.Background(), apiHistoryRequest{Symbol: "ETHUSDT", Interval: "1m", Limit: 1500})
	if err != nil || got.Count != 1500 {
		t.Fatalf("history count=%d error=%v", got.Count, err)
	}
	if !reflect.DeepEqual(a.bars, beforeBars) || !reflect.DeepEqual(a.replay.full, beforeFull) || !reflect.DeepEqual(a.replay, beforeReplay) || a.symbol != beforeSymbol || a.interval != beforeInterval || a.gen != beforeGen {
		t.Fatal("history changed chart or replay state")
	}
	tt.Frame()
	var afterImage bytes.Buffer
	if err := png.Encode(&afterImage, tt.Image()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeImage.Bytes(), afterImage.Bytes()) {
		t.Fatal("history changed the offscreen chart snapshot")
	}
	a.shutdown()
}

func TestAPIHistoryFreezesIdentityDuringFetch(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return historyResponse(r, historyBars(3))
	}}
	a, _ := historyTestApp(t, rt)
	done := make(chan struct{})
	var got apiHistoryResult
	var err error
	go func() {
		got, err = a.apiHistory(context.Background(), apiHistoryRequest{Limit: 3})
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not start")
	}
	mainCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := a.callMain(mainCtx, func() {
		a.activeCell().symbol, a.activeCell().interval = "ETHUSDT", intradayKey
	}); err != nil {
		close(release)
		t.Fatal("network I/O blocked the main thread", err)
	}
	close(release)
	<-done
	if err != nil || got.Symbol != "BTCUSDT" || got.Interval != "1h" || got.Source != "Binance" || rt.requests()[0].Get("symbol") != "BTCUSDT" || rt.requests()[0].Get("interval") != "1h" {
		t.Fatalf("identity changed during fetch: result=%+v error=%v asks=%v", got, err, rt.requests())
	}
}

func TestAPIHistoryCachedOlderPagesAndStrictLatest(t *testing.T) {
	bars := historyBars(2600)
	rt := historyData(bars, 0)
	a := testApp()
	a.icons.dir = t.TempDir()
	a.bin.HTTP = &http.Client{Transport: rt}
	req := apiHistoryRequest{Interval: "1m", Limit: 2000}
	first, err := a.apiHistory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	checkHistoryBars(t, first, bars[600:])
	second, err := a.apiHistory(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	checkHistoryBars(t, second, bars[600:])
	asks := rt.requests()
	if len(asks) != 3 || asks[2].Get("limit") != "3" || asks[2].Get("endTime") != "" {
		t.Fatalf("older pages were not reused: %v", asks)
	}
	rt.reply = func(r *http.Request) (*http.Response, error) { return nil, errors.New("provider unavailable") }
	third, err := a.apiHistory(context.Background(), req)
	if err == nil || third.Count != 0 || third.Error == nil || !strings.Contains(third.Error.Message, "provider unavailable") {
		t.Fatalf("latest request silently used stale cache: count=%d error=%v detail=%v", third.Count, err, third.Error)
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	if snapshot, ok := readKlineSnapshot(key.path(filepath.Join(a.icons.dir, "klines")), key); !ok || len(snapshot.Bars) < 2000 {
		t.Fatal("strict latest error changed the cached older history")
	}
	a.shutdown()
}

func TestAPIHistoryCancellationAfterCacheContention(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return historyResponse(r, historyBars(10))
	}}
	a, _ := historyTestApp(t, rt)
	dir := t.TempDir()
	if err := a.callMain(context.Background(), func() { a.icons.dir = dir }); err != nil {
		t.Fatal(err)
	}
	ownerDone := make(chan struct{})
	var ownerErr error
	go func() {
		_, ownerErr = a.apiHistory(context.Background(), apiHistoryRequest{Interval: "1m", Limit: 10})
		close(ownerDone)
	}()
	defer func() {
		unblock()
		<-ownerDone
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("cache owner did not start its provider request")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	waiterDone := make(chan struct{})
	var waiterErr error
	go func() {
		_, waiterErr = a.apiHistory(ctx, apiHistoryRequest{Interval: "1m", Limit: 10})
		close(waiterDone)
	}()
	select {
	case <-waiterDone:
	case <-time.After(2 * time.Second):
		unblock()
		<-waiterDone
		t.Fatal("history deadline stayed blocked on the cache mutex while its owner was fetching")
	}
	if !errors.Is(waiterErr, context.DeadlineExceeded) {
		t.Fatalf("cache contention lost caller deadline: %v", waiterErr)
	}
	select {
	case <-ownerDone:
		t.Fatal("cache owner finished before the waiting request timed out")
	default:
	}
	unblock()
	<-ownerDone
	if ownerErr != nil {
		t.Fatalf("cache owner failed: %v", ownerErr)
	}
}
