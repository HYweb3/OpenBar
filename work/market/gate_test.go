package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestGateParseSpotKlines(t *testing.T) {
	body := []byte(`[["1797912000","24671516.94786530","45623.7","45914.2","45580.5","45848.6","539.25674000","true"],["1797915600","54920509.83598280","44807.5","45650.9","44723.1","45623.6","1218.88620500","true"]]`)
	bars, err := parseGateSpotKlines(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("got %d bars", len(bars))
	}
	b := bars[0]
	if b.T != 1797912000000 || b.O != 45848.6 || b.H != 45914.2 || b.L != 45580.5 || b.C != 45623.7 || b.V != 539.25674 {
		t.Fatalf("bar 0: %+v", b)
	}
	if !slices.IsSortedFunc(bars, func(a, b Bar) int { return int(a.T - b.T) }) {
		t.Fatal("not sorted")
	}
}

func TestGateParseFutKlines(t *testing.T) {
	body := []byte(`[{"o":"45827.4","v":23450457,"t":1797912000,"c":"45594.6","l":"45550.8","h":"45888","sum":"107212944.00225"},{"o":"45594.7","v":57389084,"t":1797915600,"c":"44780","l":"44693.2","h":"45629.9","sum":"258434966.75601"}]`)
	bars, err := parseGateFutKlines(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 {
		t.Fatalf("got %d bars", len(bars))
	}
	b := bars[0]
	if b.T != 1797912000000 || b.O != 45827.4 || b.H != 45888 || b.L != 45550.8 || b.C != 45594.6 {
		t.Fatalf("bar 0: %+v", b)
	}
	if want := 107212944.00225 / 45594.6; b.V < want*0.999 || b.V > want*1.001 {
		t.Fatalf("volume %v, want about %v", b.V, want)
	}
}

func TestGateIntervals(t *testing.T) {
	for key, want := range map[string]string{"1m": "1m", "1h": "1h", "1d": "1d", "1w": "7d", "1M": "30d"} {
		if got, err := (Gate{}).interval(key); err != nil || got != want {
			t.Fatalf("interval(%q) = %q, %v; want %q", key, got, err, want)
		}
	}
	if _, err := (Gate{}).interval("3m"); err == nil {
		t.Fatal("3m should be grouped, not native")
	}
	for key, wantBase := range map[string]string{"3m": "1m", "2h": "1h", "6h": "1h", "12h": "4h"} {
		g, ok, err := groupingOf(key, gateLengths, time.UTC)
		if err != nil || !ok || g.base != wantBase {
			t.Fatalf("groupingOf(%q) = %+v, %v, %v; want base %q", key, g, ok, err, wantBase)
		}
	}
	if _, ok, err := groupingOf("1h", gateLengths, time.UTC); err != nil || ok {
		t.Fatalf("1h should be native, got ok=%v err=%v", ok, err)
	}
}

func TestGateTickerAndSplit(t *testing.T) {
	tk, err := gateTicker("GATE:BTC_USDT", "44880.8", "-2.15", "776833318.39")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "GATE:BTC_USDT" || tk.Last != 44880.8 || tk.QuoteVolume != 776833318.39 {
		t.Fatalf("ticker: %+v", tk)
	}
	if chg := tk.Change(); chg < -0.0216 || chg > -0.0214 {
		t.Fatalf("change %v, want about -2.15%%", chg*100)
	}
	if base, quote := gateSplitContract("BTC_USDT"); base != "BTC" || quote != "USDT" {
		t.Fatalf("split: %q %q", base, quote)
	}
	if base, quote := gateSplitContract("1000PEPE_USDT"); base != "1000PEPE" || quote != "USDT" {
		t.Fatalf("split: %q %q", base, quote)
	}
}

func TestGateExchangeRegistration(t *testing.T) {
	ex, ok := ExchangeOf("GATE:BTC_USDT.P")
	if !ok || ex.Prefix != gatePrefix || !IsPerp("GATE:BTC_USDT.P") || Code("GATE:BTC_USDT.P") != "BTC_USDT" {
		t.Fatalf("exchange: %+v, %v", ex, ok)
	}
	for tv, want := range map[string]string{
		"GATEIO:BTCUSDT":   "GATE:BTC_USDT",
		"GATEIO:BTCUSDT.P": "GATE:BTC_USDT.P",
		"GATEIO:ETHBTC":    "GATE:ETH_BTC",
		"GATEIO:WIFUSDT":   "GATE:WIF_USDT",
		"GATEIO:BTCUSD":    "GATE:BTC_USD",
		"GATEIO:BTCUSD1":   "GATE:BTC_USD1",
		"GATEIO:ETHGUSD":   "GATE:ETH_GUSD",
		"GATEIO:BTCRLUSD":  "GATE:BTC_RLUSD",
		"GATE:BTC_USDT":    "GATE:BTC_USDT",
		"gateio:solusdt":   "GATE:SOL_USDT",
	} {
		if got := FromTradingView(tv); got != want {
			t.Fatalf("FromTradingView(%q) = %q, want %q", tv, got, want)
		}
	}
	if _, ok := (Gate{}).perpSymbol(gateContract{Name: "BTC_USDT", OrderPriceRound: "bad"}); ok {
		t.Fatal("a contract without a price step was accepted")
	}
}

// Gate's contract_type says what a perpetual trades, as Binance's
// underlyingType does: a stock, a metal or an oil is marked, a coin's is "".
func TestGatePerpKinds(t *testing.T) {
	for ct, want := range map[string]string{
		"stocks":      "股票永续",
		"metals":      "商品永续",
		"commodities": "商品永续",
		"indices":     "",
		"forex":       "",
		"":            "",
	} {
		s, ok := (Gate{}).perpSymbol(gateContract{Name: "NVDA_USDT", OrderPriceRound: "0.01", ContractType: ct})
		if !ok || s.Desc != want {
			t.Errorf("contract_type %q: %+v, %v; want Desc %q", ct, s, ok, want)
		}
	}
	var c gateContract
	if err := json.Unmarshal([]byte(`{"name":"NVDA_USDT","order_price_round":"0.01","contract_type":"stocks"}`), &c); err != nil {
		t.Fatal(err)
	}
	if s, ok := (Gate{}).perpSymbol(c); !ok || s.Desc != "股票永续" {
		t.Fatalf("contract_type not read: %+v, %v", s, ok)
	}
}

// A perpetual's book gives sizes in contracts, each worth quanto_multiplier
// of the base coin, so the book and the depth panel weigh a level in coins as
// Binance's and Bybit's do. Spot sizes are already in the base coin.
func TestGateBookQuantities(t *testing.T) {
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/v4/futures/usdt/contracts/BTC_USDT":
			body = `{"name":"BTC_USDT","order_price_round":"0.1","quanto_multiplier":"0.0001","in_delisting":false}`
		case "/api/v4/futures/usdt/order_book":
			body = `{"current":1797928572.753,"asks":[{"p":"100.2","s":2000},{"p":"100.3","s":500}],"bids":[{"p":"100.1","s":15000},{"p":"100.0","s":250}]}`
		case "/api/v4/spot/order_book":
			body = `{"id":7,"asks":[["100.2","0.4"]],"bids":[["100.1","1.5"],["100.0","2"]]}`
		default:
			return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	ctx := context.Background()
	g := Gate{HTTP: client, Perp: true}
	bids, asks, id, err := g.bookSnapshot(ctx, "BTC_USDT")
	if err != nil || id != 1797928572753 || !near(bids[100.1], 1.5) || !near(bids[100.0], 0.025) || !near(asks[100.2], 0.2) || !near(asks[100.3], 0.05) {
		t.Fatalf("perp book: bids %v asks %v id %d, %v", bids, asks, id, err)
	}
	ob, err := FetchDepth(ctx, client, "GATE:BTC_USDT.P", 1)
	if err != nil || len(ob.Bids) != 1 || len(ob.Asks) != 1 || ob.Bids[0].Price != 100.1 || !near(ob.Bids[0].Qty, 1.5) || !near(ob.Asks[0].Qty, 0.2) {
		t.Fatalf("perp depth: %+v, %v", ob, err)
	}
	spot := Gate{HTTP: client}
	bids, asks, id, err = spot.bookSnapshot(ctx, "BTC_USDT")
	if err != nil || id != 7 || !near(bids[100.1], 1.5) || !near(asks[100.2], 0.4) {
		t.Fatalf("spot book: bids %v asks %v id %d, %v", bids, asks, id, err)
	}
}

// A futures.candlesticks websocket update, captured from
// wss://fx-ws.gateio.ws/v4/ws/usdt, carries the quote volume in "a" (the
// contract count is "v") and has no "sum" field.
const gateFutCandleUpdate = `{"channel":"futures.candlesticks","event":"update","result":[{"t":1797934620,"c":"45375","h":"45375","l":"45341.8","o":"45355","a":"249907.83075","n":"1m_BTC_USDT","w":false,"v":55087}]}`

func TestGateFutStreamUpdates(t *testing.T) {
	var msg gateWSMessage
	if err := json.Unmarshal([]byte(gateFutCandleUpdate), &msg); err != nil {
		t.Fatal(err)
	}
	bars, closed, err := gateFutStreamUpdates(msg.Result)
	if err != nil || len(bars) != 1 || len(closed) != 1 || closed[0] {
		t.Fatalf("bars %v closed %v err %v", bars, closed, err)
	}
	b := bars[0]
	if b.T != 1797934620000 || b.O != 45355 || b.H != 45375 || b.L != 45341.8 || b.C != 45375 {
		t.Fatalf("bar: %+v", b)
	}
	if want := 249907.83075 / 45375; math.Abs(b.V-want) > want*0.001 {
		t.Fatalf("volume %v, want about %v", b.V, want)
	}
	// The REST shape, with "sum", still decodes.
	bars, _, err = gateFutStreamUpdates([]byte(`[{"t":1797934620,"o":"1","h":"2","l":"1","c":"2","sum":"100","w":true}]`))
	if err != nil || len(bars) != 1 || bars[0].V != 50 {
		t.Fatalf("sum fallback: %+v, %v", bars, err)
	}
}

// The perpetual chart stream publishes the live bar decoded from Gate's
// websocket update, so the chart keeps following the market.
func TestGateFutStreamDeliversBars(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err := c.Read(r.Context()); err != nil { // subscription
			return
		}
		if err := c.Write(r.Context(), websocket.MessageText, []byte(gateFutCandleUpdate)); err != nil {
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := Gate{HTTP: srv.Client(), Perp: true, ws: "ws" + strings.TrimPrefix(srv.URL, "http")}
	got := make(chan Bar, 1)
	done := make(chan error, 1)
	go func() {
		done <- g.Stream(ctx, "GATE:BTC_USDT.P", "1m", func(bar Bar, closed bool, at int64) {
			select {
			case got <- bar:
			default:
			}
		})
	}()
	select {
	case bar := <-got:
		if bar.T != 1797934620000 || bar.C != 45375 || bar.V <= 0 {
			t.Fatalf("bar: %+v", bar)
		}
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("no bar delivered")
	}
	cancel()
	<-done
}

// A futures.tickers websocket update, captured from
// wss://fx-ws.gateio.ws/v4/ws/usdt, carries its tickers in a result array.
const gateFutTickerUpdate = `{"channel":"futures.tickers","event":"update","result":[{"contract":"BTC_USDT","last":"45612.5","change_percentage":"0.9220","volume_24h_quote":"3730744834","volume_24h_settle":"3730744834","mark_price":"45612.9"}]}`

func TestGateFutTickerRows(t *testing.T) {
	var msg gateWSMessage
	if err := json.Unmarshal([]byte(gateFutTickerUpdate), &msg); err != nil {
		t.Fatal(err)
	}
	rows, err := gateFutTickerRows(msg.Result)
	if err != nil || len(rows) != 1 || rows[0].Contract != "BTC_USDT" || rows[0].Last != "45612.5" {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	// A bare object decodes as one ticker too.
	rows, err = gateFutTickerRows([]byte(`{"contract":"ETH_USDT","last":"3000","change_percentage":"1","volume_24h_quote":"10"}`))
	if err != nil || len(rows) != 1 || rows[0].Contract != "ETH_USDT" {
		t.Fatalf("object: %+v, %v", rows, err)
	}
}

// The perpetual watchlist stream publishes live tickers decoded from Gate's
// futures.tickers update.
func TestGateFutWatchDeliversTickers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err := c.Read(r.Context()); err != nil { // subscription
			return
		}
		if err := c.Write(r.Context(), websocket.MessageText, []byte(gateFutTickerUpdate)); err != nil {
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := Gate{HTTP: srv.Client(), Perp: true, ws: "ws" + strings.TrimPrefix(srv.URL, "http")}
	got := make(chan Ticker, 1)
	done := make(chan error, 1)
	go func() {
		done <- g.Watch(ctx, []string{"GATE:BTC_USDT.P"}, func(tk Ticker) {
			select {
			case got <- tk:
			default:
			}
		})
	}()
	select {
	case tk := <-got:
		if tk.Symbol != "GATE:BTC_USDT.P" || tk.Last != 45612.5 || tk.QuoteVolume != 3730744834 {
			t.Fatalf("ticker: %+v", tk)
		}
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("no ticker delivered")
	}
	cancel()
	<-done
}

// gateCandles answers Gate's candlesticks as its API did on 2026-12-23: the
// limit bars up to to, 400 once they begin over 10000 bars ago; its
// perpetuals' 7d opens on Thursdays, their 1w on Mondays, their 30d every
// thirty days.
func gateCandles(t *testing.T) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		perp := strings.Contains(r.URL.Path, "/futures/")
		size := map[string]int64{"1m": 60, "1h": 3600, "1d": 86400, "1w": 7 * 86400, "7d": 7 * 86400, "30d": 30 * 86400}[q.Get("interval")]
		if size == 0 {
			t.Errorf("asked for %s", r.URL)
		}
		var shift int64
		if q.Get("interval") == "1w" || q.Get("interval") == "7d" && !perp {
			shift = 4 * 86400
		}
		now := time.Now().Unix()
		to, limit := now, int64(100)
		if s := q.Get("to"); s != "" {
			to, _ = strconv.ParseInt(s, 10, 64)
		}
		if s := q.Get("limit"); s != "" {
			limit, _ = strconv.ParseInt(s, 10, 64)
		}
		if to-limit*size < now-10_000*size {
			return reply(400, `{"label":"INVALID_PARAM_VALUE","message":"Candlestick too long ago. Maximum 10000 points ago are allowed"}`), nil
		}
		var rows []string
		last := (to-shift)/size*size + shift
		for s := last - (limit-1)*size; s <= last; s += size {
			if perp {
				rows = append(rows, fmt.Sprintf(`{"t":%d,"o":"10","h":"12","l":"9","c":"10","sum":"100","v":1}`, s))
			} else {
				rows = append(rows, fmt.Sprintf(`["%d","100","10","12","9","10","10","true"]`, s))
			}
		}
		return reply(200, "["+strings.Join(rows, ",")+"]"), nil
	})}
}

