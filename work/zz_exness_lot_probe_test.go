package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"candle/exness"
	"candle/secret"
	"candle/trading"
)

// LIVE_EXNESS=1 go test . -run TestExnessLotProbe -v
// Prints no credentials; only instrument codes, volumes, prices and contract sizes.
func TestExnessLotProbe(t *testing.T) {
	if os.Getenv("LIVE_EXNESS") != "1" {
		t.Skip("set LIVE_EXNESS=1 to read the local Exness account")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	vault = secret.System(filepath.Join(base, "OpenBar"))
	t.Cleanup(func() { vault = nil })
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range cfgs {
		if cfg.Exchange != trading.Exness {
			continue
		}
		t.Logf("=== ACCOUNT name=%s demo=%v ===", cfg.Name, cfg.Demo)
		cl, err := trading.NewClient(cfg, &http.Client{Timeout: 25 * time.Second})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		orders, err := cl.Orders(ctx, "", true)
		if err != nil {
			t.Logf("history error: %v", err)
			cancel()
			continue
		}
		st := computeRealStats(trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}, orders, 0, 0)
		t.Logf("history orders=%d closed=%d realizedPnL=%.4f", len(orders), len(st.Closed), st.RealizedPnL)
		seen := map[string]bool{}
		for _, o := range orders {
			seen[o.Symbol] = true
			size, ok := trading.ExnessContractSize(o.Symbol)
			t.Logf("ORDER %s %s %s filled=%s lots price=%s state=%s type=%s reduce=%v contract_size=%v(ok=%v)",
				o.Symbol, o.Side, o.ID, o.Filled, o.AvgPrice, o.Status, o.Type, o.ReduceOnly, size, ok)
		}
		for _, tr := range st.Closed {
			t.Logf("CLOSED %s %s qty=%.6f open=%.5f close=%.5f pnl=%.4f",
				tr.Symbol, tr.Side, tr.Qty, tr.OpenPrice, tr.ClosePrice, tr.PnL)
		}
		api := &exness.Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Creds: trading.ExnessCredentials(cfg)}
		names := make([]string, 0, len(seen))
		for n := range seen {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			cb, err := api.Do(ctx, "GET", api.Account("/v1/configuration", "/instruments/"+strings.TrimSpace(n)+"/conditions"), nil, "")
			if err != nil {
				t.Logf("COND %s: %v", n, err)
				continue
			}
			var c map[string]any
			_ = json.Unmarshal(cb, &c)
			keys := make([]string, 0, len(c))
			for k := range c {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var b strings.Builder
			for _, k := range keys {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "contract") || strings.Contains(lk, "size") || strings.Contains(lk, "volume") {
					fmt.Fprintf(&b, " %s=%v;", k, c[k])
				}
			}
			t.Logf("COND %s:%s", n, b.String())
		}
		cancel()
	}
}
