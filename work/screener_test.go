package main

import (
	"context"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// makeScreenerBars builds deterministic OHLCV bars from a slice of closes and
// optional volume slice (defaults to 100 per bar).
func makeScreenerBars(closes []float64, vols []float64) []market.Bar {
	const ivMs = int64(3_600_000)
	baseT := int64(1_700_000_000_000)
	bars := make([]market.Bar, len(closes))
	for i, c := range closes {
		o := c
		if i > 0 {
			o = closes[i-1]
		}
		v := 100.0
		if i < len(vols) {
			v = vols[i]
		}
		bars[i] = market.Bar{
			T: baseT + int64(i)*ivMs,
			O: o,
			H: max(o, c) * 1.003,
			L: min(o, c) * 0.997,
			C: c,
			V: v,
		}
	}
	return bars
}

// strongUptrendBars produces a healthy accelerating uptrend with periodic
// pullbacks so C > EMA20 > EMA50, MACD hist > 0, and RSI sits in [55, 70].
func strongUptrendBars(start, lastVol float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	vols := make([]float64, n)
	p := start
	for i := range n {
		up, dn := 0.0070*start, 0.0045*start
		if i >= 70 {
			up, dn = 0.0095*start, 0.0055*start
		}
		if i%2 == 1 {
			p += up
		} else {
			p -= dn
		}
		closes[i] = p
		vols[i] = 100
	}
	vols[n-1] = lastVol
	return makeScreenerBars(closes, vols)
}

// strongDowntrendBars produces a sustained accelerating downtrend with periodic
// bounces so C < EMA20 < EMA50, MACD hist < 0, and RSI sits in [35, 45].
func strongDowntrendBars(start, lastVol float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	vols := make([]float64, n)
	p := start * 1.4
	for i := range n {
		dn, up := 0.0070*start, 0.0045*start
		if i >= 70 {
			dn, up = 0.0095*start, 0.0055*start
		}
		if i%2 == 1 {
			p -= dn
		} else {
			p += up
		}
		closes[i] = p
		vols[i] = 100
	}
	vols[n-1] = lastVol
	return makeScreenerBars(closes, vols)
}

// oversoldBars drops sharply over the final bars to drive RSI(14) well below 30.
func oversoldBars(start float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	p := start
	for i := range n {
		if i < 72 {
			if i%2 == 0 {
				p *= 1.002
			} else {
				p *= 0.998
			}
		} else {
			p *= 0.982
		}
		closes[i] = p
	}
	return makeScreenerBars(closes, nil)
}

// overboughtBars rallies sharply over the final bars to drive RSI(14) above 70.
func overboughtBars(start, lastVol float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	vols := make([]float64, n)
	p := start
	for i := range n {
		if i < 72 {
			if i%2 == 0 {
				p *= 1.002
			} else {
				p *= 0.998
			}
		} else {
			p *= 1.018
		}
		closes[i] = p
		vols[i] = 100
	}
	vols[n-1] = lastVol
	return makeScreenerBars(closes, vols)
}

// macdGoldenCrossBars drifts down then rebounds over the final bars so MACD DIF
// crosses above DEA within the last 3 bars.
func macdGoldenCrossBars(start float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	p := start
	for i := range n {
		switch {
		case i < 60:
			p *= 1.001
		case i < 86:
			p *= 0.994
		default:
			p *= 1.022
		}
		closes[i] = p
	}
	return makeScreenerBars(closes, nil)
}

// macdDeathCrossBars drifts up then sells off over the final bars so MACD DIF
// crosses below DEA within the last 3 bars.
func macdDeathCrossBars(start float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	p := start
	for i := range n {
		switch {
		case i < 60:
			p *= 0.999
		case i < 86:
			p *= 1.006
		default:
			p *= 0.978
		}
		closes[i] = p
	}
	return makeScreenerBars(closes, nil)
}

// neutralSidewaysBars oscillates tightly around a flat level.
func neutralSidewaysBars(start float64) []market.Bar {
	const n = 90
	closes := make([]float64, n)
	for i := range n {
		closes[i] = start + math.Sin(float64(i)*0.7)*start*0.002
	}
	return makeScreenerBars(closes, nil)
}

func TestEvaluateScreenerRow(t *testing.T) {
	t.Run("strong uptrend is Strong Buy with RVOL spike", func(t *testing.T) {
		bars := strongUptrendBars(80000, 250)
		r := evaluateScreenerRow("BTCUSDT", bars)
		if !r.Ready || r.EMATrend != 2 || r.MACDHist <= 0 {
			t.Fatalf("expected bullish structure, got %+v", r)
		}
		if r.RSI < 55 || r.RSI > 70 {
			t.Fatalf("expected RSI in [55,70], got %.2f", r.RSI)
		}
		if r.Score < 3 || r.Rating != ratingStrongBuy {
			t.Fatalf("expected Strong Buy (score>=3), got score=%d rating=%d", r.Score, r.Rating)
		}
		if math.Abs(r.RVOL-2.5) > 1e-6 {
			t.Fatalf("expected RVOL=2.5, got %.4f", r.RVOL)
		}
		if math.IsNaN(r.BBPos) || r.BBPos <= 0.5 {
			t.Fatalf("expected BBPos > 0.5 in uptrend, got %.4f", r.BBPos)
		}
		if !matchesScreenerFilter(r, "buy") || !matchesScreenerFilter(r, "rvol") || matchesScreenerFilter(r, "sell") {
			t.Fatalf("unexpected filter match for strong uptrend: %+v", r)
		}
	})

	t.Run("strong downtrend is Strong Sell", func(t *testing.T) {
		bars := strongDowntrendBars(100, 100)
		r := evaluateScreenerRow("XRPUSDT", bars)
		if !r.Ready || r.EMATrend != -2 || r.MACDHist >= 0 {
			t.Fatalf("expected bearish structure, got %+v", r)
		}
		if r.RSI < 30 || r.RSI > 45 {
			t.Fatalf("expected RSI in [30,45], got %.2f", r.RSI)
		}
		if r.Score > -3 || r.Rating != ratingStrongSell {
			t.Fatalf("expected Strong Sell (score<=-3), got score=%d rating=%d", r.Score, r.Rating)
		}
		if !matchesScreenerFilter(r, "sell") || matchesScreenerFilter(r, "buy") {
			t.Fatalf("unexpected filter match for strong downtrend: %+v", r)
		}
	})

	t.Run("oversold RSI below 30", func(t *testing.T) {
		r := evaluateScreenerRow("SOLUSDT", oversoldBars(180))
		if math.IsNaN(r.RSI) || r.RSI >= 30 {
			t.Fatalf("expected RSI < 30, got %.2f", r.RSI)
		}
		if !matchesScreenerFilter(r, "oversold") || matchesScreenerFilter(r, "overbought") {
			t.Fatalf("oversold filter mismatch for RSI=%.2f", r.RSI)
		}
	})

	t.Run("overbought RSI above 70", func(t *testing.T) {
		r := evaluateScreenerRow("BNBUSDT", overboughtBars(600, 180))
		if math.IsNaN(r.RSI) || r.RSI <= 70 {
			t.Fatalf("expected RSI > 70, got %.2f", r.RSI)
		}
		if !matchesScreenerFilter(r, "overbought") || !matchesScreenerFilter(r, "rvol") {
			t.Fatalf("overbought/rvol filter mismatch: RSI=%.2f RVOL=%.2f", r.RSI, r.RVOL)
		}
	})

	t.Run("MACD golden and death crossover detection", func(t *testing.T) {
		gold := evaluateScreenerRow("ETHUSDT", macdGoldenCrossBars(3000))
		if gold.MACDCross != 1 {
			t.Fatalf("expected MACDCross=+1 (golden cross), got %d (hist=%.4f)", gold.MACDCross, gold.MACDHist)
		}
		death := evaluateScreenerRow("DOGEUSDT", macdDeathCrossBars(0.2))
		if death.MACDCross != -1 {
			t.Fatalf("expected MACDCross=-1 (death cross), got %d (hist=%.4f)", death.MACDCross, death.MACDHist)
		}
	})

	t.Run("RVOL NaN when volume is zero", func(t *testing.T) {
		closes := make([]float64, 40)
		vols := make([]float64, 40)
		for i := range closes {
			closes[i] = 1.08 + float64(i)*0.001
			vols[i] = 0
		}
		r := evaluateScreenerRow("FX:EURUSD", makeScreenerBars(closes, vols))
		if !math.IsNaN(r.RVOL) {
			t.Fatalf("expected NaN RVOL for zero volume, got %v", r.RVOL)
		}
	})

	t.Run("short and empty bars safety", func(t *testing.T) {
		empty := evaluateScreenerRow("EMPTY", nil)
		if !empty.Ready || empty.Rating != ratingNeutral || !math.IsNaN(empty.Last) || !math.IsNaN(empty.RSI) {
			t.Fatalf("unexpected empty evaluation: %+v", empty)
		}
		one := evaluateScreenerRow("ONE", makeScreenerBars([]float64{42.5}, nil))
		if one.Last != 42.5 || !math.IsNaN(one.ChangePct) || !math.IsNaN(one.RSI) || one.Rating != ratingNeutral {
			t.Fatalf("unexpected single-bar evaluation: %+v", one)
		}
		short := evaluateScreenerRow("SHORT", makeScreenerBars([]float64{10, 11, 12, 11.5, 13}, nil))
		if short.Last != 13 || math.IsNaN(short.ChangePct) || !math.IsNaN(short.RSI) || !math.IsNaN(short.RVOL) {
			t.Fatalf("unexpected short-bars evaluation: %+v", short)
		}
	})

	t.Run("early forming bar falls back to last completed candle RVOL unless already spiking", func(t *testing.T) {
		const ivMs = int64(3_600_000)
		closes := make([]float64, 30)
		vols := make([]float64, 30)
		for i := range closes {
			closes[i] = 100 + float64(i)*0.5
			vols[i] = 100
		}
		vols[28] = 220 // just-completed bar had 2.2x RVOL
		vols[29] = 4   // new hourly bar opened 2 minutes ago
		bars := makeScreenerBars(closes, vols)
		earlyNow := bars[29].T + 2*60_000 // 2m into 60m bar (<15%)
		r := evaluateScreenerRowAt("BTCUSDT", bars, ivMs, earlyNow)
		if math.Abs(r.RVOL-2.2) > 1e-6 {
			t.Fatalf("early forming bar expected completed RVOL=2.2, got %.4f", r.RVOL)
		}
		// If the new bar already spiked above previous bar, report live RVOL directly.
		bars[29].V = 300
		rSpike := evaluateScreenerRowAt("BTCUSDT", bars, ivMs, earlyNow)
		wantSpike := 300.0 / ((19*100.0 + 220.0) / 20.0)
		if math.Abs(rSpike.RVOL-wantSpike) > 1e-6 {
			t.Fatalf("live early spike expected RVOL=%.4f, got %.4f", wantSpike, rSpike.RVOL)
		}
	})
}

func TestScreenerParallelAndStaleGen(t *testing.T) {
	var mu sync.Mutex
	var posted []func()
	notify := make(chan struct{}, 1)
	a := testApp()
	a.post = func(fn func()) {
		mu.Lock()
		posted = append(posted, fn)
		mu.Unlock()
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	a.spawn = func(fn func()) { go fn() }
	a.set.Watch = []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT", "XRPUSDT", "ADAUSDT"}
	a.symbol = "BTCUSDT"
	a.interval = "1h"
	a.bars = strongUptrendBars(80000, 250)

	var inFlight, maxInFlight atomic.Int32
	var fetched atomic.Int32
	a.scr.fetchFn = func(ctx context.Context, sym, iv string) ([]market.Bar, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		time.Sleep(15 * time.Millisecond)
		fetched.Add(1)
		return neutralSidewaysBars(100), nil
	}

	a.openScreener()
	// BTCUSDT matches loaded cell (BTCUSDT, 1h), so it evaluates synchronously without fetchFn.
	if !a.scr.Rows[0].Ready || a.scr.Rows[0].Loading || a.scr.Rows[0].Symbol != "BTCUSDT" {
		t.Fatalf("active chart cell did not evaluate immediately: %+v", a.scr.Rows[0])
	}

	drain := func() {
		mu.Lock()
		batch := posted
		posted = nil
		mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
	allDone := func() bool {
		for _, r := range a.scr.Rows {
			if r.Loading {
				return false
			}
		}
		return true
	}

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		drain()
		if allDone() {
			break
		}
		select {
		case <-notify:
		case <-timer.C:
			t.Fatalf("timed out waiting for screener rows: %+v", a.scr.Rows)
		}
	}
	if maxInFlight.Load() > 4 {
		t.Fatalf("worker pool exceeded concurrency limit 4: maxInFlight=%d", maxInFlight.Load())
	}
	if fetched.Load() != 5 {
		t.Fatalf("expected 5 fetched symbols (1 cached from cell), got %d", fetched.Load())
	}
	for _, r := range a.scr.Rows {
		if !r.Ready || r.Loading {
			t.Fatalf("row did not finish: %+v", r)
		}
	}

	// Verify shutdown cancels in-flight context and stale gen drops late replies.
	started := make(chan struct{}, 6)
	cancelled := make(chan struct{}, 6)
	blocked := make(chan struct{})
	defer close(blocked)
	a.set.Screener.Interval = "4h"
	a.scr.fetchFn = func(ctx context.Context, sym, iv string) ([]market.Bar, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			cancelled <- struct{}{}
			return nil, ctx.Err()
		case <-blocked:
			return neutralSidewaysBars(50), nil
		}
	}
	a.runScreener()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start fetchFn")
	}
	a.shutdown()
	if a.scr.Open || a.scr.stop != nil || a.scr.Rows != nil {
		t.Fatalf("shutdown did not close screener: open=%v stop=%v", a.scr.Open, a.scr.stop != nil)
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel in-flight screener context")
	}
}

