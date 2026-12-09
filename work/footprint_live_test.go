package main

import (
	"context"
	"errors"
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

// liveClient is a client through the system proxy, as the app's.
func liveClient(t *testing.T) *http.Client {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

// TestFootprintArchiveLive sums the newest published UTC day's archive of
// BTC's spot trades, as the chart does, and checks it against the day's
// kline volume. CANDLE_LIVE=1 turns it on.
func TestFootprintArchiveLive(t *testing.T) {
	feed := market.Binance{HTTP: liveClient(t)}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	now := time.Now().UnixMilli()
	for day := now - now%dayMs - dayMs; day > now-4*dayMs; day -= dayMs {
		var sum float64
		rows := 0
		start := time.Now()
		err := feed.DayTrades(ctx, "BTCUSDT", day, func(tr market.Trade) { sum += tr.Qty; rows++ })
		if errors.Is(err, market.ErrNoArchive) {
			t.Logf("%s: not published yet", time.UnixMilli(day).UTC().Format(time.DateOnly))
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		k, err := feed.Klines(ctx, "BTCUSDT", "1d", day, 1)
		if err != nil || len(k) != 1 || k[0].T != day {
			t.Fatalf("the day's kline: %v, %v", k, err)
		}
		off := math.Abs(sum-k[0].V) / k[0].V
		t.Logf("%s: %d trades, %.6f BTC, kline %.6f, off %.4f%%, read in %v",
			time.UnixMilli(day).UTC().Format(time.DateOnly), rows, sum, k[0].V, off*100, took.Round(time.Millisecond))
		if off >= 0.005 {
			t.Fatalf("off by %.4f%%", off*100)
		}
		return
	}
	t.Fatal("no archive in the last three days")
}

// countingFeed counts a feed's pages and archives asked for.
type countingFeed struct {
	market.Binance
	pages, days atomic.Int64
}

func (f *countingFeed) TradesBefore(ctx context.Context, s string, id int64) ([]market.Trade, error) {
	f.pages.Add(1)
	return f.Binance.TradesBefore(ctx, s, id)
}

func (f *countingFeed) DayTrades(ctx context.Context, s string, day int64, fn func(market.Trade)) error {
	f.days.Add(1)
	return f.Binance.DayTrades(ctx, s, day, fn)
}

// TestFootprintLoadLive times BTC's spot footprint from nothing to the 20
// newest hourly bars all in, as the chart brings them, and checks each
// closed one against its kline volume. CANDLE_LIVE=1 turns it on.
func TestFootprintLoadLive(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	feed := &countingFeed{Binance: market.Binance{HTTP: c}}
	bars, err := feed.Klines(ctx, "BTCUSDT", "1h", 0, 20)
	if err != nil || len(bars) != 20 {
		t.Fatalf("klines: %d, %v", len(bars), err)
	}
	var mu sync.Mutex
	fp := newFootprint(0, rowStep(0.01, bars[19].C))
	deliver := func(trades []market.Trade, then func(*footprint)) {
		mu.Lock()
		defer mu.Unlock()
		fp.add(trades, bars, 3_600_000)
		if then != nil {
			then(fp)
		}
	}
	fp.need.Store(bars[0].T)
	fill := &fpFill{tf: feed, sym: "BTCUSDT", pace: spotTradePace, step: fp.step, ivMs: 3_600_000,
		dayIv: true, need: &fp.need, wake: fp.wake, deliver: deliver}
	anchor := make(chan market.Trade, 1)
	start := time.Now()
	go streamTrades(ctx, feed, "BTCUSDT", fill.pace, anchor, deliver)
	go fill.run(ctx, anchor)
	for {
		mu.Lock()
		done := fp.complete(bars[0].T, 3_600_000)
		mu.Unlock()
		if done {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("the bars did not come in: %d pages, %d archives", feed.pages.Load(), feed.days.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
	took := time.Since(start)
	mu.Lock()
	defer mu.Unlock()
	worst := 0.0
	for _, b := range bars[:19] {
		fb := fp.bars[b.T]
		if fb == nil {
			t.Fatalf("no footprint for %d", b.T)
		}
		worst = max(worst, math.Abs(fb.Buy+fb.Sell-b.V)/b.V)
	}
	t.Logf("20 bars from %s UTC in %v: %d pages, %d archives; the closed bars' volume off %.4f%% at most",
		time.UnixMilli(bars[0].T).UTC().Format("01-02 15:04"), took.Round(time.Millisecond), feed.pages.Load(), feed.days.Load(), worst*100)
	if worst >= 0.005 {
		t.Fatalf("off by %.4f%%", worst*100)
	}
}
