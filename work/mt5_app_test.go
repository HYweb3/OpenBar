package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

// mt5Bridge answers as mt5_bridge.py does, and keeps the paths asked for.
type mt5Bridge struct {
	mu    sync.Mutex
	asked []string
	down  bool
}

func (b *mt5Bridge) paths() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked)
}

func (b *mt5Bridge) setDown(down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.down = down
}

func (b *mt5Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.asked = append(b.asked, r.URL.Path)
	down := b.down
	b.mu.Unlock()
	if down {
		panic(http.ErrAbortHandler) // as a port nothing answers on
	}
	switch r.URL.Path {
	case "/symbols":
		fmt.Fprint(w, `{"symbols":[
			{"name":"EURUSD.a","description":"Euro vs US Dollar","path":"Forex\\Majors\\EURUSD.a","digits":5,"tick_size":0.00001,"quote":"USD"},
			{"name":"#AAPL","description":"Apple Inc","path":"Stocks\\#AAPL","digits":2,"tick_size":0.01,"quote":"USD"},
			{"name":"Volatility 75 Index","description":"Volatility 75 Index","path":"Synthetics\\Volatility 75 Index","digits":2,"tick_size":0.01,"quote":"USD"}]}`)
	case "/symbol":
		fmt.Fprintf(w, `{"name":%q,"description":"what it is","path":"","digits":2,"tick_size":0.01,"quote":"USD"}`, r.URL.Query().Get("name"))
	case "/candles":
		at := time.Now().Truncate(time.Hour).UnixMilli()
		fmt.Fprintf(w, `{"candles":[{"t":%d,"o":1,"h":3,"l":1,"c":2,"v":10},{"t":%d,"o":2,"h":4,"l":2,"c":3,"v":5}]}`, at-3_600_000, at)
	default:
		http.NotFound(w, r)
	}
}

func mt5App(t *testing.T, set settings) (*application, *mt5Bridge, chan func()) {
	t.Helper()
	b := &mt5Bridge{}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	t.Setenv("OPENBAR_MT5_URL", srv.URL)
	a := testAppFrom(set)
	posts := make(chan func(), 256)
	a.post = func(fn func()) { posts <- fn }
	a.spawn = func(fn func()) { go fn() }
	return a, b, posts
}

// Someone with no MetaTrader never has OpenBar ask for its bridge; picking
// MT5 in the search's exchanges does, says what to do while it is not
// running, and lists the broker's symbols once it is.
func TestMT5IsAskedForOnlyWhenPicked(t *testing.T) {
	a, bridge, posts := mt5App(t, defaultSettings())
	bridge.setDown(true)
	tt := newTester(a, false)
	a.openSymSearch("")
	tt.Frame()
	if got := bridge.paths(); len(got) > 0 {
		t.Fatalf("asked the bridge %v with no MT5 market in use", got)
	}

	click(t, tt, "选择交易所")
	tt.Wheel(testPoint(1000, 400), 0, 5000, false, 0)
	tt.Advance(time.Second)
	click(t, tt, "交易所：MT5")
	drainPosts(t, posts, func() bool { return a.mt5Err != "" })
	tt.Frame()
	tt.Frame()
	if !strings.Contains(a.mt5Err, "mt5_bridge.py") || !tt.HasText(a.mt5Err) || !tt.HasText("设置教程") {
		t.Fatalf("the bridge not running, the search says %q", a.mt5Err)
	}

	bridge.setDown(false)
	click(t, tt, "重试")
	drainPosts(t, posts, func() bool { return len(a.mt5List) == 3 })
	tt.Frame()
	tt.Frame()
	if a.mt5Err != "" || !tt.HasText("#AAPL") || !tt.HasText("Volatility 75 Index") {
		t.Fatalf("the broker's symbols are not listed (%q)", a.mt5Err)
	}
	if n := len(bridge.paths()); n != 2 {
		t.Fatalf("asked the bridge %d times, want once a click: %v", n, bridge.paths())
	}
}

