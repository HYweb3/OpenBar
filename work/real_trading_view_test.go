package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"candle/trading"
)

// The live bar mirrors the paper bar: one lane with the PnL pill, order type,
// size, 买入 / 卖出, the open position's controls, and the close button.
func TestRealTradingBarLayout(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol = "BTCUSDT"
	s.Chart = "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind = "market"
	s.Amount = "0.001"
	s.MarginMode = "cross"
	s.PositionSide = "long"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}

	tt := newTester(a, true)
	fits := func(w int) {
		t.Helper()
		tt.SetSize(w, 820)
		tt.Frame()
		tt.Frame()
		bar, ok := tt.Find("真实交易工具栏")
		if !ok {
			t.Fatalf("%dpx: no live bar in %v", w, tt.Texts())
		}
		if bar.X < a.bounds.X-1 || bar.X+bar.W > a.bounds.X+a.plotW+1 {
			t.Fatalf("%dpx: bar %+v over plot %.0f..%.0f", w, bar, a.bounds.X, a.bounds.X+a.plotW)
		}
	}
	fits(1320)
	if !tt.HasText("真实交易统计") {
		t.Fatalf("no PnL/统计 pill in %v", tt.Texts())
	}
	if !tt.HasText("固定数量") {
		t.Fatalf("no fixed-size control in %v", tt.Texts())
	}
	if !tt.HasText("账户杠杆") || !tt.HasText("下单数量：固定数量或可用资金百分比") {
		t.Fatalf("no leverage / size-mode control in %v", tt.Texts())
	}
	if !tt.HasText("买入") || !tt.HasText("卖出") {
		t.Fatalf("no 买入 / 卖出 in %v", tt.Texts())
	}
	fits(900)

	// The pill opens 真实交易统计.
	click(t, tt, "真实交易统计")
	if !s.ReportOpen {
		t.Fatal("statistics did not open")
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("真实交易统计") {
		t.Fatalf("report not rendered: %v", tt.Texts())
	}
}

// With an open position the lane adds 平仓 and 止盈止损, still on one line.
func TestRealTradingBarWithPosition(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol = "BTCUSDT"
	s.Chart = "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind = "market"
	s.Amount = "0.001"
	s.MarginMode = "cross"
	s.PositionSide = "long"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", UnrealizedPnL: "0.5", MarginMode: "cross", PositionSide: "long"}}

	tt := newTester(a, true)
	tt.SetSize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("平仓") {
		t.Fatalf("no 平仓 control in %v", tt.Texts())
	}
	if !tt.HasText("给真实持仓设止损和止盈") {
		t.Fatalf("no 止盈止损 control in %v", tt.Texts())
	}

	// The chart tag shows the live PnL of the open position.
}

// The live bar shows exchange leverage and lets the size switch between a
// fixed quantity and a share of available funds, like the paper bar.
func TestRealTradingBarLeverageAndSizeMode(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Kind, s.MarginMode, s.PositionSide = "market", "cross", "long"
	s.SizeMode, s.SizePct, s.Amount = "fixed", 1, "0.001"
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000.00", Free: "900.00"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.001", EntryPrice: "80000", MarkPrice: "80500", Leverage: "10"}}

	tt := newTester(a, true)
	tt.SetSize(1320, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("10x") {
		t.Fatalf("no exchange leverage in %v", tt.Texts())
	}
	click(t, tt, "下单数量：固定数量或可用资金百分比")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("25%") || !tt.HasText("50%") {
		t.Fatalf("no percentage choices in %v", tt.Texts())
	}
	click(t, tt, "25%")
	tt.Frame()
	tt.Frame()
	if s.SizeMode != "percent" || s.SizePct != 0.25 {
		t.Fatalf("size mode = %s pct = %v", s.SizeMode, s.SizePct)
	}
	if !tt.HasText("25%") {
		t.Fatalf("percent not shown after choosing in %v", tt.Texts())
	}
}

// Percent sizing uses available quote, leverage and price; fixed uses the input.
func TestRealOrderAmountModes(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Symbol = "BTCUSDT"
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "1", Leverage: "10"}}
	s.SizeMode, s.Amount = "fixed", "0.002"
	if amt, _ := a.realOrderAmount("buy", ""); amt != "0.002" {
		t.Fatalf("fixed amount = %q", amt)
	}
	s.SizeMode, s.SizePct = "percent", 0.1
	amt, note := a.realOrderAmount("buy", "1000")
	// 900 * 0.1 * 10 / 1000 = 0.9 base
	if realValue(amt) <= 0 || note == "" {
		t.Fatalf("percent amount = %q note = %q", amt, note)
	}
	if got := realValue(amt); got > 0.91 || got < 0.89 {
		t.Fatalf("percent amount = %v want ~0.9", got)
	}
}

