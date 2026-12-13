package main

import (
	"context"
	"slices"
	"sync"
	"time"

	"candle/market"
)

// syncBackgroundDef pins a run's strategy definition into both the runtime and
// the saved per-run settings, so a background run can rebuild its script after
// a restart with no chart open. It prefers the frozen definition from the last
// arm; when the run was never armed it reads the bound chart indicator.
func (a *application) syncBackgroundDef(run *autoTradeRuntime, saved *autoRunSettings) {
	kind, params := run.StratKind, run.StratParams
	if kind == "" {
		if cl := a.autoRunCell(run); cl != nil {
			for i := range cl.indicators {
				ind := &cl.indicators[i]
				if ind.ID != run.IndID {
					continue
				}
				if k, ok := kindOf(ind.Kind); ok && strategyKindUsable(k) && k.script != nil {
					kind, params = ind.Kind, ind.Params
				}
				break
			}
		}
	}
	if kind == "" && saved != nil {
		kind, params = saved.BgKind, saved.BgParams
	}
	run.BgKind, run.BgParams = kind, slices.Clone(params)
	if saved != nil {
		saved.BgKind, saved.BgParams = kind, slices.Clone(params)
	}
}

// backgroundFeed is a private K-line source for a background auto run. It is
// deliberately independent of chart tabs: a background strategy keeps trading
// even when its chart is switched away, closed, replaced by a layout/template,
// or never opened at all after a restart. It only fetches public bars through
// the same market feed a chart would use, and touches no UI, indicator or
// alert state, so it cannot perturb anything the user sees on a chart.
//
// Bars are refreshed on a fixed cadence. A strategy mirrors signals only on a
// newly closed bar, so a periodic pull is enough and avoids the connection and
// repaint side effects of the shared WebSocket feed. The newest forming bar is
// included but pollOneAuto ignores it via runBarTimes, exactly as it does for
// a chart cell.
type backgroundFeed struct {
	mu       sync.RWMutex
	bars     []market.Bar
	cancel   context.CancelFunc
	symbol   string
	interval string
}

// newBackgroundFeed starts fetching bars for sym/iv and returns the feed. The
// caller must stop it when the run is disarmed.
func (a *application) newBackgroundFeed(sym, iv string) *backgroundFeed {
	ctx, cancel := context.WithCancel(context.Background())
	f := &backgroundFeed{symbol: sym, interval: iv, cancel: cancel}
	feed := market.Feed(nil)
	if a.backgroundFeedFn != nil {
		feed = a.backgroundFeedFn(sym, iv)
	} else {
		// Intraday composite intervals (e.g. 分时) use a wrapped feed, like a
		// chart's barFeed does.
		feed = intradayFeedOf(a.barFeedOf(sym), iv)
	}
	a.spawn(func() { a.pumpBackgroundFeed(ctx, f, feed, sym, iv) })
	return f
}

// pumpBackgroundFeed loads a full page once, then keeps only the newest slice
// fresh. It never writes to the application state directly: bars land in the
// feed's own mutex-guarded buffer, which the poll reads on the main thread.
func (a *application) pumpBackgroundFeed(ctx context.Context, f *backgroundFeed, feed market.Feed, sym, iv string) {
	got, err := feed.Klines(ctx, sym, iv, 0, fullPageBars)
	if ctx.Err() != nil {
		return
	}
	if err == nil && len(got) > 0 {
		f.mu.Lock()
		f.bars = got
		f.mu.Unlock()
	}
	// Refresh cadence: a closed bar is the smallest signal unit, so half the
	// interval keeps us well within one bar while bounding request volume.
	ivMs := int64(60_000)
	if parsed, ok := market.ParseInterval(iv); ok && parsed.Ms() > 0 {
		ivMs = parsed.Ms()
	}
	pause := time.Duration(ivMs/2) * time.Millisecond
	if pause < 3*time.Second {
		pause = 3 * time.Second
	}
	if pause > 15*time.Second {
		pause = 15 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		got, err = feed.Klines(ctx, sym, iv, 0, fullPageBars)
		if ctx.Err() != nil {
			return
		}
		if err != nil || len(got) == 0 {
			continue
		}
		f.mu.Lock()
		f.bars, _ = merge(f.bars, got)
		f.mu.Unlock()
	}
}

// snapshot returns a copy of the newest bars so pollOneAuto can compute
// signals without holding the lock across the script run.
func (f *backgroundFeed) snapshot() []market.Bar {
	if f == nil {
		return nil
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if len(f.bars) == 0 {
		return nil
	}
	out := make([]market.Bar, len(f.bars))
	copy(out, f.bars)
	return out
}

func (f *backgroundFeed) stop() {
	if f == nil || f.cancel == nil {
		return
	}
	f.cancel()
	f.cancel = nil
}
