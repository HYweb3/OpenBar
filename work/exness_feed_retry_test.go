package main

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"candle/exness/exnesstest"
	"candle/trading"
)

// A startup read that sees only stale signatures must not leave Exness
// missing from the search forever: the client re-signs, then the app retries
// the read, and the account's markets show up.
func TestExnessSearchReloadsAfterStaleSignature(t *testing.T) {
	old := exnessLoadWait
	exnessLoadWait = 5 * time.Millisecond
	t.Cleanup(func() { exnessLoadWait = old })

	srv := exnesstest.New(t)
	path := "/v1/configuration/accounts/123456/instruments"
	var mu sync.Mutex
	calls := 0
	srv.Routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n <= 3 { // the client's first request and its two re-signs
			exnesstest.JSON(401, map[string]any{
				"code": 1001, "error_message": "AUTH_INVALID_SIGNATURE",
				"description": "timestamp outside allowed window",
			})(w, r)
			return
		}
		exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD", "EURUSD"}})(w, r)
	}

	a := testApp()
	a.bin.HTTP = srv.Client()
	creds := srv.Creds()
	a.trading.Profiles = []trading.Config{{
		Exchange: trading.Exness, Market: trading.Perpetual,
		Gateway: creds.Gateway, AccountID: creds.AccountID,
		APIKey: creds.APIKey, Secret: creds.Secret,
	}}
	posts := make(chan func(), 256)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }

	a.loadExness()
	drainPosts(t, posts, func() bool { return a.exnessList != nil })

	if len(a.exnessList) != 2 || a.exnessList[0].ID != "EXNESS:XAUUSD" {
		t.Fatalf("exness list %+v", a.exnessList)
	}
	if calls != 4 {
		t.Fatalf("instrument reads = %d, want three stale then one good", calls)
	}
	g := a.foundFor("XAUUSD").groups
	if len(g) == 0 || g[0].sec.key != "exness" || g[0].hits[0].Symbol != "EXNESS:XAUUSD" {
		t.Fatalf("search groups %+v", g)
	}
}
