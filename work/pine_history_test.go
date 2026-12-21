package main

import (
	"candle/market"
	"candle/pine"
	"context"
	"encoding/json"
	"errors"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const pineHistoryScript = `//@version=5
indicator("Sample history", overlay=true)
windows = input.int(10, "Windows")
var samples = array.new<float>()
samples.push(volume)
if barstate.islast
    sample = samples.get(windows*150-1)
plot(samples.size())
plot(samples.sum())
`

func pineHistoryBars() []market.Bar {
	bars := make([]market.Bar, 4000)
	for i := range bars {
		bars[i] = market.Bar{T: 1_700_000_000_000 + int64(i)*900_000, O: 100, H: 102, L: 98, C: 100, V: 100}
	}
	return bars
}

func pineHistoryApp(t *testing.T, src string) (*application, *indicator) {
	t.Helper()
	a, dir := customApp(t)
	a.interval = "15m"
	a.bars, a.atStart = slices.Clone(pineHistoryBars()[3000:]), false
	write(t, filepath.Join(dir, "history.pine"), src)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:history")
	if ind == nil {
		t.Fatal("history script was not added")
	}
	return a, ind
}

func requirePineHistoryError(t *testing.T, s *series) {
	t.Helper()
	if s.vm == nil {
		t.Fatal("no Pine machine")
	}
	if e, ok := s.vm.Err.(*pine.RunError); !ok || !e.ArrayIndexOutOfBounds || !strings.Contains(e.Error(), "超出范围") {
		t.Fatalf("want original array error, got %v", s.vm.Err)
	}
}

func pineHistoryTester(a *application) *ui.Tester {
	spawn, older := a.spawn, a.older
	a.spawn, a.older = func(func()) {}, true
	tt := newTester(a, true)
	a.spawn, a.older = spawn, older
	return tt
}

type pineHistoryPageTransport struct {
	mu    sync.Mutex
	bars  []market.Bar
	asked []int
}

func (r *pineHistoryPageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	q := req.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
	r.mu.Lock()
	r.asked = append(r.asked, limit)
	bars := r.bars
	r.mu.Unlock()
	var rows [][]any
	for i := len(bars) - 1; i >= 0 && len(rows) < limit; i-- {
		bar := bars[i]
		if end > 0 && bar.T > end {
			continue
		}
		rows = append(rows, []any{bar.T, strconv.FormatFloat(bar.O, 'f', -1, 64), strconv.FormatFloat(bar.H, 'f', -1, 64), strconv.FormatFloat(bar.L, 'f', -1, 64), strconv.FormatFloat(bar.C, 'f', -1, 64), strconv.FormatFloat(bar.V, 'f', -1, 64), bar.T + 59_999, "0", 0, strconv.FormatFloat(bar.Buy, 'f', -1, 64), "0", "0"})
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}, Request: req}, nil
}

const pineHistoryInvalidScript = `//@version=5
indicator("Invalid history", overlay=true)
var values = array.new<float>(1)
value = 0.0
if barstate.islast
    value := values.get(1)
plot(value)
`

type pineHistoryTransport struct {
	page  pineHistoryPageTransport
	asks  []int64
	err   error
	noNew bool
}

func (f *pineHistoryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	end, _ := strconv.ParseInt(req.URL.Query().Get("endTime"), 10, 64)
	f.asks = append(f.asks, end)
	if f.err != nil {
		return nil, f.err
	}
	if f.noNew {
		req = req.Clone(req.Context())
		q := req.URL.Query()
		q.Del("endTime")
		req.URL.RawQuery = q.Encode()
	}
	return f.page.RoundTrip(req)
}

func TestPineHistoryStopsNetworkRecovery(t *testing.T) {
	for _, mode := range []string{"failure", "short", "empty", "no new"} {
		t.Run(mode, func(t *testing.T) {
			a, ind := pineHistoryApp(t, pineHistoryInvalidScript)
			a.atStart = true
			bars := pineHistoryBars()
			rt := &pineHistoryTransport{}
			switch mode {
			case "failure":
				rt.err = errors.New("history unavailable")
			case "short":
				rt.page.bars = bars[2500:3000]
			case "no new":
				rt.page.bars, rt.noNew = bars[3000:], true
			}
			a.bin.HTTP = &http.Client{Transport: rt}
			var jobs []func()
			a.spawn = func(fn func()) { jobs = append(jobs, fn) }
			tt := pineHistoryTester(a)
			defer tt.Close()
			requirePineHistoryError(t, a.seriesFor(ind))
			original := a.seriesFor(ind).vm.Err
			oldest := a.bars[0].T
			jobs[0]()
			for range 4 {
				tt.Frame()
				requirePineHistoryError(t, a.seriesFor(ind))
			}
			want := 1000
			if mode == "short" {
				want += 500
			}
			if len(a.bars) != want || len(jobs) != 1 || len(rt.asks) != 1 || rt.asks[0] != oldest-1 || a.older || !a.pineHistoryStopped || a.pineHistoryPages != 1 {
				t.Fatalf("%s recovery: bars=%d jobs=%d asks=%v loading=%v stopped=%v pages=%d", mode, len(a.bars), len(jobs), rt.asks, a.older, a.pineHistoryStopped, a.pineHistoryPages)
			}
			if mode != "short" && a.seriesFor(ind).vm.Err != original {
				t.Fatal("unsuccessful recovery replaced the original runtime error")
			}
			a.bars = slices.Clone(bars[2900:])
			requirePineHistoryError(t, a.seriesFor(ind))
			if len(jobs) != 1 {
				t.Fatal("new oldest restarted a terminated recovery")
			}
		})
	}
}

