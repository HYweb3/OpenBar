package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"slices"
	"strings"
)

type apiDrawingMetrics struct {
	Position      *apiDrawingPositionMetrics      `json:"position,omitempty"`
	AnchoredVWAP  *apiDrawingVWAPMetrics          `json:"anchoredVWAP,omitempty"`
	VolumeProfile *apiDrawingVolumeProfileMetrics `json:"volumeProfile,omitempty"`
	Measurement   *apiDrawingMeasurementMetrics   `json:"measurement,omitempty"`
	Line          *apiDrawingLineMetrics          `json:"line,omitempty"`
}

type apiDrawingPositionMetrics struct {
	Entry        float64  `json:"entry"`
	TakeProfit   float64  `json:"takeProfit"`
	StopLoss     float64  `json:"stopLoss"`
	Account      float64  `json:"account"`
	RiskMoney    float64  `json:"riskMoney"`
	Quantity     *float64 `json:"quantity,omitempty"`
	RiskReward   *float64 `json:"riskReward,omitempty"`
	RewardMoney  *float64 `json:"rewardMoney,omitempty"`
	CurrentPrice *float64 `json:"currentPrice,omitempty"`
	CurrentPnL   *float64 `json:"currentPnL,omitempty"`
}

type apiDrawingVWAPValue struct {
	Time  int64   `json:"time"`
	VWAP  float64 `json:"vwap"`
	Stdev float64 `json:"stdev"`
	Upper float64 `json:"upper"`
	Lower float64 `json:"lower"`
}

type apiDrawingVWAPMetrics struct {
	Latest apiDrawingVWAPValue   `json:"latest"`
	Series []apiDrawingVWAPValue `json:"series,omitempty"`
}

type apiDrawingVolumeBin struct {
	Low    float64 `json:"low"`
	High   float64 `json:"high"`
	Up     float64 `json:"up"`
	Down   float64 `json:"down"`
	Volume float64 `json:"volume"`
}

type apiDrawingVolumeProfileMetrics struct {
	POC    float64               `json:"poc"`
	VAH    float64               `json:"vah"`
	VAL    float64               `json:"val"`
	Volume float64               `json:"volume"`
	Bins   []apiDrawingVolumeBin `json:"bins,omitempty"`
}

type apiDrawingMeasurementMetrics struct {
	PriceDelta   float64 `json:"priceDelta"`
	PercentDelta float64 `json:"percentDelta"`
	Bars         int     `json:"bars"`
	DurationMs   int64   `json:"durationMs"`
	Volume       float64 `json:"volume"`
}

type apiDrawingLineMetrics struct {
	Time  int64   `json:"time"`
	Value float64 `json:"value"`
	// Anchor secants in raw price units, independent of the display axis.
	SlopePerBar  *float64 `json:"slopePerBar,omitempty"`
	SlopePerMs   *float64 `json:"slopePerMs,omitempty"`
	AngleDegrees *float64 `json:"angleDegrees,omitempty"`
}

