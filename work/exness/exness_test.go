package exness_test

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"

	"candle/exness"
	"candle/exness/exnesstest"
	"candle/lang"
)

// The signed POST of exness-trading.yaml: its body hashes to the vector the
// spec prints, EXN-DATA carries the documented payload, and EXN-SIGN is its
// Ed25519 signature. A read sends an empty idempotency key and the spec's
// empty-body hash.
func TestSignVector(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	body := []byte(`{"instrument":"EURUSD","side":"buy","type":"limit","volume":"0.10","price":"1.07500"}`)
	h := exness.Sign(key, "exnsk-live-example", "order-20260316-0001", "post", "/v1/trading/accounts/123456/orders", body, 1773656070123)
	data, err := base64.RawURLEncoding.DecodeString(h.Get("EXN-DATA"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"api_key":"exnsk-live-example","idempotency_key":"order-20260316-0001","timestamp":1773656070123,"sign_version":1,"method":"POST","path":"/v1/trading/accounts/123456/orders","body_hash":"LJ2GwCbTBUhiaZ50AipLEHBxbwSZQMNDYbJ_CHBLrpg"}`
	if string(data) != want {
		t.Fatalf("EXN-DATA\n%s\nwant\n%s", data, want)
	}
	sig, err := base64.RawURLEncoding.DecodeString(h.Get("EXN-SIGN"))
	if err != nil || !ed25519.Verify(key.Public().(ed25519.PublicKey), data, sig) || strings.ContainsRune(h.Get("EXN-SIGN"), '=') {
		t.Fatal("EXN-SIGN is not the payload's unpadded signature")
	}
	if h.Get("EXN-API-KEY") != "exnsk-live-example" || h.Get("EXN-TIMESTAMP") != "1773656070123" || h.Get("EXN-SIGN-VERSION") != "1" || h.Get("EXN-IDEMPOTENCY-KEY") != "order-20260316-0001" {
		t.Fatalf("headers %v", h)
	}
	read := exness.Sign(key, "k", "", "GET", "/v1/configuration/accounts/123456/account", nil, 1)
	data, _ = base64.RawURLEncoding.DecodeString(read.Get("EXN-DATA"))
	var p map[string]any
	json.Unmarshal(data, &p)
	if v, ok := read["Exn-Idempotency-Key"]; !ok || len(v) != 1 || v[0] != "" || p["idempotency_key"] != "" || p["body_hash"] != "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU" {
		t.Fatalf("read headers %v, payload %v", read, p)
	}
}

// Both key forms Exness documents load; a hex key whose public half does not
// match its seed does not.
func TestParseKey(t *testing.T) {
	key := ed25519.NewKeyFromSeed([]byte(strings.Repeat("s", 32)))
	if got, err := exness.ParseKey(hex.EncodeToString(key)); err != nil || !got.Equal(key) {
		t.Fatalf("hex: %v", err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	if got, err := exness.ParseKey(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))); err != nil || !got.Equal(key) {
		t.Fatalf("pem: %v", err)
	}
	bad := hex.EncodeToString(key)[:64] + strings.Repeat("0", 64)
	if _, err := exness.ParseKey(bad); err == nil {
		t.Fatal("took a key whose public half is wrong")
	}
}

// The Access Point is found once per account through the Gateway, then
// every request goes to it signed.
func TestAccessPointDiscoveredOnce(t *testing.T) {
	srv := exnesstest.New(t)
	srv.Routes["GET /v1/configuration/accounts/123456/account"] = exnesstest.JSON(200, map[string]any{"account_id": "123456"})
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	for range 3 {
		if _, err := c.Do(context.Background(), "GET", c.Account("/v1/configuration", "/account"), nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	other := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}
	if ap, err := other.AccessPoint(context.Background()); err != nil || ap != srv.URL {
		t.Fatalf("access point %q, %v", ap, err)
	}
	if n := srv.Discoveries(); n != 1 {
		t.Fatalf("discovered %d times, want once", n)
	}
	if got := len(srv.Requests()); got != 3 {
		t.Fatalf("%d signed requests reached the Access Point", got)
	}
}

// An error reply is its public code with what it means, in either language.
func TestErrorsSayWhatTheyMean(t *testing.T) {
	srv := exnesstest.New(t)
	srv.Account = "777" // not this key's account: discovery refuses
	c := &exness.Client{HTTP: srv.Client(), Creds: exness.Credentials{Gateway: srv.URL, AccountID: "999", APIKey: srv.APIKey, Secret: srv.Creds().Secret}}
	_, err := c.AccessPoint(context.Background())
	var e *exness.Error
	if !errors.As(err, &e) || e.Code != 2000 || e.Status != 404 || !strings.Contains(err.Error(), "找不到这个交易账户") {
		t.Fatalf("error %v", err)
	}
	lang.Set("en")
	defer lang.Set("")
	if !strings.Contains(err.Error(), "Trading account not found") {
		t.Fatalf("English error %v", err)
	}
	for _, name := range []string{"SYSTEM_RATE_LIMIT", "AUTH_INVALID_SIGNATURE", "TRADING_RULE_INSUFFICIENT_MARGIN", "EXECUTION_REJECTED", "TRADING_RULE_TOO_MANY_OPEN_POSITIONS"} {
		if m := exness.Message(name); m == "" || hasHan(m) {
			t.Errorf("%s reads %q in English", name, m)
		}
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

// An endpoint's own quota holds back that endpoint's reads only; a throttle of
// the platform holds back every read and stream of the host, until the
// retry_after it gives.
func TestThrottleScopes(t *testing.T) {
	srv := exnesstest.New(t)
	at := time.Now()
	c := &exness.Client{HTTP: srv.Client(), Creds: srv.Creds(), Now: func() time.Time { return at }}
	srv.Routes["GET /candles"] = exnesstest.JSON(429, map[string]any{"code": 3015, "error_message": "REQUEST_RATE_LIMIT"})
	srv.Routes["GET /account"] = exnesstest.JSON(200, map[string]any{})
	get := func(path string) (sent int, err error) {
		before := len(srv.Requests())
		_, err = c.Do(t.Context(), "GET", path, nil, "")
		return len(srv.Requests()) - before, err
	}
	get("/candles?count=1")
	if n, err := get("/candles?count=2"); n != 0 || err == nil {
		t.Fatalf("throttled candles: sent %d, %v", n, err)
	}
	if n, err := get("/account"); n != 1 || err != nil {
		t.Fatalf("the candles' quota held back the account: sent %d, %v", n, err)
	}

	until := at.Add(5 * time.Minute).UTC().Truncate(time.Second)
	srv.Routes["GET /account"] = exnesstest.JSON(429, map[string]any{"code": 1003, "error_message": "AUTH_RATE_LIMIT", "retry_after": until.Format(time.RFC3339)})
	get("/account")
	at = until.Add(-time.Second)
	before := len(srv.Requests())
	_, err := c.Dial(t.Context(), "/ws/ticks")
	if n, _ := get("/candles"); n != 0 || err == nil || len(srv.Requests()) != before {
		t.Fatalf("a throttled host was asked again: %v", err)
	}
	at = until
	if n, _ := get("/account"); n != 1 {
		t.Fatal("still held back after retry_after")
	}
}
