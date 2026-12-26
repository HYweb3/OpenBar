package trading

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"candle/secret"
)

// A Bybit account's site picks its host: bybit.com's as before for one saved
// without a site, bybit.eu's for the European one, which trades spot alone.
func TestBybitSites(t *testing.T) {
	for _, c := range []struct {
		site string
		demo bool
		host string
	}{
		{"", false, "https://api.bybit.com"}, {"", true, "https://api-testnet.bybit.com"},
		{SiteEU, false, "https://api.bybit.eu"}, {SiteEU, true, "https://api-testnet.bybit.eu"},
	} {
		cl, e := NewClient(Config{Exchange: Bybit, Market: Spot, Site: c.site, Demo: c.demo, APIKey: "k", Secret: "s"}, nil)
		if e != nil || cl.host != c.host {
			t.Errorf("site %q demo %v: %+v %v, want %s", c.site, c.demo, cl, e, c.host)
		}
	}
	for _, cfg := range []Config{
		{Exchange: Bybit, Market: Perpetual, Site: SiteEU, APIKey: "k", Secret: "s"},
		{Exchange: Binance, Market: Spot, Site: SiteEU, APIKey: "k", Secret: "s"},
		{Exchange: Bybit, Market: Spot, Site: "tr", APIKey: "k", Secret: "s"},
	} {
		if cfg.Validate() == nil {
			t.Errorf("%+v is accepted", cfg)
		}
	}
}

// The European site's balances and spot orders, signed, against a server
// here: the unified account at once, a USDC pair as it is, and a USDT pair
// refused before anything is sent.
func TestBybitEUSpotFlow(t *testing.T) {
	var asked []string
	var order map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v5/market/time" {
			io.WriteString(w, `{"retCode":0,"result":{},"time":0}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		payload := r.URL.RawQuery
		if r.Method == "POST" {
			payload = string(body)
		}
		if want := hex.EncodeToString(mac("s", r.Header.Get("X-BAPI-TIMESTAMP")+"k"+r.Header.Get("X-BAPI-RECV-WINDOW")+payload)); r.Header.Get("X-BAPI-SIGN") != want {
			t.Errorf("%s %s is signed wrong", r.Method, r.URL)
		}
		asked = append(asked, r.Method+" "+r.URL.String())
		switch r.URL.Path {
		case "/v5/account/wallet-balance":
			io.WriteString(w, `{"retCode":0,"result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDC","availableToWithdraw":"","walletBalance":"120","locked":"20","totalOrderIM":"20"}]}]}}`)
		case "/v5/order/create":
			json.Unmarshal(body, &order)
			io.WriteString(w, `{"retCode":0,"result":{"orderId":"7","orderLinkId":"`+str(order, "orderLinkId")+`"}}`)
		default:
			io.WriteString(w, `{"retCode":0,"result":{"list":[]}}`)
		}
	}))
	defer srv.Close()
	c, e := NewClient(Config{Exchange: Bybit, Market: Spot, Site: SiteEU, APIKey: "k", Secret: "s"}, srv.Client())
	if e != nil {
		t.Fatal(e)
	}
	c.host = srv.URL
	bs, e := c.Balances(t.Context())
	if e != nil || len(bs) != 1 || bs[0].Asset != "USDC" || bs[0].Free != "100" || len(asked) != 1 || !strings.HasSuffix(asked[0], "accountType=UNIFIED") {
		t.Fatalf("balances %+v %v, asked %v", bs, e, asked)
	}
	if o, e := c.Place(t.Context(), OrderRequest{Symbol: "BTCUSDC", Side: "buy", Type: "market", Amount: "50", QuantityUnit: "quote"}); e != nil || o.ID != "7" {
		t.Fatalf("place: %+v %v", o, e)
	}
	if order["category"] != "spot" || order["symbol"] != "BTCUSDC" || order["marketUnit"] != "quoteCoin" || order["qty"] != "50" {
		t.Fatalf("sent %v", order)
	}
	n := len(asked)
	if _, e := c.Place(t.Context(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "50", QuantityUnit: "quote"}); e == nil || len(asked) != n {
		t.Fatalf("a USDT pair: %v, asked %v", e, asked[n:])
	}
}

// The site is kept with the account, a file from before sites reads as
// bybit.com's, and unnamed accounts of the two sites do not share keys.
func TestBybitSiteIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trading", "accounts.json")
	com := Config{Exchange: Bybit, Market: Spot, APIKey: "k", Secret: "s"}
	eu := Config{Exchange: Bybit, Market: Spot, Site: SiteEU, APIKey: "ek", Secret: "es"}
	var vault secret.Store
	if e := SaveConfigs(path, []Config{com, eu}, vault); e != nil {
		t.Fatal(e)
	}
	got, e := LoadConfigs(path, vault)
	if e != nil || len(got) != 2 || vaultKey(got[0]) == vaultKey(got[1]) {
		t.Fatalf("read back %+v %v", got, e)
	}
	// Local builds migrate legacy accounts to a stable API-key-fingerprinted
	// ProfileID on save/load, so compare the other fields with the ID cleared.
	for i, want := range []Config{com, eu} {
		g := got[i]
		if g.ID == "" {
			t.Fatalf("account %d has no migrated ID", i)
		}
		g.ID = ""
		if g != want {
			t.Fatalf("read back %+v, want %+v", g, want)
		}
	}
	b, _ := os.ReadFile(path)
	if strings.Count(string(b), `"Site"`) != 1 {
		t.Fatalf("a bybit.com account's record changed:\n%s", b)
	}
}
