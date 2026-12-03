package main

import (
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func almostEq(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestReplayAccountMathAndStateMachine(t *testing.T) {
	// 1. Long profit trade with exact 0.04% per-side fee math.
	var acc replayAccount
	b0 := market.Bar{T: 1_000, C: 100}
	b1 := market.Bar{T: 2_000, C: 110}

	acc.marketOrder(1, b0, 10)
	if acc.Pos.Side != 1 || !almostEq(acc.Pos.Entry, 100, 1e-9) || !almostEq(acc.Pos.Qty, 100, 1e-9) || !almostEq(acc.Pos.EntryFee, 4.0, 1e-9) {
		t.Fatalf("after long open: %+v", acc.Pos)
	}
	if acc.Pos.EntryIdx != 10 || acc.Pos.EntryTime != 1_000 {
		t.Fatalf("entry metadata = idx %d time %d", acc.Pos.EntryIdx, acc.Pos.EntryTime)
	}
	// Unrealized at 110: (110-100)*100 - 4 = 996.
	if got := acc.unrealized(110); !almostEq(got, 996.0, 1e-9) {
		t.Fatalf("unrealized at 110 = %.6f, want 996", got)
	}
	acc.onMark(110)
	if !almostEq(acc.PeakEquity, 10996.0, 1e-9) {
		t.Fatalf("peak equity = %.6f, want 10996", acc.PeakEquity)
	}
	// Dip to 105 before closing -> equity = 10000 + 500 - 4 = 10496; DD = (10996-10496)/10996*100.
	acc.onMark(105)
	wantDD := (10996.0 - 10496.0) / 10996.0 * 100
	if !almostEq(acc.MaxDDPct, wantDD, 1e-6) {
		t.Fatalf("maxDD = %.6f, want %.6f", acc.MaxDDPct, wantDD)
	}
	// Sell while long closes the long cleanly without flipping to short.
	acc.marketOrder(-1, b1, 15)
	if acc.Pos.Side != 0 {
		t.Fatalf("selling while long should flatten, got side %d", acc.Pos.Side)
	}
	if len(acc.Trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(acc.Trades))
	}
	tr := acc.Trades[0]
	// exitFee = 100 * 110 * 0.0004 = 4.4; totalFee = 8.4; gross = 1000; net = 991.6.
	if tr.ID != 1 || tr.Side != 1 || !almostEq(tr.Fee, 8.4, 1e-9) || !almostEq(tr.PnL, 991.6, 1e-9) || !almostEq(tr.ReturnPct, 10.0, 1e-9) {
		t.Fatalf("long trade = %+v", tr)
	}
	if !almostEq(acc.Cash, 10991.6, 1e-9) || len(acc.Curve) != 2 || !almostEq(acc.Curve[1], 10991.6, 1e-9) {
		t.Fatalf("cash=%.4f curve=%v", acc.Cash, acc.Curve)
	}
	// Single winning trade with zero losses: ProfitFactor == sumWins, WinRate == 100.
	st := acc.stats(110)
	if st.Wins != 1 || st.Losses != 0 || !almostEq(st.WinRate, 100, 1e-9) || !almostEq(st.ProfitFactor, 991.6, 1e-9) {
		t.Fatalf("stats after 1 win = %+v", st)
	}

	// 2. Short losing trade closed via Buy (opposite order), checking exact fee math and ProfitFactor.
	b2 := market.Bar{T: 3_000, C: 200}
	b3 := market.Bar{T: 4_000, C: 210}
	acc.marketOrder(-1, b2, 20)
	if acc.Pos.Side != -1 {
		t.Fatalf("expected short open, got %+v", acc.Pos)
	}
	shortQty := 10991.6 / 200.0
	shortEntryFee := 10991.6 * replayFeeRate
	// Buy closes short cleanly without flipping to long.
	acc.marketOrder(1, b3, 25)
	if acc.Pos.Side != 0 || len(acc.Trades) != 2 {
		t.Fatalf("buy while short: pos=%+v trades=%d", acc.Pos, len(acc.Trades))
	}
	tr2 := acc.Trades[1]
	shortExitFee := shortQty * 210.0 * replayFeeRate
	wantShortNet := (210.0-200.0)*(-1)*shortQty - (shortEntryFee + shortExitFee)
	if tr2.ID != 2 || tr2.Side != -1 || !almostEq(tr2.PnL, wantShortNet, 1e-9) || !almostEq(tr2.ReturnPct, -5.0, 1e-9) {
		t.Fatalf("short trade = %+v, want net %.6f", tr2, wantShortNet)
	}
	st2 := acc.stats(210)
	wantPF := 991.6 / (-wantShortNet)
	if st2.TotalTrades != 2 || st2.Wins != 1 || st2.Losses != 1 || !almostEq(st2.WinRate, 50, 1e-9) || !almostEq(st2.ProfitFactor, wantPF, 1e-6) {
		t.Fatalf("stats after 1W/1L = %+v, want PF %.6f", st2, wantPF)
	}

	// 3. Short profitable trade closed via flatten().
	acc.reset()
	if acc.Initial != replayDefaultCapital || acc.Cash != replayDefaultCapital || len(acc.Trades) != 0 || acc.Pos.Side != 0 || acc.MaxDDPct != 0 {
		t.Fatalf("reset failed: %+v", acc)
	}
	acc.marketOrder(-1, market.Bar{T: 5_000, C: 100}, 1)
	if !acc.flatten(market.Bar{T: 6_000, C: 80}, 2) {
		t.Fatal("flatten returned false on open short")
	}
	if acc.flatten(market.Bar{T: 7_000, C: 80}, 3) {
		t.Fatal("flatten returned true when already flat")
	}
	// Short 100 -> 80 on $10,000: gross = +2000, entryFee = 4, exitFee = 3.2, net = +1992.8.
	if got := acc.Trades[0].PnL; !almostEq(got, 1992.8, 1e-9) {
		t.Fatalf("short win PnL = %.6f, want 1992.8", got)
	}
	if got := acc.Trades[0].ReturnPct; !almostEq(got, 20.0, 1e-9) {
		t.Fatalf("short win retPct = %.6f, want 20", got)
	}

	// 4. Scale-in weighted average entry price and 2x notional cap.
	acc.reset()
	acc.marketOrder(1, market.Bar{T: 10, C: 100}, 1) // notional 10,000, qty 100, fee 4
	acc.marketOrder(1, market.Bar{T: 20, C: 110}, 2) // adds 5,000 -> qty 100 + 5000/110, fee +2
	wantQty := 100.0 + 5000.0/110.0
	wantAvg := (100.0*100.0 + 110.0*(5000.0/110.0)) / wantQty
	if !almostEq(acc.Pos.Qty, wantQty, 1e-9) || !almostEq(acc.Pos.Entry, wantAvg, 1e-9) || !almostEq(acc.Pos.EntryFee, 6.0, 1e-9) {
		t.Fatalf("after 1st scale-in: pos=%+v wantQty=%.6f wantAvg=%.6f", acc.Pos, wantQty, wantAvg)
	}
	// 2nd scale-in at 110: curNotional = 16,000, maxNotional = 20,000 -> adds only remaining 4,000.
	acc.marketOrder(1, market.Bar{T: 30, C: 110}, 3)
	if !almostEq(acc.Pos.Qty*110.0, 20000.0, 1e-6) {
		t.Fatalf("expected 2x notional cap (20000), got %.4f", acc.Pos.Qty*110.0)
	}
	qtyAtCap := acc.Pos.Qty
	// 3rd scale-in at 110: already at cap, no change.
	acc.marketOrder(1, market.Bar{T: 40, C: 110}, 4)
	if acc.Pos.Qty != qtyAtCap {
		t.Fatalf("scale-in exceeded 2x cap: qty grew from %.6f to %.6f", qtyAtCap, acc.Pos.Qty)
	}

	// 5. All-loss ProfitFactor == 0, invalid prices ignored, reset preserves ReportOpen.
	acc.reset()
	acc.ReportOpen = true
	acc.marketOrder(1, market.Bar{T: 1, C: 0}, 0)
	acc.marketOrder(1, market.Bar{T: 1, C: -5}, 0)
	if acc.Pos.Side != 0 {
		t.Fatalf("invalid price opened position: %+v", acc.Pos)
	}
	acc.marketOrder(1, market.Bar{T: 1, C: 100}, 1)
	acc.flatten(market.Bar{T: 2, C: 90}, 2)
	if stLoss := acc.stats(90); stLoss.Wins != 0 || stLoss.Losses != 1 || stLoss.ProfitFactor != 0 || stLoss.WinRate != 0 {
		t.Fatalf("all-loss stats = %+v", stLoss)
	}
	acc.reset()
	if !acc.ReportOpen || len(acc.Trades) != 0 {
		t.Fatalf("reset should keep ReportOpen=true and clear Trades: open=%v trades=%d", acc.ReportOpen, len(acc.Trades))
	}
	// Bankrupt account (Cash <= 0) must not open new phantom positions.
	acc.Cash = -5
	acc.marketOrder(1, market.Bar{T: 3, C: 100}, 3)
	if acc.Pos.Side != 0 {
		t.Fatalf("bankrupt account opened position: %+v", acc.Pos)
	}
	// lockedCut tracks open position and latest closed trade exit bar.
	acc.reset()
	if acc.lockedCut() != -1 {
		t.Fatalf("unlocked account lockedCut=%d want -1", acc.lockedCut())
	}
	acc.marketOrder(1, market.Bar{T: 10, C: 100}, 10)
	if acc.lockedCut() != 10 {
		t.Fatalf("open position lockedCut=%d want 10", acc.lockedCut())
	}
	acc.flatten(market.Bar{T: 15, C: 110}, 15)
	if acc.lockedCut() != 15 {
		t.Fatalf("closed trade lockedCut=%d want 15", acc.lockedCut())
	}
}

func TestReplayPaperTradingUI(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Enter Bar Replay and cut at bar n-80 (in sight) -> replay active with clean $10,000 sim account.
	click(t, tt, "回放")
	at := len(a.bars) - 80
	tt.ClickAt(barX(a, at), chartTop(a)+200)
	tt.Frame()
	tt.Frame()
	if !a.replay.active || a.replay.cut != at {
		t.Fatalf("replay not active at %d: active=%v cut=%d", at, a.replay.active, a.replay.cut)
	}
	if !tt.HasText("模拟 $10,000") {
		t.Fatalf("expected initial pill 模拟 $10,000 in %v", tt.Texts())
	}
	// Flatten button is disabled while flat: clicking it must do nothing.
	click(t, tt, "平仓")
	if len(a.replay.sim.Trades) != 0 || a.replay.sim.Pos.Side != 0 {
		t.Fatalf("clicking disabled flatten changed state: %+v", a.replay.sim)
	}

	// 2. Click "买入" at cut bar, then step forward 10 bars with "步进".
	entryBar := a.bars[len(a.bars)-1]
	click(t, tt, "买入")
	if a.replay.sim.Pos.Side != 1 || a.replay.sim.Pos.Entry != entryBar.C || a.replay.sim.Pos.EntryIdx != at {
		t.Fatalf("after 买入: pos=%+v want entry %.2f idx %d", a.replay.sim.Pos, entryBar.C, at)
	}
	for range 10 {
		click(t, tt, "步进")
	}
	if a.replay.cut != at+10 {
		t.Fatalf("after 10 steps: cut=%d want %d", a.replay.cut, at+10)
	}
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()

	// Verify open position dashed entry line and pill pixels rendered on the chart.
	ey := chartTop(a) + a.shown.y(entryBar.C, a.axis)
	lineBand := ui.Rect{X: chartLeft(a) + 4, Y: ey - 2, W: a.plotW - 8, H: 5}
	if px := inkIn(tt, lineBand, k.up); px < 100 {
		t.Fatalf("expected green dashed entry line along y=%.1f, found only %d up-colored pixels", ey, px)
	}
	pillRect := ui.Rect{X: chartLeft(a) + a.plotW - 260, Y: ey - 16, W: 256, H: 32}
	if px := inkIn(tt, pillRect, k.up); px < 180 {
		t.Fatalf("expected green open-position pill near right of entry line, found only %d pixels", px)
	}

	// 3. Click "平仓" -> realized trade recorded, PnL updated, pill shows trade count.
	exitBar := a.bars[len(a.bars)-1]
	click(t, tt, "平仓")
	if a.replay.sim.Pos.Side != 0 || len(a.replay.sim.Trades) != 1 {
		t.Fatalf("after 平仓: pos=%+v trades=%d", a.replay.sim.Pos, len(a.replay.sim.Trades))
	}
	tr1 := a.replay.sim.Trades[0]
	if tr1.Entry != entryBar.C || tr1.Exit != exitBar.C || tr1.EntryIdx != at || tr1.ExitIdx != at+10 {
		t.Fatalf("recorded trade mismatch: %+v", tr1)
	}
	wantPill := lang.F("%s (%d笔)", formatCompactSignedUSD(a.replay.sim.Cash-replayDefaultCapital), 1)
	if !tt.HasText(wantPill) {
		t.Fatalf("expected realized PnL pill %q in %v", wantPill, tt.Texts())
	}

	// 4. Open a Short with "卖出", step forward 12 bars -> screenshot active chart with closed trade markers + live Short line/pill.
	click(t, tt, "步进")
	click(t, tt, "步进")
	shortEntry := a.bars[len(a.bars)-1]
	click(t, tt, "卖出")
	if a.replay.sim.Pos.Side != -1 || a.replay.sim.Pos.Entry != shortEntry.C {
		t.Fatalf("after 卖出: pos=%+v", a.replay.sim.Pos)
	}
	for range 12 {
		click(t, tt, "步进")
	}
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()

	shortY := chartTop(a) + a.shown.y(shortEntry.C, a.axis)
	if px := inkIn(tt, ui.Rect{X: chartLeft(a) + 4, Y: shortY - 2, W: a.plotW - 8, H: 5}, k.down); px < 100 {
		t.Fatalf("expected red dashed short entry line along y=%.1f, found %d down-colored pixels", shortY, px)
	}
	shot(t, tt, "replay-trade-chart-dark")

	// Verify replay bar fits cleanly within the plot at 1320px and 960px (with DrawTools both off and on).
	checkBarFits := func(w int, drawTools bool) {
		t.Helper()
		a.set.DrawTools = drawTools
		tt.SetSize(w, 820)
		tt.Frame()
		tt.Frame()
		barR, ok := tt.Find("回放控制")
		if !ok {
			t.Fatalf("%dpx (tools=%v): missing 回放控制", w, drawTools)
		}
		plotL := a.bounds.X
		plotR := a.bounds.X + a.plotW
		if barR.X < plotL-1 || barR.X+barR.W > plotR+1 {
			t.Errorf("%dpx (tools=%v): replay bar [%.1f..%.1f] overflows plot [%.1f..%.1f]", w, drawTools, barR.X, barR.X+barR.W, plotL, plotR)
		}
		for _, lbl := range []string{"买入", "卖出", "平仓", "回放统计", "退出回放"} {
			if r, ok := tt.Find(lbl); !ok || r.W <= 0 || r.X < barR.X-1 || r.X+r.W > barR.X+barR.W+1 {
				t.Errorf("%dpx (tools=%v): control %q at %+v outside bar %+v", w, drawTools, lbl, r, barR)
			}
		}
	}
	checkBarFits(1320, false)
	checkBarFits(1320, true)
	checkBarFits(960, false)
	checkBarFits(960, true)
	a.set.DrawTools = false
	tt.SetSize(1320, 820)
	tt.Frame()
	tt.Frame()

	// Flatten the short so we have 2 closed trades in the Performance Report too, then open another short to show live + history.
	click(t, tt, "平仓")
	if len(a.replay.sim.Trades) != 2 {
		t.Fatalf("expected 2 closed trades, got %d", len(a.replay.sim.Trades))
	}

	// 5. Click "回放统计" to open Performance Report modal; verify modalOpen(), KPIs, equity curve pixels, and trade rows.
	click(t, tt, "回放统计")
	if !a.replay.sim.ReportOpen || !a.modalOpen() {
		t.Fatalf("report modal did not open: ReportOpen=%v modalOpen=%v", a.replay.sim.ReportOpen, a.modalOpen())
	}
	for _, want := range []string{"回放交易统计", "模拟权益", "净盈亏", "胜率", "盈亏比", "最大回撤", "成交笔数", "资金曲线", "成交记录", "重置模拟账户", a.commaPrice(a.symbol, tr1.Entry), a.commaPrice(a.symbol, tr1.Exit)} {
		if !tt.HasText(want) {
			t.Errorf("report modal missing %q in %v", want, tt.Texts())
		}
	}
	// Verify native Equity Curve painted colored curve/fill pixels inside the modal canvas.
	st := a.replay.sim.stats(a.bars[len(a.bars)-1].C)
	curveCol := k.up
	if st.NetPnL < 0 {
		curveCol = k.down
	}
	panelR, ok := tt.Find("回放交易统计")
	if !ok {
		t.Fatal("could not find report panel")
	}
	curveArea := ui.Rect{X: panelR.X + 20, Y: panelR.Y + 220, W: panelR.W - 40, H: 180}
	curvePx := countPixels(tt.Image(), curveArea, func(p color.RGBA) bool { return near8(p, curveCol, 70) })
	if curvePx < 250 {
		t.Fatalf("expected colored equity curve in modal, found only %d pixels near %v in %+v", curvePx, curveCol, curveArea)
	}
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "replay-trade-report-dark")

	// 6. Click "重置模拟账户" -> clears trades & restores $10,000 initial capital and empty state.
	click(t, tt, "重置模拟账户")
	if len(a.replay.sim.Trades) != 0 || a.replay.sim.Pos.Side != 0 || a.replay.sim.Cash != replayDefaultCapital {
		t.Fatalf("after 重置模拟账户: %+v", a.replay.sim)
	}
	if !tt.HasText("回放时点「买入」或「卖出」即可记录模拟成交") {
		t.Fatalf("expected empty state message after reset, texts=%v", tt.Texts())
	}

	// Close modal, exit replay -> sim resets cleanly and ReportOpen stays false.
	click(t, tt, "关闭")
	if a.replay.sim.ReportOpen || a.modalOpen() {
		t.Fatalf("modal stayed open after 关闭")
	}
	click(t, tt, "买入")
	click(t, tt, "退出回放")
	if a.replay.active || a.replay.sim.Pos.Side != 0 || a.replay.sim.ReportOpen {
		t.Fatalf("exit replay left state behind: active=%v sim=%+v", a.replay.active, a.replay.sim)
	}

	// 7. Verify English mode shows zero Chinese across replay bar, open position, closed trades, and report modal.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := testApp()
	aEn.set.DrawTools = false
	ttEn := newTester(aEn, false)
	noChinese := func(where string) {
		t.Helper()
		ttEn.Frame()
		ttEn.Frame()
		for _, s := range ttEn.Texts() {
			if han(s) {
				t.Errorf("English %s showed Chinese: %q", where, s)
			}
		}
	}
	click(t, ttEn, "Replay")
	ttEn.ClickAt(barX(aEn, len(aEn.bars)-60), chartTop(aEn)+200)
	noChinese("replay flat")
	click(t, ttEn, "Buy")
	click(t, ttEn, "Step forward")
	click(t, ttEn, "Step forward")
	noChinese("replay long")
	click(t, ttEn, "Flatten")
	click(t, ttEn, "Sell")
	click(t, ttEn, "Step forward")
	noChinese("replay short")
	for _, w := range []int{1320, 960} {
		aEn.set.DrawTools = true
		ttEn.SetSize(w, 820)
		ttEn.Frame()
		ttEn.Frame()
		barR, ok := ttEn.Find("Replay controls")
		if !ok {
			t.Fatalf("EN %dpx: missing Replay controls", w)
		}
		if barR.X < aEn.bounds.X-1 || barR.X+barR.W > aEn.bounds.X+aEn.plotW+1 {
			t.Errorf("EN %dpx: replay bar [%.1f..%.1f] overflows plot [%.1f..%.1f]", w, barR.X, barR.X+barR.W, aEn.bounds.X, aEn.bounds.X+aEn.plotW)
		}
	}
	aEn.set.DrawTools = false
	ttEn.SetSize(1320, 820)
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "replay-trade-chart-light-en")
	click(t, ttEn, "Replay stats")
	noChinese("replay report modal")
	shot(t, ttEn, "replay-trade-report-light-en")
	click(t, ttEn, "Reset account")
	noChinese("replay report empty")
}
