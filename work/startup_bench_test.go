package main

import (
	"context"
	"testing"
	"time"

	"candle/market"
)

type slowStartupFeed struct {
	perBar time.Duration
}

func (f slowStartupFeed) Klines(_ context.Context, _, _ string, _ int64, limit int) ([]market.Bar, error) {
	time.Sleep(f.perBar * time.Duration(limit))
	return fakeBars(limit, 300_000), nil
}
func (f slowStartupFeed) Stream(ctx context.Context, _, _ string, fn func(market.Bar, bool, int64)) error {
	<-ctx.Done()
	return ctx.Err()
}
func (f slowStartupFeed) Symbols(context.Context, ...string) ([]market.Symbol, error) {
	return nil, nil
}
func (f slowStartupFeed) Watch(context.Context, []string, func(market.Ticker)) error { return nil }

// BenchmarkStartupFirstPage measures how long the first bars take to reach
// the application when the venue costs 2ms per requested bar. It is a
// deterministic stand-in for a slow REST route, not a network benchmark.
func BenchmarkStartupFirstPage(b *testing.B) {
	for i := 0; i < b.N; i++ {
		a := testApp()
		posts := make(chan func(), 4)
		a.post = func(fn func()) { posts <- fn }
		ctx, cancel := context.WithCancel(context.Background())
		f := &sharedFeed{key: "bench", stop: cancel, cells: []*cell{a.cell}}
		a.feeds[f.key] = f
		a.cell.share = f
		start := time.Now()
		go a.feed(ctx, f, slowStartupFeed{perBar: 2 * time.Millisecond}, "ETHUSDT", "5m", false)
		(<-posts)()
		b.ReportMetric(float64(time.Since(start).Microseconds()), "first-page-us")
		cancel()
	}
}
