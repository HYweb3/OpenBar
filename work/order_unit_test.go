package main

import (
	"path/filepath"
	"testing"
	"time"

	"candle/trading"
)

// The dialog a live order is confirmed in says what its amount counts, as it
// is sent: 100 is 100 contracts of 10 XRP on Gate and 100 XRP on Binance, and
// on Bitget's spot market 100 USDT to buy with but 100 coins to sell.
func TestRealConfirmationNamesTheUnit(t *testing.T) {
	for _, c := range []struct {
		name, chart string
		ex          trading.Exchange
		market      trading.Market
		kind        string
		click, want string
	}{
		{"Gate perpetual", "GATE:XRP_USDT.P", trading.Gate, trading.Perpetual, "market", "买入", "100 张"},
		{"Binance perpetual", "XRPUSDT.P", trading.Binance, trading.Perpetual, "market", "买入", "100 基础币"},
		{"Gate spot", "GATE:XRP_USDT", trading.Gate, trading.Spot, "market", "买入", "100 基础币"},
		{"Bitget spot buy", "XRPUSDT", trading.Bitget, trading.Spot, "market", "买入", "100 计价币"},
		{"Bitget spot sell", "XRPUSDT", trading.Bitget, trading.Spot, "market", "卖出", "100 基础币"},
		{"Bitget spot limit", "XRPUSDT", trading.Bitget, trading.Spot, "limit", "买入", "100 基础币"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp()
			a.set.DrawTools = false
			a.file = filepath.Join(t.TempDir(), "settings.json")
			a.open(c.chart, "1h")
			a.loading, a.bars = false, fakeBars(600, 3_600_000)
			cfg := trading.Config{ID: "u", Name: "u", Default: true, Exchange: c.ex, Market: c.market, APIKey: "key", Secret: "secret", Passphrase: "pass"}
			a.trading.Profiles, a.trading.Config = []trading.Config{cfg}, cfg
			a.toggleRealTrading()
			s := &a.realTrade
			if !s.On {
				t.Fatalf("live trading did not start: %q", s.Message)
			}
			s.Querying, s.Updated = false, time.Now()
			s.Kind, s.SizeMode, s.Amount, s.Price = c.kind, "fixed", "100", "0.5"
			tt := newTester(a, true)
			defer tt.Close()
			tt.Resize(1320, 820)
			tt.Frame()
			tt.Frame()
			click(t, tt, c.click)
			if s.Pending == nil {
				t.Fatalf("not reviewed: %q", s.Message)
			}
			tt.Frame()
			if !tt.HasText(" · " + c.want) {
				t.Errorf("the entry does not say %q", c.want)
			}
			if c.market != trading.Perpetual {
				return
			}
			p := trading.Position{Symbol: s.Symbol, Side: "long", Amount: "100"}
			for _, kind := range []string{"close", "protect"} {
				a.reviewRealPosition(kind, p)
				a.publishUI()
				tt.Frame()
				if !tt.HasText("数量 " + c.want) {
					t.Errorf("%s does not say %q", kind, c.want)
				}
			}
			s.Pending, s.Editing = nil, &p
			a.publishUI()
			tt.Frame()
			if !tt.HasText("long · " + c.want) {
				t.Errorf("the stops' dialog does not say %q", c.want)
			}
		})
	}
}

// The API page counts positions in coins, and in contracts where it cannot.
func TestTradeQtyNamesTheUnit(t *testing.T) {
	for _, c := range []struct {
		ex           trading.Exchange
		symbol, want string
	}{
		{trading.Gate, "XRPUSDT", "1000 基础币"},
		{trading.Gate, "PEPEUSDT", "100 张"},
		{trading.Binance, "XRPUSDT", "100 基础币"},
	} {
		got := tradeQty(trading.Config{Exchange: c.ex, Market: trading.Perpetual}, trading.Position{Symbol: c.symbol, Amount: "100"})
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ex, c.symbol, got, c.want)
		}
	}
}
