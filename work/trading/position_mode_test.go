package trading

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestBinanceOrderSideFollowsAccountMode(t *testing.T) {
	cases := []struct {
		dual       bool
		side       string
		reduceOnly bool
		input      string
		want       string
	}{
		{true, "buy", false, "net", "long"},
		{true, "sell", false, "net", "short"},
		{true, "sell", true, "net", "long"},
		{true, "buy", true, "net", "short"},
		{true, "buy", false, "long", "long"},
		{false, "buy", false, "long", "both"},
		{false, "sell", false, "short", "both"},
	}
	for _, tc := range cases {
		name := "one-way"
		if tc.dual {
			name = "hedge"
		}
		t.Run(name+"/"+tc.side+"/reduce="+strconv.FormatBool(tc.reduceOnly)+"/input="+tc.input, func(t *testing.T) {
			c := wireClient(t, Binance, Perpetual, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "positionSide/dual") {
					return wireResponse(`{"dualSidePosition":` + strconv.FormatBool(tc.dual) + `}`), nil
				}
				t.Fatalf("unexpected request %s", r.URL.Path)
				return nil, nil
			})
			got := c.binanceOrderSide(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: tc.side, PositionSide: tc.input, ReduceOnly: tc.reduceOnly})
			if got != tc.want {
				t.Fatalf("positionSide = %q want %q", got, tc.want)
			}
		})
	}
}

func TestBinancePlaceSendsResolvedPositionSide(t *testing.T) {
	c := wireClient(t, Binance, Perpetual, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "positionSide/dual") {
			return wireResponse(`{"dualSidePosition":true}`), nil
		}
		if strings.HasSuffix(r.URL.Path, "symbolConfig") {
			return wireResponse(`[{"symbol":"BTCUSDT","marginType":"CROSSED"}]`), nil
		}
		if strings.HasSuffix(r.URL.Path, "/order") {
			if got := r.URL.Query().Get("positionSide"); got != "LONG" {
				t.Fatalf("positionSide = %q want LONG", got)
			}
			return wireResponse(`{"orderId":1,"clientOrderId":"c1"}`), nil
		}
		t.Fatalf("unexpected request %s", r.URL.Path)
		return nil, nil
	})
	_, e := c.Place(context.Background(), OrderRequest{Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.001", PositionSide: "net", MarginMode: "cross", ClientID: "c1"})
	if e != nil {
		t.Fatal(e)
	}
}

func TestPositionModeParsesExchangeConfig(t *testing.T) {
	c := wireClient(t, OKX, Perpetual, func(r *http.Request) (*http.Response, error) {
		return wireResponse(envelope(OKX, `[{"posMode":"long_short_mode"}]`)), nil
	})
	if got, e := c.PositionMode(context.Background()); e != nil || got != "hedge" {
		t.Fatalf("OKX mode = %q err = %v", got, e)
	}
	c = wireClient(t, Bitget, Perpetual, func(r *http.Request) (*http.Response, error) {
		return wireResponse(envelope(Bitget, `{"posMode":"one_way_mode"}`)), nil
	})
	if got, e := c.PositionMode(context.Background()); e != nil || got != "net" {
		t.Fatalf("Bitget mode = %q err = %v", got, e)
	}
}
