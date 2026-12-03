package pine

import (
	"math"
	"strings"
	"testing"

	"candle/market"
)

func bar(i int, o, h, l, c float64) market.Bar {
	return market.Bar{T: int64(i) * 3_600_000, O: o, H: h, L: l, C: c, V: 100}
}

func TestStrategyDeclDefaults(t *testing.T) {
	// Default percent_of_equity -> 100%, initial_capital 10000.
	s1, err := Compile(`//@version=6
strategy("Default Strat", overlay = true)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if !s1.IsStrategy || !s1.Overlay || s1.Strategy.InitialCapital != 10000 ||
		s1.Strategy.DefaultQtyType != "percent_of_equity" || s1.Strategy.DefaultQtyValue != 100 ||
		s1.Strategy.CommissionType != "percent" || s1.Strategy.CommissionValue != 0 || s1.Strategy.Pyramiding != 0 {
		t.Fatalf("default config mismatch: %+v", s1.Strategy)
	}

	// Explicit strategy.fixed -> default qty 1.
	s2, err := Compile(`//@version=6
strategy("Fixed Strat", default_qty_type = strategy.fixed, initial_capital = 25000, commission_type = strategy.commission.cash_per_order, commission_value = 2.5, slippage = 2, pyramiding = 3)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Strategy.DefaultQtyType != "fixed" || s2.Strategy.DefaultQtyValue != 1 ||
		s2.Strategy.InitialCapital != 25000 || s2.Strategy.CommissionType != "cash_per_order" ||
		s2.Strategy.CommissionValue != 2.5 || s2.Strategy.Slippage != 2 || s2.Strategy.Pyramiding != 3 {
		t.Fatalf("fixed config mismatch: %+v", s2.Strategy)
	}

	// Explicit strategy.cash -> default qty 1000.
	s3, err := Compile(`//@version=6
strategy("Cash Strat", default_qty_type = strategy.cash)
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	if s3.Strategy.DefaultQtyType != "cash" || s3.Strategy.DefaultQtyValue != 1000 {
		t.Fatalf("cash config mismatch: %+v", s3.Strategy)
	}

	// Duplicate strategy() fails cleanly.
	if _, err := Compile("strategy(\"A\")\nstrategy(\"B\")\nplot(close)"); err == nil || !strings.Contains(err.Error(), "只能写一次") {
		t.Fatalf("duplicate strategy error = %v", err)
	}
}

func TestStrategyNoLookaheadAndReversal(t *testing.T) {
	// Signal on bar 1 fills on bar 2 open (102); reverse signal on bar 3 fills on bar 4 open (112);
	// close on bar 5 fills on bar 6 open (104); signal on last bar 6 must NOT fill (no lookahead).
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101),  // entry Long queued
		bar(2, 102, 106, 101, 105), // fills Long @ 102
		bar(3, 105, 113, 104, 110), // reversal Short queued
		bar(4, 112, 113, 107, 108), // closes Long @ 112, opens Short @ 112
		bar(5, 108, 109, 103, 105), // close_all queued
		bar(6, 104, 106, 103, 105), // closes Short @ 104; new entry queued here must stay pending
	}
	src := `//@version=6
strategy("NoLookahead", overlay = true, initial_capital = 10000, default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
if bar_index == 3
    strategy.entry("S1", strategy.short)
if bar_index == 5
    strategy.close_all("Flat")
if bar_index == 6
    strategy.entry("L2", strategy.long)
plot(strategy.position_size)
plot(strategy.position_avg_price)
plot(strategy.closedtrades)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if res == nil {
		t.Fatal("missing StrategyResult")
	}
	if res.PosSide != 0 || res.PosSize != 0 {
		t.Fatalf("expected flat at end (last bar order must not fill), got side=%d size=%v", res.PosSide, res.PosSize)
	}
	if len(res.Trades) != 2 {
		t.Fatalf("trades = %d, want 2: %+v", len(res.Trades), res.Trades)
	}
	// Trade 1: Long 10 @ 102 -> 112 => PnL = +100, EntryBar=2, ExitBar=4
	tr1 := res.Trades[0]
	if tr1.Side != 1 || tr1.EntryBar != 2 || tr1.ExitBar != 4 || !near(tr1.Entry, 102) || !near(tr1.Exit, 112) || !near(tr1.PnL, 100) || tr1.EntryID != "L1" || tr1.ExitID != "S1" {
		t.Fatalf("trade 1 mismatch: %+v", tr1)
	}
	// Trade 2: Short 10 @ 112 -> 104 => PnL = +80, EntryBar=4, ExitBar=6
	tr2 := res.Trades[1]
	if tr2.Side != -1 || tr2.EntryBar != 4 || tr2.ExitBar != 6 || !near(tr2.Entry, 112) || !near(tr2.Exit, 104) || !near(tr2.PnL, 80) || tr2.EntryID != "S1" || tr2.ExitID != "Flat" {
		t.Fatalf("trade 2 mismatch: %+v", tr2)
	}
	if !near(res.NetProfit, 180) || !near(res.Equity, 10180) || !near(res.WinRate, 100) || !math.IsInf(res.ProfitFactor, 1) {
		t.Fatalf("summary mismatch: %+v", res)
	}
	// Check strategy.position_size, strategy.position_avg_price, strategy.closedtrades seen by script each bar.
	checkPlot(t, m, 0, 0, 0, 10, 10, -10, -10, 0)
	checkPlot(t, m, 1, na, na, 102, 102, 112, 112, na)
	checkPlot(t, m, 2, 0, 0, 0, 0, 1, 1, 2)
}

func TestStrategyCloseAndCancel(t *testing.T) {
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),
		bar(1, 100, 102, 99, 101), // queue L1 and cancel it before next bar
		bar(2, 102, 103, 101, 102),
		bar(3, 102, 105, 101, 104), // queue L2
		bar(4, 105, 108, 104, 107), // fills L2 @ 105; queue partial close 50%
		bar(5, 110, 112, 109, 111), // closes 50% @ 110 (+25); close remaining immediately @ 111 (+30)
		bar(6, 111, 113, 110, 112),
	}
	src := `//@version=6
strategy("CloseCancel", default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 1
    strategy.entry("L1", strategy.long)
    strategy.cancel("L1")
if bar_index == 3
    strategy.entry("L2", strategy.long)
if bar_index == 4
    strategy.close("L2", qty_percent = 50, comment = "Half")
if bar_index == 5
    strategy.close("L2", immediately = true, comment = "Rest")
plot(strategy.position_size)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if len(res.Trades) != 2 {
		t.Fatalf("trades = %d, want 2: %+v", len(res.Trades), res.Trades)
	}
	if !near(res.Trades[0].Qty, 5) || !near(res.Trades[0].Exit, 110) || !near(res.Trades[0].PnL, 25) || res.Trades[0].ExitID != "Half" {
		t.Fatalf("partial close mismatch: %+v", res.Trades[0])
	}
	if !near(res.Trades[1].Qty, 5) || !near(res.Trades[1].Exit, 111) || !near(res.Trades[1].PnL, 30) || res.Trades[1].ExitID != "Rest" {
		t.Fatalf("immediate close mismatch: %+v", res.Trades[1])
	}
	if res.PosSide != 0 || !near(res.NetProfit, 55) {
		t.Fatalf("end state mismatch: %+v", res)
	}
}

func TestStrategyExitStopLimitGapAndConservativeTieBreak(t *testing.T) {
	// Test 1: Same-bar both stop and limit touched -> conservative fills stop first.
	// Test 2: Gap down open below stop -> fills at bar.O (not stop).
	// Test 3: Take profit hit cleanly.
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),  // queue Long1 + exit (stop 95, limit 110)
		bar(1, 100, 112, 94, 108),  // fills Long1 @ 100, BOTH stop (95) and limit (110) touched -> stop fills @ 95
		bar(2, 100, 101, 99, 100),  // queue Long2 + exit (stop 95)
		bar(3, 100, 101, 99, 100),  // fills Long2 @ 100
		bar(4, 90, 96, 89, 92),     // gap down open 90 < stop 95 -> fills at open 90!
		bar(5, 100, 101, 99, 100),  // queue Long3 + exit (stop 95, limit 110)
		bar(6, 100, 102, 99, 101),  // fills Long3 @ 100
		bar(7, 105, 112, 104, 111), // limit 110 hit -> fills @ 110
	}
	src := `//@version=6
strategy("ExitBrackets", default_qty_type = strategy.fixed, default_qty_value = 10)
if bar_index == 0
    strategy.entry("L1", strategy.long)
    strategy.exit("X1", "L1", stop = 95, limit = 110, comment_loss = "SL", comment_profit = "TP")
if bar_index == 2
    strategy.entry("L2", strategy.long)
    strategy.exit("X2", "L2", stop = 95, comment_loss = "GapSL")
if bar_index == 5
    strategy.entry("L3", strategy.long)
    strategy.exit("X3", "L3", stop = 95, limit = 110, comment_loss = "SL", comment_profit = "TP")
plot(close)
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if len(res.Trades) != 3 {
		t.Fatalf("trades = %d, want 3: %+v", len(res.Trades), res.Trades)
	}
	if !near(res.Trades[0].Exit, 95) || !near(res.Trades[0].PnL, -50) || res.Trades[0].ExitID != "SL" {
		t.Fatalf("conservative tie-break failed: %+v", res.Trades[0])
	}
	if !near(res.Trades[1].Exit, 90) || !near(res.Trades[1].PnL, -100) || res.Trades[1].ExitID != "GapSL" {
		t.Fatalf("gap down stop fill failed: %+v", res.Trades[1])
	}
	if !near(res.Trades[2].Exit, 110) || !near(res.Trades[2].PnL, 100) || res.Trades[2].ExitID != "TP" {
		t.Fatalf("take profit fill failed: %+v", res.Trades[2])
	}
}

func TestStrategyCommissionsSlippageMetricsAndBuiltins(t *testing.T) {
	// Percent commission 0.1% per side, 100% equity, 2 trades (1 win, 1 loss) + drawdown + Sharpe + strategy.* vars.
	bars := []market.Bar{
		bar(0, 100, 101, 99, 100),  // queue Long
		bar(1, 100, 106, 99, 105),  // fills Long @ 100 (qty 100, entryFee 10); close 105 -> openProfit = 500 - 10 = 490
		bar(2, 105, 106, 94, 95),   // dip close 95 -> equity = 10000 - 500 - 10 = 9490 (drawdown from 10490 = 1000!)
		bar(3, 96, 112, 95, 110),   // recovery; queue Short reversal
		bar(4, 110, 112, 108, 109), // closes Long @ 110: gross=1000, exitFee=11, totalFee=21, PnL=979, cash=10979; opens Short @ 110
		bar(5, 112, 116, 111, 115), // queue close_all (losing short)
		bar(6, 115, 116, 114, 115), // closes Short @ 115
	}
	src := `//@version=6
strategy("Metrics", initial_capital = 10000, default_qty_type = strategy.percent_of_equity, default_qty_value = 100, commission_type = strategy.commission.percent, commission_value = 0.1)
if bar_index == 0
    strategy.entry("L", strategy.long)
if bar_index == 3
    strategy.entry("S", strategy.short)
if bar_index == 5
    strategy.close_all("Exit")
plot(strategy.equity)
plot(strategy.netprofit)
plot(strategy.openprofit)
plot(strategy.grossprofit)
plot(strategy.grossloss)
plot(strategy.wintrades)
plot(strategy.losstrades)
plot(strategy.initial_capital)
plot(strategy.position_size[1])
`
	_, m := run(t, src, bars)
	res := m.Strategy
	if res.TotalTrades != 2 || res.WinningTrades != 1 || res.LosingTrades != 1 {
		t.Fatalf("trade counts: %+v", res)
	}
	// Trade 1 exact fee & PnL: qty=100, entry=100, exit=110, entryFee=10, exitFee=11, fee=21, PnL=979.
	if !near(res.Trades[0].Fee, 21) || !near(res.Trades[0].PnL, 979) {
		t.Fatalf("trade 1 fee/pnl = %+v, want fee=21 pnl=979", res.Trades[0])
	}
	// Trade 2 exact math: equity after trade 1 close = 10979, short qty = 10979/110, entryFee = 10.979, exit=115,
	// exitFee = qty*115*0.001, gross = (115-110)*(-1)*qty.
	q2 := 10979.0 / 110.0
	f2 := 10979.0*0.001 + q2*115.0*0.001
	pnl2 := (115.0-110.0)*(-1)*q2 - f2
	if !near(res.Trades[1].PnL, pnl2) {
		t.Fatalf("trade 2 pnl = %v, want %v", res.Trades[1].PnL, pnl2)
	}
	wantPF := 979.0 / (-pnl2)
	if !near(res.WinRate, 50) || !near(res.ProfitFactor, wantPF) {
		t.Fatalf("winRate=%v PF=%v, want 50 / %v", res.WinRate, res.ProfitFactor, wantPF)
	}
	if !near(res.AvgWin, 979) || !near(res.AvgLoss, pnl2) || !near(res.AvgTrade, (979+pnl2)/2) {
		t.Fatalf("avg metrics mismatch: win=%v loss=%v trade=%v", res.AvgWin, res.AvgLoss, res.AvgTrade)
	}
	// Peak at bar 1 = 10490; trough at bar 2 = 9490 => DD >= 1000 (9.532888%).
	if res.MaxDrawdown < 999.9 || res.MaxDrawdownPct < 9.5 {
		t.Fatalf("drawdown too small: $%.2f (%.2f%%)", res.MaxDrawdown, res.MaxDrawdownPct)
	}
	if math.IsNaN(res.SharpeRatio) || math.IsInf(res.SharpeRatio, 0) || res.SharpeRatio == 0 {
		t.Fatalf("expected finite non-zero SharpeRatio, got %v", res.SharpeRatio)
	}
	// Check built-in series values exposed to Pine script.
	checkPlot(t, m, 0, 10000, 10490, 9490)
	checkPlot(t, m, 1, 0, 0, 0, 0, 979, 979, 979+pnl2)
	checkPlot(t, m, 2, 0, 490, -510)
	checkPlot(t, m, 3, 0, 0, 0, 0, 979, 979, 979)
	checkPlot(t, m, 4, 0, 0, 0, 0, 0, 0, -pnl2)
	checkPlot(t, m, 5, 0, 0, 0, 0, 1, 1, 1)
	checkPlot(t, m, 6, 0, 0, 0, 0, 0, 0, 1)
	checkPlot(t, m, 7, 10000, 10000)
	// strategy.position_size[1]: bar 0 -> na, bar 1 -> 0, bar 2 -> 100
	checkPlot(t, m, 8, na, 0, 100)

	// Incremental rerun (from > 0) produces bit-identical StrategyResult.
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{IntervalMs: 3_600_000, Period: "60"}
	inc := s.Run(nil, bars[:6], nil, 0, env)
	inc = s.Run(inc, bars, nil, 5, env)
	if !near(inc.Strategy.NetProfit, res.NetProfit) || len(inc.Strategy.Trades) != len(res.Trades) || !near(inc.Strategy.MaxDrawdownPct, res.MaxDrawdownPct) {
		t.Fatalf("incremental run diverged: %+v vs %+v", inc.Strategy, res)
	}
}
