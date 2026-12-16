package trading

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	secpecdsa "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
)

// These tests pin down the exact signed preimage for each venue. A mock that
// only checks "a signature header exists" cannot catch a wrong payload: the
// exchange would reject it. The vectors below reproduce the documented
// canonical algorithm independently of the adapter code.

func fixedNowClient(t *testing.T, cfg Config, when time.Time, routes map[string]func(*http.Request) (int, string)) *Client {
	t.Helper()
	c := newRoutedClient(t, cfg, routes)
	c.now = func() time.Time { return when }
	return c
}

func TestBybitGETSignaturePreimageLocal(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /v5/account/wallet-balance": func(r *http.Request) (int, string) {
			captured = r.Header.Get("X-BAPI-SIGN")
			return 200, `{"retCode":0,"result":{"list":[]}}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Bybit, Market: Perpetual, APIKey: "k", Secret: "s"}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	// Canonical: HMAC_SHA256(secret, timestamp + apiKey + recvWindow + queryString)
	ts := "1700000000000"
	recv := "5000"
	q := url.Values{"accountType": {"UNIFIED"}}
	want := hex.EncodeToString(mac("s", ts+"k"+recv+q.Encode()))
	if captured != want {
		t.Fatalf("Bybit GET signature mismatch:\n got %s\nwant %s\n(path must NOT be in the preimage)", captured, want)
	}
}

func TestKrakenSignaturePreimageLocal(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"POST /0/private/Balance": func(r *http.Request) (int, string) {
			captured = r.Header.Get("API-Sign")
			return 200, `{"error":[],"result":{}}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Kraken, Market: Spot, APIKey: "k", Secret: base64.StdEncoding.EncodeToString([]byte("secret"))}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	// Kraken: nonce from c.now().UnixNano(); body includes nonce.
	nonce := "1700000000000000000"
	body := url.Values{"nonce": {nonce}}.Encode()
	sha := sha256.Sum256([]byte(nonce + body))
	h := hmac.New(sha512.New, []byte("secret"))
	_, _ = h.Write(append([]byte("/0/private/Balance"), sha[:]...))
	canonical := base64.StdEncoding.EncodeToString(h.Sum(nil))
	if captured != canonical {
		t.Fatalf("Kraken signature mismatch:\n got %s\nwant %s\n(path must be added only at HMAC stage)", captured, canonical)
	}
}

func TestCoinbaseJWTClaimsLocal(t *testing.T) {
	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			captured = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return 200, `{"accounts":[]}`
		},
	}
	c := fixedNowClient(t, Config{Exchange: Coinbase, Market: Spot, APIKey: "key", Secret: testPEMKey}, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(captured, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		t.Fatal(e)
	}
	var claims map[string]any
	if e = json.Unmarshal(payload, &claims); e != nil {
		t.Fatal(e)
	}
	if claims["uri"] != "GET api.coinbase.com/api/v3/brokerage/accounts" {
		t.Errorf("uri = %v, want no scheme and no query", claims["uri"])
	}
	if claims["iss"] != "coinbase-cloud" {
		t.Errorf("iss = %v, want coinbase-cloud", claims["iss"])
	}
	if claims["aud"] != "retail_rest_api_proxy" {
		t.Errorf("aud = %v, want retail_rest_api_proxy", claims["aud"])
	}
	// ES256 signature must verify against the PEM key's public point.
	der, _ := pemDecodeBlock([]byte(testPEMKey))
	key, e := parseECKey(der)
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil || len(sig) != 64 {
		t.Fatalf("bad signature: %v len=%d", e, len(sig))
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("ES256 signature does not verify")
	}
}

func TestCoinbaseCDPEd25519JWTClaimsLocal(t *testing.T) {
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	secret := base64.StdEncoding.EncodeToString(append(append([]byte{}, seed...), pub...))

	var captured string
	when := time.Unix(1700000000, 0)
	routes := map[string]func(*http.Request) (int, string){
		"GET /api/v3/brokerage/accounts": func(r *http.Request) (int, string) {
			captured = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			return 200, `{"accounts":[]}`
		},
	}
	cfg := Config{Exchange: Coinbase, Market: Spot, APIKey: "organizations/o/apiKeys/k", Secret: secret}
	c := fixedNowClient(t, cfg, when, routes)
	if _, e := c.Balances(t.Context()); e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(captured, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT has %d parts", len(parts))
	}
	headerJSON, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		t.Fatal(e)
	}
	var header map[string]any
	if e = json.Unmarshal(headerJSON, &header); e != nil {
		t.Fatal(e)
	}
	if header["alg"] != "EdDSA" || header["kid"] != cfg.APIKey || header["nonce"] == "" {
		t.Errorf("unexpected EdDSA header: %v", header)
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		t.Fatal(e)
	}
	var claims map[string]any
	if e = json.Unmarshal(payload, &claims); e != nil {
		t.Fatal(e)
	}
	if claims["iss"] != "cdp" || claims["sub"] != cfg.APIKey {
		t.Errorf("unexpected CDP claims: %v", claims)
	}
	aud, _ := claims["aud"].([]any)
	if len(aud) != 1 || aud[0] != "cdp_service" {
		t.Errorf("aud = %v, want [cdp_service]", claims["aud"])
	}
	if claims["uri"] != "GET api.coinbase.com/api/v3/brokerage/accounts" {
		t.Errorf("uri = %v", claims["uri"])
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Errorf("Ed25519 signature does not verify: %v", e)
	}
}

