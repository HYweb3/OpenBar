package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// fakeBridge answers as mt5_bridge.py does; asked records each request's query.
func fakeBridge(t *testing.T, asked *[]string) MT5 {
	t.Helper()
	var mu sync.Mutex
	note := func(r *http.Request) {
		mu.Lock()
		*asked = append(*asked, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/candles", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		if r.URL.Query().Get("symbol") == "NOPE" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"unknown symbol NOPE"}`))
			return
		}
		w.Write([]byte(`{"candles":[
			{"t":1000,"o":1,"h":2,"l":0.5,"c":1.5,"v":10},
			{"t":2000,"o":1.5,"h":2.5,"l":1,"c":2,"v":20},
			{"t":3000,"o":2,"h":3,"l":1.5,"c":2.5,"v":30}]}`))
	})
	mux.HandleFunc("/symbols", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		w.Write([]byte(`{"symbols":[
			{"name":"EURUSD.a","description":"Euro vs US Dollar","path":"Forex\\Majors\\EURUSD.a","digits":5,"tick_size":0.00001,"quote":"USD"},
			{"name":"US30","description":"Dow Jones","path":"Indices\\US30","digits":1,"tick_size":0},
			{"name":"Volatility 75 Index","description":"","path":"Synthetics\\Volatility 75 Index","digits":2,"tick_size":0.01},
			{"name":"","description":"x"}]}`))
	})
	mux.HandleFunc("/symbol", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		w.Write([]byte(`{"name":"EURUSD.a","description":"Euro vs US Dollar","digits":5,"tick_size":0.00001,"quote":"USD"}`))
	})
	mux.HandleFunc("/ws/bars", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		for _, m := range []string{
			`{"t":1000,"o":1,"h":2,"l":0.5,"c":1.5,"v":10,"closed":false,"at":1100}`,
			`{"t":1000,"o":1,"h":2,"l":0.5,"c":1.8,"v":11,"closed":true,"at":1200}`,
			`{"t":2000,"o":1.8,"h":1.8,"l":1.8,"c":1.8,"v":1,"closed":false,"at":1300}`,
		} {
			var raw json.RawMessage = json.RawMessage(m)
			if wsjson.Write(ctx, c, raw) != nil {
				return
			}
		}
		c.Close(websocket.StatusNormalClosure, "")
	})
	mux.HandleFunc("/ws/quotes", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for _, m := range []string{
			`{"s":"EURUSD.a","p":1.1,"o":1.0,"t":5}`,
			`{"s":"US30","p":0,"o":0,"t":6}`, // no price: skipped
			`{"s":"US30","p":40000.5,"o":39900,"t":7}`,
		} {
			if wsjson.Write(r.Context(), c, json.RawMessage(m)) != nil {
				return
			}
		}
		c.Close(websocket.StatusNormalClosure, "")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return MT5{Base: srv.URL}
}

func TestMT5Names(t *testing.T) {
	if !IsMT5("MT5:EURUSD.a") || IsMT5("EXNESS:EURUSD") || IsMT5("BTCUSDT") {
		t.Fatal("IsMT5 mixes up markets")
	}
	if MT5Name("#AAPL") != "MT5:#AAPL" {
		t.Fatalf("MT5Name = %q", MT5Name("#AAPL"))
	}
	for _, bad := range []string{"EURUSD", "MT5:"} {
		if _, err := mt5Code(bad); err == nil {
			t.Errorf("mt5Code(%q) did not fail", bad)
		}
	}
	if IsPerp("MT5:EURUSD.P") {
		t.Error("a broker's own .P is not a perpetual")
	}
}

