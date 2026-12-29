package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestWatchSyncPostsOnlyForChangedFolder(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		a := testApp()
		a.spawn = spawnSync
		var posts atomic.Int32
		var joining atomic.Bool
		run := a.post
		a.post = func(fn func()) {
			if joining.Load() {
				run(fn)
				return
			}
			posts.Add(1)
		}
		a.watchSync()
		wait := func() { time.Sleep(syncEvery + time.Millisecond); synctest.Wait() }
		wait()
		if posts.Load() != 0 {
			t.Fatal("disabled sync posted work")
		}
		joining.Store(true)
		a.chooseSyncDir(dir)
		defer a.stopSync()
		joining.Store(false)
		path := filepath.Join(dir, syncFile)
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
		wait()
		if posts.Load() != 0 {
			t.Fatal("unchanged file posted work")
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

// An alert's webhook is a credential, as Discord's and Slack's are: no
// export or sync folder has it. Another's setup taken, an alert this machine
// has keeps its own; the backup made before has them all, so that taking it
// brings them back.
func TestBundleLeavesAlertWebhooks(t *testing.T) {
	const hook = "https://hooks.example/SECRET"
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Alerts = []priceAlert{
		{ID: 1, Symbol: "BTCUSDT", Price: 1, Cond: "up", Webhook: hook + "1", WebhookErr: "404 at SECRET"},
		{ID: 2, Symbol: "ETHUSDT", Price: 2, Cond: "up", Webhook: hook + "2"},
		{ID: 3, Symbol: "BNBUSDT", Price: 3, Cond: "up", Webhook: hook + "3", NoToast: true, NoDesktop: true},
	}
	data, err := a.bundle(time.Now())
	if err != nil || strings.Contains(string(data), "SECRET") {
		t.Fatalf("the bundle carries a webhook: %v\n%s", err, data)
	}
	if a.set.Alerts[0].Webhook != hook+"1" {
		t.Fatal("exporting took the alert's webhook away")
	}

	b, s, err := parseBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if s.Alerts[2].NoToast {
		t.Fatal("an alert told by its webhook alone would fire unseen on another machine")
	}
	s.Alerts[0].Price = 5          // changed on the other machine
	s.Alerts[1].Symbol = "SOLUSDT" // another alert, that has the ID
	if err := a.replaceSetup(b, s); err != nil {
		t.Fatal(err)
	}
	if got := a.set.Alerts; got[0].Price != 5 || got[0].Webhook != hook+"1" || got[1].Webhook != "" || got[2].Webhook != hook+"3" || !got[2].NoToast {
		t.Fatalf("after the other's setup: %+v", got)
	}

	path := filepath.Join(filepath.Dir(a.file), "OpenBar-backup.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the backup is %v", info.Mode().Perm())
	}
	if b, s, err = parseBundle(saved); err != nil {
		t.Fatal(err)
	}
	if err := a.takeBundle(b, s); err != nil {
		t.Fatal(err)
	}
	if got := a.set.Alerts; got[0].Price != 1 || got[0].Webhook != hook+"1" || got[1].Webhook != hook+"2" {
		t.Fatalf("after the backup: %+v", got)
	}
}
