package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"candle/market"
)

type klineCacheTransport struct {
	mu    sync.Mutex
	bars  []market.Bar
	asked []int
}

func (r *klineCacheTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	q := req.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	r.mu.Lock()
	r.asked = append(r.asked, limit)
	bars := r.bars
	r.mu.Unlock()
	var rows [][]any
	for i := len(bars) - 1; i >= 0 && len(rows) < limit; i-- {
		bar := bars[i]
		if end > 0 && bar.T > end {
			continue
		}
		rows = append(rows, []any{bar.T, strconv.FormatFloat(bar.O, 'f', -1, 64), strconv.FormatFloat(bar.H, 'f', -1, 64), strconv.FormatFloat(bar.L, 'f', -1, 64), strconv.FormatFloat(bar.C, 'f', -1, 64), strconv.FormatFloat(bar.V, 'f', -1, 64), bar.T + 59_999, "0", 0, strconv.FormatFloat(bar.Buy, 'f', -1, 64), "0", "0"})
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}, Request: req}, nil
}

func (r *klineCacheTransport) calls() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func TestKlineCacheReusesPagesRefreshesTailAndHonorsDeletion(t *testing.T) {
	dir := t.TempDir()
	bars := fakeBars(2500, 60_000)
	rt := &klineCacheTransport{bars: bars}
	a := testApp()
	a.icons.dir = dir
	a.bin.HTTP = &http.Client{Transport: rt}
	got, err := a.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", 0, 1000)
	if err != nil || len(got) != 1000 || !reflect.DeepEqual(got, bars[1500:]) {
		t.Fatalf("first page = %d bars, %v", len(got), err)
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	file := key.path(filepath.Join(dir, "klines"))
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("human-readable cache file %q: %v", file, err)
	}
	if snapshot, ok := readKlineSnapshot(file, key); !ok || len(snapshot.Coverage) == 0 {
		t.Fatalf("newest page has no valid cache coverage: %+v, %v", snapshot, ok)
	}

	end := bars[1500].T - 1
	older, err := a.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", end, 1000)
	if err != nil || len(older) != 1000 || older[0].T != bars[500].T {
		t.Fatalf("older page begins at %d with %d bars, %v", firstBarTime(older), len(older), err)
	}
	tasks := rt.calls()
	if !reflect.DeepEqual(tasks, []int{1000, 1000}) {
		t.Fatalf("initial downloads = %v", tasks)
	}

	changed := slices.Clone(bars)
	changed[len(changed)-1].H += 7
	rt.mu.Lock()
	rt.bars = changed
	rt.asked = nil
	rt.mu.Unlock()
	second := testApp()
	second.icons.dir = dir
	second.bin.HTTP = &http.Client{Transport: rt}
	got, err = second.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", 0, 1000)
	if err != nil || len(got) != 1000 || got[len(got)-1].H != changed[len(changed)-1].H {
		t.Fatalf("refreshed chart tail = %d bars, last high %v, %v", len(got), got[len(got)-1].H, err)
	}
	if tasks = rt.calls(); !reflect.DeepEqual(tasks, []int{3}) {
		t.Fatalf("reopened chart downloaded %v; want a three-bar refresh", tasks)
	}

	third := testApp()
	third.icons.dir = dir
	third.bin.HTTP = &http.Client{Transport: rt}
	got, err = third.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", end, 1000)
	if err != nil || !reflect.DeepEqual(got, older) {
		t.Fatalf("reopened older page = %d bars, %v", len(got), err)
	}
	if tasks = rt.calls(); !reflect.DeepEqual(tasks, []int{3}) {
		t.Fatalf("cached history made requests %v; want only the latest refresh", tasks)
	}

	symbolDir := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	if err := os.RemoveAll(symbolDir); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.asked = nil
	rt.mu.Unlock()
	got, err = third.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1m", 0, 1000)
	if err != nil || len(got) != 1000 {
		t.Fatalf("page after deleting its folder = %d bars, %v", len(got), err)
	}
	if tasks = rt.calls(); !reflect.DeepEqual(tasks, []int{1000}) {
		t.Fatalf("deleted cache reused local bars; network requests = %v", tasks)
	}
}

