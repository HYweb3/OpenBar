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

func goldBook(h *http.Client) (float64, float64) {
	b, _ := json.Marshal(map[string]any{"type": "l2Book", "coin": "xyz:GOLD"})
	resp, e := h.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(b))
	if e != nil {
		return 0, 0
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var m struct {
		Levels [][]struct {
			Px string `json:"px"`
		} `json:"levels"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Levels) < 2 || len(m.Levels[0]) == 0 || len(m.Levels[1]) == 0 {
		return 0, 0
	}
	bid, _ := strconv.ParseFloat(m.Levels[0][0].Px, 64)
	ask, _ := strconv.ParseFloat(m.Levels[1][0].Px, 64)
	return bid, ask
}

// Determine xyz:GOLD's minimum valid size and whether the market is halted.
// Far-from-market limit buys; accepted orders are cancelled immediately.
func TestHIP3GoldProbe(t *testing.T) {
	if os.Getenv("LIVE_HIP3_GOLD_PROBE") != "1" {
		t.Skip("set LIVE_HIP3_GOLD_PROBE=1")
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
	sym := "xyz:GOLDUSDC"
	bid, _ := goldBook(h)
	if bid <= 0 {
		t.Fatal("no GOLD book")
	}
	px := strconv.FormatFloat(bid*0.9, 'f', 1, 64) // 10% below bid, never fills
	t.Logf("GOLD bid=%.1f probe_px=%s", bid, px)

	for i, sz := range []string{"0.05", "0.1", "0.2", "0.5", "1"} {
		cid := "hip3g" + string(rune('a'+i))
		o, err := client.Place(ctx, trading.OrderRequest{Symbol: sym, Side: "buy", Type: "limit", Amount: sz, Price: px, ClientID: cid})
		if err != nil {
			t.Logf("GOLD size=%s -> REJECT: %v", sz, err)
			continue
		}
		t.Logf("GOLD size=%s -> ACCEPT id=%s", sz, o.ID)
		if e := client.Cancel(ctx, o); e != nil {
			t.Logf("GOLD size=%s cancel failed: %v", sz, e)
		} else {
			t.Logf("GOLD size=%s cancelled OK", sz)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
