package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/draw"
	"net/http"
	"slices"
	"testing"
	"time"

	"candle/deriv"
	"candle/market"
)

// hourAt is the index of the first quarter from i on that opens an hour.
func hourAt(quarters []market.Bar, i int) int {
	for quarters[i].T%hourMs != 0 {
		i++
	}
	return i
}

// Past the last bar a market traded before a gap, a chart following another's
// replay runs its scripts on what other markets had done by the replay's
// time, not by its own next bar, days on.
func TestReplayFollowerScriptsStopAtItsTime(t *testing.T) {
	a, qs, _ := syncApp("3h")
	qc, eth := a.cells[0], a.cells[2]
	q := hourAt(qs, len(qs)-200)
	at := qs[q].T + quarterMs
	eth.bars = slices.DeleteFunc(slices.Clone(eth.bars), func(b market.Bar) bool { return b.T >= at-hourMs && b.T < at+40*hourMs })
	a.secFeeds = map[string]*securityFeed{"SOLUSDT 1h": {bars: fakeBars(500, hourMs), stop: func() {}}}
	a.on(qc, func() { a.cutAt(q) })
	for range 5 {
		until := qc.bars[len(qc.bars)-1].T + quarterMs
		a.on(eth, func() {
			env, _ := a.pineEnv()
			got, err := env.Security("SOLUSDT", "60")
			if err != nil {
				t.Fatal(err)
			}
			if last := got[len(got)-1]; last.T+hourMs > until || last.T+2*hourMs <= until {
				t.Fatalf("the replay is at %v, the script reads the hour from %v", time.UnixMilli(until).UTC(), time.UnixMilli(last.T).UTC())
			}
		})
		a.on(qc, func() { a.replayStep(1) })
	}
}

// A market compared with on a chart whose newest bar is forming shows none
// of its own bar's close to come.
func TestReplayComparesStopAtItsTime(t *testing.T) {
	a, qc, eth, _, _, answer := formingApp(t)
	btc := a.cells[1].bars
	eth.compares = []*compareSeries{{Symbol: "BTCUSDT", Bars: btc}}
	q := hourAt(qc.bars, len(qc.bars)-40) + 1
	a.on(qc, func() { a.cutAt(q) })
	answer()
	a.on(eth, func() {
		n := len(a.bars)
		if !a.replay.subbed() {
			t.Fatal("ETH's hour is not forming")
		}
		got := a.projectCompares(a.bars, n-10, n-1, true)[0].pct[n-1]
		i := firstBarAt(btc, a.bars[n-10].T)
		if want := (btc[i+8].C/btc[i].C - 1) * 100; !almostEq(got, want, 1e-9) {
			t.Fatalf("BTC at %v%%, want its last hour closed by then, %v%%; the hour to come closes at %v%%", got, want, (btc[i+9].C/btc[i].C-1)*100)
		}
	})
}

// MT5's weeks open on Sunday at the broker's midnight, Saturday evening in
// UTC: they are of the week that begins the day after.
func TestReplaySyncWeeksFromSunday(t *testing.T) {
	const week, broker = 7 * dayMs, 27 * hourMs // a day and 3 hours before Monday in UTC
	for _, lead := range []int{0, 1} {
		a, _, _ := syncApp("2h")
		btc, gold := a.cells[0], a.cells[1]
		for i, c := range []*cell{btc, gold} {
			a.on(c, func() { a.open([]string{"BTCUSDT", "ETHUSDT"}[i], "1w") })
			c.loading, c.atStart, c.stream, c.bars = false, true, live, fakeBars(60, week)
			for j := range c.bars { // Mondays: 1 January 1970 was a Thursday
				c.bars[j].T += 100*week + 4*dayMs
			}
		}
		for i := range gold.bars {
			gold.bars[i].T -= broker
		}
		a.on(a.cells[lead], func() { a.cutAt(30) })
		b, g := btc.bars[len(btc.bars)-1].T, gold.bars[len(gold.bars)-1].T
		if b-g != broker {
			t.Fatalf("lead %d: BTC's week from %v, gold's from %v", lead, time.UnixMilli(b).UTC(), time.UnixMilli(g).UTC())
		}
	}
}