// A market with less history than a page (#291): once its older bars have
// come, the next visit shows them all at once, and still asks whether there
// are any before them.
func TestKlineCacheShowsAShortHistoryWhole(t *testing.T) {
	dir := t.TempDir()
	bars := fakeBars(700, 60_000)
	rt := &klineCacheTransport{bars: bars}
	visit := func() (shown []market.Bar) {
		t.Helper()
		a := testApp()
		a.icons.dir = dir
		a.bin.HTTP = &http.Client{Transport: rt}
		feed := a.barFeed("BTCUSDT")
		first, err := initialKlines(context.Background(), feed, "BTCUSDT", "1m", firstPageBars, func(got []market.Bar) { shown = got })
		if err != nil {
			t.Fatal(err)
		}
		oldest := first
		if len(shown) > 0 {
			oldest = shown
		}
		if _, err := feed.Klines(context.Background(), "BTCUSDT", "1m", oldest[0].T-1, fullPageBars); err != nil {
			t.Fatal(err)
		}
		return shown
	}
	visit()
	if shown := visit(); !reflect.DeepEqual(shown, bars) {
		t.Fatalf("the second visit shows %d bars at once, want all %d", len(shown), len(bars))
	}
	if asked := rt.calls(); !reflect.DeepEqual(asked, []int{300, 1000, 3, 1000}) {
		t.Fatalf("asked for %v bars", asked)
	}
}

// A page asked for up to a time to come, as a replay's jump does, covers no
// bars that have not come yet: those missed since are not taken for there.
func TestKlineCacheCoversNoTimeToCome(t *testing.T) {
	cache, root, key, now := policyFixture(t)
	const minute = 60_000
	all := make([]market.Bar, 1200)
	for i := range all {
		all[i] = market.Bar{T: now.UnixMilli() + int64(i-699)*minute, O: 1, H: 1, L: 1, C: 1}
	}
	feed := &cachedBarFeed{cache: cache, root: root, identity: key, ticket: cache.ticket(key.group()),
		Feed: policyFeed{request: func(_ context.Context, _, _ string, end int64, limit int) ([]market.Bar, error) {
			if end == 0 {
				end = now.UnixMilli()
			}
			got := all[:sort.Search(len(all), func(i int) bool { return all[i].T > min(end, now.UnixMilli()) })]
			return got[max(len(got)-limit, 0):], nil
		}}}
	ask := func(end int64, limit int) {
		t.Helper()
		if _, err := feed.Klines(context.Background(), key.Symbol, key.Interval, end, limit); err != nil {
			t.Fatal(err)
		}
	}
	ask(now.UnixMilli()+500*minute, fullPageBars)
	*now = now.Add(500 * time.Minute)
	ask(0, firstPageBars)
	snapshot, _ := cache.read(key.path(root), key)
	if got := cachedTail(snapshot, fullPageBars); len(got) != firstPageBars {
		t.Fatalf("shows %d bars from %d on, want the %d after the ones missed", len(got), firstBarTime(got), firstPageBars)
	}
}

func firstBarTime(bars []market.Bar) int64 {
	if len(bars) == 0 {
		return 0
	}
	return bars[0].T
}

func TestKlineCachePathsSeparateIntervalsAndProfiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "klines")
	minute := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTC/USDT", Interval: "1m", Profile: "default"}
	month := minute
	month.Interval = "1M"
	raw := minute
	raw.Profile = "unadjusted"
	for _, key := range []klineCacheKey{minute, month, raw} {
		if got := key.path(root); !strings.HasPrefix(got, root+string(filepath.Separator)) {
			t.Fatalf("cache path escaped root: %q", got)
		}
	}
	if minute.path(root) == month.path(root) || minute.path(root) == raw.path(root) || !strings.Contains(minute.path(root), "1-minute") || !strings.Contains(month.path(root), "1-month") {
		t.Fatalf("interval or profile paths collide: %q, %q, %q", minute.path(root), month.path(root), raw.path(root))
	}
	upper := minute
	upper.Symbol = "BTC/Usdt"
	if upper.path(root) == minute.path(root) {
		t.Fatal("case-insensitive Windows symbol paths collide")
	}
	for _, iv := range []string{"5s", "15s", "30s"} {
		key := minute
		key.Interval = iv
		if path := key.path(root); !strings.Contains(path, iv[:len(iv)-1]+"-second") || path == minute.path(root) {
			t.Fatalf("seconds cache path: %q", path)
		}
	}
}

func TestKlineCacheReadsCoveredPineHistory(t *testing.T) {
	root := t.TempDir()
	a := testApp()
	a.interval = "1m"
	a.icons.dir = root
	feed, ok := a.barFeed("BTCUSDT").(*cachedBarFeed)
	if !ok {
		t.Fatal("bar feed does not expose the local cache")
	}
	bars := fakeBars(10, 60_000)
	key := feed.identity
	key.Symbol, key.Interval = "BTCUSDT", "1m"
	file := key.path(filepath.Join(root, "klines"))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	snapshot := klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got := feed.CachedHistoryBefore(context.Background(), key.Symbol, key.Interval, bars[8].T)
	if !reflect.DeepEqual(got, bars[:8]) {
		t.Fatalf("covered history = %v, want %v", got, bars[:8])
	}
	if got := feed.CachedHistoryBefore(context.Background(), key.Symbol, key.Interval, bars[0].T); len(got) != 0 {
		t.Fatalf("history at cache start = %v, want none before the first cached bar", got)
	}
}