// Called within a.on on the main thread; displayBars contains no future replay bars.
func (a *application) apiDrawingMetrics(d *drawing) *apiDrawingMetrics {
	if d == nil || len(d.Pts) == 0 {
		return nil
	}
	out := &apiDrawingMetrics{}
	switch {
	case isPosition(d.Kind) && len(d.Pts) >= 3:
		p := &apiDrawingPositionMetrics{Entry: d.Pts[0].P, TakeProfit: d.Pts[1].P, StopLoss: d.Pts[2].P, Account: account(d), RiskMoney: riskMoney(d)}
		bars, _ := a.displayBars()
		if len(bars) > 0 {
			p.CurrentPrice = drawingMetricNumber(bars[len(bars)-1].C)
		}
		if q, ok := positionSize(d); ok {
			p.Quantity = drawingMetricNumber(q)
			reward := q * math.Abs(p.TakeProfit-p.Entry)
			p.RewardMoney = drawingMetricNumber(reward)
			if p.CurrentPrice != nil {
				pnl := (*p.CurrentPrice - p.Entry) * q
				if d.Kind == "short" {
					pnl = -pnl
				}
				p.CurrentPnL = drawingMetricNumber(pnl)
			}
		}
		if r, ok := riskReward(d); ok {
			p.RiskReward = drawingMetricNumber(r)
		}
		if !finiteDrawingNumbers(p.Entry, p.TakeProfit, p.StopLoss, p.Account, p.RiskMoney) {
			return nil
		}
		out.Position = p
	case d.Kind == "avwap":
		bars, _ := a.displayBars()
		_, points := computeAnchoredVWAP(bars, d.Pts[0].T)
		if len(points) == 0 {
			return nil
		}
		v := &apiDrawingVWAPMetrics{Series: make([]apiDrawingVWAPValue, len(points))}
		for i, p := range points {
			v.Series[i] = apiDrawingVWAPValue{bars[p.Idx].T, p.VWAP, p.Stdev, p.VWAP + d.BandMult*p.Stdev, p.VWAP - d.BandMult*p.Stdev}
			if !finiteDrawingNumbers(v.Series[i].VWAP, v.Series[i].Stdev, v.Series[i].Upper, v.Series[i].Lower) {
				return nil
			}
		}
		v.Latest = v.Series[len(v.Series)-1]
		out.AnchoredVWAP = v
	case d.Kind == "vprange":
		p, _, ok := fixedRange(a.mapper(), d)
		if !ok {
			return nil
		}
		v := &apiDrawingVolumeProfileMetrics{POC: p.POC, VAH: p.VAH, VAL: p.VAL, Volume: p.TotalVol, Bins: make([]apiDrawingVolumeBin, len(p.Bins))}
		if !finiteDrawingNumbers(v.POC, v.VAH, v.VAL, v.Volume) {
			return nil
		}
		for i, b := range p.Bins {
			v.Bins[i] = apiDrawingVolumeBin{b.Lo, b.Hi, b.Up, b.Down, b.Total}
			if !finiteDrawingNumbers(b.Lo, b.Hi, b.Up, b.Down, b.Total) {
				return nil
			}
		}
		out.VolumeProfile = v
	case (isRange(d.Kind) || d.Kind == "trend" || d.Kind == "ray") && len(d.Pts) >= 2:
		m := a.mapper()
		if paneMapper, ok := a.mapperOf(d); ok {
			m = paneMapper
		}
		out.Measurement = drawingMeasurement(m, d.Pts[0], d.Pts[1])
		if d.Pts[0].P < 0 {
			out.Measurement.PercentDelta = -out.Measurement.PercentDelta
		}
		if !finiteDrawingNumbers(out.Measurement.PriceDelta, out.Measurement.PercentDelta, out.Measurement.Volume) {
			out.Measurement = nil
		}
		if !isRange(d.Kind) {
			out.Line = drawingLineMetrics(m, d.Pts[0], d.Pts[1])
		}
	case d.Kind == "hline" || d.Kind == "hray" || d.Kind == "cross":
		bars, _ := a.displayBars()
		t := d.Pts[0].T
		if len(bars) > 0 {
			t = bars[len(bars)-1].T
		}
		zero := 0.0
		if !finiteDrawingNumbers(d.Pts[0].P) {
			return nil
		}
		out.Line = &apiDrawingLineMetrics{Time: t, Value: d.Pts[0].P, SlopePerBar: &zero, SlopePerMs: &zero}
	default:
		return nil
	}
	if out.Position == nil && out.AnchoredVWAP == nil && out.VolumeProfile == nil && out.Measurement == nil && out.Line == nil {
		return nil
	}
	return out
}

func drawingMetricNumber(n float64) *float64 {
	if !finiteDrawingNumbers(n) {
		return nil
	}
	return &n
}

func finiteDrawingNumbers(numbers ...float64) bool {
	for _, n := range numbers {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
	}
	return true
}

func drawingMeasurement(m mapper, from, to point) *apiDrawingMeasurementMetrics {
	out := &apiDrawingMeasurementMetrics{PriceDelta: to.P - from.P, DurationMs: to.T - from.T}
	if from.P != 0 {
		out.PercentDelta = out.PriceDelta / from.P * 100
	}
	if len(m.bars) == 0 {
		if m.iv > 0 {
			out.Bars = int(math.Round(float64(out.DurationMs) / float64(m.iv)))
		}
		return out
	}
	i0, i1 := m.idx(from.T), m.idx(to.T)
	out.Bars = int(math.Round(i1 - i0))
	lo := max(int(math.Round(min(i0, i1))), 0)
	hi := min(int(math.Round(max(i0, i1))), len(m.bars)-1)
	for i := lo; i <= hi; i++ {
		out.Volume += m.bars[i].V
	}
	return out
}

