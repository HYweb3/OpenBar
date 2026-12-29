package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// extFeed serves extApp's stocks' moves out of the regular hours, as Yahoo's
// v7 spark has them (AAPL up 2.01%, TSLA down 0.49%, MSFT with none) and, late,
// as TradingView's scanner has them (AAPL up 5%).
type extFeed struct {
	asked, late atomic.Int32 // requests to each
	open        atomic.Bool  // the regular session has begun, none traded since
	down        atomic.Bool  // Yahoo answers nothing
}

func (f *extFeed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/america/scan" {
		f.late.Add(1)
		fmt.Fprint(w, `{"data":[{"s":"NASDAQ:AAPL","d":["AAPL",true,"out_of_session",null,null,105,5]}]}`)
		return
	}
	f.asked.Add(1)
	if f.down.Load() {
		http.Error(w, "down", http.StatusBadGateway)
		return
	}
	now := time.Now().Unix()
	begins := now + 3600
	if f.open.Load() {
		begins = now - 30
	}
	stock := func(symbol, price string) string {
		return fmt.Sprintf(`{"symbol":%q,"response":[{"meta":{"regularMarketPrice":100,"tradingPeriods":{"pre":[[{"start":%d,"end":%d}]],"regular":[[{"start":%[3]d,"end":%[4]d}]]}},
			"timestamp":[%d],"indicators":{"quote":[{"close":[%s]}]}}]}`, symbol, now-3600, begins, begins+3600, now-60, price)
	}
	fmt.Fprintf(w, `{"spark":{"result":[%s,%s,%s]}}`, stock("AAPL", "102.01"), stock("TSLA", "99.51"), stock("MSFT", "null"))
}

// extApp is testApp watching three US stocks with a coin, their moves out of
// the regular hours served by feed.
func extApp(t *testing.T) (a *application, feed *extFeed) {
	feed = new(extFeed)
	srv := httptest.NewServer(feed)
	t.Cleanup(srv.Close)
	a = testApp()
	a.yahoo = market.Yahoo{HTTP: srv.Client(), Base: srv.URL}
	a.tv = market.TVScan{HTTP: srv.Client(), Base: srv.URL}
	a.set.Watch = []string{"BTCUSDT", "US:AAPL", "US:TSLA", "US:MSFT"}
	for _, s := range a.set.Watch[1:] {
		a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101}
	}
	a.spawn = func(f func()) { f() }
	return a, feed
}

// minuteOn is a minute later: every price is asked for again.
func minuteOn(a *application) {
	for s, e := range a.ext {
		e.asked = time.Time{}
		a.ext[s] = e
	}
	a.refreshQuoteContext()
}

func extShown(tt *ui.Tester) bool {
	_, ok := tt.Find(lang.F("按%s排序", lang.T("盘前/后")))
	return ok
}

// A US stock's pre-market or after-hours move shows in the watchlist's Ext
// column as it starts, in the up or the down color with the session's dot;
// a stock without one shows none. One request asks for them all, not again
// within the minute.
func TestWatchExtColumn(t *testing.T) {
	a, feed := extApp(t)
	tt := newTester(a, true)
	if !extShown(tt) {
		t.Fatal("no Ext column at the watchlist's own width")
	}
	if n := feed.asked.Load(); n != 1 {
		t.Fatalf("%d requests for the moves, want one", n)
	}
	up, ok := tt.Find("+2.01%")
	down, ok2 := tt.Find("-0.49%")
	if !ok || !ok2 {
		t.Fatalf("moves not shown: %v", tt.Texts())
	}
	if inkIn(tt, up, a.pal.up) == 0 || inkIn(tt, up, a.pal.down) != 0 {
		t.Error("AAPL's +2.01% is not in the up color")
	}
	if inkIn(tt, down, a.pal.down) == 0 || inkIn(tt, down, a.pal.up) != 0 {
		t.Error("TSLA's -0.49% is not in the down color")
	}
	if dot, ok := tt.Find("盘前"); !ok || dot.X > up.X {
		t.Error("no 盘前 dot before the moves")
	}
	if q, ok := a.extQuote("US:MSFT"); ok {
		t.Errorf("MSFT has no move, yet shows %+v", q)
	}

	a.refreshQuoteContext()
	if n := feed.asked.Load(); n != 1 {
		t.Fatalf("asked again within the minute: %d requests", n)
	}
	shot(t, tt, "watch-ext")
}

