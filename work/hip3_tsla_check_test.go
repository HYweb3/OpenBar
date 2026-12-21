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

func TestHIP3TslaCheck(t *testing.T) {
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
	pos, e := client.Positions(ctx, sym)
	t.Logf("POSITIONS err=%v count=%d", e, len(pos))
	for _, p := range pos {
		t.Logf("POS sym=%s side=%s amt=%s entry=%s", p.Symbol, p.Side, p.Amount, p.EntryPrice)
	}
	open, e := client.Orders(ctx, sym, false)
	t.Logf("OPEN err=%v count=%d", e, len(open))
	for _, o := range open {
		t.Logf("OPEN cid=%s side=%s amt=%s px=%s filled=%s status=%s", o.ClientID, o.Side, o.Amount, o.Price, o.Filled, o.Status)
	}
	hist, e := client.Orders(ctx, sym, true)
	t.Logf("HISTORY err=%v count=%d", e, len(hist))
	for _, o := range hist {
		t.Logf("HIST cid=%s side=%s amt=%s px=%s filled=%s avg=%s status=%s time=%s", o.ClientID, o.Side, o.Amount, o.Price, o.Filled, o.AvgPrice, o.Status, o.Time)
	}
}
