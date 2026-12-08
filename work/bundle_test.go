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
	if got := a.quotedSymbols(); !slices.Equal(got, a.tabSymbols()) || spawned != len(byFeed(got)) {
		t.Fatalf("an empty watchlist followed %v, %d followers", got, spawned)
	}
	s := defaultSettings()
	s.Watch = []string{"US:NVDA", "CME:GC", "SSE:600519"}
	if err := a.takeBundle(configBundle{}, s); err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Clone(s.Watch), a.tabSymbols()...); !slices.Equal(a.quotedSymbols(), want) || spawned < len(byFeed(want)) {
		t.Fatalf("%d followers spawned for %v, want %v", spawned, a.quotedSymbols(), want)
	}
}
