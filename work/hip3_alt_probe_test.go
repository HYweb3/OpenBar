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

	"candle/market"
	"candle/trading"
)

// Try near-market (but non-taker) limit buys on other xyz dex assets with
// notional safely above $10 using the LIMIT price for sizing. Confirms the
// HIP-3 order path end-to-end on a market that is actually open.
func TestHIP3AltProbe(t *testing.T) {
	if os.Getenv("LIVE_HIP3_ALT_PROBE") != "1" {
		t.Skip("set LIVE_HIP3_ALT_PROBE=1")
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

	tests := []struct{ sym, wire string }{
		{"xyz:TSLAUSDC", "xyz:TSLA"},
		{"xyz:XYZ100USDC", "xyz:XYZ100"},
		{"xyz:NVDAUSDC", "xyz:NVDA"},
		{"xyz:AAPLUSDC", "xyz:AAPL"},
		{"xyz:XYZ100USDC", "xyz:XYZ100"},
	}
	seen := map[string]bool{}
	for i, tc := range tests {
		if seen[tc.wire] {
			continue
		}
		seen[tc.wire] = true
		mid := probeMid(h, tc.wire)
		if mid <= 0 {
			t.Logf("ALT %s mid unavailable", tc.sym)
			continue
		}
		// price 5% below mid (non-crossing), size = $20/px rounded up
		px := mid * 0.95
		pstr := strconv.FormatFloat(px, 'f', 2, 64)
		sz := 20.0 / px
		sstr := strconv.FormatFloat(sz, 'f', 4, 64)
		cid := "hip3alt" + string(rune('a'+i))
		o, err := client.Place(ctx, trading.OrderRequest{Symbol: tc.sym, Side: "buy", Type: "limit", Amount: sstr, Price: pstr, ClientID: cid})
		if err != nil {
			t.Logf("ALT %s wire=%s px=%s sz=%s -> REJECT: %v", tc.sym, tc.wire, pstr, sstr, err)
			continue
		}
		t.Logf("ALT %s wire=%s px=%s sz=%s -> ACCEPT id=%s (non-filling)", tc.sym, tc.wire, pstr, sstr, o.ID)
		if e := client.Cancel(ctx, o); e != nil {
			t.Logf("ALT %s cancel failed: %v", tc.sym, e)
		} else {
			t.Logf("ALT %s cancelled OK", tc.sym)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