// With an MT5 market watched, opening the search is enough to find the rest.
func TestMT5SymbolsComeForWhoWatchesOne(t *testing.T) {
	set := defaultSettings()
	set.Watch = append(set.Watch, "MT5:EURUSD.a")
	a, _, posts := mt5App(t, set)
	tt := newTester(a, false)
	a.openSymSearch("aapl")
	tt.Frame()
	drainPosts(t, posts, func() bool { return a.mt5List != nil })
	var found []string
	for _, h := range a.foundFor("aapl").hits {
		found = append(found, h.Symbol)
	}
	if !strings.Contains(strings.Join(found, " "), "MT5:#AAPL") {
		t.Fatalf("aapl finds %v", found)
	}
}

// A broker's code opens as it is written, spaces, # and .P and all, and
// every place that asks where a market is from says MT5.
func TestMT5MarketOnTheChart(t *testing.T) {
	for _, code := range []string{"EURUSD.a", "#AAPL", "Volatility 75 Index", "EURUSD.P"} {
		t.Run(code, func(t *testing.T) {
			a, _, posts := mt5App(t, defaultSettings())
			a.icons.dir = t.TempDir()
			sym := "MT5:" + code
			a.set.Watch = append(a.set.Watch, sym)
			a.open(sym, "1h")
			drainPosts(t, posts, func() bool { return len(a.bars) == 2 && a.infos[sym].Name != "" })
			if base, _ := a.names(sym); base != code || a.tick(sym) != 0.01 || a.after(sym) != " what it is" {
				t.Errorf("named %q%q, step %v", base, a.after(sym), a.tick(sym))
			}
			if got := []string{a.venue(sym), exchangeTag(sym), exchangeName(sym), venueName(sym), sectionLabel(sectionOf(sym)), a.feedMeta(sym).Source}; strings.Join(got, " ") != "MT5 MT5 MT5 MT5 MT5 MT5" {
				t.Errorf("from %q", got)
			}
			if groups := byFeed([]string{"BTCUSDT", sym, "EXNESS:XAUUSD"}); len(groups) != 3 {
				t.Errorf("quotes grouped as %v", groups)
			}
			// Another broker's bars, or ones from before the server time was
			// corrected, must not come back from the disk.
			if files, _ := filepath.Glob(filepath.Join(a.icons.dir, "klines", "MT5")); len(files) > 0 {
				t.Errorf("bars kept on the disk: %v", files)
			}
			a.stop()
		})
	}
}

func TestMT5NewsAndImport(t *testing.T) {
	a := testApp()
	a.infos["MT5:Volatility 75 Index"] = market.Symbol{Name: "MT5:Volatility 75 Index", Base: "Volatility 75 Index", Desc: "Volatility 75 Index"}
	if got := a.after("MT5:Volatility 75 Index"); got != "" {
		t.Errorf("a market described by its own code reads it twice: %q", got)
	}
	for sym, want := range map[string]string{"MT5:EURUSD.a": "EURUSD", "MT5:#AAPL": "AAPL", "MT5:XAUUSD": "XAUUSD"} {
		if got := a.newsQuery(sym); got != want {
			t.Errorf("news of %s asks for %q, want %q", sym, got, want)
		}
	}
	a.mt5List = []market.Instrument{{ID: "MT5:XAUUSD", Code: "XAUUSD", Venue: "MT5"}}
	if got, ok := a.marketOf("MT5:XAUUSD"); !ok || got != "MT5:XAUUSD" {
		t.Errorf("an imported MT5:XAUUSD is %q, %v", got, ok)
	}
	if _, err := realChartSymbol(trading.Config{Exchange: trading.Binance}, "MT5:BTCUSDT"); err == nil {
		t.Error("a Binance account traded an MT5 chart")
	}
}

func TestExchangeNameInAlerts(t *testing.T) {
	for sym, want := range map[string]string{"BTCUSDT": "Binance", "EXNESS:XAUUSD": "Exness", "Oanda:XAUUSD": "Oanda"} {
		if got := exchangeName(sym); got != want {
			t.Errorf("{{exchange}} of %s is %q, want %q", sym, got, want)
		}
	}
}