func drawingLineMetrics(m mapper, from, to point) *apiDrawingLineMetrics {
	out := &apiDrawingLineMetrics{Time: to.T, Value: to.P}
	if from.T != to.T {
		slope := (to.P - from.P) / float64(to.T-from.T)
		out.SlopePerMs = drawingMetricNumber(slope)
	}
	if len(m.bars) == 0 {
		return out
	}
	x0, y0 := m.xy(from)
	x1, y1 := m.xy(to)
	if x0 != x1 || y0 != y1 {
		out.AngleDegrees = drawingMetricNumber(-math.Atan2(float64(y1-y0), float64(x1-x0)) * 180 / math.Pi)
	}
	end := m.bars[len(m.bars)-1].T
	span := m.idx(to.T) - m.idx(from.T)
	if span != 0 {
		slope := (to.P - from.P) / span
		out.SlopePerBar = drawingMetricNumber(slope)
		out.Time, out.Value = end, m.lineAt(from, to, end)
	}
	if !finiteDrawingNumbers(out.Value) {
		return nil
	}
	return out
}

func drawingStyleApplicable(kind, field string) bool {
	_, arrow := arrowKind(kind)
	switch field {
	case "color", "locked", "hidden", "behind", "hideOn":
		return true
	case "width":
		return kind != "text" && kind != "callout" && !arrow && !isPosition(kind)
	case "style":
		return hasLineStyle(kind)
	case "text", "italic":
		return hasText(kind)
	case "textColor":
		return hasText(kind) && kind != "text"
	case "bold":
		return hasText(kind) && !arrow
	case "textH", "textV":
		return hasText(kind) && kind != "text" && kind != "callout" && !arrow
	case "size":
		return hasText(kind) || hasLevels(kind) || isRange(kind)
	case "account", "risk", "riskAmt", "points":
		return isPosition(kind)
	case "extL", "extR":
		return hasExtend(kind)
	case "back":
		return hasBack(kind)
	case "fill":
		return hasBack(kind) && kind != "fib" && kind != "fib_ext" && kind != "fib_channel" && !isFibTime(kind) && kind != "avwap" && !isRange(kind)
	case "opacity":
		return kind == "fib" || kind == "fib_ext" || kind == "fib_channel" || isFibTime(kind) || kind == "avwap"
	case "mid":
		return hasMid(kind)
	case "labels":
		return hasLabels(kind)
	case "stats":
		return kind == "trend" || kind == "ray" || isRange(kind) || hasLevels(kind) && !isFibTime(kind) || isPosition(kind)
	case "startHead", "endHead":
		return kind == "path"
	case "color2":
		price, _ := rangeAxes(kind)
		return price || isPosition(kind) || kind == "text" || kind == "avwap"
	case "border":
		return kind == "text"
	case "levels", "oneColor", "reverse", "levelText", "labelSide":
		return hasLevels(kind)
	case "priceLevels", "timeLevels", "diagonals":
		return kind == "gann_box"
	case "trend":
		return kind == "fib" || kind == "fib_ext" || isFibTime(kind)
	case "bandMult":
		return kind == "avwap"
	}
	return false
}

func drawingDefaultEligible(field string) bool {
	return field != "text" && field != "locked" && field != "hidden" && field != "behind"
}

// drawingToolStyleFields are the style's fields a tool uses.
func drawingToolStyleFields(kind string) []string {
	out := []string{}
	for _, f := range drawingStyleFields() {
		if key := lowerDrawingKey(f.Name); drawingStyleApplicable(kind, key) {
			out = append(out, key)
		}
	}
	return out
}

func drawingDefaultsStyleSchema(kind string) map[string]any {
	schema := bareDrawingStyleSchema()
	props := schema["properties"].(map[string]any)
	for key := range props {
		if !drawingDefaultEligible(key) || !drawingStyleApplicable(kind, key) {
			delete(props, key)
		}
	}
	return schema
}

func (a *application) drawingDefaultStyle(kind string) map[string]any {
	out := canonicalDrawing(styleOf(a.newDrawing(kind, 0, 0))).Style
	for key := range out {
		if !drawingDefaultEligible(key) || !drawingStyleApplicable(kind, key) {
			delete(out, key)
		}
	}
	return out
}

