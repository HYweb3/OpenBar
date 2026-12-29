package main

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"candle/market"
)

const fiveMs = hourMs / 12

// farServer answers for the market's 5 minutes and 4 hours, with at most
// most bars a page, and with err once it is set.
type farServer struct {
	fives, fours klineServer
	most         int
	err          error
}

func (s *farServer) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	q := r.URL.Query()
	if limit, _ := strconv.Atoi(q.Get("limit")); limit > s.most {
		q.Set("limit", strconv.Itoa(s.most))
		r = r.Clone(r.Context())
		r.URL.RawQuery = q.Encode()
	}
	if q.Get("interval") == "4h" {
		return s.fours.RoundTrip(r)
	}
	return s.fives.RoundTrip(r)
}

// farReplay is a chart of 4 hours whose replay is cut at bar k of 2400, some
// 13 months of them.
func farReplay(t *testing.T, k int) (a *application, srv *farServer, fives, fours []market.Bar) {
	t.Helper()
	a = testApp()
	fives = fakeBars(400*288, fiveMs)
	for i := range fives { // the first ones would open before 1970
		fives[i].T += 10_000 * 24 * hourMs
	}
	fours = bucketed(fives, 4*hourMs)
	srv = &farServer{fives: klineServer{bars: fives, iv: "5m"}, fours: klineServer{bars: fours, iv: "4h"}, most: 1000}
	a.bin.HTTP = &http.Client{Transport: srv}
	a.open("BTCUSDT", "4h")
	barsCome(a, slices.Clone(fours))
	a.cutAt(k)
	return a, srv, fives, fours
}

// switchTo takes the chart to bars of iv, the newest 300 of all its feed's
// first page and the pages the replay asks for answered at once.
func switchTo(a *application, iv string, all []market.Bar) {
	a.spawn = func(func()) {} // the feed is barsCome's
	a.open(a.symbol, iv)
	a.spawn = func(f func()) { f() }
	barsCome(a, slices.Clone(all[max(len(all)-300, 0):]))
}

// A replay 13 months back goes on in 5 minutes, a hundred pages before the
// market's newest: from a page around its time, on through the pages after
// it and back through those before, live bars and a refetch after a dropped
// stream leaving it be. Switched back it keeps its time, and left it shows
// the market as it is now (issue 240).
func TestReplayFarBackAcrossTimeframes(t *testing.T) {
	a, srv, fives, fours := farReplay(t, 30)
	at := indexAtT(t, fives, fours[31].T) - 1
	switchTo(a, "5m", fives)
	c := a.cell
	requireCut(t, c, fives, at, 200)
	if len(srv.fives.asked) > 3 {
		t.Fatalf("%d pages asked for", len(srv.fives.asked))
	}

	newest := market.Bar{T: fives[len(fives)-1].T + fiveMs, O: 1, H: 2, L: 0.5, C: 1.5}
	all := append(slices.Clone(fives), newest)
	a.receiveBars(c.share, []market.Bar{newest}, false)
	a.receiveBars(c.share, slices.Clone(all[len(all)-1000:]), true)
	requireCut(t, c, fives, at, 200)
	if live := c.live(); live[len(live)-1] != newest {
		t.Fatalf("the market's newest is %+v", live[len(live)-1])
	}

	for range 2500 {
		if !a.replayStep(1) {
			t.Fatalf("stopped at %d of %d", c.replay.cut, len(c.replay.full))
		}
	}
	at += 2500
	requireCut(t, c, fives, at, 2700)
	a.plotW = 800
	a.view.offset = -float32(len(a.bars))
	a.loadOlder()
	requireCut(t, c, fives, at, 3500)

	switchTo(a, "4h", fours)
	four := indexAtT(t, fours, fives[at+1].T/(4*hourMs)*(4*hourMs))
	if !c.replay.active || c.replay.restoring() || c.replay.replayedTo() != fives[at].T || c.bars[len(c.bars)-1].T != fours[four].T {
		t.Fatalf("back on 4h: active %v, at %d, want %d", c.replay.active, c.replay.replayedTo(), fives[at].T)
	}
	switchTo(a, "5m", fives)
	requireCut(t, c, fives, at, 200)

	a.exitReplay()
	if n := len(c.bars); n < 300 || !slices.Equal(c.bars, fives[len(fives)-n:]) || c.atStart {
		t.Fatalf("after the replay: %d bars, at the market's start %v", n, c.atStart)
	}
}

// replayedTo is when the newest bar the replay has stepped to opened.
func (r *replayState) replayedTo() int64 {
	if r.subbed() {
		return r.sub[r.subCut].T
	}
	return r.full[r.cut].T
}

// Played on past the pages before the market's newest bars, the replay
// joins them, takes the live ones, and ends at the newest.
func TestReplayFarBackReachesTheNewest(t *testing.T) {
	const k = 2400 - 460 // over 20 pages of 5 minutes back
	a, _, fives, fours := farReplay(t, k)
	switchTo(a, "5m", fives)
	c := a.cell
	at := indexAtT(t, fives, fours[k+1].T) - 1
	requireCut(t, c, fives, at, 200)
	for ; at < len(fives)-1; at++ {
		if c.replay.atEnd() || !a.replayStep(1) {
			t.Fatalf("stopped %d bars before the newest", len(fives)-1-at)
		}
	}
	requireCut(t, c, fives, at, 20000)
	if !c.replay.atEnd() {
		t.Fatal("not at the end on the newest bar")
	}
	newest := market.Bar{T: fives[at].T + fiveMs, O: 1, H: 2, L: 0.5, C: 1.5}
	a.receiveBars(c.share, []market.Bar{newest}, false)
	if !a.replayStep(1) || c.bars[len(c.bars)-1] != newest {
		t.Fatalf("the live bar is not stepped to: %+v", c.bars[len(c.bars)-1])
	}
}

