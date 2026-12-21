package exness_test

import (
	"context"
	"strings"
	"testing"

	"candle/exness"
	"candle/exness/exnesstest"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// A ticks handshake the gateway refuses because the timestamp aged out is
// re-signed and dialed again. The offline server verifies all six headers on
// every try, so a successful second handshake proves a fresh, valid signature
// was used rather than a replay of the stale one.
func TestStaleSignatureOnHandshakeIsResigned(t *testing.T) {
	srv := exnesstest.New(t)
	srv.FailNextDials(1, "timestamp outside allowed window")
	srv.Ticks = func(conn *websocket.Conn, sub map[string]any) {
		wsjson.Write(context.Background(), conn, map[string]any{
			"instrument": "XAUUSD", "bid": 2001, "ask": 2001.2,
		})
		conn.Close(websocket.StatusNormalClosure, "")
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	conn, err := c.Dial(context.Background(), c.Account("/v1/server-events", "/ws/ticks"))
	if err != nil {
		t.Fatalf("stale handshake not retried: %v", err)
	}
	conn.CloseNow()
	if got := srv.DialTries(); got != 2 {
		t.Fatalf("dialed %d times, want 2 (one stale, one fresh)", got)
	}
}

// A handshake refused for a reason other than a stale timestamp (a genuinely
// wrong key) is not retried: re-signing with the same bad key cannot help.
func TestBadSignatureOnHandshakeIsNotRetried(t *testing.T) {
	srv := exnesstest.New(t)
	// A signature rejected for a reason other than a stale timestamp (a
	// wrong key, say) is not worth re-signing: the same key would fail again.
	srv.FailNextDials(3, "signature does not match this API key")
	srv.Ticks = func(conn *websocket.Conn, sub map[string]any) {
		conn.Close(websocket.StatusNormalClosure, "")
	}
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	_, err := c.Dial(context.Background(), c.Account("/v1/server-events", "/ws/ticks"))
	if err == nil || !strings.Contains(err.Error(), "AUTH_INVALID_SIGNATURE") {
		t.Fatalf("error = %v, want the signature error", err)
	}
	if got := srv.DialTries(); got != 1 {
		t.Fatalf("dialed %d times for a bad key, want 1", got)
	}
}
