package market

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGateOrderFlowFields(t *testing.T) {
	const symbol = "GATE:TEST_USDT.P"
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/v4/futures/usdt/contracts/TEST_USDT":
			body = `{"quanto_multiplier":"0.01"}`
		case "/api/v4/futures/usdt/tickers":
			if r.Header.Get("X-Gate-Size-Decimal") != "1" {
				t.Error("missing decimal size header")
			}
			body = `[{"cur_time":1798267200000,"total_size":"501.5","quanto_multiplier":"0.01","mark_price":"100"}]`
		case "/api/v4/futures/usdt/contract_stats":
			if got := r.URL.Query().Get("to"); got != "1798266900" {
				t.Errorf("history end = %s", got)
			}
			body = `[{"time":1798267200,"open_interest":"500"},{"time":1798266900,"open_interest":400,"open_interest_usd":"400","long_taker_size":"30","short_taker_size":10}]`
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			body = "null"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	g := Gate{HTTP: client, Perp: true}
	ctx := context.Background()
	oi, err := g.OpenInterest(ctx, symbol)
	if err != nil || math.Abs(oi.OI-5.015) > 1e-9 || oi.T != 1798267200000 {
		t.Fatalf("ticker OI: %+v, %v", oi, err)
	}
	// The period opening at 1798266900 ends, its open interest taken, at 1798267200.
	hist, err := g.OpenInterestHist(ctx, symbol, "5m", 1798267200000, 2)
	if err != nil || len(hist) != 1 || hist[0].T != 1798267200000 || hist[0].OI != 4 || hist[0].TakerBuyShare == nil || *hist[0].TakerBuyShare != 0.75 {
		t.Fatalf("history: %+v, %v", hist, err)
	}

	fut := `[{"id":123,"create_time_ms":1798267694.505,"contract":"TEST_USDT","size":"-2.5","price":"100"},{"id":122,"create_time_us":1798267694000000,"contract":"TEST_USDT","size":1,"price":"100"}]`
	trades, err := gateTrades([]byte(fut), true, "TEST_USDT", 0.01)
	if err != nil || len(trades) != 2 || !trades[0].Buy || trades[1] != (Trade{ID: 123, T: 1798267694505, Price: 100, Qty: 0.025}) {
		t.Fatalf("trades: %+v, %v", trades, err)
	}
	spot := `{"id":"10","create_time_ms":"1798267694505.667","currency_pair":"TEST_USDT","side":"buy","amount":"0.20","price":"100"}`
	trades, err = gateTrades([]byte(spot), false, "TEST_USDT", 1)
	if err != nil || len(trades) != 1 || trades[0] != (Trade{ID: 10, T: 1798267694505, Price: 100, Qty: 0.20, Buy: true}) {
		t.Fatalf("spot stream: %+v, %v", trades, err)
	}
	orders := `[{"contract":"TEST_USDT","order_size":"-20","fill_price":"100","time":1798267694},{"contract":"TEST_USDT","order_size":"-20","fill_price":"100","time":1798267694},{"contract":"TEST_USDT","order_size":"10","fill_price":"101","time":1798267694}]`
	liq, err := gateForceOrders([]byte(orders), symbol, 0.01)
	if err != nil || len(liq) != 3 || !liq[0].Sell || liq[0].Qty != 0.20 || liq[0].ID == liq[1].ID || liq[2].Sell {
		t.Fatalf("liquidations: %+v, %v", liq, err)
	}
}

