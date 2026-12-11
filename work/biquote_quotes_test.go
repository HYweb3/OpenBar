package main

import (
	"testing"
	"time"

	"candle/market"
)

// biquoteApp is the app with biquote answering, as the fake server says.
func biquoteApp(t *testing.T) (*application, chan func()) {
	t.Helper()
	srv := biquoteFake(t)
	t.Cleanup(srv.Close)
	a := testApp()
	a.bq = market.Biquote{HTTP: srv.Client(), Base: srv.URL, Every: 50 * time.Millisecond}
	queue := make(chan func(), 100)
	a.spawn = func(f func()) { go f() }
	a.post = func(f func()) { queue <- f }
	return a, queue
}

// The watchlist shows biquote's markets' prices and the day's move.
func TestBiquoteWatchlistQuotes(t *testing.T) {
	a, queue := biquoteApp(t)
	defer func() {
		if a.stopWatch != nil {
			a.stopWatch()
		}
	}()
	a.set.Watch = []string{"Biquote:XAUUSD"}
	a.watchQuotes()
	tt := newTester(a, true)
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		tt.Frame()
		select {
		case f := <-queue:
			f()
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	q, ok := a.quotes["Biquote:XAUUSD"]
	if !ok || q.Last == 0 {
		t.Fatalf("no gold quote: %+v", a.quotes)
	}
	chg, ok := a.change("Biquote:XAUUSD", q)
	if !ok || chg < 0.005 || chg > 0.015 {
		t.Fatalf("the day's move is %v, %v", chg, ok)
	}
}
