package main

import (
	"slices"
	"testing"

	"candle/lang"
	"candle/market"
)

// The coins' market caps are found, imported from TradingView and shown
// in a section of their own, on bars of 5 minutes and longer (#231).
func TestCryptoMarketCaps(t *testing.T) {
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	for q, want := range map[string]string{"btc.d": "CRYPTOCAP:BTC.D", "total3": "CRYPTOCAP:TOTAL3", "总市值": "CRYPTOCAP:TOTAL"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v, want %s first", q, hits, want)
		}
	}
	a.importWatch("CRYPTOCAP:BTC.D,CRYPTOCAP:USDT.D")
	if !slices.Contains(a.set.Watch, "CRYPTOCAP:BTC.D") || sectionOf("CRYPTOCAP:BTC.D") != "cap" {
		t.Fatalf("imported %v", a.set.Watch)
	}
	if _, ok := a.feedOf("CRYPTOCAP:BTC.D").(market.CryptoCap); !ok {
		t.Fatal("not from CoinMarketCap")
	}
	a.open("CRYPTOCAP:TOTAL", "1m")
	if a.interval != "5m" {
		t.Fatalf("opened on %s", a.interval)
	}
	if !a.hasBarsOf("CRYPTOCAP:TOTAL", "2h") || a.hasBarsOf("CRYPTOCAP:TOTAL", "3m") || a.hasBarsOf("CRYPTOCAP:TOTAL", intradayKey) {
		t.Fatal("the bar sizes offered")
	}
	lang.Set("en")
	if got := a.venue("CRYPTOCAP:TOTAL"); got != "CoinMarketCap · USD billions · 5 min late" {
		t.Fatalf("in English: %q", got)
	}
}
