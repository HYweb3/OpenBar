package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// only is the account's one open position, none if it has none.
func (a *paperAccount) only() paperPosition {
	if len(a.Positions) != 1 {
		return paperPosition{}
	}
	return a.Positions[0]
}

// A market order takes the part of the buying power asked, its fee paid
// out of the balance; closing records the trade net of both fees.
func TestPaperFees(t *testing.T) {
	acct := newPaperAccount(10000, 1)
	if !acct.open("", 1, 1, 100, 1) {
		t.Fatal("no fill")
	}
	entryFee := acct.only().Qty * 100 * paperFeeRate
	if !almostEq(acct.only().Qty*100+entryFee, 10000, 1e-6) || !almostEq(acct.Cash, 10000-entryFee, 1e-9) {
		t.Fatalf("1x with all of it: %+v cash %.4f", acct.only(), acct.Cash)
	}
	if acct.open("", 1, 1, 100, 2) {
		t.Fatal("added past the buying power")
	}
	acct.closeAll("", 0, 110, 3, exitManual)
	if acct.only().Side != 0 || len(acct.Trades) != 1 {
		t.Fatalf("closing a long: %+v", acct)
	}
	tr := acct.Trades[0]
	exitFee := tr.Qty * 110 * paperFeeRate
	if !almostEq(tr.PnL, tr.Qty*10-entryFee-exitFee, 1e-9) || !almostEq(acct.Cash, 10000+tr.PnL, 1e-9) || !almostEq(tr.ReturnPct, 10, 1e-9) || tr.Why != exitManual {
		t.Fatalf("trade %+v cash %.4f", tr, acct.Cash)
	}
}

// Leverage multiplies the buying power; a long falling through its
// liquidation price closes there, or at the open of a bar opening below it.
func TestPaperLeverageAndLiquidation(t *testing.T) {
	acct := newPaperAccount(10000, 10)
	if bp := acct.buyingPower("", 100); !almostEq(bp, 100000, 1e-9) {
		t.Fatalf("10x buying power %.2f", bp)
	}
	acct.open("", 1, 0.5, 100, 1)
	if n := acct.only().Qty * 100; n < 49900 || n > 50000 {
		t.Fatalf("half of 10x took %.2f", n)
	}
	liq, falling := acct.liquidation("")
	if !falling {
		t.Fatal("a long's liquidation is not below")
	}
	if eq := acct.equity("", liq); !almostEq(eq, paperMaintenance*acct.only().Qty*liq, 1e-6) || liq < 79 || liq > 81 {
		t.Fatalf("liquidation at %.4f leaves equity %.4f", liq, eq)
	}
	if acct.onBar("", market.Bar{T: 2, O: 90, H: 91, L: liq + 0.01, C: 85}); acct.only().Side == 0 {
		t.Fatal("liquidated above its price")
	}
	acct.onBar("", market.Bar{T: 3, O: 85, H: 85, L: 70, C: 72})
	if acct.only().Side != 0 || len(acct.Trades) != 1 || acct.Trades[0].Why != exitLiquidated || !almostEq(acct.Trades[0].Exit, liq, 1e-9) {
		t.Fatalf("after the fall: %+v", acct.Trades)
	}
	// What is left is the maintenance margin, less the closing fee.
	if q := acct.Trades[0].Qty; !almostEq(acct.Cash, (paperMaintenance-paperFeeRate)*q*liq, 1e-6) {
		t.Fatalf("left with %.4f", acct.Cash)
	}

	gap := newPaperAccount(10000, 10)
	gap.open("", -1, 1, 100, 1)
	gapLiq, _ := gap.liquidation("")
	gap.onBar("", market.Bar{T: 2, O: 120, H: 125, L: 119, C: 121})
	if len(gap.Trades) != 1 || gap.Trades[0].Exit != 120 || gapLiq >= 120 {
		t.Fatalf("a short gapped past %.2f: %+v", gapLiq, gap.Trades)
	}
	flat := newPaperAccount(10000, 1)
	if liq, _ := flat.liquidation(""); liq != 0 {
		t.Fatal("liquidation with nothing open")
	}
}