func TestKlineCacheFeedRendersOfflineBars(t *testing.T) {
	dir := t.TempDir()
	bars := fakeBars(1000, 3_600_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	rt := &klineCacheTransport{bars: bars}
	a := testApp()
	a.icons.dir = dir
	a.bin.HTTP = &http.Client{Transport: rt}
	bars, err := a.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1h", 0, 1000)
	if err != nil || len(bars) != 1000 {
		t.Fatalf("initial chart load = %d bars, %v", len(bars), err)
	}
	b := testApp()
	b.icons.dir = dir
	b.bin.HTTP = &http.Client{Transport: offlineHTTP.Transport}
	bars, err = b.barFeed("BTCUSDT").Klines(context.Background(), "BTCUSDT", "1h", 0, 1000)
	if err != nil || len(bars) != 1000 {
		key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1h", Profile: "default"}
		file := key.path(filepath.Join(dir, "klines"))
		snapshot, ok := readKlineSnapshot(file, key)
		t.Fatalf("offline chart load = %d bars, %v; cached %d, %v, coverage %v, file %q, calls %v", len(bars), err, len(snapshot.Bars), ok, snapshot.Coverage, file, rt.calls())
	}
	b.bars, b.loading = bars, false
	tt := newTester(b, true)
	if image := tt.Image(); image == nil || image.Bounds().Dx() == 0 || image.Bounds().Dy() == 0 {
		t.Fatal("cached chart did not render")
	}
}

func BenchmarkKlineCacheHistory(b *testing.B) {
	bars := fakeBars(43_000, 60_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	root := b.TempDir()
	data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}})
	if err != nil {
		b.Fatal(err)
	}
	if err := atomicKlineWrite(key.path(root), data); err != nil {
		b.Fatal(err)
	}
	a := testApp()
	cache := &klineCache{}
	cache.configure(root, map[string]bool{key.Symbol: true})
	f := &cachedBarFeed{Feed: a.bin, cache: cache, root: root, identity: key}
	ctx := context.Background()
	end := bars[40_000].T - 1
	if _, err := f.Klines(ctx, key.Symbol, key.Interval, end, 1000); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := f.Klines(ctx, key.Symbol, key.Interval, end, 1000)
		if err != nil || len(got) != 1000 || got[0] != bars[39_000] || got[999] != bars[39_999] {
			b.Fatalf("cached history = %d bars, %v", len(got), err)
		}
	}
}

