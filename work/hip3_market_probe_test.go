//go:build hip3probe

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

func probeMid(h *http.Client, coin string) float64 {
	b, _ := json.Marshal(map[string]any{"type": "l2Book", "coin": coin})
	resp, e := h.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(b))
	if e != nil {
		return 0
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var m struct {
		Levels [][]struct {
			Px string `json:"px"`
		} `json:"levels"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Levels) < 2 || len(m.Levels[0]) == 0 || len(m.Levels[1]) == 0 {
		return 0
	}
	bid, _ := strconv.ParseFloat(m.Levels[0][0].Px, 64)
	ask, _ := strconv.ParseFloat(m.Levels[1][0].Px, 64)
	return (bid + ask) / 2
}

// Non-filling probe across several HIP-3 markets plus a main-dex control.
// Far-below-market limit buys sized to ~$12 notional; accepted orders are
// cancelled immediately so nothing fills.
func TestHIP3MarketProbe(t *testing.T) {
	if os.Getenv("LIVE_HIP3_MARKET_PROBE") != "1" {
		t.Skip("set LIVE_HIP3_MARKET_PROBE=1")
	}
	base, _ := os.UserConfigDir()
	cfgs, _ := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Hyperliquid && strings.EqualFold(c.Name, "hyper1") {
			cfg = c
			break
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 25 * time.Second}
	client, _ := trading.NewClient(cfg, h)
	ctx := context.Background()

	tests := []struct {
		sym, wire string
		approx    float64
	}{
		{"xyz:GOLDUSDC", "xyz:GOLD", 12},
		{"xyz:TSLAUSDC", "xyz:TSLA", 12},
		{"xyz:XYZ100USDC", "xyz:XYZ100", 12},
		{"BTCUSDC", "BTC", 12},
	}
	for i, tc := range tests {
		mid := probeMid(h, tc.wire)
		if mid <= 0 {
			t.Logf("MARKET %s wire=%s mid unavailable, skip", tc.sym, tc.wire)
			continue
		}
		px := strconv.FormatFloat(mid*0.5, 'f', 1, 64) // never fills
		sz := strconv.FormatFloat(tc.approx/mid, 'f', 4, 64)
		cid := "hip3mk" + string(rune('a'+i))
		o, err := client.Place(ctx, trading.OrderRequest{Symbol: tc.sym, Side: "buy", Type: "limit", Amount: sz, Price: px, ClientID: cid})
		if err != nil {
			t.Logf("MARKET %s wire=%s size=%s mid=%.2f px=%s -> REJECT: %v", tc.sym, tc.wire, sz, mid, px, err)
			continue
		}
		t.Logf("MARKET %s wire=%s size=%s mid=%.2f px=%s -> ACCEPT id=%s (non-filling)", tc.sym, tc.wire, sz, mid, px, o.ID)
		if e := client.Cancel(ctx, o); e != nil {
			t.Logf("MARKET %s cancel failed: %v", tc.sym, e)
		} else {
			t.Logf("MARKET %s cancelled OK", tc.sym)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
