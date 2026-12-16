package main

import (
	"strconv"
	"testing"

	"candle/trading"
)

// A venue fill of 0.01 parsed back from history carries binary dust
// (0.009999999999999998). FormatFloat(..., -1) forwards that tail verbatim;
// Binance rejects it with -1111 "Precision is over the maximum defined for
// this asset", leaving an open position without its closing leg. The reduce-
// only leg must be sent as a clean "0.01".
func TestGridReduceOnlyQtyStripsFloatDust(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	const dust = 0.009999999999999998
	if got := strconv.FormatFloat(dust, 'f', -1, 64); got != "0.009999999999999998" {
		t.Fatalf("fixture dust changed: %q", got)
	}
	o := &gridOrder{
		Slot: "a", Side: gridSell, Price: 102, ReduceOnly: true, Adopted: true,
		PairPrice: 100, PairSide: gridBuy, PairAmount: dust,
		Amount: strconv.FormatFloat(dust, 'f', -1, 64),
	}
	if !a.gridDispatch(o, st) {
		t.Fatalf("reduce-only dispatch refused: %s", a.grid.Error)
	}
	if len(api.places) != 1 {
		t.Fatalf("venue saw %d orders, want 1", len(api.places))
	}
	if got := api.places[0].Amount; got != "0.01" {
		t.Fatalf("venue amount = %q, want clean 0.01", got)
	}
	if got := api.places[0].Side; got != "sell" {
		t.Fatalf("venue side = %q, want sell", got)
	}
	if !api.places[0].ReduceOnly {
		t.Fatal("reduce-only flag dropped on the closing leg")
	}
}

// The same dust suppression must apply to a partially-closed TP remainder and
// to an adopted pre-existing exposure leg: all three build a reduce-only
// quantity from float arithmetic before gridDispatch sends it.
func TestGridCloseQtyHelpersStripFloatDust(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0.009999999999999998", "0.01"},
		{"0.029999999999999998", "0.03"},
		{"0.0636", "0.0636"},
		{"0.000010000000000002", "0.00001"},
		{"1", "1"},
	}
	for _, c := range cases {
		v, err := strconv.ParseFloat(c.in, 64)
		if err != nil {
			t.Fatal(err)
		}
		if got := formatGridCloseQty(v); got != c.want {
			t.Errorf("formatGridCloseQty(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Opening rungs are sized from the frozen config/percent rule and must keep
// their existing quantity; the dust fix is scoped to closing legs only.
func TestGridOpeningQtyUnchangedByPrecisionFix(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	o := &gridOrder{Slot: "b1", Side: gridBuy, Price: 98, Amount: "0.25"}
	if !a.gridDispatch(o, st) {
		t.Fatalf("opening dispatch refused: %s", a.grid.Error)
	}
	if len(api.places) != 1 || api.places[0].Amount != "0.25" {
		t.Fatalf("opening amount changed: %+v", api.places)
	}
	if api.places[0].ReduceOnly {
		t.Fatal("opening rung was marked reduce-only")
	}
}

// A closing leg with a Hyerliquid venue-hosted TP is never dispatched locally;
// its tracked amount should still be clean for journal/P&L consistency.
func TestGridVenueTPLegQtyStripsFloatDust(t *testing.T) {
	a, p, _, _ := gridAuditFixture()
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, FillPrice: 98,
		HasFill: true, Amount: "0.01", Submitted: true, PendingOpposite: true,
		Status: "filling", VenueTP: 102, VenueTPClient: "obgb11-tp",
	}
	a.grid.Orders = map[string]*gridOrder{entry.ClientID: entry}
	a.gridResolveMissingOrder(entry.ClientID, realIdentity{Config: p, Symbol: "BTCUSDT"}, nil,
		[]trading.Order{{ClientID: entry.ClientID, Price: "98", AvgPrice: "98", Filled: "0.009999999999999998", Status: "filled"}})
	leg := a.grid.Orders["obgb11-tp"]
	if leg == nil {
		t.Fatal("venue TP leg not tracked")
	}
	if leg.Amount != "0.01" {
		t.Fatalf("venue TP leg amount = %q, want clean 0.01", leg.Amount)
	}
}
