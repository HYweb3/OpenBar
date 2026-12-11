package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

func tr(price, qty float64, buy bool, t int64) market.Trade {
	return market.Trade{T: t, Price: price, Qty: qty, Buy: buy}
}

// lib/engine/microstructure.ts's samples: heavy selling into a bid that
// held flags an absorption once six windows have warmed the average up;
// the price trading three rows through it flags none.
func TestAbsorption(t *testing.T) {
	run := func(last float64) []microEvent {
		d := absorption{o: absDefault}
		for w := range int64(6) {
			for i := range int64(10) {
				d.onTrade(tr(100+float64(i%2), 1, i%2 == 1, w*10_000+i*500), 1)
			}
		}
		for i := range int64(30) {
			d.onTrade(tr(100, 1, false, 60_000+i*100), 1)
		}
		d.onTrade(tr(last, 1, last > 100, 69_000), 1)
		return d.onTrade(tr(last, 1, last > 100, 70_000), 1) // closes the window
	}
	ev := run(101)
	if len(ev) != 1 || !ev[0].bid || ev[0].iceberg || ev[0].price != 100 || ev[0].volume != 30 || math.Abs(ev[0].ratio-3) > 1e-9 || ev[0].time != 70_000 {
		t.Fatalf("held: %+v", ev)
	}
	if ev := run(97); len(ev) != 0 {
		t.Fatalf("traded through: %+v", ev)
	}
}

// microstructure.ts's samples: a level that traded through what it showed
// and refilled is an iceberg once idle; one simply consumed is not.
func TestIcebergs(t *testing.T) {
	book := func(bid float64) market.OrderBook {
		return market.OrderBook{Bids: []market.DepthLevel{{Price: 100, Qty: bid}}, Asks: []market.DepthLevel{{Price: 101, Qty: 5}}}
	}
	opts := iceDefault
	opts.minShown = 0 // the source's
	ic := icebergs{o: opts}
	b := book(5)
	for i := range int64(4) {
		ic.onTrade(tr(100, 3, false, 1_000+i*200), b)
		b = book(map[bool]float64{true: 5, false: 2}[i%2 == 1]) // dips, then refills
		ic.onBook(b)
	}
	if ev := ic.evaluate(2_000, 1); len(ev) != 0 {
		t.Fatalf("still trading: %+v", ev)
	}
	ev := ic.evaluate(6_000, 1)
	if len(ev) != 1 || !ev[0].iceberg || !ev[0].bid || ev[0].price != 100 || ev[0].volume != 12 || ev[0].ratio != 12.0/5 {
		t.Fatalf("refilled: %+v", ev)
	}
	ic = icebergs{o: opts}
	ic.onTrade(tr(100, 6, false, 1_000), book(5))
	ic.onBook(market.OrderBook{Bids: []market.DepthLevel{{Price: 99, Qty: 5}}})
	if ev := ic.evaluate(10_000, 1); len(ev) != 0 {
		t.Fatalf("consumed: %+v", ev)
	}
	// A level showing dust, refilled as the price runs through it, is
	// none: it showed less than an average trade.
	for _, minShown := range []float64{0, iceDefault.minShown} {
		o := iceDefault
		o.minShown = minShown
		ic = icebergs{o: o}
		ic.onTrade(tr(100, 2, false, 1_000), book(0.002))
		ic.onBook(book(0.004))
		if ev := ic.evaluate(10_000, 0.1); len(ev) != map[bool]int{true: 1, false: 0}[minShown == 0] {
			t.Fatalf("dust, minShown %v: %+v", minShown, ev)
		}
	}
}

// The kind streams the chart's trades and book, runs the trades streamed
// through the detectors, says in the legend how many it found since when,
// and alerts of them where asked to; a market without both greys it out.
func TestMicroKind(t *testing.T) {
	a, tt, _, drain := footprintApp(t)
	a.booksOf = func(sym string) (bookStreamer, bool) {
		return fakeBooks{&market.Book{Bids: map[float64]float64{100: 5}, Asks: map[float64]float64{101: 5}}}, sym == "BTCUSDT"
	}
	ind := addKind(t, tt.Tester, a, "micro")
	if a.fp == nil || a.books["BTCUSDT"] == nil {
		t.Fatalf("trades %v, book %v", a.fp != nil, a.books["BTCUSDT"] != nil)
	}
	drain(func() bool { return a.fp.streamedFrom != 0 && a.books["BTCUSDT"].rev != 0 })
	ind.Params[0] = 1 // 警报
	fp, step := a.fp, a.fp.step
	base := a.bars[len(a.bars)-1].T + 300_000 // after the trade streamed
	var trades []market.Trade
	for w := range int64(6) {
		for i := range int64(10) {
			trades = append(trades, tr((100+float64(i%2))*step, 1, i%2 == 1, base+w*10_000+i*500))
		}
	}
	for i := range int64(30) {
		trades = append(trades, tr(100*step, 1, false, base+60_000+i*100))
	}
	trades = append(trades, tr(101*step, 1, true, base+69_000), tr(101*step, 1, true, base+70_000))
	a.on(a.activeCell(), func() { fp.streamed(trades) })
	if ev := fp.micro.events; len(ev) != 1 || !ev[0].bid || ev[0].price != 100*step {
		t.Fatalf("found %+v", ev)
	}
	tt.Frame()
	if !tt.HasText(lang.F("实验 · 自 %s 起 %d 个", time.UnixMilli(fp.streamedFrom).Format("15:04"), 1)) {
		t.Fatal("the legend does not count what was found")
	}
	if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1].text, a.microText("BTCUSDT", fp.micro.events[0])) {
		t.Fatalf("no alert: %+v", a.notices)
	}
	shot(t, tt.Tester, "micro")

	// One at the newest bar's middle and close: the pointer over it says
	// what it was.
	bar := a.bars[len(a.bars)-1]
	iv := a.intervalMs()
	fp.micro.events = append(fp.micro.events, microEvent{bid: true, price: bar.C, start: bar.T + iv/2 - 5_000, time: bar.T + iv/2 + 5_000, volume: 12, ratio: 2})
	m := a.mapper()
	x, y := win(a, m.x(bar.T), m.y(bar.C))
	tt.MoveTo(testPoint(x, y+10)) // off it, past 6 DIPs
	tt.Frame()
	away := tt.Image()
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	over := tt.Image()
	d := 0 // in the band the tooltip takes below the pointer, clear of the crosshair
	for py := int(y) + 16; py < int(y)+28; py++ {
		for px := int(chartLeft(a)); px < int(chartLeft(a)+a.plotW); px++ {
			if away.RGBAAt(px, py) != over.RGBAAt(px, py) {
				d++
			}
		}
	}
	if d < 1000 {
		t.Fatalf("hovering the mark changed %d pixels below it", d)
	}
	shot(t, tt.Tester, "micro-hover")

	a.booksOf = func(string) (bookStreamer, bool) { return nil, false }
	click(t, tt.Tester, "指标")
	click(t, tt.Tester, "搜索指标")
	tt.Type("absorb")
	tt.Frame()
	if !tt.HasText(lang.T("吸收与冰山（实验）") + " · " + lang.T("需要逐笔成交和实时盘口：只支持币安现货和永续")) {
		t.Fatal("not greyed out for a market without its book")
	}
}
