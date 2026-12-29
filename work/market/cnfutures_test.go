package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCnFutureIDs(t *testing.T) {
	for id, want := range map[string]string{
		"SHFE:au":      "KQ.m@SHFE.au",
		"SHFE:au2606":  "SHFE.au2606",
		"DCE:i2609":    "DCE.i2609",
		"CZCE:SR605":   "CZCE.SR605",
		"CZCE:SR2605":  "CZCE.SR605", // Zhengzhou's months have the year's last digit
		"CFFEX:IF2606": "CFFEX.IF2606",
		"CFFEX:T2609":  "CFFEX.T2609",
		"INE:sc":       "KQ.m@INE.sc",
	} {
		if got, ok := TqSymbol(id); !ok || got != want {
			t.Errorf("%s: %q %v, want %q", id, got, ok, want)
		}
	}
	for _, id := range []string{"SHFE:xx", "SHFE:au26", "SHFE:au2606x", "SHFE:AU", "CME:NQ", "SSE:600000", "BTCUSDT"} {
		if _, ok := TqSymbol(id); ok {
			t.Errorf("%s taken", id)
		}
	}
	if in, _ := InstrumentOf("SHFE:au2606"); in.Name != "黄金" || in.Code != "au2606" || in.Tick != 0.02 {
		t.Errorf("SHFE:au2606 %+v", in)
	}
}

// A day's minutes, its night's from the evening before: gold's to 2:30,
// rebar's to 23:00, apples' none, the index futures' from 9:30, the bonds'
// to 15:15.
func TestCnFutureSessions(t *testing.T) {
	monday := time.Date(2026, 6, 1, 0, 0, 0, 0, shanghai).UnixMilli()
	for _, c := range []struct {
		id      string
		minutes int
		start   time.Time
	}{
		{"SHFE:au", 225 + 330, time.Date(2026, 5, 29, 21, 0, 0, 0, shanghai)},
		{"SHFE:cu2607", 225 + 240, time.Date(2026, 5, 29, 21, 0, 0, 0, shanghai)},
		{"SHFE:rb", 225 + 120, time.Date(2026, 5, 29, 21, 0, 0, 0, shanghai)},
		{"CZCE:AP", 225, time.Date(2026, 6, 1, 9, 0, 0, 0, shanghai)},
		{"CFFEX:IF", 240, time.Date(2026, 6, 1, 9, 30, 0, 0, shanghai)},
		{"CFFEX:T", 255, time.Date(2026, 6, 1, 9, 30, 0, 0, shanghai)},
	} {
		in, _ := InstrumentOf(c.id)
		if got := in.Minutes(); got != c.minutes {
			t.Errorf("%s trades %d minutes, want %d", c.id, got, c.minutes)
		}
		if got := in.SessionStart(monday); got != c.start.UnixMilli() {
			t.Errorf("%s's Monday starts %v, want %v", c.id, time.UnixMilli(got).In(shanghai), c.start)
		}
	}
}

// fakeTq stands in for Shinnytech: the login, the name service and the
// market data, which answers set_chart and subscribe_quote with the
// changes to its document, a peek_message at a time, as DIFF does.
type fakeTq struct {
	bars map[string][]Bar // by symbol and duration in ns: "KQ.m@SHFE.au/3600000000000"
	push chan map[string]any
	nfmd bool // serves /t/nfmd/front/mobile and drops connections that send focus_datetime

	mu        sync.Mutex
	durations []int64 // of each set_chart with a market, as sent
}

func newFakeTq(t *testing.T, bars map[string][]Bar) *fakeTq {
	f := &fakeTq{bars: bars, push: make(chan map[string]any, 8)}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	auth, ns := tqAuthURL, tqNameService
	tqAuthURL, tqNameService = srv.URL+"/token", srv.URL+"/ns"
	t.Cleanup(func() { tqAuthURL, tqNameService = auth, ns })
	return f
}

