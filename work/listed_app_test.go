package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The markets beyond the coins come from where they are timely: A shares and
// Hong Kong's from Eastmoney, Korea's and the VIX from Yahoo; each goes in
// its own section and reads as its code and Chinese name, with its exchange
// and how late it is.
func TestListedMarkets(t *testing.T) {
	a := testApp()
	for sym, want := range map[string]string{
		"SSE:600795": "market.Eastmoney", "HKEX:HSI": "market.Eastmoney", "SZSE:399006": "market.Eastmoney",
		"KRX:000660": "market.Yahoo", "TSE:7203": "market.Yahoo", "TVC:NI225": "market.Yahoo", "CBOE:VIX": "market.Yahoo", "NSE:RELIANCE": "market.Yahoo", "CME:NQ": "market.Yahoo",
		"TVC:SPX": "market.Yahoo", "TVC:DXY": "market.Yahoo", "BMFBOVESPA:IBOV": "market.Yahoo", "BMFBOVESPA:PETR4": "market.Yahoo", "BTCUSDT": "market.Binance", "BTCUSDT.P": "market.Perp",
	} {
		if got := fmt.Sprintf("%T", a.feedOf(sym)); got != want {
			t.Errorf("%s from %s, want %s", sym, got, want)
		}
	}
	if g := byFeed([]string{"SSE:600795", "BTCUSDT", "KRX:000660", "HKEX:HSI", "US:AAPL"}); len(g) != 3 ||
		!slices.Equal(g[0], []string{"BTCUSDT"}) || !slices.Equal(g[1], []string{"KRX:000660", "US:AAPL"}) || !slices.Equal(g[2], []string{"SSE:600795", "HKEX:HSI"}) {
		t.Fatalf("by feed: %v", g)
	}
	for _, c := range []struct{ sym, section, venue, unit, after string }{
		{"SSE:600795", "cn", "上交所", "股", ""},
		{"SSE:000001", "cn", "上交所", "", " 上证指数"},
		{"SZSE:000001", "cn", "深交所", "股", ""},
		{"HKEX:00700", "hk", "港交所", "股", ""},
		{"HKEX:HSI", "hk", "港交所", "", " 恒生指数"},
		{"KRX:000660", "kr", "韩国交易所 · 晚 20 分钟", "股", ""},
		{"TSE:7203", "jp", "东京证券交易所 · 晚 20 分钟", "股", ""},
		{"TVC:NI225", "jp", "日经 · 晚 30 分钟", "", " 日经225"},
		{"NSE:RELIANCE", "in", "印度国家证券交易所", "股", ""},
		{"NSE:NIFTY", "in", "印度国家证券交易所", "", " 印度 Nifty 50"},
		{"BSE:SENSEX", "in", "孟买证券交易所 · 晚 15 分钟", "", " 印度 Sensex"},
		{"CBOE:VIX", "us", "Cboe · 晚 15 分钟", "", " 恐慌指数"},
		{"TVC:SPX", "us", "标普道琼斯指数", "", " 标普500"},
		{"TVC:IXIC", "us", "纳斯达克", "", " 纳斯达克综合指数"},
		{"TVC:DJI", "us", "标普道琼斯指数", "", " 道琼斯工业平均指数"},
		{"TVC:DXY", "fx", "ICE · 晚 30 分钟", "", " 美元指数"},
		{"TVC:UKX", "uk", "富时罗素 · 晚 15 分钟", "", " 英国富时100"},
		{"BMFBOVESPA:IBOV", "br", "B3 · 晚 15 分钟", "", " 巴西 Ibovespa 指数"},
		{"BMFBOVESPA:PETR4", "br", "B3 · 晚 15 分钟", "股", ""},
		{"CME:NQ", "futures", "CME · 晚 10 分钟", "手", " 纳指 E-mini"},
		{"US:AAPL", "us", "美股", "股", " 苹果"},
	} {
		if s, v, u, af := sectionOf(c.sym), a.venue(c.sym), a.volumeUnit(c.sym), a.after(c.sym); s != c.section || v != c.venue || u != c.unit || af != c.after {
			t.Errorf("%s: section %q, venue %q, unit %q, after %q", c.sym, s, v, u, af)
		}
	}
	a.infos["SSE:600795"] = market.Symbol{Name: "SSE:600795", Base: "600795", Tick: 0.01, Desc: "国电电力"}
	if base, quote := a.names("SSE:600795"); base != "600795" || quote != "" || a.after("SSE:600795") != " 国电电力" {
		t.Fatalf("600795 reads %q %q %q", base, quote, a.after("SSE:600795"))
	}
	if lateWhat("CBOE:VIX") != "Cboe 指数" || lateWhat("KRX:000660") != "韩国交易所股票" || lateWhat("CME:NQ") != "CME 期货" {
		t.Fatal("what comes late")
	}
}

