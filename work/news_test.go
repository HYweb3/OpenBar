package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"candle/lang"
)

// newsServer answers Yahoo's search with fixed news by query, and counts
// what it was asked.
func newsServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		mu.Lock()
		asked = append(asked, q)
		mu.Unlock()
		switch q {
		case "BTC-USD":
			w.Write([]byte(`{"news":[{"title":"Bitcoin rallies past resistance","publisher":"CoinDesk","link":"https://example.com/btc","providerPublishTime":1700000000},{"title":"dropped: no link","link":"javascript:alert(1)"}]}`))
		case "ETH-USD":
			w.Write([]byte(`{"news":[{"title":"Ether upgrade lands","publisher":"Decrypt","link":"https://example.com/eth","providerPublishTime":1700000000}]}`))
		case "SOL-USD":
			w.Write([]byte(`{"news":[{"title":"Solana fees fall","publisher":"Blockworks","link":"https://example.com/sol","providerPublishTime":1700000000}]}`))
		case "BNB-USD":
			w.Write([]byte(`{"news":[]}`))
		default:
			http.Error(w, "down", http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), asked...) }
}

func feedApp(t *testing.T) *application {
	a := testApp()
	a.spawn = func(fn func()) { fn() }
	return a
}

// 品种新闻 shows the chart's market's news, follows the chart to another
// market, picked in the dialog or not, and says when there is none or the
// feed fails.
func TestSymbolNewsFollowsTheChart(t *testing.T) {
	srv, asked := newsServer(t)
	a := feedApp(t)
	a.news.HTTP, a.news.URL = srv.Client(), srv.URL+"/search"
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "品种新闻")
	if !a.news.Open || !a.modalOpen() {
		t.Fatal("品种新闻 did not open its dialog")
	}
	if !tt.HasText("Bitcoin rallies past resistance") || !tt.HasText("CoinDesk") || tt.HasText("dropped: no link") {
		t.Fatalf("BTC news: %v", tt.Texts())
	}

	click(t, tt, lang.F("切换到 %s", a.alertName("ETHUSDT")))
	if a.symbol != "ETHUSDT" || !tt.HasText("Ether upgrade lands") || tt.HasText("Bitcoin rallies past resistance") {
		t.Fatalf("after picking ETH: chart %s, %v", a.symbol, tt.Texts())
	}

	a.openSynced("SOLUSDT", a.interval) // as the local API would
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Solana fees fall") {
		t.Fatalf("the news did not follow the chart to SOL: %v", tt.Texts())
	}

	click(t, tt, lang.F("切换到 %s", a.alertName("BNBUSDT")))
	if !tt.HasText(lang.F("暂时没有 %s 的相关新闻", a.alertName("BNBUSDT"))) {
		t.Fatalf("no news for BNB: %v", tt.Texts())
	}
	click(t, tt, lang.F("切换到 %s", a.alertName("XRPUSDT")))
	if !tt.HasText("新闻加载失败") {
		t.Fatalf("a failing feed: %v", tt.Texts())
	}

	n := len(asked())
	click(t, tt, lang.F("切换到 %s", a.alertName("BTCUSDT")))
	if len(asked()) != n || !tt.HasText("Bitcoin rallies past resistance") {
		t.Fatalf("BTC's news, fetched minutes ago, was fetched again: %v", asked())
	}
}

const calendarJSON = `[
{"title":"Non-Farm Employment Change","country":"USD","date":"2026-12-18T08:30:00-05:00","impact":"High","forecast":"180K","previous":"150K"},
{"title":"German ZEW Economic Sentiment","country":"EUR","date":"2026-12-15T05:00:00-05:00","impact":"Medium","forecast":"7.1","previous":"6.8"},
{"title":"Crude Oil Inventories","country":"USD","date":"2026-12-16T10:30:00-05:00","impact":"Low","forecast":"-1.2M","previous":"0.8M"},
{"title":"BOJ Policy Rate","country":"JPY","date":"2026-12-17T22:00:00-05:00","impact":"High","actual":"0.50%","forecast":"0.50%","previous":"0.25%"},
{"title":"no date","country":"USD","date":"tomorrow","impact":"High"}
]`

