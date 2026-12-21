package market

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"candle/exness"
	"candle/exness/exnesstest"
)

func exnessFeed(t *testing.T) (*exnesstest.Server, Exness) {
	srv := exnesstest.New(t)
	return srv, Exness{API: &exness.Client{HTTP: srv.Client(), Creds: srv.Creds()}}
}

// candles answers count candles of the timeframe asked, a minute apart for
// M1 and five seconds for S5, the newest opening before from.
func candles(t *testing.T, asked *[]url.Values) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		*asked = append(*asked, q)
		from, err := time.Parse(time.RFC3339, q.Get("from"))
		if err != nil {
			t.Errorf("from %q: %v", q.Get("from"), err)
		}
		step := map[string]time.Duration{"S5": 5 * time.Second, "M1": time.Minute, "H1": time.Hour, "H2": 2 * time.Hour}[q.Get("timeframe")]
		var n int
		fmt.Sscan(q.Get("count"), &n)
		last := from.Truncate(step)
		var out []map[string]any
		for i := -n - 1; i >= 0; i-- { // count is negative: the candles before from
			at := last.Add(-time.Duration(i) * step)
			p := float64(at.Unix() % 1000)
			out = append(out, map[string]any{"time": at.Format("2006-01-02T15:04:05+00:00"), "open": p, "high": p + 2, "low": p - 1, "close": p + 1, "volume": 3})
		}
		exnesstest.JSON(200, map[string]any{"candles": out})(w, r)
	}
}

// Klines ask the account's candles by the API's timeframe names, seconds
// among them, page back from where the older page ends, and make the bar
// sizes the API has not from those it has.
func TestExnessKlines(t *testing.T) {
	srv, feed := exnessFeed(t)
	var asked []url.Values
	srv.Routes["GET /v1/market-data/accounts/123456/candles"] = candles(t, &asked)
	ctx := context.Background()
	bars, err := feed.Klines(ctx, "EXNESS:XAUUSD", "5s", 0, 50)
	if err != nil || len(bars) != 50 || bars[1].T-bars[0].T != 5000 {
		t.Fatalf("5s: %d bars, %v", len(bars), err)
	}
	if q := asked[0]; q.Get("instrument") != "XAUUSD" || q.Get("timeframe") != "S5" || q.Get("count") != "-50" {
		t.Fatalf("asked %v", q)
	}
	end := bars[0].T - 1
	older, err := feed.Klines(ctx, "EXNESS:XAUUSD", "5s", end, 20)
	if err != nil || len(older) != 20 || older[len(older)-1].T > end {
		t.Fatalf("older page: %d bars ending %d, want before %d (%v)", len(older), older[len(older)-1].T, end, err)
	}
	if want := time.UnixMilli(end).UTC().Format("2006-01-02T15:04:05+00:00"); asked[1].Get("from") != want {
		t.Fatalf("older page from %q, want %q", asked[1].Get("from"), want)
	}
	six, err := feed.Klines(ctx, "EXNESS:XAUUSD", "6h", 0, 3)
	if err != nil || len(six) != 3 || six[1].T-six[0].T != 6*3_600_000 {
		t.Fatalf("6h: %+v, %v", six, err)
	}
	if tf := asked[len(asked)-1].Get("timeframe"); tf != "H2" {
		t.Fatalf("6h made of %s, want H2", tf)
	}
}

