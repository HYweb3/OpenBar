package pine

import (
	"testing"

	"candle/market"
)

// strategy.closedtrades.exit_comment(t) and entry_id(t) are the getters the
// grid strategies use to remember which stop fired and which layer is held.
// Pine indexes fills from zero in the order they happened, and execClose
// stores strategy.close()'s comment as the trade's ExitID.
func TestStrategyClosedTradeGetters(t *testing.T) {
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101),  // entry L1 queued
		bar(2, 102, 106, 101, 105), // fills L1 @ 102
		bar(3, 105, 106, 104, 105), // close with comment STOP_A queued
		bar(4, 104, 106, 103, 105), // closes L1 @ 104
		bar(5, 105, 106, 104, 105), // entry L2 queued
		bar(6, 104, 106, 103, 105), // fills L2 @ 104
		bar(7, 105, 106, 104, 105), // close with comment STOP_B queued
		bar(8, 104, 106, 103, 105), // closes L2 @ 104
	}
	src := `//@version=6
strategy("ClosedGetters", overlay = true, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
if bar_index == 3
    strategy.close("L1", "STOP_A")
if bar_index == 5
    strategy.entry("L2", strategy.long)
if bar_index == 7
    strategy.close("L2", "STOP_B")
plot(strategy.closedtrades)
plot(strategy.closedtrades.exit_comment(0) == "STOP_A" ? 1 : 0)
plot(strategy.closedtrades.exit_comment(1) == "STOP_B" ? 1 : 0)
plot(strategy.closedtrades.entry_id(0) == "L1" ? 1 : 0)
plot(strategy.closedtrades.entry_id(1) == "L2" ? 1 : 0)
plot(strategy.closedtrades.exit_comment(2) == "" ? 1 : 0)
`
	_, m := run(t, src, bars)
	// Two closes, at bars 4 and 8. Getters only read a trade once it closed.
	checkPlot(t, m, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2)
	checkPlot(t, m, 1, 0, 0, 0, 0, 1, 1, 1, 1, 1)
	checkPlot(t, m, 2, 0, 0, 0, 0, 0, 0, 0, 0, 1)
	checkPlot(t, m, 3, 0, 0, 0, 0, 1, 1, 1, 1, 1)
	checkPlot(t, m, 4, 0, 0, 0, 0, 0, 0, 0, 0, 1)
	// An index past the last close reads as an empty string, not a crash.
	checkPlot(t, m, 5, 1, 1, 1, 1, 1, 1, 1, 1, 1)
}

// strategy.opentrades.entry_id(t) reports the id of each still-open layer.
func TestStrategyOpenTradeEntryID(t *testing.T) {
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101),  // entry L1 queued
		bar(2, 102, 106, 101, 105), // fills L1 @ 102
		bar(3, 105, 106, 104, 105), // entry L2 queued
		bar(4, 104, 106, 103, 105), // fills L2 @ 104
		bar(5, 105, 106, 104, 105),
	}
	src := `//@version=6
strategy("OpenGetters", overlay = true, pyramiding = 2, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
if bar_index == 3
    strategy.entry("L2", strategy.long)
plot(strategy.opentrades)
plot(strategy.opentrades.entry_id(0) == "L1" ? 1 : 0)
plot(strategy.opentrades.entry_id(1) == "L2" ? 1 : 0)
plot(strategy.opentrades.entry_id(2) == "" ? 1 : 0)
`
	_, m := run(t, src, bars)
	// L1 fills at bar 2's open, L2 at bar 4's open.
	checkPlot(t, m, 0, 0, 0, 1, 1, 2, 2)
	checkPlot(t, m, 1, 0, 0, 1, 1, 1, 1)
	checkPlot(t, m, 2, 0, 0, 0, 0, 1, 1)
	checkPlot(t, m, 3, 1, 1, 1, 1, 1, 1)
}

// A script that reads the trade getters without strategy() still compiles and
// reads empty values; it must not panic on a nil strategy state.
func TestTradeGettersWithoutStrategy(t *testing.T) {
	src := `//@version=6
indicator("No strat")
plot(strategy.closedtrades.exit_comment(0) == "" ? 1 : 0)
plot(strategy.opentrades.entry_id(0) == "" ? 1 : 0)
`
	bars := []market.Bar{bar(0, 1, 2, 0, 1), bar(1, 1, 2, 0, 1)}
	_, m := run(t, src, bars)
	checkPlot(t, m, 0, 1, 1)
	checkPlot(t, m, 1, 1, 1)
}
