package pine

import (
	"testing"
)

// Documents how strategy.exit protection behaves for the shipped reversal
// strategies. The exit is registered while a position is open, so it brackets
// the backtested trade on later bars; the entry signal itself carries no
// SL/TP (live stops come from the auto-trade run's configured SL/TP instead).
// Kept as an audit record of this engine behaviour.
func TestStratProtectionTimingDiag(t *testing.T) {
	for _, name := range []string{"strat_ma_cross", "strat_trend", "strat_supertrend"} {
		s := shippedScript(t, name)
		plain := s.Run(nil, testBars(300), nil, 0, Env{IntervalMs: 3_600_000, Period: "60"})
		if plain.Err != nil || plain.Strategy == nil {
			t.Errorf("%s: %v", name, plain.Err)
			continue
		}
		var entries, withSL int
		for _, sg := range plain.Strategy.Signals {
			if sg.Kind == "entry" {
				entries++
				if validPrice(sg.SL) {
					withSL++
				}
			}
		}
		t.Logf("%s: inputs=%d entries=%d entrySignalsWithSL=%d netProfit=%.2f trades=%d",
			name, len(s.Inputs), entries, withSL, plain.Strategy.NetProfit, plain.Strategy.TotalTrades)

		// Apply stop/target at the script's own input positions where available.
		params := make([]float64, len(s.Inputs))
		for i := range params {
			params[i] = s.Inputs[i].Def
		}
		for i := range s.Inputs {
			if s.Inputs[i].Title == "止损 %" {
				params[i] = 1
			}
			if s.Inputs[i].Title == "止盈 %" {
				params[i] = 2
			}
		}
		prot := s.Run(nil, testBars(300), params, 0, Env{IntervalMs: 3_600_000, Period: "60"})
		if prot.Err == nil && prot.Strategy != nil {
			t.Logf("%s  +SL1/TP2: netProfit=%.2f trades=%d changed=%v",
				name, prot.Strategy.NetProfit, prot.Strategy.TotalTrades,
				prot.Strategy.NetProfit != plain.Strategy.NetProfit)
		}
	}
}
