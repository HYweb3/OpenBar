package main

import (
	"slices"
	"testing"
)

// A bundle taken, its watchlist's quotes are followed at once, an app
// started with an empty watchlist's too.
func TestTakeBundleWatchesItsQuotes(t *testing.T) {
	a := testApp()
	var spawned int
	a.spawn = func(func()) { spawned++ }
	a.set.Watch, a.set.WatchDecks, a.set.Alerts = nil, nil, nil
	a.watchQuotes() // as start does
	if len(a.quotedSymbols()) != 0 || spawned != 0 {
		t.Fatalf("an empty watchlist followed %v", a.quotedSymbols())
	}
	s := defaultSettings()
	s.Watch = []string{"US:NVDA", "CME:GC", "SSE:600519"}
	if err := a.takeBundle(configBundle{}, s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.quotedSymbols(), s.Watch) || spawned < len(byFeed(s.Watch)) {
		t.Fatalf("%d followers spawned for %v", spawned, a.quotedSymbols())
	}
}