func screenerMockApp() *application {
	a := testApp()
	a.set.DrawTools = false

	watch := []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT", "XRPUSDT", "ADAUSDT"}
	a.set.Watch = watch
	a.symbol = "BTCUSDT"
	a.interval = "1h"

	dataset := map[string][]market.Bar{
		"BTCUSDT": strongUptrendBars(82000, 260),
		"ETHUSDT": macdGoldenCrossBars(3100),
		"SOLUSDT": oversoldBars(185),
		"BNBUSDT": overboughtBars(640, 190),
		"XRPUSDT": strongDowntrendBars(2.4, 110),
		"ADAUSDT": neutralSidewaysBars(0.85),
	}

	ticks := map[string]float64{
		"BTCUSDT": 0.01, "ETHUSDT": 0.01, "SOLUSDT": 0.01,
		"BNBUSDT": 0.01, "XRPUSDT": 0.0001, "ADAUSDT": 0.0001,
	}
	day := a.dayStart(time.Now())
	for _, s := range watch {
		bName := s[:len(s)-4]
		a.infos[s] = market.Symbol{Name: s, Base: bName, Quote: "USDT", Tick: ticks[s]}
		bars := dataset[s]
		last := bars[len(bars)-1].C
		a.quotes[s] = market.Ticker{Symbol: s, Open: bars[0].O, Last: last, QuoteVolume: 5e8}
		a.dayOpens[s] = dayOpen{day: day, price: bars[0].O}
	}
	a.bars = dataset["BTCUSDT"]
	a.scr.fetchFn = func(_ context.Context, sym, _ string) ([]market.Bar, error) {
		return dataset[sym], nil
	}
	// Run screener worker pool synchronously while Screener is open, while
	// keeping chart open() live network streams disabled as testApp does.
	a.spawn = func(fn func()) {
		if a.scr.Open {
			fn()
		}
	}
	return a
}