func (f *fakeTq) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/token":
		r.ParseForm()
		if r.Form.Get("client_id") != tqClientID || r.Form.Get("grant_type") != "password" ||
			r.Form.Get("username") != "me" || r.Form.Get("password") != "secret" {
			http.Error(w, `{"error":"invalid_grant","error_description":"Invalid user credentials"}`, http.StatusForbidden) // as Shinnytech's
			return
		}
		w.Write([]byte(`{"access_token":"token"}`))
	case "/ns":
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		path := "/md"
		if f.nfmd {
			path = "/t/nfmd/front/mobile"
		}
		json.NewEncoder(w).Encode(map[string]string{"mdurl": "ws://" + r.Host + path})
	case "/md", "/t/nfmd/front/mobile":
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate") {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
		if err != nil {
			return
		}
		defer c.CloseNow()
		f.talk(r.Context(), c)
	}
}

func (f *fakeTq) talk(ctx context.Context, c *websocket.Conn) {
	in := make(chan map[string]any)
	go func() {
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				close(in)
				return
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			in <- m
		}
	}()
	var pending []map[string]any
	peeked := false
	for {
		select {
		case m, ok := <-in:
			if !ok {
				return
			}
			switch m["aid"] {
			case "peek_message":
				peeked = true
			case "set_chart":
				if f.nfmd && m["focus_datetime"] != nil {
					c.CloseNow()
					return
				}
				pending = append(pending, f.chart(m)...)
			case "subscribe_quote":
				q := map[string]any{}
				for _, s := range strings.Split(m["ins_list"].(string), ",") {
					q[s] = map[string]any{"last_price": "-", "pre_settlement": "-"}
				}
				pending = append(pending, map[string]any{"quotes": q})
			}
		case d := <-f.push:
			pending = append(pending, d)
		}
		if peeked && len(pending) > 0 {
			b, _ := json.Marshal(map[string]any{"aid": "rtn_data", "data": pending})
			c.Write(ctx, websocket.MessageText, b)
			pending, peeked = nil, false
		}
	}
}

// chart is what a set_chart changes: the bars in its view, in one change,
// the chart ready in the next.
func (f *fakeTq) chart(m map[string]any) []map[string]any {
	id := m["chart_id"].(string)
	sym, _ := m["ins_list"].(string)
	if sym == "" {
		return []map[string]any{{"charts": map[string]any{id: nil}}}
	}
	f.mu.Lock()
	f.durations = append(f.durations, int64(m["duration"].(float64)))
	f.mu.Unlock()
	dur := strconv.FormatInt(int64(m["duration"].(float64)), 10)
	bars := f.bars[sym+"/"+dur]
	width := int(m["view_width"].(float64))
	right := len(bars) - 1
	if at, ok := m["focus_datetime"].(float64); ok { // the first bar at or after it at focus_position
		i := 0
		for i < len(bars) && float64(bars[i].T)*1e6 < at {
			i++
		}
		right = i - int(m["focus_position"].(float64)) + width - 1
	}
	right = min(right, len(bars)-1)
	left := right - width + 1 // negative when fewer than view_width bars exist, as Shinnytech sends
	rows := map[string]any{}
	for i := max(left, 0); i <= right; i++ {
		rows[strconv.Itoa(i)] = tqRow(bars[i])
	}
	if len(bars) == 0 {
		left, right = -1, -1
	}
	return []map[string]any{
		{"charts": map[string]any{id: map[string]any{"left_id": left, "right_id": right, "ready": false, "more_data": true}}, "klines": map[string]any{sym: map[string]any{dur: map[string]any{"last_id": len(bars) - 1, "data": rows}}}, "mdhis_more_data": true},
		{"charts": map[string]any{id: map[string]any{"left_id": left, "right_id": right, "ready": true, "more_data": false, "state": m}}, "mdhis_more_data": false},
	}
}

func tqRow(b Bar) map[string]any {
	return map[string]any{"datetime": b.T * 1e6, "open": b.O, "high": b.H, "low": b.L, "close": b.C, "volume": b.V}
}

func hourBars(n int) []Bar {
	var bars []Bar
	start := time.Date(2026, 6, 1, 9, 0, 0, 0, shanghai).UnixMilli()
	for i := range n {
		p := float64(500 + i)
		bars = append(bars, Bar{T: start + int64(i)*3_600_000, O: p, H: p + 2, L: p - 1, C: p + 1, V: 10})
	}
	return bars
}

