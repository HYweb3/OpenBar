package market

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// A board comes in one request, its stocks named as the chart opens them,
// a coin that is another thing's price left out.
func TestTVScanSnapshot(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Range []int }
		json.NewDecoder(r.Body).Decode(&q)
		asked = append(asked, fmt.Sprint(r.URL.Path, q.Range))
		switch r.URL.Path {
		case "/america/scan":
			fmt.Fprint(w, `{"data":[
				{"s":"NASDAQ:AAPL","d":["AAPL","Apple Inc.","apple","Electronic Technology",326.57,-0.34,4.7e12,1.8e10,55e6,14.5e9,36.4,42.3,19.9]},
				{"s":"NYSE:BRK.B","d":["BRK.B","Berkshire Hathaway","berkshire-hathaway","Finance",480,0.49,1e12,2e9,null,null,null,1.6,3]},
				{"s":"NYSE:X","d":["X","Misc","","Miscellaneous",1,0,0,0,0,0,0,0,0]}]}`)
		case "/hongkong/scan":
			fmt.Fprint(w, `{"data":[{"s":"HKEX:700","d":["700","Tencent Holdings Ltd","tencent","Technology Services",340,-0.7,3.1e12,1.7e9,5e6,6e9,11.7,2.4,-43]}]}`)
		case "/china/scan":
			fmt.Fprint(w, `{"data":[{"s":"SZSE:300750","d":["300750","宁德时代","contemporary-amperex-technology","Producer Manufacturing",400,0.5,1.8e12,9e9,2e7,4e9,25,6,30]}]}`)
		case "/coin/scan":
			fmt.Fprint(w, `{"data":[
				{"s":"CRYPTO:BTCUSD","d":["BTC","Bitcoin","crypto/XTVCBTC",90000,0.24,9e11,3e10]},
				{"s":"CRYPTO:USDTUSD","d":["USDT","Tether USDt","crypto/XTVCUSDT",1,0,1.7e11,5e10]},
				{"s":"CRYPTO:WBTCUSD","d":["WBTC","Wrapped Bitcoin","crypto/XTVCWBTC",90000,0.18,5e9,1e8]}]}`)
		}
	}))
	defer srv.Close()
	s := TVScan{HTTP: srv.Client(), Base: srv.URL}
	ctx := context.Background()

	us, err := s.Snapshot(ctx, BoardUS, 500)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stock{
		{ID: "US:AAPL", Code: "AAPL", Name: "Apple Inc.", Logo: "apple", Sector: "Electronic Technology", Last: 326.57, Change: -0.34, Cap: 4.7e12, Amount: 1.8e10, Turnover: 55e6 / 14.5e9 * 100, PE: 36.4, PB: 42.3, YTD: 19.9},
		{ID: "US:BRK-B", Code: "BRK.B", Name: "Berkshire Hathaway", Logo: "berkshire-hathaway", Sector: "Finance", Last: 480, Change: 0.49, Cap: 1e12, Amount: 2e9, PB: 1.6, YTD: 3},
	}
	if !slices.Equal(us, want) {
		t.Errorf("US\n got %+v\nwant %+v", us, want)
	}
	if hk, _ := s.Snapshot(ctx, BoardHK, 300); len(hk) != 1 || hk[0].ID != "HKEX:00700" {
		t.Errorf("Hong Kong %+v, want HKEX:00700", hk)
	}
	if cn, _ := s.Snapshot(ctx, BoardCN, 500); len(cn) != 1 || cn[0].ID != "SZSE:300750" || cn[0].Name != "宁德时代" {
		t.Errorf("A shares %+v", cn)
	}
	if coins, _ := s.Snapshot(ctx, BoardCrypto, 150); len(coins) != 1 || coins[0].ID != "BTCUSDT" || coins[0].Cap != 9e11 {
		t.Errorf("coins %+v, want BTC alone", coins)
	}
	if want := []string{"/america/scan[0 500]", "/hongkong/scan[0 300]", "/china/scan[0 500]", "/coin/scan[0 150]"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q", asked)
	}
}

// A watchlist's US stocks' pre-market or after-hours moves come in one
// request, the session's as New York's clock has it: Yahoo's BRK-B asked as
// TradingView's BRK.B, the primary listing's taken over another, the OTC's
// and those without a move left out.
func TestTVScanExtended(t *testing.T) {
	var cols [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Columns []string
			Filter  []struct{ Right []string }
		}
		json.NewDecoder(r.Body).Decode(&q)
		cols = append(cols, q.Columns)
		if r.URL.Path != "/america/scan" || len(q.Filter) != 1 || len(cols) == 1 && !slices.Equal(q.Filter[0].Right, []string{"AAPL", "BRK.B", "MSFT"}) {
			t.Errorf("asked %s %+v", r.URL.Path, q.Filter)
		}
		fmt.Fprint(w, `{"data":[
			{"s":"OTC:AAPL","d":["AAPL",false,1,50]},
			{"s":"BATS:AAPL","d":["AAPL",false,2,50]},
			{"s":"NASDAQ:AAPL","d":["AAPL",true,102,2]},
			{"s":"NYSE:BRK.B","d":["BRK.B",false,99,-1]},
			{"s":"NASDAQ:MSFT","d":["MSFT",true,null,null]}]}`)
	}))
	defer srv.Close()
	s := TVScan{HTTP: srv.Client(), Base: srv.URL}
	ny, _ := time.LoadLocation("America/New_York")
	pre := time.Date(2026, 12, 18, 8, 0, 0, 0, ny)   // a Friday's pre-market
	after := time.Date(2026, 12, 19, 8, 0, 0, 0, ny) // Saturday: Friday's after-hours
	got, err := s.Extended(context.Background(), []string{"US:AAPL", "US:BRK-B", "BTCUSDT", "US:MSFT"}, pre)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ExtQuote{
		"US:AAPL":  {Session: SessionPre, Price: 102, Base: 100},
		"US:BRK-B": {Session: SessionPre, Price: 99, Base: 100},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for id, w := range want {
		if g := got[id]; g.Session != w.Session || g.Price != w.Price || math.Abs(g.Base-w.Base) > 1e-9 {
			t.Errorf("%s %+v, want %+v", id, g, w)
		}
	}
	if !slices.Contains(cols[0], "premarket_change") {
		t.Errorf("before the open it asked %v", cols[0])
	}
	if got, _ := s.Extended(context.Background(), []string{"US:AAPL"}, after); got["US:AAPL"].Session != SessionPost || !slices.Contains(cols[1], "postmarket_change") {
		t.Errorf("on Saturday %+v, asked %v", got, cols[1])
	}
	if got, err := s.Extended(context.Background(), []string{"BTCUSDT"}, pre); got != nil || err != nil || len(cols) != 2 {
		t.Errorf("no US stock: %v %v, %d requests", got, err, len(cols))
	}
}
