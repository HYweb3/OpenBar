package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeDerivs is Binance's open interest and funding, as it answered on
// 2026-12-09.
func fakeDerivs(t *testing.T) Perp {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/fapi/v1/openInterest":
			fmt.Fprintf(w, `{"symbol":%q,"openInterest":"111435.599","time":1796824254037}`, q.Get("symbol"))
		case "/futures/data/openInterestHist":
			if q.Get("symbol") != "BTCUSDT" || q.Get("period") != "5m" || q.Get("limit") != "2" || q.Get("endTime") != "1796823900000" {
				http.Error(w, r.URL.RawQuery, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `[{"symbol":"BTCUSDT","sumOpenInterest":"111557.72900000","sumOpenInterestValue":"5548368274.90660000","CMCCirculatingSupply":"20119925.00000000","timestamp":1796823600000},
				{"symbol":"BTCUSDT","sumOpenInterest":"111398.13900000","sumOpenInterestValue":"5535026369.13946500","timestamp":1796823900000}]`)
		case "/fapi/v1/fundingInfo":
			fmt.Fprint(w, `[{"symbol":"GTCUSDT","adjustedFundingRateCap":"0.02000000","adjustedFundingRateFloor":"-0.02000000","fundingIntervalHours":4,"disclaimer":false,"updateTime":1791950460152}]`)
		case "/fapi/v1/premiumIndex":
			fmt.Fprint(w, `{"symbol":"BTCUSDT","markPrice":"49772.29666667","indexPrice":"49785.37434783","estimatedSettlePrice":"49716.42974118","lastFundingRate":"0.00003620","interestRate":"0.00010000","nextFundingTime":1796832000000,"time":1796824263000}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return Perp{HTTP: srv.Client(), Base: srv.URL}
}

func TestPerpOpenInterestAndFunding(t *testing.T) {
	p, ctx := fakeDerivs(t), context.Background()
	oi, err := p.OpenInterest(ctx, "BTCUSDT.P")
	if err != nil || oi != (OpenInterest{T: 1796824254037, OI: 111435.599}) {
		t.Fatalf("open interest: %+v, %v", oi, err)
	}
	h, err := p.OpenInterestHist(ctx, "BTCUSDT.P", "5m", 1796823900000, 2)
	if err != nil || len(h) != 2 || h[0] != (OpenInterest{T: 1796823600000, OI: 111557.729, Value: 5548368274.9066}) || h[1].T != 1796823900000 {
		t.Fatalf("history: %+v, %v", h, err)
	}
	for sym, want := range map[string]float64{"GTCUSDT.P": 4, "BTCUSDT.P": 8} {
		if hours, err := p.FundingHours(ctx, sym); err != nil || hours != want {
			t.Errorf("%s funding hours: %v, %v", sym, hours, err)
		}
	}
	f, err := p.Funding(ctx, "BTCUSDT.P")
	if err != nil || f.Index != 49785.37434783 || f.Mark != 49772.29666667 || f.Rate != 0.0000362 {
		t.Fatalf("funding: %+v, %v", f, err)
	}
}

// A liquidation, as order-flow-screener's __tests__/derivatives.test.ts has
// it: a forced SELL is a long's.
func TestPerpForceOrders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/market/ws/btcusdt@forceOrder" {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.Write(r.Context(), websocket.MessageText, []byte(`{"e":"forceOrder","E":1,"o":{"s":"BTCUSDT","S":"SELL","o":"LIMIT","f":"IOC","q":"0.5","p":"49000","ap":"49100","X":"FILLED","l":"0.5","z":"0.5","T":1700000000000}}`))
		c.Write(r.Context(), websocket.MessageText, []byte(`{"e":"forceOrder","E":2,"o":{"s":"BTCUSDT","S":"BUY","o":"LIMIT","f":"IOC","q":"2","p":"50000","ap":"0","X":"FILLED","l":"2","z":"0","T":1700000001000}}`))
		<-r.Context().Done()
	}))
	defer srv.Close()
	p := Perp{HTTP: srv.Client(), WS: "ws" + strings.TrimPrefix(srv.URL, "http")}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []ForceOrder
	err := p.StreamForceOrders(ctx, "BTCUSDT.P", func(o ForceOrder) {
		if got = append(got, o); len(got) == 2 {
			cancel()
		}
	})
	want := []ForceOrder{{Symbol: "BTCUSDT.P", T: 1700000000000, Sell: true, Price: 49100, Qty: 0.5}, {Symbol: "BTCUSDT.P", T: 1700000001000, Price: 50000, Qty: 2}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
