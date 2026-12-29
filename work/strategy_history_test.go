package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// rangeApp is the moving average strategy's report open over the newest 1000
// of all 15-minute bars, the older ones to be had from rt. What the chart
// asks for waits in the queue run takes from.
func rangeApp(t *testing.T, rt http.RoundTripper, all []market.Bar) (a *application, tt *ui.Tester, run func() bool) {
	t.Helper()
	a = testApp()
	a.bin = market.Binance{HTTP: &http.Client{Transport: rt}}
	a.interval = "15m"
	a.bars, a.atStart = all[len(all)-1000:], false
	kind, _ := kindOf("strat_ma_cross")
	a.addIndicator(kind)
	tt = newTester(a, true)
	t.Cleanup(tt.Close)
	var queue []func()
	a.spawn = func(fn func()) { queue = append(queue, fn) }
	a.openStrategyTester(0)
	tt.Frame()
	return a, tt, func() bool {
		if len(queue) == 0 {
			return false
		}
		fn := queue[0]
		queue = queue[1:]
		fn()
		tt.Frame()
		return true
	}
}

// Picking a range downloads the bars it needs and the warm-up before them,
// page by page, and the report is then over the whole range.
func TestStrategyRangeDownloadsItsBars(t *testing.T) {
	all := readmeBars(20_000, 900_000) // 208 days
	source := &pineHistoryPageTransport{bars: all}
	a, tt, run := rangeApp(t, source, all)
	if run() {
		t.Fatal("opening the report downloaded history no range was picked for")
	}
	offset := a.view.offset
	click(t, tt, "最近60天")
	if !tt.HasText("正在下载历史 K 线…") {
		t.Fatalf("no loading state: %q", tt.Texts())
	}
	for run() {
	}
	from, _, _ := a.strategyRangeBounds(a.bars)
	if i := firstBarAt(a.bars, from.UnixMilli()); i < strategyWarmup || i >= strategyWarmup+fullPageBars {
		t.Fatalf("%d bars before the range, want %d and less than a page more", i, strategyWarmup)
	}
	if tt.HasText("正在下载历史 K 线…") || a.view.offset != offset {
		t.Fatalf("the download did not end quietly: offset %v, was %v, %q", a.view.offset, offset, tt.Texts())
	}
	r := a.activeStrategyResult()
	if r.first != from.UnixMilli() || len(r.res.Trades) == 0 {
		t.Fatalf("the backtest begins %v with %d trades, want %v", time.UnixMilli(r.first), len(r.res.Trades), from)
	}
	for _, tr := range r.res.Trades {
		if tr.EntryTime < r.first || a.bars[tr.EntryBar].T != tr.EntryTime {
			t.Fatalf("trade %+v is before %v or not on its bar", tr, from)
		}
	}

	// Further back than the source goes: all there is, and since when.
	click(t, tt, "最近1年")
	for run() {
	}
	if want := lang.F("数据源最早只有 %s 的 K 线，回测从这天开始", time.UnixMilli(all[0].T).Format(strategyDateLayout)); len(a.bars) != len(all) || !tt.HasExactText(want) {
		t.Fatalf("%d of %d bars, no %q in %q", len(a.bars), len(all), want, tt.Texts())
	}
}

// refusing answers no request.
type refusing struct{ asked int }

func (r *refusing) RoundTrip(req *http.Request) (*http.Response, error) {
	r.asked++
	return nil, http.ErrHandlerTimeout
}

// A page that does not come is asked for again after a pause, three times,
// then the report says so; a date half typed asks for nothing; and a page of
// the market left is dropped.
func TestStrategyRangeDownloadStops(t *testing.T) {
	pause := olderPause
	// Long enough that one rendered frame, slow under the race detector, does
	// not outlast the pause before the test asks for a retry.
	olderPause = time.Second
	t.Cleanup(func() { olderPause = pause })
	all := readmeBars(20_000, 900_000)
	source := &refusing{}
	a, tt, run := rangeApp(t, source, all)
	_, to, _ := a.strategyRangeBounds(a.bars)
	end := to.Format(strategyDateLayout)
	a.chooseStrategyRange("custom", to.AddDate(0, 0, -60).Format(strategyDateLayout)[:9], end)
	if run() {
		t.Fatal("a half-typed date started a download")
	}
	a.chooseStrategyRange("custom", to.AddDate(0, 0, -60).Format(strategyDateLayout), end)
	perTry := 0
	for run() {
		if perTry == 0 {
			perTry = source.asked
			a.loadOlder()
			if a.older {
				t.Fatal("asked again without a pause")
			}
		}
	}
	if source.asked != maxOlderFails*perTry || !tt.HasText("历史 K 线没下载下来") {
		t.Fatalf("%d requests, %d a try, %q", source.asked, perTry, tt.Texts())
	}

	a.bin = market.Binance{HTTP: &http.Client{Transport: &pineHistoryPageTransport{bars: all}}}
	click(t, tt, "最近60天")
	run()
	if len(a.bars) != 2000 {
		t.Fatalf("picking a range again did not go on: %d bars", len(a.bars))
	}
	a.open("ETHUSDT", "15m")
	run() // the page asked for BTC
	if len(a.bars) != 0 {
		t.Fatalf("the market left put %d bars on the new one", len(a.bars))
	}
}
