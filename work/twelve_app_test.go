package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/market"
)

// The badge beside the chart's status says how its prices come: 实时 for
// the markets that come as they trade (a coin, an A share, a future of
// China's), 延迟 and the minutes for those the free sources have late (the
// CME's 10, Xetra's 15, Tokyo's 20), in English too, its tooltip naming the
// source and why (#136).
func TestFeedBadge(t *testing.T) {
	for _, c := range []struct {
		sym, badge, english, tip string
	}{
		{"BTCUSDT", "实时", "Live", "实时行情，来自 Binance"},
		{"SSE:600795", "实时", "Live", "实时行情，来自 自动（东方财富 / 腾讯 / 通达信）"},
		{"SHFE:au", "实时", "Live", "实时行情，来自 信易科技（天勤）"},
		{"HIST:NQ", "本地历史", "Local history", "来自本机 history 文件夹里的分钟线，不是实时行情"},
		{"CME:NQ", "延迟 10 分钟", "Delayed 10m", "行情来自 Yahoo Finance，延迟 10 分钟：CME 期货的免费行情都晚到，价格是交易所的真实成交"},
		{"XETR:SAP", "延迟 15 分钟", "Delayed 15m", "行情来自 Yahoo Finance，延迟 15 分钟：Xetra股票的免费行情都晚到，价格是交易所的真实成交。在「设置 › 数据源」填上 Twelve Data API Key 可以换成实时行情"},
		{"TSE:7203", "延迟 20 分钟", "Delayed 20m", "行情来自 Yahoo Finance，延迟 20 分钟：东京证券交易所股票的免费行情都晚到，价格是交易所的真实成交。在「设置 › 数据源」填上 Twelve Data API Key 可以换成实时行情"},
	} {
		a := yahooApp(c.sym, "1h", 3_600_000)
		tt := newTester(a, true)
		if !tt.HasText(c.badge) || c.badge != "实时" && tt.HasText("实时") {
			t.Errorf("%s: no badge %q", c.sym, c.badge)
		}
		if got := a.feedTip(c.sym); got != c.tip {
			t.Errorf("%s's tooltip %q, want %q", c.sym, got, c.tip)
		}
		lang.Set("en")
		a.publishUI()
		tt.Frame()
		if !tt.HasText(c.english) {
			t.Errorf("%s: no badge %q in English", c.sym, c.english)
		}
		lang.Set("")
	}
}

