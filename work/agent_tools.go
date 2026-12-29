package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
)

type apiTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func apiTools() []apiTool {
	tools := make([]apiTool, len(mcpTools))
	for i, tool := range mcpTools {
		tools[i] = apiTool{Name: tool.Name, Description: tool.Description, InputSchema: tool.Schema}
	}
	return tools
}

func agentTool(name string) *mcpTool {
	i := slices.IndexFunc(mcpTools, func(tool mcpTool) bool { return tool.Name == name })
	if i < 0 {
		return nil
	}
	return &mcpTools[i]
}

func (tool *mcpTool) call(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	args := bytes.TrimSpace(raw)
	if len(args) > 0 && !bytes.Equal(args, []byte("null")) && (!json.Valid(args) || args[0] != '{') {
		return nil, errors.New("arguments must be a JSON object")
	}
	return tool.Call(ctx, a, raw)
}

// writeAPIToolError answers a failed tool call: 401 without the key it needs.
func writeAPIToolError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, errNoAPIKey) {
		status = http.StatusUnauthorized
	}
	writeAPIError(w, status, err.Error())
}

func (a *application) handleAPITools(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/tools" {
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{"tools": apiTools()})
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/tools/")
	tool := agentTool(name)
	if tool == nil {
		writeAPIError(w, http.StatusNotFound, "unknown tool: "+name)
		return
	}
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var raw json.RawMessage
	if !decodeAPIJSON(w, r, &raw) {
		return
	}
	out, err := tool.call(withAPIAuth(r), a, raw)
	if err != nil {
		if history, ok := out.(apiHistoryResult); ok && history.Error != nil {
			writeAPIJSON(w, http.StatusBadRequest, history)
			return
		}
		writeAPIToolError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}

func (a *application) handleAPIPine(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	var call func(context.Context, *application, json.RawMessage) (any, error)
	switch r.Method {
	case http.MethodGet:
		raw, _ = json.Marshal(map[string]string{"name": r.URL.Query().Get("name")})
		call = mcpReadScript
	case http.MethodPost:
		if !decodeAPIJSON(w, r, &raw) {
			return
		}
		call = mcpWriteScript
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	out, err := call(withAPIAuth(r), a, raw)
	if err != nil {
		writeAPIToolError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}

func init() {
	symbol := map[string]any{"type": "string", "description": "OpenBar market name; the active chart's symbol when omitted"}
	mcpTools = append(mcpTools,
		mcpTool{
			Name:        "chart_update",
			Description: "Switch the active chart's market or bar interval, following the layout's synchronization settings. Another market is refused while a dialog or the live trading bar is open. Returns the actual symbol and interval shown, including market interval fallbacks.",
			Schema: mcpObject(map[string]any{
				"symbol": symbol, "interval": map[string]any{"type": "string", "description": "OpenBar bar interval, for example 1m, 1h or 1d"},
			}),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req apiChartRequest
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiUpdateChart(ctx, req)
			},
		},
		mcpTool{
			Name:        "chart_list",
			Description: "List the main window's current tab charts with 1-based IDs, symbol, interval, active flag and indicator instances. Includes retained cells hidden by the layout. Chart IDs are indices in this window and can change with layout or tab changes. An indicator's pane is 0 for an overlay, or its instance ID for its own pane. Other windows and hidden tabs are excluded.",
			Schema:      mcpObject(map[string]any{}),
			Call: func(ctx context.Context, a *application, _ json.RawMessage) (any, error) {
				return a.apiListCharts(ctx)
			},
		},
		mcpTool{
			Name:        "chart_snapshot",
			Description: "Render the active chart as a PNG without the pointer's crosshair. Returns mimeType and base64 data; MCP also includes image content. The chart must have rendered and contain bars.",
			Schema:      mcpObject(map[string]any{}),
			Call: func(ctx context.Context, a *application, _ json.RawMessage) (any, error) {
				return a.apiSnapshot(ctx)
			},
		},
		mcpTool{
			Name:        "chart_export",
			Description: "Export the active chart's loaded OHLCV bars, respecting replay, as CSV text with the chart's timezone. Returns symbol, interval, mimeType, filename and data.",
			Schema:      mcpObject(map[string]any{}),
			Call: func(ctx context.Context, a *application, _ json.RawMessage) (any, error) {
				return a.apiExportChart(ctx)
			},
		},
		mcpTool{
			Name:        "alert_create",
			Description: "Create and persist a price alert on a market. The active chart's market is used when symbol is omitted; once defaults to true and cond to cross.",
			Schema: mcpObject(map[string]any{
				"symbol": symbol,
				"price":  map[string]any{"type": "number", "exclusiveMinimum": 0},
				"cond":   map[string]any{"type": "string", "enum": []string{"cross", "up", "down"}, "default": "cross"},
				"note":   map[string]any{"type": "string"},
				"once":   map[string]any{"type": "boolean", "default": true},
			}, "price"),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req apiAlertRequest
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiCreateAlert(ctx, req)
			},
		},
		mcpTool{
			Name:        "notes_list",
			Description: "List chart notes, newest first. Omit symbol for the active market or use * for every market.",
			Schema:      mcpObject(map[string]any{"symbol": symbol}),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct{ Symbol string }
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiListNotes(ctx, req.Symbol)
			},
		},
		mcpTool{
			Name:        "notes_create",
			Description: "Add and persist a chart note, with the current price and bar interval. Omit symbol for the active market; author defaults to agent, which shows the AI badge in the UI.",
			Schema: mcpObject(map[string]any{
				"symbol": symbol, "text": map[string]any{"type": "string", "minLength": 1}, "author": map[string]any{"type": "string", "default": "agent"},
			}, "text"),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req apiNoteRequest
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiCreateNote(ctx, req)
			},
		},
	)
}

