package main

import (
	"context"
	"errors"
	"image/color"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// sampleOrderBook builds a deterministic 12-level L2 book around 80,000 with
// ~62% bid / ~38% ask cumulative imbalance and a 10.00 (1.25 bps) spread.
func sampleOrderBook(sym string) market.OrderBook {
	bidQtys := []float64{1.2, 2.4, 1.8, 3.1, 2.6, 4.0, 3.5, 5.2, 4.8, 6.4, 7.0, 8.0}
	askQtys := []float64{0.9, 1.4, 1.2, 2.0, 1.8, 2.5, 2.2, 3.0, 3.1, 3.9, 4.2, 4.8}
	bids := make([]market.DepthLevel, len(bidQtys))
	asks := make([]market.DepthLevel, len(askQtys))
	cumB, cumA := 0.0, 0.0
	for i := range bidQtys {
		cumB += bidQtys[i]
		bids[i] = market.DepthLevel{
			Price: 80000.0 - float64(i)*10.0,
			Qty:   bidQtys[i],
			Total: cumB,
		}
		cumA += askQtys[i]
		asks[i] = market.DepthLevel{
			Price: 80010.0 + float64(i)*10.0,
			Qty:   askQtys[i],
			Total: cumA,
		}
	}
	return market.OrderBook{
		Symbol:    sym,
		Bids:      bids,
		Asks:      asks,
		UpdatedAt: 1_700_000_000_000,
	}
}

func TestComputeBookMetrics(t *testing.T) {
	t.Run("two-sided book", func(t *testing.T) {
		ob := sampleOrderBook("BTCUSDT")
		m := computeBookMetrics(ob)
		if !m.Valid {
			t.Fatalf("expected Valid=true, got %+v", m)
		}
		if m.BestBid != 80000 || m.BestAsk != 80010 || m.MidPrice != 80005 || m.Spread != 10 {
			t.Fatalf("unexpected prices: %+v", m)
		}
		wantBps := (10.0 / 80005.0) * 10000.0
		if math.Abs(m.SpreadBps-wantBps) > 1e-9 {
			t.Errorf("SpreadBps = %.6f, want %.6f", m.SpreadBps, wantBps)
		}
		// Bids sum = 50.0, Asks sum = 31.0 -> BidRatio = 50/81 ≈ 0.617284 (62% vs 38%).
		if math.Abs(m.TotalBidQty-50.0) > 1e-9 || math.Abs(m.TotalAskQty-31.0) > 1e-9 {
			t.Errorf("totals = (%.2f, %.2f), want (50, 31)", m.TotalBidQty, m.TotalAskQty)
		}
		if math.Abs(m.BidRatio-50.0/81.0) > 1e-9 {
			t.Errorf("BidRatio = %.6f, want %.6f", m.BidRatio, 50.0/81.0)
		}
		if math.Abs(m.MaxCumQty-50.0) > 1e-9 {
			t.Errorf("MaxCumQty = %.2f, want 50", m.MaxCumQty)
		}
	})

	t.Run("computes totals when Total omitted", func(t *testing.T) {
		ob := market.OrderBook{
			Symbol: "ETHUSDT",
			Bids:   []market.DepthLevel{{Price: 3000, Qty: 4}, {Price: 2999, Qty: 6}},
			Asks:   []market.DepthLevel{{Price: 3002, Qty: 10}},
		}
		m := computeBookMetrics(ob)
		if !m.Valid || m.TotalBidQty != 10 || m.TotalAskQty != 10 || math.Abs(m.BidRatio-0.5) > 1e-9 {
			t.Fatalf("unexpected metrics: %+v", m)
		}
	})

	t.Run("empty book", func(t *testing.T) {
		m := computeBookMetrics(market.OrderBook{Symbol: "BTCUSDT"})
		if m.Valid || m.BestBid != 0 || m.BestAsk != 0 || m.TotalBidQty != 0 || m.TotalAskQty != 0 || m.MaxCumQty != 0 {
			t.Fatalf("expected zero invalid metrics, got %+v", m)
		}
	})

	t.Run("one-sided bids only", func(t *testing.T) {
		ob := market.OrderBook{
			Symbol: "BTCUSDT",
			Bids:   []market.DepthLevel{{Price: 80000, Qty: 2.5, Total: 2.5}},
		}
		m := computeBookMetrics(ob)
		if m.Valid {
			t.Fatalf("expected Valid=false for bids-only book, got %+v", m)
		}
		if m.BestBid != 80000 || m.BestAsk != 0 || m.TotalBidQty != 2.5 || m.BidRatio != 1 || m.MaxCumQty != 2.5 {
			t.Fatalf("unexpected bids-only metrics: %+v", m)
		}
	})

	t.Run("one-sided asks only", func(t *testing.T) {
		ob := market.OrderBook{
			Symbol: "BTCUSDT",
			Asks:   []market.DepthLevel{{Price: 80010, Qty: 3.5, Total: 3.5}},
		}
		m := computeBookMetrics(ob)
		if m.Valid {
			t.Fatalf("expected Valid=false for asks-only book, got %+v", m)
		}
		if m.BestAsk != 80010 || m.BestBid != 0 || m.TotalAskQty != 3.5 || m.BidRatio != 0 || m.MaxCumQty != 3.5 {
			t.Fatalf("unexpected asks-only metrics: %+v", m)
		}
	})
}

func TestOrderBookAsyncPollingAndShutdown(t *testing.T) {
	posts := make(chan func(), 32)
	a := testApp()
	a.post = func(fn func()) {
		select {
		case posts <- fn:
		default:
		}
	}
	var wg sync.WaitGroup
	a.spawn = func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	var calls atomic.Int32
	a.ob.pollEvery = 15 * time.Millisecond
	a.ob.fetchFn = func(_ context.Context, sym string, _ int) (market.OrderBook, error) {
		n := calls.Add(1)
		ob := sampleOrderBook(sym)
		ob.UpdatedAt = int64(n)
		return ob, nil
	}

	a.toggleOrderBook()
	if !a.set.OrderBook {
		t.Fatal("toggleOrderBook did not open")
	}

	// Drain at least 2 poll cycles (initial + 1 tick).
	deadline := time.After(2 * time.Second)
	for a.ob.Book.UpdatedAt < 2 {
		select {
		case fn := <-posts:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for async polls: calls=%d updatedAt=%d", calls.Load(), a.ob.Book.UpdatedAt)
		}
	}

	// Verify shutdown cancels background polling and exits cleanly.
	a.shutdown()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("order book poller goroutine did not exit after shutdown")
	}
	if a.ob.stop != nil {
		t.Fatal("shutdown left ob.stop non-nil")
	}
}