// On the chart: an A share, live, its exchange in the legend, its day lines
// at 9:30 in Shanghai; the watchlist's sections; the VIX, from Yahoo, said to
// be 15 minutes late.
func TestListedOnTheChart(t *testing.T) {
	var spawned int
	a := yahooApp("SSE:600795", "1h", 3_600_000)
	a.spawn = func(func()) { spawned++ }
	a.infos["SSE:600795"] = market.Symbol{Name: "SSE:600795", Base: "600795", Tick: 0.01, Desc: "国电电力"}
	a.set.Watch = []string{"SSE:600795", "HKEX:HSI", "KRX:000660", "CBOE:VIX"}
	for i, s := range a.set.Watch {
		a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101 + float64(i)}
	}
	tt := newTester(a, true)
	for _, want := range []string{" 国电电力", "  ·  1小时  ·  上交所", "实时", "A股", "港股", "韩股", "美股", " 恒生指数", " 恐慌指数"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q", want)
		}
	}
	if tt.HasText("加密货币") || a.icons.listing || a.icons.urls != nil || spawned != 0 {
		t.Fatalf("coins: a section %v, their icons looked for %v, %d started", tt.HasText("加密货币"), a.icons.listing, spawned)
	}
	// Its name reads as a stock's does, after the code, small and muted, not
	// as a pair's quote asset.
	if title, _ := a.legendSpans(paletteFor(true), len(a.bars)-1); title[1].Text != " 国电电力" || s.Resolve(title[1].Style).FontSize() != 12 || s.Resolve(title[1].Style).FontWeight() != 0 {
		t.Fatalf("legend: %+v", title[:2])
	}
	sh, _ := time.LoadLocation("Asia/Shanghai")
	t0 := time.Date(2026, 10, 29, 14, 0, 0, 0, sh).UnixMilli()
	if got := a.dayOf()(t0); got != time.Date(2026, 10, 29, 9, 30, 0, 0, sh).UnixMilli() {
		t.Fatalf("Shanghai's day begins at %s", time.UnixMilli(got).In(sh))
	}
	if a.countsDown(86_400_000) || !a.countsDown(3_600_000) {
		t.Fatal("an A share's day counts down")
	}
	b := yahooApp("CBOE:VIX", "1h", 3_600_000)
	tt = newTester(b, true)
	for _, want := range []string{" 恐慌指数", "  ·  1小时  ·  Cboe · 晚 15 分钟", "延迟 15 分钟"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q", want)
		}
	}
	if tt.HasText("实时") {
		t.Fatal("the VIX live")
	}
}

