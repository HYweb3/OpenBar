//go:build hip3trade

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"candle/market"
	"candle/trading"
)

func symWireCoin(sym string) string {
	s := strings.TrimSuffix(strings.TrimPrefix(sym, "HYPERLIQUID:"), ".P")
	if i := strings.IndexByte(s, ':'); i >= 0 {
		dex, name := s[:i], s[i+1:]
		for _, q := range []string{"USDC", "USDT"} {
			name = strings.TrimSuffix(name, q)
		}
		return dex + ":" + name
	}
	return strings.TrimSuffix(s, "USDC")
}

// Small real-money round trip on a HIP-3 market of the hyper1 account.
// Default xyz:TSLAUSDC; an earlier "xyz:GOLD is halted" note was an
// asset-id-routing misdiagnosis, corrected in docs/hip3-live-verification-2026-12-15.md.
// Flow: limit buy (cross ask) -> verify fill via history -> verify position ->
// reduce-only market close -> verify close fill -> verify flat & no orders.
// A deferred safety net closes any residual position if a step fails.
// Gated by LIVE_HIP3_TRADE=1; credentials never logged. Symbol overridable via
// LIVE_HIP3_SYMBOL.
func TestHIP3SmallRoundTrip(t *testing.T) {
	if os.Getenv("LIVE_HIP3_TRADE") != "1" {
		t.Skip("set LIVE_HIP3_TRADE=1 to run the real-money HIP-3 round trip")
	}
	base, _ := os.UserConfigDir()
	cfgs, err := trading.LoadConfigs(filepath.Join(base, "OpenBar", "trading", "accounts.json"), vault)
	if err != nil {
		t.Fatal(err)
	}
	var cfg trading.Config
	for _, c := range cfgs {
		if c.Exchange == trading.Hyperliquid && strings.EqualFold(c.Name, "hyper1") {
			cfg = c
			break
		}
	}
	if cfg.APIKey == "" {
		t.Fatal("hyper1 account not found")
	}
	t.Logf("ACCOUNT name=%s id=%s keyPrefix=%s", cfg.Name, cfg.ID, cfg.APIKey[:6])

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	h := &http.Client{Transport: tr, Timeout: 25 * time.Second}
	client, err := trading.NewClient(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sym := os.Getenv("LIVE_HIP3_SYMBOL")
	if sym == "" {
		sym = "xyz:TSLAUSDC"
	}
	t.Logf("SYMBOL %s wire=%s", sym, symWireCoin(sym))
	entryCID := "hip3tEntry01"
	closeCID := "hip3tClose01"

	b, _ := json.Marshal(map[string]any{"type": "l2Book", "coin": symWireCoin(sym)})
	resp, err := h.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var book struct {
		Levels [][]struct {
			Px string `json:"px"`
		} `json:"levels"`
	}
	if err := json.Unmarshal(raw, &book); err != nil || len(book.Levels) < 2 || len(book.Levels[1]) == 0 {
		t.Fatalf("book parse: %v raw=%s", err, string(raw))
	}
	askF, err := strconv.ParseFloat(book.Levels[1][0].Px, 64)
	if err != nil || askF <= 0 {
		t.Fatalf("bad ask %q", book.Levels[1][0].Px)
	}
	price := strconv.FormatFloat(askF*1.005, 'f', 2, 64) // cross the ask to fill
	// HIP-3 enforces a $10 minimum notional. Size from the limit price, rounded
	// up to 4 decimals, targeting ~$12 notional.
	minNotional := 12.0
	pxF, _ := strconv.ParseFloat(price, 64)
	// Fetch the asset's size precision from its dex metadata; HIP-3 perps
	// reject sizes with more decimals than szDecimals.
	metaB, _ := json.Marshal(map[string]any{"type": "meta", "dex": symWireCoin(sym)[:strings.Index(symWireCoin(sym), ":")]})
	mresp, e := h.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(metaB))
	szDec := 4
	if e == nil {
		var mj struct {
			Universe []struct {
				Name string `json:"name"`
				Sz   int    `json:"szDecimals"`
			} `json:"universe"`
		}
		mraw, _ := io.ReadAll(mresp.Body)
		mresp.Body.Close()
		if json.Unmarshal(mraw, &mj) == nil {
			for _, u := range mj.Universe {
				if strings.EqualFold(u.Name, symWireCoin(sym)) {
					szDec = u.Sz
				}
			}
		}
	}
	t.Logf("SIZE_PRECISION szDecimals=%d", szDec)
	unit := math.Pow10(-szDec)
	amt := math.Ceil(minNotional/pxF/unit) * unit
	amount := strconv.FormatFloat(amt, 'f', szDec, 64)
	t.Logf("ENTRY plan buy %s %s @limit %s (ask=%s notional~$%.2f)", amount, sym, price, book.Levels[1][0].Px, amt*pxF)

	balancesBefore, _ := client.Balances(ctx)
	usdcBefore := "n/a"
	for _, bal := range balancesBefore {
		if bal.Asset == "USDC" {
			usdcBefore = bal.Free
		}
	}
	t.Logf("BALANCE_BEFORE USDC free=%s", usdcBefore)

	posBefore, err := client.Positions(ctx, sym)
	if err != nil {
		t.Fatalf("positions before: %v", err)
	}
	openBefore, err := client.Orders(ctx, sym, false)
	if err != nil {
		t.Fatalf("orders before: %v", err)
	}
	if len(posBefore) != 0 || len(openBefore) != 0 {
		t.Fatalf("precondition failed: pos=%d open=%d; refusing to trade over existing state", len(posBefore), len(openBefore))
	}

	closed := false
	defer func() {
		if closed {
			return
		}
		t.Logf("SAFETY: attempting emergency close of any residual %s position", sym)
		ps, e := client.Positions(ctx, sym)
		if e != nil {
			t.Logf("SAFETY positions failed: %v", e)
			return
		}
		for _, p := range ps {
			o, e := client.Close(ctx, p)
			t.Logf("SAFETY close sym=%s amount=%s err=%v", p.Symbol, p.Amount, e)
			_ = o
		}
	}()

	entry, err := client.Place(ctx, trading.OrderRequest{Symbol: sym, Side: "buy", Type: "limit", Amount: amount, Price: price, ClientID: entryCID})
	if err != nil {
		t.Fatalf("entry place: %v", err)
	}
	t.Logf("ENTRY_PLACED cid=%s id=%s side=%s amt=%s px=%s", entry.ClientID, entry.ID, entry.Side, entry.Amount, entry.Price)

	var filledQty, avgPx string
	ok := false
	for i := 0; i < 15; i++ {
		time.Sleep(1 * time.Second)
		hist, e := client.Orders(ctx, sym, true)
		if e != nil {
			t.Logf("history poll %d: %v", i, e)
			continue
		}
		for _, o := range hist {
			if trading.SameClientID(entryCID, o.ClientID) {
				filledQty, avgPx = o.Filled, o.AvgPrice
				if f, _ := strconv.ParseFloat(o.Filled, 64); f > 0 {
					t.Logf("ENTRY_FILLED cid=%s filled=%s avgPx=%s status=%s", o.ClientID, o.Filled, o.AvgPrice, o.Status)
					ok = true
					break
				}
			}
		}
		if ok {
			break
		}
	}
	if !ok {
		t.Fatalf("entry not confirmed filled via history (last filled=%q avg=%q)", filledQty, avgPx)
	}

	poss, err := client.Positions(ctx, sym)
	if err != nil {
		t.Fatalf("positions after entry: %v", err)
	}
	if len(poss) == 0 {
		t.Fatal("position not visible after confirmed entry fill")
	}
	closeAmt := poss[0].Amount
	t.Logf("POSITION_AFTER_ENTRY sym=%s side=%s amount=%s entry=%s", poss[0].Symbol, poss[0].Side, closeAmt, poss[0].EntryPrice)

	closeOrder, err := client.Place(ctx, trading.OrderRequest{Symbol: sym, Side: "sell", Type: "market", Amount: closeAmt, ReduceOnly: true, ClientID: closeCID})
	if err != nil {
		t.Fatalf("close place: %v", err)
	}
	t.Logf("CLOSE_PLACED cid=%s id=%s side=%s amt=%s", closeOrder.ClientID, closeOrder.ID, closeOrder.Side, closeOrder.Amount)

	closeOk := false
	for i := 0; i < 15; i++ {
		time.Sleep(1 * time.Second)
		hist, e := client.Orders(ctx, sym, true)
		if e != nil {
			continue
		}
		for _, o := range hist {
			if trading.SameClientID(closeCID, o.ClientID) {
				if f, _ := strconv.ParseFloat(o.Filled, 64); f > 0 {
					t.Logf("CLOSE_FILLED cid=%s filled=%s avgPx=%s status=%s", o.ClientID, o.Filled, o.AvgPrice, o.Status)
					closeOk = true
					break
				}
			}
		}
		if closeOk {
			closed = true
			break
		}
	}
	if !closeOk {
		t.Fatal("close not confirmed filled via history")
	}

	finalPos, err := client.Positions(ctx, sym)
	if err != nil {
		t.Fatalf("final positions: %v", err)
	}
	finalOpen, err := client.Orders(ctx, sym, false)
	if err != nil {
		t.Fatalf("final orders: %v", err)
	}
	t.Logf("FINAL pos=%d openOrders=%d", len(finalPos), len(finalOpen))
	if len(finalPos) != 0 {
		t.Fatalf("residual position after close: %+v", finalPos)
	}
	if len(finalOpen) != 0 {
		t.Fatalf("residual open orders after close: %+v", finalOpen)
	}
	balancesAfter, _ := client.Balances(ctx)
	for _, bal := range balancesAfter {
		if bal.Asset == "USDC" {
			t.Logf("BALANCE_AFTER USDC free=%s (before=%s)", bal.Free, usdcBefore)
		}
	}
	fmt.Println("HIP3_ROUNDTRIP_OK")
}
