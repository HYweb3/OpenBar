package main

import (
	"context"
	"math"
	"slices"

	"candle/lang"
	"candle/market"
)

const (
	maxPineHistoryPages = 20
	// maxScriptBars ends the download for what a script's windows take.
	maxScriptBars = maxPineHistoryPages * fullPageBars
)

// wantsOlder is whether loadOlder goes on though the first bar is far off
// screen: for the backtest's range, or a script's windows.
func (a *application) wantsOlder() bool {
	return a.strategyFill() == fillLoading ||
		slices.ContainsFunc(a.indicators, func(ind indicator) bool { return a.scriptFill(&ind) == fillLoading })
}

// scriptFill is how the bars stand that ind's script takes for those on
// screen: a VIDYA of 5000 needs as many before the first one shown (#261).
// A strategy's trades would change with them: its range asks for its own.
func (a *application) scriptFill(ind *indicator) strategyFill {
	k, ok := kindOf(ind.Kind)
	s := a.series[ind.ID]
	bars, _ := a.displayBars()
	n := len(bars)
	if !ok || k.script == nil || k.script.IsStrategy || !a.indShown(ind) || n == 0 || s == nil || s.vm == nil || s.vm.Err != nil || s.n != n || s.first != bars[0].T {
		return fillNone
	}
	from, _, _ := a.visibleSpan()
	switch {
	case s.vm.Short < min(from, n-1):
		return fillNone
	case a.atStart:
		return fillShort
	case s.vm.Reach > maxScriptBars || len(a.bars) >= maxScriptBars:
		return fillCapped
	case a.olderFails >= maxOlderFails:
		return fillFailed
	}
	return fillLoading
}

// scriptFillNote says why ind has a plot without a value at the newest bar,
// as its script takes more bars than there are; "" otherwise.
func (a *application) scriptFillNote(ind *indicator) string {
	fill := a.scriptFill(ind)
	if fill == fillNone {
		return ""
	}
	s := a.series[ind.ID]
	if s.vm.Short < s.n-1 || !slices.ContainsFunc(s.out, func(o []float64) bool { return math.IsNaN(o[s.n-1]) }) {
		return ""
	}
	switch fill {
	case fillShort:
		return lang.F("需要 %d 根 K 线，数据源只有 %d 根", s.vm.Reach, s.n)
	case fillCapped:
		return lang.F("需要 %d 根 K 线，最多加载 %d 根", s.vm.Reach, maxScriptBars)
	case fillFailed:
		return lang.F("需要 %d 根 K 线，历史没下载下来", s.vm.Reach)
	}
	return lang.F("正在下载历史 K 线…%d / %d", s.n, s.vm.Reach)
}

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
					a.restoreReplay() // it may have waited for the page
					return
				}
				if network && (err != nil || len(got) < fullPageBars) {
					a.pineHistoryStopped = true
				}
				if err != nil && len(got) == 0 {
					a.historyChanged() // the backtest's range may still want the page
					return
				}
				if len(got) == 0 {
					a.pineHistoryStopped = true
					return
				}
				a.olderCame(got, err)
				if a.bars[0].T == before {
					a.pineHistoryStopped = true
					return
				}
				a.refreshIndicator()
			})
		})
	})
}
