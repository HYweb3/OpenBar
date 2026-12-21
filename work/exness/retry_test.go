package exness_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"candle/exness"
	"candle/exness/exnesstest"
)

// A signature rejected because its timestamp aged out is re-signed and sent
// again. The offline API verifies all six headers, so a successful second
// attempt proves the retry used a fresh, valid signature, not a replay.
func TestStaleSignatureIsResignedAndRetried(t *testing.T) {
	srv := exnesstest.New(t)
	path := "/v1/configuration/accounts/123456/instruments"
	var mu sync.Mutex
	calls := 0
	srv.Routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			exnesstest.JSON(401, map[string]any{
				"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE",
				"description": "timestamp outside allowed window",
			})(w, r)
			return
		}
		exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD"}})(w, r)
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	body, err := c.Do(t.Context(), http.MethodGet, c.Account("/v1/configuration", "/instruments"), nil, "")
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if !strings.Contains(string(body), "XAUUSD") || calls != 2 {
		t.Fatalf("calls=%d body=%s, want two signed attempts", calls, body)
	}
}

// A write that needs re-signing keeps its idempotency key: the venue can
// never treat the retry as a second order.
func TestStaleWriteKeepsIdempotencyKey(t *testing.T) {
	srv := exnesstest.New(t)
	path := "/v1/trading/accounts/123456/orders"
	var mu sync.Mutex
	keys, calls := []string{}, 0
	srv.Routes["POST "+path] = func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		keys = append(keys, r.Header.Get("EXN-IDEMPOTENCY-KEY"))
		mu.Unlock()
		if n == 1 {
			exnesstest.JSON(401, map[string]any{
				"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE",
				"description": "timestamp outside allowed window",
			})(w, r)
			return
		}
		exnesstest.JSON(200, map[string]any{"order_id": "42"})(w, r)
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	idem := exness.IdempotencyKey()
	_, err := c.Do(t.Context(), http.MethodPost, c.Account("/v1/trading", "/orders"), map[string]any{"instrument": "XAUUSD"}, idem)
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if calls != 2 || len(keys) != 2 || keys[0] != idem || keys[1] != idem {
		t.Fatalf("write retries changed the idempotency key: calls=%d keys=%q, want %q twice", calls, keys, idem)
	}
}

// Other signature failures (a wrong key, say) are not retried: re-signing
// with the same bad key cannot help and only costs time.
func TestWrongKeyIsNotRetried(t *testing.T) {
	srv := exnesstest.New(t)
	path := "/v1/configuration/accounts/123456/account"
	calls := 0
	srv.Routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) {
		calls++
		exnesstest.JSON(401, map[string]any{
			"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE",
			"description": "signature does not match this API key",
		})(w, r)
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	_, err := c.Do(context.Background(), http.MethodGet, c.Account("/v1/configuration", "/account"), nil, "")
	if err == nil || !strings.Contains(err.Error(), "AUTH_INVALID_SIGNATURE") {
		t.Fatalf("error = %v, want the signature error", err)
	}
	if calls != 1 {
		t.Fatalf("sent %d attempts for a wrong key, want one", calls)
	}
}

// A stale signature is retried only a bounded number of times, then the
// error is returned to the caller instead of hanging.
func TestStaleSignatureRetryBudget(t *testing.T) {
	srv := exnesstest.New(t)
	path := "/v1/configuration/accounts/123456/account"
	calls := 0
	srv.Routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) {
		calls++
		exnesstest.JSON(401, map[string]any{
			"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE",
			"description": "timestamp outside allowed window",
		})(w, r)
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	_, err := c.Do(context.Background(), http.MethodGet, c.Account("/v1/configuration", "/account"), nil, "")
	if err == nil {
		t.Fatal("all attempts stale, yet no error")
	}
	// One request plus the two re-signs in signatureRetries.
	if want := 3; calls != want {
		t.Fatalf("sent %d attempts, want %d", calls, want)
	}
}
