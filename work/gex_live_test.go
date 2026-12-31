package main

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"candle/market"
)

// TestGEXLive fetches Deribit's BTC and ETH options and prints the levels
// the panel would show. CANDLE_LIVE=1 turns it on.
func TestGEXLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = market.SystemProxy
	hc := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	for _, coin := range []string{"BTC", "ETH"} {
		start := time.Now()
		opts, err := (market.Deribit{HTTP: hc}).Options(context.Background(), coin)
		if err != nil {
			t.Fatal(err)
		}
		fetched := time.Since(start)
		r := buildGEX(coin, opts, time.Now())
		if len(opts) < 100 || r.spot <= 0 || len(r.levels) < 3 {
			t.Fatalf("%s: %d options, spot %v, %d levels", coin, len(opts), r.spot, len(r.levels))
		}
		t.Logf("%s: %d options in %v, built in %v, %d strikes", coin, len(opts), fetched.Round(time.Millisecond),
			time.Since(start.Add(fetched)).Round(time.Millisecond), len(r.strikes))
		t.Logf("%s spot %.2f  gamma at price %+.1f $M/1%%  zero gamma %.0f (%+.2f%%)", coin, r.spot, r.atPrice/1e6,
			r.flip, (r.flip/r.spot-1)*100)
		for _, l := range r.levels {
			t.Logf("  %-16s %9.0f  %+6.2f%%  %+8.2f $M", gexLevelName(l), l.price, (l.price/r.spot-1)*100, l.gex/1e6)
		}
	}
}
