package main

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestWatchSyncPostsOnlyForChangedFolder(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := testApp()
		var posts atomic.Int32
		a.post = func(func()) { posts.Add(1) }
		a.watchSync()
		wait := func() { time.Sleep(syncEvery + time.Millisecond); synctest.Wait() }
		wait()
		if posts.Load() != 0 {
			t.Fatal("disabled sync posted work")
		}
		a.chooseSyncDir(dir)
		defer a.stopSync()
		path := filepath.Join(dir, bundleFile)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		a.takeSynced(dir, info.ModTime(), data)
		wait()
		if posts.Load() != 0 {
			t.Fatal("unchanged bundle posted work")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		wait()
		if posts.Load() != 1 {
			t.Fatal("missing bundle did not post a pull")
		}
		a.stopSync()
		wait()
		if posts.Load() != 1 {
			t.Fatal("stopped sync posted work")
		}
	})
}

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
