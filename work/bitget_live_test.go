//go:build live

package main

// Real-money integration test for one Bitget account auto-trading several
// symbols and intervals. Gated by LIVE_BITGET=1; uses exchange-minimum sizes
// and always closes. Never committed into the normal test run (build tag live).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/pine"
	"candle/trading"
)

func bitgetLiveLast(t *testing.T, h *http.Client, symbol string) float64 {
	t.Helper()
	u := "https://api.bitget.com/api/v2/mix/market/ticker?symbol=" + symbol + "&productType=USDT-FUTURES"
	resp, err := h.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var jj struct {
		Data []struct {
			LastPr string `json:"lastPr"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&jj); err != nil {
		t.Fatal(err)
	}
	if len(jj.Data) == 0 {
		t.Fatalf("no ticker for %s", symbol)
	}
	var p float64
	fmt.Sscanf(jj.Data[0].LastPr, "%f", &p)
	if p <= 0 {
		t.Fatalf("bad price for %s: %s", symbol, jj.Data[0].LastPr)
	}
	return p
}

func TestBitgetLiveMultiSymbolAuto(t *testing.T) {
	if os.Getenv("LIVE_BITGET") != "1" {
		t.Skip("set LIVE_BITGET=1 to run the real-money test")
	}
	dry := os.Getenv("LIVE_BITGET_DRY") == "1"

	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Bitget && c.Market == trading.Perpetual && !c.Demo && strings.EqualFold(c.AccountMode, "classic") {
			cfg = c
			break
		}
	}
	if cfg.APIKey == "" {
		t.Fatal("no Bitget classic perpetual account found")
	}
	// Credentials are never logged. Only non-secret identity fields.
	t.Logf("ACCOUNT name=%s mode=%s exchange=%s market=%s", cfg.Name, cfg.AccountMode, cfg.Exchange, cfg.Market)

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 20 * time.Second}

	client, err := trading.NewClient(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	balances, err := client.Balances(ctx)
	if err != nil {
		t.Fatalf("balances: %v", err)
	}
	for _, b := range balances {
		t.Logf("BALANCE asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
	}
	posMode, err := client.PositionMode(ctx)
	if err != nil {
		t.Fatalf("position mode: %v", err)
	}
	t.Logf("POSITION_MODE %s", posMode)
	open0, err := client.Positions(ctx, "")
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	t.Logf("OPEN_BEFORE count=%d", len(open0))
	for _, p := range open0 {
		t.Logf("OPEN_BEFORE sym=%s side=%s amount=%s margin=%s ps=%s", p.Symbol, p.Side, p.Amount, p.MarginMode, p.PositionSide)
	}

	// Application wired to the real HTTP transport with synchronous spawn/post
	// so confirmRealTrade executes its goroutine inline and we can observe it.
	a := testApp()
	a.bin.HTTP = h
	a.spawn = func(f func()) { f() }
	a.set.TradeNotify.On = false
	a.set.TradeNotify.Webhook = ""
	a.set.AutoTrade.AllowShort = false
	a.set.AutoTrade.SL, a.set.AutoTrade.TP = "", ""
	a.set.AutoTrade.SizeMode = "fixed"

	s := &a.realTrade
	s.On = true
	s.Config = cfg
	s.identity = realIdentity{Config: cfg, Symbol: "BTCUSDT", Chart: "BTCUSDT"}
	s.PositionMode = posMode
	s.MarginMode = "cross"
	s.Balances = balances
	s.Positions = open0
	s.Updated = time.Now()

	type binCase struct {
		name, chart, native, interval, amount string
	}
	cases := []binCase{
		{"BTC-MA", "BTCUSDT.P", "BTCUSDT", "1h", "0.0002"},
		{"ETH-MA", "ETHUSDT.P", "ETHUSDT", "4h", "0.01"},
	}

	// Cleanup: force-close any residual positions from this test.
	defer func() {
		if dry {
			return
		}
		time.Sleep(800 * time.Millisecond)
		ps, e := client.Positions(ctx, "")
		if e != nil {
			t.Logf("CLEANUP positions error: %v", e)
			return
		}
		for _, p := range ps {
			if p.Symbol != "BTCUSDT" && p.Symbol != "ETHUSDT" {
				continue
			}
			t.Logf("CLEANUP residual sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
			if _, ce := client.Close(ctx, p); ce != nil {
				t.Logf("CLEANUP close %s failed: %v", p.Symbol, ce)
			}
		}
	}()

	type opened struct {
		run *autoTradeRuntime
		id  realIdentity
	}
	var openedRuns []opened

	for i, c := range cases {
		px := bitgetLiveLast(t, h, c.native)
		a.quotes[c.chart] = market.Ticker{Symbol: c.chart, Last: px}
		a.set.AutoTrade.Amount = c.amount

		run := &autoTradeRuntime{
			Key:   autoRunKey(int64(i+1), c.chart, c.interval),
			IndID: int64(i + 1), Native: c.native,
			Symbol: c.chart, Interval: c.interval,
			Strategy: c.name, On: true, Seen: map[string]bool{},
		}
		id, err := a.autoIdentityFor(run)
		if err != nil {
			t.Fatalf("identity %s: %v", c.chart, err)
		}
		run.Identity = id
		t.Logf("RUN strategy=%s chart=%s interval=%s native=%s identity.symbol=%s amount=%s price=%.4f",
			c.name, c.chart, c.interval, c.native, id.Symbol, c.amount, px)

		if id.Symbol != c.native {
			t.Fatalf("symbol mapping mismatch: %s != %s", id.Symbol, c.native)
		}
		if dry {
			// Mirror autoEntry's toolbar field setup without confirming the order.
			kind, mode, amount, symbol := s.Kind, s.SizeMode, s.Amount, s.Symbol
			s.Kind, s.SizeMode, s.Amount, s.Symbol = "market", "fixed", c.amount, c.native
			a.reviewAutoEntry(run, id, "buy", "", "")
			if s.Pending != nil {
				t.Logf("DRY_RUN pending kind=%s symbol=%s side=%s type=%s amount=%s posSide=%s margin=%s",
					s.Pending.Kind, s.Pending.Request.Symbol, s.Pending.Request.Side, s.Pending.Request.Type,
					s.Pending.Request.Amount, s.Pending.Request.PositionSide, s.Pending.Request.MarginMode)
				s.Pending = nil
			} else {
				t.Logf("DRY_RUN no pending; message=%s", s.Message)
			}
			s.Kind, s.SizeMode, s.Amount, s.Symbol = kind, mode, amount, symbol
			continue
		}

		// realAccountReady must be true right before each signal.
		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""

		sig := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "entry", ID: "L-" + c.native, Side: 1, Price: px, SL: math.NaN(), TP: math.NaN()}
		a.autoEntry(run, sig)
		t.Logf("ENTRY %s error=%q message=%s orders=%d last=%s", c.native, run.Error, s.Message, run.Orders, run.LastMessage)
		if run.Error != "" {
			t.Fatalf("entry %s: %s", c.native, run.Error)
		}
		openedRuns = append(openedRuns, opened{run, id})
		time.Sleep(700 * time.Millisecond)

		ps, pe := client.Positions(ctx, c.native)
		if pe != nil {
			t.Fatalf("verify positions %s: %v", c.native, pe)
		}
		found := false
		for _, p := range ps {
			if p.Symbol == c.native && p.Side == "long" {
				found = true
				t.Logf("POSITION_AFTER_ENTRY sym=%s side=%s amount=%s entry=%s mark=%s margin=%s ps=%s",
					p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice, p.MarginMode, p.PositionSide)
			}
		}
		if !found {
			t.Fatalf("no long position for %s after entry", c.native)
		}
	}

	if dry {
		t.Log("DRY_RUN complete: no real orders placed")
		return
	}

	// History recorded with strategy / symbol / interval.
	t.Logf("AUTO_ORDERS count=%d", len(a.autoOrders))
	for _, o := range a.autoOrders {
		t.Logf("AUTO_ORDER strategy=%s signal=%s action=%s symbol=%s interval=%s amount=%.6f price=%.4f account=%s",
			o.Strategy, o.Signal, o.Action, o.Symbol, o.Interval, o.Amount, o.Price, o.Account)
	}

	// Refresh the account-wide position list, then close each run's own market.
	all, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("refresh positions: %v", e)
	}
	s.Positions = all
	for _, op := range openedRuns {
		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""
		exit := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "exit", ID: "X-" + op.run.Native, Side: 1, Price: 0}
		a.autoExit(op.run, exit)
		t.Logf("EXIT %s error=%q message=%s orders=%d last=%s", op.run.Native, op.run.Error, s.Message, op.run.Orders, op.run.LastMessage)
		if op.run.Error != "" {
			t.Logf("WARNING exit %s: %s", op.run.Native, op.run.Error)
		}
		time.Sleep(700 * time.Millisecond)
	}

	time.Sleep(1000 * time.Millisecond)
	final, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("final positions: %v", e)
	}
	residual := 0
	for _, p := range final {
		if p.Symbol == "BTCUSDT" || p.Symbol == "ETHUSDT" {
			residual++
			t.Logf("RESIDUAL sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
		}
	}
	t.Logf("FINAL_RESIDUAL count=%d", residual)

	bal2, _ := client.Balances(ctx)
	for _, b := range bal2 {
		t.Logf("BALANCE_AFTER asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
	}

	if residual != 0 {
		t.Fatalf("expected zero residual positions, got %d", residual)
	}
}

// TestBitgetLiveStockPerpAuto verifies equity perpetuals (QQQUSDT / NVDAUSDT)
// can be auto-traded on the same Bitget classic account. Same gates and
// safety envelope as the crypto test; exchange-minimum sizes only.
func TestBitgetLiveStockPerpAuto(t *testing.T) {
	if os.Getenv("LIVE_BITGET") != "1" {
		t.Skip("set LIVE_BITGET=1 to run the real-money stock-perp test")
	}
	dry := os.Getenv("LIVE_BITGET_DRY") == "1"

	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Bitget && c.Market == trading.Perpetual && !c.Demo && strings.EqualFold(c.AccountMode, "classic") {
			cfg = c
			break
		}
	}
	if cfg.APIKey == "" {
		t.Fatal("no Bitget classic perpetual account found")
	}
	t.Logf("ACCOUNT name=%s mode=%s exchange=%s market=%s", cfg.Name, cfg.AccountMode, cfg.Exchange, cfg.Market)

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	client, err := trading.NewClient(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	balances, err := client.Balances(ctx)
	if err != nil {
		t.Fatalf("balances: %v", err)
	}
	for _, b := range balances {
		t.Logf("BALANCE asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
	}
	posMode, err := client.PositionMode(ctx)
	if err != nil {
		t.Fatalf("position mode: %v", err)
	}
	t.Logf("POSITION_MODE %s", posMode)
	open0, err := client.Positions(ctx, "")
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	t.Logf("OPEN_BEFORE count=%d", len(open0))

	a := testApp()
	a.bin.HTTP = h
	a.spawn = func(f func()) { f() }
	a.set.TradeNotify.On = false
	a.set.TradeNotify.Webhook = ""
	a.set.AutoTrade.AllowShort = false
	a.set.AutoTrade.SL, a.set.AutoTrade.TP = "", ""
	a.set.AutoTrade.SizeMode = "fixed"

	s := &a.realTrade
	s.On = true
	s.Config = cfg
	s.identity = realIdentity{Config: cfg, Symbol: "QQQUSDT", Chart: "QQQUSDT"}
	s.PositionMode = posMode
	s.MarginMode = "cross"
	s.Balances = balances
	s.Positions = open0
	s.Updated = time.Now()

	type binCase struct {
		name, chart, native, interval, amount string
	}
	cases := []binCase{
		{"QQQ-MA", "QQQUSDT.P", "QQQUSDT", "1h", "0.01"},
		{"NVDA-MA", "NVDAUSDT.P", "NVDAUSDT", "4h", "0.05"},
	}

	defer func() {
		if dry {
			return
		}
		time.Sleep(800 * time.Millisecond)
		ps, e := client.Positions(ctx, "")
		if e != nil {
			t.Logf("CLEANUP positions error: %v", e)
			return
		}
		for _, p := range ps {
			if p.Symbol != "QQQUSDT" && p.Symbol != "NVDAUSDT" {
				continue
			}
			t.Logf("CLEANUP residual sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
			if _, ce := client.Close(ctx, p); ce != nil {
				t.Logf("CLEANUP close %s failed: %v", p.Symbol, ce)
			}
		}
	}()

	type opened struct {
		run *autoTradeRuntime
		id  realIdentity
	}
	var openedRuns []opened

	for i, c := range cases {
		px := bitgetLiveLast(t, h, c.native)
		a.quotes[c.chart] = market.Ticker{Symbol: c.chart, Last: px}
		a.set.AutoTrade.Amount = c.amount

		// Percent sizing must also have a spec (the UI default mode).
		pamt, unit, notional, pe := trading.PercentAmount(trading.Bitget, c.native, px, 1000, 0.5, 1)
		t.Logf("SPEC %s amount=%s unit=%s notional=%.2f err=%v", c.native, pamt, unit, notional, pe)
		if pe != nil {
			t.Fatalf("no lot spec for %s in percent mode: %v", c.native, pe)
		}

		run := &autoTradeRuntime{
			Key:   autoRunKey(int64(100+i), c.chart, c.interval),
			IndID: int64(100 + i), Native: c.native,
			Symbol: c.chart, Interval: c.interval,
			Strategy: c.name, On: true, Seen: map[string]bool{},
		}
		id, err := a.autoIdentityFor(run)
		if err != nil {
			t.Fatalf("identity %s: %v", c.chart, err)
		}
		run.Identity = id
		t.Logf("RUN strategy=%s chart=%s interval=%s native=%s identity.symbol=%s amount=%s price=%.4f",
			c.name, c.chart, c.interval, c.native, id.Symbol, c.amount, px)
		if id.Symbol != c.native {
			t.Fatalf("symbol mapping mismatch: %s != %s", id.Symbol, c.native)
		}

		if dry {
			kind, mode, amount, symbol := s.Kind, s.SizeMode, s.Amount, s.Symbol
			s.Kind, s.SizeMode, s.Amount, s.Symbol = "market", "fixed", c.amount, c.native
			a.reviewAutoEntry(run, id, "buy", "", "")
			if s.Pending != nil {
				t.Logf("DRY_RUN pending kind=%s symbol=%s side=%s type=%s amount=%s posSide=%s margin=%s",
					s.Pending.Kind, s.Pending.Request.Symbol, s.Pending.Request.Side, s.Pending.Request.Type,
					s.Pending.Request.Amount, s.Pending.Request.PositionSide, s.Pending.Request.MarginMode)
				s.Pending = nil
			} else {
				t.Logf("DRY_RUN no pending; message=%s", s.Message)
			}
			s.Kind, s.SizeMode, s.Amount, s.Symbol = kind, mode, amount, symbol
			continue
		}

		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""

		sig := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "entry", ID: "L-" + c.native, Side: 1, Price: px, SL: math.NaN(), TP: math.NaN()}
		a.autoEntry(run, sig)
		t.Logf("ENTRY %s error=%q message=%s orders=%d last=%s", c.native, run.Error, s.Message, run.Orders, run.LastMessage)
		if run.Error != "" {
			t.Fatalf("entry %s: %s", c.native, run.Error)
		}
		openedRuns = append(openedRuns, opened{run, id})
		time.Sleep(700 * time.Millisecond)

		ps, pe := client.Positions(ctx, c.native)
		if pe != nil {
			t.Fatalf("verify positions %s: %v", c.native, pe)
		}
		found := false
		for _, p := range ps {
			if p.Symbol == c.native && p.Side == "long" {
				found = true
				t.Logf("POSITION_AFTER_ENTRY sym=%s side=%s amount=%s entry=%s mark=%s margin=%s ps=%s",
					p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice, p.MarginMode, p.PositionSide)
			}
		}
		if !found {
			t.Fatalf("no long position for %s after entry", c.native)
		}
	}

	if dry {
		t.Log("DRY_RUN complete: no real orders placed")
		return
	}

	t.Logf("AUTO_ORDERS count=%d", len(a.autoOrders))
	for _, o := range a.autoOrders {
		t.Logf("AUTO_ORDER strategy=%s signal=%s action=%s symbol=%s interval=%s amount=%.6f price=%.4f account=%s",
			o.Strategy, o.Signal, o.Action, o.Symbol, o.Interval, o.Amount, o.Price, o.Account)
	}

	all, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("refresh positions: %v", e)
	}
	s.Positions = all
	for _, op := range openedRuns {
		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""
		exit := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "exit", ID: "X-" + op.run.Native, Side: 1, Price: 0}
		a.autoExit(op.run, exit)
		t.Logf("EXIT %s error=%q message=%s orders=%d last=%s", op.run.Native, op.run.Error, s.Message, op.run.Orders, op.run.LastMessage)
		if op.run.Error != "" {
			t.Logf("WARNING exit %s: %s", op.run.Native, op.run.Error)
		}
		time.Sleep(700 * time.Millisecond)
	}

	time.Sleep(1000 * time.Millisecond)
	final, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("final positions: %v", e)
	}
	residual := 0
	for _, p := range final {
		if p.Symbol == "QQQUSDT" || p.Symbol == "NVDAUSDT" {
			residual++
			t.Logf("RESIDUAL sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
		}
	}
	t.Logf("FINAL_RESIDUAL count=%d", residual)

	bal2, _ := client.Balances(ctx)
	for _, b := range bal2 {
		t.Logf("BALANCE_AFTER asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
	}
	if residual != 0 {
		t.Fatalf("expected zero residual positions, got %d", residual)
	}
}

// binanceLiveLast reads a Binance USDⓈ-M (including TRADIFI equity) price.
func binanceLiveLast(t *testing.T, h *http.Client, symbol string) float64 {
	t.Helper()
	u := "https://fapi.binance.com/fapi/v1/ticker/price?symbol=" + symbol
	resp, err := h.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var jj struct {
		Price string `json:"price"`
		Msg   string `json:"msg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&jj); err != nil {
		t.Fatal(err)
	}
	var p float64
	fmt.Sscanf(jj.Price, "%f", &p)
	if p <= 0 {
		t.Fatalf("bad price for %s: %s %s", symbol, jj.Price, jj.Msg)
	}
	return p
}

// TestBinanceLiveStockPerpAuto verifies Binance TRADIFI_PERPETUAL equity
// contracts (QQQUSDT / NVDAUSDT) can be auto-traded on one real account.
// Gated by LIVE_BINANCE=1; LIVE_BINANCE_DRY=1 previews without mutations.
func TestBinanceLiveStockPerpAuto(t *testing.T) {
	if os.Getenv("LIVE_BINANCE") != "1" {
		t.Skip("set LIVE_BINANCE=1 to run the real-money Binance stock-perp test")
	}
	dry := os.Getenv("LIVE_BINANCE_DRY") == "1"

	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Binance && c.Market == trading.Perpetual && !c.Demo && c.Name == "bn-api333-2626" {
			cfg = c
			break
		}
	}
	if cfg.APIKey == "" {
		t.Fatal("no bn-api333-2626 perpetual account found")
	}
	t.Logf("ACCOUNT name=%s exchange=%s market=%s", cfg.Name, cfg.Exchange, cfg.Market)

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	client, err := trading.NewClient(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	balances, err := client.Balances(ctx)
	if err != nil {
		t.Fatalf("balances: %v", err)
	}
	for _, b := range balances {
		if b.Asset == "USDT" {
			t.Logf("BALANCE asset=%s free=%s total=%s", b.Asset, b.Free, b.Total)
		}
	}
	posMode, err := client.PositionMode(ctx)
	if err != nil {
		t.Fatalf("position mode: %v", err)
	}
	t.Logf("POSITION_MODE %s", posMode)
	open0, err := client.Positions(ctx, "")
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	t.Logf("OPEN_BEFORE count=%d", len(open0))

	a := testApp()
	a.bin.HTTP = h
	a.spawn = func(f func()) { f() }
	a.set.TradeNotify.On = false
	a.set.TradeNotify.Webhook = ""
	a.set.AutoTrade.AllowShort = false
	a.set.AutoTrade.SL, a.set.AutoTrade.TP = "", ""
	a.set.AutoTrade.SizeMode = "fixed"

	s := &a.realTrade
	s.On = true
	s.Config = cfg
	s.identity = realIdentity{Config: cfg, Symbol: "QQQUSDT", Chart: "QQQUSDT"}
	s.PositionMode = posMode
	s.MarginMode = "cross"
	s.Balances = balances
	s.Positions = open0
	s.Updated = time.Now()

	type binCase struct {
		name, chart, native, interval, amount string
	}
	cases := []binCase{
		{"QQQ-TRADIFI", "QQQUSDT.P", "QQQUSDT", "1h", "0.01"},
		{"NVDA-TRADIFI", "NVDAUSDT.P", "NVDAUSDT", "4h", "0.05"},
	}

	defer func() {
		if dry {
			return
		}
		time.Sleep(800 * time.Millisecond)
		ps, e := client.Positions(ctx, "")
		if e != nil {
			t.Logf("CLEANUP positions error: %v", e)
			return
		}
		for _, p := range ps {
			if p.Symbol != "QQQUSDT" && p.Symbol != "NVDAUSDT" {
				continue
			}
			t.Logf("CLEANUP residual sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
			if _, ce := client.Close(ctx, p); ce != nil {
				t.Logf("CLEANUP close %s failed: %v", p.Symbol, ce)
			}
		}
	}()

	type opened struct {
		run *autoTradeRuntime
		id  realIdentity
	}
	var openedRuns []opened

	for i, c := range cases {
		px := binanceLiveLast(t, h, c.native)
		a.quotes[c.chart] = market.Ticker{Symbol: c.chart, Last: px}
		a.set.AutoTrade.Amount = c.amount
		pamt, unit, notional, pe := trading.PercentAmount(trading.Binance, c.native, px, 1000, 0.5, 1)
		t.Logf("SPEC %s amount=%s unit=%s notional=%.2f err=%v", c.native, pamt, unit, notional, pe)
		if pe != nil {
			t.Fatalf("no lot spec for %s in percent mode: %v", c.native, pe)
		}

		run := &autoTradeRuntime{
			Key:   autoRunKey(int64(200+i), c.chart, c.interval),
			IndID: int64(200 + i), Native: c.native,
			Symbol: c.chart, Interval: c.interval,
			Strategy: c.name, On: true, Seen: map[string]bool{},
		}
		id, err := a.autoIdentityFor(run)
		if err != nil {
			t.Fatalf("identity %s: %v", c.chart, err)
		}
		run.Identity = id
		t.Logf("RUN strategy=%s chart=%s interval=%s native=%s identity.symbol=%s amount=%s price=%.4f",
			c.name, c.chart, c.interval, c.native, id.Symbol, c.amount, px)
		if id.Symbol != c.native {
			t.Fatalf("symbol mapping mismatch: %s != %s", id.Symbol, c.native)
		}

		if dry {
			kind, mode, amount, symbol := s.Kind, s.SizeMode, s.Amount, s.Symbol
			s.Kind, s.SizeMode, s.Amount, s.Symbol = "market", "fixed", c.amount, c.native
			a.reviewAutoEntry(run, id, "buy", "", "")
			if s.Pending != nil {
				t.Logf("DRY_RUN pending kind=%s symbol=%s side=%s type=%s amount=%s posSide=%s margin=%s",
					s.Pending.Kind, s.Pending.Request.Symbol, s.Pending.Request.Side, s.Pending.Request.Type,
					s.Pending.Request.Amount, s.Pending.Request.PositionSide, s.Pending.Request.MarginMode)
				s.Pending = nil
			} else {
				t.Logf("DRY_RUN no pending; message=%s", s.Message)
			}
			s.Kind, s.SizeMode, s.Amount, s.Symbol = kind, mode, amount, symbol
			continue
		}

		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""

		sig := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "entry", ID: "L-" + c.native, Side: 1, Price: px, SL: math.NaN(), TP: math.NaN()}
		a.autoEntry(run, sig)
		t.Logf("ENTRY %s error=%q message=%s orders=%d last=%s", c.native, run.Error, s.Message, run.Orders, run.LastMessage)
		if run.Error != "" {
			t.Fatalf("entry %s: %s", c.native, run.Error)
		}
		openedRuns = append(openedRuns, opened{run, id})
		time.Sleep(800 * time.Millisecond)

		ps, pe := client.Positions(ctx, c.native)
		if pe != nil {
			t.Fatalf("verify positions %s: %v", c.native, pe)
		}
		found := false
		for _, p := range ps {
			if p.Symbol == c.native && p.Side == "long" {
				found = true
				t.Logf("POSITION_AFTER_ENTRY sym=%s side=%s amount=%s entry=%s mark=%s margin=%s ps=%s",
					p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice, p.MarginMode, p.PositionSide)
			}
		}
		if !found {
			t.Fatalf("no long position for %s after entry", c.native)
		}
	}

	if dry {
		t.Log("DRY_RUN complete: no real orders placed")
		return
	}

	t.Logf("AUTO_ORDERS count=%d", len(a.autoOrders))
	for _, o := range a.autoOrders {
		t.Logf("AUTO_ORDER strategy=%s signal=%s action=%s symbol=%s interval=%s amount=%.6f price=%.4f account=%s",
			o.Strategy, o.Signal, o.Action, o.Symbol, o.Interval, o.Amount, o.Price, o.Account)
	}

	all, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("refresh positions: %v", e)
	}
	s.Positions = all
	for _, op := range openedRuns {
		s.Updated = time.Now()
		s.Writing, s.Pending = false, nil
		s.BalanceErr, s.PositionErr, s.OrderErr, s.JournalErr, s.MappingErr = "", "", "", "", ""
		exit := pine.StrategySignal{Time: time.Now().UnixMilli(), Kind: "exit", ID: "X-" + op.run.Native, Side: 1, Price: 0}
		a.autoExit(op.run, exit)
		t.Logf("EXIT %s error=%q message=%s orders=%d last=%s", op.run.Native, op.run.Error, s.Message, op.run.Orders, op.run.LastMessage)
		if op.run.Error != "" {
			t.Logf("WARNING exit %s: %s", op.run.Native, op.run.Error)
		}
		time.Sleep(800 * time.Millisecond)
	}

	time.Sleep(1000 * time.Millisecond)
	final, e := client.Positions(ctx, "")
	if e != nil {
		t.Fatalf("final positions: %v", e)
	}
	residual := 0
	for _, p := range final {
		if p.Symbol == "QQQUSDT" || p.Symbol == "NVDAUSDT" {
			residual++
			t.Logf("RESIDUAL sym=%s side=%s amount=%s", p.Symbol, p.Side, p.Amount)
		}
	}
	t.Logf("FINAL_RESIDUAL count=%d", residual)
	if residual != 0 {
		t.Fatalf("expected zero residual positions, got %d", residual)
	}
}
