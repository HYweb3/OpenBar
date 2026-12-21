package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

// A UCITS ETF typed in the symbol search shows on both exchanges listing it,
// and picked, opens on the chart from Yahoo: its exchange, its currency and
// its 15 minutes in the legend and the status; it goes under 欧股 (#135).
func TestEuropeanETFFromTheSearch(t *testing.T) {
	a := testApp()
	a.set.Watch = []string{"BTCUSDT"}
	tt := newTester(a, true)
	a.openSymSearch("vwce")
	tt.Frame()
	tt.Frame()
	for _, sym := range []string{"XETR:VWCE", "MIL:VWCE"} {
		if !symbolRowShown(t, a, tt, sym) {
			t.Fatalf("%s is not in the results", sym)
		}
	}
	click(t, tt, "VWCE Vanguard 富时全球 UCITS ETF（累积）")
	if a.symbol != "XETR:VWCE" || sectionOf(a.symbol) != "eu" {
		t.Fatalf("after picking VWCE: showing %s", a.symbol)
	}
	if _, ok := a.feedOf(a.symbol).(market.Yahoo); !ok {
		t.Fatal("VWCE not from Yahoo")
	}
	a.loading, a.bars, a.atStart, a.stream = false, fakeBars(300, 3_600_000), true, live
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"  ·  1小时  ·  Xetra · EUR · 晚 15 分钟", "延迟 15 分钟"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q", want)
		}
	}
	if tt.HasText("实时") {
		t.Fatal("a 15-minute-late ETF said to be live")
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	if got := a.dayOf()(time.Date(2026, 3, 3, 15, 0, 0, 0, berlin).UnixMilli()); got != time.Date(2026, 3, 3, 9, 0, 0, 0, berlin).UnixMilli() {
		t.Fatalf("Xetra's day begins at %s", time.UnixMilli(got).In(berlin))
	}
}

// A Yahoo ticker typed in the search (mc.pa, CSPX.L) is offered as its
// European market; London's go under 英股 and read in English too.
func TestSearchOffersEuropeanTickers(t *testing.T) {
	a := testApp()
	for q, want := range map[string]string{"mc.pa": "EURONEXT:MC", "ASML.AS": "XAMS:ASML", "CSPX.L": "LSE:CSPX", "nesn.sw": "SIX:NESN", "san.mc": "BME:SAN", "XETR:SIE": "XETR:SIE"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v, want %s first", q, hits, want)
		}
	}
	if sectionOf("LSE:CSPX") != "uk" || a.venue("LSE:CSPX") != "伦敦证券交易所 · USD · 晚 15 分钟" {
		t.Fatalf("CSPX: %s, %s", sectionOf("LSE:CSPX"), a.venue("LSE:CSPX"))
	}
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	if got := a.venue("EURONEXT:MC"); got != "Euronext Paris · EUR · 15 min late" {
		t.Fatalf("in English: %q", got)
	}
}

// A name nothing on the computer finds (zalando) asks Yahoo's search, though
// Nasdaq's list is in; the European share it finds shows and opens.
func TestSearchAsksYahooForEurope(t *testing.T) {
	prevUS := searchUSDelay
	searchUSDelay = 10 * time.Millisecond
	t.Cleanup(func() { searchUSDelay = prevUS })
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/search") {
			searches.Add(1)
			fmt.Fprint(w, `{"quotes":[{"symbol":"ZAL.DE","exchange":"GER","quoteType":"EQUITY","longname":"Zalando SE"},{"symbol":"ZLNDY","exchange":"PNK","quoteType":"EQUITY","shortname":"Zalando"}]}`)
		}
	}))
	defer srv.Close()
	queue := make(chan func(), 100)
	a := testApp()
	a.yahoo = market.Yahoo{HTTP: srv.Client(), Base: srv.URL}
	a.spawn = func(f func()) { f() }
	a.us.fetch = func(context.Context) ([]byte, error) { return usList(50), nil }
	a.loadStocks()
	a.spawn = func(f func()) { go f() }
	a.post = func(f func()) { queue <- f }
	tt := newTester(a, true)
	a.openSymSearch("zalando")
	tt.Frame()
	for deadline := time.After(3 * time.Second); a.usFound["zalando"] == nil; {
		select {
		case f := <-queue:
			f()
			tt.Frame()
		case <-deadline:
			t.Fatalf("Yahoo not asked: %d searches", searches.Load())
		}
	}
	tt.Frame()
	tt.Frame()
	if !symbolRowShown(t, a, tt, "XETR:ZAL") {
		t.Fatal("Zalando is not in the results")
	}
	click(t, tt, "ZAL Zalando SE")
	if a.symbol != "XETR:ZAL" {
		t.Fatalf("after picking Zalando: showing %s", a.symbol)
	}
	if in, _ := market.InstrumentOf(a.symbol); in.Ticker != "ZAL.DE" {
		t.Fatalf("Zalando's ticker %q", in.Ticker)
	}
}