// A market whose pages come short of what was asked goes on back past them,
// near its newest bars and far from them.
func TestReplayTimeframeShortPages(t *testing.T) {
	for _, k := range []int{100, 2300} {
		a, srv, fives, fours := farReplay(t, k)
		srv.most = 400
		switchTo(a, "5m", fives)
		at := indexAtT(t, fives, fours[k+1].T) - 1
		requireCut(t, a.cell, fives, at, 0)
		for range 900 {
			a.replayStep(1)
		}
		requireCut(t, a.cell, fives, at+900, 900)
	}
}

// Pages that fail say why: the replay ends where its time could not be
// reached, and waits where only the bars after it did not come.
func TestReplayFarBackSaysWhatFailed(t *testing.T) {
	a, srv, fives, _ := farReplay(t, 30)
	srv.err = errors.New("the line is down")
	switchTo(a, "5m", fives)
	if a.replay.active || !noticeHas(a, "the line is down") || len(a.bars) != 300 {
		t.Fatalf("active %v, %d bars, said %v", a.replay.active, len(a.bars), a.notices)
	}

	a, srv, fives, _ = farReplay(t, 30)
	switchTo(a, "5m", fives)
	srv.err = errors.New("the line is down")
	for a.replayStep(1) {
	}
	r := &a.replay
	if !r.active || r.atEnd() || !noticeHas(a, "the line is down") {
		t.Fatalf("active %v, at the end %v, said %v", r.active, r.atEnd(), a.notices)
	}
	srv.err = nil
	a.replayStep(1)
	if !a.replayStep(1) {
		t.Fatal("the replay does not go on once the bars come")
	}
}

// Stepping 4 hours by the 5 minutes they came with goes on past those.
func TestReplayFarBackStepsOnBySmallerBars(t *testing.T) {
	a, _, fives, fours := farReplay(t, 30)
	switchTo(a, "5m", fives)
	a.replayStep(1)
	at := a.replay.replayedTo()
	switchTo(a, "4h", fours)
	r := &a.replay
	if !r.subbed() || r.replayedTo() != at {
		t.Fatalf("on 4h: by %q, at %d want %d", r.step, r.replayedTo(), at)
	}
	i := indexAtT(t, fives, at)
	for steps := 0; r.replayedTo() < fives[i+7000].T && steps < 7100; steps++ { // a few wait for the bars after
		before := r.replayedTo()
		a.replayStep(1)
		if now := r.replayedTo(); now != before && now != before+fiveMs || r.atEnd() {
			t.Fatalf("stepped from %d to %d, at the end %v", before, now, r.atEnd())
		}
	}
	if r.replayedTo() != fives[i+7000].T || r.step != "5m" {
		t.Fatalf("got to %d, want %d", r.replayedTo(), fives[i+7000].T)
	}
}

// A 5 minutes chart following a replay on 4 hours far back goes along with
// it over a halt of ten days, comes back to the market's newest bars with
// it, and shows none, the replay going on, while its bars do not come.
func TestReplayFarBackSynced(t *testing.T) {
	a, srv, fives, _ := farReplay(t, 30)
	a.exitReplay()
	halt := indexAtT(t, fives, fives[0].T/(4*hourMs)*(4*hourMs)+60*4*hourMs)
	fives = slices.Delete(slices.Clone(fives), halt, halt+10*288)
	fours := bucketed(fives, 4*hourMs)
	srv.fives.bars, srv.fours.bars = fives, fours
	a.setLayout("2h")
	lead, other := a.cells[0], a.cells[1]
	lead.bars, lead.feedPage = fours, nil
	a.on(other, func() { switchTo(a, "5m", fives) })
	follows := func() {
		t.Helper()
		end := fours[lead.replay.cut+1].T
		at := firstBarAt(fives, end) - 1
		requireCut(t, other, fives, at, 0)
	}
	a.cutAt(30)
	for range 60 { // past the halt
		follows()
		a.replayStep(1)
	}
	follows()
	a.cutAt(len(fours) - 3)
	follows()
	if other.replay.ahead != nil {
		t.Fatal("the synced chart is not back on the market's newest bars")
	}
	srv.err = errors.New("the line is down")
	a.cutAt(30)
	if !lead.replay.active || lead.replay.cut != 30 || len(other.bars) != 0 || !noticeHas(a, "the line is down") {
		t.Fatalf("the replay %v, %d bars on the synced chart, said %v", lead.replay.active, len(other.bars), a.notices)
	}
	srv.err = nil
	a.replayStep(1)
	follows()
	a.exitReplay()
	if n := len(other.bars); lead.replay.active || other.replay.active || n < 300 || !slices.Equal(other.bars, fives[len(fives)-n:]) {
		t.Fatalf("after the replay: %d bars on the synced chart", n)
	}
}
