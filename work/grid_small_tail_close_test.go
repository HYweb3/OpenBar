package main

import (
	"strings"
	"testing"

	"candle/trading"
)

// The venues' minimum-notional rule: Hyperliquid rejects a reduce-only partial
// close below $10 but exempts a single order that flattens the whole position.
func TestGridDecideTailClose(t *testing.T) {
	cases := []struct {
		name                                string
		exchange                            trading.Exchange
		remaining, price, net, venue, local float64
		wantQty                             float64
		wantSkip, wantCancel, wantPromote   bool
	}{
		{
			name:      "HL small tail with local close is promoted and merged",
			exchange:  trading.Hyperliquid,
			remaining: 0.002, price: 3683, net: 0.012, venue: 0, local: 0.01,
			wantQty: 0.012, wantCancel: true, wantPromote: true,
		},
		{
			name:      "HL small tail with no other close is promoted",
			exchange:  trading.Hyperliquid,
			remaining: 0.002, price: 3683, net: 0.002, venue: 0, local: 0,
			wantQty: 0.002, wantPromote: true,
		},
		{
			name:      "HL tail covered by venue TP is skipped",
			exchange:  trading.Hyperliquid,
			remaining: 0.002, price: 3683, net: 0.012, venue: 0.012, local: 0,
			wantSkip: true,
		},
		{
			name:      "HL whole position under $10 still closes (whole-position exemption)",
			exchange:  trading.Hyperliquid,
			remaining: 0.001, price: 3683, net: 0.001, venue: 0, local: 0,
			wantQty: 0.001, wantPromote: true,
		},
		{
			name:      "HL tail above minimum is untouched",
			exchange:  trading.Hyperliquid,
			remaining: 0.01, price: 3683, net: 0.02, venue: 0, local: 0,
			wantQty: 0.01,
		},
		{
			name:      "non-HL venues never promote",
			exchange:  trading.Binance,
			remaining: 0.002, price: 3683, net: 0.012, venue: 0, local: 0.01,
			wantQty: 0.002,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := gridDecideTailClose(tc.exchange, tc.remaining, tc.price, tc.net, tc.venue, tc.local)
			if d.skip != tc.wantSkip || d.cancelLocal != tc.wantCancel || d.promoted != tc.wantPromote {
				t.Fatalf("decision = %+v, want skip=%v cancel=%v promote=%v", d, tc.wantSkip, tc.wantCancel, tc.wantPromote)
			}
			if !d.skip && diff(d.qty, tc.wantQty) > 1e-9 {
				t.Errorf("qty = %v, want %v", d.qty, tc.wantQty)
			}
		})
	}
}

func diff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

// End-to-end: an adopted exposure whose remaining tail is a sub-$10 quantity
// must produce a single full-size close leg, not the rejected tail. This is
// the exact shape seen in the 2026-12-17 HIP-3 GOLD journal (51 rejections of
// 0.0011/0.002 GOLD at asset 110003).
func TestGridAdoptPromotesSmallTailToFullClose(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-tail", Name: "grid-tail", Default: true, Exchange: trading.Hyperliquid, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P", Interval: "5m", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 3671, ManualHigh: 3688, Step: 4, Levels: 3,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "xyz:GOLDUSDC", Chart: "HYPERLIQUID:xyz:GOLDUSDC.P"},
		Range:    gridRange{Low: 3671, High: 3688, Mid: 3679, Step: 4, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	// Net 0.012 long; a local close leg already covers 0.01, leaving a $7.4 tail.
	st.Positions = []trading.Position{{Symbol: "xyz:GOLDUSDC", Side: "long", Amount: "0.012", PositionSide: "long", MarkPrice: "3683"}}
	a.grid.Orders["local-close"] = &gridOrder{
		ClientID: "local-close", Slot: "t", Side: gridSell, Price: 3687, ReduceOnly: true,
		Status: "live", Submitted: true, Amount: "0.01", PairAmount: 0.01,
	}

	a.gridAdoptExistingExposure(st)

	// The tail leg must be gone and exactly one full 0.012 close queued.
	if len(a.grid.Orders) != 1 {
		t.Fatalf("expected 1 merged close leg, got %d: %+v", len(a.grid.Orders), a.grid.Orders)
	}
	for _, o := range a.grid.Orders {
		if diff(o.PairAmount, 0.012) > 1e-9 {
			t.Errorf("merged close qty = %v, want full 0.012 (tail was %v)", o.PairAmount, 0.002)
		}
		if !o.ReduceOnly || o.Side != gridSell || !o.Adopted {
			t.Errorf("merged leg is not an adopted reduce-only sell: %+v", o)
		}
	}
	if !strings.Contains(a.grid.Status, "全额平仓") {
		t.Errorf("status should state the full-close promotion, got %q", a.grid.Status)
	}
}
