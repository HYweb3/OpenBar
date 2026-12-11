package market

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func hyperliquidSpotFake(t *testing.T, asked *[]string) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		*asked = append(*asked, string(body))
		var req struct {
			Type string `json:"type"`
			Req  struct {
				Coin string `json:"coin"`
			} `json:"req"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request %s: %v", body, err)
		}
		reply := ""
		switch req.Type {
		case "spotMeta":
			reply = `{"tokens":[{"name":"USDC","index":0,"szDecimals":8},{"name":"PURR","index":1,"szDecimals":0}],"universe":[{"name":"PURR/USDC","index":0,"tokens":[1,0],"isCanonical":true}]}`
		case "spotMetaAndAssetCtxs":
			reply = `[{"universe":[{"name":"PURR/USDC","index":0,"tokens":[1,0],"isCanonical":true},{"name":"@1","index":1,"tokens":[2,0]}]},
			         [{"prevDayPx":"0.059228","markPx":"0.054604","midPx":"0.054558","dayNtlVlm":"662484"},{"prevDayPx":"6","markPx":"6","midPx":"6","dayNtlVlm":"10"}]]`
		case "candleSnapshot":
			if req.Req.Coin != "PURR/USDC" {
				t.Errorf("spot candle coin = %q", req.Req.Coin)
			}
			reply = `[{"t":1796961600000,"T":1796965199999,"s":"PURR/USDC","i":"1h","o":"0.05","c":"0.055","h":"0.06","l":"0.049","v":"100"}]`
		default:
			t.Errorf("unexpected info type %v", req.Type)
			reply = `null`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}, Request: r}, nil
	})}
}

func TestHyperliquidSpotFeed(t *testing.T) {
	var asked []string
	ex, ok := ExchangeOf("HYPERLIQUID:PURRUSDC")
	if !ok || ex.Name != "Hyperliquid" {
		t.Fatalf("spot exchange = %+v %v", ex, ok)
	}
	feed := ex.Feed(hyperliquidSpotFake(t, &asked), "HYPERLIQUID:PURRUSDC")
	h, ok := feed.(Hyperliquid)
	if !ok || !h.Spot {
		t.Fatalf("spot feed = %T %+v", feed, feed)
	}
	if got := h.code("HYPERLIQUID:PURRUSDC"); got != "PURR/USDC" {
		t.Fatalf("wire coin = %q", got)
	}
	if got := h.id("PURR/USDC"); got != "HYPERLIQUID:PURRUSDC" {
		t.Fatalf("market id = %q", got)
	}
	syms, err := h.Symbols(context.Background())
	if err != nil || len(syms) != 1 {
		t.Fatalf("spot symbols: %v %+v", err, syms)
	}
	if s := syms[0]; s.Name != "HYPERLIQUID:PURRUSDC" || s.Base != "PURR" || s.Quote != "USDC" || s.Tick <= 0 {
		t.Fatalf("spot symbol = %+v", s)
	}
	tickers, err := h.Tickers(context.Background())
	if err != nil || len(tickers) != 1 || tickers[0].Symbol != "HYPERLIQUID:PURRUSDC" {
		t.Fatalf("spot tickers: %v %+v", err, tickers)
	}
	bars, err := h.Klines(context.Background(), "HYPERLIQUID:PURRUSDC", "1h", 0, 5)
	if err != nil || len(bars) != 1 || bars[0].C <= 0 {
		t.Fatalf("spot klines: %v %+v", err, bars)
	}
	if _, err := h.Funding(context.Background(), "HYPERLIQUID:PURRUSDC"); err == nil {
		t.Fatal("spot feed must not report funding")
	}
}
