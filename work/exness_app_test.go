package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/exness/exnesstest"
	"candle/market"
	"candle/secret"
	"candle/trading"
)

// hourCandles answers count hourly candles closing at 2000 + the hour of
// the day, the newest opening before from.
func hourCandles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	var n int
	fmt.Sscan(q.Get("count"), &n)
	var out []map[string]any
	for i := -n - 1; i >= 0; i-- {
		at := from.Truncate(time.Hour).Add(-time.Duration(i) * time.Hour)
		c := 2000 + float64(at.Hour())
		out = append(out, map[string]any{"time": at.Format(time.RFC3339), "open": c - 1, "high": c + 2, "low": c - 2, "close": c, "volume": 10})
	}
	exnesstest.JSON(200, map[string]any{"candles": out})(w, r)
}

// An Exness account set up in the 交易所 API dialog: picked from the
// exchange tabs, its Gateway, account ID, API key and signing key typed in
// and saved, the keys in the credential store and not in the file. The
// search then lists the account's instruments under Exness, and picking
// EXNESS:XAUUSD charts its candles.
func TestExnessAccountChartsAndSearch(t *testing.T) {
	vault = secret.NewMemory()
	t.Cleanup(func() { vault = nil })
	srv := exnesstest.New(t)
	creds := srv.Creds()
	srv.Routes["GET /v1/configuration/accounts/123456/instruments"] = exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD", "EURUSD"}})
	srv.Routes["GET /v1/configuration/accounts/123456/instruments/XAUUSD/conditions"] = exnesstest.JSON(200, map[string]any{"instrument": "XAUUSD", "quote_currency": "USD", "point_digits": 2})
	srv.Routes["GET /v1/market-data/accounts/123456/candles"] = hourCandles

	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.bin.HTTP = srv.Client()
	posts := make(chan func(), 256)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }
	tt := newTester(a, false)

	if _, err := a.feedOf("EXNESS:XAUUSD").Klines(t.Context(), "EXNESS:XAUUSD", "1h", 0, 5); err == nil || !strings.Contains(err.Error(), "交易所 API") {
		t.Fatalf("with no account: %v", err)
	}
	a.openTrading()
	tt.Frame()
	click(t, tt, "Exness")
	if a.trading.Config.Exchange != trading.Exness || !tt.HasText("差价合约（CFD）") || !tt.HasText("Gateway 地址") {
		t.Fatalf("picked %q, or the dialog shows no Exness fields", a.trading.Config.Exchange)
	}
	for _, f := range [][2]string{{"Exness Gateway 地址", creds.Gateway}, {"Exness 账户 ID", creds.AccountID}, {"API Key", creds.APIKey}, {"签名私钥", creds.Secret}} {
		click(t, tt, f[0])
		tt.Type(f[1])
		tt.Frame()
	}
	tt.Wheel(testPoint(660, 500), 0, 600, false, 0) // the dialog's foot, under the Exness fields
	tt.Advance(time.Second)
	click(t, tt, "保存账户配置")
	cfg, ok := a.exnessProfile()
	if !ok || cfg.Gateway != creds.Gateway || cfg.AccountID != "123456" || cfg.Secret != creds.Secret {
		t.Fatalf("saved %+v (%s)", a.trading.Profiles, a.trading.Message)
	}
	file, _ := os.ReadFile(a.tradingPath())
	if strings.Contains(string(file), creds.Secret) || strings.Contains(string(file), creds.APIKey) {
		t.Fatalf("accounts.json holds a key:\n%s", file)
	}
	if bundle, _ := a.bundle(time.Now()); strings.Contains(string(bundle), creds.APIKey) || strings.Contains(string(bundle), creds.Gateway) {
		t.Fatal("the settings bundle carries the Exness account")
	}
	drainPosts(t, posts, func() bool { return a.exnessList != nil })
	a.closeTrading()

	a.clearSearch()
	a.query, a.symSearch = "XAUUSD", true
	a.publishUI()
	tt.Frame()
	if g := a.foundFor("XAUUSD").groups; len(g) == 0 || g[0].sec.key != "exness" || g[0].hits[0].Symbol != "EXNESS:XAUUSD" {
		t.Fatalf("search groups %+v", g)
	}
	base, _ := a.names("EXNESS:XAUUSD")
	click(t, tt, base+a.after("EXNESS:XAUUSD")+"  Exness")
	if a.symbol != "EXNESS:XAUUSD" {
		t.Fatalf("charting %q", a.symbol)
	}
	drainPosts(t, posts, func() bool { return !a.loading && len(a.bars) > 0 })
	last := a.bars[len(a.bars)-1]
	if want := 2000 + float64(time.UnixMilli(last.T).UTC().Hour()); last.C != want {
		t.Fatalf("newest bar %+v, want the close %v of Exness's candle", last, want)
	}
	if _, ok := a.feedOf("EXNESS:XAUUSD").(market.Exness); !ok || !a.hasSeconds("EXNESS:XAUUSD") || a.venue("EXNESS:XAUUSD") != "Exness" {
		t.Fatal("EXNESS: markets are not Exness's feed")
	}
	if got := a.feedMeta("EXNESS:XAUUSD"); got != (market.FeedMeta{Source: "Exness"}) {
		t.Fatalf("the live badge names %+v as EXNESS:XAUUSD's source, want Exness as it trades", got)
	}
}