// The screener opens again, after a restart too, on the bar size, filter
// and sort picked last.
func TestScreenerKeepsChoices(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	a := screenerMockApp()
	a.file = file
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "技术扫描器")
	click(t, tt, "4h")
	click(t, tt, "超卖 RSI<30")
	click(t, tt, "RSI(14)")
	want := screenerPrefs{Interval: "4h", Filter: "oversold", SortCol: "rsi", SortDesc: true}
	if got := loadSettings(file).Screener; got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}

	b := screenerMockApp()
	b.set.Screener = loadSettings(file).Screener
	tt = newTester(b, true)
	click(t, tt, "工具")
	click(t, tt, "技术扫描器")
	if b.set.Screener != want {
		t.Fatalf("reopened on %+v, want %+v", b.set.Screener, want)
	}
	if rows := b.screenerVisibleRows(); len(rows) != 1 || rows[0].Symbol != "SOLUSDT" {
		t.Fatalf("reopened rows %+v, want the oversold SOLUSDT alone", rows)
	}
}

func TestScreenerUI(t *testing.T) {
	a := screenerMockApp()
	tt := newTester(a, true)

	// 1. Open Screener via top-bar "工具" popover -> "技术扫描器".
	click(t, tt, "工具")
	for _, want := range []string{"技术扫描器", "策略回测", a.keyOf(cmdScreener).String(), a.keyOf(cmdStrategy).String()} {
		if !tt.HasText(want) {
			t.Errorf("Tools popover missing %q in %v", want, tt.Texts())
		}
	}
	click(t, tt, "技术扫描器")
	if !a.scr.Open || !a.modalOpen() {
		t.Fatalf("Tools -> 技术扫描器 did not open Screener: open=%v modalOpen=%v", a.scr.Open, a.modalOpen())
	}

	// Verify all 6 rows scanned and core columns/badges render.
	for _, want := range []string{
		"技术扫描器", "已扫描 6/6", "5m", "15m", "1h", "4h", "1d", "刷新",
		"全部", "买入", "卖出", "超卖 RSI<30", "超买 RSI>70", "放量 >1.5x",
		"品种", "最新价", "涨跌", "RSI(14)", "MACD", "EMA 趋势", "量比", "综合评级",
		"强烈买入", "强烈卖出", "金叉", "多头排列", "空头排列", "震荡", "2.6x",
	} {
		if !tt.HasText(want) {
			t.Errorf("Screener modal missing %q in %v", want, tt.Texts())
		}
	}

	// Save dark screenshot for visual inspection.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "screener-dark")

	// 2. Test filter pills: 买入, 超卖 RSI<30, 放量 >1.5x, 全部.
	click(t, tt, "买入")
	buyRows := a.screenerVisibleRows()
	if len(buyRows) == 0 {
		t.Fatal("买入 filter returned 0 rows")
	}
	for _, r := range buyRows {
		if r.Rating < ratingBuy {
			t.Errorf("买入 filter kept non-buy row %s (rating=%d)", r.Symbol, r.Rating)
		}
	}

	click(t, tt, "超卖 RSI<30")
	osRows := a.screenerVisibleRows()
	if len(osRows) != 1 || osRows[0].Symbol != "SOLUSDT" {
		t.Fatalf("超卖 RSI<30 filter expected [SOLUSDT], got %+v", osRows)
	}

	click(t, tt, "放量 >1.5x")
	rvolRows := a.screenerVisibleRows()
	if len(rvolRows) != 2 {
		t.Fatalf("放量 >1.5x filter expected 2 rows (BTCUSDT, BNBUSDT), got %d: %+v", len(rvolRows), rvolRows)
	}
	for _, r := range rvolRows {
		if r.RVOL < 1.5 {
			t.Errorf("放量 >1.5x kept low-RVOL row %s (%.2f)", r.Symbol, r.RVOL)
		}
	}

	click(t, tt, "全部")
	if got := len(a.screenerVisibleRows()); got != 6 {
		t.Fatalf("全部 filter expected 6 rows, got %d", got)
	}

	// 3. Test sorting by RSI(14) (desc then asc) and 综合评级.
	click(t, tt, "RSI(14)")
	if a.set.Screener.SortCol != "rsi" || !a.set.Screener.SortDesc || !tt.HasText("RSI(14) ▼") {
		t.Fatalf("clicking RSI(14) did not sort desc: col=%q desc=%v", a.set.Screener.SortCol, a.set.Screener.SortDesc)
	}
	descRSI := a.screenerVisibleRows()
	if descRSI[0].Symbol != "BNBUSDT" {
		t.Fatalf("expected highest RSI (BNBUSDT) first, got %s (%.2f)", descRSI[0].Symbol, descRSI[0].RSI)
	}
	click(t, tt, "RSI(14)")
	if a.set.Screener.SortCol != "rsi" || a.set.Screener.SortDesc || !tt.HasText("RSI(14) ▲") {
		t.Fatalf("second click on RSI(14) did not flip to asc: col=%q desc=%v", a.set.Screener.SortCol, a.set.Screener.SortDesc)
	}
	ascRSI := a.screenerVisibleRows()
	if ascRSI[0].Symbol != "SOLUSDT" {
		t.Fatalf("expected lowest RSI (SOLUSDT) first, got %s (%.2f)", ascRSI[0].Symbol, ascRSI[0].RSI)
	}

	click(t, tt, "综合评级")
	if a.set.Screener.SortCol != "rating" || !a.set.Screener.SortDesc || !tt.HasText("综合评级 ▼") {
		t.Fatalf("clicking 综合评级 did not sort desc: col=%q desc=%v", a.set.Screener.SortCol, a.set.Screener.SortDesc)
	}
	byRating := a.screenerVisibleRows()
	if byRating[0].Rating != ratingStrongBuy {
		t.Fatalf("expected Strong Buy first, got %+v", byRating[0])
	}

	// 4. Switch interval to 4h and click a row to switch active chart and close Screener.
	click(t, tt, "4h")
	if a.set.Screener.Interval != "4h" {
		t.Fatalf("expected screener interval 4h, got %q", a.set.Screener.Interval)
	}
	click(t, tt, "切换到 ETH/USDT")
	if a.scr.Open || a.modalOpen() {
		t.Fatal("clicking screener row did not close Screener")
	}
	if a.symbol != "ETHUSDT" || a.interval != "4h" {
		t.Fatalf("clicking screener row switched to (%s, %s), want (ETHUSDT, 4h)", a.symbol, a.interval)
	}
	a.bars, a.loading, a.stream = macdGoldenCrossBars(3100), false, live
	tt.Frame()
	tt.Frame()

	// 5. Alt+S reopens Screener.
	press(tt, ui.Alt, ui.KeyS)
	if !a.scr.Open || !a.modalOpen() {
		t.Fatal("Alt+S did not reopen Screener")
	}
	if len(a.scr.Rows) == 0 {
		t.Fatal("reopened screener did not populate rows")
	}
	click(t, tt, "关闭扫描器")
	if a.scr.Rows != nil {
		t.Fatal("closed screener retained rows")
	}
	if a.scr.Open || a.modalOpen() {
		t.Fatal("关闭扫描器 did not close Screener")
	}

	// 6. Verify English mode renders zero Chinese across Tools popover and Screener modal.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := screenerMockApp()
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
	click(t, ttEn, "Technical screener")
	noChinese("Screener modal")
	for _, want := range []string{"Technical screener", "Scanned 6/6", "Strong buy", "Strong sell", "Uptrend", "Downtrend", "Sideways", "Oversold RSI<30", "High vol >1.5x"} {
		if !ttEn.HasText(want) {
			t.Errorf("English Screener missing %q in %v", want, ttEn.Texts())
		}
	}
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "screener-light-en")
}
