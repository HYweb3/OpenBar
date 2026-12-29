package main

import (
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"candle/trading"
)

func TestComputeRealStatsHedgeLongAndShort(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", PositionSide: "long", Filled: "0.1", AvgPrice: "100", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", PositionSide: "long", Filled: "0.05", AvgPrice: "110", Status: "filled", Time: "1700000001000", ReduceOnly: true},
		{ID: "3", Symbol: "BTCUSDT", Side: "sell", PositionSide: "short", Filled: "0.1", AvgPrice: "200", Status: "filled", Time: "1700000002000"},
		{ID: "4", Symbol: "BTCUSDT", Side: "buy", PositionSide: "short", Filled: "0.1", AvgPrice: "190", Status: "filled", Time: "1700000003000", ReduceOnly: true},
	}
	// Long: +0.5; short: +1.0; total +1.5.
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 101.5, 0)
	if math.Abs(st.RealizedPnL-1.5) > 1e-9 {
		t.Fatalf("realized PnL = %v, want 1.5", st.RealizedPnL)
	}
	if st.TotalTrades != 2 || st.Wins != 2 || st.Losses != 0 {
		t.Fatalf("trades=%d wins=%d losses=%d", st.TotalTrades, st.Wins, st.Losses)
	}
	if math.Abs(st.WinRate-100) > 1e-9 {
		t.Fatalf("win rate = %v, want 100", st.WinRate)
	}
	if math.Abs(st.PnLByOrder["2"]-0.5) > 1e-9 || math.Abs(st.PnLByOrder["4"]-1) > 1e-9 {
		t.Fatalf("per-order PnL = %v", st.PnLByOrder)
	}
	if math.Abs(st.Initial-100) > 1e-9 {
		t.Fatalf("initial = %v, want 100", st.Initial)
	}
	if len(st.EquityCurve) != 3 || math.Abs(st.EquityCurve[0]-100) > 1e-9 || math.Abs(st.EquityCurve[2]-101.5) > 1e-9 {
		t.Fatalf("equity curve = %v", st.EquityCurve)
	}
}

func TestComputeRealStatsNetFIFOAndDrawdown(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "100", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "120", Status: "filled", Time: "1700000001000"},
		{ID: "3", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "110", Status: "filled", Time: "1700000002000"},
		{ID: "4", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "90", Status: "filled", Time: "1700000003000"},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 100, 0)
	if math.Abs(st.RealizedPnL) > 1e-9 { // +20 -20
		t.Fatalf("realized PnL = %v, want 0", st.RealizedPnL)
	}
	if st.TotalTrades != 2 || st.Wins != 1 || st.Losses != 1 || math.Abs(st.WinRate-50) > 1e-9 {
		t.Fatalf("trades=%d wins=%d losses=%d win=%v", st.TotalTrades, st.Wins, st.Losses, st.WinRate)
	}
	if math.Abs(st.ProfitFactor-1) > 1e-9 {
		t.Fatalf("profit factor = %v, want 1", st.ProfitFactor)
	}
	// Initial 100 -> peak 120 -> trough 100: a 16.67% drawdown.
	if math.Abs(st.MaxDrawdown-100.0/6.0) > 0.01 {
		t.Fatalf("max drawdown = %v, want ~16.67", st.MaxDrawdown)
	}
}

func TestComputeRealStatsOneWayReduceOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows string // side, quantity, price; "r" marks a reduce-only order
		want []float64
	}{
		{"round trips both ways", "buy 1 3000, sell 1 3100 r, sell 1 3200, buy 1 3150 r", []float64{100, 50}},
		{"closed in parts", "buy 2 100, sell 0.5 110 r, sell 1.5 120 r, sell 1 130, buy 1 125 r", []float64{5, 30, 5}},
		{"short closed in parts", "sell 2 100, buy 0.5 90 r, buy 1.5 80 r, buy 1 70, sell 1 75 r", []float64{5, 30, 5}},
		{"larger than the long", "buy 1 100, sell 3 110 r, buy 1 120, sell 1 125 r", []float64{10, 5}},
		{"larger than the short", "sell 1 100, buy 3 90 r, sell 1 80, buy 1 75 r", []float64{10, 5}},
		{"opened before the history", "sell 1 110 r, buy 1 100, sell 1 105 r", []float64{5}},
		{"plain and reduce-only closes", "buy 2 100, sell 1 110, sell 1 120 r, buy 1 100, sell 1 90", []float64{10, 20, -10}},
	} {
		for _, side := range []string{"net", ""} { // Bybit leaves the side out
			var orders []trading.Order
			for i, row := range strings.Split(tc.rows, ", ") {
				f := strings.Fields(row)
				orders = append(orders, trading.Order{
					ID: strconv.Itoa(i), Symbol: "ETHUSDT", Side: f[0], PositionSide: side, Filled: f[1], AvgPrice: f[2],
					Status: "filled", Time: strconv.Itoa(1700000000 + i), ReduceOnly: len(f) == 4,
				})
			}
			st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 1000, 0)
			var got []float64
			for _, tr := range st.Closed {
				got = append(got, math.Round(tr.PnL*1e6)/1e6)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s, position side %q: closed trades = %v, want %v", tc.name, side, got, tc.want)
			}
		}
	}
}

// A close without a position side still belongs to the leg when the account has no net position.
func TestComputeRealStatsReduceOnlyWithoutSideClosesLeg(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "ETHUSDT", Side: "buy", PositionSide: "long", Filled: "1", AvgPrice: "100", Status: "filled", Time: "1700000000"},
		{ID: "2", Symbol: "ETHUSDT", Side: "sell", Filled: "1", AvgPrice: "110", Status: "filled", Time: "1700000001", ReduceOnly: true},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 1000, 0)
	if st.TotalTrades != 1 || math.Abs(st.RealizedPnL-10) > 1e-9 {
		t.Fatalf("trades=%d realized PnL=%v, want 1 trade of 10", st.TotalTrades, st.RealizedPnL)
	}
}

// A close that names its leg leaves the net lots alone: here a fill from before the switch to hedge mode.
func TestComputeRealStatsReduceOnlyLegIgnoresNetLots(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "ETHUSDT", Side: "buy", PositionSide: "net", Filled: "1", AvgPrice: "50", Status: "filled", Time: "1700000000"},
		{ID: "2", Symbol: "ETHUSDT", Side: "buy", PositionSide: "long", Filled: "1", AvgPrice: "100", Status: "filled", Time: "1700000001"},
		{ID: "3", Symbol: "ETHUSDT", Side: "sell", PositionSide: "long", Filled: "1", AvgPrice: "110", Status: "filled", Time: "1700000002", ReduceOnly: true},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 1000, 0)
	if st.TotalTrades != 1 || math.Abs(st.RealizedPnL-10) > 1e-9 {
		t.Fatalf("trades=%d realized PnL=%v, want 1 trade of 10", st.TotalTrades, st.RealizedPnL)
	}
}

func TestComputeRealStatsOKXContractFaceValue(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "BTC-USDT-SWAP", Side: "buy", PositionSide: "long", Filled: "10", AvgPrice: "50000", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "BTC-USDT-SWAP", Side: "sell", PositionSide: "long", Filled: "10", AvgPrice: "51000", Status: "filled", Time: "1700000001000", ReduceOnly: true},
	}
	// 10 contracts x 0.01 BTC = 0.1 BTC, so +1000 price move yields +100 USDT.
	st := computeRealStats(trading.Config{Exchange: trading.OKX, Market: trading.Perpetual}, orders, 110, 0)
	if math.Abs(st.RealizedPnL-100) > 1e-9 {
		t.Fatalf("OKX realized PnL = %v, want 100", st.RealizedPnL)
	}
	if math.Abs(st.Closed[0].Qty-0.1) > 1e-9 {
		t.Fatalf("OKX close qty = %v, want 0.1 BTC", st.Closed[0].Qty)
	}
}