func TestPineHistoryFetchesOnlyUntilScriptRecovers(t *testing.T) {
	a, ind := pineHistoryApp(t, pineHistoryScript)
	ind.Params[0] = 17
	bars := pineHistoryBars()
	rt := &pineHistoryTransport{page: pineHistoryPageTransport{bars: bars[:3000]}}
	a.bin.HTTP = &http.Client{Transport: rt}
	a.atStart = true
	var jobs, posts []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	a.postModel = func(fn func()) { posts = append(posts, fn) }
	a.view.offset = -20
	a.scale = prices{manual: true, lo: 80, hi: 120}
	view, scale, params := a.view, a.scale, slices.Clone(ind.Params)
	shared := &feedPage{bars: a.bars}
	owner := a.cell
	peer := &cell{symbol: a.symbol, interval: a.interval, bars: shared.bars, feedPage: shared}
	a.feedPage = shared
	a.share = &sharedFeed{cells: []*cell{owner, peer}}
	a.cells = append(a.cells, peer)
	tt := pineHistoryTester(a)
	defer tt.Close()
	requirePineHistoryError(t, a.seriesFor(ind))
	for page := range 2 {
		if len(jobs) != page+1 {
			t.Fatalf("page %d jobs=%d", page, len(jobs))
		}
		jobs[page]()
		if len(posts) != page+1 || len(owner.bars) != (page+1)*fullPageBars {
			t.Fatal("background mutated chart")
		}
		if page == 1 {
			owner.bars[len(owner.bars)-1].C = 100.5
			owner.bars[len(owner.bars)-1].V = 555
			a.setActive(1)
		}
		posts[page]()
		a.on(owner, func() {
			tt.Frame()
			if page == 0 {
				requirePineHistoryError(t, a.seriesFor(ind))
			}
		})
	}
	a.on(owner, func() {
		s := a.seriesFor(ind)
		last := len(a.bars) - 1
		if s.vm.Err != nil || len(a.bars) != 3000 || s.at(0, last) != 3000 || s.at(1, last) != 300455 {
			t.Fatalf("recovery bars=%d error=%v plots=%v", len(a.bars), s.vm.Err, s.out)
		}
		if a.view != view || a.scale != scale || !slices.Equal(ind.Params, params) || a.bars[last].C != 100.5 {
			t.Fatal("recovery changed viewport, parameters or live tail")
		}
		if a.feedPage == shared || !slices.Equal(a.feedPage.bars, a.bars) {
			t.Fatal("owner retained shared page")
		}
	})
	if len(jobs) != 2 || len(rt.asks) != 2 || len(peer.bars) != 1000 || peer.feedPage != shared || a.cell != peer {
		t.Fatal("recovery changed peer or fetched unnecessary page")
	}
}

func TestPineHistoryUsesCoveredLocalCacheBeforeNetwork(t *testing.T) {
	a, ind := pineHistoryApp(t, pineHistoryScript)
	bars := pineHistoryBars()
	a.atStart = true
	a.icons.dir = t.TempDir()
	rt := &klineCacheTransport{bars: bars}
	a.bin.HTTP = &http.Client{Transport: rt}
	feed, ok := a.barFeed(a.symbol).(*cachedBarFeed)
	if !ok {
		t.Fatal("bar feed does not expose the local cache")
	}
	key := feed.identity
	key.Symbol, key.Interval = a.symbol, a.interval
	cached := slices.Clone(bars[2000:3001])
	file := key.path(filepath.Join(a.icons.dir, "klines"))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	snapshot := klineSnapshot{Version: klineCacheVersion, Key: key, Bars: cached, Coverage: []klineCoverage{{From: cached[0].T, To: cached[len(cached)-1].T}}}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	tt := pineHistoryTester(a)
	defer tt.Close()
	requirePineHistoryError(t, a.seriesFor(ind))
	if len(jobs) != 1 {
		t.Fatalf("history jobs = %d, want one", len(jobs))
	}
	jobs[0]()
	for range 4 {
		tt.Frame()
	}
	if len(a.bars) != 2000 || a.seriesFor(ind).vm.Err != nil || len(rt.calls()) != 0 {
		t.Fatalf("cache recovery bars=%d err=%v network requests=%v", len(a.bars), a.seriesFor(ind).vm.Err, rt.calls())
	}
}

