package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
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
	a.us.fetch = func(context.Context) ([]byte, error) { return usList(1200), nil }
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

// A whole code finds what trades under it on every exchange (#211): SPYI is a
// fund in New York and another on Xetra, IWDA one in Amsterdam and in London.
// The one the computer knows does not hide the others.
func TestSearchFindsACodeOnEveryExchange(t *testing.T) {
	prevUS := searchUSDelay
	searchUSDelay = 10 * time.Millisecond
	t.Cleanup(func() { searchUSDelay = prevUS })
	for q, tc := range map[string]struct {
		quotes string
		want   []string
	}{
		"spyi": {`{"symbol":"SPYI","exchange":"BTS","quoteType":"ETF","longname":"NEOS S&P 500 High Income ETF"},{"symbol":"SPYI.DE","exchange":"GER","quoteType":"ETF","longname":"SPDR MSCI ACWI IMI UCITS ETF"}`,
			[]string{"US:SPYI", "XETR:SPYI"}},
		"iwda": {`{"symbol":"IWDA.AS","exchange":"AMS","quoteType":"ETF","longname":"iShares Core MSCI World UCITS ETF"},{"symbol":"IWDA.L","exchange":"LSE","quoteType":"ETF","longname":"iShares Core MSCI World UCITS ETF"}`,
			[]string{"XAMS:IWDA", "LSE:IWDA"}},
	} {
		t.Run(q, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/search") {
					fmt.Fprintf(w, `{"quotes":[%s]}`, tc.quotes)
				}
			}))
			defer srv.Close()
			queue := make(chan func(), 100)
			a := testApp()
			a.yahoo = market.Yahoo{HTTP: srv.Client(), Base: srv.URL}
			a.spawn = func(f func()) { f() }
			a.us.fetch = func(context.Context) ([]byte, error) {
				return append(usList(1200), "Y|SPYI|NEOS S&P 500 High Income ETF|Z|G|Y|100|N|N||SPYI|N\n"...), nil
			}
			a.loadStocks()
			a.spawn = func(f func()) { go f() }
			a.post = func(f func()) { queue <- f }
			tt := newTester(a, true)
			a.openSymSearch(q)
			tt.Frame()
			for deadline := time.After(3 * time.Second); a.usFound[q] == nil; {
				select {
				case f := <-queue:
					f()
					tt.Frame()
				case <-deadline:
					t.Fatal("Yahoo not asked")
				}
			}
			var got []string
			for _, h := range a.findings(q, 10) {
				got = append(got, h.Symbol)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("found %v, want %v", got, tc.want)
			}
		})
	}
}

