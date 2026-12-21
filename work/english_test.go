package main

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// An English reader sees no Chinese: not on the chart, its menu, the
// watchlist or the search, nor in any dialog or any tab of one.
func TestEnglishShowsNoChinese(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.view.spacing = 10
	ds := sampleDrawings(a)
	ds = append(ds, position(builtinDrawing("long"), ds[0].Pts[1], a.mapper()))
	for i := range ds {
		ds[i].ID, ds[i].Text = int64(i+1), "" // what the user writes is theirs
	}
	a.set.Drawings = map[string][]drawing{"BTCUSDT": ds}
	a.nextID = int64(len(ds))
	for i := range indKinds {
		a.addIndicator(&indKinds[i])
	}
	tt := newTester(a, true)
	seen := map[string]bool{}
	chinese := func(where string, texts []string) {
		t.Helper()
		for _, s := range texts {
			if han(s) && !seen[s] {
				seen[s] = true
				t.Errorf("%s: %q", where, s)
			}
		}
	}
	look := func(where string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		chinese(where, tt.Texts())
		shot(t, tt, "en-"+strings.NewReplacer(" ", "-", "›", "").Replace(where))
	}

	look("chart")
	tt.RightClickAt(testPoint(chartLeft(a)+300, 300))
	chinese("chart menu", tt.Menu())
	tt.CloseMenu()

	click(t, tt, "Chart settings")
	for _, pg := range settingsPages { // every page, a new one too
		page := lang.T(pg.label)
		click(t, tt, page)
		look("settings › " + page)
	}
	click(t, tt, "Cancel")

	click(t, tt, "Indicators")
	for range 12 {
		look("indicators")
		tt.Wheel(testPoint(660, 500), 0, 300, false, 0)
	}
	a.indList = false
	for _, ind := range a.indicators {
		a.openIndicator(ind.ID)
		for tab, name := range indTabs {
			a.indTab = tab
			look("indicator " + ind.Kind + " tab " + lang.T(name))
		}
		a.closeIndicator(false)
	}

	for _, d := range ds {
		a.sel = d.ID
		look("drawing bar " + d.Kind)
		a.openDrawing(d.ID)
		for tab := range drawTabs(d.Kind) {
			a.drawTab = tab
			look("drawing " + d.Kind + " tab " + lang.T(drawTabs(d.Kind)[tab]))
		}
		a.closeDrawing(false)
	}
	a.sel = 0

	a.query = "pepe"
	look("search")
	a.query = ""

	a.openEditor("", newScript())
	look("script editor")
	a.closeEditor(true)
	tt.Key(0, ui.KeyEscape)
	a.indList, a.indPage = true, indPageMine
	look("my scripts")
	a.openScriptImport()
	a.urlImport.URL = "file:///x.pine"
	a.fetchScript()
	a.urlImport.Busy, a.urlImport.Err = false, lang.T("只能导入 http 或 https 链接")
	a.urlImport.rev++
	look("import from URL")
	a.closeScriptImport()
	a.indList = false

	// Live trading: the exchange API dialog, the chart's bar with a
	// position, an order and a protection order, its report, the
	// strategy tester and the auto-trade dialog.
	a.openTrading()
	look("exchange API")
	a.chooseTradingProfileByTab(trading.Exness, trading.Perpetual, false)
	look("exchange API Exness")
	a.trading.Tab = "place"
	a.trading.Kind = "stop"
	look("exchange API Exness order")
	a.trading.Tab = "config"
	a.closeTrading()

	// Sharing the chart, its market's news in each state, the calendar.
	a.openShare()
	a.copyShareLink()
	look("share chart")
	a.sharing.Open = false
	a.openNews()
	look("symbol news loading")
	for _, n := range []newsState{{Err: "HTTP 503"}, {Items: []newsItem{}}, {Items: []newsItem{{Title: "Bitcoin rallies", Link: "https://example.com", At: time.Now().Add(-time.Hour)}}}} {
		a.news.Loading, a.news.Err, a.news.Items = false, n.Err, n.Items
		a.news.rev++
		a.publishUI()
		look("symbol news " + strconv.Itoa(len(n.Items)) + n.Err)
	}
	a.news.Open = false
	a.cal.Events, a.cal.at = []econEvent{{At: time.Now(), Currency: "USD", Title: "CPI m/m", Impact: impactHigh}}, time.Now()
	a.openCalendar()
	look("economic calendar")
	a.cal.Open = false
	a.publishUI()
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", a.symbol
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.SizeMode, s.SizePct, s.MarginMode, s.PositionSide = "market", "percent", 0.5, "cross", "net"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", EntryPrice: "79000", MarkPrice: "80000", UnrealizedPnL: "10", MarginMode: "cross", PositionSide: "net", Leverage: "10"}}
	s.Orders = []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Price: "70000", Status: "new"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", Type: "stop_market", Amount: "0.01", TriggerPrice: "75000", StopLoss: "75000", Algo: true, ReduceOnly: true, PositionSide: "net"},
	}
	s.History = []trading.Order{{ID: "3", Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.01", Filled: "0.01", AvgPrice: "79000", Status: "filled", Time: "1733475845000"}}
	look("live bar")
	s.ReportOpen = true
	look("live report")
	s.ReportOpen = false
	for _, ind := range a.indicators {
		if k, ok := kindOf(ind.Kind); ok && k.script != nil && k.script.IsStrategy {
			a.stratOpen, a.stratID = true, ind.ID
			look("strategy tester")
			a.stratOpen = false
			a.set.AutoTrade.IndID = ind.ID
			break
		}
	}
	a.autoState().Dialog = true
	look("auto trading")
}

// The exchange API dialog has six query pages. The global sweep above only
// opens its default tab, so walk every page with real rows on it: the tables,
// their headers and the export button must all stay in English.
func TestEnglishTradingQueryTabsShowNoChinese(t *testing.T) {
	lang.Set("en")
	defer lang.Set("")
	a, f := tradingTestApp()
	f.balances = []trading.Balance{{Asset: "USDT", Free: "900", Total: "1000"}}
	f.orders = []trading.Order{{ID: "o1", ClientID: "c1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.01", Filled: "0", Price: "46067", TriggerPrice: "38899", Status: "new", Time: "1700000200000", PositionSide: "net"}}
	f.positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.01", EntryPrice: "46000", MarkPrice: "46800", UnrealizedPnL: "8", Leverage: "5", MarginMode: "cross", PositionSide: "net", LiquidationPrice: "40000"}}
	f.positionMode = "oneway"
	tt := newTester(a, true)
	tt.Resize(1320, 900)
	for _, tab := range []string{"config", "balances", "orders", "openorders", "positions", "place"} {
		a.trading.Tab = tab
		tt.Frame()
		tt.Frame()
		for _, s := range tt.Texts() {
			if han(s) {
				t.Errorf("exchange API › %s: %q", tab, s)
			}
		}
	}
}

func han(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
