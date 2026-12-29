package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"candle/deriv"
	"candle/market"
)

// OpenBar as an MCP server (Model Context Protocol), on the local API: the
// Streamable HTTP transport's least, POST /mcp of one JSON-RPC message (or
// a batch, as 2025-03-26 has them) answered in JSON, with no sessions and
// no stream of the server's own (GET answers 405, as the transport allows).
// An AI assistant on this machine reads the charts through the tools of
// mcpTools: in Claude Code,
//
//	claude mcp add --transport http openbar http://127.0.0.1:19836/mcp

// mcpVersions are the protocol versions OpenBar speaks, the newest first:
// it answers a client asking for one with it, and any other with the
// newest, as the protocol's negotiation has it.
var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// An mcpTool is a capability shared by MCP and HTTP: its name, what it does, the JSON
// Schema of its arguments, and what answers it, off the main thread (its
// work on the app's state goes through a.callMain). What it returns is
// sent as JSON; an error is the tool's, told the assistant as such.
//
// Another file adds a tool with an entry of its own, in an init:
//
//	func init() { mcpTools = append(mcpTools, mcpTool{Name: "cvd", ...}) }
type mcpTool struct {
	Name        string
	Description string
	Schema      map[string]any
	Call        func(ctx context.Context, a *application, args json.RawMessage) (any, error)
}

// mcpObject is the schema of an object with props, req of them required.
func mcpObject(props map[string]any, req ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}

var mcpSymbolArg = map[string]any{"type": "string", "description": "OpenBar's name of a Binance or Gate perpetual, as BTCUSDT.P or GATE:BTC_USDT.P; the active chart's market when left out"}

var mcpTools = []mcpTool{
	{
		Name:        "chart_state",
		Description: "The active chart: its market, bar size, chart type, last price, number of bars, indicators, compared markets, the watchlist and counts of alerts, drawings and notes.",
		Schema:      mcpObject(map[string]any{}),
		Call: func(ctx context.Context, a *application, _ json.RawMessage) (any, error) {
			return a.apiState(ctx)
		},
	},
	{
		Name:        "chart_bars",
		Description: "The active chart's newest already-loaded bars (candles), respecting replay: open time in Unix ms, open, high, low, close and volume, oldest first. Does not fetch history; use history_bars for older or other market data.",
		Schema:      mcpObject(map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 5000, "default": 200, "description": "how many of the newest bars"}}),
		Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
			var args struct{ Limit int }
			if err := mcpArgs(raw, &args); err != nil {
				return nil, err
			}
			return a.apiBars(ctx, min(max(cmp.Or(args.Limit, 200), 1), 5000))
		},
	},
	{
		Name:        "footprint",
		Description: "A bar's footprint on the active chart, which must show the footprint chart type: at each price, what was sold into the bid and bought at the ask, its imbalances, the point of control, and the bar's delta.",
		Schema:      mcpObject(map[string]any{"time": map[string]any{"type": "integer", "description": "the bar's open time in Unix ms; the newest bar when left out"}}),
		Call:        mcpFootprint,
	},
	{
		Name:        "gex_report",
		Description: "Dealers' gamma exposure (GEX) from Deribit's BTC or ETH options: the index price, the total GEX at it in dollars per 1% move, the zero-gamma price, and the key levels (call resistance, put support, magnet, the largest strikes).",
		Schema:      mcpObject(map[string]any{"coin": map[string]any{"type": "string", "enum": []string{"BTC", "ETH"}, "description": "the active chart's coin, else BTC, when left out"}}),
		Call:        mcpGEX,
	},
	{
		Name:        "derivatives",
		Description: "A Binance or Gate perpetual's derivatives now: open interest in the coin and in USDT, mark and index price, basis in basis points, funding (as set, over 8 hours, annualized, and when it settles next), and the price × open interest regime over 1, 5 and 15 minutes (new longs, short covering, new shorts, long unwind, flat).",
		Schema:      mcpObject(map[string]any{"symbol": mcpSymbolArg}),
		Call:        mcpDerivatives,
	},
	{
		Name:        "liquidations",
		Description: "A Binance or Gate perpetual's liquidations heard since OpenBar began following them, which it does while a chart of it has the 爆仓 (LIQ) pane or a large-liquidation alert watches it. Binance samples the stream; Gate is polled from its public liquidation history. With the longs' and shorts' totals over the last minutes and the pace (quiet, active, cascade) in 15s, 1m and 5m buckets.",
		Schema: mcpObject(map[string]any{"symbol": mcpSymbolArg,
			"minutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 1440, "default": 60, "description": "the totals' window"},
			"limit":   map[string]any{"type": "integer", "minimum": 0, "maximum": 500, "default": 50, "description": "how many of the newest to list"}}),
		Call: mcpLiquidations,
	},
	{
		Name:        "liquidation_levels",
		Description: "Estimated liquidation levels of a Binance or Gate perpetual, by the model public liquidation heatmaps use (open interest added over each bar entered at its typical price, split by taker buy share, over 10/25/50/100x leverage): the strongest band of shorts' above price and of longs' below, and the totals waiting. An estimate, not the exchange's data.",
		Schema: mcpObject(map[string]any{"symbol": mcpSymbolArg,
			"window": map[string]any{"type": "string", "enum": []string{"12h", "24h", "3d", "7d"}, "default": "24h"}}),
		Call: mcpLiquidationLevels,
	},
}