// A stop-loss and a take-profit close at their price; a bar reaching both
// takes the loss.
func TestPaperStops(t *testing.T) {
	for _, c := range []struct {
		name    string
		side    int
		sl, tp  float64
		bar     market.Bar
		exit    float64
		why     paperExit
		stillIn bool
	}{
		{"long both", 1, 95, 110, market.Bar{O: 100, H: 111, L: 94, C: 105}, 95, exitStop, false},
		{"long target", 1, 95, 110, market.Bar{O: 100, H: 112, L: 99, C: 111}, 110, exitTarget, false},
		{"long gap down", 1, 95, 110, market.Bar{O: 90, H: 92, L: 89, C: 91}, 90, exitStop, false},
		{"short stop", -1, 105, 90, market.Bar{O: 100, H: 106, L: 99, C: 104}, 105, exitStop, false},
		{"short target", -1, 105, 90, market.Bar{O: 100, H: 101, L: 89, C: 90}, 90, exitTarget, false},
		{"inside", 1, 95, 110, market.Bar{O: 100, H: 109, L: 96, C: 101}, 0, 0, true},
	} {
		acct := newPaperAccount(10000, 1)
		acct.open("", c.side, 0.5, 100, 1)
		acct.Positions[0].SL, acct.Positions[0].TP = c.sl, c.tp
		c.bar.T = 2
		acct.onBar("", c.bar)
		if c.stillIn {
			if acct.only().Side == 0 {
				t.Errorf("%s: closed", c.name)
			}
			continue
		}
		if len(acct.Trades) != 1 || acct.Trades[0].Exit != c.exit || acct.Trades[0].Why != c.why {
			t.Errorf("%s: %+v", c.name, acct.Trades)
		}
	}
}

// Orders wait for their price: a limit fills at it or better, a stop at it
// or worse, where a bar opens past them at its open; one against a position
// opens another beside it.
func TestPaperOrders(t *testing.T) {
	for _, c := range []struct {
		name string
		kind orderKind
		side int
		at   float64
		bar  market.Bar
		fill float64
	}{
		{"limit buy", orderLimit, 1, 98, market.Bar{O: 99, H: 100, L: 97.5, C: 99}, 98},
		{"limit buy gap", orderLimit, 1, 98, market.Bar{O: 96, H: 97, L: 95, C: 96}, 96},
		{"limit sell", orderLimit, -1, 102, market.Bar{O: 101, H: 103, L: 100, C: 101}, 102},
		{"stop buy", orderStop, 1, 102, market.Bar{O: 101, H: 103, L: 100, C: 102.5}, 102},
		{"stop buy gap", orderStop, 1, 102, market.Bar{O: 104, H: 105, L: 103, C: 104}, 104},
		{"stop sell", orderStop, -1, 98, market.Bar{O: 99, H: 99.5, L: 97, C: 97.5}, 98},
	} {
		acct := newPaperAccount(10000, 1)
		if !acct.place("", c.kind, c.side, 0.5, c.at, 100, 1) {
			t.Fatalf("%s: not placed", c.name)
		}
		if acct.onBar("", market.Bar{T: 2, O: 100, H: 100.5, L: 99.5, C: 100}); acct.only().Side != 0 {
			t.Fatalf("%s: filled away from its price", c.name)
		}
		c.bar.T = 3
		if !acct.onBar("", c.bar) || acct.only().Side != c.side || acct.only().Entry != c.fill || len(acct.Orders) != 0 {
			t.Errorf("%s: %+v orders %v", c.name, acct.only(), acct.Orders)
		}
	}

	acct := newPaperAccount(10000, 1)
	acct.open("", 1, 0.5, 100, 1)
	acct.place("", orderLimit, -1, 0.5, 105, 100, 2)
	acct.onBar("", market.Bar{T: 3, O: 104, H: 106, L: 103, C: 105})
	if len(acct.Positions) != 2 || acct.Positions[0].Side != 1 || acct.Positions[1].Side != -1 || acct.Positions[1].Entry != 105 || len(acct.Trades) != 0 {
		t.Fatalf("a sell limit beside a long: %+v %+v", acct.Positions, acct.Trades)
	}
	acct.closeAll("", 0, 105, 4, exitManual)
	acct.place("", orderLimit, 1, 0.5, 90, 100, 4)
	acct.cancel(acct.Orders[0].ID)
	if acct.busy() {
		t.Fatal("cancelled order still waits")
	}
}

// Reverse closes and opens the other way; the account's newest act locks
// the replay from stepping back past it.
func TestPaperReverseAndLock(t *testing.T) {
	acct := newPaperAccount(10000, 2)
	acct.open("", 1, 0.5, 100, 10)
	qty := acct.only().Qty
	if !acct.reverse("", 101, 20) || acct.only().Side != -1 || !almostEq(acct.only().Qty, qty, 1e-9) || len(acct.Trades) != 1 {
		t.Fatalf("reversed: %+v", acct.only())
	}
	acct.place("", orderStop, 1, 0.25, 110, 101, 30)
	if acct.lockedAt() != 30 {
		t.Fatalf("locked at %d", acct.lockedAt())
	}
	st := acct.stats("", 101)
	if st.TotalTrades != 1 || st.Losses+st.Wins != 1 || len(st.EquityCurve) != 3 {
		t.Fatalf("stats %+v", st)
	}
}

