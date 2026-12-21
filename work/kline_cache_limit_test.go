package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestKlineCacheBoundsSerializedBytesAndCoverage(t *testing.T) {
	bars := fakeBars(200, 60_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	snapshot := klineSnapshot{
		Version: klineCacheVersion,
		Key:     klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"},
		Bars:    bars,
		Coverage: []klineCoverage{
			{From: bars[0].T, To: bars[59].T},
			{From: bars[80].T, To: bars[199].T + 59_999},
		},
	}
	original, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	coverage := slices.Clone(snapshot.Coverage)
	for _, limit := range []int64{int64(len(original)), int64(len(original)) - 1, int64(len(original)) / 2, 256} {
		trimmed, data, err := boundedKlineSnapshot(snapshot, limit)
		if err != nil || int64(len(data)) > limit {
			t.Fatalf("limit %d: wrote %d bytes, %v", limit, len(data), err)
		}
		var decoded klineSnapshot
		if err := json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(decoded, trimmed) {
			t.Fatalf("limit %d: serialized snapshot differs: %v", limit, err)
		}
		if limit == int64(len(original)) && string(data) != string(original) {
			t.Fatal("snapshot at the exact limit changed")
		}
		if !slices.Equal(trimmed.Bars, bars[len(bars)-len(trimmed.Bars):]) {
			t.Fatal("trimmed cache did not retain the newest suffix")
		}
		if len(trimmed.Bars) == 0 {
			if len(trimmed.Coverage) != 0 {
				t.Fatal("empty cache still claims historical coverage")
			}
			continue
		}
		for _, span := range trimmed.Coverage {
			if span.From < trimmed.Bars[0].T || span.From > span.To {
				t.Fatalf("trimmed cache claims deleted history: %+v", span)
			}
		}
		if spansCover(trimmed.Coverage, bars[60].T, bars[80].T) {
			t.Fatal("trimming filled a gap in historical coverage")
		}
	}
	unchanged, err := json.Marshal(snapshot)
	if err != nil || string(unchanged) != string(original) || !slices.Equal(snapshot.Coverage, coverage) {
		t.Fatal("trimming mutated the reader's snapshot")
	}
	if _, _, err := boundedKlineSnapshot(snapshot, 1); err == nil {
		t.Fatal("metadata exceeding the limit was accepted")
	}
}

func TestKlineCacheLimitKeepsNewBarsAndRedownloadsEvictedHistory(t *testing.T) {
	bars := fakeBars(20_000, 60_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	rt := &klineCacheTransport{bars: bars}
	a := testApp()
	a.icons.dir = t.TempDir()
	a.set.KlineCacheMB = 1
	a.bin.HTTP = &http.Client{Transport: rt}
	feed := a.barFeed("BTCUSDT")
	ctx := context.Background()
	got, err := feed.Klines(ctx, "BTCUSDT", "1m", 0, len(bars))
	if err != nil || !slices.Equal(got, bars) {
		t.Fatalf("chart lost downloaded bars when limiting disk cache: %d, %v", len(got), err)
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	file := key.path(filepath.Join(a.icons.dir, "klines"))
	read := func() klineSnapshot {
		t.Helper()
		info, err := os.Stat(file)
		if err != nil || info.Size() > 1024*1024 {
			t.Fatalf("cache exceeds 1 MiB or is missing: %v, %v", info, err)
		}
		snapshot, ok := readKlineSnapshot(file, key)
		if !ok || len(snapshot.Bars) < 1000 || len(snapshot.Bars) >= len(bars) {
			t.Fatalf("invalid trimmed snapshot: %d bars, valid %v", len(snapshot.Bars), ok)
		}
		return snapshot
	}
	trimmed := read()
	if !slices.Equal(trimmed.Bars, bars[len(bars)-len(trimmed.Bars):]) {
		t.Fatal("disk cache did not keep the latest bars")
	}
	end := trimmed.Bars[0].T - 1
	before := len(rt.calls())
	older, err := feed.Klines(ctx, key.Symbol, key.Interval, end, 100)
	if err != nil || len(older) != 100 || older[99].T != end-59_999 || len(rt.calls()) != before+1 {
		t.Fatalf("evicted history did not download: %d bars, %v, requests %v", len(older), err, rt.calls())
	}
	if after := read(); !slices.Equal(after.Bars, trimmed.Bars) {
		t.Fatal("backfilling old history evicted newer cached data")
	}
	rt.mu.Lock()
	newest := bars[len(bars)-1]
	newest.T += 60_000
	rt.bars = append(slices.Clone(bars), newest)
	rt.mu.Unlock()
	got, err = feed.Klines(ctx, key.Symbol, key.Interval, 0, 1000)
	if err != nil || len(got) != 1000 || got[999] != newest {
		t.Fatalf("rolling cache lost its new bar: %d bars, %v", len(got), err)
	}
	after := read()
	if after.Bars[len(after.Bars)-1] != newest || after.Bars[0].T < trimmed.Bars[0].T {
		t.Fatal("cache did not roll forward")
	}
	b := testApp()
	b.icons.dir = a.icons.dir
	b.set.KlineCacheMB = 1
	got, err = b.barFeed(key.Symbol).Klines(ctx, key.Symbol, key.Interval, 0, 1000)
	if err != nil || !slices.Equal(got, after.Bars[len(after.Bars)-1000:]) {
		t.Fatalf("trimmed cache could not be reopened offline: %d bars, %v", len(got), err)
	}
}

func TestKlineCacheLowerLimitTrimsExistingFileAndMemory(t *testing.T) {
	bars := fakeBars(20_000, 60_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	snapshot := klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}}
	root := t.TempDir()
	file := key.path(root)
	cache := &klineCache{}
	cache.configure(root, map[string]bool{key.Symbol: true})
	if _, ok := cache.store(file, snapshot); !ok {
		t.Fatal("could not seed legacy cache")
	}
	info, err := os.Stat(file)
	if err != nil || info.Size() <= 1024*1024 {
		t.Fatalf("legacy cache is not oversized: %v, %v", info, err)
	}
	feed := &cachedBarFeed{Feed: testApp().bin, cache: cache, root: root, identity: key}
	cache.setLimitMB(1)
	page, err := feed.Klines(context.Background(), key.Symbol, key.Interval, bars[len(bars)-1].T, 1000)
	if err != nil || !slices.Equal(page, bars[len(bars)-1000:]) {
		t.Fatalf("existing feed did not use the new limit: %d bars, %v", len(page), err)
	}
	read := func(c *klineCache) klineSnapshot {
		t.Helper()
		lock := c.lock(file)
		lock.Lock()
		defer lock.Unlock()
		got, ok := c.read(file, key)
		if !ok || len(got.Bars) == 0 || len(got.Bars) >= len(bars) {
			t.Fatalf("oversized cache was not trimmed: %d bars, %v", len(got.Bars), ok)
		}
		return got
	}
	trimmed := read(cache)
	if info, err := os.Stat(file); err != nil || info.Size() > 1024*1024 {
		t.Fatalf("existing cache still exceeds new limit: %v, %v", info, err)
	}
	if !slices.Equal(trimmed.Bars, bars[len(bars)-len(trimmed.Bars):]) {
		t.Fatal("lowering limit removed newer bars")
	}
	if !slices.Equal(read(cache).Bars, trimmed.Bars) {
		t.Fatal("in-memory cache differs from the trimmed file")
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicKlineWrite(file, data); err != nil {
		t.Fatal(err)
	}
	reopened := &klineCache{}
	reopened.configure(root, map[string]bool{key.Symbol: true})
	reopened.setLimitMB(1)
	if !slices.Equal(read(reopened).Bars, trimmed.Bars) {
		t.Fatal("legacy first access and live limit change trim differently")
	}
}