// mcpToolNames are the tools' names, for the settings to list.
func mcpToolNames() string {
	names := make([]string, len(mcpTools))
	for i, t := range mcpTools {
		names[i] = t.Name
	}
	return strings.Join(names, "  ")
}

// mcpArgs reads a tool's arguments into dst, none being none.
func mcpArgs(raw json.RawMessage, dst any) error {
	if args := bytes.TrimSpace(raw); len(args) == 0 || bytes.Equal(args, []byte("null")) {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// JSON-RPC 2.0's messages.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (a *application) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeAPIError(w, http.StatusMethodNotAllowed, "POST JSON-RPC messages to /mcp; it has no stream to GET")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		status := http.StatusBadRequest
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		writeAPIError(w, status, err.Error())
		return
	}
	ctx := withAPIAuth(r)
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(body, &batch); err != nil || len(batch) == 0 {
			writeAPIJSON(w, http.StatusBadRequest, rpcReply{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32600, "invalid batch"}})
			return
		}
		var replies []rpcReply
		for _, m := range batch {
			if rep := a.mcpMessage(ctx, m); rep != nil {
				replies = append(replies, *rep)
			}
		}
		if len(replies) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeAPIJSON(w, http.StatusOK, replies)
		return
	}
	rep := a.mcpMessage(ctx, body)
	if rep == nil { // a notification or a response: nothing to answer
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeAPIJSON(w, http.StatusOK, rep)
}

// mcpMessage answers one JSON-RPC message, nil for one wanting no answer.
func (a *application) mcpMessage(ctx context.Context, raw json.RawMessage) *rpcReply {
	var m rpcMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return &rpcReply{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error: " + err.Error()}}
	}
	if m.Method == "" || len(m.ID) == 0 || string(m.ID) == "null" {
		return nil // a response, or a notification (notifications/initialized, cancelled)
	}
	rep := &rpcReply{JSONRPC: "2.0", ID: m.ID}
	fail := func(code int, msg string) *rpcReply {
		rep.Error = &rpcError{code, msg}
		return rep
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := mcpArgs(m.Params, &p); err != nil {
			return fail(-32602, err.Error())
		}
		version := mcpVersions[0]
		if slices.Contains(mcpVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		rep.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "openbar", "title": "OpenBar", "version": appVersion()},
			"instructions": "OpenBar is a desktop charting app. Chart tools use the main window's current tab. chart_list lists its charts with 1-based IDs and indicator instances; chart_update switches its active chart's symbol or interval. It, chart_select and replay_start refuse to take the market from under an open live trading bar, or to act behind a dialog: tell the user why, do not work around it. " +
				"chart_state, chart_bars and footprint read the active chart; chart_snapshot returns its PNG image and chart_export its loaded bars as CSV. history_bars fetches market history independently of the chart and replay. " +
				"chart_select makes another chart the active one and chart_goto scrolls to a time. replay_start hides everything after a time on every chart, replay_step walks on from there, replay_state tells where it is and replay_stop leaves it. chart_state's lastPrice, history_bars and the derivatives are of now, in a replay too: during a replay, do not tell the user what came later unless asked. " +
				"Other tools read a Binance or Gate perpetual's derivatives (open interest, funding, basis, liquidations, estimated liquidation levels) and Deribit options' gamma exposure. " +
				"drawing_tools discovers all current UI drawing tools, anchors and styles; call it before drawing_create. drawing_list and the drawing operation tools read and edit persisted drawings. " +
				"alert_create creates price alerts; notes_list and notes_create read and add chart notes. pine_read and pine_write read, check and save the user's Pine scripts; read a script before changing it. " +
				"Both need the OpenBar API key as Authorization: Bearer <key>, over MCP and HTTP alike. Saving also requires the user's AI script permission. check_only compiles without saving. " +
				"GET /api/tools exposes this same catalog, and POST /api/tools/{name} calls any tool with its raw arguments and returns the same service result. GET/POST /api/pine are Pine aliases.",
		}
	case "ping":
		rep.Result = map[string]any{}
	case "tools/list":
		rep.Result = map[string]any{"tools": apiTools()}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := mcpArgs(m.Params, &p); err != nil {
			return fail(-32602, err.Error())
		}
		tool := agentTool(p.Name)
		if tool == nil {
			return fail(-32602, "unknown tool: "+p.Name)
		}
		out, err := tool.call(ctx, a, p.Arguments)
		callErr := err
		if err != nil {
			if history, ok := out.(apiHistoryResult); !ok || history.Error == nil {
				rep.Result = map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}
				break
			}
		}
		text, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fail(-32603, err.Error())
		}
		text = noNegativeZero(text)
		content := []map[string]any{{"type": "text", "text": string(text)}}
		if snapshot, ok := out.(apiChartSnapshot); ok {
			content = append(content, map[string]any{"type": "image", "mimeType": snapshot.MimeType, "data": base64.StdEncoding.EncodeToString(snapshot.Data)})
		}
		res := map[string]any{"content": content, "isError": callErr != nil}
		if bytes.HasPrefix(text, []byte("{")) {
			res["structuredContent"] = json.RawMessage(text)
		}
		rep.Result = res
	default:
		return fail(-32601, "method not found: "+m.Method)
	}
	return rep
}

