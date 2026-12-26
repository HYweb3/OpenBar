package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"candle/market"
)

func TestAShareSourcePortableCachesStaySeparate(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.set.Watch = append(a.set.Watch, "SSE:600795")
	root := filepath.Join(a.icons.dir, "klines")
	paths := map[string]bool{}
	for i, source := range []market.AShareSource{market.AShareAuto, market.AShareEastmoney, market.AShareTencent, market.AShareTDX} {
		a.applyAShareSource(source)
		key := klineCacheKeyOf(a, "SSE:600795")
		if source == market.AShareAuto && (key.Source != "Eastmoney" || key.Profile != "adjusted") {
			t.Fatalf("Auto lost the original default cache: %+v", key)
		}
		key.Interval = "1m"
		file := key.path(root)
		if paths[file] {
			t.Fatalf("source %q reused another source's cache: %s", source, file)
		}
		paths[file] = true
		bars := []market.Bar{
			{T: 60_000, O: float64(i + 1), H: float64(i + 1), L: float64(i + 1), C: float64(i + 1)},
			{T: 120_000, O: float64(i + 1), H: float64(i + 1), L: float64(i + 1), C: float64(i + 1)},
		}
		snapshot := klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: 60_000, To: 120_000}}}
		data, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicKlineWrite(file, data); err != nil {
			t.Fatal(err)
		}
		got, err := a.barFeed("SSE:600795").Klines(context.Background(), "SSE:600795", "1m", 120_000, 2)
		if err != nil || len(got) != 2 || got[0].C != float64(i+1) {
			t.Fatalf("source %q loaded %v, %v", source, got, err)
		}
	}
	if !a.tdxPrices("SSE:600795") || a.tdxPrices("HKEX:00700") {
		t.Fatal("raw-price profile leaked outside A shares")
	}
}