// A tab in a replay is still in it when come back to, whatever was done on
// another tab or in another window meanwhile.
func TestReplayFollowersKeepWhileAway(t *testing.T) {
	a, qs, _ := syncApp("3h")
	cells := a.cells
	a.on(cells[0], func() { a.cutAt(len(qs) - 80) })
	shown := []int{len(cells[1].bars), len(cells[2].bars)}
	check := func(after string) {
		t.Helper()
		for i, c := range cells[1:3] {
			if c.replay.lead != cells[0] || len(c.bars) != shown[i] {
				t.Fatalf("after %s chart %d of the replay follows %v, showing %d bars, want %d", after, i+1, c.replay.lead, len(c.bars), shown[i])
			}
		}
	}
	a.showTab(a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "SOLUSDT", Interval: "1h"}}}))
	if a.activeCell() == cells[0] {
		t.Fatal("the new tab is not shown")
	}
	a.open("XRPUSDT", "1h")
	a.showTab(0)
	check("another tab's change of market")

	a.windows = append(a.windows, windowFrom(windowSettings{Key: "chart-1"}, []*cell{newCell(chartSettings{Symbol: "SOLUSDT", Interval: "1h"}, a.set.Chart)}))
	a.in(a.windows[1], func() { a.open("XRPUSDT", "1h") })
	check("another window's change of market")
}

// nightFeed is a market trading 6 hours a day, asked for bars as the feeds
// answer: the newest up to end.
type nightFeed struct {
	market.Feed
	bars map[string][]market.Bar
}

func (f nightFeed) Klines(_ context.Context, _, iv string, end int64, limit int) ([]market.Bar, error) {
	got := f.bars[iv]
	if end > 0 {
		got = got[:firstBarAt(got, end+1)]
	}
	return slices.Clone(got[max(len(got)-limit, 0):]), nil
}

// The smaller bars that make a day go on over the night, longer than a page
// of them: the day that closed stays on the chart till the next.
func TestStepBarsCrossNights(t *testing.T) {
	const minute = int64(60_000)
	var minutes []market.Bar
	for d := range int64(4) {
		for m := range int64(360) {
			minutes = append(minutes, market.Bar{T: 100*dayMs + d*dayMs + m*minute, O: 1, H: 1, L: 1, C: 1})
		}
	}
	f := nightFeed{bars: map[string][]market.Bar{"1m": minutes}}
	got, upTo := stepBars(context.Background(), f, "X", "1m", minute, 100*dayMs, 103*dayMs)
	if len(got) != 3*360 || upTo != 103*dayMs {
		t.Fatalf("%d minutes up to %v, want those of 3 days", len(got), time.UnixMilli(upTo).UTC())
	}
}

// session is the hours of bars that open from open to closes, in hours UTC,
// of a weekday.
func session(bars []market.Bar, open, closes int64) []market.Bar {
	return slices.DeleteFunc(slices.Clone(bars), func(b market.Bar) bool {
		wd, h := time.UnixMilli(b.T).UTC().Weekday(), b.T%dayMs/hourMs
		return wd == time.Saturday || wd == time.Sunday || h < open || h >= closes
	})
}

// Taipei's hours, New York's and a market that never closes replay side by
// side through a weekend, whichever leads: no chart shows an hour that had
// not closed by the time, nor lacks one that had.
func TestReplayMarketsOfOtherHours(t *testing.T) {
	all := fakeBars(1000, hourMs)
	for i := range all { // the first ones would open before 1970
		all[i].T += 10_000 * dayMs
	}
	markets := [][]market.Bar{all, session(all, 1, 6), session(all, 14, 21)}
	names := []string{"crypto", "Taipei", "New York"}
	for lead := range markets {
		a, _, _ := syncApp("3h")
		for i, c := range a.cells[:3] {
			a.on(c, func() { a.open([]string{"BTCUSDT", "ETHUSDT", "SOLUSDT"}[i], "1h") })
			c.loading, c.atStart, c.stream, c.bars = false, true, live, markets[i]
		}
		c := a.cells[lead]
		a.on(c, func() { a.cutAt(len(markets[lead]) / 2) })
		for step := range min(170, len(markets[lead])/2-2) {
			at := c.bars[len(c.bars)-1].T + hourMs
			for i, f := range a.cells[:3] {
				n := len(f.bars)
				if f.bars[n-1].T+hourMs > at || n < len(markets[i]) && markets[i][n].T+hourMs <= at {
					t.Fatalf("%s leads, step %d: at %v %s's last hour is from %v", names[lead], step, time.UnixMilli(at).UTC(), names[i], time.UnixMilli(f.bars[n-1].T).UTC())
				}
			}
			a.on(c, func() { a.replayStep(1) })
		}
	}
}

