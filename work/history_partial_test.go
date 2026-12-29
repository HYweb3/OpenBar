package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"candle/market"
)

type partialChartFeed struct {
	market.Feed
	bars []market.Bar
	err  error
	stop context.CancelFunc
}

func (f partialChartFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	return slices.Clone(f.bars), f.err
}

func (f partialChartFeed) Stream(ctx context.Context, _, _ string, _ func(market.Bar, bool, int64)) error {
	f.stop()
	return ctx.Err()
}

func TestChartInitialPartialHistoryRemainsVisible(t *testing.T) {
	a := testApp()
	a.bars, a.feedPage, a.loading, a.atStart = nil, nil, true, false
	bars := fakeBars(90, 3_600_000)
	failure := errors.New("older history unavailable")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.feed(ctx, a.share, partialChartFeed{bars: bars, err: failure, stop: cancel}, a.symbol, a.interval, false)
	tt := newTester(a, true)
	defer tt.Close()
	if !slices.Equal(a.bars, bars) || a.atStart || a.loading || a.err != failure.Error() || a.feeds[a.share.key] != a.share {
		t.Fatalf("partial chart: bars=%d atStart=%v loading=%v error=%q", len(a.bars), a.atStart, a.loading, a.err)
	}
	if tt.Image() == nil {
		t.Fatal("partial history did not render")
	}
}

func TestChartOlderPartialHistoryRemainsRetryable(t *testing.T) {
	a := testApp()
	bars := fakeBars(800, 60_000)
	a.bars, a.atStart = slices.Clone(bars[200:]), false
	a.older = true
	a.olderCame(bars[:200], errors.New("older history unavailable"))
	tt := newTester(a, true)
	defer tt.Close()
	if !slices.Equal(a.bars, bars) || a.atStart || a.older || a.olderFails != 1 || time.Since(a.olderFailed) > olderPause {
		t.Fatalf("partial older page: bars=%d atStart=%v loading=%v failures=%d", len(a.bars), a.atStart, a.older, a.olderFails)
	}
	if tt.Image() == nil {
		t.Fatal("partial older page did not render")
	}
}

// previewedFeed shows cached bars first, as the cache does.
type previewedFeed struct {
	partialChartFeed
	cached []market.Bar
}

func (f previewedFeed) InitialKlines(_ context.Context, _, _ string, _ int, preview func([]market.Bar)) ([]market.Bar, error) {
	if preview != nil {
		preview(f.cached)
	}
	return slices.Clone(f.bars), f.err
}

// The newest bars that came without the older ones replace the cached, and
// the chart goes on to the stream rather than waiting for the rest.
func TestChartPartialHistoryGoesLiveAfterCachedBars(t *testing.T) {
	a := testApp()
	a.bars, a.feedPage, a.loading = nil, nil, true
	bars := fakeBars(500, 3_600_000)
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	streaming := false
	stop := func() { streaming = true; cancel() }
	a.feed(ctx, a.share, previewedFeed{partialChartFeed{bars: bars[400:], err: errors.New("older history unavailable"), stop: stop}, bars[:450]}, a.symbol, a.interval, false)
	if !streaming || !slices.Equal(a.bars, bars) || a.atStart {
		t.Fatalf("streaming=%v bars=%d atStart=%v, want all %d live", streaming, len(a.bars), a.atStart, len(bars))
	}
}

// droppedFeed's stream drops once; the bars missed meanwhile come in part.
type droppedFeed struct {
	market.Feed
	first, after []market.Bar
	asked        int
	streams      int
	stop         context.CancelFunc
}

func (f *droppedFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	if f.asked++; f.asked == 1 {
		return slices.Clone(f.first), nil
	}
	return slices.Clone(f.after), errors.New("older history unavailable")
}

func (f *droppedFeed) Stream(ctx context.Context, _, _ string, _ func(market.Bar, bool, int64)) error {
	if f.streams++; f.streams > 1 {
		f.stop()
	}
	return errors.New("dropped")
}

func TestChartReconnectKeepsPartialNewestBars(t *testing.T) {
	a := testApp()
	a.bars, a.feedPage, a.loading = nil, nil, true
	bars := fakeBars(410, 3_600_000)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.feed(ctx, a.share, &droppedFeed{first: bars[:400], after: bars[390:], stop: cancel}, a.symbol, a.interval, false)
	if !slices.Equal(a.bars, bars) {
		t.Fatalf("%d bars after reconnecting, want %d", len(a.bars), len(bars))
	}
}

// A chart whose older bars did not come is live, not failed; so are a
// comparison and another market's bars in a script.
func TestPartialHistoryIsUsable(t *testing.T) {
	a := testApp()
	bars := fakeBars(90, 3_600_000)
	failure := errors.New("older history unavailable")
	tt := newTester(a, true)
	defer tt.Close()

	a.err, a.stream = failure.Error(), live
	a.publishUI()
	tt.Frame()
	if tt.HasText("加载失败") || !tt.HasText("实时") {
		t.Error("a live chart with bars reads as failed")
	}

	posts := make(chan func(), 64)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }
	a.compareFeed = func(string) market.Feed { return stillFeed{bars: bars, err: failure} }
	a.addCompare("ETHUSDT")
	defer a.stopCompares()
	f := a.startSecurityFeed("ETHUSDT 1h", "ETHUSDT", "1h")
	defer f.stop()
	drainPosts(t, posts, func() bool { return !f.loading && !a.compares[0].Loading })
	if cs := a.compares[0]; len(cs.Bars) != len(bars) || cs.Err != "" || cs.AtStart {
		t.Errorf("comparison: %d bars, error %q, at start %v", len(cs.Bars), cs.Err, cs.AtStart)
	}
	if len(f.bars) != len(bars) || f.err != "" {
		t.Errorf("request.security: %d bars, error %q", len(f.bars), f.err)
	}
}

// stillFeed has a page in part and a stream that says nothing.
type stillFeed struct {
	market.Feed
	bars []market.Bar
	err  error
}

func (f stillFeed) Klines(context.Context, string, string, int64, int) ([]market.Bar, error) {
	return slices.Clone(f.bars), f.err
}

func (f stillFeed) Stream(ctx context.Context, _, _ string, _ func(market.Bar, bool, int64)) error {
	<-ctx.Done()
	return ctx.Err()
}