// In a replay with 100x, a bar falling through the liquidation price
// closes the long as the replay steps to it.
func TestReplayLiquidates(t *testing.T) {
	a := testApp()
	a.set.Paper.Acct.Leverage = 100
	bars := fakeBars(50, 3_600_000)
	for i := range bars {
		bars[i].O, bars[i].H, bars[i].L, bars[i].C = 100, 100.1, 99.9, 100
	}
	bars[41].L, bars[41].C = 98, 98.5
	a.bars = bars
	a.cutAt(39)
	a.replayOrder(1)
	if a.replay.sim.only().Side != 1 || a.replay.sim.Leverage != 100 {
		t.Fatalf("not long at 100x: %+v", a.replay.sim)
	}
	a.replayStep(1)
	if a.replay.sim.only().Side != 1 {
		t.Fatal("liquidated by a quiet bar")
	}
	a.replayStep(1)
	if len(a.replay.sim.Trades) != 1 || a.replay.sim.Trades[0].Why != exitLiquidated {
		t.Fatalf("after the fall: %+v", a.replay.sim)
	}
	if a.replayStep(-1) || a.replay.cut != 41 {
		t.Fatalf("stepped back past the liquidation to %d", a.replay.cut)
	}
}

// The live account, its positions in their markets, stops, orders, record
// and prices heard, is kept in the settings file.
func TestPaperKept(t *testing.T) {
	set := defaultSettings()
	acct := &set.Paper.Acct
	*acct = newPaperAccount(25000, 5)
	acct.open("US:AAPL", 1, 0.5, 200, 1)
	acct.closeAll("US:AAPL", 0, 210, 2, exitManual)
	acct.open("US:AAPL", 1, 0.25, 205, 3)
	acct.Positions[0].SL, acct.Positions[0].TP = 190, 230
	acct.place("US:MSFT", orderLimit, 1, 0.1, 395, 400, 4)
	set.Paper.On, set.Paper.Size = true, 0.25
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettings(file, set); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(file).Paper
	if !got.On || got.Size != 0.25 || got.Acct.only() != acct.only() || got.Acct.Marks["US:MSFT"] != 400 || len(got.Acct.Orders) != 1 ||
		got.Acct.Orders[0] != acct.Orders[0] || len(got.Acct.Trades) != 1 || got.Acct.Trades[0] != acct.Trades[0] ||
		got.Acct.Cash != acct.Cash || got.Acct.Initial != 25000 || got.Acct.Leverage != 5 {
		t.Fatalf("kept %+v\nwant %+v", got.Acct, *acct)
	}
	if fresh := loadSettings(filepath.Join(t.TempDir(), "none.json")).Paper.Acct; fresh.Initial != paperDefaultCapital || fresh.Leverage != 1 || fresh.Cash != paperDefaultCapital {
		t.Fatalf("a first run's account %+v", fresh)
	}
}

