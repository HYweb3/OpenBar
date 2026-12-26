package market

import (
	"context"
	"math"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestTDXQuoteUnitsLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") != "1" {
		t.Skip("CANDLE_LIVE=1 enables TDX/Tencent quote unit comparisons")
	}
	ids := []string{
		"SSE:600795", "SZSE:000001",
		"SSE:510300", "SZSE:159915", "SSE:588000",
		"SSE:113052", "SZSE:127045",
		"SSE:000001", "SSE:000905", "SZSE:399001", "SZSE:399300",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var quotes []Ticker
	for _, address := range tdxHistoryServers {
		probe, stop := context.WithTimeout(ctx, 3*time.Second)
		got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Quotes(probe, ids)
		stop()
		t.Logf("TDX node %s: %d quotes, %v", address, len(got), err)
		if err == nil && len(got) == len(ids) {
			quotes = got
			break
		}
	}
	if len(quotes) != len(ids) {
		t.Fatal("no public TDX node returned every quote within bounded probes")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = SystemProxy
	defer tr.CloseIdleConnections()
	tencent, err := (Eastmoney{
		AShareSource: AShareTencent,
		HTTP:         &http.Client{Transport: tr, Timeout: 15 * time.Second},
	}).Quotes(ctx, ids)
	if err != nil || len(tencent) != len(ids) {
		t.Fatalf("Tencent comparison quotes: %d, %v", len(tencent), err)
	}
	byID := make(map[string]Ticker, len(tencent))
	for _, q := range tencent {
		byID[q.Symbol] = q
	}
	t.Logf("quote comparison at %s", time.Now().In(shanghai).Format(time.RFC3339))
	seen := make(map[string]bool, len(quotes))
	for _, q := range quotes {
		t.Run(q.Symbol, func(t *testing.T) {
			other, ok := byID[q.Symbol]
			if !ok || seen[q.Symbol] || q.Last <= 0 || q.Open <= 0 || other.Last <= 0 || other.Open <= 0 {
				t.Fatalf("missing, duplicate or invalid quote: TDX %+v, Tencent %+v", q, other)
			}
			seen[q.Symbol] = true
			in, _ := InstrumentOf(q.Symbol)
			market, _ := tdxMarket(in)
			divisor, err := tdxQuoteDivisor(market, in.Code)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("TDX last/base %.4f/%.4f change %.4f%%; Tencent %.4f/%.4f %.4f%%; divisor %.0f",
				q.Last, q.Open, q.Change()*100, other.Last, other.Open, other.Change()*100, divisor)
			// Previous close is fixed. Allow one quote unit for provider rounding.
			if math.Abs(q.Open-other.Open) > 1/divisor+1e-9 {
				t.Errorf("previous close units differ: TDX %.4f, Tencent %.4f", q.Open, other.Open)
			}
			// Sequential requests can observe different trades during an open session.
			if math.Abs(q.Last-other.Last) > math.Max(2/divisor, other.Last*0.005) {
				t.Errorf("latest price units differ: TDX %.4f, Tencent %.4f", q.Last, other.Last)
			}
			if math.Abs(q.Change()-other.Change()) > 0.005+2/divisor/other.Open {
				t.Errorf("change differs: TDX %.6f, Tencent %.6f", q.Change(), other.Change())
			}
		})
	}
}