func TestKlineCacheMemoryHonorsReplacementAndPageOwnership(t *testing.T) {
	root := t.TempDir()
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	bars := fakeBars(2500, 60_000)
	file := key.path(root)
	write := func() {
		t.Helper()
		data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicKlineWrite(file, data); err != nil {
			t.Fatal(err)
		}
	}
	write()
	a := testApp()
	cache := &klineCache{}
	cache.configure(root, map[string]bool{key.Symbol: true})
	f := &cachedBarFeed{Feed: a.bin, cache: cache, root: root, identity: key}
	end := bars[2000].T - 1
	page := func() []market.Bar {
		t.Helper()
		got, err := f.Klines(context.Background(), key.Symbol, key.Interval, end, 1000)
		if err != nil || len(got) != 1000 {
			t.Fatalf("cached page = %d bars, %v", len(got), err)
		}
		return got
	}
	page()[0].C = -1
	if got := page(); got[0] != bars[1000] {
		t.Fatal("chart mutation changed the cached page")
	}
	bars[1000].C++
	write()
	if got := page(); got[0] != bars[1000] {
		t.Fatal("replaced cache retained stale in-memory data")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Klines(context.Background(), key.Symbol, key.Interval, end, 1000); err == nil || len(got) != 0 {
		t.Fatalf("deleted cache reused memory: %d bars, %v", len(got), err)
	}
}

// adjustedBars are bars as a feed gives them once it has adjusted its
// history, as 前复权 does after a dividend.
func adjustedBars(bars []market.Bar) []market.Bar {
	out := slices.Clone(bars)
	for i := range out {
		out[i].O, out[i].H, out[i].L, out[i].C = out[i].O*0.9, out[i].H*0.9, out[i].L*0.9, out[i].C*0.9
	}
	return out
}

// A feed that has adjusted its history gives other prices for bars the
// cache has: the cache drops them rather than serve them next to the new.
func TestKlineCacheDropsRevisedHistory(t *testing.T) {
	dir := t.TempDir()
	bars := fakeBars(2500, 60_000)
	rt := &klineCacheTransport{bars: bars}
	a := testApp()
	a.icons.dir = dir
	a.bin.HTTP = &http.Client{Transport: rt}
	ctx := context.Background()
	if _, err := a.barFeed("BTCUSDT").Klines(ctx, "BTCUSDT", "1m", 0, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := a.barFeed("BTCUSDT").Klines(ctx, "BTCUSDT", "1m", bars[1500].T-1, 1000); err != nil {
		t.Fatal(err)
	}
	adjusted := adjustedBars(bars)
	rt.mu.Lock()
	rt.bars = adjusted
	rt.mu.Unlock()
	b := testApp()
	b.icons.dir = dir
	b.bin.HTTP = &http.Client{Transport: rt}
	got, err := b.barFeed("BTCUSDT").Klines(ctx, "BTCUSDT", "1m", 0, 1000)
	if err != nil || !reflect.DeepEqual(got, adjusted[1500:]) {
		t.Fatalf("newest page after the adjustment: %d bars, %v", len(got), err)
	}
	older, err := b.barFeed("BTCUSDT").Klines(ctx, "BTCUSDT", "1m", adjusted[1500].T-1, 1000)
	if err != nil || !reflect.DeepEqual(older, adjusted[500:1500]) {
		t.Fatalf("older page after the adjustment: %d bars, %v", len(older), err)
	}
}

// The chart previewing cached bars a feed has since adjusted shows the live
// page alone once it comes, not the two spliced together.
func TestStartupPreviewDropsRevisedHistory(t *testing.T) {
	a := testApp()
	bars := fakeBars(1000, 3_600_000)
	a.bars, a.feedPage = slices.Clone(bars), &feedPage{bars: slices.Clone(bars)}
	a.share.preview = true
	live := adjustedBars(bars[len(bars)-firstPageBars:])
	a.refreshPreview(a.share, live, a.symbol, a.interval)
	if !reflect.DeepEqual(a.bars, live) {
		t.Fatalf("chart has %d bars, from %d, after a %d bar adjusted page", len(a.bars), a.bars[0].T, len(live))
	}
}

// daysFeed serves the same days whatever is asked.
type daysFeed struct {
	market.Feed
	bars []market.Bar
}

func (f daysFeed) Klines(_ context.Context, _, _ string, end int64, limit int) ([]market.Bar, error) {
	bars := slices.DeleteFunc(slices.Clone(f.bars), func(b market.Bar) bool { return end > 0 && b.T > end })
	return bars[max(len(bars)-limit, 0):], nil
}

// Days the backup source once stamped at midnight sit in the caches next to
// Yahoo's of 9:30. Such a file is fetched anew, whether both are in it already
// or its days are all the backup's; every other file is kept.
func TestKlineCacheDropsDaysHeldTwice(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	var midnight, open []market.Bar
	for d := time.Date(2026, 10, 1, 0, 0, 0, 0, ny); len(open) < 40; d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		b := market.Bar{T: d.UnixMilli(), O: 10, H: 12, L: 9, C: 11, V: 5}
		midnight = append(midnight, b)
		b.T = time.Date(d.Year(), d.Month(), d.Day(), 9, 30, 0, 0, ny).UnixMilli()
		open = append(open, b)
	}
	for _, c := range []struct {
		name   string
		cached []market.Bar
		kept   bool
	}{
		{"both", mergeKlines(midnight, open), false},
		{"the backup's alone", midnight, false},
		{"Yahoo's", open, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			key := klineCacheKey{Source: "Yahoo", Market: "us", Symbol: "US:MU", Interval: "1d", Profile: "default"}
			file := key.path(root)
			data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: c.cached, Coverage: []klineCoverage{{From: c.cached[0].T, To: c.cached[len(c.cached)-1].T}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := atomicKlineWrite(file, data); err != nil {
				t.Fatal(err)
			}
			cache := &klineCache{}
			cache.configure(root, map[string]bool{key.Symbol: true})
			// The network has the newest 30 days alone: the older 10 are the cache's.
			f := &cachedBarFeed{Feed: daysFeed{bars: open[10:]}, cache: cache, root: root, identity: key, ticket: cache.ticket(key.group())}
			for range 2 { // the second is of what the first saved
				got, err := f.Klines(context.Background(), key.Symbol, key.Interval, 0, 20)
				if err != nil || !slices.Equal(got, open[20:]) {
					t.Fatalf("%d bars, %v, want the 20 newest days once each", len(got), err)
				}
			}
			snapshot, ok := readKlineSnapshot(file, key)
			if !ok {
				t.Fatal("no cache after the fetch")
			}
			if kept := snapshot.Bars[0].T == open[0].T; kept != c.kept {
				t.Errorf("the cache begins at %s, kept %v, want %v", time.UnixMilli(snapshot.Bars[0].T).In(ny), kept, c.kept)
			}
		})
	}
}
