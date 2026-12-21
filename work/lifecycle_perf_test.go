package main

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

func TestFeedPageSharedAcrossReplayAndBackfill(t *testing.T) {
	a := testApp()
	bars := fakeBars(100, 3_600_000)
	f := a.share
	posts := make(chan func(), 2)
	a.post = func(fn func()) { posts <- fn }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.feed(ctx, f, fakeFeed{bars: bars}, a.symbol, a.interval, false)
	(<-posts)()
	(<-posts)()
	a.setLayout("4")
	for _, c := range a.cells {
		if &c.bars[0] != &a.bars[0] {
			t.Fatal("joining chart copied the feed page")
		}
	}
	backfilled, replaying := a.cells[1], a.cells[2]
	a.on(backfilled, func() { a.olderCame([]market.Bar{{T: bars[0].T - 3_600_000}}, nil) })
	a.on(replaying, func() { a.cutAt(25) })
	next := bars[len(bars)-1]
	next.T += 3_600_000
	a.receiveBars(f, []market.Bar{next}, false)
	// The market's other charts follow the replay, cut at its time.
	if len(backfilled.live()) != 102 || len(backfilled.bars) != 27 || len(replaying.bars) != 26 || len(replaying.live()) != 101 || len(a.cells[3].bars) != 26 {
		t.Fatal("feed delivery lost the backfill or replay cut")
	}
	if &backfilled.live()[0] == &a.live()[0] || &replaying.live()[0] != &a.live()[0] || &a.cells[3].live()[0] != &a.live()[0] {
		t.Fatal("incorrect sharing after append")
	}
	for _, c := range a.cells {
		if c.live()[len(c.live())-1] != next {
			t.Fatal("tick did not reach all charts")
		}
	}
}

func TestQuoteContextPrunesStaleMarkets(t *testing.T) {
	a := testApp()
	today := a.dayStart(time.Now())
	a.dayOpens["old"] = dayOpen{day: today - 1}
	a.dayOpens[a.symbol] = dayOpen{day: today, price: 100}
	for i := range 130 {
		a.ext[fmt.Sprint(i)] = extState{}
	}
	a.ext[a.symbol] = extState{}
	a.refreshQuoteContext()
	if _, ok := a.dayOpens["old"]; ok || a.dayOpens[a.symbol].price != 100 {
		t.Fatal("wrong daily opens after refresh")
	}
	if _, ok := a.ext[a.symbol]; !ok || len(a.ext) != 1 {
		t.Fatal("extended-hours pruning lost the active market or retained stale markets")
	}
}

func BenchmarkLifecycleWindows(b *testing.B) {
	bars := fakeBars(5000, 60_000)
	src := source(bars, "close")
	out := [][]float64{make([]float64, len(bars)), make([]float64, len(bars)), make([]float64, len(bars))}
	for _, tc := range []struct {
		name string
		run  func()
	}{
		{"SMA200", func() { calcMA(bars, src, []float64{200}, out, 0) }},
		{"BOLL50", func() { calcBOLL(bars, src, []float64{50, 2}, out, 0) }},
		{"HighestLowest100", func() { calcKDJ(bars, nil, []float64{100, 3, 3}, out, 0) }},
		{"Stdev50", func() {
			rollingDeviation(src, len(bars), 0, 50, func(i int, _, dev float64) { out[0][i] = dev })
		}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				tc.run()
			}
			if math.IsNaN(out[0][len(bars)-1]) {
				b.Fatal("missing last value")
			}
		})
	}
}

func BenchmarkLifecycleSearchShape(b *testing.B) {
	var box searchBox
	font := ui.Font{Size: 14}
	for b.Loop() {
		if len(box.lay("NASDAQ 英伟达 NVDA", font)) == 0 {
			b.Fatal("empty glyph run")
		}
	}
}

func BenchmarkLifecycleHideTab(b *testing.B) {
	a := testApp()
	a.setLayout("4")
	quickTab(a)
	a.set.Chart.Type = "heikin"
	for _, c := range a.tabs[0].cells {
		c.bars = fakeBars(5000, 60_000)
	}
	ind := indicator{ID: 1, Kind: "boll", Params: []float64{50, 2}}
	var before, after runtime.MemStats
	var sumBefore, sumAfter uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		a.showTab(0)
		for _, c := range a.cells {
			a.on(c, func() {
				if s := a.seriesFor(&ind); math.IsNaN(s.at(1, 4999)) || len(c.dispCache.bars) != 5000 {
					b.Fatal("missing transformed bars or bands")
				}
			})
		}
		runtime.GC()
		runtime.ReadMemStats(&before)
		b.StartTimer()
		a.showTab(1)
		b.StopTimer()
		runtime.GC()
		runtime.ReadMemStats(&after)
		sumBefore += before.HeapAlloc
		sumAfter += after.HeapAlloc
		runtime.KeepAlive(a)
		b.StartTimer()
	}
	b.ReportMetric(float64(sumBefore)/float64(b.N), "heap-before-B/op")
	b.ReportMetric(float64(sumAfter)/float64(b.N), "heap-after-B/op")
	b.ReportMetric((float64(sumBefore)-float64(sumAfter))/float64(b.N), "heap-released-B/op")
}
