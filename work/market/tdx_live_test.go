package market

import (
	"context"
	"math"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestTDXLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") != "1" {
		t.Skip("CANDLE_LIVE=1 enables public minute-history requests")
	}
	sym := os.Getenv("CANDLE_TDX_SYMBOL")
	if sym == "" {
		sym = "SSE:600795"
	}
	in, ok := InstrumentOf(sym)
	if !ok || in.Loc != shanghai {
		t.Fatalf("not an A-share market: %s", sym)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = SystemProxy
	e := Eastmoney{HTTP: &http.Client{Transport: tr, Timeout: 15 * time.Second}, MinuteHistory: true}
	end, total := int64(0), 0
	var first, last Bar
	for page := 0; page < 80; page++ {
		bars, err := e.tdxPeriodKlines(ctx, in, "1m", end, 1000)
		if err != nil || len(bars) == 0 && total == 0 {
			t.Fatalf("%s page %d: %d bars, %v", sym, page, len(bars), err)
		}
		for i, b := range bars {
			if i > 0 && b.T <= bars[i-1].T || end != 0 && b.T > end || math.IsNaN(b.C) || b.V < 0 {
				t.Fatalf("invalid %s page %d bar %d: %+v", sym, page, i, b)
			}
		}
		if len(bars) > 0 {
			first = bars[0]
			if total == 0 {
				last = bars[len(bars)-1]
			}
			end = first.T - 1
			total += len(bars)
		}
		if len(bars) < 1000 {
			break
		}
	}
	show := func(b Bar) string { return time.UnixMilli(b.T).In(in.Loc).Format("2006-01-02 15:04") }
	t.Logf("TDX %s: %d genuine 1m bars, %s .. %s", sym, total, show(first), show(last))
	if total < 1000 {
		t.Fatal("too little history to verify pagination")
	}
	page, err := e.Klines(ctx, sym, "1m", first.T+999*60_000, 1000)
	if err != nil || len(page) == 0 || page[0].T < first.T {
		t.Fatalf("integrated older-history feed: %d bars, %v", len(page), err)
	}
	t.Logf("Eastmoney/Tencent/TDX fallback: %d bars, %s .. %s", len(page), show(page[0]), show(page[len(page)-1]))
}

func TestTDXMultiPeriodLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") != "1" {
		t.Skip("CANDLE_LIVE=1 enables public TDX multi-period bars and quotes")
	}
	sym := os.Getenv("CANDLE_TDX_SYMBOL")
	if sym == "" {
		sym = "SSE:600795"
	}
	if !IsAShare(sym) {
		t.Fatalf("not an A-share market: %s", sym)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	e := Eastmoney{AShareSource: AShareTDX}
	for _, address := range tdxHistoryServers {
		probe, stop := context.WithTimeout(ctx, 3*time.Second)
		candidate := e
		candidate.TDX = address
		bars, err := candidate.Klines(probe, sym, "1m", 0, 2)
		stop()
		t.Logf("TDX node %s: %d bars, %v", address, len(bars), err)
		if err == nil && len(bars) > 0 {
			e = candidate
			break
		}
	}
	if e.TDX == "" {
		t.Fatal("no public TDX node answered within the bounded probes")
	}
	latest := make(map[string]Bar)
	for _, interval := range []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "12h", "7m", "45m", "6h", "1d", "1w", "1M", "2d", "2w", "3M"} {
		request, stop := context.WithTimeout(ctx, 3*time.Second)
		bars, err := e.Klines(request, sym, interval, 0, 5)
		stop()
		if err != nil || len(bars) == 0 {
			t.Errorf("TDX %s %s: %d bars, %v", sym, interval, len(bars), err)
			continue
		}
		for i, b := range bars {
			if b.C <= 0 || math.IsNaN(b.C) || b.V < 0 || i > 0 && b.T <= bars[i-1].T {
				t.Errorf("TDX %s %s invalid bar: %+v", sym, interval, b)
			}
		}
		last := bars[len(bars)-1]
		latest[interval] = last
		t.Logf("TDX %s %s: %d raw bars, %s .. %s, last O/H/L/C/V %.3f/%.3f/%.3f/%.3f/%.0f", sym, interval, len(bars),
			time.UnixMilli(bars[0].T).In(shanghai).Format("2006-01-02 15:04"), time.UnixMilli(last.T).In(shanghai).Format("2006-01-02 15:04"), last.O, last.H, last.L, last.C, last.V)
	}
	if day, four := latest["1d"], latest["4h"]; day.T == four.T && day.V > 0 && math.Abs(day.V-four.V)/day.V > 0.001 {
		t.Errorf("TDX daily/intraday volume units differ: day %.0f, 4h %.0f", day.V, four.V)
	}
	quotes, err := e.Quotes(ctx, []string{sym, "SZSE:000001", "SSE:000001"})
	if err != nil || len(quotes) == 0 {
		t.Fatalf("TDX public quotes: %+v, %v", quotes, err)
	}
	for _, q := range quotes {
		if q.Last <= 0 || q.Open <= 0 {
			t.Errorf("invalid TDX quote: %+v", q)
		}
		t.Logf("TDX quote %s: last %.3f, previous close %.3f", q.Symbol, q.Last, q.Open)
	}
}
