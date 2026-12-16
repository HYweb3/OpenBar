package trading

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"testing"
)

func numOf(v any) int {
	f, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
	return int(f)
}

func bodyMap(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

const hip3PerpDexs = `[null,{"name":"xyz"},{"name":"flx"}]`

// HIP-3 perps (e.g. xyz:TSLA) are routed purely by a global asset id of
// 110000 + (dex index-1)*10000 + universe index. The signed order/cancel action
// must NOT carry a dex field (the venue rejects unknown fields), but the info
// queries (clearinghouseState / open orders / fills) MUST carry dex.
func TestHip3AssetOffsetAndDexQueries(t *testing.T) {
	const secret = "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	cfg := Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}

	var exchangeBody map[string]any
	var posDex, openDex, fillDex string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info": func(r *http.Request) (int, string) {
			m := bodyMap(t, r)
			switch str(m, "type") {
			case "perpDexs":
				return 200, hip3PerpDexs
			case "meta":
				if str(m, "dex") == "xyz" {
					return 200, `{"universe":[{"name":"xyz:TSLA","szDecimals":3}]}`
				}
				return 200, `{"universe":[{"name":"BTC","szDecimals":5}]}`
			case "userRole":
				return 200, `{"role":"user"}`
			case "clearinghouseState":
				posDex = str(m, "dex")
				return 200, `{"assetPositions":[],"marginSummary":{"accountValue":"100","withdrawable":"100"}}`
			case "frontendOpenOrders":
				openDex = str(m, "dex")
				return 200, `[]`
			case "userFills":
				fillDex = str(m, "dex")
				return 200, `[]`
			case "allMids":
				return 200, `{}`
			case "l2Book":
				return 200, `{"levels":[[{"px":"370"}],[{"px":"372"}]]}`
			}
			return 200, `{}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			exchangeBody = bodyMap(t, r)
			return 200, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":"1"}}]}}}`
		},
	}
	c := newRoutedClient(t, cfg, routes)
	ctx := context.Background()

	if _, e := c.Place(ctx, OrderRequest{Symbol: "xyz:TSLAUSDC", Side: "buy", Type: "limit", Amount: "0.03", Price: "370", ClientID: "ob1"}); e != nil {
		t.Fatalf("place: %v", e)
	}
	a, _ := exchangeBody["action"].(map[string]any)
	if _, ok := a["dex"]; ok {
		t.Fatalf("order action must NOT carry dex (venue rejects it): %+v", a)
	}
	orders, _ := a["orders"].([]any)
	if len(orders) != 1 {
		t.Fatalf("orders len=%d", len(orders))
	}
	wire, _ := orders[0].(map[string]any)
	// xyz is dex index 1 -> base 110000; TSLA is universe index 0 -> 110000.
	if got := numOf(wire["a"]); got != 110000 {
		t.Fatalf("HIP-3 asset id = %v, want 110000; wire=%+v", wire["a"], wire)
	}

	if _, e := c.Positions(ctx, "xyz:TSLAUSDC"); e != nil {
		t.Fatalf("positions: %v", e)
	}
	if posDex != "xyz" {
		t.Fatalf("positions dex = %q, want xyz", posDex)
	}
	if _, e := c.Orders(ctx, "xyz:TSLAUSDC", false); e != nil {
		t.Fatalf("orders: %v", e)
	}
	if openDex != "xyz" {
		t.Fatalf("open orders dex = %q, want xyz", openDex)
	}
	if _, e := c.Orders(ctx, "xyz:TSLAUSDC", true); e != nil {
		t.Fatalf("fills: %v", e)
	}
	if fillDex != "xyz" {
		t.Fatalf("fills dex = %q, want xyz", fillDex)
	}

	// Main dex: asset id is the plain universe index and no dex query param.
	exchangeBody, posDex = nil, ""
	if _, e := c.Place(ctx, OrderRequest{Symbol: "BTCUSDC", Side: "buy", Type: "limit", Amount: "0.0001", Price: "370", ClientID: "ob2"}); e != nil {
		t.Fatalf("main place: %v", e)
	}
	a, _ = exchangeBody["action"].(map[string]any)
	orders, _ = a["orders"].([]any)
	wire, _ = orders[0].(map[string]any)
	if got := numOf(wire["a"]); got != 0 {
		t.Fatalf("main asset id = %v, want 0; wire=%+v", wire["a"], wire)
	}
	if _, e := c.Positions(ctx, "BTCUSDC"); e != nil {
		t.Fatalf("main positions: %v", e)
	}
	if posDex != "" {
		t.Fatalf("main positions dex = %q, want empty", posDex)
	}
}

