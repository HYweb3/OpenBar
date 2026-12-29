package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/market"
)

// fakeDerivs is Binance's perpetuals API as the derivatives data reads it:
// open interest now and in its history, a period apart, OI(T) at T, the
// last half hour's 5-minute samples rising 0.2% each, and minute bars
// under price, rising too.
type fakeDerivs struct {
	mu    sync.Mutex
	price float64 // the minute bars' newest close
	asked []string
	oiNow float64
}

func histOI(t, period int64) float64 { return 100_000 + float64(t/period%7)*100 }

func (f *fakeDerivs) serve(t *testing.T) market.Perp {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.URL.Path+"?"+r.URL.RawQuery)
		price, oiNow := f.price, f.oiNow
		f.mu.Unlock()
		q := r.URL.Query()
		now := time.Now().UnixMilli()
		type row map[string]any
		var out any
		switch r.URL.Path {
		case "/fapi/v1/openInterest":
			out = row{"symbol": q.Get("symbol"), "openInterest": strconv.FormatFloat(oiNow, 'f', -1, 64), "time": now}
		case "/futures/data/openInterestHist":
			period := map[string]int64{"5m": 300_000, "15m": 900_000, "1h": 3_600_000}[q.Get("period")]
			limit, _ := strconv.Atoi(q.Get("limit"))
			end, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
			if end == 0 {
				end = now
			}
			end = end / period * period
			if q.Get("endTime") == "" {
				end -= period // as Binance's, a period behind
			}
			var rows []row
			for i := limit - 1; i >= 0; i-- {
				t := end - int64(i)*period
				oi := histOI(t, period)
				if limit == 7 { // the half hour seeding the regimes
					oi = 100_000 + float64(6-i)*200
				}
				rows = append(rows, row{"symbol": q.Get("symbol"), "sumOpenInterest": strconv.FormatFloat(oi, 'f', -1, 64),
					"sumOpenInterestValue": strconv.FormatFloat(oi*80_000, 'f', -1, 64), "timestamp": t})
			}
			out = rows
		case "/fapi/v1/premiumIndex":
			out = row{"symbol": q.Get("symbol"), "markPrice": "80016", "indexPrice": "80000", "lastFundingRate": "0.0001", "nextFundingTime": now + 3_600_000}
		case "/fapi/v1/fundingInfo":
			out = []row{{"symbol": "BTCUSDT", "fundingIntervalHours": 4}}
		case "/fapi/v1/klines":
			var rows [][]any
			iv := map[string]int64{"1m": 60_000, "5m": 300_000, "15m": 900_000, "1h": 3_600_000}[q.Get("interval")]
			end := now / iv * iv
			limit, _ := strconv.Atoi(q.Get("limit"))
			for i := limit - 1; i >= 0; i-- {
				c := strconv.FormatFloat(price*(1-float64(i)*0.0002), 'f', -1, 64)
				rows = append(rows, []any{end - int64(i)*iv, c, c, c, c, "10", 0, "0", 1, "5", "0", "0"})
			}
			out = rows
		default:
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return market.Perp{HTTP: srv.Client(), Base: srv.URL}
}

// derivApp is perpApp on BTCUSDT.P's hour bars, its derivatives data from
// fake, the work it spawns run and what it posts handed to the test.
func derivApp(t *testing.T, fake *fakeDerivs) (*application, chan func()) {
	a := perpApp()
	a.open("BTCUSDT.P", "1h")
	a.loading, a.bars, a.stream = false, fakeBars(600, 3_600_000), live
	end := time.Now().Truncate(time.Hour).UnixMilli()
	for i := range a.bars {
		a.bars[i].T = end - int64(len(a.bars)-1-i)*3_600_000
	}
	fake.price, fake.oiNow = a.bars[599].C*0.999, 101_500
	perp := fake.serve(t)
	a.derivsOf = func(sym string) (derivSource, bool) { return perp, binancePerp(sym) }
	posts := make(chan func(), 64)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	return a, posts
}

// until runs what comes in, a frame after each, till done says so.
func until(t *testing.T, tt interface{ Frame() }, posts chan func(), done func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !done() {
		select {
		case f := <-posts:
			f()
			tt.Frame()
		case <-deadline:
			t.Fatal("timed out")
		}
	}
}

