package trading

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// failingBody returns a read error on Read, simulating a body that could not
// be drained because the caller's context was cancelled mid-stream.
type failingBody struct{ err error }

func (f failingBody) Read([]byte) (int, error) { return 0, f.err }
func (f failingBody) Close() error             { return nil }

// flakyInfoTransport counts userFills calls and drives them from a handler;
// every other /info type is served with a trivial empty array.
type flakyInfoTransport struct {
	fills atomic.Int32
	fn    func(call int, req *http.Request) (*http.Response, error)
}

func (f *flakyInfoTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	req.Body = ioNopCloser(strings.NewReader(string(body)))
	var info struct{ Type string `json:"type"` }
	_ = json.Unmarshal(body, &info)
	if info.Type == "userFills" {
		call := int(f.fills.Add(1))
		return f.fn(call, req)
	}
	return &http.Response{StatusCode: 200, Body: ioNopCloser(strings.NewReader(`[]`)), Header: http.Header{}, Request: req}, nil
}

func newHLClient(h http.RoundTripper) *Client {
	c, err := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: strings.Repeat("0", 64)}, &http.Client{Transport: h})
	if err != nil {
		panic(err)
	}
	return c
}

// TestHLHistoryRetriesAfterTimeout is the regression for the real-account
// failure: the first userFills read fails with a deadline error, the retry
// succeeds, and Orders(history=true) returns rows instead of the misleading
// "Invalid Hyperliquid response".
func TestHLHistoryRetriesAfterTimeout(t *testing.T) {
	tr := &flakyInfoTransport{}
	tr.fn = func(call int, _ *http.Request) (*http.Response, error) {
		if call == 1 {
			return &http.Response{StatusCode: 200, Body: failingBody{context.DeadlineExceeded}, Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: 200, Body: ioNopCloser(strings.NewReader(`[{"coin":"BTC","side":"B","sz":"0.01","px":"60000","timestamp":1700000000000}]`)), Header: http.Header{}}, nil
	}
	c := newHLClient(tr)
	orders, err := c.Orders(context.Background(), "BTCUSDT", true)
	if err != nil {
		t.Fatalf("history should recover on retry: %v", err)
	}
	if tr.fills.Load() < 2 {
		t.Fatalf("expected a retry, got %d userFills calls", tr.fills.Load())
	}
	if len(orders) != 1 || orders[0].Status != "filled" {
		t.Fatalf("unexpected history rows: %+v", orders)
	}
}

// TestHLInfoReportsCancelledContext confirms a context cancelled mid-body is
// surfaced as a context error, not mislabelled "Invalid Hyperliquid response".
func TestHLInfoReportsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tr := &flakyInfoTransport{}
	tr.fn = func(_ int, _ *http.Request) (*http.Response, error) {
		cancel() // context dies before the body is read
		return &http.Response{StatusCode: 200, Body: failingBody{context.Canceled}, Header: http.Header{}}, nil
	}
	c := newHLClient(tr)
	_, err := c.hlInfo(ctx, map[string]any{"type": "userFills", "user": "0x1"})
	if err == nil {
		t.Fatal("expected a context error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context must be reported faithfully, got: %v", err)
	}
}

// TestHLInfoDeadlineContext confirms a live-but-expired deadline is reported
// as DeadlineExceeded rather than a malformed response.
func TestHLInfoDeadlineContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done() // ensure the deadline has fired before the request is built
	tr := &flakyInfoTransport{}
	tr.fn = func(_ int, _ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: failingBody{context.DeadlineExceeded}, Header: http.Header{}}, nil
	}
	c := newHLClient(tr)
	_, err := c.hlInfo(ctx, map[string]any{"type": "userFills", "user": "0x1"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired deadline must be reported faithfully, got: %v", err)
	}
}

// TestHLInfoOversizeResponse confirms an oversized body gets its own clear
// error rather than the generic malformed-response message.
func TestHLInfoOversizeResponse(t *testing.T) {
	tr := &flakyInfoTransport{}
	tr.fn = func(_ int, _ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: ioNopCloser(strings.NewReader(strings.Repeat("x", 8*1024*1024+1))), Header: http.Header{}}, nil
	}
	c := newHLClient(tr)
	_, err := c.hlInfo(context.Background(), map[string]any{"type": "userFills", "user": "0x1"})
	if err == nil || err.Error() != "Hyperliquid response too large" {
		t.Fatalf("oversize response should be labelled clearly, got: %v", err)
	}
}