func TestMT5Klines(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	bars, err := m.Klines(context.Background(), "MT5:EURUSD.a", "5m", 2500, 10)
	if err != nil {
		t.Fatal(err)
	}
	// The bridge sent 1000, 2000 and 3000; one opening after end is dropped.
	if len(bars) != 2 || bars[0].T != 1000 || bars[1].T != 2000 || bars[1].C != 2 || bars[1].V != 20 {
		t.Fatalf("bars = %+v", bars)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "symbol=EURUSD.a") || !strings.Contains(asked[0], "tf=M5") || !strings.Contains(asked[0], "to=2500") || !strings.Contains(asked[0], "count=10") {
		t.Fatalf("asked %v", asked)
	}
	bars, err = m.Klines(context.Background(), "MT5:EURUSD.a", "1h", 0, 2)
	if err != nil || len(bars) != 2 || bars[1].T != 3000 { // the newest two
		t.Fatalf("newest: %+v, %v", bars, err)
	}
	if strings.Contains(asked[1], "to=") || !strings.Contains(asked[1], "tf=H1") {
		t.Fatalf("a request for the newest sent %q", asked[1])
	}
}

func TestMT5KlinesBuildsWhatTheTerminalLacks(t *testing.T) {
	for _, tc := range []struct{ interval, tf string }{
		{"10m", "M10"}, // the terminal has it
		{"8h", "H8"},
		{"7m", "M1"},   // made of 1-minute bars
		{"45m", "M15"}, // made of 15-minute bars
	} {
		var asked []string
		m := fakeBridge(t, &asked)
		if _, err := m.Klines(context.Background(), "MT5:EURUSD.a", tc.interval, 0, 1); err != nil {
			t.Fatalf("%s: %v", tc.interval, err)
		}
		if len(asked) == 0 || !strings.Contains(asked[0], "tf="+tc.tf+"&") && !strings.HasSuffix(asked[0], "tf="+tc.tf) {
			t.Errorf("%s asked %v, want tf=%s", tc.interval, asked, tc.tf)
		}
	}
}

func TestMT5BridgeErrorsKeepTheirText(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	_, err := m.Klines(context.Background(), "MT5:NOPE", "5m", 0, 1)
	if err == nil || !strings.Contains(err.Error(), "unknown symbol NOPE") {
		t.Fatalf("err = %v", err)
	}
}