// Live trading from a chart routes EXNESS: charts to the Exness account by
// the account's own instrument code, and nothing else across.
func TestExnessChartRouting(t *testing.T) {
	ex := trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}
	if got, err := realChartSymbol(ex, "EXNESS:XAUUSDm"); err != nil || got != "XAUUSDm" {
		t.Fatalf("EXNESS:XAUUSDm -> %q, %v", got, err)
	}
	if _, err := realChartSymbol(ex, "BTCUSDT"); err == nil {
		t.Fatal("an Exness account traded a Binance chart")
	}
	if _, err := realChartSymbol(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, "EXNESS:XAUUSD"); err == nil {
		t.Fatal("a Binance account traded an Exness chart")
	}
}

// Throttled by Exness, the live bar says so and when it asks again, asks
// nothing before that, and trades again by itself after (#286).
func TestExnessThrottleShowsOnLiveBarAndRecovers(t *testing.T) {
	srv := exnesstest.New(t)
	creds := srv.Creds()
	srv.Routes["GET /v1/configuration/accounts/123456/account"] = exnesstest.JSON(200, map[string]any{"settings": map[string]any{"currency": "USD", "leverage": "1:500"}})
	throttled := true
	srv.Routes["GET /v1/trading/accounts/123456/snapshot"] = func(w http.ResponseWriter, _ *http.Request) {
		if throttled {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, "<html>error code: 1015</html>")
			return
		}
		fmt.Fprint(w, `{"orders":[],"positions":[],"account_state":{"balance":"100","equity":"100","used_margin":"0"}}`)
	}
	a := testApp()
	a.bin.HTTP = srv.Client()
	a.spawn = func(fn func()) { fn() }
	a.symbol = "EXNESS:XAUUSD"
	a.trading.Profiles = []trading.Config{{ID: "e", Default: true, Exchange: trading.Exness, Market: trading.Perpetual, Gateway: creds.Gateway, AccountID: creds.AccountID, APIKey: creds.APIKey, Secret: creds.Secret}}
	a.realTrade.On = true
	tt := newTester(a, false)
	a.refreshRealTrading(false)
	a.publishUI()
	tt.Frame()
	at := a.realTrade.RetryAt.Local().Format("15:04:05")
	if !tt.HasText("限流，"+at+" 重试") || a.realStatus() != "请求太频繁被限流，交易已暂停，"+at+" 自动重试" || a.realCanWrite() {
		t.Fatalf("throttled: %q, texts %v", a.realStatus(), tt.Texts())
	}
	sent := len(srv.Requests())
	a.refreshRealTrading(false)
	if n := len(srv.Requests()) - sent; n != 0 {
		t.Fatalf("polled %d times during the throttle", n)
	}
	throttled = false
	time.Sleep(time.Until(a.realTrade.RetryAt))
	a.refreshRealTrading(false)
	if !a.realCanWrite() || !a.realTrade.RetryAt.IsZero() {
		t.Fatalf("after the throttle: %q", a.realStatus())
	}
}
