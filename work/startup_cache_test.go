package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"candle/market"
	"candle/pine"
)

type startupCacheTransport struct {
	base  *klineCacheTransport
	delay time.Duration
	mu    sync.Mutex
	calls int
}

func (r *startupCacheTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	timer := time.NewTimer(r.delay)
	defer timer.Stop()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-timer.C:
	}
	return r.base.RoundTrip(req)
}

func TestStartupCacheBeforeSlowRefresh(t *testing.T) {
	delay := 3 * time.Second
	if value := os.Getenv("OPENBAR_STARTUP_DELAY_MS"); value != "" {
		ms, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		delay = time.Duration(ms) * time.Millisecond
	}
	root := t.TempDir()
	bars := fakeBars(43_000, 60_000)
	for i := range bars {
		bars[i].T += 100_000_000_000
	}
	key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: "BTCUSDT", Interval: "1m", Profile: "default"}
	data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicKlineWrite(key.path(filepath.Join(root, "klines")), data); err != nil {
		t.Fatal(err)
	}
	rt := &klineCacheTransport{bars: bars}
	a := testApp()
	a.icons.dir = root
	a.interval = key.Interval
	a.bars, a.loading = nil, true
	slow := &startupCacheTransport{base: rt, delay: delay}
	a.bin.HTTP = &http.Client{Transport: slow}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	posts := make(chan func(), 20)
	a.postModel = func(fn func()) { posts <- fn }
	f := a.share
	feed := a.barFeed(key.Symbol)
	done := make(chan struct{})
	started := time.Now()
	go func() { defer close(done); a.feed(ctx, f, feed, key.Symbol, key.Interval, false) }()
	var first func()
	select {
	case first = <-posts:
	case <-time.After(delay + 2*time.Second):
		t.Fatal("no initial chart delivery")
	}
	elapsed := time.Since(started)
	first()
	tt := newTester(a, true)
	defer tt.Close()
	if len(a.bars) != 1000 || a.bars[0] != bars[len(bars)-1000] || tt.Image() == nil {
		t.Fatal("cached chart failed to render")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("feed did not stop")
	}
	slow.mu.Lock()
	calls := slow.calls
	slow.mu.Unlock()
	t.Logf("first chart delivery=%v simulated network=%v requests=%d", elapsed, delay, calls)
	if elapsed >= delay {
		t.Fatalf("cached chart waited for network: %v", elapsed)
	}
}

