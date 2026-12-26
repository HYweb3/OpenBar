package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

// The bars a script's request.security asks for that its chart has not:
// another market's, or a shorter bar size's. Asking starts their load and
// live stream; each time they change the scripts run again, from secRev in
// their environment's key. A replay sees only the bars closed by its bar.

// securityFeed is one market's bars at one bar size for request.security.
type securityFeed struct {
	bars    []market.Bar
	loading bool
	err     string
	used    time.Time
	stop    context.CancelFunc
}

// securityIdle is how long a feed no script asked for lives on.
const securityIdle = 5 * time.Minute

// securityBars answers request.security for sym at tf (Pine's bar size) on
// the main thread.
func (a *application) securityBars(sym, tf string) ([]market.Bar, error) {
	iv, ok := pine.IntervalKey(tf)
	if !ok {
		return nil, errors.New(lang.F("认不出周期 %s", tf))
	}
	if secondsKey(iv) && !a.hasSeconds(sym) {
		return nil, errors.New(lang.F("%s 没有秒级 K 线", sym))
	}
	key := sym + " " + iv
	f := a.secFeeds[key]
	if f == nil {
		f = a.startSecurityFeed(key, sym, iv)
	}
	f.used = time.Now()
	switch {
	case f.err != "":
		return nil, errors.New(f.err)
	case f.loading:
		return nil, pine.ErrSecurityPending
	}
	return f.bars, nil
}

// replaySecurity is securityBars cut to the bars closed by the replay's.
func (a *application) replaySecurity(end int64) func(sym, tf string) ([]market.Bar, error) {
	return func(sym, tf string) ([]market.Bar, error) {
		bars, err := a.securityBars(sym, tf)
		if err != nil {
			return nil, err
		}
		iv, _ := pine.IntervalKey(tf)
		ms := int64(0)
		if v, ok := market.ParseInterval(iv); ok {
			ms = v.Ms()
		}
		n := len(bars)
		for n > 0 && bars[n-1].T+ms > end {
			n--
		}
		if n == 0 {
			return nil, errors.New(lang.T("回放到的时间之前没有这些 K 线"))
		}
		return bars[:n:n], nil
	}
}

func (a *application) startSecurityFeed(key, sym, iv string) *securityFeed {
	now := time.Now()
	for k, old := range a.secFeeds {
		if now.Sub(old.used) > securityIdle {
			old.stop()
			delete(a.secFeeds, k)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	f := &securityFeed{loading: true, used: now, stop: stop}
	if a.secFeeds == nil {
		a.secFeeds = map[string]*securityFeed{}
	}
	a.secFeeds[key] = f
	feed := a.compareBarFeed(sym)
	land := func(apply func()) {
		a.post(func() {
			if a.secFeeds[key] != f {
				return
			}
			apply()
			a.secRev++
			for _, cl := range a.windowCells() {
				if cl.chartEl.Valid() {
					cl.repaintData()
					cl.legendRevision.Update(func(v uint64) uint64 { return v + 1 })
				}
			}
			a.publishUI()
		})
	}
	a.spawn(func() {
		bars, err := feed.Klines(ctx, sym, iv, 0, 1000)
		if ctx.Err() != nil {
			return
		}
		land(func() {
			f.loading = false
			if err != nil {
				f.err = shorten(errText(err), 160)
				return
			}
			f.bars = slices.Clone(bars)
		})
		if err != nil {
			return
		}
		pause := time.Second
		for ctx.Err() == nil {
			_ = feed.Stream(ctx, sym, iv, func(bar market.Bar, _ bool, _ int64) {
				pause = time.Second
				land(func() { f.bars, _ = merge(f.bars, []market.Bar{bar}) })
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			pause = min(pause*2, 30*time.Second)
			if got, err := feed.Klines(ctx, sym, iv, 0, 1000); err == nil && len(got) > 0 {
				land(func() { f.bars, _ = merge(f.bars, got) })
			}
		}
	})
	return f
}