// A click on Ext's name sorts by the move, high to low then low to high,
// the stock without one last either way; the column menu hides it, and
// hidden it asks for nothing.
func TestWatchExtSortAndHide(t *testing.T) {
	a, feed := extApp(t)
	a.set.Chart.WatchW = 520
	tt := newTester(a, true)
	us := func() []string {
		return slices.DeleteFunc(syms(a.watchRows()), func(s string) bool { return !market.IsUSStock(s) })
	}
	click(t, tt, "按盘前/后排序")
	if got, want := us(), []string{"US:AAPL", "US:TSLA", "US:MSFT"}; a.set.WatchSort != (sortBy{"ext", true}) || !slices.Equal(got, want) {
		t.Fatalf("high to low: %+v %v, want %v", a.set.WatchSort, got, want)
	}
	click(t, tt, "按盘前/后排序")
	if got, want := us(), []string{"US:TSLA", "US:AAPL", "US:MSFT"}; !slices.Equal(got, want) {
		t.Fatalf("low to high: %v, want %v", got, want)
	}

	click(t, tt, "自选列表的列")
	if err := tt.ChooseMenuItem("盘前/后"); err != nil {
		t.Fatalf("%v in %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Frame()
	if extShown(tt) || tt.HasText("+2.01%") {
		t.Fatal("Ext still shows, switched off")
	}
	minuteOn(a)
	if n := feed.asked.Load(); n != 1 {
		t.Fatalf("hidden, it asked again: %d requests", n)
	}
}

// The stock on the chart has one extended-hours price: its row's Ext, the
// detail's line, the chart's dashed line and the order by Ext tell the same,
// from one request, and follow it together (#252). At the open it goes from
// all of them, though the stock has not traded since (#258).
func TestExtendedPriceIsOneEverywhere(t *testing.T) {
	a, feed := extApp(t)
	a.spawn = func(func()) {}
	a.open("US:AAPL", "1d")
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(600, 86_400_000), true, live
	for i := range a.bars { // about 102, for the line to be in sight
		b := &a.bars[i]
		b.O, b.H, b.L, b.C = 101, 104, 99, 102
	}
	a.set.Chart.WatchDetail = true
	a.set.WatchSort = sortBy{"ext", true}
	a.ext = map[string]extState{}
	a.spawn = func(f func()) { f() }
	tt := newTester(a, true)
	count := func(want string) (n int) {
		for _, s := range tt.Texts() {
			n += strings.Count(s, want)
		}
		return n
	}
	if n := count("+2.01%"); n != 2 || !axisHas(tt, a, preColor) {
		t.Fatalf("+2.01%% shows %d times, on the axis %v: %v", n, axisHas(tt, a, preColor), tt.Texts())
	}
	if n := feed.asked.Load(); n != 1 {
		t.Fatalf("%d requests for the row and the detail, want one", n)
	}
	us := func() []string {
		return slices.DeleteFunc(syms(a.watchRows()), func(s string) bool { return !market.IsUSStock(s) })
	}
	if got, want := us(), []string{"US:AAPL", "US:TSLA", "US:MSFT"}; !slices.Equal(got, want) {
		t.Fatalf("by Ext %v, want %v", got, want)
	}

	feed.open.Store(true)
	minuteOn(a)
	a.cell.repaintData()
	tt.Frame()
	tt.Frame()
	if tt.HasExactText("盘前") || count("+2.01%") != 0 || axisHas(tt, a, preColor) {
		t.Fatalf("the pre-market shows after the open: %v", tt.Texts())
	}
	if _, ok := a.extQuote("US:TSLA"); ok {
		t.Fatal("another row keeps its pre-market move")
	}
}

// With Yahoo away the prices are TradingView's, for the row and the detail
// alike, and the tip tells how late; one failure does not put them in place
// of Yahoo's newer ones.
func TestExtendedFallsBackToTradingView(t *testing.T) {
	a, feed := extApp(t)
	a.refreshQuoteContext()
	feed.down.Store(true)
	minuteOn(a)
	if q, ok := a.extQuote("US:AAPL"); !ok || q.Price != 102.01 || feed.late.Load() != 1 {
		t.Fatalf("one failure: %+v, %d late requests", q, feed.late.Load())
	}
	if tip := a.extTip("US:AAPL", a.ext["US:AAPL"].q); strings.Contains(tip, "晚") {
		t.Fatalf("a price just in: %q", tip)
	}
	e := a.ext["US:AAPL"]
	e.q.At = time.Now().Add(-16 * time.Minute).UnixMilli()
	a.ext["US:AAPL"] = e
	minuteOn(a)
	q := a.ext["US:AAPL"].q
	if q.Price != 105 || q.Session != market.SessionPost {
		t.Fatalf("Yahoo long away: %+v", q)
	}
	if tip := a.extTip("US:AAPL", q); !strings.Contains(tip, "晚 15 分钟") {
		t.Fatalf("TradingView's price: %q", tip)
	}
}

// A watchlist of coins has no US stock to show a move for: no Ext column,
// no request.
func TestWatchExtNotForCoins(t *testing.T) {
	a, feed := extApp(t)
	a.set.Watch = a.set.Watch[:1]
	tt := newTester(a, true)
	if extShown(tt) || feed.asked.Load() != 0 {
		t.Fatalf("coins only: Ext shown %v, %d requests", extShown(tt), feed.asked.Load())
	}
	if !tt.HasText("涨跌%") {
		t.Fatal("the other columns went too")
	}
}

// In English the column reads Ext, and nothing of it in Chinese.
func TestWatchExtEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, _ := extApp(t)
	tt := newTester(a, true)
	if !tt.HasExactText("Ext") || !extShown(tt) {
		t.Fatalf("no Ext header: %v", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese: %q", s)
		}
	}
}
