package market

import (
	"context"
	"math"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestPriceAdjustmentLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") != "1" {
		t.Skip("CANDLE_LIVE=1 enables real forward, backward and raw price checks")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = SystemProxy
	client := &http.Client{Transport: tr, Timeout: 8 * time.Second}
	defer client.CloseIdleConnections()
	sym := "SSE:600795"
	end := time.Date(2024, 6, 28, 15, 0, 0, 0, shanghai).UnixMilli()
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareAuto} {
		for _, interval := range []string{"1d", "1w", "1M"} {
			t.Run(source.Label()+"/"+interval, func(t *testing.T) {
				modes := make(map[PriceAdjustment][]Bar)
				for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward, AdjustmentNone} {
					t.Run(adjustment.Label(), func(t *testing.T) {
						e := Eastmoney{AShareSource: source, Adjustment: adjustment, HTTP: client}
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						bars, err := e.Klines(ctx, sym, interval, end, 5)
						if err != nil || len(bars) == 0 {
							t.Fatalf("%s %s %s: %d bars, %v", source.Label(), interval, adjustment.Label(), len(bars), err)
						}
						for i, b := range bars {
							if b.T > end || i > 0 && b.T <= bars[i-1].T || b.O <= 0 || b.C <= 0 || math.IsNaN(b.C) || math.IsInf(b.C, 0) || b.H < max(b.O, b.C) || b.L > min(b.O, b.C) || b.V < 0 {
								t.Fatalf("invalid real bar: %+v", b)
							}
						}
						modes[adjustment] = bars
						last := bars[len(bars)-1]
						t.Logf("%s %s %s: %d bars, last %s O/H/L/C/V %.3f/%.3f/%.3f/%.3f/%.0f", source.Label(), interval, adjustment.Label(), len(bars), time.UnixMilli(last.T).In(shanghai).Format(time.DateOnly), last.O, last.H, last.L, last.C, last.V)
					})
				}
				if len(modes) != 3 {
					return
				}
				raw := modes[AdjustmentNone]
				for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward} {
					bars := modes[adjustment]
					if len(bars) != len(raw) {
						t.Errorf("%s has %d bars, raw %d", adjustment.Label(), len(bars), len(raw))
						continue
					}
					different := false
					for i, b := range bars {
						if b.T != raw[i].T || b.V != raw[i].V {
							t.Errorf("adjustment changed time/volume: %+v, raw %+v", b, raw[i])
						}
						different = different || b.O != raw[i].O || b.C != raw[i].C
					}
					if !different {
						t.Errorf("%s historical prices equal raw; adjustment could not be verified", adjustment.Label())
					}
				}
			})
		}
	}
}