// noNegativeZero writes the -0 of indented JSON as 0, which some clients
// refuse the whole answer for. A value ends its line there, and a string's
// line ends in its quote, so texts stay as they are.
func noNegativeZero(text []byte) []byte {
	text = bytes.ReplaceAll(text, []byte(" -0,\n"), []byte(" 0,\n"))
	return bytes.ReplaceAll(text, []byte(" -0\n"), []byte(" 0\n"))
}

// mcpPerp is the perpetual a tool reads, sym or the active chart's, and
// where its derivatives come from.
func (a *application) mcpPerp(ctx context.Context, sym string) (string, derivSource, error) {
	var src derivSource
	ok := false
	err := a.callMain(ctx, func() {
		sym = cmp.Or(sym, a.activeCell().symbol)
		src, ok = a.derivsOf(sym)
	})
	switch {
	case err != nil:
		return "", nil, err
	case !ok:
		return "", nil, fmt.Errorf("%s is not a supported perpetual (use BTCUSDT.P or GATE:BTC_USDT.P)", sym)
	}
	return sym, src, nil
}

func mcpFootprint(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var args struct{ Time int64 }
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	type level struct {
		Price         float64 `json:"price"`
		Sold          float64 `json:"soldIntoBid"`
		Bought        float64 `json:"boughtAtAsk"`
		BuyImbalance  bool    `json:"buyImbalance,omitempty"`
		SellImbalance bool    `json:"sellImbalance,omitempty"`
	}
	type answer struct {
		Symbol   string  `json:"symbol"`
		Interval string  `json:"interval"`
		Time     int64   `json:"time"`
		Complete bool    `json:"complete"`
		Step     float64 `json:"rowStep"`
		Bought   float64 `json:"bought"`
		Sold     float64 `json:"sold"`
		Delta    float64 `json:"delta"`
		POC      float64 `json:"poc"`
		Levels   []level `json:"levels"`
	}
	var out answer
	var fail error
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		bars, fp := cl.bars, cl.fp // a replay's too
		if fp == nil || len(bars) == 0 {
			fail = errors.New("the active chart shows no footprint: set its chart type to 足迹图 (footprint) first")
			return
		}
		newest := bars[len(bars)-1].T
		t := cmp.Or(args.Time, newest)
		a.on(cl, func() {
			if a.replay.active && (t > newest || a.replayForming(t)) {
				fail = fmt.Errorf("the bar opening at %d had not closed by the replay's time", t)
			}
		})
		if fail != nil {
			return
		}
		b := fp.bars[t]
		if b == nil {
			fail = fmt.Errorf("no trades in the footprint for the bar opening at %d yet", t)
			return
		}
		a.on(cl, func() {
			out = answer{Symbol: cl.symbol, Interval: cl.interval, Time: t, Complete: fp.complete(t, a.intervalMs()), Step: fp.step,
				Bought: b.Buy, Sold: b.Sell, Delta: b.Buy - b.Sell}
		})
		levels, poc := b.levels(1)
		for i, l := range slices.Backward(levels) { // highest first, as the chart reads
			out.Levels = append(out.Levels, level{Price: float64(l.key) * fp.step, Sold: l.Bid, Bought: l.Ask, BuyImbalance: l.buyHot, SellImbalance: l.sellHot})
			if i == poc {
				out.POC = float64(l.key) * fp.step
			}
		}
	})
	return out, cmp.Or(err, fail)
}

