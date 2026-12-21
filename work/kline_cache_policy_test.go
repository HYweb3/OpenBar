package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"candle/market"
)

type policyFeed struct {
	market.Feed
	request func(context.Context, string, string, int64, int) ([]market.Bar, error)
}

func (f policyFeed) Klines(ctx context.Context, sym, iv string, end int64, n int) ([]market.Bar, error) {
	return f.request(ctx, sym, iv, end, n)
}

func policyFixture(t *testing.T) (*klineCache, string, klineCacheKey, *time.Time) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "klines")
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	c := &klineCache{}
	c.policy.now = func() time.Time { return now }
	c.configure(root, map[string]bool{"BTCUSDT": true})
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	return c, root, key, &now
}
func seedPolicyCache(t *testing.T, c *klineCache, root string, key klineCacheKey, n int) {
	t.Helper()
	bars := fakeBars(n, 60000)
	if bars[0].T <= 0 {
		for i := range bars {
			bars[i].T += 100_000_000_000
		}
	}
	snapshot := klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}}
	if _, ok := c.store(key.path(root), snapshot); !ok {
		t.Fatal("seed cache")
	}
}
func policyRows(t *testing.T, c *klineCache) []klineCacheRow {
	t.Helper()
	rows, err := c.scan()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func expectCacheExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil || !want && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exists(%s) = %v; want %v", path, err, want)
	}
}

func TestKlineCacheOnlyUnionMembersPersist(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.set.Watch = []string{"BTCUSDT"}
	a.set.WatchDecks = []watchDeck{{Name: "inactive", Groups: []watchGroup{{Name: "other", Symbols: []string{"ETHUSDT"}}}}}
	a.set.ActiveDeck = ""
	a.bin.HTTP = &http.Client{Transport: &klineCacheTransport{bars: fakeBars(40, 60000)}}
	for _, sym := range []string{"BTCUSDT", "ETHUSDT", "PEPEUSDT"} {
		feed := a.barFeed(sym)
		for _, end := range []int64{0, fakeBars(40, 60000)[20].T} {
			if _, err := feed.Klines(context.Background(), sym, "1m", end, 10); err != nil {
				t.Fatal(err)
			}
		}
		key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: sym, Interval: "1m", Profile: "default"}
		expectCacheExists(t, key.group().dir(filepath.Join(a.icons.dir, "klines")), sym != "PEPEUSDT")
	}
	b := testApp()
	b.icons.dir = t.TempDir()
	b.set.Watch = nil
	b.bin.HTTP = a.bin.HTTP
	if _, err := b.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", 0, 10); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, filepath.Join(b.icons.dir, "klines"), false)
}

func TestKlineCacheLastListRemovalPersistsAtSaveAndImport(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Watch = []string{"BTCUSDT"}
	a.set.WatchDecks = []watchDeck{{Name: "inactive", Groups: []watchGroup{{Name: "g", Symbols: []string{"BTCUSDT"}}}}}
	a.syncKlinePolicy()
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	root := filepath.Join(a.icons.dir, "klines")
	seedPolicyCache(t, &a.klines, root, key, 10)
	policyRows(t, &a.klines)
	a.set.Watch = nil
	a.save()
	if !policyRows(t, &a.klines)[0].Watched {
		t.Fatal("inactive deck ignored")
	}
	a.set.WatchDecks = nil
	a.save()
	deadline := policyRows(t, &a.klines)[0].Deadline
	if deadline.IsZero() {
		t.Fatal("last-list removal not persisted by save")
	}
	a.save()
	if !policyRows(t, &a.klines)[0].Deadline.Equal(deadline) {
		t.Fatal("save extended deadline")
	}
	imported := a.set
	imported.Watch = []string{"BTCUSDT"}
	if err := a.takeBundle(configBundle{}, imported); err != nil {
		t.Fatal(err)
	}
	if !policyRows(t, &a.klines)[0].Deadline.IsZero() {
		t.Fatal("import did not cancel deadline")
	}
	imported.Watch = nil
	if err := a.takeBundle(configBundle{}, imported); err != nil {
		t.Fatal(err)
	}
	if policyRows(t, &a.klines)[0].Deadline.IsZero() {
		t.Fatal("import did not record removal")
	}
}