// The newest row may be of the period still open: its open interest is not the
// one the period will end with.
func TestGateOpenInterestLeavesTheOpenPeriodOut(t *testing.T) {
	open := time.Now().Unix() / 86400 * 86400
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body := `{"quanto_multiplier":"1"}`
		if strings.HasSuffix(r.URL.Path, "/contract_stats") {
			body = fmt.Sprintf(`[{"time":%d,"open_interest":"5"},{"time":%d,"open_interest":"6"},{"time":%d,"open_interest":"7"}]`, open-2*86400, open-86400, open)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	hist, err := (Gate{HTTP: client, Perp: true}).OpenInterestHist(context.Background(), "GATE:OPEN_USDT.P", "1d", 0, 1)
	if err != nil || len(hist) != 1 || hist[0].OI != 6 || hist[0].T != open*1000 {
		t.Fatalf("history %+v, %v", hist, err)
	}
}

func TestGateTradesByTime(t *testing.T) {
	const start int64 = 1798267694000
	var asked url.Values
	status, body := 200, ""
	mock := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		text := body
		if strings.Contains(r.URL.Path, "/contracts/") {
			text = `{"quanto_multiplier":"1"}`
		} else {
			asked = r.URL.Query()
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(text)), Header: http.Header{}, Request: r}, nil
	})}
	ctx := context.Background()
	spot := Gate{HTTP: mock}

	body = `[{"id":"12","create_time_ms":"1798267695600.0","currency_pair":"TEST_USDT","side":"buy","amount":"1","price":"100"},{"id":"11","create_time_ms":"1798267695000.0","currency_pair":"TEST_USDT","side":"sell","amount":"2","price":"100"},{"id":"10","create_time_ms":"1798267694505.1","currency_pair":"TEST_USDT","side":"buy","amount":"1","price":"100"}]`
	rows, more, err := spot.TradesByTime(ctx, "GATE:TEST_USDT", start, start+1500, 2000)
	if err != nil || more || len(rows) != 2 || rows[0].ID != 10 || rows[1].ID != 11 {
		t.Fatalf("trade window: %+v, more %v, %v", rows, more, err)
	}
	if asked.Get("from") != "1798267694" || asked.Get("to") != "1798267696" || asked.Get("page") != "3" {
		t.Fatalf("spot asked %v", asked)
	}

	body = "[" + strings.Repeat("{},", tradePage-1) + "{}]"
	perp := Gate{HTTP: mock, Perp: true}
	if _, more, err = perp.TradesByTime(ctx, "GATE:PAGES_USDT.P", start, start+1000, 2000); err != nil || !more || asked.Get("offset") != "2000" {
		t.Fatalf("a full page: more %v, asked %v, %v", more, asked, err)
	}

	status, body = 400, `{"label":"INVALID_PARAM_VALUE","message":"from time exceeds 180-day limit"}`
	if _, _, err = spot.TradesByTime(ctx, "GATE:TEST_USDT", 1000, 2000, 0); !errors.Is(err, ErrTradeHistoryUnavailable) {
		t.Fatalf("before Gate's history: %v", err)
	}
}

// A dropped stream ends, so that the trades it missed are asked for, rather
// than going on by polling from the newest.
func TestGateDroppedSpotStreamEnds(t *testing.T) {
	g := gateServer(t, func(string) []string {
		return []string{`{"channel":"spot.trades","event":"update","result":{"id":10,"create_time_ms":"1798267694505.6","currency_pair":"BTC_USDT","side":"buy","amount":"1","price":"100"}}`,
			`{"channel":"spot.trades","event":"update","error":{"code":1,"message":"closing"}}`}
	})
	server := g.ws
	g.ws = ""
	polled := false
	g.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/v4/spot/trades" {
			polled = true
			return nil, errors.New("no polling")
		}
		u, _ := url.Parse(strings.Replace(server, "ws://", "http://", 1))
		r.URL = u
		return http.DefaultTransport.RoundTrip(r)
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []Trade
	err := g.StreamTrades(ctx, "GATE:BTC_USDT", func(v Trade) { got = append(got, v) })
	if err == nil || len(got) != 1 || polled {
		t.Fatalf("got %+v, polled %v, %v", got, polled, err)
	}
}

func TestGateOrderFlowLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, sym := range []string{"GATE:BTC_USDT", "GATE:BTC_USDT.P"} {
		t.Run(sym, func(t *testing.T) {
			g := Gate{HTTP: client, Perp: IsPerp(sym)}
			ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			before, err := g.tradePage(ctx, sym, 0, false)
			if err != nil || len(before) < 10 {
				t.Fatalf("trade history: %d, %v", len(before), err)
			}
			id := before[len(before)/2].ID
			left, err := g.TradesBefore(ctx, sym, id)
			if err != nil || len(left) < 10 || left[len(left)-1].ID >= id {
				t.Fatalf("trades before %d: %d, %v", id, len(left), err)
			}
			right, err := g.TradesFrom(ctx, sym, id)
			if err != nil || len(right) < 10 || right[0].ID != id {
				t.Fatalf("trades from %d: %d, %v", id, len(right), err)
			}
			if g.Perp {
				oi, err := g.OpenInterest(ctx, sym)
				if err != nil || oi.OI <= 0 {
					t.Fatalf("OI: %+v, %v", oi, err)
				}
				hist, err := g.OpenInterestHist(ctx, sym, "5m", 0, 289)
				if err != nil || len(hist) < 288 {
					t.Fatalf("24h OI: %d, %v", len(hist), err)
				}
				body, err := g.derivRequest(ctx, "/liq_orders?contract=BTC_USDT&limit=10")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := gateForceOrders(body, sym, 0.0001); err != nil {
					t.Fatal(err)
				}
			}
			var streamed Trade
			err = g.StreamTrades(ctx, sym, func(v Trade) { streamed = v; stop() })
			if streamed.ID == 0 || streamed.Qty <= 0 {
				t.Fatalf("trade stream: %+v, %v", streamed, err)
			}
		})
	}
}