func TestStartupCacheRefreshFailureAndIntraday(t *testing.T) {
	for _, iv := range []string{"1m", intradayKey} {
		t.Run(iv, func(t *testing.T) {
			a := testApp()
			a.interval = iv
			a.icons.dir = t.TempDir()
			bars := fakeBars(1000, 60_000)
			key := klineCacheKey{Source: "Binance", Market: "spot", Symbol: a.symbol, Interval: "1m", Profile: "default"}
			data, err := json.Marshal(klineSnapshot{Version: klineCacheVersion, Key: key, Bars: bars, Coverage: []klineCoverage{{From: bars[0].T, To: bars[len(bars)-1].T}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := atomicKlineWrite(key.path(filepath.Join(a.icons.dir, "klines")), data); err != nil {
				t.Fatal(err)
			}
			previewed := false
			got, err := initialKlines(context.Background(), a.barFeed(a.symbol), a.symbol, iv, 1000, func(cached []market.Bar) {
				previewed = len(cached) == 1000 && cached[0] == bars[0]
			})
			if !previewed || err == nil || len(got) != 0 {
				t.Fatalf("preview=%v got=%d error=%v", previewed, len(got), err)
			}
		})
	}
}

func TestStartupPreviewDoesNotTradeAndRefreshKeepsHistory(t *testing.T) {
	a, res := armedAuto(t)
	f := a.share
	f.preview = true
	last := closeLastBar(a)
	res.Signals = []pine.StrategySignal{{Bar: len(a.bars) - 1, Time: last.T, Kind: "entry", ID: "Long", Side: 1, Price: last.C}}
	injectAutoResult(t, a, res)
	at := a.autoState()
	at.Queue = res.Signals
	at.SignalT = a.bars[len(a.bars)-2].T
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = "https://example.invalid"
	spawned := 0
	a.spawn = func(func()) { spawned++ }
	a.pollAutoTrade()
	a.strategySignalHook()
	if len(at.Queue) != 0 || !at.resync || at.SignalT != 0 || spawned != 0 {
		t.Fatal("cache preview triggered strategy actions")
	}
	if _, _, ok := a.closedBarTimes(); ok {
		t.Fatal("cached preview provided a live trading bar")
	}
	refresh := append([]market.Bar(nil), a.bars[len(a.bars)-100:]...)
	refresh[len(refresh)-1].C++
	oldest := a.bars[0].T
	n := len(a.bars)
	a.feedPage = &feedPage{bars: a.bars}
	a.refreshPreview(f, refresh, a.symbol, a.interval)
	if f.preview || len(a.bars) != n || a.bars[0].T != oldest || a.bars[n-1].C != refresh[len(refresh)-1].C {
		t.Fatal("refresh lost older chart history")
	}
	if at.LastBarT != last.T || at.SignalT != last.T || at.resync || len(at.Queue) != 0 {
		t.Fatal("refresh did not establish a live strategy baseline")
	}
	a.strategySignalHook()
	if spawned != 0 {
		t.Fatal("refresh replayed a historical signal")
	}
}

func TestStartupPreviewRefreshDuringReplayUsesLiveBaseline(t *testing.T) {
	a, res := armedAuto(t)
	last := closeLastBar(a)
	a.feedPage = &feedPage{bars: a.bars}
	a.share.preview = true
	refresh := append([]market.Bar(nil), a.bars[len(a.bars)-100:]...)
	a.cutAt(len(a.bars) - 20)
	a.refreshPreview(a.share, refresh, a.symbol, a.interval)
	at := a.autoState()
	if !a.replay.active || at.SignalT != last.T || at.LastBarT != last.T {
		t.Fatal("refresh moved the strategy baseline into replay history")
	}
	if _, _, ok := a.closedBarTimes(); ok {
		t.Fatal("replay exposed a live trading bar")
	}
	a.replayStep(1)
	bar := a.bars[len(a.bars)-1]
	res.Signals = []pine.StrategySignal{{Time: bar.T, Kind: "entry", ID: "Long", Side: 1, Price: bar.C}}
	injectAutoResult(t, a, res)
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = "https://example.invalid"
	spawned := 0
	a.spawn = func(func()) { spawned++ }
	a.strategySignalHook()
	if spawned != 0 || at.SignalT != last.T {
		t.Fatal("replay emitted a historical strategy alert")
	}
}

func TestStartupRefreshDiscardsPendingOldHistory(t *testing.T) {
	a := testApp()
	bars := fakeBars(3000, 60_000)
	a.interval, a.icons.dir = "1m", t.TempDir()
	a.bars, a.atStart = bars[1000:2000], false
	a.feedPage = &feedPage{bars: a.bars}
	a.share.preview = true
	a.view.spacing = minSpacing
	a.bin.HTTP = &http.Client{Transport: &klineCacheTransport{bars: bars}}
	var pending []func()
	a.spawn = func(fn func()) {
		if a.older {
			pending = append(pending, fn)
		}
	}
	tt := newTester(a, true)
	defer tt.Close()
	if len(pending) != 1 {
		t.Fatalf("pending history requests=%d", len(pending))
	}
	a.refreshPreview(a.share, bars[2000:], a.symbol, a.interval)
	pending[0]()
	tt.Frame()
	if len(a.bars) != 1000 || a.bars[0].T != bars[2000].T || !a.older || len(pending) != 2 {
		t.Fatalf("stale history accepted: bars=%d oldest=%d pending=%d loading=%v", len(a.bars), a.bars[0].T, len(pending), a.older)
	}
}

func TestStartupPreviewRenkoBaselineIncludesEveryBrick(t *testing.T) {
	a, _ := armedAuto(t)
	a.set.Chart.Type, a.set.Chart.RenkoBox = "renko", 1
	for i := range a.bars {
		a.bars[i].O, a.bars[i].H, a.bars[i].L, a.bars[i].C = 100, 100, 100, 100
	}
	last := closeLastBar(a)
	a.bars[len(a.bars)-1].C = a.bars[len(a.bars)-2].C + 10
	a.feedPage = &feedPage{bars: a.bars}
	a.share.preview = true
	a.refreshPreview(a.share, a.bars[len(a.bars)-100:], a.symbol, a.interval)
	closed, _, ok := a.closedBarTimes()
	at := a.autoState()
	if !ok || closed <= last.T || at.SignalT != closed || at.LastBarT != closed {
		t.Fatalf("Renko baseline: closed=%d raw=%d signal=%d trading=%d", closed, last.T, at.SignalT, at.LastBarT)
	}
}

func TestStartupShortPageAfterCacheMiss(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.interval = "1m"
	rt := &klineCacheTransport{bars: fakeBars(2*fullPageBars, 60_000)}
	a.bin.HTTP = &http.Client{Transport: rt}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.postModel = func(fn func()) { fn(); cancel() }
	feed := policyFeed{Feed: fakeFeed{bars: rt.bars}, request: a.barFeed(a.symbol).Klines}
	a.feed(ctx, a.share, feed, a.symbol, a.interval, false)
	if calls := rt.calls(); len(calls) != 1 || calls[0] != firstPageBars || len(a.bars) != firstPageBars || a.atStart {
		t.Fatalf("startup requests %v, got %d bars, atStart=%v", calls, len(a.bars), a.atStart)
	}
}

func TestStartupPreviewOnlyPausesBoundRuns(t *testing.T) {
	a, _ := armedAuto(t)
	last := closeLastBar(a)
	eth := newCell(a.cell.saved(), a.set.Chart)
	eth.symbol, eth.interval = "ETHUSDT.P", a.interval
	eth.loading, eth.bars, eth.stream = false, fakeBars(max(600, firstPageBars+100), 3_600_000), live
	eth.share = &sharedFeed{cells: []*cell{eth}, preview: true}
	eth.feedPage = &feedPage{bars: eth.bars}
	a.cells = append(a.cells, eth)
	a.autoRuns = append(a.autoRuns, autoTradeRuntime{On: true, Symbol: eth.symbol, Interval: eth.interval, resync: true})
	run := &a.autoRuns[0]
	if _, _, ok := a.runBarTimes(run); ok {
		t.Fatal("background preview exposed a live bar")
	}
	if got, _, ok := a.runBarTimes(&a.autoTrade); !ok || got != last.T {
		t.Fatal("unrelated live chart paused")
	}
	a.autoTrade.LastBarT = last.T
	a.refreshPreview(eth.share, eth.bars[len(eth.bars)-firstPageBars:], eth.symbol, eth.interval)
	if run.resync || run.LastBarT != eth.bars[len(eth.bars)-1].T || a.autoTrade.LastBarT != last.T {
		t.Fatalf("unexpected cursors on refresh: primary=%d background=%d resync=%v", a.autoTrade.LastBarT, run.LastBarT, run.resync)
	}
}

// previewFeed shows cached bars, lets the test look, then gives the live
// first page and stops.
type previewFeed struct {
	market.Feed
	cached, live []market.Bar
	during       func()
	stop         context.CancelFunc
}

func (f previewFeed) InitialKlines(_ context.Context, _, _ string, _ int, preview func([]market.Bar)) ([]market.Bar, error) {
	if preview != nil {
		preview(slices.Clone(f.cached))
		f.during()
	}
	return slices.Clone(f.live), nil
}

func (f previewFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	return slices.Clone(f.live), nil
}

func (f previewFeed) Stream(ctx context.Context, _, _ string, _ func(market.Bar, bool, int64)) error {
	f.stop()
	return ctx.Err()
}

// A replay carried to a timeframe the cache has shows none of the cached
// bars past where it had got to, and cuts the live bars there once they
// come, whether they carry on from the cached ones or not.
func TestStartupPreviewKeepsCarriedReplayCut(t *testing.T) {
	hours := fakeBars(1200, hourMs)
	fours := bucketed(hours, 4*hourMs)
	for name, cached := range map[string][]market.Bar{"overlapping": hours[:1190], "stale": hours[:850]} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			a.open(a.symbol, "4h")
			barsCome(a, fours)
			k := len(fours) - 40
			a.cutAt(k)
			a.open(a.symbol, "1h")
			at := fours[k+1].T
			ctx, cancel := context.WithCancel(context.Background())
			a.feed(ctx, a.share, previewFeed{cached: cached, live: hours[len(hours)-300:], stop: cancel, during: func() {
				if n := len(a.bars); n > 0 && a.bars[n-1].T >= at {
					t.Fatalf("the preview showed %d bars, to %d, past the replay's %d", n, a.bars[n-1].T, at)
				}
			}}, a.symbol, a.interval, false)
			r := &a.replay
			want := hours[indexAtT(t, hours, at-hourMs)]
			if !r.active || r.restoring() || len(a.bars) == 0 || a.bars[len(a.bars)-1] != want {
				t.Fatalf("replay active %v restoring %v, %d bars", r.active, r.restoring(), len(a.bars))
			}
		})
	}
}

