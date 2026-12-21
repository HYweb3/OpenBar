//go:build hip3probe

package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

// Non-filling probe: far-from-market limit buys at various sizes to learn the
// HIP-3 size rule. Any accepted order is immediately cancelled. No fills.
func TestHIP3SizeProbe(t *testing.T) {
	if os.Getenv("LIVE_HIP3_SIZE_PROBE") != "1" {
		t.Skip("set LIVE_HIP3_SIZE_PROBE=1")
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

	sizes := []string{"0.0001", "0.001", "0.01", "0.1", "1", "2", "3"}
	for i, sz := range sizes {
		cid := "hip3szprobe" + string(rune('a'+i))
		o, err := client.Place(ctx, trading.OrderRequest{Symbol: sym, Side: "buy", Type: "limit", Amount: sz, Price: "3000", ClientID: cid})
		if err != nil {
			t.Logf("SIZE %s -> REJECT: %v", sz, err)
			continue
		}
		t.Logf("SIZE %s -> ACCEPT id=%s amt=%s px=%s", sz, o.ID, o.Amount, o.Price)
		// cancel the non-filling probe order
		if e := client.Cancel(ctx, o); e != nil {
			t.Logf("SIZE %s cancel failed: %v", sz, e)
		} else {
			t.Logf("SIZE %s cancelled", sz)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
