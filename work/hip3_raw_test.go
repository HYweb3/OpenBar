//go:build hip3probe

package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"bytes"
	"candle/market"
	"candle/trading"
	"encoding/json"
	"io"
)

func goldBookFor(h *http.Client, coin string) (float64, float64) {
	b, _ := json.Marshal(map[string]any{"type": "l2Book", "coin": coin})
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
	b0, _ := strconv.ParseFloat(m.Levels[0][0].Px, 64)
	a0, _ := strconv.ParseFloat(m.Levels[1][0].Px, 64)
	return b0, a0
}

// Raw place debug: a crossing buy is submitted and we print the exact venue
// response fields, then immediately read back positions/fills/orders. Uses a
// normal small HIP-3 size on a tradable market, then closes any fill.
func TestHIP3RawPlace(t *testing.T) {
	if os.Getenv("LIVE_HIP3_RAW") != "1" {
		t.Skip("set LIVE_HIP3_RAW=1")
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
	sym := "xyz:TSLAUSDC"

	bid, _ := goldBookFor(h, "xyz:TSLA")
	ask := bid + 0.1
	px := strconv.FormatFloat(ask+0.5, 'f', 2, 64)
	cid := "hip3raw001"
	o, err := client.Place(ctx, trading.OrderRequest{Symbol: sym, Side: "buy", Type: "limit", Amount: "0.03", Price: px, ClientID: cid})
	t.Logf("PLACE o=%+v err=%v", o, err)
	time.Sleep(3 * time.Second)
	pos, e := client.Positions(ctx, sym)
	t.Logf("POS err=%v n=%d %+v", e, len(pos), pos)
	hist, e := client.Orders(ctx, sym, true)
	t.Logf("HIST err=%v n=%d", e, len(hist))
	for _, x := range hist {
		t.Logf("  HIST cid=%s coin=%s side=%s filled=%s avg=%s", x.ClientID, x.Symbol, x.Side, x.Filled, x.AvgPrice)
	}
	// close any position
	for _, p := range pos {
		c, e := client.Close(ctx, p)
		t.Logf("CLOSE o=%+v err=%v", c, e)
	}
}
