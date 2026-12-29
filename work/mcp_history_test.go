package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func historyMCPClient(t *testing.T, a *application) *mcpClient {
	t.Helper()
	var startErr error
	if err := a.callMain(context.Background(), func() { startErr = a.startLocalAPIOn("127.0.0.1:0") }); err != nil {
		t.Fatal(err)
	}
	if startErr != nil {
		t.Fatal(startErr)
	}
	return &mcpClient{t: t, url: "http://" + a.apiAddr + "/mcp", version: "2025-06-18"}
}

func TestMCPHistoryBars(t *testing.T) {
	bars := historyBars(1300)
	rt := historyData(bars, 0)
	a, _ := historyTestApp(t, rt)
	c := historyMCPClient(t, a)
	found := false
	for _, tool := range c.call("tools/list", nil)["tools"].([]any) {
		entry := tool.(map[string]any)
		if entry["name"] == "history_bars" {
			found = true
			if entry["inputSchema"].(map[string]any)["additionalProperties"] != false {
				t.Fatal("history schema permits unknown arguments")
			}
		}
	}
	if !found {
		t.Fatal("history_bars is not discoverable")
	}
	got, bad, text := c.tool("history_bars", map[string]any{"symbol": "ETHUSDT", "interval": "1m", "limit": 1200})
	if bad || got["symbol"] != "ETHUSDT" || got["interval"] != "1m" || got["count"] != 1200.0 || got["nextEnd"] != float64(bars[100].T-1) {
		t.Fatalf("history: %s", text)
	}
	page := got["bars"].([]any)
	if page[0].(map[string]any)["t"] != float64(bars[100].T) || page[len(page)-1].(map[string]any)["t"] != float64(bars[1299].T) {
		t.Fatal("history did not return the requested chronological page")
	}
	if defaults, bad, text := c.tool("history_bars", nil); bad || defaults["count"] != 200.0 || defaults["symbol"] != "BTCUSDT" || defaults["interval"] != "1h" {
		t.Fatalf("default history: %s", text)
	}
	if snapshot, bad, text := c.tool("chart_bars", map[string]any{"limit": 5000}); bad || snapshot["count"] != 600.0 || snapshot["symbol"] != "BTCUSDT" {
		t.Fatalf("chart snapshot changed: %s", text)
	}
	before := len(rt.requests())
	for _, args := range []map[string]any{
		{"limit": 0}, {"limit": 5001}, {"start": -1}, {"start": 5, "end": 4},
		{"offset": 1}, {"interval": "invalid"}, {"limit": "100"},
	} {
		if _, bad, text := c.tool("history_bars", args); !bad {
			t.Fatalf("accepted invalid arguments %v: %s", args, text)
		}
	}
	if len(rt.requests()) != before {
		t.Fatal("invalid arguments reached upstream")
	}
}

func TestMCPHistoryPreservesPartialError(t *testing.T) {
	bars := historyBars(1300)
	base := historyData(bars, 0)
	rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("endTime") != "" {
			return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader("history throttled")), Request: r}, nil
		}
		return base.RoundTrip(r)
	}}
	a, _ := historyTestApp(t, rt)
	c := historyMCPClient(t, a)
	got, bad, text := c.tool("history_bars", map[string]any{"limit": 1200, "interval": "1m"})
	if !bad || got == nil || got["count"] != 1000.0 || got["nextEnd"] != float64(bars[300].T-1) {
		t.Fatalf("partial result: %s", text)
	}
	detail := got["error"].(map[string]any)
	if detail["upstreamStatus"] != 429.0 || detail["retryAfterMs"] != 60000.0 || !strings.Contains(detail["message"].(string), "history throttled") {
		t.Fatalf("upstream error lost: %s", text)
	}
	var decoded apiHistoryResult
	if err := json.Unmarshal([]byte(text), &decoded); err != nil || decoded.Count != 1000 || decoded.Error == nil {
		t.Fatalf("text fallback lost structured data: %s", text)
	}
}
