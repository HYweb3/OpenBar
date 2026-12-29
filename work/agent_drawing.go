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
	"reflect"
	"strings"
	"time"

	"candle/lang"
)

const maxDrawingPoints = 10000

type apiDrawingPoint struct {
	Time  *int64   `json:"time,omitempty"`
	Price *float64 `json:"price,omitempty"`
}

func (p *apiDrawingPoint) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("expected a point object")
	}
	for key, value := range fields {
		if key != "time" && key != "price" {
			return fmt.Errorf("unknown point coordinate: %s", key)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("point %s must not be null", key)
		}
	}
	type coordinates apiDrawingPoint
	return json.Unmarshal(raw, (*coordinates)(p))
}

type apiDrawingRequest struct {
	apiDrawingTarget
	Pane   string          `json:"pane,omitempty"`
	PaneID int64           `json:"paneId,omitempty"`
	Kind   string          `json:"kind"`
	Points json.RawMessage `json:"points"`
	Style  json.RawMessage `json:"style"`
	Text   *string         `json:"text"`
	Color  *string         `json:"color"`
	Price  float64         `json:"price"`
	Price2 float64         `json:"price2"`
	Time   int64           `json:"time"`
	Time2  int64           `json:"time2"`
}

type apiDrawing struct {
	ID               int64              `json:"id"`
	Kind             string             `json:"kind"`
	Pane             string             `json:"pane,omitempty"` // the kind of the indicator whose pane it is in, its prices that one's values
	PaneID           int64              `json:"paneId,omitempty"`
	EffectiveVisible bool               `json:"effectiveVisible"`
	EffectiveLocked  bool               `json:"effectiveLocked"`
	Selected         bool               `json:"selected"`
	Metrics          *apiDrawingMetrics `json:"metrics,omitempty"`
	Points           []apiDrawingPoint  `json:"points"`
	Style            map[string]any     `json:"style"`
}

type apiDrawingResult struct {
	OK      bool       `json:"ok"`
	ID      int64      `json:"id"`
	Kind    string     `json:"kind"`
	Symbol  string     `json:"symbol"`
	Drawing apiDrawing `json:"drawing"`
}

type apiDrawingList struct {
	Symbol   string          `json:"symbol"`
	ChartID  int             `json:"chartId"`
	Total    int             `json:"total"`
	State    apiDrawingState `json:"state"`
	Drawings []apiDrawing    `json:"drawings"`
}

type apiDrawingAnchor struct {
	Label string `json:"label"`
	Time  bool   `json:"time"`
	Price bool   `json:"price"`
}

type apiDrawingTool struct {
	Kind        string             `json:"kind"`
	Label       string             `json:"label"`
	Points      int                `json:"points"`
	MinPoints   int                `json:"minPoints"`
	Anchors     []apiDrawingAnchor `json:"anchors"`
	StyleFields []string           `json:"styleFields"`
}

type apiDrawingTools struct {
	Tools       []apiDrawingTool `json:"tools"`
	StyleSchema map[string]any   `json:"styleSchema"`
}

func drawingAnchors(kind string, n int) []apiDrawingAnchor {
	names, price, when := pointNames(&drawing{Kind: kind, Pts: make([]point, n)})
	out := make([]apiDrawingAnchor, n)
	for i := range out {
		out[i] = apiDrawingAnchor{Label: names[i], Time: when[i], Price: price[i]}
	}
	return out
}

func (a *application) apiDrawingTools(ctx context.Context) (apiDrawingTools, error) {
	out := apiDrawingTools{Tools: []apiDrawingTool{}, StyleSchema: drawingStyleSchema()}
	err := a.callMain(ctx, func() {
		a.on(a.activeCell(), func() {
			for _, t := range drawTools {
				n := t.points
				if n <= 0 {
					n = 2
				}
				out.Tools = append(out.Tools, apiDrawingTool{Kind: t.kind, Label: lang.T(t.label), Points: t.points, MinPoints: n, Anchors: drawingAnchors(t.kind, n), StyleFields: drawingToolStyleFields(t.kind)})
			}
		})
	})
	return out, err
}