func TestHip3CancelAssetOffset(t *testing.T) {
	const secret = "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	cfg := Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}
	var gotDex string
	var cancelWire map[string]any
	routes := map[string]func(*http.Request) (int, string){
		"POST /info": func(r *http.Request) (int, string) {
			m := bodyMap(t, r)
			switch str(m, "type") {
			case "perpDexs":
				return 200, hip3PerpDexs
			case "meta":
				return 200, `{"universe":[{"name":"xyz:TSLA","szDecimals":3}]}`
			case "userRole":
				return 200, `{"role":"user"}`
			}
			return 200, `{}`
		},
		"POST /exchange": func(r *http.Request) (int, string) {
			b, _ := io.ReadAll(r.Body)
			var env map[string]any
			_ = json.Unmarshal(b, &env)
			a, _ := env["action"].(map[string]any)
			if d, ok := a["dex"]; ok {
				gotDex = str(map[string]any{"d": d}, "d")
			}
			cs, _ := a["cancels"].([]any)
			if len(cs) > 0 {
				cancelWire, _ = cs[0].(map[string]any)
			}
			return 200, `{"status":"ok","response":{"type":"cancel","data":{"statuses":["success"]}}}`
		},
	}
	c := newRoutedClient(t, cfg, routes)
	if e := c.Cancel(context.Background(), Order{ClientID: "ob1", Symbol: "xyz:TSLAUSDC"}); e != nil {
		t.Fatalf("cancel: %v", e)
	}
	if gotDex != "" {
		t.Fatalf("cancel action must not carry dex, got %q", gotDex)
	}
	if got := numOf(cancelWire["asset"]); got != 110000 {
		t.Fatalf("cancel asset = %v, want 110000; wire=%+v", cancelWire["asset"], cancelWire)
	}
}

// HIP-3 coins are absent from the default allMids payload. Positions must
// request the builder dex's mids too, or the position has no mark price and
// TP/SL setup fails with "A current mark price is required to set protection".
func TestHip3PositionMarkPriceFromDexAllMids(t *testing.T) {
	const secret = "012345678901234567890123456789012345678901234567890123456789abcd"
	addr := "0x0000000000000000000000000000000000000001"
	cfg := Config{Exchange: Hyperliquid, Market: Perpetual, APIKey: addr, Secret: secret}
	var midsDexs []string
	routes := map[string]func(*http.Request) (int, string){
		"POST /info": func(r *http.Request) (int, string) {
			m := bodyMap(t, r)
			switch str(m, "type") {
			case "perpDexs":
				return 200, hip3PerpDexs
			case "meta":
				if str(m, "dex") == "xyz" {
					return 200, `{"universe":[{"name":"xyz:XYZ100","szDecimals":3}]}`
				}
				return 200, `{"universe":[{"name":"BTC","szDecimals":5}]}`
			case "userRole":
				return 200, `{"role":"user"}`
			case "clearinghouseState":
				if str(m, "dex") == "xyz" {
					return 200, `{"assetPositions":[{"position":{"coin":"xyz:XYZ100","szi":"0.001","entryPx":"26045","unrealizedPnl":"-0.01","leverage":{"type":"cross","value":5}}}],"marginSummary":{"accountValue":"100","withdrawable":"100"}}`
				}
				return 200, `{"assetPositions":[],"marginSummary":{"accountValue":"100","withdrawable":"100"}}`
			case "allMids":
				midsDexs = append(midsDexs, str(m, "dex"))
				if str(m, "dex") == "xyz" {
					return 200, `{"xyz:XYZ100":"26050"}`
				}
				return 200, `{}`
			}
			return 200, `{}`
		},
	}
	c := newRoutedClient(t, cfg, routes)
	positions, err := c.Positions(context.Background(), "xyz:XYZ100USDC")
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	if len(positions) != 1 {
		t.Fatalf("positions len=%d, want 1", len(positions))
	}
	if positions[0].MarkPrice != "26050" {
		t.Fatalf("HIP-3 mark price = %q, want 26050", positions[0].MarkPrice)
	}
	found := false
	for _, d := range midsDexs {
		if d == "xyz" {
			found = true
		}
	}
	if !found {
		t.Fatalf("allMids must be queried with dex=xyz, got %v", midsDexs)
	}
}
