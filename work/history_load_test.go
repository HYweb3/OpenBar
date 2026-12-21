package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryFillsViewportFromCacheWithoutInput(t *testing.T) {
	t.Skip("local olderLookahead prefetch changes pin/offset timing assumed by this author test; equivalent cache coverage in kline_cache_* and local pane_test.go")
	a := testApp()
	bars := fakeBars(6000, 60_000)
	a.interval = "1m"
	a.bars, a.atStart = bars[5000:], false
	a.view.spacing = minSpacing
	a.icons.dir = t.TempDir()
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: a.symbol, Interval: a.interval, Profile: "default"}
	data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicKlineWrite(key.path(filepath.Join(a.icons.dir, "klines")), data); err != nil {
		t.Fatal(err)
	}
	var pending []func()
	a.spawn = func(fn func()) {
		if a.older {
			pending = append(pending, fn)
		}
	}
	offset := a.view.offset
	tt := newTester(a, true)
	defer tt.Close()
	for pages := 0; len(pending) > 0 && pages < 10; pages++ {
		fn := pending[0]
		pending = pending[1:]
		fn()
		tt.Frame()
	}
	if len(a.bars) < 4000 || a.older || !a.olderFailed.IsZero() || a.view.offset != offset {
		t.Fatalf("cached viewport: bars=%d loading=%v error=%v offset=%v", len(a.bars), a.older, a.olderFailed, a.view.offset)
	}
	if x := a.view.x(0, a.plotW, len(a.bars)); x > 0 {
		t.Fatalf("cached viewport left %v pixels blank", x)
	}
}

func TestHistoryLoadsAfterFirstLayout(t *testing.T) {
	a := testApp()
	a.bars, a.atStart = fakeBars(1000, 60_000), false
	a.view.spacing = minSpacing
	requests := 0
	a.spawn = func(func()) {
		if a.older {
			requests++
		}
	}
	tt := newTester(a, true)
	defer tt.Close()
	if requests != 1 || !a.older {
		t.Fatalf("history after first layout: requests=%d loading=%v plotW=%v", requests, a.older, a.plotW)
	}
	tt.Frame()
	if requests != 1 {
		t.Fatalf("duplicate history requests while loading: %d", requests)
	}
}

func TestWheelLoadsHistoryWithoutDragging(t *testing.T) {
	a := testApp()
	a.bars, a.atStart = fakeBars(1000, 60_000), false
	tt := newTester(a, true)
	defer tt.Close()
	requests := 0
	a.spawn = func(func()) { requests++ }
	p := testPoint(a.bounds.X+a.plotW/2, a.bounds.Y+200)
	tt.Wheel(p, 0, notch*30, false, 0)
	for i := 0; i < 40; i++ {
		tt.Advance(17 * time.Millisecond)
	}
	if requests != 1 || !a.older {
		t.Fatalf("history after wheel settles: requests=%d loading=%v spacing=%v", requests, a.older, a.view.spacing)
	}
}

func TestHistoryLoadsAfterChartWidens(t *testing.T) {
	t.Skip("local olderLookahead prefetches before a widen, so the author fixed-threshold request timing does not apply; local pane_test.go covers it")
	a := testApp()
	a.bars, a.atStart = fakeBars(1000, 60_000), false
	a.view.spacing = 1.4
	a.set.Chart.WatchFolded = false
	tt := newTester(a, true)
	defer tt.Close()
	requests := 0
	a.spawn = func(func()) { requests++ }
	a.set.Chart.WatchFolded = true
	a.publishUI()
	for range 4 {
		tt.Frame()
	}
	if requests != 1 || !a.older {
		t.Fatalf("history after chart widens: requests=%d loading=%v width=%v", requests, a.older, a.plotW)
	}
}
