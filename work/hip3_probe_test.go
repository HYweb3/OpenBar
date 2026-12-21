//go:build hip3probe

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

// Read-only probe for the HIP-3 (xyz:GOLD) Hyperliquid account. No orders are
// placed. Verifies credentials can read balances, the HIP-3 universe resolves,
// mid/book are available and there is no leftover position/open order.
func hip3Info(h *http.Client, req map[string]any) (map[string]any, error) {
	b, _ := json.Marshal(req)
	resp, err := h.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("info status %d: %s", resp.StatusCode, string(raw))
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("info json: %v; body=%s", err, string(raw))
	}
	return m, nil
}

func TestHIP3Probe(t *testing.T) {
	if os.Getenv("LIVE_HIP3") != "1" {
		t.Skip("set LIVE_HIP3=1")
	}
	base, _ := os.UserConfigDir()
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Hyperliquid && strings.EqualFold(c.Name, "hyper1") {
			cfg = c
			break
		}
	}
	if cfg.APIKey == "" {
		t.Fatal("hyper1 account not found")
	}
	t.Logf("ACCOUNT name=%s id=%s exchange=%s market=%s keyPrefix=%s", cfg.Name, cfg.ID, cfg.Exchange, cfg.Market, cfg.APIKey[:6])

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 25 * time.Second}

	// Public metadata for the HIP-3 builder dex.
	meta, err := hip3Info(h, map[string]any{"type": "meta", "dex": "xyz"})
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	if arr, ok := meta["universe"].([]any); ok {
		t.Logf("UNIVERSE xyz count=%d", len(arr))
		for _, u := range arr {
			if m, ok := u.(map[string]any); ok {
				name, _ := m["name"].(string)
				if strings.Contains(strings.ToUpper(name), "GOLD") {
					t.Logf("UNIVERSE coin=%s szDecimals=%v maxLeverage=%v", name, m["szDecimals"], m["maxLeverage"])
				}
			}
		}
	} else {
		t.Fatalf("meta no universe: %+v", meta)
	}

	mids, err := hip3Info(h, map[string]any{"type": "allMids"})
	if err != nil {
		t.Fatalf("allMids: %v", err)
	}
	for _, k := range []string{"xyz:GOLD", "xyz:GOLDUSDC"} {
		if v, ok := mids[k].(string); ok && v != "" {
			t.Logf("MID %s = %s", k, v)
		}
	}

	book, err := hip3Info(h, map[string]any{"type": "l2Book", "coin": "xyz:GOLD"})
	if err != nil {
		t.Fatalf("l2Book: %v", err)
	}
	if lv, ok := book["levels"].([]any); ok && len(lv) >= 2 {
		best := func(i int) string {
			if rows, ok := lv[i].([]any); ok && len(rows) > 0 {
				if r, ok := rows[0].(map[string]any); ok {
					return fmt.Sprintf("px=%v sz=%v", r["px"], r["sz"])
				}
			}
			return "?"
		}
		t.Logf("BOOK bid[0]=%s ask[0]=%s", best(0), best(1))
	}

	client, err := trading.NewClient(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	bals, err := client.Balances(ctx)
	if err != nil {
		t.Fatalf("balances: %v", err)
	}
	for _, b := range bals {
		if b.Free != "0" || b.Total != "0" {
			t.Logf("BALANCE asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
		}
	}

	sym := "xyz:GOLDUSDC"
	pos, err := client.Positions(ctx, sym)
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	t.Logf("POSITIONS count=%d", len(pos))
	for _, p := range pos {
		t.Logf("POS sym=%s side=%s amount=%s entry=%s", p.Symbol, p.Side, p.Amount, p.EntryPrice)
	}

	orders, err := client.Orders(ctx, sym, false)
	if err != nil {
		t.Fatalf("orders: %v", err)
	}
	t.Logf("OPEN_ORDERS count=%d", len(orders))
	for _, o := range orders {
		t.Logf("ORDER cid=%s sym=%s side=%s price=%s amount=%s", o.ClientID, o.Symbol, o.Side, o.Price, o.Amount)
	}
	fmt.Println("HIP3_PROBE_OK")
}
