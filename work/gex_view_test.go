package main

import (
	"context"
	"errors"
	"image/color"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// sampleGEXOptions is a BTC book around spot: today's calls at the strike
// nearest it (the magnet), a call wall 2 strikes above, a put wall 2 below.
func sampleGEXOptions(spot float64) []market.Option {
	now := time.Now()
	k0 := math.Round(spot/1000) * 1000
	opt := func(strike float64, call bool, oi float64, left time.Duration) market.Option {
		return market.Option{Strike: strike, Call: call, OI: oi, IV: 0.45, Underlying: spot, Index: spot, Expiry: now.Add(left)}
	}
	day := 24 * time.Hour
	return []market.Option{
		opt(k0, true, 900, 10*time.Hour),
		opt(k0+2000, true, 1500, 9*day),
		opt(k0+1000, true, 300, 40*day),
		opt(k0-2000, false, 1800, 9*day),
		opt(k0-1000, false, 400, 3*day),
		opt(k0-5000, false, 200, 120*day),
	}
}

type optionsProviderFunc func(context.Context, string) ([]market.Option, error)

func (f optionsProviderFunc) Options(ctx context.Context, underlying string) ([]market.Option, error) {
	return f(ctx, underlying)
}

func gexMockApp(fetch optionsProviderFunc) *application {
	a := testApp()
	a.set.DrawTools = false
	a.gex.pollEvery = -1
	if fetch != nil {
		a.gex.provider = fetch
	}
	a.spawn = func(fn func()) {
		if a.gex.loading {
			fn()
		}
	}
	return a
}

func TestGEXPanel(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	a := gexMockApp(nil)
	spot := a.bars[len(a.bars)-1].C
	a.gex.provider = optionsProviderFunc(func(_ context.Context, coin string) ([]market.Option, error) {
		calls.Add(1)
		if coin != "BTC" {
			t.Errorf("fetched %q options for a BTC chart", coin)
		}
		if fail.Load() {
			return nil, errors.New("deribit down")
		}
		return sampleGEXOptions(spot), nil
	})
	tt := newTester(a, true)
	areaW := a.area.W

	click(t, tt, "工具")
	click(t, tt, "期权 Gamma（GEX）")
	if !a.set.GEX || calls.Load() != 1 {
		t.Fatalf("GEX open=%v fetches=%d, want open after one fetch", a.set.GEX, calls.Load())
	}
	tt.Frame()
	if math.Abs(float64(areaW-a.area.W)-gexWidth-panelGap) > 1.5 { // and the gap before it
		t.Errorf("chart did not make room for the panel: %.1f -> %.1f", areaW, a.area.W)
	}
	k0 := math.Round(spot/1000) * 1000
	for _, want := range []string{
		"期权 Gamma（GEX）", "BTC · Deribit · 刚刚更新", "正 Gamma · 波动被压制", "零 Gamma 价",
		"看涨阻力", "看跌支撑", "磁吸", "行权价", "0DTE", "2-7DTE", "90+", "合计",
		commas(formatPrice(k0, 0)), commas(formatPrice(k0+2000, 0)),
	} {
		if !tt.HasText(want) {
			t.Errorf("GEX panel missing %q in %v", want, tt.Texts())
		}
	}

	// The magnet's dashed line crosses the chart at its price.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	yy := chartTop(a) + a.shown.y(k0, a.axis)
	blue := func(c color.RGBA) bool { return int(c.B) > int(c.R)+80 && int(c.B) > int(c.G)+50 }
	strip := func(y float32) int {
		return countPixels(tt.Image(), ui.Rect{X: a.bounds.X, Y: y - 1.5, W: a.plotW, H: 3}, blue)
	}
	if on, off := strip(yy), strip(yy+25); on < int(a.plotW*0.3) || off > on/4 {
		t.Errorf("magnet line at y=%.0f: %d blue pixels on it, %d off it", yy, on, off)
	}
	shot(t, tt, "gex-dark")

	// A failed poll keeps the last report and says how old it is.
	fail.Store(true)
	click(t, tt, "刷新期权数据")
	if !tt.HasText("刚刚更新 · deribit down") || !tt.HasText("正 Gamma · 波动被压制") {
		t.Errorf("failed refresh should keep the report with the error: %v", tt.Texts())
	}
	fail.Store(false)

	// A market without Deribit options says so, and asks for nothing.
	before := calls.Load()
	a.open("US:NVDA", "1h")
	a.bars, a.loading, a.stream = fakeBars(200, 3_600_000), false, live
	tt.Frame()
	tt.Frame()
	if !tt.HasText("GEX 只支持 BTC、ETH（数据来自 Deribit 期权）") || a.gex.stop != nil || calls.Load() != before {
		t.Errorf("US:NVDA: hint shown=%v polling=%v fetches %d -> %d", tt.HasText("GEX 只支持 BTC、ETH（数据来自 Deribit 期权）"),
			a.gex.stop != nil, before, calls.Load())
	}
	a.open("BYBIT:BTCUSDT.P", "1h")
	a.bars, a.loading, a.stream = fakeBars(600, 3_600_000), false, live
	tt.Frame()
	if a.gex.coin != "BTC" || a.gex.stop == nil {
		t.Errorf("Bybit's BTC perpetual should follow BTC options: coin=%q polling=%v", a.gex.coin, a.gex.stop != nil)
	}

	click(t, tt, "关闭期权 Gamma")
	if a.set.GEX || a.gex.stop != nil {
		t.Fatalf("closing left open=%v polling=%v", a.set.GEX, a.gex.stop != nil)
	}
	if math.Abs(float64(a.area.W-areaW)) > 1.5 {
		t.Errorf("chart width did not come back: %.1f, want %.1f", a.area.W, areaW)
	}

	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	en := gexMockApp(func(context.Context, string) ([]market.Option, error) { return sampleGEXOptions(spot), nil })
	ttEn := newTester(en, false)
	click(t, ttEn, "Tools")
	click(t, ttEn, "Options gamma (GEX)")
	for _, want := range []string{"Positive gamma · moves dampened", "Call resistance", "Put support", "Magnet", "Strike", "Total"} {
		if !ttEn.HasText(want) {
			t.Errorf("English GEX panel missing %q in %v", want, ttEn.Texts())
		}
	}
	for _, s := range ttEn.Texts() {
		if han(s) {
			t.Errorf("English GEX panel showed Chinese: %q", s)
		}
	}
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	shot(t, ttEn, "gex-light-en")
}

func TestGEXPollingStopsWhenClosed(t *testing.T) {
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
	a.gex.pollEvery = 10 * time.Millisecond
	a.gex.provider = optionsProviderFunc(func(context.Context, string) ([]market.Option, error) {
		calls.Add(1)
		return sampleGEXOptions(80000), nil
	})
	a.toggleGEX()
	deadline := time.After(2 * time.Second)
	for calls.Load() < 2 || a.gex.report.currency == "" {
		select {
		case fn := <-posts:
			fn()
		case <-deadline:
			t.Fatalf("timed out: fetches=%d report=%q", calls.Load(), a.gex.report.currency)
		}
	}
	a.toggleGEX()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("GEX poller kept running after the panel closed")
	}
	n := calls.Load()
	time.Sleep(40 * time.Millisecond)
	if calls.Load() != n {
		t.Errorf("fetched %d more times after closing", calls.Load()-n)
	}
}

func TestGEXProviderCancellation(t *testing.T) {
	a := testApp()
	started := make(chan struct{})
	finished := make(chan error, 1)
	done := make(chan struct{})
	a.spawn = func(fn func()) {
		go func() {
			defer close(done)
			fn()
		}()
	}
	a.gex.provider = optionsProviderFunc(func(ctx context.Context, _ string) ([]market.Option, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("provider request has no timeout")
		}
		close(started)
		<-ctx.Done()
		finished <- ctx.Err()
		return nil, ctx.Err()
	})
	a.set.GEX = true
	a.syncGEX()
	t.Cleanup(a.stopGEX)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request did not start")
	}
	a.set.GEX = false
	a.syncGEX()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("provider error = %v, want canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("closing GEX did not cancel the in-flight provider request")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("GEX polling did not stop")
	}
}
