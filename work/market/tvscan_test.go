package market

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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

// The scanner's pre-market or after-hours prices come in one request, those
// of the session it says a stock is in, 15 minutes late: Yahoo's BRK-B asked
// as TradingView's BRK.B, the primary listing's taken over another, the
// OTC's left out; none in the regular session.
func TestTVScanExtended(t *testing.T) {
	session, requests := "pre_market", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var q struct {
			Filter []struct{ Right []string }
		}
		json.NewDecoder(r.Body).Decode(&q)
		if r.URL.Path != "/america/scan" || len(q.Filter) != 1 || !slices.Equal(q.Filter[0].Right, []string{"AAPL", "BRK.B", "MSFT"}) {
			t.Errorf("asked %s %+v", r.URL.Path, q.Filter)
		}
		fmt.Fprintf(w, `{"data":[
			{"s":"OTC:AAPL","d":["AAPL",false,%[1]q,1,50,1,50]},
			{"s":"BATS:AAPL","d":["AAPL",false,%[1]q,2,50,2,50]},
			{"s":"NASDAQ:AAPL","d":["AAPL",true,%[1]q,102,2,103,3]},
			{"s":"NYSE:BRK.B","d":["BRK.B",false,%[1]q,99,-1,98,-2]},
			{"s":"NASDAQ:MSFT","d":["MSFT",true,%[1]q,null,null,null,null]}]}`, session)
	}))
	defer srv.Close()
	s := TVScan{HTTP: srv.Client(), Base: srv.URL}
	now := time.Now()
	for _, c := range []struct {
		session   string
		want      Session
		aapl, brk float64
	}{{"pre_market", SessionPre, 102, 99}, {"market", 0, 0, 0}, {"post_market", SessionPost, 103, 98}, {"out_of_session", SessionPost, 103, 98}} {
		session = c.session
		got, err := s.Extended(context.Background(), []string{"US:AAPL", "US:BRK-B", "BTCUSDT", "US:MSFT"}, now)
		if err != nil || len(got) != 3 {
			t.Fatalf("%s: %+v %v", c.session, got, err)
		}
		for id, price := range map[string]float64{"US:AAPL": c.aapl, "US:BRK-B": c.brk, "US:MSFT": 0} {
			q := got[id]
			if q.Price != price || price > 0 && (q.Session != c.want || math.Abs(q.Base-100) > 1e-9) || q.At != now.Add(-15*time.Minute).UnixMilli() {
				t.Errorf("%s: %s %+v, want %v", c.session, id, q, price)
			}
		}
	}
	requests = 0
	if got, err := s.Extended(context.Background(), []string{"BTCUSDT"}, now); got != nil || err != nil || requests != 0 {
		t.Errorf("no US stock: %v %v, %d requests", got, err, requests)
	}
}

// The stocks' sizes come in one request under the names TradingView has them,
// a US one's exchange tried for, its over-the-counter namesake left out.
func TestTVScanSizes(t *testing.T) {
	var asked struct {
		Symbols    struct{ Tickers []string }
		Conversion struct {
			To string `json:"to_currency"`
		} `json:"price_conversion"`
	}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		json.NewDecoder(r.Body).Decode(&asked)
		fmt.Fprint(w, `{"data":[{"s":"NYSE:BRK.B","d":[1.25e12,1.9e9]},{"s":"OTC:BRK.B","d":[1,1]},{"s":"HKEX:700","d":[4.1e11,3e8]},{"s":"RUS:SBER","d":[7.6e10,1e5]},{"s":"NSE:BAJAJ_AUTO","d":[3e10,null]}]}`)
	}))
	defer srv.Close()
	got, err := TVScan{HTTP: srv.Client(), Base: srv.URL}.Sizes(context.Background(), []string{"US:BRK-B", "HKEX:00700", "MOEX:SBER", "NSE:BAJAJ-AUTO", "XAMS:ASML", "CME:NQ", "SSE:000001", "CRYPTOCAP:TOTAL"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]Size{"US:BRK-B": {1.25e12, 1.9e9}, "HKEX:00700": {4.1e11, 3e8}, "MOEX:SBER": {7.6e10, 1e5}, "NSE:BAJAJ-AUTO": {3e10, 0}}; !maps.Equal(got, want) {
		t.Errorf("sizes %+v, want %+v", got, want)
	}
	if want := []string{"NASDAQ:BRK.B", "NYSE:BRK.B", "AMEX:BRK.B", "CBOE:BRK.B", "OTC:BRK.B", "HKEX:700", "RUS:SBER", "NSE:BAJAJ_AUTO", "EURONEXT:ASML"}; requests != 1 || asked.Conversion.To != "usd" || !slices.Equal(asked.Symbols.Tickers, want) {
		t.Errorf("%d requests, in %q for %q, want %q", requests, asked.Conversion.To, asked.Symbols.Tickers, want)
	}
}