// This enriches the supplied schema without calling drawingStyleSchema.
func describeDrawingStyleSchema(schema map[string]any) {
	descriptions := map[string]string{
		"color":       "Primary line, shape or text color; profit color for positions, rising color for ranges. Empty restores the tool/theme default.",
		"width":       "Stroke width in device-independent pixels; 0 uses the minimum width of 1.",
		"text":        "Drawing text or arrow label. This content is not saved in tool defaults.",
		"size":        "Text, level label, range readout or arrow size in device-independent pixels. 0 uses the tool default (text 14, levels 11, range 12, arrow 18).",
		"locked":      "Prevents moving this drawing; global drawing lock also applies. Not saved in tool defaults.",
		"hidden":      "Hides this drawing; interval visibility and global drawing visibility also apply. Not saved in tool defaults.",
		"behind":      "Draws this object below the candles. Not saved in tool defaults.",
		"account":     "Position account amount in the quote currency; 0 uses 1000.",
		"risk":        "Position risk as account percent, or quote-currency amount when riskAmt=true. 0 uses 1% of the account; percentage risk must not exceed 100.",
		"riskAmt":     "false interprets risk as account percent; true interprets it as quote-currency money.",
		"points":      "Position label tails show price points instead of money profit/loss.",
		"style":       "Line style: 0=solid, 1=dashed, 2=dotted.",
		"extL":        "Extends the shape or line to the left.",
		"extR":        "Extends to the right; a ray always extends right even when false.",
		"back":        "Background switch: 0=tool default, 1=on, 2=off. Text and fib_time default off; other supported tools default on.",
		"fill":        "Background color including alpha; empty uses the primary color with the tool's default opacity.",
		"opacity":     "Fibonacci or VWAP band opacity in [0,1]; 0 uses 0.1.",
		"mid":         "Middle line: 0=tool default (channel on, rectangle off), 1=on, 2=off.",
		"labels":      "Axis labels: 0=tool default (hline/hray/vline/cross/avwap on), 1=on, 2=off.",
		"stats":       "Readouts: 0=tool default (trend/ray off, other supported tools on), 1=on, 2=off.",
		"startHead":   "Path start arrowhead: 0=default off, 1=on, 2=off.",
		"endHead":     "Path end arrowhead: 0=default on, 1=on, 2=off.",
		"color2":      "Secondary color: range falling, position loss, text border, or VWAP standard-deviation bands. Empty uses the tool default.",
		"border":      "Shows the text object's border, using color2.",
		"textColor":   "Annotation color; empty uses the line color or the callout's theme text color.",
		"bold":        "Bold annotation text.",
		"italic":      "Italic annotation text.",
		"textH":       "Text along a line or horizontally in a box: 0=tool default, 1=left, 2=center, 3=right. Vertical line: 1=bottom, 2=center, 3=top. Default is right on hline/hray and center otherwise.",
		"textV":       "Text across a line or vertically in a box: 0=tool default, 1=above/top, 2=middle/on line, 3=below/bottom. Vertical line: 1=left, 2=on line, 3=right. Default is middle on rectangles and above otherwise.",
		"levels":      "Fibonacci or Gann levels, each with v (ratio), c (color), and off (hidden). Empty uses the tool's legacy or Gann levels.",
		"oneColor":    "Uses the primary color for every level instead of each level's c.",
		"reverse":     "Swaps the 0 and 1 level directions.",
		"levelText":   "Level label format: 0=ratio value, 1=percent (v*100), 2=none. stats controls the accompanying price separately.",
		"labelSide":   "Level label side: 0=left, 1=right.",
		"priceLevels": "Gann horizontal price levels: 0=default on, 1=on, 2=off.",
		"timeLevels":  "Gann vertical time levels: 0=default on, 1=on, 2=off.",
		"diagonals":   "Gann diagonals: 0=default on, 1=on, 2=off.",
		"trend":       "Fibonacci anchor trend line: 0=default on, 1=on, 2=off.",
		"bandMult":    "Anchored VWAP standard-deviation multiplier: 0=disabled, otherwise bands are VWAP +/- bandMult*stdev.",
		"hideOn":      "Exact chart interval keys on which the drawing is hidden, such as 1m, 1h, 1d, 1w, 1M; custom interval keys are supported. Empty shows on every interval unless otherwise hidden.",
	}
	props, _ := schema["properties"].(map[string]any)
	for key, value := range props {
		field, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if desc, ok := descriptions[key]; ok {
			field["description"] = desc
		}
		switch key {
		case "textH", "textV":
			field["enum"] = []int{0, 1, 2, 3}
		case "levelText":
			field["enum"] = []int{0, 1, 2}
		case "labelSide":
			field["enum"] = []int{0, 1}
		case "hideOn":
			field["items"].(map[string]any)["description"] = "An exact chart interval key, including custom intervals."
		case "levels":
			level := field["items"].(map[string]any)["properties"].(map[string]any)
			level["v"].(map[string]any)["description"] = "Level ratio, e.g. 0.618 means 61.8%; -100 through 100."
			level["c"].(map[string]any)["description"] = "CSS hex level color; empty uses the drawing color."
			level["off"].(map[string]any)["description"] = "true hides this level; false shows it."
		}
	}
}