func TestMT5OfflineSaysHowToStartTheBridge(t *testing.T) {
	m := MT5{Base: "http://127.0.0.1:1"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for name, err := range map[string]error{
		"klines": func() error { _, err := m.Klines(ctx, "MT5:EURUSD", "5m", 0, 1); return err }(),
		"list":   func() error { _, err := MT5List(ctx, m); return err }(),
		"watch":  m.Watch(ctx, []string{"MT5:EURUSD"}, func(Ticker) {}),
		"stream": m.Stream(ctx, "MT5:EURUSD", "5m", func(Bar, bool, int64) {}),
	} {
		if err == nil || !strings.Contains(err.Error(), "mt5_bridge.py") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestMT5Stream(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	type got struct {
		bar    Bar
		closed bool
		at     int64
	}
	var seen []got
	err := m.Stream(context.Background(), "MT5:EURUSD.a", "5m", func(b Bar, closed bool, at int64) { seen = append(seen, got{b, closed, at}) })
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || seen[0].closed || !seen[1].closed || seen[2].closed {
		t.Fatalf("seen = %+v", seen)
	}
	if seen[1].bar.T != 1000 || seen[1].bar.C != 1.8 || seen[2].bar.T != 2000 || seen[1].at != 1200 {
		t.Fatalf("seen = %+v", seen)
	}
	if !strings.Contains(asked[0], "symbol=EURUSD.a") || !strings.Contains(asked[0], "tf=M5") {
		t.Fatalf("asked %v", asked)
	}
}

func TestMT5Watch(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	var ticks []Ticker
	err := m.Watch(context.Background(), []string{"MT5:EURUSD.a", "MT5:US30"}, func(tk Ticker) { ticks = append(ticks, tk) })
	if err != nil {
		t.Fatal(err)
	}
	if len(ticks) != 2 || ticks[0] != (Ticker{Symbol: "MT5:EURUSD.a", Open: 1.0, Last: 1.1}) || ticks[1].Symbol != "MT5:US30" || ticks[1].Last != 40000.5 {
		t.Fatalf("ticks = %+v", ticks)
	}
	if !strings.Contains(asked[0], "symbols=EURUSD.a%2CUS30") {
		t.Fatalf("asked %v", asked)
	}
}

func TestMT5ListAndSymbols(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	list, err := MT5List(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[2].ID != "MT5:Volatility 75 Index" { // Deriv's names have spaces
		t.Fatalf("list = %+v", list)
	}
	eur, us30 := list[0], list[1]
	if eur.ID != "MT5:EURUSD.a" || eur.Code != "EURUSD.a" || eur.Name != "Euro vs US Dollar" || eur.Venue != "MT5" || eur.Tick != 0.00001 || eur.Alias != "Forex Majors EURUSD.a" {
		t.Fatalf("eur = %+v", eur)
	}
	if us30.Tick != 0.1 { // no tick size: a step of its digits
		t.Fatalf("us30 tick = %v", us30.Tick)
	}
	syms, err := m.Symbols(context.Background(), "MT5:EURUSD.a")
	if err != nil || len(syms) != 1 || syms[0].Name != "MT5:EURUSD.a" || syms[0].Base != "EURUSD.a" || syms[0].Quote != "USD" || syms[0].Tick != 0.00001 {
		t.Fatalf("syms = %+v, %v", syms, err)
	}
}

// serveMT5 answers every request for candles with these opens, UTC.
func serveMT5(t *testing.T, opens ...string) (m MT5, at func(string) int64) {
	t.Helper()
	at = func(s string) int64 {
		x, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return x.UnixMilli()
	}
	var bars []string
	for i, s := range opens {
		bars = append(bars, fmt.Sprintf(`{"t":%d,"o":%d,"h":99,"l":1,"c":1,"v":1}`, at(s), i+1))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"candles":[%s]}`, strings.Join(bars, ","))
	}))
	t.Cleanup(srv.Close)
	return MT5{Base: srv.URL}, at
}

// A broker's day turns at 21:00 or 22:00 UTC the evening before, so its
// January opens in December and its week, stamped on Sunday, on Saturday.
func TestMT5LongBarsGoByTheBrokersDays(t *testing.T) {
	for _, tc := range []struct {
		interval string
		opens    []string
		want     map[string]float64 // each bar's open and how many it is made of
	}{
		{"3M", []string{"2025-12-31 22:00", "2026-01-31 22:00", "2026-02-28 22:00", "2026-03-31 21:00", "2026-04-30 21:00", "2026-05-31 21:00"},
			map[string]float64{"2025-12-31 22:00": 3, "2026-03-31 21:00": 3}},
		// The weeks of Monday 29 December and 5 January are a pair, as every other feed's are.
		{"2w", []string{"2025-12-27 22:00", "2026-01-03 22:00", "2026-01-10 22:00", "2026-01-17 22:00"},
			map[string]float64{"2025-12-27 22:00": 2, "2026-01-10 22:00": 2}},
		{"2d", []string{"2026-01-04 22:00", "2026-01-05 22:00", "2026-01-06 22:00", "2026-01-07 22:00"},
			map[string]float64{"2026-01-04 22:00": 2, "2026-01-06 22:00": 2}},
	} {
		m, at := serveMT5(t, tc.opens...)
		bars, err := m.Klines(context.Background(), "MT5:EURUSD", tc.interval, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]float64{}
		for _, b := range bars {
			got[b.T] = b.V
		}
		for open, n := range tc.want {
			if got[at(open)] != n || len(got) != len(tc.want) {
				t.Errorf("%s: bars %+v, want %v", tc.interval, bars, tc.want)
				break
			}
		}
	}
}

// Hours the terminal lacks are made of its 1-hour bars: its longer ones open
// by the broker's day, across the edges of ours.
func TestMT5HoursAreMadeOfHours(t *testing.T) {
	var asked []string
	m := fakeBridge(t, &asked)
	if _, err := m.Klines(context.Background(), "MT5:EURUSD.a", "9h", 0, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked[0], "tf=H1") {
		t.Fatalf("9h asked %v, want 1-hour bars", asked)
	}
}