func TestComputeRealStatsExnessLotContractSize(t *testing.T) {
	orders := []trading.Order{
		// XAUUSD 0.1 lot = 10 troy ounces; +10 USD/oz => +100 USD.
		{ID: "1", Symbol: "XAUUSD", Side: "buy", PositionSide: "long", Filled: "0.1", AvgPrice: "2000", Status: "filled", Time: "1700000000000"},
		{ID: "2", Symbol: "XAUUSD", Side: "sell", PositionSide: "long", Filled: "0.1", AvgPrice: "2010", Status: "filled", Time: "1700000001000", ReduceOnly: true, PnL: "100.00", EntryPrice: "2000"},
		// EURUSD 1 lot = 100000 EUR; +0.005 USD/EUR => +500 USD.
		{ID: "3", Symbol: "EURUSDm", Side: "buy", PositionSide: "long", Filled: "1", AvgPrice: "1.1", Status: "filled", Time: "1700000002000"},
		{ID: "4", Symbol: "EURUSDm", Side: "sell", PositionSide: "long", Filled: "1", AvgPrice: "1.105", Status: "filled", Time: "1700000003000", ReduceOnly: true, PnL: "500.00", EntryPrice: "1.1"},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}, orders, 1100, 0)
	if math.Abs(st.RealizedPnL-600) > 1e-6 {
		t.Fatalf("Exness realized PnL = %v, want 600", st.RealizedPnL)
	}
	if math.Abs(st.PnLByOrder["2"]-100) > 1e-6 || math.Abs(st.PnLByOrder["4"]-500) > 1e-6 {
		t.Fatalf("Exness per-order PnL = %v", st.PnLByOrder)
	}
	if len(st.Closed) != 2 || math.Abs(st.Closed[0].Qty-10) > 1e-9 || math.Abs(st.Closed[1].Qty-100000) > 1e-6 {
		t.Fatalf("Exness closed qty = %+v", st.Closed)
	}
}

func TestExnessContractSize(t *testing.T) {
	cases := []struct {
		symbol string
		want   float64
		ok     bool
	}{
		{"XAUUSD", 100, true},
		{"XAUUSDm", 100, true},
		{"XAGUSD", 5000, true},
		{"XPTUSD", 100, true},
		{"USOIL", 1000, true},
		{"EURUSD", 100000, true},
		{"USDJPYc", 100000, true},
		{"DXY", 1000, true},
		{"BTCUSD", 0, false},
		{"USTEC", 0, false},
	}
	for _, c := range cases {
		got, ok := trading.ExnessContractSize(c.symbol)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("ExnessContractSize(%q) = %v, %v; want %v, %v", c.symbol, got, ok, c.want, c.ok)
		}
	}
}

func TestComputeRealStatsIgnoresOpenOrdersAndUsesAvgFillPrice(t *testing.T) {
	orders := []trading.Order{
		{ID: "open", Symbol: "BTCUSDT", Side: "buy", Amount: "1", Price: "100", Status: "new"},
		{ID: "entry", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "0", AvgPrice: "100.5", Status: "filled", Time: "1700000000000"},
		{ID: "exit", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "0", AvgPrice: "102.5", Status: "filled", Time: "1700000001000"},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 102, 0)
	if st.TotalTrades != 1 || math.Abs(st.RealizedPnL-2) > 1e-9 {
		t.Fatalf("trades=%d realized=%v", st.TotalTrades, st.RealizedPnL)
	}
	if _, ok := st.PnLByOrder["open"]; ok {
		t.Fatal("open order must not be counted")
	}
}

func TestOrderTimeValueSortsMissingLast(t *testing.T) {
	if trading.OrderTimeValue("1700000000000") != 1700000000000 {
		t.Fatal("epoch ms not parsed")
	}
	if trading.OrderTimeValue("") != 0 || trading.OrderTimeValue("n/a") != 0 {
		t.Fatal("missing time must map to zero")
	}
	if got := trading.OrderTimeText("1700000000000"); len(got) != 19 {
		t.Fatalf("time text = %q, want full date-time", got)
	}
}