func TestKlineCacheDeadlineRestartReaddAndBoundary(t *testing.T) {
	c, root, key, now := policyFixture(t)
	for _, iv := range []string{"1m", "1h"} {
		for _, profile := range []string{"default", "other"} {
			k := key
			k.Interval = iv
			k.Profile = profile
			seedPolicyCache(t, c, root, k, 10)
		}
	}
	if rows := policyRows(t, c); len(rows) != 1 || len(rows[0].Intervals) != 2 || rows[0].Bytes == 0 {
		t.Fatalf("inventory: %+v", rows)
	}
	c.configure(root, map[string]bool{})
	deadline := now.Add(24 * time.Hour)
	if got := policyRows(t, c)[0].Deadline; !got.Equal(deadline) {
		t.Fatalf("deadline = %v", got)
	}
	*now = now.Add(12 * time.Hour)
	restarted := &klineCache{}
	restarted.policy.now = func() time.Time { return *now }
	restarted.configure(root, map[string]bool{})
	if got := policyRows(t, restarted)[0].Deadline; !got.Equal(deadline) {
		t.Fatal("restart extended deadline")
	}
	restarted.configure(root, map[string]bool{key.Symbol: true})
	*now = deadline.Add(time.Hour)
	if err := restarted.cleanup(); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.group().dir(root), true)
	restarted.configure(root, map[string]bool{})
	deadline = now.Add(24 * time.Hour)
	*now = deadline.Add(-time.Nanosecond)
	if err := restarted.cleanup(); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.group().dir(root), true)
	*now = deadline
	feed := &cachedBarFeed{Feed: testApp().bin, cache: restarted, root: root, identity: key, ticket: restarted.ticket(key.group())}
	if _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, fakeBars(10, 60000)[9].T, 5); err == nil {
		t.Fatal("expired data was reused")
	}
	if err := restarted.cleanup(); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.group().dir(root), false)
}

func TestKlineCacheLegacyGraceAndNonmemberTrim(t *testing.T) {
	c, root, key, now := policyFixture(t)
	seedPolicyCache(t, c, root, key, 20000)
	c = &klineCache{}
	c.policy.now = func() time.Time { return *now }
	c.configure(root, map[string]bool{})
	c.setLimitMB(1)
	before, err := os.ReadFile(key.path(root))
	if err != nil {
		t.Fatal(err)
	}
	feed := &cachedBarFeed{Feed: testApp().bin, cache: c, root: root, identity: key}
	if _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, fakeBars(20000, 60000)[19999].T+100_000_000_000, 10); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(key.path(root))
	if !slices.Equal(before, after) {
		t.Fatal("nonmember read trimmed data")
	}
	rows := policyRows(t, c)
	if !rows[0].Deadline.Equal(now.Add(24 * time.Hour)) {
		t.Fatal("legacy cache did not get full grace")
	}
	*now = now.Add(time.Hour)
	if !policyRows(t, c)[0].Deadline.Equal(rows[0].Deadline) {
		t.Fatal("browsing extended grace")
	}
}

func TestKlineCacheRemovalAndClearInvalidateDelayedRequests(t *testing.T) {
	for _, action := range []string{"remove", "remove-readd", "clear"} {
		t.Run(action, func(t *testing.T) {
			c, root, key, _ := policyFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			network := policyFeed{request: func(context.Context, string, string, int64, int) ([]market.Bar, error) {
				close(entered)
				<-release
				return fakeBars(10, 60000), nil
			}}
			feed := &cachedBarFeed{Feed: network, cache: c, root: root, identity: key, ticket: c.ticket(key.group())}
			done := make(chan error, 1)
			go func() { _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, 0, 10); done <- err }()
			<-entered
			if action == "remove" || action == "remove-readd" {
				c.configure(root, map[string]bool{})
				if action == "remove-readd" {
					c.configure(root, map[string]bool{key.Symbol: true})
				}
			} else if err := c.clear(key.group()); err != nil {
				t.Fatal(err)
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			expectCacheExists(t, key.group().dir(root), false)
		})
	}
}

