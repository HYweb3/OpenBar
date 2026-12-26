package trading

import "testing"

// Gate spot pairs quoted in assets beyond USDT reduce to their base coin and
// pass symbol validation in their native underscore form.
func TestGateQuoteSymbols(t *testing.T) {
	c := &Client{cfg: Config{Exchange: Gate, Market: Spot}}
	for sym, want := range map[string]string{
		"BTC_USDT":  "BTC",
		"ETH_BTC":   "ETH",
		"ETH_GUSD":  "ETH",
		"BTC_USD1":  "BTC",
		"BTC_RLUSD": "BTC",
		"ETH_USD":   "ETH",
		"ETH_DAI":   "ETH",
	} {
		if got := BaseSymbol(sym); got != want {
			t.Fatalf("BaseSymbol(%q) = %q, want %q", sym, got, want)
		}
		if err := c.validateSymbol(sym); err != nil {
			t.Fatalf("validateSymbol(%q): %v", sym, err)
		}
	}
	if err := c.validateSymbol("ETHGUSD"); err == nil {
		t.Fatal("a normalized non-USDT Gate spot symbol was accepted")
	}
}
