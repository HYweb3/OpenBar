package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// extApp is testApp watching three US stocks with a coin, their moves out
// of the regular hours served by a scanner of the test's own: AAPL up
// 2.01%, TSLA down 0.49%, MSFT with none. asked counts its requests.
func extApp(t *testing.T) (a *application, asked *atomic.Int32) {
	asked = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		fmt.Fprint(w, `{"data":[
			{"s":"NASDAQ:AAPL","d":["AAPL",true,102.01,2.01]},
			{"s":"NASDAQ:TSLA","d":["TSLA",true,99.51,-0.49]},
			{"s":"NASDAQ:MSFT","d":["MSFT",true,null,null]}]}`)
	}))
	t.Cleanup(srv.Close)
	a = testApp()
	a.tv = market.TVScan{HTTP: srv.Client(), Base: srv.URL}
	a.spawn = func(f func()) { f() }
	a.set.Watch = []string{"BTCUSDT", "US:AAPL", "US:TSLA", "US:MSFT"}
	for _, s := range a.set.Watch[1:] {
		a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101}
	}
	return a, asked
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
	a, asked := extApp(t)
	tt := newTester(a, true)
	if !extShown(tt) {
		t.Fatal("no Ext column at the watchlist's own width")
	}
	if n := asked.Load(); n != 1 {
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
	session := sessionName(market.ExtSession(time.Now()))
	if dot, ok := tt.Find(session); !ok || dot.X > up.X {
		t.Errorf("no %s dot before the moves", session)
	}
	if q := a.watchExt.quotes["US:MSFT"]; q.Base != 0 {
		t.Errorf("MSFT has no move, yet shows %+v", q)
	}

	a.refreshQuoteContext()
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked again within the minute: %d requests", n)
	}
	shot(t, tt, "watch-ext")
}

// A click on Ext's name sorts by the move, high to low then low to high,
// the stock without one last either way; the column menu hides it, and
// hidden it asks for nothing.
func TestWatchExtSortAndHide(t *testing.T) {
	a, asked := extApp(t)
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
	a.watchExt.asked = time.Time{} // a minute on
	a.refreshQuoteContext()
	if n := asked.Load(); n != 1 {
		t.Fatalf("hidden, it asked again: %d requests", n)
	}
}

// A watchlist of coins has no US stock to show a move for: no Ext column,
// no request.
func TestWatchExtNotForCoins(t *testing.T) {
	a, asked := extApp(t)
	a.set.Watch = a.set.Watch[:1]
	tt := newTester(a, true)
	if extShown(tt) || asked.Load() != 0 {
		t.Fatalf("coins only: Ext shown %v, %d requests", extShown(tt), asked.Load())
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