// 财经日历 shows the week's events by day, the high-impact ones marked, and
// filters them to high impact or to a currency; a failing feed says so.
func TestEconomicCalendarFilters(t *testing.T) {
	down := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			http.Error(w, "down", http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(calendarJSON))
	}))
	defer srv.Close()
	a := feedApp(t)
	a.set.Chart.Zone = "America/New_York" // the days, whatever the machine's zone
	a.cal.HTTP, a.cal.URL = srv.Client(), srv.URL
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "财经日历")
	if !a.cal.Open || !a.modalOpen() {
		t.Fatal("财经日历 did not open its dialog")
	}
	all := []string{"非农就业人数变化", "德国ZEW经济景气指数", "EIA原油库存", "日本央行政策利率"}
	shows := func(want ...string) {
		t.Helper()
		for _, title := range all {
			if tt.HasText(title) != strings.Contains(strings.Join(want, "|"), title) {
				t.Fatalf("want %v shown: %v", want, tt.Texts())
			}
		}
	}
	shows(all...)
	if tt.HasText("no date") || !tt.HasText("实际 0.50% · 预期 0.50% · 前值 0.25%") || !tt.HasText("高") {
		t.Fatalf("events: %v", tt.Texts())
	}
	for _, day := range []string{"周二 2026-12-15", "周三 2026-12-16", "周四 2026-12-17", "周五 2026-12-18"} {
		if !tt.HasText(day) {
			t.Fatalf("no heading %q: %v", day, tt.Texts())
		}
	}

	click(t, tt, "高重要性")
	shows("非农就业人数变化", "日本央行政策利率")
	click(t, tt, "USD")
	shows("非农就业人数变化")
	click(t, tt, "全部")
	shows("非农就业人数变化", "EIA原油库存")
	click(t, tt, "全部货币")
	shows(all...)

	b := feedApp(t)
	down = true
	b.cal.HTTP, b.cal.URL = srv.Client(), srv.URL
	tb := newTester(b, true)
	b.openCalendar()
	tb.Frame()
	tb.Frame()
	if !tb.HasText("财经日历加载失败") {
		t.Fatalf("a failing feed: %v", tb.Texts())
	}
}

// An event's title is in the language shown (#214): put together from its
// parts in Chinese, as the feed has it in English or when a part is unknown.
func TestCalendarTitles(t *testing.T) {
	defer lang.Set("")
	for title, want := range map[string]string{
		"Core PCE Price Index m/m":             "核心PCE物价指数月率",
		"German Prelim CPI m/m":                "德国CPI月率初值",
		"Core CPI Flash Estimate y/y":          "核心CPI年率初值",
		"Final GDP q/q":                        "GDP季率终值",
		"French 10-y Bond Auction":             "法国10年期国债拍卖",
		"5-y Loan Prime Rate":                  "5年期贷款市场报价利率（LPR）",
		"Foreign Direct Investment ytd/y":      "外商直接投资年初至今年率",
		"Italian Bank Holiday":                 "意大利银行假日",
		"BOJ Gov Ueda Speaks":                  "日本央行行长植田和男讲话",
		"FOMC Member Newcomer Speaks":          "美联储委员 Newcomer 讲话",
		"Fed Chair Powell Testifies":           "美联储主席鲍威尔作证词陈述",
		"German Constitutional Court Ruling":   "German Constitutional Court Ruling",
		"Ambassador Somebody Speaks":           "Ambassador Somebody Speaks",
		"Flash Something Nobody Has Heard m/m": "Flash Something Nobody Has Heard m/m",
	} {
		lang.Set("zh-Hans")
		if got := calendarTitle(title); got != want {
			t.Errorf("%s: %s, want %s", title, got, want)
		}
		lang.Set("en")
		if got := calendarTitle(title); got != title {
			t.Errorf("%s in English: %s", title, got)
		}
	}
}
