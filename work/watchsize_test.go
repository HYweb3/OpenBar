package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// The market cap column starts hidden and asks for nothing. Shown, its caps
// and turnovers come in one request for the stocks and one for the coins,
// in dollars, so that markets priced in different money sort together; what
// has none shows — and stays last either way (#263).
func TestWatchSizes(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path == "/coin/scan" { // three coins go by AI
			fmt.Fprint(w, `{"data":[{"s":"CRYPTO:AIARTIFIUSD","d":["AI",0.026,9e12]},{"s":"CRYPTO:AIGENUSD","d":["AI",0.0118,15e6]},{"s":"CRYPTO:AISLUSD","d":["AI",0.0097,6e6]},
				{"s":"CRYPTO:PEPEUSD","d":["PEPE",0.0000038,16e8]},{"s":"CRYPTO:ETHUSD","d":["ETH",1580,193e9]}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"s":"NYSE:BRK.B","d":[125e10,19e8]},{"s":"AMEX:SPY","d":[null,28e9]},{"s":"TSE:7203","d":[258e9,118e6]}]}`)
	}))
	defer srv.Close()
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.tv = market.TVScan{HTTP: srv.Client(), Base: srv.URL}
	a.spawn = func(f func()) { f() }
	a.set.Chart.WatchW = 560
	all := []string{"US:SPY", "AIUSDT", "1000PEPEUSDT.P", "HYPERLIQUID:kPEPEUSDC.P", "ETHBTC", "TSE:7203", "US:BRK-B", "CME:NQ"}
	a.set.WatchDecks = []watchDeck{{Name: "mix", Groups: []watchGroup{{Name: "g", Symbols: all}}}}
	a.set.ActiveDeck = "mix"
	for sym, q := range map[string]market.Ticker{
		"AIUSDT": {Last: 0.0098, QuoteVolume: 3e6}, "1000PEPEUSDT.P": {Last: 0.0038, QuoteVolume: 121e6}, "HYPERLIQUID:kPEPEUSDC.P": {Last: 0.0038, QuoteVolume: 5e6}, "ETHBTC": {Last: 0.02, QuoteVolume: 200},
		"US:SPY": {Last: 738}, "TSE:7203": {Last: 3568}, "US:BRK-B": {Last: 589}, "CME:NQ": {Last: 28000},
	} {
		q.Symbol, q.Open = sym, q.Last
		a.quotes[sym] = q
	}
	tt := newTester(a, true)
	defer tt.Close()
	asked = nil // the US stocks' extended hours
	a.refreshQuoteContext()
	if _, ok := tt.Find("按市值排序"); ok || len(asked) != 0 {
		t.Fatalf("hidden, the market cap shows %v and asked %v", ok, asked)
	}
	for _, name := range []string{"成交额", "市值"} {
		click(t, tt, "自选列表的列")
		if err := tt.ChooseMenuItem(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	a.refreshQuoteContext()
	if want := []string{"/global/scan", "/global/scan", "/coin/scan"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	for _, c := range []struct {
		col      string
		down, up []string
	}{
		{"市值", []string{"US:BRK-B", "TSE:7203", "ETHBTC", "1000PEPEUSDT.P", "HYPERLIQUID:kPEPEUSDC.P", "AIUSDT", "US:SPY", "CME:NQ"},
			[]string{"AIUSDT", "1000PEPEUSDT.P", "HYPERLIQUID:kPEPEUSDC.P", "ETHBTC", "TSE:7203", "US:BRK-B", "US:SPY", "CME:NQ"}},
		{"成交额", []string{"US:SPY", "US:BRK-B", "1000PEPEUSDT.P", "TSE:7203", "ETHBTC", "HYPERLIQUID:kPEPEUSDC.P", "AIUSDT", "CME:NQ"},
			[]string{"AIUSDT", "HYPERLIQUID:kPEPEUSDC.P", "ETHBTC", "TSE:7203", "1000PEPEUSDT.P", "US:BRK-B", "US:SPY", "CME:NQ"}},
	} {
		for _, want := range [][]string{c.down, c.up} {
			click(t, tt, "按"+c.col+"排序")
			if got := syms(a.watchRows())[1:]; !slices.Equal(got, want) {
				t.Errorf("%s, high to low %v: %v, want %v", c.col, a.set.WatchSort.Desc, got, want)
			}
		}
	}
	// 200 BTC at the 80,000 of BTCUSDT; the AI priced as the pair is.
	for _, s := range []string{"1.25T", "258.00B", "1.60B", "6.00M", "16.00M", "—"} {
		if !tt.HasExactText(s) {
			t.Errorf("no %s in %q", s, tt.Texts())
		}
	}
	shot(t, tt, "watch-sizes")
}

// The columns are synced to devices of other versions: one that lacks the
// market cap leaves it hidden, and one this version does not know is passed
// over.
func TestWatchColsOfAnotherVersion(t *testing.T) {
	for saved, want := range map[string]bool{
		`[{"Key":"last"},{"Key":"vol"}]`:                                     false,
		`[{"Key":"later","W":90},{"Key":"cap"},{"Key":"chg","Hidden":true}]`: true,
	} {
		set := defaultSettings()
		if err := json.Unmarshal([]byte(saved), &set.WatchCols); err != nil {
			t.Fatal(err)
		}
		set.WatchSort = sortBy{"later", true}
		set.Watch = append(set.Watch, "US:AAPL") // Ext too takes room at the list's own width
		a := testAppFrom(set)
		tt := ui.NewTester(a.render, 1320, 820)
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find("按市值排序"); ok != want {
			t.Errorf("%s: market cap shown %v, want %v", saved, ok, want)
		}
		tt.Close()
	}
}