func TestCoinbaseIntJWTClaimsLocal(t *testing.T) {
	// The gateway auth JWT carries the CDP claims and must be a valid ES256
	// signature over them. It deliberately omits the Advanced Trade uri claim.
	when := time.Unix(1700000000, 0)
	token, e := coinbaseIntJWT(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: testPEMKey}, when)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d", len(parts))
	}
	var header, claims map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(hb, &header)
	_ = json.Unmarshal(pb, &claims)
	if str(header, "alg") != "ES256" || str(header, "kid") != "key-name" {
		t.Errorf("header = %+v", header)
	}
	if claims["sub"] != "key-name" || claims["iss"] != "coinbase-cloud" || claims["aud"] != "retail_rest_api_proxy" {
		t.Errorf("claims = %+v", claims)
	}
	if _, ok := claims["uri"]; ok {
		t.Error("gateway auth JWT must not carry an Advanced Trade uri claim")
	}
	der, _ := pemDecodeBlock([]byte(testPEMKey))
	key, e := parseECKey(der)
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("sig len = %d", len(sig))
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("CoinbaseInt JWT ES256 signature does not verify")
	}
}

func TestCoinbaseIntEd25519JWTClaimsLocal(t *testing.T) {
	seed := bytes.Repeat([]byte{9}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	secret := base64.StdEncoding.EncodeToString(append(append([]byte{}, seed...), pub...))
	when := time.Unix(1700000000, 0)
	token, e := coinbaseIntJWT(Config{Exchange: CoinbaseInt, Market: Perpetual, APIKey: "key-name", Secret: secret}, when)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT parts = %d", len(parts))
	}
	var header, claims map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(hb, &header)
	_ = json.Unmarshal(pb, &claims)
	if str(header, "alg") != "EdDSA" || str(header, "kid") != "key-name" || str(header, "nonce") == "" {
		t.Errorf("header = %+v", header)
	}
	if claims["sub"] != "key-name" || claims["iss"] != "cdp" {
		t.Errorf("claims = %+v", claims)
	}
	aud, _ := claims["aud"].([]any)
	if len(aud) != 1 || aud[0] != "cdp_service" {
		t.Errorf("aud = %v", claims["aud"])
	}
	if _, ok := claims["uri"]; ok {
		t.Error("gateway auth JWT must not carry a uri claim")
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Error("CoinbaseInt JWT Ed25519 signature does not verify")
	}
}

func TestHyperliquidCloidMappingLocal(t *testing.T) {
	// OpenBar client IDs are "ob" + 24 hex chars; they must map onto a valid
	// 16-byte Hyperliquid cloid, deterministically, so cancels can find orders.
	id := "ob0123456789abcdef01234567"
	c1 := hlCloid(id)
	if c1 == nil {
		t.Fatal("hlCloid returned nil for a normal OpenBar client ID")
	}
	if len(*c1) != 34 || !strings.HasPrefix(*c1, "0x") {
		t.Fatalf("cloid %q is not 0x + 32 hex", *c1)
	}
	if _, e := hex.DecodeString((*c1)[2:]); e != nil {
		t.Fatalf("cloid %q is not valid hex: %v", *c1, e)
	}
	c2 := hlCloid(id)
	if c2 == nil || *c1 != *c2 {
		t.Fatalf("cloid mapping is not deterministic: %v vs %v", c1, c2)
	}
}

func TestHyperliquidSignatureRecoveryVectorLocal(t *testing.T) {
	priv, e := hlPrivateKey("0x0123456789012345678901234567890123456789012345678901234567890123")
	if e != nil {
		t.Fatal(e)
	}
	seen := map[int]bool{}
	for i := 0; i < 12; i++ {
		// Use a struct (not a map): msgpack field order for a Go map is
		// randomized, which would make the two independent hashes differ.
		action := hlOrderAction{Type: "order", Orders: []hlOrderWire{}, Grouping: "na"}
		sig, e := hlSignAction(priv, action, int64(i), true)
		if e != nil {
			t.Fatal(e)
		}
		if sig.V != 27 && sig.V != 28 {
			t.Fatalf("V=%d out of range", sig.V)
		}
		seen[sig.V] = true
		// Recover public key from (EIP-712 digest, V, R, S) and compare with signer.
		hash, _ := hlSignDigest(action, int64(i), true)
		compact := make([]byte, 65)
		// Compact header = recovery id (27/28) + the compressed-key flag (4).
		compact[0] = byte(sig.V + 4)
		rBytes, _ := hex.DecodeString(strings.TrimPrefix(sig.R, "0x"))
		sBytes, _ := hex.DecodeString(strings.TrimPrefix(sig.S, "0x"))
		copy(compact[1:33], rBytes)
		copy(compact[33:65], sBytes)
		pub, _, e := secpecdsa.RecoverCompact(compact, hash)
		if e != nil || pub == nil || !pub.IsEqual(priv.PubKey()) {
			t.Fatalf("i=%d V=%d recovery does not match signer: %v", i, sig.V, e)
		}
	}
	if !seen[27] || !seen[28] {
		t.Fatalf("recovery must vary across actions, saw only %v", seen)
	}
}