func mcpGEX(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var args struct{ Coin string }
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	var r gexReport
	var fetch func(context.Context, string) ([]market.Option, error)
	coin := args.Coin
	err := a.callMain(ctx, func() {
		coin = cmp.Or(coin, a.gexCoin(a.activeCell().symbol), "BTC")
		if a.gex.coin == coin && a.gex.report.spot > 0 {
			r = a.gex.report
		}
		fetch = a.gex.fetchFn
		if fetch == nil {
			hc := a.bin.HTTP
			fetch = func(ctx context.Context, c string) ([]market.Option, error) { return market.DeribitOptions(ctx, hc, c) }
		}
	})
	if err != nil {
		return nil, err
	}
	if coin != "BTC" && coin != "ETH" {
		return nil, fmt.Errorf("coin %q: BTC or ETH", coin)
	}
	if r.spot <= 0 {
		opts, err := fetch(ctx, coin)
		if err != nil {
			return nil, err
		}
		r = buildGEX(coin, opts, time.Now())
	}
	type level struct {
		Name  string  `json:"name"`
		Price float64 `json:"price"`
		GEX   float64 `json:"gexUsdPer1Pct"`
	}
	out := struct {
		Coin      string  `json:"coin"`
		Spot      float64 `json:"indexPrice"`
		AtPrice   float64 `json:"gexAtPriceUsdPer1Pct"`
		ZeroGamma float64 `json:"zeroGammaPrice,omitempty"`
		Levels    []level `json:"levels"`
		At        int64   `json:"at"`
	}{Coin: coin, Spot: r.spot, AtPrice: r.atPrice, ZeroGamma: r.flip, At: r.at.UnixMilli()}
	for _, l := range r.levels {
		out.Levels = append(out.Levels, level{Name: gexLevelName(l), Price: l.price, GEX: l.gex})
	}
	return out, nil
}

func mcpDerivatives(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var args struct{ Symbol string }
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	sym, src, err := a.mcpPerp(ctx, args.Symbol)
	if err != nil {
		return nil, err
	}
	var pts []deriv.Point
	a.callMain(ctx, func() { // the polls a chart of it has, if one does
		for _, c := range a.allCells() {
			if f := c.deriv; f != nil && f.sym == sym && len(f.live) > len(pts) {
				pts = slices.Clone(f.live)
			}
		}
	})
	oi, err := src.OpenInterest(ctx, sym)
	if err != nil {
		return nil, err
	}
	f, err := src.Funding(ctx, sym)
	if err != nil {
		return nil, err
	}
	hours, err := src.FundingHours(ctx, sym)
	if err != nil {
		return nil, err
	}
	if len(pts) == 0 {
		if pts, err = seedPoints(ctx, src, sym); err != nil {
			return nil, err
		}
	}
	if n := len(pts); n == 0 || pts[n-1].T < oi.T {
		pts = append(pts, deriv.Point{T: oi.T, OI: oi.OI, Price: f.Mark})
	}
	type regime struct {
		Regime      string  `json:"regime"`
		PriceChange float64 `json:"priceChangePct"`
		OIChange    float64 `json:"oiChangePct"`
		OIDelta     float64 `json:"oiDelta"`
	}
	regimes := map[string]*regime{}
	for _, w := range regimeWindows {
		regimes[w.name] = nil
		if c, ok := deriv.WindowChange(pts, w.ms); ok {
			regimes[w.name] = &regime{Regime: regimeKeys[c.Regime], PriceChange: c.Price * 100, OIChange: c.OI * 100, OIDelta: c.OIDelta}
		}
	}
	basis := deriv.BasisBps(f.Mark, f.Index)
	if math.IsNaN(basis) {
		basis = 0
	}
	return map[string]any{
		"symbol": sym, "time": oi.T,
		"openInterest": oi.OI, "openInterestUsdt": oi.OI * f.Mark,
		"markPrice": f.Mark, "indexPrice": f.Index, "basisBps": basis,
		"fundingRate": f.Rate, "fundingIntervalHours": hours,
		"fundingRate8h": deriv.Funding8h(f.Rate, hours), "fundingAnnualized": deriv.Annualized(f.Rate, hours),
		"nextFundingTime": f.Next,
		"regimes":         regimes,
		"regimeNote":      "price moves under 0.05% or open interest moves under 0.1% count as flat; null: not enough history yet",
	}, nil
}