// The ticks stream subscribes the instruments with a signed handshake; each
// bid grows the bar forming and a tick past it closes it. Watch hands the
// bids on as quotes.
func TestExnessTicks(t *testing.T) {
	srv, feed := exnessFeed(t)
	var asked []url.Values
	srv.Routes["GET /v1/market-data/accounts/123456/candles"] = candles(t, &asked)
	base := time.Now().UTC().Truncate(time.Minute).Add(time.Minute)
	var subscribed []any
	srv.Ticks = func(conn *websocket.Conn, sub map[string]any) {
		s, _ := sub["subscribe"].(map[string]any)
		subscribed, _ = s["instruments"].([]any)
		if s["event"] != "ticks" {
			t.Errorf("subscribed %v", sub)
		}
		ctx := context.Background()
		// The real gateway confirms the subscribe with {"code":200,"id":...}
		// before any tick; Watch must skip it, not treat 200 as an error.
		wsjson.Write(ctx, conn, map[string]any{"code": 200, "id": sub["id"]})
		for i, bid := range []float64{2000, 2003, 1998, 2001} {
			at := base.Add(time.Duration(i) * 20 * time.Second) // the last one opens the next minute
			wsjson.Write(ctx, conn, map[string]any{"instrument": "XAUUSD", "bid": bid, "ask": bid + 0.2, "timestamp": at.Format(time.RFC3339Nano)})
		}
		conn.Close(websocket.StatusNormalClosure, "")
	}
	type update struct {
		bar    Bar
		closed bool
	}
	var got []update
	if err := feed.Stream(context.Background(), "EXNESS:XAUUSD", "1m", func(b Bar, closed bool, _ int64) { got = append(got, update{b, closed}) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(subscribed, []any{"XAUUSD"}) {
		t.Fatalf("subscribed %v", subscribed)
	}
	var closed []Bar
	for _, u := range got {
		if u.closed {
			closed = append(closed, u.bar)
		}
	}
	last := got[len(got)-1].bar
	first := closed[len(closed)-1]
	if first.T != base.UnixMilli() || first.O != 2000 || first.H != 2003 || first.L != 1998 || first.C != 1998 {
		t.Fatalf("closed bar %+v", first)
	}
	if last.T != base.Add(time.Minute).UnixMilli() || last.C != 2001 || got[len(got)-1].closed {
		t.Fatalf("forming bar %+v", last)
	}

	var quotes []Ticker
	if err := feed.Watch(context.Background(), []string{"EXNESS:XAUUSD"}, func(tk Ticker) { quotes = append(quotes, tk) }); err != nil {
		t.Fatal(err)
	}
	if len(quotes) != 4 || quotes[3] != (Ticker{Symbol: "EXNESS:XAUUSD", Last: 2001}) {
		t.Fatalf("quotes %+v", quotes)
	}
}

// The search's list is the account's tradable instruments; Symbols reads an
// instrument's price step from its conditions. With no account, every call
// says how to set one up.
func TestExnessInstruments(t *testing.T) {
	srv, feed := exnessFeed(t)
	srv.Routes["GET /v1/configuration/accounts/123456/instruments"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tradable_only") != "true" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		exnesstest.JSON(200, map[string]any{"instruments": []string{"XAUUSD", "EURUSD", "BTCUSD"}})(w, r)
	}
	srv.Routes["GET /v1/configuration/accounts/123456/instruments/XAUUSD/conditions"] = exnesstest.JSON(200, map[string]any{
		"instrument": "XAUUSD", "description": "Gold vs US Dollar", "base_currency": "XAU", "quote_currency": "USD", "point_digits": 3})
	list, err := ExnessList(context.Background(), feed)
	if err != nil || len(list) != 3 || list[0].ID != "EXNESS:XAUUSD" || list[2].Code != "BTCUSD" {
		t.Fatalf("list %+v, %v", list, err)
	}
	syms, err := feed.Symbols(context.Background(), "EXNESS:XAUUSD")
	if err != nil || len(syms) != 1 || syms[0] != (Symbol{Name: "EXNESS:XAUUSD", Base: "XAUUSD", Quote: "USD", Tick: 0.001, Desc: "Gold vs US Dollar"}) {
		t.Fatalf("symbols %+v, %v", syms, err)
	}
	if _, err := (Exness{}).Klines(context.Background(), "EXNESS:XAUUSD", "1h", 0, 10); err == nil {
		t.Fatal("an Exness market loaded with no account")
	}
}
