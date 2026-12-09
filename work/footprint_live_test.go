package main

import (
	"context"
	"math"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"candle/market"
)

// TestFootprintLive builds the footprint of the last closed minute of
// Binance's BTC, spot and perpetual, as the chart does: the stream's first
// trade the anchor, paged back past the minute's open. What it counts must
// be the minute's volume. CANDLE_LIVE=1 turns it on.
func TestFootprintLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	c := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	for _, tc := range []struct {
		sym  string
		feed interface {
			market.Feed
			tradeFeed
		}
		pace *pacer
	}{
		{"BTCUSDT", market.Binance{HTTP: c}, spotTradePace},
		{"BTCUSDT.P", market.Perp{HTTP: c}, perpTradePace},
	} {
		t.Run(tc.sym, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			bars, err := tc.feed.Klines(ctx, tc.sym, "1m", 0, 3)
			if err != nil || len(bars) < 2 {
				t.Fatalf("klines: %v, %v", bars, err)
			}
			bar := bars[len(bars)-2] // the newest closed
			var mu sync.Mutex
			fp := newFootprint(0, rowStep(0, bar.C))
			pages := 0
			deliver := func(trades []market.Trade, then func(*footprint)) {
				mu.Lock()
				defer mu.Unlock()
				fp.add(trades, bars, 60_000)
				if then != nil {
					then(fp)
				}
				if len(trades) >= 1000 {
					pages++
				}
			}
			var need atomic.Int64
			need.Store(bar.T)
			anchor := make(chan market.Trade, 1)
			start := time.Now()
			go streamTrades(ctx, tc.feed, tc.sym, tc.pace, anchor, deliver)
			fill := &fpFill{tf: tc.feed, sym: tc.sym, pace: tc.pace, step: fp.step, ivMs: 60_000, need: &need, wake: make(chan struct{}), deliver: deliver}
			go fill.run(ctx, anchor)
			for {
				mu.Lock()
				done := fp.complete(bar.T, 60_000)
				mu.Unlock()
				if done {
					break
				}
				if ctx.Err() != nil {
					t.Fatal("the minute's trades did not come in")
				}
				time.Sleep(50 * time.Millisecond)
			}
			mu.Lock()
			b := fp.bars[bar.T]
			got := b.Buy + b.Sell
			rows := len(b.rows)
			mu.Unlock()
			off := math.Abs(got-bar.V) / bar.V
			t.Logf("%s %s: trades %.6f, kline volume %.6f, off %.4f%%, %d rows of %g, %d full pages, %v",
				tc.sym, time.UnixMilli(bar.T).UTC().Format("15:04"), got, bar.V, off*100, rows, fp.step, pages, time.Since(start).Round(time.Millisecond))
			if off >= 0.005 {
				t.Fatalf("off by %.4f%%", off*100)
			}
		})
	}
}