// Weeks open on Monday and months on the 1st, the perpetuals' too, whose
// 7d and 30d bars at Gate open on Thursdays and every thirty days.
func TestGateWeeksAndMonthsFollowTheCalendar(t *testing.T) {
	g := Gate{HTTP: gateCandles(t), Perp: true}
	weeks, err := g.Klines(context.Background(), "GATE:BTC_USDT.P", "1w", 0, 5)
	if err != nil || len(weeks) != 5 {
		t.Fatalf("%d weeks, %v", len(weeks), err)
	}
	for _, b := range weeks {
		if d := time.UnixMilli(b.T).UTC(); d.Weekday() != time.Monday {
			t.Errorf("a week opens on %s", d)
		}
	}
	months, err := g.Klines(context.Background(), "GATE:BTC_USDT.P", "1M", 0, 5)
	if err != nil || len(months) != 5 {
		t.Fatalf("%d months, %v", len(months), err)
	}
	for i, b := range months {
		d := time.UnixMilli(b.T).UTC()
		if d.Day() != 1 || i > 0 && !time.UnixMilli(months[i-1].T).UTC().AddDate(0, 1, 0).Equal(d) {
			t.Errorf("a month opens on %s", d)
		}
	}
}

// Gate keeps 10000 bars of a length. Scrolled back to there, a chart gets
// what is left and then nothing, not an error it would ask again after.
func TestGateHistoryEnds(t *testing.T) {
	for _, id := range []string{"GATE:BTC_USDT", "GATE:BTC_USDT.P"} {
		g := Gate{HTTP: gateCandles(t), Perp: IsPerp(id)}
		for _, iv := range []string{"1m", "3m"} { // Gate's own, and made of them
			end, pages, total := int64(0), 0, 0
			for ; pages < 20; pages++ {
				bars, err := g.Klines(context.Background(), id, iv, end, 1000)
				if err != nil {
					t.Fatalf("%s %s: page %d: %v", id, iv, pages, err)
				}
				total += len(bars)
				if len(bars) < 1000 {
					break
				}
				end = bars[0].T - 1
			}
			if want := map[string]int{"1m": 9900, "3m": 3300}[iv]; pages == 20 || total < want {
				t.Errorf("%s %s: %d bars in %d pages, want over %d and an end", id, iv, total, pages, want)
			}
		}
	}
}