// The search finds the indices without asking anyone, by code, Chinese name
// and pinyin, under their markets' headings; the stocks Eastmoney finds by a
// code in digits after them.
func TestSearchFindsListed(t *testing.T) {
	pairs := []market.Ticker{{Symbol: "BTCUSDT", QuoteVolume: 9e9}, {Symbol: "VIXUSDT", QuoteVolume: 1e5}}
	stocks := market.WithPopular(nil)
	ids := func(q string, found []market.Instrument) (s []string) {
		for _, h := range searchAll(q, pairs, localMarkets, stocks, found, 10) {
			s = append(s, h.Symbol)
		}
		return s
	}
	found := market.Found([]market.Suggestion{{Code: "000001", Name: "平安银行", Market: 0}, {Code: "600795", Name: "国电电力", Market: 1}})
	for _, c := range []struct {
		q     string
		found []market.Instrument
		want  []string
	}{
		{"vix", nil, []string{"VIXUSDT", "CBOE:VIX"}}, // the coin first, as BTC
		{"恐慌", nil, []string{"CBOE:VIX", "US:UVXY"}},
		{"hsi", nil, []string{"HKEX:HSI"}},
		{"恒生", nil, []string{"HKEX:HSI", "HKEX:HSTECH"}},
		{"上证指数", nil, []string{"SSE:000001"}},
		{"szzs", nil, []string{"SSE:000001"}},
		{"000001", found[:1], []string{"SSE:000001", "SZSE:000001"}},
		{"600795", found[1:], []string{"SSE:600795"}},
		{"nz", nil, []string{"CME:NQ", "CME:MNQ", "FX:NZDUSD", "US:QQQ", "US:TQQQ", "US:SQQQ"}}, // as before, and NZD/USD by its code
		{"eurusd", nil, []string{"FX:EURUSD"}},
		{"eur/usd", nil, []string{"FX:EURUSD"}},
		{"欧元/美元", nil, []string{"FX:EURUSD"}},
		{"欧元", nil, []string{"FX:EURUSD", "FX:EURJPY", "FX:EURGBP", "FX:EURCHF", "FX:EURAUD", "FX:EURRON"}},
		{"oymy", nil, []string{"FX:EURUSD"}},
		{"rmb", nil, []string{"FX:USDCNH", "FX:USDCNY"}},
		{"usdron", nil, []string{"FX:USDRON"}},
		{"usd/ron", nil, []string{"FX:USDRON"}},
		{"eurron", nil, []string{"FX:EURRON"}},
		{"spx", nil, []string{"TVC:SPX", "BVB:SPX", "LSE:CSPX"}},               // the index, Bucharest's SPX, and the UCITS fund holding it in its code
		{"s&p", nil, []string{"TVC:SPX", "XETR:SXR8", "LSE:CSPX", "LSE:VUAA"}}, // the index, then the S&P 500 UCITS ETFs
		{"sp500", nil, []string{"TVC:SPX"}},
		{"nasdaq", nil, []string{"TVC:IXIC"}},
		{"dow", nil, []string{"TVC:DJI"}},
		{"ibovespa", nil, []string{"BMFBOVESPA:IBOV"}},
		{"dji", nil, []string{"TVC:DJI"}},
		{"ixic", nil, []string{"TVC:IXIC"}},
		{"dxy", nil, []string{"TVC:DXY"}},
		{"美元指数", nil, []string{"TVC:DXY"}},
		{"ukx", nil, []string{"TVC:UKX"}},
		{"ftse", nil, []string{"TVC:UKX", "XETR:VWCE", "LSE:VWRL", "MIL:VWCE"}}, // the index, then the FTSE All-World UCITS ETFs
		{"ibov", nil, []string{"BMFBOVESPA:IBOV"}},
	} {
		if got := ids(c.q, c.found); !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.q, got, c.want)
		}
	}
	var heads []string
	for _, g := range groupHits(searchAll("恒生", pairs, localMarkets, stocks, nil, 10), nil) {
		heads = append(heads, g.sec.label)
	}
	if !slices.Equal(heads, []string{"港股"}) {
		t.Fatalf("恒生 under %v", heads)
	}
	heads = nil
	for _, g := range groupHits(searchAll("eurusd", append(pairs, market.Ticker{Symbol: "EURUSDT"}), localMarkets, stocks, nil, 10), nil) {
		heads = append(heads, g.sec.label)
	}
	if !slices.Equal(heads, []string{"外汇", "加密货币"}) {
		t.Fatalf("eurusd under %v", heads)
	}
}

// A currency pair picked from the search is a 外汇 market, on the chart as
// EUR/USD, from Yahoo, live, its prices to a tenth of a pip
// (a yen pair's to three decimals), its days from midnight in London, and no
// volume read out: Yahoo's is all 0.
func TestForexOnTheChart(t *testing.T) {
	a := testApp()
	a.set.Watch = []string{"BTCUSDT"}
	a.quotes["FX:EURUSD"] = market.Ticker{Symbol: "FX:EURUSD", Open: 1.0975, Last: 1.0938525199890137}
	tt := newTester(a, true)
	a.openSymSearch("eur")
	tt.Frame()
	tt.Frame()
	if !symbolRowShown(t, a, tt, "FX:EURUSD") {
		t.Fatal("EUR/USD is not in the results")
	}
	click(t, tt, "EUR/USD 欧元/美元")
	if a.symbol != "FX:EURUSD" || sectionOf(a.symbol) != "fx" {
		t.Fatalf("after picking EUR/USD: showing %s", a.symbol)
	}
	if _, ok := a.feedOf(a.symbol).(market.Yahoo); !ok {
		t.Fatal("EUR/USD not from Yahoo")
	}
	bars := fakeBars(600, 3_600_000)
	for i := range bars {
		b := &bars[i]
		b.O, b.H, b.L, b.C, b.V = b.O/72000, b.H/72000, b.L/72000, b.C/72000, 0
	}
	a.loading, a.bars, a.atStart, a.stream = false, bars, true, live
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"外汇", " 欧元/美元", "  ·  1小时  ·  外汇", "实时"} {
		if !tt.HasText(want) {
			t.Fatalf("no %q", want)
		}
	}
	if _, spans := a.legendSpans(paletteFor(true), len(a.bars)-1); slices.ContainsFunc(spans, func(s ui.Span) bool { return strings.Contains(s.Text, "量") }) {
		t.Fatalf("the legend reads out a volume: %+v", spans)
	}
	if a.priceText("FX:EURUSD", 1.0938525199890137) != "1.09385" || a.priceText("FX:USDJPY", 159.51499938964844) != "159.515" {
		t.Fatalf("prices %s, %s", a.priceText("FX:EURUSD", 1.0938525199890137), a.priceText("FX:USDJPY", 159.51499938964844))
	}
	if a.priceText("FX:USDRON", 5.0) != "5.0000" || a.priceText("FX:JPYRON", 0.0304899998) != "0.0305" {
		t.Fatalf("leu prices %s, %s", a.priceText("FX:USDRON", 5.0), a.priceText("FX:JPYRON", 0.0304899998))
	}
	london, _ := time.LoadLocation("Europe/London")
	for _, d := range []time.Time{time.Date(2026, 11, 27, 21, 0, 0, 0, london), time.Date(2026, 7, 3, 0, 30, 0, 0, london)} {
		midnight := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, london).UnixMilli()
		if got := a.dayOf()(d.UnixMilli()); got != midnight {
			t.Fatalf("the day holding %s begins at %s", d, time.UnixMilli(got).In(london))
		}
		// Its minutes: the whole day from midnight, nothing of the day before.
		if from, open, to, minutes := dayWindow(a.symbol, midnight); from != midnight || open != midnight || to != midnight+86_400_000 || minutes != 1440 {
			t.Fatalf("the minutes of %s: from %d, open %d, to %d, %d a day", d, from, open, to, minutes)
		}
	}
}