type apiDrawingDefaultsRequest struct {
	Action string          `json:"action"`
	Kind   string          `json:"kind"`
	Style  json.RawMessage `json:"style"`
}

type apiDrawingDefaultsResult struct {
	OK       bool                      `json:"ok"`
	Action   string                    `json:"action"`
	Kind     string                    `json:"kind,omitempty"`
	Defaults map[string]map[string]any `json:"defaults"`
}

func (a *application) apiDrawingDefaults(ctx context.Context, req apiDrawingDefaultsRequest) (apiDrawingDefaultsResult, error) {
	req.Action, req.Kind = cmp.Or(strings.TrimSpace(req.Action), "get"), strings.TrimSpace(req.Kind)
	out := apiDrawingDefaultsResult{Action: req.Action, Kind: req.Kind, Defaults: map[string]map[string]any{}}
	var fail error
	err := a.callMain(ctx, func() {
		switch req.Action {
		case "get", "set", "reset":
		default:
			fail = fmt.Errorf("action must be get, set or reset")
			return
		}
		if req.Kind == "" && req.Action != "get" {
			fail = fmt.Errorf("kind is required for %s", req.Action)
			return
		}
		if req.Kind != "" {
			if _, ok := toolOf(req.Kind); !ok {
				fail = fmt.Errorf("unknown drawing kind: %s", req.Kind)
				return
			}
		}
		if req.Action != "set" && len(req.Style) != 0 {
			fail = fmt.Errorf("style is only accepted for set")
			return
		}
		if req.Action != "get" && a.drawEditing {
			fail = fmt.Errorf("drawing defaults cannot change while drawing settings are being edited; close drawing settings first")
			return
		}
		if req.Action == "set" {
			if len(req.Style) == 0 {
				fail = fmt.Errorf("style is required for set")
				return
			}
			if fail = validateDrawingStyle(req.Style, drawingDefaultsStyleSchema(req.Kind), "style"); fail != nil {
				return
			}
			d := styleOf(a.newDrawing(req.Kind, 0, 0))
			if fail = json.Unmarshal(req.Style, &d); fail != nil {
				return
			}
			if !d.RiskAmt && d.Risk > 100 {
				fail = fmt.Errorf("risk percent must be at most 100")
				return
			}
			a.rememberDrawingStyle(&d)
			a.save()
			a.publishUI()
		} else if req.Action == "reset" {
			delete(a.set.DrawDefaults, req.Kind)
			a.save()
			a.publishUI()
		}
		for _, tool := range drawTools {
			if req.Kind == "" || req.Kind == tool.kind {
				out.Defaults[tool.kind] = a.drawingDefaultStyle(tool.kind)
			}
		}
		out.OK = true
	})
	return out, cmp.Or(err, fail)
}

type apiDrawingMeasureRequest struct {
	apiDrawingTarget
	Points []apiDrawingPoint `json:"points"`
}

type apiDrawingMeasureResult struct {
	Symbol      string                        `json:"symbol"`
	ChartID     int                           `json:"chartId"`
	Points      []apiDrawingPoint             `json:"points"`
	Measurement *apiDrawingMeasurementMetrics `json:"measurement"`
}

func (a *application) apiMeasureDrawing(ctx context.Context, req apiDrawingMeasureRequest) (apiDrawingMeasureResult, error) {
	var out apiDrawingMeasureResult
	if len(req.Points) != 2 {
		return out, fmt.Errorf("measurement requires exactly two time/price points")
	}
	pts := [2]point{}
	for i, p := range req.Points {
		if p.Time == nil || p.Price == nil || *p.Time < 0 || math.IsNaN(*p.Price) || math.IsInf(*p.Price, 0) {
			return out, fmt.Errorf("point %d requires a nonnegative Unix millisecond time and finite price", i+1)
		}
		pts[i] = point{T: *p.Time, P: *p.Price}
	}
	var fail error
	err := a.callMain(ctx, func() {
		c, targetErr := a.resolveDrawingTarget(req.apiDrawingTarget)
		if targetErr != nil {
			fail = targetErr
			return
		}
		a.on(c, func() {
			out = apiDrawingMeasureResult{Symbol: a.symbol, ChartID: slices.Index(a.cells, c) + 1, Points: req.Points, Measurement: drawingMeasurement(a.mapper(), pts[0], pts[1])}
			if !finiteDrawingNumbers(out.Measurement.PriceDelta, out.Measurement.PercentDelta, out.Measurement.Volume) {
				fail = fmt.Errorf("measurement exceeds finite numeric range")
			}
		})
	})
	return out, cmp.Or(err, fail)
}