func lowerDrawingKey(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// drawingStyleFields are a drawing's fields but for what it is and where: one
// made here goes on the candles.
func drawingStyleFields() []reflect.StructField {
	t := reflect.TypeFor[drawing]()
	var out []reflect.StructField
	for i := range t.NumField() {
		f := t.Field(i)
		if f.IsExported() && f.Name != "ID" && f.Name != "Kind" && f.Name != "Pts" && f.Name != "Pane" {
			out = append(out, f)
		}
	}
	return out
}

func drawingStyleSchema() map[string]any {
	schema := bareDrawingStyleSchema()
	describeDrawingStyleSchema(schema)
	return schema
}

// bareDrawingStyleSchema is the style's fields and types alone. An assistant
// reads every tool's schema as it connects, so only drawing_create's says
// what the fields mean.
func bareDrawingStyleSchema() map[string]any {
	props := map[string]any{}
	for _, f := range drawingStyleFields() {
		props[lowerDrawingKey(f.Name)] = drawingStyleFieldSchema(f.Type, f.Name)
	}
	return mcpObject(props)
}

func drawingStyleFieldSchema(t reflect.Type, name string) map[string]any {
	s := map[string]any{}
	switch t {
	case reflect.TypeFor[hexColor]():
		return map[string]any{"type": "string", "description": "CSS hex color (#rrggbb or #rrggbbaa); empty string restores the default color"}
	case reflect.TypeFor[tri]():
		return map[string]any{"type": "integer", "enum": []int{0, 1, 2}, "description": "0=default, 1=on, 2=off"}
	}
	switch t.Kind() {
	case reflect.Bool:
		s["type"] = "boolean"
	case reflect.String:
		s["type"] = "string"
	case reflect.Int:
		s["type"] = "integer"
	case reflect.Float64:
		s["type"] = "number"
	case reflect.Slice:
		s["type"], s["items"] = "array", drawingStyleFieldSchema(t.Elem(), "")
	case reflect.Struct:
		props := map[string]any{}
		for i := range t.NumField() {
			f := t.Field(i)
			props[lowerDrawingKey(f.Name)] = drawingStyleFieldSchema(f.Type, f.Name)
		}
		return mcpObject(props)
	}
	switch name {
	case "Style":
		s["enum"], s["description"] = []int{0, 1, 2}, "0=solid, 1=dashed, 2=dotted"
	case "TextH", "TextV":
		s["minimum"], s["maximum"] = 0.0, 3.0
	case "LevelText":
		s["minimum"], s["maximum"] = 0.0, 2.0
	case "LabelSide":
		s["minimum"], s["maximum"] = 0.0, 1.0
	case "Width":
		s["minimum"], s["maximum"] = 0.0, 4.0
	case "Size":
		s["minimum"], s["maximum"] = 0.0, 40.0
	case "Account", "Risk":
		s["minimum"], s["maximum"] = 0.0, 1e12
	case "BandMult":
		s["minimum"], s["maximum"] = 0.0, 3.0
	case "Opacity":
		s["minimum"], s["maximum"] = 0.0, 1.0
	case "V":
		s["minimum"], s["maximum"] = -100.0, 100.0
	}
	return s
}

func validateDrawingStyle(raw json.RawMessage, schema map[string]any, path string) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("%s must not be null", path)
	}
	switch schema["type"] {
	case "object":
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return fmt.Errorf("%s must be an object", path)
		}
		props := schema["properties"].(map[string]any)
		for k, v := range obj {
			s, ok := props[k].(map[string]any)
			if !ok {
				return fmt.Errorf("unknown %s field: %s", path, k)
			}
			if err := validateDrawingStyle(v, s, path+"."+k); err != nil {
				return err
			}
		}
	case "array":
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return fmt.Errorf("%s must be an array", path)
		}
		for _, v := range values {
			if err := validateDrawingStyle(v, schema["items"].(map[string]any), path+"[]"); err != nil {
				return err
			}
		}
	case "string":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("%s must be a string", path)
		}
		if path == "style.hideOn[]" {
			if _, ok := intervalOf(s); !ok {
				return fmt.Errorf("invalid hideOn interval: %s", s)
			}
		}
	case "boolean":
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return fmt.Errorf("%s must be a boolean", path)
		}
	case "number", "integer":
		var n float64
		if err := json.Unmarshal(raw, &n); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("%s must be a finite number", path)
		}
		if schema["type"] == "integer" && n != math.Trunc(n) {
			return fmt.Errorf("%s must be an integer", path)
		}
		if lo, ok := schema["minimum"].(float64); ok && n < lo {
			return fmt.Errorf("%s must be at least %g", path, lo)
		}
		if hi, ok := schema["maximum"].(float64); ok && n > hi {
			return fmt.Errorf("%s must be at most %g", path, hi)
		}
		if values, ok := schema["enum"].([]int); ok {
			found := false
			for _, v := range values {
				found = found || n == float64(v)
			}
			if !found {
				return fmt.Errorf("invalid %s", path)
			}
		}
	}
	return nil
}

