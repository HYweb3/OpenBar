package main

import (
	"image/color"
	"math"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func almostEq(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestReplayPaperTradingUI(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)

	// 1. Enter Bar Replay and cut at bar n-80 (in sight) -> replay active with clean $10,000 sim account.
	click(t, tt, "回放")
	at := len(a.bars) - 80
	tt.ClickAt(testPoint(barX(a, at), chartTop(a)+200))
	tt.Frame()
	tt.Frame()
	if !a.replay.active || a.replay.cut != at {
		t.Fatalf("replay not active at %d: active=%v cut=%d", at, a.replay.active, a.replay.cut)
	}
	if !tt.HasText("模拟 $10,000") {
		t.Fatalf("expected initial pill 模拟 $10,000 in %v", tt.Texts())
	}
	// Flatten button is disabled while flat: clicking it must do nothing.
	click(t, tt, "全部平仓")
	if len(a.replay.sim.Trades) != 0 || a.replay.sim.only().Side != 0 {
		t.Fatalf("clicking disabled flatten changed state: %+v", a.replay.sim)
	}

	// 2. Click "买入" at cut bar, then step forward 10 bars with "步进".
	entryBar := a.bars[len(a.bars)-1]
	click(t, tt, "买入")
	if a.replay.sim.only().Side != 1 || a.replay.sim.only().Entry != entryBar.C || a.replay.sim.only().Time != entryBar.T {
		t.Fatalf("after 买入: pos=%+v want entry %.2f at %d", a.replay.sim.only(), entryBar.C, entryBar.T)
	}
	for range 10 {
		click(t, tt, "步进")
	}
	if a.replay.cut != at+10 {
		t.Fatalf("after 10 steps: cut=%d want %d", a.replay.cut, at+10)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()

	// Verify open position dashed entry line and pill pixels rendered on the chart.
	ey := chartTop(a) + a.shown.y(entryBar.C, a.axis)
	lineBand := ui.Rect{X: chartLeft(a) + 4, Y: ey - 2, W: a.plotW - 8, H: 5}
	if px := inkIn(tt, lineBand, k.up); px < 100 {
		t.Fatalf("expected green dashed entry line along y=%.1f, found only %d up-colored pixels", ey, px)
	}
	pillRect := ui.Rect{X: chartLeft(a) + 8, Y: ey - 16, W: 256, H: 32}
	if px := inkIn(tt, pillRect, k.up); px < 180 {
		t.Fatalf("expected green open-position pill near left of entry line, found only %d pixels", px)
	}

	// 3. Click "平仓" -> realized trade recorded, PnL updated, pill shows trade count.
	exitBar := a.bars[len(a.bars)-1]
	click(t, tt, "全部平仓")
	if a.replay.sim.only().Side != 0 || len(a.replay.sim.Trades) != 1 {
		t.Fatalf("after 平仓: pos=%+v trades=%d", a.replay.sim.only(), len(a.replay.sim.Trades))
	}
	tr1 := a.replay.sim.Trades[0]
	if tr1.Entry != entryBar.C || tr1.Exit != exitBar.C || tr1.EntryTime != entryBar.T || tr1.ExitTime != exitBar.T {
		t.Fatalf("recorded trade mismatch: %+v", tr1)
	}
	wantPill := lang.F("%s (%d笔)", formatCompactSignedUSD(a.replay.sim.Cash-paperDefaultCapital), 1)
	if !tt.HasText(wantPill) {
		t.Fatalf("expected realized PnL pill %q in %v", wantPill, tt.Texts())
	}

	// 4. Open a Short with "卖出", step forward 12 bars -> screenshot active chart with closed trade markers + live Short line/pill.
	click(t, tt, "步进")
	click(t, tt, "步进")
	shortEntry := a.bars[len(a.bars)-1]
	click(t, tt, "卖出")
	if a.replay.sim.only().Side != -1 || a.replay.sim.only().Entry != shortEntry.C {
		t.Fatalf("after 卖出: pos=%+v", a.replay.sim.only())
	}
	for range 12 {
		click(t, tt, "步进")
	}
	tt.MoveTo(testPoint(1319, 819))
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
		a.publishUI()
		tt.Resize(float32(w), 820)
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
		for _, lbl := range []string{"买入", "卖出", "全部平仓", "回放统计", "退出回放"} {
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
	a.publishUI()
	tt.Resize(1320, 820)
	tt.Frame()
	tt.Frame()

	// Flatten the short so we have 2 closed trades in the Performance Report too, then open another short to show live + history.
	click(t, tt, "全部平仓")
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
	st := a.replay.sim.stats("", a.bars[len(a.bars)-1].C)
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
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "replay-trade-report-dark")

	// 6. Click "重置模拟账户" -> clears trades & restores $10,000 initial capital and empty state.
	click(t, tt, "重置模拟账户")
	if len(a.replay.sim.Trades) != 0 || a.replay.sim.only().Side != 0 || a.replay.sim.Cash != paperDefaultCapital {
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
	if a.replay.active || a.replay.sim.only().Side != 0 || a.replay.sim.ReportOpen {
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
	ttEn.ClickAt(testPoint(barX(aEn, len(aEn.bars)-60), chartTop(aEn)+200))
	noChinese("replay flat")
	click(t, ttEn, "Buy")
	click(t, ttEn, "Step forward")
	click(t, ttEn, "Step forward")
	noChinese("replay long")
	click(t, ttEn, "Close all")
	click(t, ttEn, "Sell")
	click(t, ttEn, "Step forward")
	noChinese("replay short")
	for _, w := range []int{1320, 960} {
		aEn.set.DrawTools = true
		ttEn.Resize(float32(w), 820)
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
	ttEn.Resize(1320, 820)
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "replay-trade-chart-light-en")
	click(t, ttEn, "Replay stats")
	noChinese("replay report modal")
	shot(t, ttEn, "replay-trade-report-light-en")
	click(t, ttEn, "Reset account")
	noChinese("replay report empty")
}

// A report of thousands of trades makes only the rows that show, and
// scrolling down shows the rest, to the last (#162).
func TestPaperReportListsManyTrades(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	tt := newTester(a, true)
	click(t, tt, "回放")
	tt.ClickAt(testPoint(barX(a, len(a.bars)-80), chartTop(a)+200))
	tt.Frame()
	const n = 5000
	for i := range n {
		a.replay.sim.Trades = append(a.replay.sim.Trades, paperTrade{ID: i + 1, Side: 1, Qty: 1, Entry: 100, Exit: 101, PnL: 1, ReturnPct: 1})
	}
	a.replay.sim.ReportOpen = true
	a.publishUI()
	tt.Frame()
	sides := func() int {
		c := 0
		for _, s := range tt.Texts() {
			if s == "多" {
				c++
			}
		}
		return c
	}
	if got := sides(); got == 0 || got > 100 {
		t.Fatalf("%d trade rows made of %d", got, n)
	}
	panel, _ := tt.Find("回放交易统计")
	for range 40 {
		tt.Wheel(testPoint(panel.X+panel.W/2, panel.Y+panel.H/2), 0, 6000, false, 0)
		tt.Frame()
	}
	if !tt.HasText(strconv.Itoa(n)) || !tt.HasText(strconv.Itoa(n-1)) {
		t.Fatalf("scrolled to the end, trades %d and %d not shown", n-1, n)
	}
	if got := sides(); got > 100 {
		t.Fatalf("%d trade rows made after scrolling", got)
	}
}