// fakeTwelveApp is an app whose Twelve Data is a stand-in that knows one
// key, my-key: its usage, and an hour of EUR/USD.
func fakeTwelveApp(t *testing.T) *application {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != "my-key" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":401,"message":"**apikey** parameter is incorrect","status":"error"}`)
			return
		}
		switch r.URL.Path {
		case "/api_usage":
			fmt.Fprint(w, `{"current_usage":1,"plan_limit":8,"daily_usage":12,"plan_daily_limit":800,"plan_category":"basic"}`)
		default:
			fmt.Fprint(w, `{"values":[{"datetime":"2026-06-01 10:00:00","open":"1.08","high":"1.09","low":"1.07","close":"1.085"}],"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.twelve.HTTP, a.twelve.Base = srv.Client(), srv.URL
	return a
}

// With no key, or the key but not preferred, every market keeps its free
// source; the key typed in 设置 › 数据源, tested, preferred and confirmed
// moves the pairs and the late markets to Twelve Data, the badge to 实时,
// and their cache apart from the free source's; 取消 puts the key back.
func TestTwelveDataSettings(t *testing.T) {
	a := fakeTwelveApp(t)
	tt := newTester(a, true)
	for _, sym := range []string{"FX:EURUSD", "XETR:SAP", "TSE:7203"} {
		if _, ok := a.feedOf(sym).(market.Yahoo); !ok {
			t.Fatalf("%s from %T with no key", sym, a.feedOf(sym))
		}
	}
	yahooKey := klineCacheKeyOf(a, "XETR:SAP")

	openSettings(t, tt, "数据源")
	tt.Wheel(testPoint(850, 500), 0, 300, false, 0)
	tt.Frame()
	click(t, tt, "Twelve Data API Key")
	tt.Type("wrong")
	tt.Frame()
	a.spawn = func(f func()) { f() }
	click(t, tt, "测试连接")
	tt.Frame()
	if !tt.HasText(errText(market.ErrTwelveKey)) {
		t.Fatal("a wrong key tested: no word of it")
	}
	a.set.TwelveData.Key = "my-key" // as typed over it
	click(t, tt, "测试连接")
	tt.Frame()
	if !tt.HasText("已连接 · basic 套餐 · 今天用了 12 / 800 次") {
		t.Fatal("the key tested: no word of its plan and credits")
	}
	a.spawn = func(func()) {}
	click(t, tt, "确认")
	if a.twelve.Key != "" {
		t.Fatal("Twelve Data used with 优先用于外汇与延迟市场 off")
	}

	openSettings(t, tt, "数据源")
	tt.Wheel(testPoint(850, 500), 0, 300, false, 0)
	tt.Frame()
	click(t, tt, "优先用于外汇与延迟市场")
	click(t, tt, "确认")
	if a.twelve.Key != "my-key" {
		t.Fatalf("confirmed: Twelve Data asked with %q", a.twelve.Key)
	}
	for sym, twelve := range map[string]bool{"FX:EURUSD": true, "XETR:SAP": true, "TSE:7203": true, "CME:NQ": false, "US:AAPL": false, "BTCUSDT": false} {
		if _, ok := a.feedOf(sym).(market.TwelveData); ok != twelve {
			t.Errorf("%s from %T", sym, a.feedOf(sym))
		}
	}
	if got := klineCacheKeyOf(a, "XETR:SAP"); got == yahooKey || got.Source != "TwelveData" || got.Profile != "user-key" {
		t.Fatalf("SAP's cache %+v, Yahoo's %+v", got, yahooKey)
	}
	if !strings.HasSuffix(a.feedKey("XETR:SAP", "1h"), " twelve") {
		t.Fatalf("SAP's feed shared as %q", a.feedKey("XETR:SAP", "1h"))
	}
	a.open("XETR:SAP", "1h")
	a.loading, a.bars, a.stream = false, fakeBars(100, 3_600_000), live
	a.publishUI()
	tt.Frame()
	if !tt.HasText("实时") || tt.HasText("延迟 15 分钟") || a.feedTip("XETR:SAP") != "实时行情，来自 Twelve Data（你的 API Key）" {
		t.Fatalf("SAP from Twelve Data: badge live %v, tooltip %q", tt.HasText("实时"), a.feedTip("XETR:SAP"))
	}
	if s := loadSettings(a.file); s.TwelveData.Key != "my-key" || !s.TwelveData.First {
		t.Fatalf("saved %+v", s.TwelveData)
	}

	openSettings(t, tt, "数据源")
	a.set.TwelveData.Key = "other"
	click(t, tt, "取消")
	if a.set.TwelveData.Key != "my-key" || a.twelve.Key != "my-key" {
		t.Fatalf("取消 left %q, used %q", a.set.TwelveData.Key, a.twelve.Key)
	}
}

func klineCacheKeyOf(a *application, sym string) klineCacheKey {
	source, kind, profile := a.klineProfile(sym)
	return klineCacheKey{Source: source, Market: kind, Symbol: sym, Profile: profile}
}

// The Twelve Data key is this machine's alone: an export leaves it out, and
// an import keeps the key the machine has, used as the setup prefers.
func TestTwelveDataKeyStaysOnTheMachine(t *testing.T) {
	a := testApp()
	a.set.TwelveData = twelveSettings{Key: "a-twelve-key", First: true}
	data, err := a.bundle(time.Now())
	if err != nil || strings.Contains(string(data), "a-twelve-key") {
		t.Fatalf("the bundle carries the Twelve Data key: %v", err)
	}
	b := testApp()
	b.indDir = t.TempDir()
	b.set.TwelveData = twelveSettings{Key: "b-twelve-key"}
	bundle, s, err := parseBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.takeBundle(bundle, s); err != nil {
		t.Fatal(err)
	}
	if b.set.TwelveData != (twelveSettings{Key: "b-twelve-key", First: true}) || b.twelve.Key != "b-twelve-key" {
		t.Fatalf("imported %+v, asking with %q", b.set.TwelveData, b.twelve.Key)
	}
	if _, ok := b.feedOf("FX:EURUSD").(market.TwelveData); !ok {
		t.Fatal("the pairs not from Twelve Data after the import")
	}
}
