// Package exnesstest is an offline Exness Trader API for the tests: one
// server is the Gateway and the Access Point, and it refuses any request
// whose six signing headers do not verify, as Exness does.
package exnesstest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"candle/exness"
)

// Request is a signed request the server took.
type Request struct {
	Method, Path, Query, Idem string
	Body                      []byte
}

// Server answers routes by "METHOD /path" (the path without its query).
type Server struct {
	*httptest.Server
	Key         ed25519.PrivateKey
	APIKey      string
	Account     string
	Routes      map[string]http.HandlerFunc
	Ticks       func(conn *websocket.Conn, subscribe map[string]any) // the ticks socket, after its subscribe message
	mu          sync.Mutex
	discoveries int
	requests    []Request
	dialFails   int    // reject this many ticks handshakes before accepting
	dialFailMsg string // description in the injected 401
	dialTries   int    // total ticks handshake attempts seen
}

// FailNextDials rejects the next n ticks handshakes with a 401 whose
// description is msg, so a client's retry policy can be tested.
func (s *Server) FailNextDials(n int, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialFails, s.dialFailMsg, s.dialTries = n, msg, 0
}

// DialTries is how many ticks handshake attempts reached the server.
func (s *Server) DialTries() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dialTries
}

// New starts a server for account 123456 and API key exnsk-test.
func New(t testing.TB) *Server {
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	s := &Server{Key: ed25519.NewKeyFromSeed(seed), APIKey: "exnsk-test", Account: "123456", Routes: map[string]http.HandlerFunc{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Creds are the credentials of the server's account: its key as the 128
// hex digits Exness hands out.
func (s *Server) Creds() exness.Credentials {
	return exness.Credentials{Gateway: s.URL, AccountID: s.Account, APIKey: s.APIKey, Secret: hex.EncodeToString(s.Key)}
}

// Discoveries is how many times the Access Point was asked for.
func (s *Server) Discoveries() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discoveries
}

// Requests are the signed requests taken so far, discovery left out.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// JSON answers v with status.
func JSON(status int, v any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
}

func fail(w http.ResponseWriter, why string) {
	JSON(401, map[string]any{"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE", "description": why})(w, nil)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if why := s.verify(r, body); why != "" {
		fail(w, why)
		return
	}
	if r.URL.Path == "/v1/trading/access-point" {
		s.mu.Lock()
		s.discoveries++
		s.mu.Unlock()
		if r.URL.Query().Get("account_id") != s.Account {
			JSON(404, map[string]any{"code": 2000, "error_message": "ACCOUNT_NOT_FOUND"})(w, r)
			return
		}
		JSON(200, map[string]any{"access_point": s.URL, "account_id": s.Account})(w, r)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Idem: r.Header.Get("EXN-IDEMPOTENCY-KEY"), Body: body})
	s.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/ws/ticks") && s.Ticks != nil {
		s.mu.Lock()
		s.dialTries++
		stale := s.dialFails > 0
		failMsg := s.dialFailMsg
		if stale {
			s.dialFails--
		}
		s.mu.Unlock()
		if stale {
			fail(w, failMsg)
			return
		}
		// As the real gateway does, demand the subprotocol on the handshake:
		// a client that does not offer it cannot complete the stream. Mirror
		// that here so a Dial that forgets Subprotocols fails its ticks test.
		if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), exness.WSSubprotocol()) {
			http.Error(w, "missing "+exness.WSSubprotocol()+" subprotocol", http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{exness.WSSubprotocol()}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var sub map[string]any
		json.Unmarshal(msg, &sub)
		s.Ticks(conn, sub)
		return
	}
	if h, ok := s.Routes[r.Method+" "+r.URL.Path]; ok {
		h(w, r)
		return
	}
	JSON(404, map[string]any{"code": 3011, "error_message": "REQUEST_METHOD_NOT_ALLOWED"})(w, r)
}

// verify checks the six signing headers against the request, as the API
// does: "" when they hold.
func (s *Server) verify(r *http.Request, body []byte) string {
	if _, ok := r.Header["Exn-Idempotency-Key"]; !ok {
		return "no EXN-IDEMPOTENCY-KEY"
	}
	if r.Header.Get("EXN-SIGN-VERSION") != "1" {
		return "sign version"
	}
	data, err := base64.RawURLEncoding.DecodeString(r.Header.Get("EXN-DATA"))
	if err != nil {
		return "EXN-DATA is not unpadded base64url"
	}
	sig, err := base64.RawURLEncoding.DecodeString(r.Header.Get("EXN-SIGN"))
	if err != nil || !ed25519.Verify(s.Key.Public().(ed25519.PublicKey), data, sig) {
		return "signature"
	}
	var p struct {
		APIKey         string `json:"api_key"`
		IdempotencyKey string `json:"idempotency_key"`
		Timestamp      int64  `json:"timestamp"`
		SignVersion    int    `json:"sign_version"`
		Method         string `json:"method"`
		Path           string `json:"path"`
		BodyHash       string `json:"body_hash"`
	}
	if json.Unmarshal(data, &p) != nil {
		return "payload"
	}
	sum := sha256.Sum256(body)
	switch {
	case p.APIKey != s.APIKey || r.Header.Get("EXN-API-KEY") != p.APIKey:
		return "api key"
	case p.IdempotencyKey != r.Header.Get("EXN-IDEMPOTENCY-KEY"):
		return "idempotency key"
	case r.Method == http.MethodGet && p.IdempotencyKey != "":
		return "a read must send an empty idempotency key"
	case r.Method != http.MethodGet && (len(p.IdempotencyKey) < 5 || len(p.IdempotencyKey) > 128):
		return "a write needs a 5 to 128 character idempotency key"
	case strconv.FormatInt(p.Timestamp, 10) != r.Header.Get("EXN-TIMESTAMP") || p.SignVersion != 1:
		return "timestamp or version"
	case p.Method != r.Method || p.Path != r.URL.RequestURI():
		return "method or path: signed " + p.Method + " " + p.Path + ", sent " + r.Method + " " + r.URL.RequestURI()
	case p.BodyHash != base64.RawURLEncoding.EncodeToString(sum[:]):
		return "body hash"
	}
	return ""
}