// 订单流 › 持仓量 on a Binance perpetual: added from the list, it polls the
// open interest and reads its history back to the first bar, drawing it as
// each bar closed; its legend has the regimes, the chart's legend funding
// over 8 hours and a year and the basis. Off a Binance perpetual it is
// greyed out in the list; taken off the chart, the polls stop.
func TestOpenInterestPane(t *testing.T) {
	fake := &fakeDerivs{}
	a, posts := derivApp(t, fake)
	a.funding, a.fundingOf = market.Funding{Mark: 80_016, Index: 80_000, Rate: 0.0001, Hours: 4, Next: time.Now().Add(time.Hour).UnixMilli()}, "BTCUSDT.P"
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("持仓")
	tt.Frame()
	click(t, tt, "添加 OI")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(a.indicators) == 0 || a.indicators[len(a.indicators)-1].Kind != "oi" {
		t.Fatalf("indicators: %+v", a.indicators)
	}
	ind := &a.indicators[len(a.indicators)-1]
	until(t, tt, posts, func() bool {
		f := a.deriv
		return f != nil && len(f.live) == 8 && f.live[0].OI == 100_000 && f.live[7].OI == 101_500 && f.histFrom != 0 && f.histFrom <= a.bars[0].T && !f.histBusy
	})
	tt.Frame()
	s := a.seriesFor(ind)
	for _, i := range []int{0, 100, 597} {
		if want := histOI(a.bars[i].T+3_600_000, 3_600_000); s.at(0, i) != want {
			t.Errorf("bar %d: %v, want %v", i, s.at(0, i), want)
		}
	}
	if got := s.at(0, 599); got != 101_500 {
		t.Errorf("the newest bar: %v, want the poll's 101500", got)
	}
	// Binance's history a period behind, the bar closed before the polls
	// began has none, till its sample comes.
	// (but in the hour's first 40 minutes a seed of the regimes falls in it,
	// or on its close: the sample at the newest bar's open is its value)
	if !math.IsNaN(s.at(0, 598)) && a.deriv.live[0].T > a.bars[599].T || !math.IsNaN(s.at(1, 597)) {
		t.Errorf("the bar before the polls began: %v; the change drawn while the open interest is shown: %v", s.at(0, 598), s.at(1, 597))
	}
	a.deriv.addTail([]market.OpenInterest{{T: a.bars[599].T, OI: 100_250}})
	a.deriv.rev++
	if s = a.seriesFor(ind); s.at(0, 598) != 100_250 {
		t.Errorf("the history's newest: %v", s.at(0, 598))
	}
	// The history a period behind and the polls just begun: 15 minutes reads
	// across the history, 1 and 5 not yet.
	if c, ok := a.deriv.regime(900_000); !ok || c.Regime != deriv.NewLongs {
		t.Errorf("15m: %+v %v", c, ok)
	}
	for _, w := range []int64{60_000, 300_000} {
		if c, ok := a.deriv.regime(w); ok {
			t.Errorf("%d: %+v", w, c)
		}
	}
	for _, want := range []string{"1m ", "收集中", "5m ", "15m ", "新多", "基差 +2.0 bp", "（4 小时一次，折 8h +0.0200%，年化 +21.90%）"} {
		if !tt.HasText(want) {
			t.Errorf("no %q", want)
		}
	}
	shot(t, tt, "oi-pane")

	// Its change from bar to bar, in USDT.
	ind.Params = []float64{1, 1}
	s = a.seriesFor(ind)
	if want := (histOI(a.bars[51].T+3_600_000, 3_600_000) - histOI(a.bars[50].T+3_600_000, 3_600_000)) * 80_000; math.Abs(s.at(1, 51)-want) > 1e-3 || !math.IsNaN(s.at(0, 51)) {
		t.Errorf("change in USDT: %v, want %v", s.at(1, 51), want)
	}
	ind.Params = []float64{0, 0}

	// Off the chart, the polls stop.
	feed := a.deriv
	a.deleteIndicator(ind.ID)
	tt.Frame()
	if a.deriv != nil || feed == nil {
		t.Fatal("the feed outlived the indicator")
	}

	// A spot pair: greyed out, and a click adds nothing.
	a.open("BTCUSDT", "1h")
	a.loading, a.bars, a.stream = false, fakeBars(600, 3_600_000), live
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("持仓")
	tt.Frame()
	n := len(a.indicators)
	if !tt.HasText("持仓量 · 仅支持币安和 Gate 的 U 本位永续") {
		t.Fatal("not greyed out on a spot pair")
	}
	click(t, tt, "添加 OI")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.indicators) != n {
		t.Fatal("added on a spot pair")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var hist int
	for _, q := range fake.asked {
		if strings.Contains(q, "limit=500&period=1h") {
			hist++
		}
	}
	if hist != 2 {
		t.Errorf("asked for %d pages of history, want 2: %v", hist, fake.asked)
	}
}

// 订单流 › 爆仓价位热力图（估算） on a Binance perpetual: it reads the
// window's own bars and open interest, at the window's period, runs the
// model and draws it behind the candles; its legend says it is a model's
// and where the strongest bands are. Another window reads again.
func TestLiquidationMap(t *testing.T) {
	fake := &fakeDerivs{}
	a, posts := derivApp(t, fake)
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("热力")
	tt.Frame()
	click(t, tt, "添加 LIQMAP")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	until(t, tt, posts, func() bool { return a.lmap != nil && a.lmap.rev > 0 })
	tt.Frame()
	m := a.lmap.m
	if a.lmap.err != "" || len(m.Times) != 289 || m.Scale <= 0 || m.Bins != liqMapBins {
		t.Fatalf("map: %d columns, scale %v, err %q", len(m.Times), m.Scale, a.lmap.err)
	}
	for _, want := range []string{"估算模型", "上方空头", "下方多头"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in the legend", want)
		}
	}
	shot(t, tt, "liq-map")
	ind := &a.indicators[len(a.indicators)-1]
	ind.Params[0] = 3 // 7d
	a.save()
	tt.Frame()
	until(t, tt, posts, func() bool { return a.lmap != nil && a.lmap.win == 3 && a.lmap.rev > 0 })
	if n := len(a.lmap.m.Times); n != 169 {
		t.Fatalf("7d: %d columns", n)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, want := range []string{"/fapi/v1/klines?interval=5m&limit=289&symbol=BTCUSDT", "/futures/data/openInterestHist?limit=289&period=5m&symbol=BTCUSDT",
		"/fapi/v1/klines?interval=1h&limit=169&symbol=BTCUSDT"} {
		if !slices.Contains(fake.asked, want) {
			t.Errorf("not asked %s: %v", want, fake.asked)
		}
	}
}
