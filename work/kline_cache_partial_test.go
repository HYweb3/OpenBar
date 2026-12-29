package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"candle/market"
)

func TestKlineCachePreservesPartialUpstreamError(t *testing.T) {
	for _, end := range []int64{0, 1_000_000_000} {
		cache, root, key, _ := policyFixture(t)
		bars := fakeBars(3, 60_000)
		failure := errors.New("older history unavailable")
		feed := &cachedBarFeed{
			Feed: policyFeed{request: func(context.Context, string, string, int64, int) ([]market.Bar, error) {
				return bars, failure
			}},
			cache: cache, root: root, identity: key, ticket: cache.ticket(key.group()),
		}
		got, err := feed.Klines(context.Background(), key.Symbol, key.Interval, end, 1000)
		if !slices.Equal(got, bars) || !errors.Is(err, failure) {
			t.Fatalf("end=%d: partial bars=%v error=%v", end, got, err)
		}
		if _, ok := cache.read(key.path(root), key); ok {
			t.Fatal("incomplete page was persisted as successful history")
		}
	}
}