type apiChartRequest struct {
	Symbol   string `json:"symbol"`
	Interval string `json:"interval"`
}

type apiChartResult struct {
	OK       bool   `json:"ok"`
	Symbol   string `json:"symbol"`
	Interval string `json:"interval"`
}

func (a *application) apiUpdateChart(ctx context.Context, req apiChartRequest) (apiChartResult, error) {
	req.Symbol, req.Interval = strings.TrimSpace(req.Symbol), strings.TrimSpace(req.Interval)
	if req.Symbol == "" && req.Interval == "" {
		return apiChartResult{}, errors.New("symbol or interval is required")
	}
	if req.Interval != "" {
		iv, ok := intervalOf(req.Interval)
		if !ok {
			return apiChartResult{}, errors.New("invalid interval")
		}
		req.Interval = iv.key
	}
	var out apiChartResult
	err := a.onMainErr(ctx, func() error {
		cl := a.activeCell()
		sym, iv := cmp.Or(req.Symbol, cl.symbol), cmp.Or(req.Interval, cl.interval)
		if sym != cl.symbol {
			if err := a.agentHandsOff(sym); err != nil {
				return err
			}
		}
		a.on(cl, func() {
			if sym != cl.symbol || iv != cl.interval {
				a.openSynced(sym, iv)
			}
		})
		out = apiChartResult{OK: true, Symbol: cl.symbol, Interval: cl.interval}
		return nil
	})
	return out, err
}

type apiChartIndicator struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Pane int64  `json:"pane"`
}

type apiChart struct {
	ID         int                 `json:"id"`
	Symbol     string              `json:"symbol"`
	Interval   string              `json:"interval"`
	Active     bool                `json:"active"`
	Indicators []apiChartIndicator `json:"indicators"`
}

type apiChartList struct {
	Charts []apiChart `json:"charts"`
}

func (a *application) apiListCharts(ctx context.Context) (apiChartList, error) {
	out := apiChartList{Charts: []apiChart{}}
	err := a.callMain(ctx, func() {
		for i, cl := range a.cells {
			chart := apiChart{ID: i + 1, Symbol: cl.symbol, Interval: cl.interval, Active: i == a.active, Indicators: []apiChartIndicator{}}
			for _, ind := range cl.indicators {
				var pane int64
				if k, ok := kindOf(ind.Kind); ok && k.pane {
					pane = ind.ID
				}
				chart.Indicators = append(chart.Indicators, apiChartIndicator{ID: ind.ID, Kind: ind.Kind, Pane: pane})
			}
			out.Charts = append(out.Charts, chart)
		}
	})
	return out, err
}

