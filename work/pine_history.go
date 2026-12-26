package main

import (
	"context"

	"candle/market"
)

const maxPineHistoryPages = 20

func (c *cell) resetPineHistory() {
	c.pineHistoryFrom, c.pineHistoryPages, c.pineHistoryStopped = 0, 0, false
}

// recoverPineHistory first uses covered local history, then requests older bars
// from the feed when the cache cannot supply them.
func (a *application) recoverPineHistory() {
	if a.replay.active || a.set.Chart.Type == "renko" || a.loading || a.older || len(a.bars) == 0 || a.ctx.Err() != nil || a.pineHistoryStopped {
		return
	}
	before := a.bars[0].T
	if a.pineHistoryFrom == before {
		return
	}
	a.pineHistoryFrom, a.older = before, true
	c, ctx, gen, sym, iv, feed := a.cell, a.ctx, a.gen, a.symbol, a.interval, a.barFeed(a.symbol)
	allowNetwork := a.pineHistoryPages < maxPineHistoryPages
	a.spawn(func() {
		var got []market.Bar
		if cached, ok := feed.(interface {
			CachedHistoryBefore(context.Context, string, string, int64) []market.Bar
		}); ok {
			got = cached.CachedHistoryBefore(ctx, sym, iv, before)
		}
		network := len(got) == 0 && allowNetwork && ctx.Err() == nil
		var err error
		if network {
			got, err = feed.Klines(ctx, sym, iv, before-1, fullPageBars)
		}
		a.postStream(sym, c, func() {
			if gen != c.gen {
				return
			}
			a.on(c, func() {
				a.older = false
				if network {
					a.pineHistoryPages++
				}
				if ctx.Err() != nil || a.replay.active || a.set.Chart.Type == "renko" || len(a.bars) == 0 || a.bars[0].T != before {
					return
				}
				if network && (err != nil || len(got) < fullPageBars) {
					a.pineHistoryStopped = true
				}
				if err != nil {
					a.historyChanged() // the backtest's range may still want the page
					return
				}
				if len(got) == 0 {
					a.pineHistoryStopped = true
					return
				}
				a.olderCame(got, nil)
				if a.bars[0].T == before {
					a.pineHistoryStopped = true
					return
				}
				a.refreshIndicator()
			})
		})
	})
}
