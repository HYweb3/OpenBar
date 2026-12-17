package pine

import (
	"math"
	"testing"
)

// The shipped SuperTrend strategy keeps its original direction-reversal
// signals, and gains an optional short toggle plus percent stop/target inputs.
// Defaults preserve the old behaviour: both directions, no protection. The
// stop/target bracket the backtested trade (as in the shipped EMA strategy);
// live stops come from the auto-trade run's own SL/TP configuration.
func TestSuperTrendStrategyEnhanced(t *testing.T) {
	s := shippedScript(t, "strat_supertrend")
	if !s.IsStrategy {
		t.Fatal("strat_supertrend is not a strategy")
	}
	if len(s.Inputs) != 5 {
		t.Fatalf("inputs = %d, want 5 (atr, factor, allowShort, sl, tp): %+v", len(s.Inputs), s.Inputs)
	}
	want := []struct {
		title string
		kind  string
		def   float64
	}{
		{"ATR 周期", "int", 10},
		{"倍数", "float", 3.0},
		{"允许做空", "bool", 1},
		{"止损 %", "float", 0},
		{"止盈 %", "float", 0},
	}
	for i, w := range want {
		in := s.Inputs[i]
		if in.Title != w.title || in.Kind != w.kind || in.Def != w.def {
			t.Errorf("input %d = %+v, want title=%q kind=%q def=%v", i, in, w.title, w.kind, w.def)
		}
	}

	bars := testBars(300)
	env := Env{IntervalMs: 3_600_000, Period: "60"}

	// Default inputs: both long and short entries fire, none carries SL/TP.
	def := s.Run(nil, bars, nil, 0, env)
	if def.Err != nil || def.Strategy == nil {
		t.Fatalf("default run failed: %v", def.Err)
	}
	var longs, shorts int
	for _, sg := range def.Strategy.Signals {
		if sg.Kind != "entry" {
			continue
		}
		if sg.Side > 0 {
			longs++
		} else if sg.Side < 0 {
			shorts++
		}
		if !math.IsNaN(sg.SL) || !math.IsNaN(sg.TP) {
			t.Errorf("default entry %q carried protection SL=%v TP=%v, want none", sg.ID, sg.SL, sg.TP)
		}
	}
	if longs == 0 || shorts == 0 {
		t.Fatalf("default run produced longs=%d shorts=%d, want both directions", longs, shorts)
	}

	// A 1% stop / 2% target brackets backtested trades and changes the result,
	// proving the new inputs are wired into the strategy (not dead fields).
	prot := s.Run(nil, bars, []float64{10, 3, 1, 1, 2}, 0, env)
	if prot.Err != nil || prot.Strategy == nil {
		t.Fatalf("protected run failed: %v", prot.Err)
	}
	if prot.Strategy.NetProfit == def.Strategy.NetProfit {
		t.Errorf("SL/TP inputs had no effect: netProfit still %.2f", prot.Strategy.NetProfit)
	}

	// Turning off short must remove every short entry while keeping longs.
	noShort := s.Run(nil, bars, []float64{10, 3, 0, 0, 0}, 0, env)
	if noShort.Err != nil || noShort.Strategy == nil {
		t.Fatalf("no-short run failed: %v", noShort.Err)
	}
	longs, shorts = 0, 0
	for _, sg := range noShort.Strategy.Signals {
		if sg.Kind != "entry" {
			continue
		}
		if sg.Side > 0 {
			longs++
		} else if sg.Side < 0 {
			shorts++
		}
	}
	if shorts != 0 || longs == 0 {
		t.Fatalf("allowShort=false produced longs=%d shorts=%d, want longs>0 shorts=0", longs, shorts)
	}
}