// What a live kind sums over a whole bar, and the day's minutes a double
// click opens, stop where the replay has got to in the bar forming.
func TestReplayFormingBarTellsNothingToCome(t *testing.T) {
	a, qc, eth, _, _, answer := formingApp(t)
	q := hourAt(qc.bars, len(qc.bars)-40) + 1
	at := qc.bars[q].T + quarterMs
	a.on(qc, func() { a.cutAt(q) })
	answer()
	a.on(eth, func() {
		n := len(a.bars)
		hour := a.bars[n-1].T
		a.liqs["ETHUSDT"] = &liqFeed{list: []deriv.Liquidation{{T: at - 1, Notional: 3}, {T: at, Notional: 50}}}
		out := [][]float64{make([]float64, n), make([]float64, n)}
		(liqKind{}).fill(a, a.bars, nil, out)
		if out[0][n-1] != 3 {
			t.Errorf("the hour forming has %v liquidated, want the 3 so far", out[0][n-1])
		}
		a.fp = newFootprint(a.gen, 1)
		a.fp.since = 0
		a.fp.bars[hour], a.fp.bars[hour-hourMs] = &fpBar{Buy: 9}, &fpBar{Buy: 4}
		tradeFlowKind{calc: func(_ *application, _ []market.Bar, fl []*fpBar, _ []float64, _ [][]float64) {
			if fl[n-1] != nil || fl[n-2] == nil || fl[n-2].Buy != 4 {
				t.Errorf("the flow of the hour forming is %+v, of the one before %+v", fl[n-1], fl[n-2])
			}
		}}.fill(a, a.bars, nil, nil)
		if a.openIntradayDay(n-1, time.Time{}); a.intra.until != at {
			t.Errorf("the minutes opened go on to %d, want %d", a.intra.until, at)
		}
		a.closeIntraday()
	})
}

// What is known of now only, drawn on a live chart, is not on one replaying:
// the options' levels and the order book's walls stand about today's price.
func TestReplayDrawsNothingOfNow(t *testing.T) {
	a, qs, _ := syncApp("3h")
	a.set.GEX, a.gex.pollEvery = true, -1
	eth := a.cells[2]
	tt := newTester(a, true)
	drawn := func(on bool) []byte {
		a.gex.report, a.books["ETHUSDT"] = gexReport{}, nil
		if on {
			price := eth.bars[len(eth.bars)-1].C
			a.gex.report = gexReport{currency: "ETH", spot: price, at: time.Unix(1, 0), levels: []gexLevel{{kind: gexMagnet, price: price, gex: 1}}}
			a.books["ETHUSDT"] = &bookFeed{stop: func() {}, walls: []bookWall{{price: price, qty: 1, bid: true}}}
		}
		eth.repaintData()
		tt.Frame()
		tt.Frame()
		b := eth.bounds
		img := image.NewRGBA(image.Rect(0, 0, int(b.W), int(b.H)))
		draw.Draw(img, img.Bounds(), tt.Image(), image.Pt(int(b.X), int(b.Y)), draw.Src)
		return img.Pix
	}
	if bytes.Equal(drawn(false), drawn(true)) {
		t.Fatal("live, the levels and the walls are not drawn: the test shows nothing")
	}
	a.on(a.cells[0], func() { a.cutAt(len(qs) - 10) })
	if !bytes.Equal(drawn(false), drawn(true)) {
		t.Fatal("a chart following a replay draws today's levels or walls")
	}
}