func orderBookMockApp(fetchFn func(ctx context.Context, sym string, limit int) (market.OrderBook, error)) *application {
	a := testApp()
	a.set.DrawTools = false
	a.ob.pollEvery = -1
	a.ob.fetchFn = fetchFn
	// Run only synchronous order book fetches while leaving live chart feeds off.
	a.spawn = func(fn func()) {
		if a.ob.Loading {
			fn()
		}
	}
	return a
}

func TestOrderBookUI(t *testing.T) {
	var failNext bool
	a := orderBookMockApp(func(_ context.Context, sym string, _ int) (market.OrderBook, error) {
		if failNext {
			return market.OrderBook{}, errors.New("exchange timeout")
		}
		return sampleOrderBook(sym), nil
	})
	tt := newTester(a, true)
	k := paletteFor(true)

	origAreaW := a.area.W
	origPlotW := a.plotW

	// 1. Open Order Book via top-bar "工具" popover -> "盘口深度".
	click(t, tt, "工具")
	for _, want := range []string{"盘口深度", "Alt+D", "技术扫描器", "策略回测"} {
		if !tt.HasText(want) {
			t.Errorf("Tools popover missing %q in %v", want, tt.Texts())
		}
	}
	click(t, tt, "盘口深度")
	if !a.set.OrderBook || a.modalOpen() {
		t.Fatalf("Order Book should open as docked non-modal panel: open=%v modalOpen=%v", a.set.OrderBook, a.modalOpen())
	}
	if math.Abs(float64(origAreaW-a.area.W)-orderBookWidth) > 1.5 {
		t.Fatalf("chart area width did not shrink by %d: before=%.1f after=%.1f", orderBookWidth, origAreaW, a.area.W)
	}

	// 2. Verify spread, bid/ask imbalance %, column headers, and ladder rows render.
	for _, want := range []string{
		"盘口深度", "BTC/USDT", "买盘 62%", "卖盘 38%",
		"价格", "数量", "累计",
		"80,005.00", "价差 10.00 · 1.25 bps",
		"80,010.00", "80,000.00", "79,990.00", "80,020.00",
	} {
		if !tt.HasText(want) {
			t.Errorf("Order Book panel missing %q in %v", want, tt.Texts())
		}
	}

	// 3. Verify depth mountain curve renders both green (bid) and red (ask) pixels.
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()
	panelR, ok := tt.Find("盘口深度")
	if !ok {
		t.Fatal("could not locate 盘口深度 panel bounds")
	}
	curveR := ui.Rect{X: panelR.X, Y: panelR.Y + 36, W: panelR.W, H: 92}
	greenPx := countPixels(tt.Image(), curveR, func(p color.RGBA) bool { return near8(p, k.up, 65) })
	redPx := countPixels(tt.Image(), curveR, func(p color.RGBA) bool { return near8(p, k.down, 65) })
	if greenPx < 80 || redPx < 80 {
		t.Fatalf("expected green & red depth mountain pixels in %+v, got green=%d red=%d", curveR, greenPx, redPx)
	}
	shot(t, tt, "orderbook-dark")

	// 4. Click a Bid row and an Ask row -> Price Alert dialog opens prefilled with exact price.
	click(t, tt, "买盘 79,990.00")
	if !a.alertsOpen || a.af.symbol != "BTCUSDT" || a.af.price != "79990.00" {
		t.Fatalf("clicking Bid row did not prefill alert: open=%v sym=%q price=%q", a.alertsOpen, a.af.symbol, a.af.price)
	}
	click(t, tt, "关闭警报")
	if a.alertsOpen {
		t.Fatal("关闭警报 did not close Price Alert dialog")
	}

	click(t, tt, "卖盘 80,020.00")
	if !a.alertsOpen || a.af.symbol != "BTCUSDT" || a.af.price != "80020.00" {
		t.Fatalf("clicking Ask row did not prefill alert: open=%v sym=%q price=%q", a.alertsOpen, a.af.symbol, a.af.price)
	}
	click(t, tt, "关闭警报")

	// 5. Verify chart context menu exposes "盘口深度".
	tt.RightClickAt(a.bounds.X+200, 300)
	if !slices.Contains(tt.Menu(), "盘口深度") {
		t.Fatalf("chart context menu missing 盘口深度: %v", tt.Menu())
	}
	tt.CloseMenu()

	// 6. Switch to unsupported symbol "US:NVDA" -> graceful unsupported notice displays.
	a.open("US:NVDA", "1h")
	a.bars, a.loading, a.stream = fakeBars(200, 3_600_000), false, live
	tt.Frame()
	tt.Frame()
	wantUnsupported := "当前品种不支持实时 L2 盘口（支持 Binance、Bybit 加密货币与永续合约）"
	if !tt.HasText(wantUnsupported) {
		t.Fatalf("switching to US:NVDA missing unsupported notice %q in %v", wantUnsupported, tt.Texts())
	}

	// 7. Error + retry recovery when switching back to BTCUSDT.
	failNext = true
	a.open("BTCUSDT", "1h")
	a.bars, a.loading, a.stream = fakeBars(200, 3_600_000), false, live
	tt.Frame()
	tt.Frame()
	if !tt.HasText("盘口深度加载失败") || !tt.HasText("重试") {
		t.Fatalf("expected error state with 重试 button, got %v", tt.Texts())
	}
	failNext = false
	click(t, tt, "重试")
	if !tt.HasText("80,005.00") || !tt.HasText("买盘 62%") {
		t.Fatalf("clicking 重试 did not restore book: %v", tt.Texts())
	}

	// 8. Toggle closed via Alt+D and confirm chart width restores cleanly.
	press(tt, ui.Alt, ui.KeyD)
	if a.set.OrderBook {
		t.Fatal("Alt+D did not close Order Book panel")
	}
	if math.Abs(float64(a.area.W-origAreaW)) > 1.5 || math.Abs(float64(a.plotW-origPlotW)) > 1.5 {
		t.Fatalf("chart width did not restore after closing Order Book: area=%.1f (want %.1f) plot=%.1f (want %.1f)",
			a.area.W, origAreaW, a.plotW, origPlotW)
	}

	// 9. English mode (light theme): zero Chinese across Tools popover, Order Book panel,
	// chart context menu, and unsupported symbol state.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := orderBookMockApp(func(_ context.Context, sym string, _ int) (market.OrderBook, error) {
		return sampleOrderBook(sym), nil
	})
	ttEn := newTester(aEn, false)
	noChinese := func(where string) {
		t.Helper()
		ttEn.Frame()
		ttEn.Frame()
		for _, txt := range ttEn.Texts() {
			if han(txt) {
				t.Errorf("English %s showed Chinese: %q", where, txt)
			}
		}
	}
	click(t, ttEn, "Tools")
	noChinese("Tools popover")
	click(t, ttEn, "Order book")
	noChinese("Order book panel")
	for _, want := range []string{"Order book", "Bid 62%", "Ask 38%", "Price", "Qty", "Total", "Spread 10.00 · 1.25 bps"} {
		if !ttEn.HasText(want) {
			t.Errorf("English Order Book missing %q in %v", want, ttEn.Texts())
		}
	}
	ttEn.RightClickAt(aEn.bounds.X+200, 300)
	for _, item := range ttEn.Menu() {
		if han(item) {
			t.Errorf("English chart context menu showed Chinese: %q", item)
		}
	}
	if !slices.Contains(ttEn.Menu(), "Order book") {
		t.Errorf("English chart context menu missing Order book: %v", ttEn.Menu())
	}
	ttEn.CloseMenu()

	ttEn.Move(1319, 819)
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "orderbook-light-en")

	aEn.open("US:NVDA", "1h")
	aEn.bars, aEn.loading, aEn.stream = fakeBars(200, 3_600_000), false, live
	noChinese("unsupported order book")
}