// The order panel queries every symbol when its filter is empty. Pairing must
// stay inside each symbol; otherwise an ETH buy would be matched against a BTC
// sell and the per-order PnL would be nonsense.
func TestComputeRealStatsPairsPerSymbol(t *testing.T) {
	orders := []trading.Order{
		// BTC long: buy 1 @ 100, sell 1 @ 120 => +20
		{ID: "btc-in", Symbol: "BTCUSDT", Side: "buy", Filled: "1", Price: "100", Status: "filled", Time: "1700000000000"},
		// ETH long: buy 10 @ 50, sell 10 @ 40 => -100
		{ID: "eth-in", Symbol: "ETHUSDT", Side: "buy", Filled: "10", Price: "50", Status: "filled", Time: "1700000001000"},
		{ID: "btc-out", Symbol: "BTCUSDT", Side: "sell", Filled: "1", Price: "120", Status: "filled", Time: "1700000002000"},
		{ID: "eth-out", Symbol: "ETHUSDT", Side: "sell", Filled: "10", Price: "40", Status: "filled", Time: "1700000003000"},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Binance, Market: trading.Perpetual}, orders, 100, 0)
	if math.Abs(st.PnLByOrder["btc-out"]-20) > 1e-9 {
		t.Fatalf("BTC per-order PnL = %v, want +20", st.PnLByOrder["btc-out"])
	}
	if math.Abs(st.PnLByOrder["eth-out"]+100) > 1e-9 {
		t.Fatalf("ETH per-order PnL = %v, want -100", st.PnLByOrder["eth-out"])
	}
	if math.Abs(st.RealizedPnL+80) > 1e-9 {
		t.Fatalf("realized PnL = %v, want -80", st.RealizedPnL)
	}
	for _, tr := range st.Closed {
		if tr.Symbol == "BTCUSDT" && (math.Abs(tr.OpenPrice-100) > 1e-9 || math.Abs(tr.ClosePrice-120) > 1e-9) {
			t.Fatalf("BTC pair crossed symbols: %+v", tr)
		}
		if tr.Symbol == "ETHUSDT" && (math.Abs(tr.OpenPrice-50) > 1e-9 || math.Abs(tr.ClosePrice-40) > 1e-9) {
			t.Fatalf("ETH pair crossed symbols: %+v", tr)
		}
	}
}

// Exness's own figures are the live report's: a lot is not a unit, and a
// yen pair gains yen, so prices times lots are not the account's money.
func TestComputeRealStatsExnessProfits(t *testing.T) {
	orders := []trading.Order{
		{ID: "1", Symbol: "USDJPY", Side: "buy", Status: "filled", Filled: "1", AvgPrice: "150", Time: "2026-12-20T10:00:00Z"},
		{ID: "2", Symbol: "USDJPY", Side: "sell", Status: "filled", Filled: "1", AvgPrice: "150.3", Time: "2026-12-20T11:00:00Z", PnL: "199.60", EntryPrice: "150"},
		// Opened before the history starts: closed all the same.
		{ID: "3", Symbol: "XAUUSD", Side: "buy", Status: "filled", Filled: "0.1", AvgPrice: "2400", Time: "2026-12-20T12:00:00Z", PnL: "-50.00"},
	}
	st := computeRealStats(trading.Config{Exchange: trading.Exness, Market: trading.Perpetual}, orders, 1149.6, 0)
	if !almostEq(st.RealizedPnL, 149.6, 1e-9) || st.TotalTrades != 2 || st.Wins != 1 || st.Losses != 1 || !almostEq(st.Initial, 1000, 1e-9) {
		t.Fatalf("stats %+v", st)
	}
	if _, ok := st.PnLByOrder["1"]; ok || !almostEq(st.PnLByOrder["2"], 199.6, 1e-9) || !almostEq(st.PnLByOrder["3"], -50, 1e-9) {
		t.Fatalf("by order %v", st.PnLByOrder)
	}
	if tr := st.Closed[0]; tr.Side != "long" || tr.OpenPrice != 150 || tr.ClosePrice != 150.3 || !almostEq(tr.ReturnPct, 0.2, 1e-9) {
		t.Fatalf("the long %+v", tr)
	}
	if tr := st.Closed[1]; tr.Side != "short" || tr.OpenPrice != 0 || tr.ReturnPct != 0 {
		t.Fatalf("the short %+v", tr)
	}
}