func TestKlineCacheSameFeedMembershipAndClear(t *testing.T) {
	c, root, key, _ := policyFixture(t)
	c.configure(root, map[string]bool{})
	offset := int64(0)
	network := policyFeed{request: func(context.Context, string, string, int64, int) ([]market.Bar, error) {
		bars := fakeBars(10, 60000)
		for i := range bars {
			bars[i].T += offset
		}
		return bars, nil
	}}
	feed := &cachedBarFeed{Feed: network, cache: c, root: root, identity: key, ticket: c.ticket(key.group())}
	request := func() {
		t.Helper()
		if _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, 0, 10); err != nil {
			t.Fatal(err)
		}
	}
	request()
	expectCacheExists(t, key.path(root), false)
	c.configure(root, map[string]bool{key.Symbol: true})
	request()
	expectCacheExists(t, key.path(root), true)
	c.configure(root, map[string]bool{})
	before, _ := os.ReadFile(key.path(root))
	offset += 6000000
	request()
	after, _ := os.ReadFile(key.path(root))
	if !slices.Equal(before, after) {
		t.Fatal("removed feed wrote")
	}
	c.configure(root, map[string]bool{key.Symbol: true})
	request()
	after, _ = os.ReadFile(key.path(root))
	if slices.Equal(before, after) {
		t.Fatal("same feed did not resume after readd")
	}
	if err := c.clear(key.group()); err != nil {
		t.Fatal(err)
	}
	request()
	expectCacheExists(t, key.path(root), false)
	fresh := *feed
	fresh.ticket = c.ticket(key.group())
	feed = &fresh
	request()
	expectCacheExists(t, key.path(root), true)
}

func TestKlineCacheSameFeedResumesAfterExpiry(t *testing.T) {
	c, root, key, now := policyFixture(t)
	network := policyFeed{request: func(context.Context, string, string, int64, int) ([]market.Bar, error) {
		return fakeBars(10, 60000), nil
	}}
	feed := &cachedBarFeed{Feed: network, cache: c, root: root, identity: key, ticket: c.ticket(key.group())}
	request := func() {
		t.Helper()
		if _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, 0, 10); err != nil {
			t.Fatal(err)
		}
	}
	request()
	c.configure(root, map[string]bool{})
	*now = now.Add(24 * time.Hour)
	if err := c.cleanup(); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.path(root), false)
	c.configure(root, map[string]bool{key.Symbol: true})
	request()
	expectCacheExists(t, key.path(root), true)
}

func TestKlineCacheReopenAfterClearWithSharedChart(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.open("BTCUSDT", "1h")
	first := a.cell
	peer := newCell(first.saved(), a.set.Chart)
	a.cells = append(a.cells, peer)
	a.on(peer, func() { a.open("BTCUSDT", "1h") })
	old := first.share
	if old != peer.share {
		t.Fatal("fixture did not share feed")
	}
	if err := a.klines.clear(klineCacheIdentity{Source: "Binance", Market: "spot", Symbol: "BTCUSDT"}); err != nil {
		t.Fatal(err)
	}
	a.on(first, func() { a.open("BTCUSDT", "1h") })
	if first.share == old || first.share.cacheGroup == old.cacheGroup {
		t.Fatal("reopen reused cleared feed")
	}
	if peer.share != old {
		t.Fatal("clear interrupted another chart")
	}
}