// So does one carried to a timeframe another chart is previewing.
func TestStartupPreviewKeepsJoinedReplayCut(t *testing.T) {
	hours := fakeBars(1200, hourMs)
	fours := bucketed(hours, 4*hourMs)
	for name, cached := range map[string][]market.Bar{"overlapping": hours[:1190], "stale": hours[:850]} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			a.open(a.symbol, "4h")
			barsCome(a, fours)
			k := len(fours) - 40
			a.cutAt(k)
			at := fours[k+1].T
			peer := newCell(a.cell.saved(), a.set.Chart)
			peer.interval, peer.bars, peer.feedPage = "1h", slices.Clone(cached), &feedPage{bars: slices.Clone(cached)}
			f := &sharedFeed{key: a.feedKey(a.symbol, "1h"), preview: true, cells: []*cell{peer}, stop: func() {}}
			peer.share, a.feeds[f.key] = f, f
			a.cells = append(a.cells, peer)
			a.open(a.symbol, "1h")
			if n := len(a.bars); a.share != f || n > 0 && a.bars[n-1].T >= at {
				t.Fatalf("joined the preview with %d bars, past the replay's %d", n, at)
			}
			a.refreshPreview(f, hours[len(hours)-300:], a.symbol, "1h")
			r := &a.replay
			want := hours[indexAtT(t, hours, at-hourMs)]
			if !r.active || r.restoring() || len(a.bars) == 0 || a.bars[len(a.bars)-1] != want {
				t.Fatalf("replay active %v restoring %v, %d bars", r.active, r.restoring(), len(a.bars))
			}
		})
	}
}