type apiChartSnapshot struct {
	MimeType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

func (a *application) apiSnapshot(ctx context.Context) (apiChartSnapshot, error) {
	out := apiChartSnapshot{MimeType: "image/png"}
	var fail error
	err := a.callMain(ctx, func() { out.Data, fail = a.snapshot() })
	return out, cmp.Or(err, fail)
}

type apiChartExport struct {
	Symbol   string `json:"symbol"`
	Interval string `json:"interval"`
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Data     string `json:"data"`
}

func (a *application) apiExportChart(ctx context.Context) (apiChartExport, error) {
	var out apiChartExport
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		clean := strings.NewReplacer(":", "-", "/", "-").Replace(cl.symbol)
		out = apiChartExport{Symbol: cl.symbol, Interval: cl.interval, MimeType: "text/csv", Filename: clean + "-" + cl.interval + ".csv",
			Data: string(formatBarsCSV(cl.bars, a.set.Chart.loc()))}
	})
	return out, err
}

type apiAlertRequest struct {
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"`
	Cond   string  `json:"cond"`
	Note   string  `json:"note"`
	Once   *bool   `json:"once"`
}

type apiAlertResult struct {
	OK     bool    `json:"ok"`
	ID     int64   `json:"id"`
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"`
	Cond   string  `json:"cond"`
}

func (a *application) apiCreateAlert(ctx context.Context, req apiAlertRequest) (apiAlertResult, error) {
	if req.Price <= 0 || math.IsNaN(req.Price) || math.IsInf(req.Price, 0) {
		return apiAlertResult{}, errors.New("price must be a positive number")
	}
	cond := cmp.Or(strings.TrimSpace(req.Cond), "cross")
	if !slices.ContainsFunc(alertConds, func(o option) bool { return o.key == cond }) {
		return apiAlertResult{}, errors.New("invalid cond: must be cross, up, or down")
	}
	once := req.Once == nil || *req.Once
	var out apiAlertResult
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		sym := cmp.Or(strings.TrimSpace(req.Symbol), cl.symbol)
		a.on(cl, func() { a.addAlert(priceAlert{Symbol: sym, Price: req.Price, Cond: cond, Note: req.Note, Once: once}) })
		out = apiAlertResult{OK: true, ID: a.alertID, Symbol: sym, Price: req.Price, Cond: cond}
	})
	return out, err
}

type apiNoteRequest struct {
	Symbol string `json:"symbol"`
	Text   string `json:"text"`
	Author string `json:"author"`
}

type apiNoteList struct {
	Symbol string    `json:"symbol"`
	Notes  []apiNote `json:"notes"`
}

type apiNoteResult struct {
	OK   bool    `json:"ok"`
	Note apiNote `json:"note"`
}

func (a *application) apiListNotes(ctx context.Context, sym string) (apiNoteList, error) {
	var out apiNoteList
	sym = strings.TrimSpace(sym)
	err := a.callMain(ctx, func() {
		resolved := cmp.Or(sym, a.activeCell().symbol)
		entries := a.sortedNotes(sym == "*", resolved)
		out = apiNoteList{Symbol: resolved, Notes: make([]apiNote, 0, len(entries))}
		for _, e := range entries {
			out.Notes = append(out.Notes, apiNote{chartNote: e.note, Symbol: e.sym})
		}
	})
	return out, err
}

func (a *application) apiCreateNote(ctx context.Context, req apiNoteRequest) (apiNoteResult, error) {
	if strings.TrimSpace(req.Text) == "" {
		return apiNoteResult{}, errors.New("text is required")
	}
	var out apiNoteResult
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		sym := cmp.Or(strings.TrimSpace(req.Symbol), cl.symbol)
		a.on(cl, func() {
			note, ok := a.addNote(sym, req.Text, cmp.Or(strings.TrimSpace(req.Author), "agent"))
			out = apiNoteResult{OK: ok, Note: apiNote{chartNote: note, Symbol: sym}}
		})
	})
	return out, err
}

func writeAPIMutationError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusServiceUnavailable
	}
	writeAPIError(w, status, err.Error())
}