// Bucharest's shares and its BET index come from Yahoo as BVB:TLV and BVB:BET
// (TLV.RO, ^BET.RO); the search finds them by code, Yahoo ticker, name and
// index code; they go under 欧股; the legend and status show their exchange,
// RON and 15 minutes, in Chinese and in English, and their days open at
// 10:00 in Bucharest.
func TestBucharestStockExchange(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	for q, want := range map[string]string{
		"tlv": "BVB:TLV", "TLV.RO": "BVB:TLV", "tlv.ro": "BVB:TLV",
		"banca transilvania": "BVB:TLV", "hidroelectrica": "BVB:H2O",
		"teraplast": "BVB:TRP", "transelectrica": "BVB:TEL", "vrancart": "BVB:VNC",
		"BET": "BVB:BET", "BET.RO": "BVB:BET", "^BET.RO": "BVB:BET",
	} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v, want %s first", q, hits, want)
		}
	}
	if sectionOf("BVB:TLV") != "eu" || sectionOf("BVB:BET") != "eu" {
		t.Fatalf("sections: %s %s", sectionOf("BVB:TLV"), sectionOf("BVB:BET"))
	}
	if _, ok := a.feedOf("BVB:TLV").(market.Yahoo); !ok {
		t.Fatal("TLV not from Yahoo")
	}
	if got := a.venue("BVB:TLV"); got != "布加勒斯特证券交易所 · RON · 晚 15 分钟" {
		t.Fatalf("TLV venue %q", got)
	}
	if in, ok := market.InstrumentOf("BVB:BET"); !ok || in.Ticker != "^BET.RO" || !in.Index || in.Name != "布加勒斯特 BET 指数" {
		t.Fatalf("BET: %+v %v", in, ok)
	}
	lang.Set("en")
	if got := a.venue("BVB:TLV"); got != "Bucharest Stock Exchange · RON · 15 min late" {
		t.Fatalf("in English: %q", got)
	}
	for _, c := range []struct {
		lang string
		want []string
	}{
		{"", []string{"  ·  1小时  ·  布加勒斯特证券交易所 · RON · 晚 15 分钟", "延迟 15 分钟", "欧股", " Banca Transilvania"}},
		{"en", []string{"  ·  1h  ·  Bucharest Stock Exchange · RON · 15 min late", "Delayed 15m", "Europe", " Banca Transilvania"}},
	} {
		lang.Set(c.lang)
		a := yahooApp("BVB:TLV", "1h", 3_600_000)
		a.set.Watch = []string{"BVB:TLV", "BVB:BET"}
		for i, s := range a.set.Watch {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 30, Last: 31 + float64(i)}
		}
		tt := newTester(a, true)
		for _, want := range c.want {
			if !tt.HasText(want) {
				t.Errorf("%q: no %q", c.lang, want)
			}
		}
		if tt.HasText("实时") {
			t.Fatalf("%q: a 15-minute-late share said to be live", c.lang)
		}
		if c.lang == "en" {
			for _, s := range tt.Texts() {
				if han(s) {
					t.Errorf("Chinese in English: %q", s)
				}
			}
		}
	}
	lang.Set("")
	a = yahooApp("BVB:TLV", "1h", 3_600_000)
	bucharest, _ := time.LoadLocation("Europe/Bucharest")
	day := time.Date(2026, 7, 14, 15, 0, 0, 0, bucharest)
	if got := a.dayOf()(day.UnixMilli()); got != time.Date(2026, 7, 14, 10, 0, 0, 0, bucharest).UnixMilli() {
		t.Fatalf("Bucharest's day begins at %s", time.UnixMilli(got).In(bucharest))
	}
}

// Dublin, Oslo and Athens (#211): the search finds their shares and indices
// by code, Yahoo ticker and name, its 交易所 filter keeps one exchange's, and a
// share picked shows its exchange, its currency and its 15 minutes.
func TestDublinOsloAthens(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	for q, want := range map[string]string{
		"RYA.IR": "XDUB:RYA", "ryanair": "XDUB:RYA", "瑞安航空": "XDUB:RYA", "iseq": "XDUB:ISEQ",
		"eqnr.ol": "XOSL:EQNR", "equinor": "XOSL:EQNR", "osebx": "XOSL:OSEBX",
		"ETE.AT": "ATHEX:ETE", "希腊国家银行": "ATHEX:ETE", "opap": "ATHEX:ALWN", "GD.AT": "ATHEX:GD",
	} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v, want %s first", q, hits, want)
		}
	}
	for _, c := range []struct{ prefix, sym, zh, en string }{
		{"XDUB", "XDUB:RYA", "泛欧交易所都柏林 · EUR · 晚 15 分钟", "Euronext Dublin · EUR · 15 min late"},
		{"XOSL", "XOSL:EQNR", "泛欧交易所奥斯陆 · NOK · 晚 15 分钟", "Euronext Oslo Børs · NOK · 15 min late"},
		{"ATHEX", "ATHEX:ETE", "雅典证券交易所 · EUR · 晚 15 分钟", "Euronext Athens (ATHEX) · EUR · 15 min late"},
	} {
		groups := a.searchGroups(searchFilter{kind: "eu", exchange: c.prefix})
		if len(groups) != 1 || len(groups[0].hits) < 10 {
			t.Fatalf("filtered to %s: %+v", c.prefix, groups)
		}
		for _, h := range groups[0].hits {
			if !strings.HasPrefix(h.Symbol, c.prefix+":") {
				t.Errorf("filtered to %s: %s", c.prefix, h.Symbol)
			}
		}
		lang.Set("en")
		if got := a.venue(c.sym); got != c.en {
			t.Errorf("%s in English: %q", c.sym, got)
		}
		lang.Set("")
		tt := newTester(yahooApp(c.sym, "1h", 3_600_000), true)
		if !tt.HasText("  ·  1小时  ·  "+c.zh) || !tt.HasText("延迟 15 分钟") {
			t.Errorf("%s shows no %q", c.sym, c.zh)
		}
	}
}
