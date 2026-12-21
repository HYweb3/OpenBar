package main

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"candle/market"
)

// securityApp is a test app whose request.security bars of other markets
// come from bars by market, and whose background work runs, its results
// waiting in posts.
func securityApp(t *testing.T, bars map[string][]market.Bar) (*application, chan func(), *[]string) {
	t.Helper()
	a, _ := customApp(t)
	posts := make(chan func(), 64)
	var mu sync.Mutex
	var asked []string
	feed := &mockCompareFeed{klinesFn: func(_ context.Context, sym, iv string, _ int64, _ int) ([]market.Bar, error) {
		mu.Lock()
		asked = append(asked, sym+" "+iv)
		mu.Unlock()
		return bars[sym+" "+iv], nil
	}, streamCh: make(chan market.Bar)}
	a.compareFeed = func(string) market.Feed { return feed }
	a.post = func(fn func()) { posts <- fn }
	var wg sync.WaitGroup
	a.spawn = func(fn func()) { wg.Go(fn) }
	t.Cleanup(func() {
		for _, f := range a.secFeeds {
			f.stop()
		}
		wg.Wait()
	})
	return a, posts, &asked
}

func drainPosts(t *testing.T, posts chan func(), done func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !done() {
		select {
		case fn := <-posts:
			fn()
		case <-deadline:
			t.Fatal("timed out")
		}
	}
}

// A script of the user's reading another market: drawing the chart asks
// for its bars, and once they come the script runs again and plots them,
// each hour the other market's hour closed with it. A replay sees no bar
// of the other market after its own.
func TestSecurityOtherMarketOnTheChart(t *testing.T) {
	eth := fakeBars(600, 3_600_000)
	for i := range eth {
		eth[i].C = 1000 + float64(i)
	}
	a, posts, asked := securityApp(t, map[string][]market.Bar{"ETHUSDT 1h": eth})
	key, err := a.saveScript("", "//@version=6\nindicator(\"ETH 对照\")\nplot(request.security(\"BINANCE:ETHUSDT\", \"60\", close), \"ETH\")\n")
	if err != nil {
		t.Fatal(err)
	}
	k, _ := kindOf(key)
	a.addIndicator(k)
	ind := findInd(a, key)
	tt := newTester(a, false)
	drainPosts(t, posts, func() bool { f := a.secFeeds["ETHUSDT 1h"]; return f != nil && !f.loading })
	tt.Frame()
	s := a.series[ind.ID]
	if s == nil || s.vm == nil || s.vm.Err != nil {
		t.Fatalf("series %+v", s)
	}
	for _, i := range []int{0, 299, 599} {
		if got := s.at(0, i); got != eth[i].C {
			t.Fatalf("bar %d: %v, want ETH's %v", i, got, eth[i].C)
		}
	}
	if len(*asked) != 1 || (*asked)[0] != "ETHUSDT 1h" {
		t.Fatalf("asked %v", *asked)
	}

	a.cutAt(300)
	tt.Frame()
	env, _ := a.pineEnv()
	cut, err := env.Security("ETHUSDT", "60")
	if err != nil || len(cut) != 301 || cut[300].T != a.bars[300].T {
		t.Fatalf("replay gave %d bars, %v", len(cut), err)
	}
	s = a.series[ind.ID]
	if got := s.at(0, 300); got != eth[300].C || len(s.out[0]) != 301 {
		t.Fatalf("replay's newest bar: %v of %d, want %v", got, len(s.out[0]), eth[300].C)
	}
	if !math.IsNaN(a.series[ind.ID].at(0, 301)) {
		t.Fatal("replay plotted past its bar")
	}
}
