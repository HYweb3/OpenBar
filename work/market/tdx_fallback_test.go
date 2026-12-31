package market

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func tdxFallbackHTTPFeed(t *testing.T, provider string) (Eastmoney, []Bar) {
	t.Helper()
	rows := tdxTestRows(3)
	east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch provider {
		case "east", "both":
			stamp := time.UnixMilli(rows[2].T).Add(time.Minute).In(shanghai).Format("2006-01-02 15:04")
			fmt.Fprintf(w, `{"data":{"klines":["%s,5.23,5.21,5.24,5.19,7152"]}}`, stamp)
		case "failed":
			http.Error(w, "east offline", http.StatusServiceUnavailable)
		default:
			fmt.Fprint(w, `{"data":{"klines":[]}}`)
		}
	}))
	t.Cleanup(east.Close)
	t.Cleanup(func() { eastGates.Delete(east.URL) }) // a later server may get this port, and would be left to rest
	tencent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch provider {
		case "tencent", "both":
			stamp := time.UnixMilli(rows[1].T).Add(time.Minute).In(shanghai).Format("200601021504")
			fmt.Fprintf(w, `{"data":{"sh600795":{"m1":[[%q,"5.23","5.21","5.24","5.19","7152"]]}}}`, stamp)
		case "failed":
			http.Error(w, "tencent offline", http.StatusServiceUnavailable)
		default:
			fmt.Fprint(w, `{"data":{"sh600795":{"m1":[]}}}`)
		}
	}))
	t.Cleanup(tencent.Close)
	var want []Bar
	if provider == "tencent" || provider == "both" {
		want = append(want, rows[1])
	}
	if provider == "east" || provider == "both" {
		want = append(want, rows[2])
	}
	return Eastmoney{Adjustment: AdjustmentNone, His: east.URL, Tencent: tencent.URL}, want
}

func tdxFallbackRefusedAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

func TestTDXAutoKeepsHTTPBarsOnRefusedConnection(t *testing.T) {
	for _, provider := range []string{"east", "tencent", "both", "empty", "failed"} {
		t.Run(provider, func(t *testing.T) {
			e, want := tdxFallbackHTTPFeed(t, provider)
			e.TDX = tdxFallbackRefusedAddress(t)
			got, err := e.Klines(context.Background(), "SSE:600795", "1m", tdxTestRows(3)[2].T, 3)
			if len(want) > 0 {
				if err != nil || !slices.Equal(got, want) {
					t.Fatalf("TDX refusal discarded %s bars: %+v, %v; want %+v", provider, got, err, want)
				}
				return
			}
			var networkError *net.OpError
			if len(got) != 0 || !errors.As(err, &networkError) || networkError.Op != "dial" {
				t.Fatalf("empty history hid TCP refusal: %+v, %v", got, err)
			}
			if provider == "failed" && (!strings.Contains(err.Error(), "eastmoney") || !strings.Contains(err.Error(), "tencent")) {
				t.Fatalf("lost HTTP provider failures: %v", err)
			}
		})
	}
}

func TestTDXAutoUsesOneHistoryBudget(t *testing.T) {
	for _, provider := range []string{"east", "tencent", "empty"} {
		t.Run(provider, func(t *testing.T) {
			e, want := tdxFallbackHTTPFeed(t, provider)
			release := make(chan struct{})
			stalled := newTDXTestServer(t, func([]byte) []byte {
				<-release
				return nil
			})
			defer close(release)
			var laterCalls atomic.Int32
			later := newTDXTestServer(t, func([]byte) []byte {
				laterCalls.Add(1)
				return nil
			})
			previous := tdxHistoryServers
			tdxHistoryServers = []string{stalled, later, later}
			t.Cleanup(func() { tdxHistoryServers = previous })
			// Enable the default-node path while keeping every HTTP/TCP endpoint local.
			e.MinuteHistory = true
			e.HTTP = &http.Client{Transport: tdxFallbackTransport{base: e.His}}
			e.His = ""
			got, err := e.Klines(context.Background(), "SSE:600795", "1m", 0, 3)
			if laterCalls.Load() != 0 {
				t.Errorf("TDX retried nodes after exhausting the shared budget: %d requests", laterCalls.Load())
			}
			if len(want) > 0 {
				if err != nil || !slices.Equal(got, want) {
					t.Fatalf("TDX timeout discarded %s bars: %+v, %v; want %+v", provider, got, err, want)
				}
			} else if len(got) != 0 || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("empty history hid TDX timeout: %+v, %v", got, err)
			}
		})
	}
}