func drawingStyleValue(v reflect.Value) any {
	if v.Type() == reflect.TypeFor[hexColor]() {
		s, _ := v.Interface().(hexColor).MarshalText()
		return string(s)
	}
	switch v.Kind() {
	case reflect.Struct:
		out := map[string]any{}
		for i := range v.NumField() {
			out[lowerDrawingKey(v.Type().Field(i).Name)] = drawingStyleValue(v.Field(i))
		}
		return out
	case reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			out[i] = drawingStyleValue(v.Index(i))
		}
		return out
	}
	return v.Interface()
}

func canonicalDrawing(d drawing) apiDrawing {
	out := apiDrawing{ID: d.ID, Kind: d.Kind, Pane: d.Pane.Kind, PaneID: d.Pane.ID, Points: make([]apiDrawingPoint, len(d.Pts)), Style: map[string]any{}}
	for i, p := range d.Pts {
		out.Points[i] = apiDrawingPoint{Time: &p.T, Price: &p.P}
	}
	v := reflect.ValueOf(d)
	for _, f := range drawingStyleFields() {
		out.Style[lowerDrawingKey(f.Name)] = drawingStyleValue(v.FieldByIndex(f.Index))
	}
	return out
}

func decodeDrawingRequest(raw json.RawMessage, legacy bool) (apiDrawingRequest, error) {
	var req apiDrawingRequest
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return req, fmt.Errorf("expected one drawing object")
	}
	for k, v := range fields {
		switch k {
		case "kind", "points", "style", "text", "color", "symbol", "chartId", "pane", "paneId":
		case "price", "price2", "time", "time2":
			if _, explicit := fields["points"]; !legacy || explicit {
				return req, fmt.Errorf("%s is HTTP legacy only when points is omitted", k)
			}
		default:
			return req, fmt.Errorf("unknown drawing field: %s", k)
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return req, fmt.Errorf("%s must not be null", k)
		}
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, err
	}
	req.Kind = strings.TrimSpace(req.Kind)
	return req, nil
}