// regimeKeys are the regimes' names for the tools, by deriv.Regime.
var regimeKeys = []string{"flat", "new-longs", "short-covering", "new-shorts", "long-unwind"}

func mcpLiquidations(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	args := struct {
		Symbol         string
		Minutes, Limit int
	}{Minutes: 60, Limit: 50}
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	args.Minutes, args.Limit = min(max(args.Minutes, 1), 1440), min(max(args.Limit, 0), 500)
	type liq struct {
		Time     int64   `json:"time"`
		Side     string  `json:"side"`
		Price    float64 `json:"price"`
		Qty      float64 `json:"qty"`
		Notional float64 `json:"notionalUsdt"`
	}
	var out map[string]any
	var fail error
	err := a.callMain(ctx, func() {
		sym := cmp.Or(args.Symbol, a.activeCell().symbol)
		if !supportsPerpDerivatives(sym) {
			fail = fmt.Errorf("%s is not a supported perpetual (use BTCUSDT.P or GATE:BTC_USDT.P)", sym)
			return
		}
		f := a.liqs[sym]
		if f == nil {
			fail = fmt.Errorf("OpenBar is not following %s's liquidations: add 订单流 › 爆仓 (LIQ) to a chart of it, or a 大额爆仓 alert on it", sym)
			return
		}
		now := time.Now().UnixMilli()
		since := now - int64(args.Minutes)*60_000
		var longs, shorts float64
		var recent []liq
		for _, l := range slices.Backward(f.list) {
			if l.T >= since {
				if l.Long {
					longs += l.Notional
				} else {
					shorts += l.Notional
				}
			}
			if len(recent) < args.Limit {
				recent = append(recent, liq{Time: l.T, Side: map[bool]string{true: "long", false: "short"}[l.Long], Price: l.Price, Qty: l.Qty, Notional: l.Notional})
			}
		}
		pace := map[string]string{}
		for _, w := range liqWindows {
			pace[w.name] = []string{"quiet", "active", "cascade"}[liqPace(f, w.ms, now)]
		}
		note := "Binance sends at most one liquidation a second for a market: a sample, not every one."
		if strings.HasPrefix(sym, "GATE:") {
			note = "Gate's public liquidation history, asked for every 5 seconds."
		}
		out = map[string]any{
			"symbol": sym, "followingSince": f.since, "count": len(f.list),
			"windowMinutes": args.Minutes, "longsUsdt": longs, "shortsUsdt": shorts,
			"pace": pace, "recent": recent,
			"note": note + " A cascade: the newest bucket at least 5 times the median of the non-empty ones before it and over $250K a minute.",
		}
	})
	return out, cmp.Or(err, fail)
}

func mcpLiquidationLevels(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	args := struct{ Symbol, Window string }{Window: "24h"}
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	wi := slices.IndexFunc(liqMapWindows, func(w liqMapWindow) bool { return w.name == args.Window })
	if wi < 0 {
		return nil, fmt.Errorf("window %q: 12h, 24h, 3d or 7d", args.Window)
	}
	sym, src, err := a.mcpPerp(ctx, args.Symbol)
	if err != nil {
		return nil, err
	}
	m, err := loadLiqMap(ctx, src, sym, liqMapWindows[wi])
	if err != nil {
		return nil, err
	}
	f, err := src.Funding(ctx, sym)
	if err != nil {
		return nil, err
	}
	c := deriv.SummarizeClusters(m, f.Mark, 2)
	band := func(cl *deriv.Cluster) any {
		if cl == nil {
			return nil
		}
		return map[string]any{"price": cl.Price, "notionalUsdt": cl.Notional, "distancePct": (cl.Price/f.Mark - 1) * 100}
	}
	return map[string]any{
		"symbol": sym, "window": args.Window, "markPrice": f.Mark,
		"shortsAbove": band(c.Above), "longsBelow": band(c.Below),
		"longsWaitingUsdt": c.LongTotal, "shortsWaitingUsdt": c.ShortTotal,
		"priceRange": []float64{m.Range.Min, m.Range.Max}, "bins": m.Bins, "bars": len(m.Times),
		"model": "estimated: open interest added over each bar entered at (high+low+close)/3, split by taker buy share, " +
			"over 10/25/50/100x leverage weighted .25/.30/.25/.20, maintenance margin 0.4%; a level clears once price trades through it and shrinks as open interest falls",
	}, nil
}