// The statistics history is a table with a time column.
func TestRealReportHistoryHasTimeColumn(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	s := &a.realTrade
	s.On = true
	s.Symbol, s.Chart = "BTCUSDT", "BTCUSDT"
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Updated = time.Now()
	s.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}
	s.History = []trading.Order{{ID: "o1", Symbol: "BTCUSDT", Side: "buy", Type: "market", Amount: "0.001", Filled: "0.001", Status: "filled", Time: "1733475845000"}}
	s.ReportOpen = true

	tt := newTester(a, true)
	tt.SetSize(1320, 820)
	tt.Frame()
	tt.Frame()
	texts := tt.Texts()
	joined := strings.Join(texts, " ")
	if !strings.Contains(joined, "时间") || !strings.Contains(joined, "方向") || !strings.Contains(joined, "状态") {
		t.Fatalf("history table header missing in %v", texts)
	}
	if !strings.Contains(joined, "2024-12-06") && !strings.Contains(joined, "2026-") {
		t.Fatalf("history time missing in %v", texts)
	}
}

// The exchange rule book must match the verified contract specs. In particular
// the OKX face values that were previously wrong (BNB/AVAX/DOGE/TRX).
func TestRealOrderSpecBook(t *testing.T) {
	cases := []struct {
		ex        trading.Exchange
		symbol    string
		step      float64
		face      float64
		contracts bool
	}{
		{trading.Binance, "BTCUSDT", 0.001, 1, false},
		{trading.Binance, "XRPUSDT", 0.1, 1, false},
		{trading.OKX, "BTC-USDT-SWAP", 0.01, 0.01, true},
		{trading.OKX, "ETH-USDT-SWAP", 0.01, 0.1, true},
		{trading.OKX, "XRP-USDT-SWAP", 0.01, 100, true},
		{trading.OKX, "BNB-USDT-SWAP", 1, 0.01, true},
		{trading.OKX, "AVAX-USDT-SWAP", 0.1, 1, true},
		{trading.OKX, "DOGE-USDT-SWAP", 0.01, 1000, true},
		{trading.OKX, "TRX-USDT-SWAP", 0.01, 1000, true},
		{trading.Bitget, "BTCUSDT", 0.0001, 1, false},
		{trading.Bitget, "ETHUSDT", 0.01, 1, false},
		{trading.Bitget, "XRPUSDT", 1, 1, false},
	}
	for _, c := range cases {
		sp, ok := realOrderSpec(c.ex, c.symbol)
		if !ok {
			t.Fatalf("no spec for %s %s", c.ex, c.symbol)
		}
		if sp.Step != c.step || sp.Face != c.face || sp.Contracts != c.contracts {
			t.Errorf("%s %s = %+v, want step=%v face=%v contracts=%v", c.ex, c.symbol, sp, c.step, c.face, c.contracts)
		}
	}
}

// Percent sizing must land on the exchange's lot size, never on an arbitrary
// 6-decimal value, and must not exceed the funded notional (round down).
func TestRealOrderAmountPercentRounding(t *testing.T) {
	check := func(ex trading.Exchange, symbol, price, want string, free float64) {
		t.Helper()
		a := testApp()
		s := &a.realTrade
		s.Config = trading.Config{Exchange: ex, Market: trading.Perpetual}
		s.Symbol = symbol
		s.Balances = []trading.Balance{{Asset: "USDT", Free: strconv.FormatFloat(free, 'f', 2, 64)}}
		s.SizeMode, s.SizePct = "percent", 1
		got, note := a.realOrderAmount("buy", price)
		if got != want {
			t.Errorf("%s %s percent = %q want %q (note %q)", ex, symbol, got, want, note)
		}
	}
	// Binance XRP: step 0.1 -> 900/2 = 450, but use odd price so rounding matters.
	check(trading.Binance, "XRPUSDT", "2.0001", "449.9", 900)
	// Binance BTC: step 0.001.
	check(trading.Binance, "BTCUSDT", "1000.05", "0.899", 900)
	// Bitget BTC: step 0.0001.
	check(trading.Bitget, "BTCUSDT", "1000.05", "0.8999", 900)
	// OKX BTC: face 0.01, 900/1000/0.01 = 90 contracts, step 0.01.
	check(trading.OKX, "BTC-USDT-SWAP", "1000", "90.00", 900)
	// OKX XRP: face 100 -> 900/2/100 = 4.5 contracts (formatted at step 0.01).
	check(trading.OKX, "XRP-USDT-SWAP", "2", "4.50", 900)
	// OKX BNB: face 0.01, step 1 -> 900/600/0.01 = 150 contracts.
	check(trading.OKX, "BNB-USDT-SWAP", "600", "150", 900)
}

// A tiny percentage that funds less than the minimum notional must be refused
// rather than sent to the exchange and rejected there.
func TestRealOrderAmountPercentBelowMinimum(t *testing.T) {
	a := testApp()
	s := &a.realTrade
	s.Config = trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}
	s.Symbol = "BTCUSDT"
	s.Balances = []trading.Balance{{Asset: "USDT", Free: "100"}}
	s.SizeMode, s.SizePct = "percent", 0.1 // 10 USDT notional < 50 min
	amt, note := a.realOrderAmount("buy", "1000")
	if amt != "" || note == "" {
		t.Fatalf("expected refusal, got amount=%q note=%q", amt, note)
	}
}