// 模拟交易 in the tools menu shows the bar; 买入 goes long on the chart's
// market, drawn on it; a stop-loss set from the bar closes it when the price
// heard reaches it; a limit order waits, drawn, and fills on the price.
func TestPaperTradingLive(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	tt := newTester(a, true)
	k := paletteFor(true)
	click(t, tt, "工具")
	click(t, tt, "模拟交易")
	if !a.set.Paper.On {
		t.Fatal("not on")
	}
	fits := func(w int) {
		t.Helper()
		tt.Resize(float32(w), 820)
		tt.Frame()
		tt.Frame()
		bar, ok := tt.Find("模拟交易")
		if !ok || bar.X < a.bounds.X-1 || bar.X+bar.W > a.bounds.X+a.plotW+1 {
			t.Fatalf("%dpx: bar %+v over plot %.0f..%.0f", w, bar, a.bounds.X, a.bounds.X+a.plotW)
		}
	}
	fits(1320)
	if !tt.HasText("权益 $10,000") {
		t.Fatalf("no equity in %v", tt.Texts())
	}

	price := a.bars[len(a.bars)-1].C
	click(t, tt, "买入")
	acct := &a.set.Paper.Acct
	if acct.only().Side != 1 || acct.only().Entry != price || acct.only().Symbol != "BTCUSDT" {
		t.Fatalf("after 买入: %+v", acct.only())
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	ey := chartTop(a) + a.shown.y(price, a.axis)
	if px := inkIn(tt, ui.Rect{X: chartLeft(a) + 4, Y: ey - 2, W: a.plotW - 8, H: 5}, k.up); px < 100 {
		t.Fatalf("no entry line at y=%.1f: %d pixels", ey, px)
	}
	fits(960)
	tt.Resize(1320, 820)
	tt.Frame()

	click(t, tt, "给持仓设止损和止盈")
	a.paper.sl = formatPrice(price*1.01, 2)
	click(t, tt, "设置")
	if a.paper.err == "" || acct.only().SL != 0 {
		t.Fatal("a long's stop loss above the price taken without a word")
	}
	sl := price * 0.99
	a.paper.sl = formatPrice(sl, 2)
	click(t, tt, "设置")
	if acct.only().SL == 0 || a.paper.stops {
		t.Fatalf("stop loss not set: %+v, err %q", acct.only(), a.paper.err)
	}
	a.onPrice("ETHUSDT", 1) // another market's price
	a.onPrice("BTCUSDT", price*0.995)
	if acct.only().Side != 1 {
		t.Fatal("closed above the stop loss")
	}
	a.onPrice("BTCUSDT", price*0.98)
	if acct.only().Side != 0 || len(acct.Trades) != 1 || acct.Trades[0].Why != exitStop {
		t.Fatalf("the stop loss did not close it: %+v", acct.Trades)
	}
	tt.Frame() // the bar, without the position's buttons, is narrower

	click(t, tt, "订单类型")
	click(t, tt, "限价")
	if a.paper.kind != 1 || a.paper.price == "" {
		t.Fatalf("limit chosen: %+v", a.paper)
	}
	limit := price * 0.97
	a.paper.price = formatPrice(limit, 2)
	click(t, tt, "买入")
	if len(acct.Orders) != 1 || acct.only().Side != 0 || !tt.HasText("挂单 1") {
		t.Fatalf("limit order: %+v", acct.Orders)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	ly := chartTop(a) + a.shown.y(acct.Orders[0].Price, a.axis)
	if px := inkIn(tt, ui.Rect{X: chartLeft(a) + 4, Y: ly - 9, W: 120, H: 18}, k.up); px < 100 {
		t.Fatalf("no order line at y=%.1f: %d pixels", ly, px)
	}
	shot(t, tt, "paper-live-dark")
	a.onPrice("BTCUSDT", limit*0.999)
	if acct.only().Side != 1 || len(acct.Orders) != 0 || acct.only().Entry != limit*0.999 {
		t.Fatalf("limit not filled: %+v", acct.only())
	}
	tt.Frame()

	click(t, tt, "模拟交易统计")
	if !acct.ReportOpen || !a.modalOpen() || !tt.HasText("模拟交易统计") || !tt.HasText("止损") {
		t.Fatalf("report: %v", tt.Texts())
	}
	shot(t, tt, "paper-live-report-dark")
	click(t, tt, "关闭")
	click(t, tt, "关闭模拟交易")
	if a.set.Paper.On || acct.only().Side != 1 {
		t.Fatalf("closing the bar: on %v, position %+v", a.set.Paper.On, acct.only())
	}
	if tt.HasText("权益 $10,000") {
		t.Fatal("bar still shown")
	}
}

// With more than one chart, the one live bar is on the active chart: its
// leverage, initial balance and orders work there, and it follows a click
// on another chart.
func TestPaperBarMultiChart(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "1h"})
	a.set.Paper.On = true
	tt := newTester(a, true)
	acct := &a.set.Paper.Acct
	inCell := func(i int) {
		t.Helper()
		bar, ok := tt.Find("模拟交易")
		r := a.cells[i].bounds
		if !ok || bar.X < r.X || bar.X+bar.W > r.X+r.W {
			t.Fatalf("bar %+v not on chart %d %+v", bar, i, r)
		}
	}
	inCell(0)
	click(t, tt, "杠杆与初始资金")
	click(t, tt, "10x")
	if acct.Leverage != 10 || !a.paper.lev {
		t.Fatalf("leverage %v, menu open %v", acct.Leverage, a.paper.lev)
	}
	a.paper.capital = "50000"
	click(t, tt, "按此资金重置账户")
	if acct.Initial != 50000 || acct.Leverage != 10 || a.paper.lev {
		t.Fatalf("reset: initial %v leverage %v, err %q", acct.Initial, acct.Leverage, a.paper.err)
	}

	r := a.cells[1].bounds
	tt.Press(testPoint(r.X+100, r.Y+200), 0)
	tt.Release(testPoint(r.X+100, r.Y+200))
	tt.Frame()
	tt.Frame()
	inCell(1)
	click(t, tt, "杠杆与初始资金")
	click(t, tt, "5x")
	click(t, tt, "杠杆与初始资金")
	click(t, tt, "买入")
	if acct.Leverage != 5 || acct.only().Side != 1 || acct.only().Symbol != "ETHUSDT" {
		t.Fatalf("on the second chart: leverage %v, %+v", acct.Leverage, acct.only())
	}
}

