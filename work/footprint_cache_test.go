package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"candle/market"
)

// denseTape is 2000 trades in each of the last n bars, two pages a bar.
func denseTape(bars []market.Bar, n int) *fakeTape {
	f := &fakeTape{}
	id := int64(1)
	for _, b := range bars[len(bars)-n:] {
		for j := range 2000 {
			f.trades = append(f.trades, market.Trade{ID: id, T: b.T + int64(j)*1800,
				Price: b.L + (b.H-b.L)*float64(j*37%2000)/2000, Qty: 0.1 + float64(j%7)*0.3, Buy: j%3 == 0})
			id++
		}
	}
	return f
}

// The bars a footprint had every trade of are cached; a chart opened on
// the market again reads them back, and once the pages reach them its
// trades in reach back to the cache's first bar, without paging its trades.
func TestFootprintCache(t *testing.T) {
	dir := t.TempDir()
	first, tt, _, drain := footprintApp(t)
	first.icons.dir = dir
	tape := denseTape(first.bars, 6)
	first.tradesOf = func(string) (tradeFeed, bool) { return tape, true }
	first.set.Chart.Type = "footprint"
	first.view.spacing = 96
	tt.Frame()
	drain(func() bool { return first.fp != nil && first.fp.complete(first.fp.need.Load(), 3_600_000) })
	tt.Frame()
	newest := first.bars[len(first.bars)-1].T
	from := first.fp.saved[0]
	if first.fp.saved[1] != newest || from > newest-3*3_600_000 || from <= first.fp.since {
		t.Fatalf("cached %v, since %d: want the closed bars after since, up to %d", first.fp.saved, first.fp.since, newest)
	}
	cached := first.fp.bars

	next, tt2, _, drain2 := footprintApp(t)
	next.icons.dir = dir
	again := &fakeTape{trades: tape.trades}
	next.tradesOf = func(string) (tradeFeed, bool) { return again, true }
	next.set.Chart.Type = "footprint"
	next.view.spacing = 200 // the cache's bars, and the newest, in sight
	tt2.Frame()
	if need := next.fp.need.Load(); need < from {
		t.Fatalf("need %d is before the cache", need)
	}
	drain2(func() bool { return next.fp.complete(next.fp.need.Load(), 3_600_000) })
	if next.fp.since != from-1 {
		t.Fatalf("since %d, want the cache's first bar's open %d, less 1", next.fp.since, from)
	}
	if n, without := again.pages(), tape.pages(); n > 3+fpPagesAhead-1 || n >= without { // the newest bar's two pages, one into the cache, and those ahead
		t.Fatalf("%d pages asked for with the bars cached; %d without", n, without)
	}
	for open := from; open < newest; open += 3_600_000 {
		g, w := next.fp.bars[open], cached[open]
		if g == nil || len(g.rows) != len(w.rows) || math.Abs(g.Buy-w.Buy) > 1e-9 || math.Abs(g.Sell-w.Sell) > 1e-9 {
			t.Fatalf("bar %d read back %+v, want %+v", open, g, w)
		}
	}
}

func TestFootprintSaveWithoutCachePath(t *testing.T) {
	t.Chdir(t.TempDir())
	const sentinel = "existing temporary file"
	if err := os.WriteFile(".tmp", []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	fp := newFootprint(0, 1)
	fp.ivMs, fp.since, fp.newest = 1000, -1, 2000
	fp.bars[1000] = &fpBar{rows: map[int64]fpRow{100: {Ask: 1}}}
	var a application
	a.saveFootprint(fp)
	if data, err := os.ReadFile(".tmp"); err != nil || string(data) != sentinel {
		t.Fatalf("synchronous save touched .tmp: %q, %v", data, err)
	}
	a.spawn = func(func()) { t.Fatal("queued a write with an empty cache path") }
	a.saveFootprint(fp)
}

func TestFootprintQueuedSaves(t *testing.T) {
	a := testApp()
	jobs := make(chan func(), 2)
	a.spawn = func(job func()) { jobs <- job }
	fp := newFootprint(0, 1)
	fp.cache, fp.ivMs = filepath.Join(t.TempDir(), "cache.json"), 1000
	fp.since, fp.newest = -1, 2000
	fp.bars[1000] = &fpBar{rows: map[int64]fpRow{100: {Ask: 1}}}
	a.saveFootprint(fp)
	fp.newest = 3000
	fp.bars[1000].rows[100] = fpRow{Ask: 2}
	a.saveFootprint(fp)
	if len(jobs) != 1 {
		t.Fatalf("%d writers for one file", len(jobs))
	}
	if _, err := os.Stat(fp.cache); !os.IsNotExist(err) {
		t.Fatalf("file before worker: %v", err)
	}
	if island, bars, ok := readFootprintCache(fp.cache, 1000, 1); !ok || island.to != 3000 || bars[1000].Buy != 2 {
		t.Fatal("reopened chart missed pending snapshot")
	}
	done := make(chan struct{})
	go func() { (<-jobs)(); close(done) }()
	for i := range 100 {
		fp.bars[1000].rows[100] = fpRow{Ask: float64(i)}
	}
	<-done
	if island, bars, ok := readFootprintCache(fp.cache, 1000, 1); !ok || island.to != 3000 || bars[1000].Buy != 2 {
		t.Fatal("last snapshot did not reach disk")
	}
	if _, err := os.Stat(fp.cache); err != nil {
		t.Fatal(err)
	}
}

// The cache keeps the newest fpCacheDays UTC days of bars, however far back
// the trades in reach.
func TestFootprintCacheKeepsDays(t *testing.T) {
	a := testApp()
	a.spawn = nil
	a.icons.dir = t.TempDir()
	const h = 3_600_000
	fp := newFootprint(0, 1)
	fp.cache, fp.ivMs = a.footprintCache("BTCUSDT", h, 1), h
	bars := []market.Bar{{T: fillDay - 20*dayMs}}
	var trades []market.Trade
	for i, at := int64(1), fillDay-10*dayMs; at <= fillDay+5*h; i, at = i+1, at+h {
		trades = append(trades, market.Trade{ID: i, T: at, Price: 100, Qty: 1})
	}
	fp.add(trades, bars, h)
	fp.cover(math.MinInt64)
	a.saveFootprint(fp)
	data, err := os.ReadFile(fp.cache)
	if err != nil {
		t.Fatal(err)
	}
	var c fpCacheFile
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.From != fillDay-(fpCacheDays-1)*dayMs || c.To != fillDay+5*h || len(c.Bars) != (fpCacheDays-1)*24+5 {
		t.Fatalf("cached [%d, %d) in %d bars, want [%d, %d)", c.From, c.To, len(c.Bars), fillDay-(fpCacheDays-1)*dayMs, fillDay+5*h)
	}
	s, _, ok := readFootprintCache(fp.cache, h, 1)
	if !ok || s.first.T != c.From {
		t.Fatalf("read back %+v, %v: its first trade not the first bar's", s, ok)
	}
}