type tdxFallbackTransport struct{ base string }

func (rt tdxFallbackTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "127.0.0.1" {
		return http.DefaultTransport.RoundTrip(r)
	}
	if r.URL.Hostname() != "push2his.eastmoney.com" {
		return nil, fmt.Errorf("offline test blocked HTTP endpoint %s", r.URL.Host)
	}
	r = r.Clone(r.Context())
	u, err := http.NewRequestWithContext(r.Context(), r.Method, rt.base+r.URL.RequestURI(), nil)
	if err != nil {
		return nil, err
	}
	r.URL, r.Host = u.URL, u.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestTDXManualKeepsNetworkErrors(t *testing.T) {
	e, _ := tdxFallbackHTTPFeed(t, "both")
	e.AShareSource = AShareTDX
	e.TDX = tdxFallbackRefusedAddress(t)
	got, err := e.Klines(context.Background(), "SSE:600795", "1m", 0, 3)
	var networkError *net.OpError
	if len(got) != 0 || !errors.As(err, &networkError) {
		t.Fatalf("manual TDX hid TCP refusal: %+v, %v", got, err)
	}
}

func TestTDXAutoReturnsCancellationAfterHTTPResponse(t *testing.T) {
	e, _ := tdxFallbackHTTPFeed(t, "east")
	e.Tencent = ""
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.HTTP = &http.Client{Transport: tdxFallbackCancelTransport{cancel: cancel}}
	got, err := e.Klines(ctx, "SSE:600795", "1m", 0, 1)
	if len(got) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("completed HTTP response hid cancellation: %+v, %v", got, err)
	}
}

type tdxFallbackCancelTransport struct{ cancel context.CancelFunc }

func (rt tdxFallbackCancelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		response.Body = tdxFallbackCancelBody{ReadCloser: response.Body, cancel: rt.cancel}
	}
	return response, err
}

type tdxFallbackCancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b tdxFallbackCancelBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.cancel()
	}
	return n, err
}

func TestTDXAutoAcceptsSuccessfulEmptyHistory(t *testing.T) {
	e, _ := tdxFallbackHTTPFeed(t, "empty")
	e.TDX = newTDXTestServer(t, func([]byte) []byte {
		return tdxTestFrame(t, 0x052d, []byte{0, 0}, false)
	})
	got, err := e.Klines(context.Background(), "SSE:600795", "1m", 0, 3)
	if err != nil || len(got) != 0 {
		t.Fatalf("successful empty history became a failure: %+v, %v", got, err)
	}
}

func TestTDXAutoDoesNotHideCallerCancellation(t *testing.T) {
	for _, source := range []AShareSource{AShareAuto, AShareTDX} {
		for _, deadline := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/deadline=%v", source, deadline), func(t *testing.T) {
				e, _ := tdxFallbackHTTPFeed(t, "both")
				e.AShareSource = source
				ctx, cancel := context.WithCancel(context.Background())
				if deadline {
					ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
				}
				defer cancel()
				release := make(chan struct{})
				e.TDX = newTDXTestServer(t, func([]byte) []byte {
					if !deadline {
						cancel()
					}
					<-release
					return nil
				})
				got, err := e.Klines(ctx, "SSE:600795", "1m", 0, 3)
				close(release)
				want := context.Canceled
				if deadline {
					want = context.DeadlineExceeded
				}
				if len(got) != 0 || !errors.Is(err, want) {
					t.Fatalf("caller cancellation became success: %+v, %v; want %v", got, err, want)
				}
			})
		}
	}
}