// gateServer is a Gate websocket: each message of a client's goes to answer,
// and what it returns back to the client.
func gateServer(t *testing.T, answer func(msg string) []string) Gate {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			_, msg, err := c.Read(r.Context())
			if err != nil {
				return
			}
			for _, s := range answer(string(msg)) {
				if c.Write(r.Context(), websocket.MessageText, []byte(s)) != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return Gate{HTTP: srv.Client(), ws: "ws" + strings.TrimPrefix(srv.URL, "http")}
}

// A watched pair Gate has delisted does not take the others' quotes with it:
// Gate refuses that subscription alone.
func TestGateWatchOutlivesADelistedPair(t *testing.T) {
	g := gateServer(t, func(msg string) []string {
		if strings.Contains(msg, "GONE_USDT") {
			return []string{`{"channel":"spot.tickers","event":"subscribe","payload":["GONE_USDT"],"error":{"code":2,"message":"unknown currency pair: GONE_USDT"},"result":{"status":"fail"}}`}
		}
		return []string{`{"channel":"spot.tickers","event":"update","result":{"currency_pair":"BTC_USDT","last":"47194","change_percentage":"3.9","quote_volume":"100"}}`}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []string
	err := g.Watch(ctx, []string{"GATE:GONE_USDT", "GATE:BTC_USDT"}, func(tk Ticker) {
		got = append(got, tk.Symbol)
		cancel()
	})
	if !slices.Equal(got, []string{"GATE:BTC_USDT"}) {
		t.Fatalf("quotes of %v, %v", got, err)
	}
}

// Gate closes a connection a minute after its last message, and a quiet pair
// sends none: OpenBar pings, on the spot's channel and the perpetuals'.
func TestGateStreamsPing(t *testing.T) {
	old := pingEvery
	pingEvery = 10 * time.Millisecond
	t.Cleanup(func() { pingEvery = old })
	for _, perp := range []bool{false, true} {
		pinged := make(chan string, 100)
		g := gateServer(t, func(msg string) []string {
			if strings.Contains(msg, "ping") {
				pinged <- msg
			}
			return nil
		})
		g.Perp = perp
		want := map[bool]string{false: "spot.ping", true: "futures.ping"}[perp]
		for name, run := range map[string]func(context.Context) error{
			"stream": func(ctx context.Context) error {
				return g.Stream(ctx, g.id("BTC_USDT"), "1m", func(Bar, bool, int64) {})
			},
			"watch": func(ctx context.Context) error {
				return g.Watch(ctx, []string{g.id("BTC_USDT")}, func(Ticker) {})
			},
			"trades": func(ctx context.Context) error {
				return g.StreamTrades(ctx, g.id("BTC_USDT"), func(Trade) {})
			},
		} {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			done := make(chan error, 1)
			go func() { done <- run(ctx) }()
			select {
			case msg := <-pinged:
				if !strings.Contains(msg, want) {
					t.Errorf("%s pinged %s, want %s", name, msg, want)
				}
			case <-ctx.Done():
				t.Errorf("%s of perp %v sent no ping", name, perp)
			}
			cancel()
			<-done
			for len(pinged) > 0 {
				<-pinged
			}
		}
	}
}
