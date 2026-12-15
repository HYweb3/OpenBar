package trading

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

func TestHLCoinPreservesHIP3DexAndLowercaseAssets(t *testing.T) {
	cases := map[string]string{
		"xyz:GOLDUSDC":               "xyz:GOLD",
		"xyz:GOLDUSDT":               "xyz:GOLD",
		"HYPERLIQUID:xyz:GOLDUSDC.P": "xyz:GOLD",
		"kPEPEUSDC":                  "kPEPE",
		"HYPERLIQUID:kPEPEUSDC.P":    "kPEPE",
		"BTCUSDT":                    "BTC",
		"BTCUSDC":                    "BTC",
	}
	for in, want := range cases {
		if got := hlCoin(in); got != want {
			t.Errorf("hlCoin(%q) = %q, want %q", in, got, want)
		}
	}
	if got := hlNativeSymbol("xyz:GOLD"); got != "xyz:GOLDUSDC" {
		t.Errorf("hlNativeSymbol = %q", got)
	}
	if got := hlNativeSymbol("kPEPE"); got != "kPEPEUSDC" {
		t.Errorf("hlNativeSymbol lowercase asset = %q", got)
	}
	if dex, name := hlSplitCoin("xyz:GOLDUSDC"); dex != "xyz" || name != "GOLDUSDC" {
		t.Errorf("hlSplitCoin = %q, %q", dex, name)
	}
}

func TestHLMetaUsesHIP3Dex(t *testing.T) {
	gotDex := ""
	routes := map[string]func(*http.Request) (int, string){
		"POST /info type=perpDexs": func(r *http.Request) (int, string) {
			return 200, `[null,{"name":"xyz"},{"name":"flx"}]`
		},
		"POST /info type=meta": func(r *http.Request) (int, string) {
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				Dex string `json:"dex"`
			}
			_ = json.Unmarshal(raw, &req)
			gotDex = req.Dex
			return 200, `{"universe":[{"name":"GOLD","szDecimals":2,"maxLeverage":10}]}`
		},
	}
	secret := "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	c, err := NewClient(Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}, &http.Client{Transport: bodyAwareRoundTripper{routes: routes}})
	if err != nil {
		t.Fatal(err)
	}
	coins, err := c.hlMeta(context.Background(), "xyz:GOLDUSDC")
	if err != nil {
		t.Fatal(err)
	}
	if gotDex != "xyz" {
		t.Fatalf("meta dex = %q, want xyz", gotDex)
	}
	if len(coins) != 1 || coins[0].Name != "xyz:GOLD" {
		t.Fatalf("HIP-3 universe = %+v", coins)
	}
}