// A code in digits asks Eastmoney, as a Chinese name does; the A share it
// finds shows with its name, Yahoo not asked.
func TestSearchAsksEastmoneyForCodes(t *testing.T) {
	prevZh := searchZhDelay
	searchZhDelay = 15 * time.Millisecond
	t.Cleanup(func() { searchZhDelay = prevZh })
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/suggest/get":
			fmt.Fprint(w, `{"QuotationCodeTable":{"Data":[{"Code":"600795","Name":"国电电力","PinYin":"GDDL","MktNum":"1","SecurityTypeName":"沪A"}],"Status":0}}`)
		case "/api/qt/ulist.np/get":
			fmt.Fprint(w, `{"rc":0,"data":{"diff":[{"f2":5.38,"f12":"600795","f13":1,"f18":5.26}]}}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	queue := make(chan func(), 100)
	a := testApp()
	a.east = market.Eastmoney{HTTP: srv.Client(), Base: srv.URL, His: srv.URL, Push: srv.URL}
	a.yahoo = market.Yahoo{HTTP: srv.Client(), Base: srv.URL}
	a.us.failed = time.Now()
	a.spawn = func(f func()) { go f() }
	a.post = func(f func()) { queue <- f }
	tt := newTester(a, true)
	a.openSymSearch("600795")
	tt.Frame()
	deadline := time.After(3 * time.Second)
	for len(a.zhFound["600795"]) == 0 {
		select {
		case f := <-queue:
			f()
			tt.Frame()
		case <-deadline:
			t.Fatalf("nothing found; asked %v", asked)
		}
	}
	tt.Frame()
	tt.Frame()
	if !symbolRowShown(t, a, tt, "SSE:600795") || !tt.HasText("国电电力") {
		t.Fatal("国电电力 not found by its code")
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.ContainsFunc(asked, func(p string) bool { return strings.Contains(p, "search") }) {
		t.Fatalf("asked Yahoo for an A share: %v", asked)
	}
}

func TestAdjustButtons(t *testing.T) {
	a := testApp()
	a.open("SSE:600795", "1d")
	a.loading, a.bars = false, fakeBars(300, 86_400_000)
	tt := newTester(a, true)
	defer tt.Close()
	toolbarCombo(t, tt, "复权方式", "前复权", false)
	if e := a.barFeed("SSE:600795").(market.Eastmoney); e.Adjustment != market.AdjustmentForward || strings.HasSuffix(a.share.key, " raw") {
		t.Fatalf("raw before 不复权 was picked: %v, feed %q", e.Adjustment, a.share.key)
	}
	gen := a.gen
	selectComboOption(t, tt, "复权方式", "不复权")
	if e := a.barFeed("SSE:600795").(market.Eastmoney); a.set.Adjustment != market.AdjustmentNone || a.gen == gen || e.Adjustment != market.AdjustmentNone || a.share.key != "SSE:600795 1d raw" {
		t.Fatalf("不复权: set %s, reloaded %v, raw %v, feed %q", a.set.Adjustment, a.gen != gen, e.Adjustment, a.share.key)
	}
	selectComboOption(t, tt, "复权方式", "前复权")
	if a.set.Adjustment != market.AdjustmentForward || a.barFeed("SSE:600795").(market.Eastmoney).Adjustment != market.AdjustmentForward || a.share.key != "SSE:600795 1d" {
		t.Fatalf("前复权 did not restore daily prices: preference=%q feed=%q", a.set.Adjustment, a.share.key)
	}
	a.open("SSE:600795", "1h")
	tt.Frame()
	tt.Frame()
	info := toolbarCombo(t, tt, "复权方式", "不复权", true)
	gen = a.gen
	tt.ClickAt(info.Bounds.Center())
	tt.Frame()
	tt.Frame()
	if a.set.Adjustment != market.AdjustmentForward || a.gen != gen || a.share.key != "SSE:600795 1h raw" {
		t.Fatal("disabled hourly combo changed preference or reloaded adjusted prices")
	}
	a.open("SSE:000001", "1d")
	tt.Frame()
	tt.Frame()
	toolbarCombo(t, tt, "复权方式", "不复权", true)
	if a.set.Adjustment != market.AdjustmentForward || a.share.key != "SSE:000001 1d raw" {
		t.Fatal("index did not keep raw prices and preserve the adjustment preference")
	}
	selectSourceInSettings(t, tt, market.AShareTencent)
	if a.set.AShareSource != market.AShareTencent || a.share.key != "SSE:000001 1d raw tencent" {
		t.Fatalf("index source did not change immediately: %q", a.share.key)
	}
	a.open("SSE:600795", "1d")
	tt.Frame()
	tt.Frame()
	toolbarCombo(t, tt, "复权方式", "前复权", false)
	if a.priceAdjustment(a.symbol, a.interval) != market.AdjustmentForward {
		t.Fatal("returning from the index lost forward adjustment")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, lang.T("前复权")); ok {
		t.Fatal("legacy adjustment button remains beside the combo")
	}
}

// A B3 ticker typed in the search (petr4, BOVA11, a BDR's AAPL34) is offered
// as Brazil's share, its bars Yahoo's PETR4.SA; what is no B3 ticker is not
// (#119).
func TestSearchOffersB3Tickers(t *testing.T) {
	a := testApp()
	b3 := func(hits []market.Ticker) (out []string) {
		for _, h := range hits {
			if strings.HasPrefix(h.Symbol, "BMFBOVESPA:") {
				out = append(out, h.Symbol)
			}
		}
		return out
	}
	for q, want := range map[string]string{"petr4": "BMFBOVESPA:PETR4", "BOVA11": "BMFBOVESPA:BOVA11", "b3sa3": "BMFBOVESPA:B3SA3", "aapl34": "BMFBOVESPA:AAPL34"} {
		if got := b3(a.findings(q, 5)); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	for _, q := range []string{"petr", "petr9", "btcusdt", "600795", "4petr"} {
		if got := b3(a.findings(q, 5)); len(got) > 0 {
			t.Errorf("%s offers %v", q, got)
		}
	}
	if in, ok := market.InstrumentOf("BMFBOVESPA:PETR4"); !ok || in.Ticker != "PETR4.SA" {
		t.Fatalf("PETR4: %+v", in)
	}
}

// Pakistan's and Russia's markets (#159, #158): from the PSX's Data Portal
// and the Moscow Exchange's ISS, in their own sections, their exchange,
// currency and delay in the legend; the search finds the shares of their
// lists by code and name, and the indices, and the exchange filter keeps
// one exchange's.
func TestPakistanAndRussia(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.icons.dir = dir
	a.us.failed, a.nse.failed = time.Now(), time.Now()
	a.psx.fetch = func(context.Context) ([]byte, error) {
		return []byte(`[{"symbol":"HBL","name":"Habib Bank Limited","sectorName":"COMMERCIAL BANKS","isETF":false,"isDebt":false},` +
			`{"symbol":"BAFLTFC6","name":"Bank Al-Falah(TFC6","sectorName":"BILLS AND BONDS","isETF":false,"isDebt":true}]`), nil
	}
	a.moex.fetch = func(context.Context) ([]byte, error) {
		return []byte(`{"securities":{"columns":["SECID","LATNAME","MINSTEP","STATUS"],"data":[["SBER","Sberbank",0.01,"A"],["YDEX","YANDEX",0.5,"A"]]}}`), nil
	}
	a.loadStocks()
	// An NSE share named HBL first, listed before the PSX's: HBL's own code
	// comes first all the same.
	hblEngine, _ := market.InstrumentOf("NSE:HBLENGINE")
	hblEngine.Name = "HBL Engineering Limited"
	a.nse.list = []market.Instrument{hblEngine}
	for _, f := range []string{"psx-symbols.json", "moex-symbols.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s not kept: %v", f, err)
		}
	}
	for sym, want := range map[string]string{"PSX:HBL": "market.PSX", "PSX:KSE100": "market.PSX", "MOEX:SBER": "market.MOEX", "MOEX:IMOEX": "market.MOEX"} {
		if got := fmt.Sprintf("%T", a.feedOf(sym)); got != want {
			t.Errorf("%s from %s, want %s", sym, got, want)
		}
	}
	for _, c := range []struct{ sym, section, venue, unit, after string }{
		{"PSX:HBL", "pk", "巴基斯坦证券交易所 · PKR · 晚 5 分钟", "股", " Habib Bank Limited"},
		{"PSX:KSE100", "pk", "巴基斯坦证券交易所 · PKR · 晚 5 分钟", "", " 巴基斯坦 KSE-100 指数"},
		{"MOEX:SBER", "ru", "莫斯科交易所 · RUB · 晚 15 分钟", "股", " Sberbank"},
		{"MOEX:IMOEX", "ru", "莫斯科交易所 · RUB", "", " 俄罗斯 MOEX 指数"},
	} {
		if s, v, u, af := sectionOf(c.sym), a.venue(c.sym), a.volumeUnit(c.sym), a.after(c.sym); s != c.section || v != c.venue || u != c.unit || af != c.after {
			t.Errorf("%s: section %q, venue %q, unit %q, after %q", c.sym, s, v, u, af)
		}
	}
	for q, want := range map[string]string{"hbl": "PSX:HBL", "habib": "PSX:HBL", "kse100": "PSX:KSE100", "sber": "MOEX:SBER", "yandex": "MOEX:YDEX", "imoex": "MOEX:IMOEX"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v", q, hits)
		}
	}
	for _, c := range []struct{ q, kind, exchange, want string }{{"kse", "pk", "PSX", "PSX:KSE100"}, {"index", "ru", "MOEX", "MOEX:IMOEX"}} {
		groups := a.searchGroups(searchFilter{c.q, c.kind, c.exchange})
		if len(groups) != 1 || !slices.ContainsFunc(groups[0].hits, func(h market.Ticker) bool { return h.Symbol == c.want }) ||
			slices.ContainsFunc(groups[0].hits, func(h market.Ticker) bool { return symbolExchange(h.Symbol) != c.exchange }) {
			t.Errorf("%s under %s: %+v", c.q, c.exchange, groups)
		}
	}
}

// On the chart, in Chinese and in English: a Russian share 15 minutes late,
// and the watchlist's Pakistan and Russia sections.
func TestPakistanAndRussiaOnTheChart(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	for _, c := range []struct {
		lang string
		want []string
	}{
		{"", []string{"  ·  1小时  ·  莫斯科交易所 · RUB · 晚 15 分钟", "延迟 15 分钟", "巴基斯坦股", "俄股", " 巴基斯坦 KSE-100 指数", " 俄罗斯 MOEX 指数"}},
		{"en", []string{"  ·  1h  ·  MOEX · RUB · 15 min late", "Delayed 15m", "Pakistan", "Russia", " KSE-100 Index", " MOEX Russia Index"}},
	} {
		lang.Set(c.lang)
		a := yahooApp("MOEX:SBER", "1h", 3_600_000)
		a.set.Watch = []string{"PSX:HBL", "PSX:KSE100", "MOEX:SBER", "MOEX:IMOEX"}
		for i, s := range a.set.Watch {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101 + float64(i)}
		}
		tt := newTester(a, true)
		for _, want := range c.want {
			if !tt.HasText(want) {
				t.Errorf("%q: no %q", c.lang, want)
			}
		}
		if c.lang == "en" {
			for _, s := range tt.Texts() {
				if han(s) {
					t.Errorf("Chinese in English: %q", s)
				}
			}
		}
	}
}

// The Saudi Exchange (#172): from CNBC, in its own section, its exchange,
// riyals and delay in the legend; the search finds the stocks of its list
// by code and name, and TASI, and the exchange filter keeps the exchange's.
func TestSaudiArabia(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.icons.dir = dir
	a.us.failed, a.nse.failed, a.psx.failed, a.moex.failed = time.Now(), time.Now(), time.Now(), time.Now()
	a.saudi.fetch = func(context.Context) ([]byte, error) { return os.ReadFile("market/testdata/tadawul_list.json") }
	a.loadStocks()
	if _, err := os.Stat(filepath.Join(dir, "tadawul-symbols.json")); err != nil {
		t.Fatalf("list not kept: %v", err)
	}
	for _, sym := range []string{"TADAWUL:2222", "TADAWUL:TASI"} {
		if got := fmt.Sprintf("%T", a.feedOf(sym)); got != "market.Tadawul" {
			t.Errorf("%s from %s", sym, got)
		}
	}
	for _, c := range []struct{ sym, venue, unit, after string }{
		{"TADAWUL:2222", "沙特交易所 · SAR · 晚 15 分钟", "股", " Saudi Arabian Oil Company"},
		{"TADAWUL:TASI", "沙特交易所 · SAR · 晚 15 分钟", "", " 沙特 TASI 指数"},
	} {
		if s, v, u, af := sectionOf(c.sym), a.venue(c.sym), a.volumeUnit(c.sym), a.after(c.sym); s != "sa" || v != c.venue || u != c.unit || af != c.after {
			t.Errorf("%s: section %q, venue %q, unit %q, after %q", c.sym, s, v, u, af)
		}
	}
	for q, want := range map[string]string{"2222": "TADAWUL:2222", "saudi arabian oil": "TADAWUL:2222", "al rajhi": "TADAWUL:1120", "9618": "TADAWUL:9618", "tasi": "TADAWUL:TASI"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v", q, hits)
		}
	}
	// 分时 lays the day out from 10:00 to the trade at last's end at 15:20.
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.FixedZone("AST", 3*3600)).UnixMilli()
	if _, open, _, minutes := dayWindow("TADAWUL:2222", at); open != at-2*3_600_000 || minutes != 320 || intradaySlots("TADAWUL:TASI", at) != 320 {
		t.Errorf("分时 opens %s, %d minutes", time.UnixMilli(open).UTC(), minutes)
	}
	groups := a.searchGroups(searchFilter{"r", "sa", "TADAWUL"})
	if len(groups) != 1 || !slices.ContainsFunc(groups[0].hits, func(h market.Ticker) bool { return h.Symbol == "TADAWUL:4330" }) ||
		slices.ContainsFunc(groups[0].hits, func(h market.Ticker) bool { return symbolExchange(h.Symbol) != "TADAWUL" }) {
		t.Errorf("r under TADAWUL: %+v", groups)
	}
}

// On the chart, in Chinese and in English: a Saudi share 15 minutes late,
// and the watchlist's Saudi section with TASI.
func TestSaudiArabiaOnTheChart(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	for _, c := range []struct {
		lang string
		want []string
	}{
		{"", []string{"  ·  1小时  ·  沙特交易所 · SAR · 晚 15 分钟", "延迟 15 分钟", "沙特股", " 沙特 TASI 指数"}},
		{"en", []string{"  ·  1h  ·  Tadawul · SAR · 15 min late", "Delayed 15m", "Saudi Arabia", " Tadawul All Share Index"}},
	} {
		lang.Set(c.lang)
		a := yahooApp("TADAWUL:2222", "1h", 3_600_000)
		a.set.Watch = []string{"TADAWUL:2222", "TADAWUL:TASI"}
		for i, s := range a.set.Watch {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101 + float64(i)}
		}
		tt := newTester(a, true)
		for _, want := range c.want {
			if !tt.HasText(want) {
				t.Errorf("%q: no %q", c.lang, want)
			}
		}
		if c.lang == "en" {
			for _, s := range tt.Texts() {
				if han(s) {
					t.Errorf("Chinese in English: %q", s)
				}
			}
		}
	}
}

// Dhaka's exchange (#216) has days alone: in its own section and exchange
// filter, no minutes offered, a chart of hours turned to days, and said to be
// daily, not live, in Chinese and in English.
func TestBangladesh(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	for _, c := range []struct {
		lang string
		want []string
	}{
		{"", []string{"达卡证券交易所 · BDT", "日线行情", "孟加拉股", " 孟加拉 DSEX 指数"}},
		{"en", []string{"Dhaka Stock Exchange · BDT", "Daily data", "Bangladesh", " DSEX Index"}},
	} {
		lang.Set(c.lang)
		a := yahooApp("DSEBD:GP", "1d", 86_400_000)
		a.set.Watch = []string{"DSEBD:GP", "DSEBD:DSEX"}
		for _, s := range a.set.Watch {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101}
		}
		tt := newTester(a, true)
		for _, want := range c.want {
			if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, want) }) {
				t.Errorf("%q: no %q in %q", c.lang, want, tt.Texts())
			}
		}
		if c.lang == "en" {
			for _, s := range tt.Texts() {
				if han(s) {
					t.Errorf("Chinese in English: %q", s)
				}
			}
		}
		for _, iv := range a.chartIntervals() {
			if m, ok := market.ParseInterval(iv.key); !ok || m.Intraday() {
				t.Errorf("%s offered", iv.key)
			}
		}
		if _, ok := a.intradayDayAt(200, 200); ok {
			t.Error("a day's minutes offered")
		}
		shot(t, tt, "dse-"+c.lang)
	}
	lang.Set("")
	a := testApp()
	if got := fmt.Sprintf("%T", a.feedOf("DSEBD:GP")); got != "market.DSE" {
		t.Errorf("from %s", got)
	}
	for _, iv := range []string{"1h", "5s", intradayKey} {
		if a.open("DSEBD:GP", iv); a.interval != "1d" {
			t.Errorf("opened in %s: shows %s", iv, a.interval)
		}
	}
	if a.open("DSEBD:GP", "1w"); a.interval != "1w" {
		t.Errorf("weeks show %s", a.interval)
	}
	for q, want := range map[string]string{"dsex": "DSEBD:DSEX", "beximco": "DSEBD:BEXIMCO", "bangladesh": "DSEBD:DSEX", "孟加拉": "DSEBD:DSEX"} {
		if hits := a.findings(q, 8); !slices.ContainsFunc(hits, func(h market.Ticker) bool { return h.Symbol == want }) {
			t.Errorf("%s: %v", q, hits)
		}
	}
}

// Taiwan's shares and the TAIEX have a section, their exchange's name and
// lists of their own, found by code and by name as Taiwan or the mainland
// writes it, before other markets' same codes.
func TestTaiwan(t *testing.T) {
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.icons.dir = t.TempDir()
	a.taiwan.fetch = func(context.Context) ([]byte, error) { return os.ReadFile("market/testdata/taiwan_list.json") }
	a.loadStocks()
	for _, sym := range []string{"TWSE:2330", "TPEX:6488", "TWSE:TAIEX"} {
		if _, ok := a.barFeedOf(sym).(market.Taiwan); !ok || sectionOf(sym) != "tw" {
			t.Errorf("%s from %T, in %s", sym, a.barFeedOf(sym), sectionOf(sym))
		}
	}
	a.saudi.list = []market.Instrument{{ID: "TADAWUL:2330", Code: "2330", Name: "Advanced"}}
	for q, want := range map[string]string{"2330": "TWSE:2330", "台積電": "TWSE:2330", "环球晶": "TPEX:6488", "00631l": "TWSE:00631L",
		"taiex": "TWSE:TAIEX", "台湾加权": "TWSE:TAIEX", "加權": "TWSE:TAIEX", "蘋果": "US:AAPL"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v, want %s first", q, hits, want)
		}
	}
	if hits := a.findings("台积电", 5); len(hits) < 2 || hits[1].Symbol != "TWSE:2330" { // after its New York listing, long found so
		t.Errorf("台积电: %v", hits)
	}
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	if _, open, _, minutes := dayWindow("TWSE:2330", at); open != at-3_600_000 || minutes != 270 {
		t.Errorf("its day opens %s, for %d minutes", time.UnixMilli(open).UTC(), minutes)
	}
}

// With the exchanges' lists away, the ones OpenBar has of its own are there.
func TestTaiwanListAway(t *testing.T) {
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.loadStocks()
	if hits := a.findings("鴻海", 5); len(hits) == 0 || hits[0].Symbol != "TWSE:2317" || a.taiwan.failed.IsZero() {
		t.Fatalf("鴻海: %v, the list failed at %v", hits, a.taiwan.failed)
	}
	a.taiwan.fetch = func(context.Context) ([]byte, error) { return os.ReadFile("market/testdata/taiwan_list.json") }
	a.taiwan.failed = time.Now().Add(-time.Hour)
	a.loadStocks()
	if len(a.taiwan.list) != 10 || !a.taiwan.failed.IsZero() {
		t.Errorf("then come: %d of them", len(a.taiwan.list))
	}
}

func TestTaiwanOnTheChart(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	for l, want := range map[string][]string{
		"":        {"台湾证券交易所 · TWD", "实时", "台股", " 台湾加权指数"},
		"zh-Hant": {"台灣證券交易所 · TWD", "即時", "台股", " 台灣加權指數"},
		"en":      {"Taiwan Stock Exchange · TWD", "Live", "Taiwan", " TAIEX"},
	} {
		lang.Set(l)
		a := yahooApp("TWSE:2330", "1h", 3_600_000)
		a.set.Watch = []string{"TWSE:2330", "TWSE:TAIEX"}
		for _, s := range a.set.Watch {
			a.quotes[s] = market.Ticker{Symbol: s, Open: 100, Last: 101}
		}
		tt := newTester(a, true)
		texts := strings.Join(tt.Texts(), "\n")
		for _, w := range want {
			if !strings.Contains(texts, w) {
				t.Errorf("%q: no %q", l, w)
			}
		}
	}
}