func TestPineHistoryNetworkBudget(t *testing.T) {
	a, ind := pineHistoryApp(t, pineHistoryInvalidScript)
	bars := make([]market.Bar, (maxPineHistoryPages+2)*fullPageBars)
	for i := range bars {
		bars[i] = market.Bar{T: 1_700_000_000_000 + int64(i)*900_000, O: 100, H: 102, L: 98, C: 100, V: 100}
	}
	a.bars = slices.Clone(bars[len(bars)-fullPageBars:])
	rt := &pineHistoryTransport{page: pineHistoryPageTransport{bars: bars[:len(bars)-fullPageBars]}}
	a.bin.HTTP = &http.Client{Transport: rt}
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	tt := pineHistoryTester(a)
	defer tt.Close()
	requirePineHistoryError(t, a.seriesFor(ind))
	for page := range maxPineHistoryPages {
		if len(jobs) != page+1 {
			t.Fatalf("jobs=%d on page %d", len(jobs), page)
		}
		jobs[page]()
		tt.Frame()
		requirePineHistoryError(t, a.seriesFor(ind))
	}
	if len(jobs) != maxPineHistoryPages+1 || len(rt.asks) != maxPineHistoryPages {
		t.Fatalf("cache lookup jobs=%d network requests=%d", len(jobs), len(rt.asks))
	}
	jobs[maxPineHistoryPages]()
	tt.Frame()
	if len(rt.asks) != maxPineHistoryPages || a.older || !a.pineHistoryStopped || a.pineHistoryPages != maxPineHistoryPages {
		t.Fatal("exhausted budget fetched more history")
	}
}

func TestPineHistorySkipsReplayStrategyAndOtherErrors(t *testing.T) {
	for _, mode := range []string{"replay", "strategy", "other error", "first bar", "renko", "v5 negative index"} {
		t.Run(mode, func(t *testing.T) {
			src := pineHistoryScript
			if mode == "strategy" {
				src = strings.Replace(src, "indicator(", "strategy(", 1)
			}
			if mode == "other error" {
				src = `//@version=6
indicator("Other error")
runtime.error("array out of bounds")
plot(close)`
			}
			if mode == "first bar" {
				src = strings.Replace(pineHistoryInvalidScript, "barstate.islast", "barstate.isfirst", 1)
			}
			if mode == "v5 negative index" { // out of range before v6 however long the array
				src = strings.Replace(pineHistoryInvalidScript, "values.get(1)", "values.get(-1)", 1)
			}
			a, ind := pineHistoryApp(t, src)
			if mode == "renko" {
				a.set.Chart.Type = "renko"
			}
			if mode == "replay" {
				a.replay.active, a.replay.full = true, a.bars
			}
			jobs := 0
			a.spawn = func(func()) { jobs++ }
			tt := pineHistoryTester(a)
			defer tt.Close()
			if a.seriesFor(ind).vm.Err == nil || jobs != 0 || a.older {
				t.Fatal("excluded script requested history")
			}
		})
	}
}

func TestPineHistoryIgnoresStalePage(t *testing.T) {
	for _, mode := range []string{"generation", "oldest", "replay", "renko", "cancel", "empty"} {
		t.Run(mode, func(t *testing.T) {
			a, ind := pineHistoryApp(t, pineHistoryScript)
			rt := &pineHistoryTransport{page: pineHistoryPageTransport{bars: pineHistoryBars()[:3000]}}
			a.bin.HTTP = &http.Client{Transport: rt}
			ctx, cancel := context.WithCancel(a.ctx)
			defer cancel()
			a.ctx = ctx
			var jobs, posts []func()
			a.spawn = func(fn func()) { jobs = append(jobs, fn) }
			a.postModel = func(fn func()) { posts = append(posts, fn) }
			tt := pineHistoryTester(a)
			defer tt.Close()
			requirePineHistoryError(t, a.seriesFor(ind))
			jobs[0]()
			switch mode {
			case "generation":
				a.gen++
			case "oldest":
				a.bars = slices.Clone(pineHistoryBars()[2900:])
			case "replay":
				a.replay.active, a.replay.full = true, a.bars
			case "cancel":
				cancel()
			case "renko":
				a.set.Chart.Type = "renko"
			case "empty":
				a.bars = nil
			}
			before, view := slices.Clone(a.bars), a.view
			posts[0]()
			if !slices.Equal(a.bars, before) || a.view != view {
				t.Fatal("stale page changed chart")
			}
		})
	}
}

// A page overlapping the first bar is still a full one: scrolling left goes
// on loading older bars after it.
func TestPineHistoryOverlappingPageKeepsOlderLoading(t *testing.T) {
	a, ind := pineHistoryApp(t, pineHistoryInvalidScript)
	bars := pineHistoryBars()
	rt := &pineHistoryTransport{page: pineHistoryPageTransport{bars: bars[2010:3010]}, noNew: true}
	a.bin.HTTP = &http.Client{Transport: rt}
	var jobs []func()
	a.spawn = func(fn func()) { jobs = append(jobs, fn) }
	tt := pineHistoryTester(a)
	defer tt.Close()
	requirePineHistoryError(t, a.seriesFor(ind))
	jobs[0]()
	tt.Frame()
	if len(a.bars) != 1990 || a.bars[0].T != bars[2010].T || a.atStart {
		t.Fatalf("bars=%d atStart=%v", len(a.bars), a.atStart)
	}
}