// A tab kept before charts of other markets went along has them do so, and
// is written as it was: nothing for another machine to take as a change.
func TestReplaySyncOfOldTabs(t *testing.T) {
	old := []byte(`{"Symbol":false,"Interval":false,"Crosshair":true,"Time":false}`)
	var s syncSettings
	if err := json.Unmarshal(old, &s); err != nil || s.OwnReplay {
		t.Fatalf("an old tab reads as %+v, %v", s, err)
	}
	if got, _ := json.Marshal(s); !bytes.Equal(got, old) {
		t.Fatalf("an old tab is written %s, was %s", got, old)
	}
}

// A market's feed back after so long that its page starts over leaves the
// charts following replays in them, in every window, showing none of its new
// bars; so does one that came back while their tab was away. Once the page of
// the replay's time is in, each shows what it did.
func TestReplayFollowersKeepThroughAReconnect(t *testing.T) {
	a, qs, _ := syncApp("3h")
	first := a.cells
	w := windowFrom(windowSettings{Key: "chart-1", tabSettings: tabSettings{Layout: "2h"}}, []*cell{
		newCell(chartSettings{Symbol: "BTCUSDT", Interval: "15m"}, a.set.Chart), newCell(chartSettings{Symbol: "ETHUSDT", Interval: "1h"}, a.set.Chart)})
	a.windows = append(a.windows, w)
	eth := slices.Clone(first[2].bars)
	for i, c := range w.cells {
		a.on(c, func() { a.open(c.symbol, c.interval) })
		c.loading, c.atStart, c.stream, c.bars = false, true, live, [][]market.Bar{qs, eth}[i]
	}
	followers := []*cell{first[2], w.cells[1]}
	leads := []*cell{first[0], w.cells[0]}
	a.on(leads[0], func() { a.cutAt(len(qs) - 80) })
	a.on(leads[1], func() { a.cutAt(len(qs) - 160) })
	shown := []int{len(followers[0].bars), len(followers[1].bars)}
	if shown[0] <= shown[1] || followers[0].share != followers[1].share {
		t.Fatalf("the replays show %v bars, on one feed: %v", shown, followers[0].share == followers[1].share)
	}

	all := eth
	reconnect := func(when string) (answer func()) {
		t.Helper()
		var jobs []func()
		a.spawn = func(f func()) { jobs = append(jobs, f) }
		later := fakeBars(fullPageBars, hourMs)
		for i := range later { // ten hours missed
			later[i].T = all[len(all)-1].T + int64(i+11)*hourMs
		}
		all = append(slices.Clone(all), later...)
		a.bin.HTTP = &http.Client{Transport: &klineServer{bars: all, iv: "1h"}}
		a.receiveBars(followers[0].share, slices.Clone(later), true)
		return func() {
			for len(jobs) > 0 {
				f := jobs[0]
				jobs = jobs[1:]
				f()
			}
			for i, c := range followers {
				if len(c.bars) != shown[i] || c.bars[len(c.bars)-1] != eth[shown[i]-1] {
					t.Errorf("%s, its page in, window %d shows %d bars, want %d", when, i, len(c.bars), shown[i])
				}
			}
		}
	}
	keep := func(when string) {
		t.Helper()
		for i, c := range followers {
			if c.replay.lead != leads[i] {
				t.Errorf("%s window %d's chart follows %v", when, i, c.replay.lead)
			}
			if n := len(c.bars); n > 0 && c.bars[n-1].T > eth[shown[i]-1].T {
				t.Errorf("%s window %d shows a bar of %v, the replay being at %v", when, i, time.UnixMilli(c.bars[n-1].T).UTC(), time.UnixMilli(eth[shown[i]-1].T).UTC())
			}
		}
	}
	answer := reconnect("reconnected")
	keep("reconnected")
	answer()

	a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "SOLUSDT", Interval: "1h"}}})
	answer = reconnect("reconnected while away")
	a.showTab(0)
	keep("reconnected while away")
	answer()
}
