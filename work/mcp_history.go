package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
)

func init() {
	mcpTools = append(mcpTools, mcpTool{
		Name:        "history_bars",
		Description: "Market OHLCV history from the chart's configured data source and cache, independent of loaded chart bars and replay. Returns at most limit bars, oldest first. Times are inclusive Unix milliseconds. Omit symbol and interval to use the active chart at request start. Continue with the returned nextEnd and the same symbol and interval. A short or empty response does not prove all market history has ended; inspect reason and error. Upstream errors retain any partial bars and retry delay.",
		Schema: mcpObject(map[string]any{
			"symbol":   map[string]any{"type": "string", "description": "OpenBar market name, such as BTCUSDT, BTCUSDT.P or BITGET:BTCUSDT"},
			"interval": map[string]any{"type": "string", "description": "OpenBar bar interval, such as 1m, 1h or 1d"},
			"start":    map[string]any{"type": "integer", "minimum": 0, "description": "inclusive earliest bar open time in Unix ms"},
			"end":      map[string]any{"type": "integer", "minimum": 0, "description": "inclusive latest bar open time in Unix ms; omitted or zero means now"},
			"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 5000, "default": 200, "description": "maximum bars in this response; continue paging for more history"},
		}),
		Call: mcpHistory,
	})
}

func mcpHistory(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	args := apiHistoryRequest{Limit: 200}
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return nil, fmt.Errorf("arguments: expected one JSON object")
		}
	}
	result, err := a.apiHistory(ctx, args)
	if err != nil && result.Error == nil {
		return nil, err
	}
	return result, err
}