func TestTqSdkLogin(t *testing.T) {
	newFakeTq(t, nil)
	tq := &TqSdk{}
	if _, err := tq.Klines(t.Context(), "SHFE:au", "1h", 0, 10); !errors.Is(err, ErrTqLogin) {
		t.Fatalf("no account: %v", err)
	}
	tq.SetLogin("me", "wrong")
	if _, err := tq.Klines(t.Context(), "SHFE:au", "1h", 0, 10); !errors.Is(err, ErrTqRefused) {
		t.Fatalf("wrong password: %v", err)
	}
}

// The newest bars, those up to a time, and weeks made of the trading days.
func TestTqSdkKlines(t *testing.T) {
	hours := hourBars(50)
	var days []Bar // three weeks of trading days, opening at midnight as DIFF has them
	for d := time.Date(2026, 6, 1, 0, 0, 0, 0, shanghai); d.Before(time.Date(2026, 6, 20, 0, 0, 0, 0, shanghai)); d = d.AddDate(0, 0, 1) {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			p := float64(d.Day())
			days = append(days, Bar{T: d.UnixMilli(), O: p, H: p + 10, L: p - 10, C: p + 1, V: 1})
		}
	}
	newFakeTq(t, map[string][]Bar{"KQ.m@SHFE.au/3600000000000": hours, "SHFE.au2608/86400000000000": days})
	tq := &TqSdk{}
	tq.SetLogin("me", "secret")
	got, err := tq.Klines(t.Context(), "SHFE:au", "1h", 0, 10)
	if err != nil || len(got) != 10 || got[9] != hours[49] || got[0] != hours[40] {
		t.Fatalf("newest: %v %v", got, err)
	}
	got, err = tq.Klines(t.Context(), "SHFE:au", "1h", hours[20].T, 5)
	if err != nil || len(got) != 5 || got[4] != hours[20] || got[0] != hours[16] {
		t.Fatalf("up to bar 20: %v %v", got, err)
	}
	weeks, err := tq.Klines(t.Context(), "SHFE:au2608", "1w", 0, 10)
	if err != nil || len(weeks) != 3 {
		t.Fatalf("weeks: %v %v", weeks, err)
	}
	if w := weeks[1]; w.T != days[5].T || w.O != days[5].O || w.C != days[9].C || w.V != 5 {
		t.Fatalf("the second week %+v, its days from %+v", w, days[5])
	}
}