func (a *application) apiCreateDrawing(ctx context.Context, req apiDrawingRequest, legacy bool) (apiDrawingResult, error) {
	var out apiDrawingResult
	var fail error
	err := a.callMain(ctx, func() {
		c, targetErr := a.resolveDrawingTarget(req.apiDrawingTarget)
		if targetErr != nil {
			fail = targetErr
			return
		}
		a.on(c, func() {
			t, ok := toolOf(req.Kind)
			if !ok {
				fail = fmt.Errorf("unknown drawing kind: %s; discover drawing tools first", req.Kind)
				return
			}
			var pts []apiDrawingPoint
			if len(req.Points) > 0 {
				if fail = json.Unmarshal(req.Points, &pts); fail != nil {
					return
				}
			} else if legacy && (req.Kind == "hline" || req.Kind == "text" || req.Kind == "trend") {
				if req.Price <= 0 || math.IsNaN(req.Price) || math.IsInf(req.Price, 0) ||
					req.Kind == "trend" && (req.Price2 <= 0 || math.IsNaN(req.Price2) || math.IsInf(req.Price2, 0)) {
					fail = fmt.Errorf("legacy drawing prices must be positive numbers")
					return
				}
				latest := time.Now().UnixMilli()
				if n := len(a.bars); n > 0 {
					latest = a.bars[n-1].T
				}
				req.Time2 = cmp.Or(req.Time2, latest)
				if req.Time == 0 {
					req.Time = latest
					if req.Kind == "trend" {
						req.Time = req.Time2 - a.intervalMs()*10
						if n := len(a.bars); n > 0 {
							req.Time = a.bars[max(0, n-20)].T
						}
					}
				}
				pts = []apiDrawingPoint{{&req.Time, &req.Price}}
				if req.Kind == "trend" {
					pts = append(pts, apiDrawingPoint{&req.Time2, &req.Price2})
				}
			}
			if t.points > 0 && len(pts) != t.points || t.points <= 0 && len(pts) < 2 || len(pts) > maxDrawingPoints {
				fail = fmt.Errorf("invalid point count for %s: fixed tools require %d; variable tools require 2..%d", req.Kind, t.points, maxDrawingPoints)
				return
			}
			d := a.newDrawing(req.Kind, 0, len(pts))
			if d.Pane, fail = a.resolveDrawingPane(req.Kind, req.Pane, req.PaneID); fail != nil {
				return
			}
			bars, _ := a.displayBars()
			anchorPoint := point{T: time.Now().UnixMilli()}
			if n := len(bars); n > 0 {
				anchorPoint = point{T: bars[n-1].T, P: bars[n-1].C}
			}
			for i, anchor := range drawingAnchors(req.Kind, len(pts)) {
				p := pts[i]
				if anchor.Time && p.Time == nil || anchor.Price && p.Price == nil {
					fail = fmt.Errorf("point %d (%s) requires time=%t, price=%t", i+1, anchor.Label, anchor.Time, anchor.Price)
					return
				}
				d.Pts[i] = anchorPoint
				if p.Time != nil {
					d.Pts[i].T = *p.Time
				}
				if p.Price != nil {
					if math.IsNaN(*p.Price) || math.IsInf(*p.Price, 0) {
						fail = fmt.Errorf("point %d price must be finite", i+1)
						return
					}
					d.Pts[i].P = *p.Price
				}
			}
			if len(req.Style) > 0 {
				if fail = validateDrawingStyle(req.Style, drawingStyleSchema(), "style"); fail != nil {
					return
				}
				if fail = json.Unmarshal(req.Style, &d); fail != nil {
					return
				}
			}
			if req.Text != nil {
				if !legacy || len(req.Points) > 0 {
					d.Text = *req.Text
				} else if txt := strings.TrimSpace(*req.Text); txt != "" {
					d.Text = txt
				}
			}
			if req.Color != nil && (!legacy || len(req.Points) > 0 || strings.TrimSpace(*req.Color) != "") {
				if fail = d.Color.UnmarshalText([]byte(strings.TrimSpace(*req.Color))); fail != nil {
					return
				}
			}
			if !d.RiskAmt && d.Risk > 100 {
				fail = fmt.Errorf("risk percent must be at most 100")
				return
			}
			if isPosition(d.Kind) {
				fixPosition(&d)
			}
			if d.Kind == "avwap" {
				clampAVWAPAnchor(&d, bars)
			}
			if a.drawEditing {
				fail = fmt.Errorf("drawing creation is temporarily unavailable while drawing settings are being edited; close drawing settings first")
				return
			}
			if a.drag == dragDrawing {
				a.endDrag()
			}
			// Beside what the user is at: their tool, half-drawn drawing and
			// selection stay as they are.
			d.ID = a.newID()
			a.remember("")
			a.setDrawings(append(a.set.Drawings[a.symbol], d))
			a.clearStaleDrawingSelections()
			a.save()
			a.publishUI()
			out = apiDrawingResult{true, d.ID, d.Kind, a.symbol, a.drawingWithContext(d, false)}
		})
	})
	return out, cmp.Or(err, fail)
}

func (a *application) apiListDrawings(ctx context.Context) (apiDrawingList, error) {
	return a.apiListDrawingsFiltered(ctx, apiDrawingFilter{})
}

func (a *application) handleAPIDrawingTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	out, err := a.apiDrawingTools(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}

func (a *application) handleAPIDrawing(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		filter, err := drawingFilterFromQuery(r.URL.Query())
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		out, err := a.apiListDrawingsFiltered(r.Context(), filter)
		if err != nil {
			status := http.StatusBadRequest
			if r.Context().Err() != nil {
				status = http.StatusServiceUnavailable
			}
			writeAPIError(w, status, err.Error())
			return
		}
		writeAPIJSON(w, http.StatusOK, out)
	case http.MethodPatch, http.MethodPut:
		a.handleDrawingOperation(w, r, "update")
	case http.MethodDelete:
		if r.ContentLength == 0 && r.URL.Query().Get("id") == "" {
			writeAPIError(w, http.StatusMethodNotAllowed, "DELETE requires a drawing id; use drawing_clear to clear drawings")
			return
		}
		a.handleDrawingOperation(w, r, "delete")
	case http.MethodPost:
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		defer r.Body.Close()
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		req, err := decodeDrawingRequest(raw, true)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		out, err := a.apiCreateDrawing(r.Context(), req, true)
		if err != nil {
			status := http.StatusBadRequest
			if r.Context().Err() != nil {
				status = http.StatusServiceUnavailable
			}
			writeAPIError(w, status, err.Error())
			return
		}
		writeAPIJSON(w, http.StatusOK, out)
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