func TestKlineCacheClearGroupsAndMemory(t *testing.T) {
	c, root, key, _ := policyFixture(t)
	for _, iv := range []string{"1m", "1h"} {
		for _, profile := range []string{"default", "other"} {
			k := key
			k.Interval = iv
			k.Profile = profile
			seedPolicyCache(t, c, root, k, 10)
		}
	}
	otherSource := key
	otherSource.Source = "Other"
	otherMarket := key
	otherMarket.Market = "perpetual"
	otherSymbol := key
	otherSymbol.Symbol = "ETHUSDT"
	for _, k := range []klineCacheKey{otherSource, otherMarket, otherSymbol} {
		seedPolicyCache(t, c, root, k, 10)
	}
	policyRows(t, c)
	if _, ok := c.read(key.path(root), key); !ok {
		t.Fatal("read")
	}
	if !c.has(key, root) {
		t.Fatal("missing known entry")
	}
	if err := c.clear(key.group()); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.group().dir(root), false)
	if c.has(key, root) || c.wasCached(key, root) || c.recent != nil {
		t.Fatal("clear retained memory")
	}
	for _, k := range []klineCacheKey{otherSource, otherMarket, otherSymbol} {
		expectCacheExists(t, k.path(root), true)
	}
}

func TestKlineCacheCorruptMetadataPreservesData(t *testing.T) {
	c, root, key, now := policyFixture(t)
	seedPolicyCache(t, c, root, key, 10)
	if err := os.WriteFile(filepath.Join(root, "policy.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	c = &klineCache{}
	c.policy.now = func() time.Time { return now.Add(100 * time.Hour) }
	c.configure(root, map[string]bool{})
	if _, err := c.scan(); err == nil {
		t.Fatal("corrupt metadata hidden")
	}
	c.configure(root, map[string]bool{key.Symbol: true})
	c.configure(root, map[string]bool{})
	if err := c.cleanup(); err == nil {
		t.Fatal("corrupt policy accepted")
	}
	expectCacheExists(t, key.path(root), true)
	data, _ := os.ReadFile(filepath.Join(root, "policy.json"))
	if string(data) != "{" {
		t.Fatal("overwrote corrupt metadata")
	}
}

func TestKlineCacheKnownCorruptDataCanBeListedAndCleared(t *testing.T) {
	c, root, key, _ := policyFixture(t)
	seedPolicyCache(t, c, root, key, 10)
	policyRows(t, c)
	if err := os.WriteFile(key.path(root), []byte("bad snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	rows := policyRows(t, c)
	if len(rows) != 1 || rows[0].Bytes != 12 {
		t.Fatalf("rows: %+v", rows)
	}
	if err := c.clear(key.group()); err != nil {
		t.Fatal(err)
	}
	expectCacheExists(t, key.path(root), false)
}

func TestKlineCacheStartupAndPeriodicCleanup(t *testing.T) {
	for _, startup := range []bool{true, false} {
		t.Run(map[bool]string{true: "startup", false: "periodic"}[startup], func(t *testing.T) {
			c, root, key, now := policyFixture(t)
			seedPolicyCache(t, c, root, key, 10)
			policyRows(t, c)
			c.configure(root, map[string]bool{})
			var clock atomic.Int64
			clock.Store(now.UnixNano())
			c.policy.now = func() time.Time { return time.Unix(0, clock.Load()) }
			if startup {
				clock.Store(now.Add(24 * time.Hour).UnixNano())
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ticks := make(chan time.Time)
			done := make(chan struct{})
			go func() { c.maintain(ctx, ticks); close(done) }()
			if !startup {
				ticks <- *now
				clock.Store(now.Add(24 * time.Hour).UnixNano())
				ticks <- *now
			}
			close(ticks)
			<-done
			expectCacheExists(t, key.group().dir(root), false)
		})
	}
}

func TestKlineCacheTransientMetadataWriteRetriesDeadline(t *testing.T) {
	c, root, key, now := policyFixture(t)
	seedPolicyCache(t, c, root, key, 10)
	policyRows(t, c)
	metadata := filepath.Join(root, "policy.json")
	if err := os.Remove(metadata); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metadata, 0700); err != nil {
		t.Fatal(err)
	}
	c.configure(root, map[string]bool{})
	if c.policy.err == nil {
		t.Fatal("write failure not reported")
	}
	deadline := now.Add(24 * time.Hour)
	*now = now.Add(time.Hour)
	if err := os.Remove(metadata); err != nil {
		t.Fatal(err)
	}
	c.configure(root, map[string]bool{})
	if c.policy.err != nil {
		t.Fatal(c.policy.err)
	}
	data, err := os.ReadFile(metadata)
	if err != nil {
		t.Fatal(err)
	}
	var meta klineCacheMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	if !meta.Entries[0].Deadline.Equal(deadline) {
		t.Fatal("retry extended deadline")
	}
}

func TestKlineCacheRejectsDirectoryLinks(t *testing.T) {
	c, root, key, now := policyFixture(t)
	seedPolicyCache(t, c, root, key, 10)
	policyRows(t, c)
	c.configure(root, map[string]bool{})
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "keep.txt")
	os.WriteFile(sentinel, []byte("keep"), 0600)
	link := filepath.Join(key.group().dir(root), "linked")
	if runtime.GOOS == "windows" {
		cmd := exec.Command("pwsh", "-NoProfile", "-Command", "New-Item -ItemType Junction -Path $env:KLINE_TEST_LINK -Target $env:KLINE_TEST_TARGET | Out-Null")
		cmd.Env = append(os.Environ(), "KLINE_TEST_LINK="+link, "KLINE_TEST_TARGET="+outside)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("junction: %s %v", out, err)
		}
	} else if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(link)
	if err := safeKlinePath(root, filepath.Join(link, "keep.txt")); err == nil {
		t.Fatal("accepted link")
	}
	if err := c.clear(key.group()); err == nil {
		t.Fatal("clear accepted link")
	}
	*now = now.Add(24 * time.Hour)
	if err := c.cleanup(); err == nil {
		t.Fatal("cleanup accepted link")
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || !reflect.DeepEqual(data, []byte("keep")) {
		t.Fatal("external data changed")
	}
}

func TestKlineCachePassthroughWithoutCache(t *testing.T) {
	calls := 0
	network := policyFeed{request: func(context.Context, string, string, int64, int) ([]market.Bar, error) { calls++; return nil, nil }}
	for _, f := range []*cachedBarFeed{{Feed: network}, {Feed: network, root: "unused"}} {
		if _, err := f.Klines(context.Background(), "BTCUSDT", "1m", 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	f := &cachedBarFeed{Feed: network}
	if _, err := f.Klines(context.Background(), "BTCUSDT", "1m", 0, 10); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("passthrough calls = %d", calls)
	}
}

func TestKlineCacheAllowsLinkedAncestorButRejectsLinkedRoot(t *testing.T) {
	parent, target := t.TempDir(), t.TempDir()
	link := filepath.Join(parent, "alias")
	if runtime.GOOS == "windows" {
		cmd := exec.Command("pwsh", "-NoProfile", "-Command", "New-Item -ItemType Junction -Path $env:KLINE_TEST_LINK -Target $env:KLINE_TEST_TARGET | Out-Null")
		cmd.Env = append(os.Environ(), "KLINE_TEST_LINK="+link, "KLINE_TEST_TARGET="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("junction: %s %v", out, err)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(link)
	root := filepath.Join(link, "klines")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := safeKlinePath(root, filepath.Join(root, "file")); err != nil {
		t.Fatalf("linked ancestor: %v", err)
	}
	if err := safeKlinePath(link, filepath.Join(link, "file")); err == nil {
		t.Fatal("accepted linked cache root")
	}
}