// The newest bar as it changes, then the next; the watch list's prices from
// the settlement the day before.
func TestTqSdkStreamAndWatch(t *testing.T) {
	hours := hourBars(3)
	f := newFakeTq(t, map[string][]Bar{"KQ.m@SHFE.au/3600000000000": hours})
	tq := &TqSdk{}
	tq.SetLogin("me", "secret")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	type update struct {
		b      Bar
		closed bool
	}
	got := make(chan update, 16)
	go tq.Stream(ctx, "SHFE:au", "1h", func(b Bar, closed bool, _ int64) { got <- update{b, closed} })
	next := func() update {
		select {
		case u := <-got:
			return u
		case <-time.After(5 * time.Second):
			t.Fatal("no bar")
			return update{}
		}
	}
	next() // the bar before the newest, as it is on the chart
	if u := next(); u.b != hours[2] || u.closed {
		t.Fatalf("newest %+v", u)
	}
	ticked := hours[2]
	ticked.C, ticked.H = 540, 540
	series := func(rows map[string]any) map[string]any {
		return map[string]any{"klines": map[string]any{"KQ.m@SHFE.au": map[string]any{"3600000000000": map[string]any{"data": rows}}}}
	}
	f.push <- series(map[string]any{"2": map[string]any{"close": 540, "high": 540}})
	if u := next(); u.b != ticked || u.closed {
		t.Fatalf("ticked %+v, want %+v", u, ticked)
	}
	fresh := Bar{T: hours[2].T + 3_600_000, O: 540, H: 541, L: 539, C: 541, V: 3}
	f.push <- series(map[string]any{"3": tqRow(fresh)})
	f.push <- map[string]any{"charts": map[string]any{"openbar1": map[string]any{"left_id": 2, "right_id": 3}}}
	if u := next(); u.b != fresh || u.closed {
		t.Fatalf("fresh %+v", u)
	}

	quotes := make(chan Ticker, 4)
	go tq.Watch(ctx, []string{"SHFE:au", "SHFE:au2608"}, func(tk Ticker) { quotes <- tk })
	time.Sleep(100 * time.Millisecond) // the subscription in first
	f.push <- map[string]any{"quotes": map[string]any{"SHFE.au2608": map[string]any{"last_price": 552.5, "pre_settlement": 550, "pre_close": 549}}}
	select {
	case tk := <-quotes:
		if tk != (Ticker{Symbol: "SHFE:au2608", Last: 552.5, Open: 550}) {
			t.Fatalf("quote %+v", tk)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no quote")
	}
}

// On Monday, TqSdk replays Friday before sending Monday's bar (#217).
func TestTqSdkStreamWeek(t *testing.T) {
	var days []Bar // two weeks of trading days and the Monday after
	for i := range 15 {
		d := time.Date(2026, 6, 1+i, 0, 0, 0, 0, shanghai)
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			p := float64(d.Day())
			days = append(days, Bar{T: d.UnixMilli(), O: p, H: p + 10, L: p - 10, C: p + 1, V: 1})
		}
	}
	f := newFakeTq(t, map[string][]Bar{"KQ.m@DCE.p/86400000000000": days})
	tq := &TqSdk{}
	tq.SetLogin("me", "secret")
	weeks, err := tq.Klines(t.Context(), "DCE:p", "1w", 0, 10)
	previous := Bar{T: days[5].T, O: 8, H: 22, L: -2, C: 13, V: 5}
	if err != nil || len(weeks) != 3 || weeks[1] != previous || weeks[2] != days[10] {
		t.Fatalf("weeks before streaming: %+v %v", weeks, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	got := make(chan Bar, 16)
	go tq.Stream(ctx, "DCE:p", "1w", func(b Bar, _ bool, _ int64) { got <- b })
	next := func() Bar {
		select {
		case b := <-got:
			return b
		case <-time.After(5 * time.Second):
			t.Fatal("no bar")
			return Bar{}
		}
	}
	last := len(days) - 1
	monday := days[last]
	if b := next(); b != monday {
		t.Fatalf("first %+v at %v, want Monday's %+v", b, time.UnixMilli(b.T).In(shanghai), monday)
	}
	monday.C = 20
	rows := map[string]any{strconv.Itoa(last): map[string]any{"close": monday.C}}
	f.push <- map[string]any{"klines": map[string]any{"KQ.m@DCE.p": map[string]any{"86400000000000": map[string]any{"data": rows}}}}
	if b := next(); b != monday {
		t.Fatalf("ticked %+v, want %+v", b, monday)
	}
}

func TestTqSdkFreeAPINoFocusKeepsStreamAlive(t *testing.T) {
	hours := hourBars(50)
	f := newFakeTq(t, map[string][]Bar{"KQ.m@SHFE.au/3600000000000": hours})
	f.nfmd = true
	tq := &TqSdk{}
	tq.SetLogin("me", "secret")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	streamErr := make(chan error, 1)
	updates := make(chan Bar, 8)
	go func() {
		streamErr <- tq.Stream(ctx, "SHFE:au", "1h", func(b Bar, _ bool, _ int64) { updates <- b })
	}()
	for range 2 {
		select {
		case <-updates:
		case <-time.After(5 * time.Second):
			t.Fatal("stream did not start")
		}
	}

	got, err := tq.Klines(ctx, "SHFE:au", "1h", hours[20].T, 5)
	if err != nil || len(got) != 5 || got[4] != hours[20] || got[0] != hours[16] {
		t.Fatalf("nfmd older page: %v %v", got, err)
	}
	older, err := tq.Klines(ctx, "SHFE:au", "1h", hours[0].T-1, 5)
	if err != nil || len(older) != 0 {
		t.Fatalf("nfmd before start: %v %v", older, err)
	}
	select {
	case err := <-streamErr:
		t.Fatalf("nfmd pagination severed live stream: %v", err)
	default:
	}
}
