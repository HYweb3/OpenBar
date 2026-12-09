package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeTrades serves aggTrades at path from ids 1..last, ten ms apart,
// even ids sold into the bid (m true), and on any other path a stream of one
// trade event.
func fakeTrades(t *testing.T, path string, last int64) (base, ws string, asked func() []string) {
	var mu sync.Mutex
	var log []string
	note := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, s)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			note(r.URL.RawQuery)
			from, _ := strconv.ParseInt(r.URL.Query().Get("fromId"), 10, 64)
			var rows []string
			for id := max(from, 1); id <= last && len(rows) < 1000; id++ {
				rows = append(rows, fmt.Sprintf(`{"a":%d,"p":"100.5","q":"2","f":1,"l":1,"T":%d,"m":%v,"M":true}`, id, id*10, id%2 == 0))
			}
			fmt.Fprint(w, "["+strings.Join(rows, ",")+"]")
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		note(r.URL.Path)
		c.Write(r.Context(), websocket.MessageText, []byte(`{"e":"aggTrade","E":9,"s":"BTCUSDT","a":7,"p":"90000.1","q":"0.25","f":1,"l":2,"T":8,"m":false,"M":true}`))
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, "ws" + strings.TrimPrefix(srv.URL, "http"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), log...)
	}
}

type tradeSource interface {
	TradesBefore(ctx context.Context, symbol string, beforeID int64) ([]Trade, error)
	TradesFrom(ctx context.Context, symbol string, fromID int64) ([]Trade, error)
	StreamTrades(ctx context.Context, symbol string, fn func(Trade)) error
}

func TestTrades(t *testing.T) {
	for _, tc := range []struct {
		name, rest, stream, symbol string
		feed                       func(base, ws string) tradeSource
	}{
		{"spot", "/api/v3/aggTrades", "/ws/btcusdt@aggTrade", "BTCUSDT", func(base, ws string) tradeSource { return Binance{Base: base, WS: ws} }},
		{"perp", "/fapi/v1/aggTrades", "/market/ws/btcusdt@aggTrade", "BTCUSDT.P", func(base, ws string) tradeSource { return Perp{Base: base, WS: ws} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, ws, asked := fakeTrades(t, tc.rest, 5000)
			f := tc.feed(base, ws)
			ctx := context.Background()

			got, err := f.TradesBefore(ctx, tc.symbol, 3000)
			if err != nil || len(got) != 1000 || got[0].ID != 2000 || got[999].ID != 2999 {
				t.Fatalf("before 3000: %d trades, %v", len(got), err)
			}
			if q := asked()[0]; q != "fromId=2000&limit=1000&symbol=BTCUSDT" {
				t.Fatalf("asked %s", q)
			}
			// The taker sold into the bid when m is true.
			if tr := got[0]; tr != (Trade{ID: 2000, T: 20000, Price: 100.5, Qty: 2, Buy: false}) || !got[1].Buy {
				t.Fatalf("trades %+v %+v", got[0], got[1])
			}

			got, err = f.TradesBefore(ctx, tc.symbol, 300)
			if q := asked()[1]; err != nil || len(got) != 299 || got[0].ID != 1 || !strings.HasPrefix(q, "fromId=0&") {
				t.Fatalf("before 300: %d trades, asked %s, %v", len(got), q, err)
			}

			got, err = f.TradesFrom(ctx, tc.symbol, 4500)
			if err != nil || len(got) != 501 || got[0].ID != 4500 || got[500].ID != 5000 {
				t.Fatalf("from 4500: %d trades, %v", len(got), err)
			}

			sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			var tr Trade
			f.StreamTrades(sctx, tc.symbol, func(x Trade) { tr = x; cancel() })
			log := asked()
			if tr != (Trade{ID: 7, T: 8, Price: 90000.1, Qty: 0.25, Buy: true}) || log[len(log)-1] != tc.stream {
				t.Fatalf("streamed %+v on %s", tr, log[len(log)-1])
			}
		})
	}
}
