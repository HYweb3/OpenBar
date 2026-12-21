// hlposread is a READ-ONLY Hyperliquid position/balance query. It never
// places, cancels or modifies any order. Prints raw clearinghouseState counts
// as evidence so an empty result can be distinguished from a failed query.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"candle/market"
	"candle/secret"
	"candle/trading"
)

var httpClient = &http.Client{Transport: &http.Transport{Proxy: market.SystemProxy}, Timeout: 25 * time.Second}

func info(user string, req map[string]any) map[string]any {
	req["user"] = user
	b, _ := json.Marshal(req)
	resp, e := httpClient.Post("https://api.hyperliquid.xyz/info", "application/json", bytes.NewReader(b))
	if e != nil {
		return map[string]any{"ERR": e.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func assetCount(v map[string]any) int {
	arr, _ := v["assetPositions"].([]any)
	return len(arr)
}

func main() {
	base, _ := os.UserConfigDir()
	file := filepath.Join(base, "OpenBar", "trading", "accounts.json")
	cfgs, err := trading.LoadConfigs(file, secret.System(filepath.Dir(file)))
	if err != nil {
		fmt.Println("load configs:", err)
		return
	}
	var target *trading.Config
	for i := range cfgs {
		if cfgs[i].Name == "hyper1" {
			target = &cfgs[i]
			break
		}
	}
	if target == nil {
		fmt.Println("account hyper1 not found")
		return
	}
	wallet := target.APIKey
	masked := wallet
	if len(masked) > 10 {
		masked = masked[:6] + "..." + masked[len(masked)-4:]
	}
	role := info(wallet, map[string]any{"type": "userRole"})
	roleName, _ := role["role"].(string)
	master := wallet
	if strings.EqualFold(roleName, "agent") {
		if d, ok := role["data"].(map[string]any); ok {
			if u, _ := d["user"].(string); u != "" {
				master = u
			}
		}
	}
	masterMasked := master
	if len(masterMasked) > 10 {
		masterMasked = masterMasked[:6] + "..." + masterMasked[len(masterMasked)-4:]
	}

	// Main dex clearinghouse + HIP-3 xyz clearinghouse, read only.
	mainCH := info(master, map[string]any{"type": "clearinghouseState"})
	xyzCH := info(master, map[string]any{"type": "clearinghouseState", "dex": "xyz"})

	// OpenBar's own parser view for the HIP-3 symbol.
	client, e := trading.NewClient(*target, httpClient)
	var ps []trading.Position
	var pe string
	if e == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		ps, e = client.Positions(ctx, "xyz:GOLDUSDC")
		if e != nil {
			pe = e.Error()
		}
	}

	result := map[string]any{
		"account":                    target.Name,
		"agentWallet":                masked,
		"userRole":                   roleName,
		"masterAccount":              masterMasked,
		"mainDexAssetPositions":      assetCount(mainCH),
		"xyzDexAssetPositions":       assetCount(xyzCH),
		"xyzRawAssetPositions":       xyzCH["assetPositions"],
		"openbarParsedGOLDPositions": ps,
		"openbarParseError":          pe,
	}
	b, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(b))
}