// The live bar and its menus have no Chinese in English.
func TestPaperTradingEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.set.Paper.On = true
	tt := newTester(a, false)
	noChinese := func(where string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		for _, s := range tt.Texts() {
			if han(s) {
				t.Errorf("%s showed Chinese: %q", where, s)
			}
		}
	}
	noChinese("flat")
	click(t, tt, "Buy")
	click(t, tt, "Set the position's stop loss and take profit")
	noChinese("stops menu")
	click(t, tt, "Leverage and initial balance")
	noChinese("leverage menu")
	a.paper.lev = false
	click(t, tt, "Order type")
	click(t, tt, "Limit")
	a.paper.price = formatPrice(a.bars[len(a.bars)-1].C*0.9, 2)
	click(t, tt, "Sell")
	noChinese("with an order")
	click(t, tt, "Paper trading report")
	noChinese("report")
}

// The live account holds many positions, in many markets (#163): each 买入
// opens one of its own; on another market's chart 买入 opens there, the
// first market's positions kept, its prices followed and its stops filled
// as they come; 平仓 closes the chart's market's alone, and the report
// lists every market's.
func TestPaperManyPositionsAndMarkets(t *testing.T) {
	a := layoutApp("2h", [2]string{"ETHUSDT", "1h"})
	a.set.DrawTools, a.set.Paper.On, a.set.Paper.Size = false, true, 0.25
	tt := newTester(a, true)
	acct := &a.set.Paper.Acct
	click(t, tt, "买入")
	click(t, tt, "买入")
	btc := acct.in("BTCUSDT")
	if len(btc) != 2 || btc[0].ID == btc[1].ID {
		t.Fatalf("two 买入: %+v", acct.Positions)
	}
	if tt.HasText("止盈止损") {
		t.Fatal("the bar's stops menu with two positions: each sets its own on the chart")
	}
	btcPrice := a.bars[len(a.bars)-1].C

	r := a.cells[1].bounds
	tt.Press(testPoint(r.X+100, r.Y+200), 0)
	tt.Release(testPoint(r.X+100, r.Y+200))
	tt.Frame()
	tt.Frame()
	click(t, tt, "买入")
	if eth := acct.in("ETHUSDT"); len(eth) != 1 || len(acct.in("BTCUSDT")) != 2 {
		t.Fatalf("买入 on ETH: %+v", acct.Positions)
	}
	if q := a.quotedSymbols(); !slices.Contains(q, "BTCUSDT") || !slices.Contains(q, "ETHUSDT") {
		t.Fatalf("prices followed %v", q)
	}
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	for i, want := range []string{"BTCUSDT", "ETHUSDT"} {
		a.on(a.cells[i], func() {
			if len(a.paperHits) == 0 {
				t.Fatalf("the %s chart has no tags", want)
			}
			for _, h := range a.paperHits {
				if p := acct.position(h.id); p == nil || p.Symbol != want {
					t.Fatalf("the %s chart has a tag of %+v", want, p)
				}
			}
		})
	}

	if !acct.setStop(btc[0].ID, false, btcPrice*1.02, btcPrice) {
		t.Fatal("no take-profit")
	}
	a.onPrice("BTCUSDT", btcPrice*1.03)
	if len(acct.Trades) != 1 || acct.Trades[0].Symbol != "BTCUSDT" || acct.Trades[0].Why != exitTarget || len(acct.in("BTCUSDT")) != 1 {
		t.Fatalf("BTC's take-profit off its chart: %+v", acct.Trades)
	}

	tt.Frame()
	tt.Frame()
	click(t, tt, "平仓")
	if len(acct.in("ETHUSDT")) != 0 || len(acct.in("BTCUSDT")) != 1 {
		t.Fatalf("平仓 on ETH: %+v", acct.Positions)
	}

	acct.ReportOpen = true
	a.publishUI()
	tt.Frame()
	if !tt.HasText(lang.F("%s · %s · 持仓数量 %s", "BTC/USDT", lang.T("多"), strconv.FormatFloat(acct.in("BTCUSDT")[0].Qty, 'f', -1, 64))) {
		t.Fatalf("report without the BTC position: %v", tt.Texts())
	}
	shot(t, tt, "paper-many-markets-report")
}
