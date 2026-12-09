package main

import (
	"net/http"
	"os"
	"testing"
	"time"

	"candle/deriv"
	"candle/market"
)

// liveHTTP is a client through the system's proxy, as the app's.
func liveHTTP(t *testing.T) *http.Client {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

// TestOpenInterestLive runs 持仓量 on BTCUSDT.P's 5-minute bars against
// Binance for 20 seconds and prints what it drew and the regimes.
// CANDLE_LIVE=1 turns it on.
func TestOpenInterestLive(t *testing.T) {
	hc := liveHTTP(t)
	perp := market.Perp{HTTP: hc}
	a := perpApp()
	a.open("BTCUSDT.P", "5m")
	bars, err := perp.Klines(t.Context(), "BTCUSDT.P", "5m", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.loading, a.bars, a.stream = false, bars, live
	a.derivsOf = func(sym string) (derivSource, bool) { return perp, binancePerp(sym) }
	posts := make(chan func(), 64)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	f, err := perp.Funding(t.Context(), "BTCUSDT.P")
	if err != nil {
		t.Fatal(err)
	}
	f.Hours, _ = perp.FundingHours(t.Context(), "BTCUSDT.P")
	a.funding, a.fundingOf = f, "BTCUSDT.P"
	k, _ := kindOf("oi")
	a.addIndicator(k)
	ind := &a.indicators[len(a.indicators)-1]
	t0 := time.Now()
	a.seriesFor(ind)
	for end := time.After(20 * time.Second); ; {
		select {
		case fn := <-posts:
			fn()
			a.seriesFor(ind)
			continue
		case <-end:
		}
		break
	}
	d := a.deriv
	s := a.seriesFor(ind)
	n, first := len(a.bars), -1
	for i := range n {
		if s.at(0, i) == s.at(0, i) && first < 0 {
			first = i
		}
	}
	t.Logf("in %v: %d polls, %d history samples (%s) back to %s, first bar with OI %d of %d",
		time.Since(t0).Round(time.Millisecond), len(d.live), len(d.hist), d.period,
		time.UnixMilli(d.histFrom).Format(time.DateTime), first, n)
	if first < 0 || first > n/2 || len(d.live) < 3 || d.err != "" {
		t.Fatalf("first %d, polls %d, err %q", first, len(d.live), d.err)
	}
	for _, i := range []int{first, n - 3, n - 2, n - 1} {
		t.Logf("  bar %s close %.1f  OI %.3f", time.UnixMilli(a.bars[i].T).Format(time.DateTime), a.bars[i].C, s.at(0, i))
	}
	for _, w := range regimeWindows {
		if c, ok := d.regime(w.ms); ok {
			t.Logf("  %s: %s  price %+.3f%%  OI %+.3f%% (%+.1f)", w.name, regimeNames[c.Regime], c.Price*100, c.OI*100, c.OIDelta)
		} else {
			t.Logf("  %s: 收集中", w.name)
		}
	}
	t.Logf("  funding %+.5f%% every %gh; %s", f.Rate*100, f.Hours, fundingText(f))
}

// TestLiquidationMapLive runs the model over BTCUSDT.P's 24 hours and 7
// days and prints its strongest bands. CANDLE_LIVE=1 turns it on.
func TestLiquidationMapLive(t *testing.T) {
	perp := market.Perp{HTTP: liveHTTP(t)}
	for _, win := range []int{1, 3} {
		w := liqMapWindows[win]
		t0 := time.Now()
		m, err := loadLiqMap(t.Context(), perp, "BTCUSDT.P", w)
		if err != nil || len(m.Times) < w.bars || m.Scale <= 0 {
			t.Fatalf("%s: %d columns, scale %v, %v", w.name, len(m.Times), m.Scale, err)
		}
		f, err := perp.Funding(t.Context(), "BTCUSDT.P")
		if err != nil {
			t.Fatal(err)
		}
		c := deriv.SummarizeClusters(m, f.Mark, 2)
		t.Logf("%s (%s bars): %d columns in %v, prices %.0f–%.0f, mark %.1f", w.name, w.period, len(m.Times), time.Since(t0).Round(time.Millisecond), m.Range.Min, m.Range.Max, f.Mark)
		if c.Above != nil {
			t.Logf("  shorts above: $%s at ≈ %.0f (%+.2f%%)", formatVolume(c.Above.Notional), c.Above.Price, (c.Above.Price/f.Mark-1)*100)
		}
		if c.Below != nil {
			t.Logf("  longs below:  $%s at ≈ %.0f (%+.2f%%)", formatVolume(c.Below.Notional), c.Below.Price, (c.Below.Price/f.Mark-1)*100)
		}
		t.Logf("  waiting: longs $%s, shorts $%s", formatVolume(c.LongTotal), formatVolume(c.ShortTotal))
	}
}
