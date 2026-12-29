package main

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"candle/market"
)

// listFeed has bars at 100 of any market, hourly or daily, to now.
type listFeed struct {
	market.Feed
	now  *time.Time
	mu   sync.Mutex
	asks map[string]int
}

func (f *listFeed) Klines(_ context.Context, sym, iv string, _ int64, _ int) ([]market.Bar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	step := time.Hour
	if iv == "1d" {
		step = 24 * time.Hour
	} else {
		f.asks[sym]++
	}
	open := f.now.UTC().Truncate(step)
	var bars []market.Bar
	for i := 99; i >= 0; i-- {
		bars = append(bars, market.Bar{T: open.Add(-time.Duration(i) * step).UnixMilli(), O: 100, H: 100, L: 100, C: 100, V: 10})
	}
	return bars, nil
}

func listAlertApp(t *testing.T) (*application, *listFeed, *time.Time) {
	t.Helper()
	a := testApp()
	now := time.Now().Truncate(time.Hour).Add(10 * time.Minute)
	f := &listFeed{now: &now, asks: map[string]int{}}
	a.compareFeed = func(string) market.Feed { return f }
	a.addDeck("Mine", []watchGroup{{Name: "x", Symbols: []string{"ETHUSDT", "SOLUSDT", "US:AAPL"}}}, nil)
	for _, s := range []string{"ETHUSDT", "SOLUSDT", "US:AAPL"} {
		a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 100}
	}
	return a, f, &now
}

func (a *application) quoteAt(sym string, last float64) {
	q := a.quotes[sym]
	q.Last = last
	a.quotes[sym] = q
}

// An alert set on a watchlist from the form fires on each of its markets by
// itself, on prices as they come and with no chart of it open, once each.
func TestAlertOverWatchlist(t *testing.T) {
	a, feed, now := listAlertApp(t)
	tt := newTester(a, true)
	a.openAlerts(0)
	tt.Frame()
	a.pickAlertScope(deckPrefix + "Mine")
	tt.Frame()
	click(t, tt, "上穿")
	click(t, tt, "创建警报")
	al := a.set.Alerts[len(a.set.Alerts)-1]
	if al.List != "deck:Mine" || al.Symbol != "" || al.Interval != "1h" || al.IndKind != "roc" || al.Price != 3 || !al.Once || !al.valid() {
		t.Fatalf("the form set %+v", al)
	}
	if !slices.Contains(a.quotedSymbols(), "US:AAPL") {
		t.Fatal("the list's prices are not followed")
	}

	a.spawn = func(f func()) { f() }
	a.notices = nil
	a.checkListAlerts(*now)
	a.quoteAt("ETHUSDT", 102)
	a.quoteAt("SOLUSDT", 104)
	a.checkListAlerts(now.Add(5 * time.Second))
	if len(a.notices) != 1 || !strings.Contains(a.notices[0].text, "SOLUSDT") {
		t.Fatalf("told %+v, want SOLUSDT's move", a.notices)
	}
	a.quoteAt("SOLUSDT", 100)
	a.checkListAlerts(now.Add(10 * time.Second))
	a.quoteAt("SOLUSDT", 105)
	a.quoteAt("ETHUSDT", 103.5)
	a.checkListAlerts(now.Add(15 * time.Second))
	al = a.set.Alerts[len(a.set.Alerts)-1]
	if len(a.notices) != 2 || !strings.Contains(a.notices[1].text, "ETHUSDT") || al.Fired != "SOLUSDT ETHUSDT" || !al.Active {
		t.Fatalf("told %+v, alert %+v", a.notices, al)
	}
	if feed.asks["ETHUSDT"] != 1 {
		t.Fatalf("asked for ETHUSDT's bars %d times within one bar", feed.asks["ETHUSDT"])
	}
	tt.Frame()
	if !tt.HasText("已触发 2 个品种") {
		t.Fatalf("the list of alerts does not count them: %q", tt.Texts())
	}

	// The next bar, on the market whose price moves, not on one standing still.
	*now = now.Add(time.Hour)
	a.quoteAt("US:AAPL", 104)
	a.checkListAlerts(*now)
	if n := feed.asks["US:AAPL"]; n != 2 {
		t.Fatalf("asked for US:AAPL's bars %d times over two bars", n)
	}
	a.checkListAlerts(now.Add(5 * time.Second))
	if al = a.set.Alerts[len(a.set.Alerts)-1]; al.Active || len(a.notices) != 3 {
		t.Fatalf("every market fired, yet %+v; told %+v", al, a.notices)
	}
}

// The user's own scripts are worked out for the list's markets in parallel,
// their request.security too; what held before a restart is not told again.
func TestScriptAlertOverWatchlist(t *testing.T) {
	a, _, now := listAlertApp(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Far.pine"), `//@version=6
indicator("Far")
far = close / request.security(syminfo.tickerid, "D", close[1])
alertcondition(far > 1.02, "Far", "far")
plot(far)
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	t.Cleanup(func() { a.takeScripts(nil, true) })
	var mu sync.Mutex // the main thread
	var wg sync.WaitGroup
	a.post = func(f func()) { mu.Lock(); defer mu.Unlock(); f() }
	a.spawn = func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	check := func(at time.Time) {
		a.post(func() { a.checkListAlerts(at) })
		wg.Wait()
	}
	al := priceAlert{List: "deck:Mine", Interval: "1h", Cond: "cond", IndKind: "pine:Far", IndLabel: "Far"}
	al.And[0] = alertPart{Cond: "above", Price: 50}
	a.quoteAt("ETHUSDT", 103)
	a.quoteAt("SOLUSDT", 101)
	a.addAlert(al)
	a.notices = nil
	check(*now)
	check(now.Add(5 * time.Second))
	if len(a.notices) != 1 || !strings.Contains(a.notices[0].text, "ETHUSDT") {
		t.Fatalf("told %+v, want ETHUSDT's", a.notices)
	}
	check(now.Add(10 * time.Second))
	a.listAlerts, a.notices = nil, nil // as after a restart
	check(now.Add(time.Minute))
	check(now.Add(time.Minute + 5*time.Second))
	if len(a.notices) != 0 {
		t.Fatalf("told again after a restart: %+v", a.notices)
	}
	a.quoteAt("SOLUSDT", 103)
	check(now.Add(time.Minute + 10*time.Second))
	if len(a.notices) != 1 || !strings.Contains(a.notices[0].text, "SOLUSDT") {
		t.Fatalf("told %+v, want SOLUSDT's", a.notices)
	}
}