func init() {
	defaultSchema := bareDrawingStyleSchema()
	defaultSchema["description"] = "Style fields as drawing_create describes them; those the kind does not use are refused"
	for key := range defaultSchema["properties"].(map[string]any) {
		if !drawingDefaultEligible(key) {
			delete(defaultSchema["properties"].(map[string]any), key)
		}
	}
	mcpTools = append(mcpTools,
		mcpTool{Name: "drawing_defaults", Description: "Get, set or reset per-tool drawing style defaults. Omit action for get; omit kind on get for every tool. The fields returned are those the tool can set. Set merges only supported style fields; reset restores builtin defaults. These changes do not edit existing drawings.",
			Schema: mcpObject(map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"get", "set", "reset"}, "default": "get"},
				"kind":   map[string]any{"type": "string", "description": "Drawing kind; required for set/reset. Discover kinds with drawing_tools."},
				"style":  defaultSchema,
			}), Call: mcpDrawingDefaults},
		mcpTool{Name: "drawing_measure", Description: "Measure two time/price anchors on an already-loaded chart without persisting a drawing or changing the UI ruler. Returns signed price/percent change, signed bar count and duration in milliseconds, and inclusive volume. Uses display bars and respects replay. Percent divides by the starting price, matching the UI ruler; zero starting price gives zero percent.",
			Schema: mcpObject(map[string]any{
				"symbol":  drawingTargetSchema()["symbol"],
				"chartId": drawingTargetSchema()["chartId"],
				"points": map[string]any{"type": "array", "minItems": 2, "maxItems": 2, "items": mcpObject(map[string]any{
					"time":  map[string]any{"type": "integer", "minimum": 0, "description": "Unix milliseconds"},
					"price": map[string]any{"type": "number", "description": "Finite price; zero and negative prices are supported"},
				}, "time", "price")},
			}, "points"), Call: mcpMeasureDrawing},
	)
}

func decodeDrawingDetails(raw json.RawMessage, dst any, keys ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("expected an argument object")
	}
	for key, value := range fields {
		known := false
		for _, allowed := range keys {
			known = known || key == allowed
		}
		if !known {
			return fmt.Errorf("unknown argument: %s", key)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("%s must not be null", key)
		}
	}
	return json.Unmarshal(raw, dst)
}

func mcpDrawingDefaults(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = json.RawMessage(`{}`)
	}
	var req apiDrawingDefaultsRequest
	if err := decodeDrawingDetails(raw, &req, "action", "kind", "style"); err != nil {
		return nil, err
	}
	return a.apiDrawingDefaults(ctx, req)
}

func mcpMeasureDrawing(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var req apiDrawingMeasureRequest
	if err := decodeDrawingDetails(raw, &req, "points", "symbol", "chartId"); err != nil {
		return nil, err
	}
	return a.apiMeasureDrawing(ctx, req)
}

func (a *application) handleAPIDrawingDefaults(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		for key, values := range r.URL.Query() {
			if key != "kind" || len(values) != 1 {
				writeAPIError(w, http.StatusBadRequest, "unknown query argument: "+key)
				return
			}
		}
		out, err := a.apiDrawingDefaults(r.Context(), apiDrawingDefaultsRequest{Kind: r.URL.Query().Get("kind")})
		writeDrawingDetailsResult(w, r, out, err)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	raw, ok := readDrawingDetailsBody(w, r)
	if !ok {
		return
	}
	out, err := mcpDrawingDefaults(r.Context(), a, raw)
	writeDrawingDetailsResult(w, r, out, err)
}

func (a *application) handleAPIDrawingMeasure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	raw, ok := readDrawingDetailsBody(w, r)
	if !ok {
		return
	}
	out, err := mcpMeasureDrawing(r.Context(), a, raw)
	writeDrawingDetailsResult(w, r, out, err)
}

func readDrawingDetailsBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return nil, false
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return raw, true
}

func writeDrawingDetailsResult(w http.ResponseWriter, r *http.Request, out any, err error) {
	if err != nil {
		status := http.StatusBadRequest
		if r.Context().Err() != nil {
			status = http.StatusServiceUnavailable
		}
		writeAPIError(w, status, err.Error())
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}
