package market

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Cut down from the real list: a coin with its icon, one whose logoUrl is
// empty but fullLogoUrl is not, one with neither and one whose address is
// not https.
func TestParseIcons(t *testing.T) {
	body := `{"code":"000000","message":null,"messageDetail":null,"success":true,"data":[
		{"id":"1","assetCode":"BTC","assetName":"Bitcoin","logoUrl":"https://bin.bnbstatic.com/image/admin_mgs_image_upload/20201110/87496d50-2408-43e1-ad4c-78b47b448a6a.png","fullLogoUrl":"https://bin.bnbstatic.com/image/admin_mgs_image_upload/20201110/87496d50-2408-43e1-ad4c-78b47b448a6a.png","trading":true},
		{"id":"2","assetCode":"SUI","logoUrl":"","fullLogoUrl":"https://bin.bnbstatic.com/image/sui.jpg"},
		{"id":"3","assetCode":"NONE","logoUrl":"","fullLogoUrl":null},
		{"id":"4","assetCode":"PLAIN","logoUrl":"http://example.com/a.png"}
	]}`
	got, err := parseIcons([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.HasSuffix(got["BTC"], "6a.png") || got["SUI"] != "https://bin.bnbstatic.com/image/sui.jpg" {
		t.Fatalf("got %v", got)
	}
	for _, bad := range []string{`{"success":false,"message":"busy","data":null}`, `{"success":true,"data":[]}`, `<html>`} {
		if _, err := parseIcons([]byte(bad)); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}

func TestIconRefusesWhatIsNoImage(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG"))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>"))
		case "/huge":
			w.Header().Set("Content-Type", "image/png")
			w.Write(make([]byte, maxIcon+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b := Binance{HTTP: srv.Client()}
	ctx := context.Background()
	if data, err := b.Icon(ctx, srv.URL+"/ok.png"); err != nil || string(data) != "\x89PNG" {
		t.Fatalf("ok.png: %q, %v", data, err)
	}
	for _, path := range []string{"/page", "/huge", "/missing"} {
		if _, err := b.Icon(ctx, srv.URL+path); err == nil {
			t.Fatalf("%s: no error", path)
		}
	}
	if _, err := b.Icon(ctx, "http://example.com/a.png"); err == nil {
		t.Fatal("an http address was fetched")
	}
}

// Cut down from CoinMarketCap's map: ranked coins, a code with two coins
// (the better ranked kept), an unranked coin, symbols that are no codes, and
// tokenized stocks and derivatives on them, which are no coins.
func TestParseCMC(t *testing.T) {
	body := `{"data":{"cryptoCurrencyMap":[
		{"id":1,"name":"Bitcoin","symbol":"BTC","slug":"bitcoin","rank":1},
		{"id":1027,"name":"Ethereum","symbol":"ETH","slug":"ethereum","rank":2},
		{"id":4269,"name":"GateToken","symbol":"GT","slug":"gatetoken","rank":60},
		{"id":9001,"name":"Other Cat","symbol":"CAT","slug":"other-cat","rank":5000},
		{"id":9002,"name":"Simon's Cat","symbol":"CAT","slug":"simons-cat","rank":300},
		{"id":9003,"name":"No Rank","symbol":"GTX","slug":"no-rank"},
		{"id":9004,"name":"Weird","symbol":"༼ つ ◕_◕ ༽つ","rank":5},
		{"id":0,"name":"No Id","symbol":"NONE","rank":1},
		{"id":9005,"name":"Lower","symbol":" a8 ","slug":"lower","rank":4000},
		{"id":40685,"name":"NVIDIA Tokenized Stock (Robinhood)","symbol":"NVDA","slug":"nvidia-tokenized-stock-robinhood","rank":549},
		{"id":40817,"name":"Micron Technology Inc tokenized stock (Backpack)","symbol":"MU","slug":"micron-technology-inc-tokenized-stock-backpack","rank":1064},
		{"id":38153,"name":"NVIDIA (Derivatives)","symbol":"NVDA","slug":"nvidia-derivatives","rank":10},
		{"id":41001,"name":"Nokia Oyj (Backpack)","symbol":"NOK","slug":"nokia-oyj-backpack","rank":2311},
		{"id":41002,"name":"AMD Tokenised Stock (xStock)","symbol":"AMDx","slug":"amd-tokenised-stock-xstock","rank":976},
		{"id":41003,"name":"OpenAI Pre-IPO stock (Republic)","symbol":"preOPAI","slug":"openai-pre-ipo-stock-republic","rank":460}
	]}}`
	got, err := parseCMC([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	icon := func(id string) string { return "https://s2.coinmarketcap.com/static/img/coins/64x64/" + id + ".png" }
	if len(got) != 6 || got["BTC"] != icon("1") || got["GT"] != icon("4269") || got["CAT"] != icon("9002") || got["GTX"] != icon("9003") || got["A8"] != icon("9005") {
		t.Fatalf("got %v", got)
	}
	for _, code := range []string{"NVDA", "MU", "NOK", "AMDX", "PREOPAI"} {
		if u, ok := got[code]; ok {
			t.Errorf("%s kept a security's icon: %s", code, u)
		}
	}
	for _, bad := range []string{`{"data":{"cryptoCurrencyMap":[]}}`, `<html>`, `{"data":null}`} {
		if _, err := parseCMC([]byte(bad)); err == nil {
			t.Fatalf("%s parsed", bad)
		}
	}
}

// reply is a plain answer with status and body, for roundTrip.
func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// CoinIcons merges Binance's list with CoinMarketCap's: Binance's icon wins
// where both have a coin, and one source failing still gives the other's.
func TestCoinIcons(t *testing.T) {
	const binBody = `{"success":true,"data":[{"assetCode":"BTC","logoUrl":"https://bin.bnbstatic.com/btc.png"}]}`
	const cmcBody = `{"data":{"cryptoCurrencyMap":[{"id":1,"symbol":"BTC","rank":1},{"id":4269,"symbol":"GT","rank":60}]}}`
	serve := func(bin, cmc int, cmcB string) *http.Client {
		return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "www.binance.com" {
				if bin != 200 {
					return reply(bin, "no"), nil
				}
				return reply(200, binBody), nil
			}
			if r.URL.Host == "api.coinmarketcap.com" {
				if cmc != 200 {
					return reply(cmc, "no"), nil
				}
				return reply(200, cmcB), nil
			}
			return reply(404, "no"), nil
		})}
	}
	ctx := context.Background()
	got, err := CoinIcons(ctx, serve(200, 200, cmcBody), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["BTC"] != "https://bin.bnbstatic.com/btc.png" || got["GT"] != "https://s2.coinmarketcap.com/static/img/coins/64x64/4269.png" || len(got) != 2 {
		t.Fatalf("both: %v", got)
	}
	if got, err := CoinIcons(ctx, serve(500, 200, cmcBody), nil); err != nil || len(got) != 2 || got["BTC"] == "" || got["GT"] == "" {
		t.Fatalf("CoinMarketCap only: %v, %v", got, err)
	}
	if got, err := CoinIcons(ctx, serve(200, 500, cmcBody), nil); err != nil || len(got) != 1 || got["BTC"] != "https://bin.bnbstatic.com/btc.png" {
		t.Fatalf("Binance only: %v, %v", got, err)
	}
	if _, err := CoinIcons(ctx, serve(500, 500, cmcBody), nil); err == nil {
		t.Fatal("both failing: no error")
	}
}
