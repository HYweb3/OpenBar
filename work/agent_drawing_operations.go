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
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type apiDrawingTarget struct {
	Symbol  string `json:"symbol,omitempty"`
	ChartID int    `json:"chartId,omitempty"`
}

type apiDrawingState struct {
	CanUndo    bool  `json:"canUndo"`
	CanRedo    bool  `json:"canRedo"`
	SelectedID int64 `json:"selectedId"`
	Hidden     bool  `json:"hidden"`
	Locked     bool  `json:"locked"`
}

type apiDrawingFilter struct {
	apiDrawingTarget
	ID     int64  `json:"id,omitempty"`
	Kind   string `json:"kind,omitempty"`
	PaneID *int64 `json:"paneId,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Detail bool   `json:"detail,omitempty"`
}

type apiDrawingOperation struct {
	apiDrawingTarget
	ID           int64           `json:"id,omitempty"`
	Points       json.RawMessage `json:"points,omitempty"`
	Style        json.RawMessage `json:"style,omitempty"`
	Text         *string         `json:"text,omitempty"`
	Color        *string         `json:"color,omitempty"`
	Pane         *string         `json:"pane,omitempty"`
	PaneID       *int64          `json:"paneId,omitempty"`
	OpenSettings bool            `json:"openSettings,omitempty"`
	Move         string          `json:"move,omitempty"`
	Hidden       *bool           `json:"hidden,omitempty"`
	Locked       *bool           `json:"locked,omitempty"`
}

type apiDrawingOperationResult struct {
	OK      bool            `json:"ok"`
	Symbol  string          `json:"symbol"`
	ChartID int             `json:"chartId"`
	ID      int64           `json:"id,omitempty"`
	Drawing *apiDrawing     `json:"drawing,omitempty"`
	Deleted int             `json:"deleted,omitempty"`
	State   apiDrawingState `json:"state"`
}

// resolveDrawingTarget runs on the main thread and never changes a market.
func (a *application) resolveDrawingTarget(target apiDrawingTarget) (*cell, error) {
	if target.ChartID < 0 || target.ChartID > len(a.cells) {
		return nil, fmt.Errorf("chartId must be 0 (active) or 1..%d in the current window", len(a.cells))
	}
	symbol := strings.TrimSpace(target.Symbol)
	if target.ChartID > 0 {
		c := a.cells[target.ChartID-1]
		if symbol != "" && symbol != c.symbol {
			return nil, fmt.Errorf("chartId %d shows %s, not %s", target.ChartID, c.symbol, symbol)
		}
		return c, nil
	}
	c := a.activeCell()
	if symbol == "" || c.symbol == symbol {
		return c, nil
	}
	var match *cell
	for _, peer := range a.cells {
		if peer.symbol != symbol {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("symbol %s is open in multiple charts; specify chartId", symbol)
		}
		match = peer
	}
	if match == nil {
		return nil, fmt.Errorf("symbol %s is not open in the current window", symbol)
	}
	return match, nil
}

func (a *application) resolveDrawingPane(kind, pane string, id int64) (paneRef, error) {
	if id < 0 {
		return paneRef{}, fmt.Errorf("paneId must be nonnegative")
	}
	if pane == "" && id == 0 {
		return paneRef{}, nil
	}
	if candleTool(kind) {
		return paneRef{}, fmt.Errorf("%s is only supported on the candles", kind)
	}
	var match *indicator
	for i := range a.indicators {
		ind := &a.indicators[i]
		if id > 0 {
			if ind.ID != id {
				continue
			}
			if pane != "" && ind.Kind != pane {
				return paneRef{}, fmt.Errorf("paneId %d is %s, not %s", id, ind.Kind, pane)
			}
		} else if ind.Kind != pane {
			continue
		}
		k, ok := kindOf(ind.Kind)
		if !ok || !k.pane {
			return paneRef{}, fmt.Errorf("%s does not have an indicator pane", ind.Kind)
		}
		if match != nil {
			return paneRef{}, fmt.Errorf("multiple %s panes; specify paneId", pane)
		}
		match = ind
	}
	if match == nil {
		return paneRef{}, fmt.Errorf("indicator pane not found: pane=%s paneId=%d", pane, id)
	}
	return paneRef{Kind: match.Kind, ID: match.ID}, nil
}

// drawingWithContext is d as the API gives it. The VWAP at every bar and a
// volume profile's bins, which run to hundreds of KB, come with detail only.
func (a *application) drawingWithContext(d drawing, detail bool) apiDrawing {
	out := canonicalDrawing(d)
	out.EffectiveVisible = !a.set.HideDrawings && a.visible(&d)
	out.EffectiveLocked = a.drawingLocked(&d)
	out.Selected = a.sel == d.ID && out.EffectiveVisible
	out.Metrics = a.apiDrawingMetrics(&d)
	if m := out.Metrics; m != nil && !detail {
		if m.AnchoredVWAP != nil {
			m.AnchoredVWAP.Series = nil
		}
		if m.VolumeProfile != nil {
			m.VolumeProfile.Bins = nil
		}
	}
	return out
}

func (a *application) drawingState() apiDrawingState {
	id := a.sel
	if d := a.selected(); d == nil || a.set.HideDrawings || !a.visible(d) {
		id = 0
	}
	return apiDrawingState{CanUndo: len(a.undo) > 0, CanRedo: len(a.redo) > 0, SelectedID: id, Hidden: a.set.HideDrawings, Locked: a.set.LockDrawings}
}

func (a *application) clearStaleDrawingSelections() {
	for _, c := range a.windowCells() {
		a.on(c, func() {
			if d := a.selected(); d == nil || a.set.HideDrawings || !a.visible(d) {
				a.sel = 0
			}
		})
	}
}

func (a *application) apiListDrawingsFiltered(ctx context.Context, filter apiDrawingFilter) (apiDrawingList, error) {
	out := apiDrawingList{Drawings: []apiDrawing{}}
	if filter.ID < 0 || filter.Offset < 0 || filter.Limit < 0 || filter.PaneID != nil && *filter.PaneID < 0 {
		return out, fmt.Errorf("id, paneId, offset and limit must be nonnegative")
	}
	var fail error
	err := a.callMain(ctx, func() {
		c, err := a.resolveDrawingTarget(filter.apiDrawingTarget)
		if err != nil {
			fail = err
			return
		}
		a.on(c, func() {
			out.Symbol, out.ChartID, out.State = a.symbol, slices.Index(a.cells, c)+1, a.drawingState()
			for _, d := range a.set.Drawings[a.symbol] {
				if filter.ID != 0 && d.ID != filter.ID || filter.Kind != "" && d.Kind != filter.Kind || filter.PaneID != nil && d.Pane.ID != *filter.PaneID {
					continue
				}
				out.Total++
				if out.Total <= filter.Offset || filter.Limit > 0 && len(out.Drawings) >= filter.Limit {
					continue
				}
				out.Drawings = append(out.Drawings, a.drawingWithContext(d, filter.Detail))
			}
		})
	})
	return out, cmp.Or(err, fail)
}

func drawingFilterFromQuery(query url.Values) (apiDrawingFilter, error) {
	var filter apiDrawingFilter
	fields := map[string]any{}
	for key, values := range query {
		if len(values) != 1 {
			return filter, fmt.Errorf("%s must occur once", key)
		}
		switch key {
		case "symbol", "kind":
			fields[key] = values[0]
		case "chartId", "id", "paneId", "offset", "limit":
			n, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil {
				return filter, fmt.Errorf("%s must be an integer", key)
			}
			fields[key] = n
		case "detail":
			b, err := strconv.ParseBool(values[0])
			if err != nil {
				return filter, fmt.Errorf("%s must be true or false", key)
			}
			fields[key] = b
		default:
			return filter, fmt.Errorf("unknown drawing filter: %s", key)
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return filter, err
	}
	return decodeDrawingFilter(raw)
}

func decodeDrawingFilter(raw json.RawMessage) (apiDrawingFilter, error) {
	var filter apiDrawingFilter
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return filter, nil
	}
	if err := decodeDrawingObject(raw, drawingListSchema(), &filter); err != nil {
		return filter, err
	}
	return filter, nil
}

func decodeDrawingObject(raw json.RawMessage, schema map[string]any, dst any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("expected one drawing operation object")
	}
	if required, ok := schema["required"].([]string); ok {
		for _, key := range required {
			if _, present := fields[key]; !present {
				return fmt.Errorf("%s is required", key)
			}
		}
	}
	if err := validateDrawingStyle(raw, schema, "arguments"); err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func (a *application) apiDrawingOperation(ctx context.Context, operation string, raw json.RawMessage) (apiDrawingOperationResult, error) {
	var out apiDrawingOperationResult
	if !slices.Contains([]string{"update", "delete", "clear", "undo", "redo", "copy", "select", "reorder", "state"}, operation) {
		return out, fmt.Errorf("unknown drawing operation: %s", operation)
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = json.RawMessage(`{}`)
	}
	var req apiDrawingOperation
	if err := decodeDrawingObject(raw, drawingOperationSchema(operation), &req); err != nil {
		return out, err
	}
	if slices.Contains([]string{"update", "delete", "copy", "reorder"}, operation) && req.ID <= 0 {
		return out, fmt.Errorf("id must be positive")
	}
	if req.ID < 0 || req.OpenSettings && req.ID == 0 {
		return out, fmt.Errorf("openSettings requires a positive drawing id")
	}
	var fail error
	err := a.callMain(ctx, func() {
		c, err := a.resolveDrawingTarget(req.apiDrawingTarget)
		if err != nil {
			fail = err
			return
		}
		a.on(c, func() {
			out, fail = a.performDrawingOperation(operation, req)
		})
	})
	return out, cmp.Or(err, fail)
}

func (a *application) updatedAPIDrawing(src drawing, req apiDrawingOperation) (drawing, error) {
	d := cloneDrawing(src)
	if len(req.Points) > 0 {
		var pts []apiDrawingPoint
		if err := json.Unmarshal(req.Points, &pts); err != nil {
			return drawing{}, err
		}
		t, ok := toolOf(d.Kind)
		if !ok || t.points > 0 && len(pts) != t.points || t.points <= 0 && len(pts) < 2 || len(pts) > maxDrawingPoints {
			return drawing{}, fmt.Errorf("invalid point count for %s", d.Kind)
		}
		updated := make([]point, len(pts))
		for i, anchor := range drawingAnchors(d.Kind, len(pts)) {
			p := pts[i]
			if anchor.Time && p.Time == nil || anchor.Price && p.Price == nil {
				return drawing{}, fmt.Errorf("point %d (%s) requires time=%t, price=%t", i+1, anchor.Label, anchor.Time, anchor.Price)
			}
			if i < len(d.Pts) {
				updated[i] = d.Pts[i]
			}
			if p.Time != nil {
				updated[i].T = *p.Time
			}
			if p.Price != nil {
				if math.IsNaN(*p.Price) || math.IsInf(*p.Price, 0) {
					return drawing{}, fmt.Errorf("point %d price must be finite", i+1)
				}
				updated[i].P = *p.Price
			}
		}
		d.Pts = updated
	}
	if len(req.Style) > 0 {
		if err := validateDrawingStyle(req.Style, drawingStyleSchema(), "style"); err != nil {
			return drawing{}, err
		}
		if err := json.Unmarshal(req.Style, &d); err != nil {
			return drawing{}, err
		}
	}
	if req.Text != nil {
		d.Text = *req.Text
	}
	if req.Color != nil {
		if err := d.Color.UnmarshalText([]byte(strings.TrimSpace(*req.Color))); err != nil {
			return drawing{}, err
		}
	}
	if req.Pane != nil || req.PaneID != nil {
		pane, id := "", int64(0)
		if req.Pane != nil {
			pane = *req.Pane
		}
		if req.PaneID != nil {
			id = *req.PaneID
		}
		var err error
		if d.Pane, err = a.resolveDrawingPane(d.Kind, pane, id); err != nil {
			return drawing{}, err
		}
	}
	if !d.RiskAmt && d.Risk > 100 {
		return drawing{}, fmt.Errorf("risk percent must be at most 100")
	}
	if isPosition(d.Kind) {
		fixPosition(&d)
	}
	if d.Kind == "avwap" {
		bars, _ := a.displayBars()
		clampAVWAPAnchor(&d, bars)
	}
	return d, nil
}

func (a *application) performDrawingOperation(operation string, req apiDrawingOperation) (apiDrawingOperationResult, error) {
	var out apiDrawingOperationResult
	mutating := operation != "state" || req.Hidden != nil || req.Locked != nil
	if mutating && a.drawEditing {
		return out, fmt.Errorf("drawing operations are temporarily unavailable while drawing settings are being edited; close drawing settings first")
	}
	var src *drawing
	if req.ID > 0 {
		src = a.drawingByID(req.ID)
		if src == nil {
			return out, fmt.Errorf("drawing %d not found on %s", req.ID, a.symbol)
		}
	}
	var updated drawing
	var move stackMove
	var settingsWindow *chartWindow
	var settingsChart int
	switch operation {
	case "update":
		if len(req.Points) == 0 && len(req.Style) == 0 && req.Text == nil && req.Color == nil && req.Pane == nil && req.PaneID == nil {
			return out, fmt.Errorf("update requires points, style, text, color, pane or paneId")
		}
		var err error
		if updated, err = a.updatedAPIDrawing(*src, req); err != nil {
			return out, err
		}
	case "copy":
		if _, ok := a.mapperOf(src); !ok {
			return out, fmt.Errorf("drawing's chart or pane is not ready for native duplication")
		}
	case "select":
		if src != nil && (a.set.HideDrawings || !a.visible(src)) {
			return out, fmt.Errorf("cannot select a drawing hidden on the target chart")
		}
		if req.OpenSettings {
			if a.modalOpen() || a.typing() {
				return out, fmt.Errorf("cannot open drawing settings while another dialog is open or text is being edited")
			}
			settingsWindow, settingsChart = a.chartWindow, slices.Index(a.cells, a.cell)
		}
	case "reorder":
		switch req.Move {
		case "front":
			move = toFront
		case "forward":
			move = forward
		case "backward":
			move = backward
		case "back":
			move = toBack
		default:
			return out, fmt.Errorf("move must be front, forward, backward or back")
		}
	}
	if mutating && a.drag == dragDrawing {
		a.endDrag()
	}
	if src != nil {
		src = a.drawingByID(req.ID)
	}
	switch operation {
	case "update":
		if !reflect.DeepEqual(*src, updated) {
			a.remember("")
			*src = updated
		}
	case "delete":
		a.remember("")
		a.setDrawings(slices.DeleteFunc(a.set.Drawings[a.symbol], func(d drawing) bool { return d.ID == req.ID }))
		out.Deleted = 1
	case "clear":
		out.Deleted = len(a.set.Drawings[a.symbol])
		if out.Deleted > 0 {
			a.remember("")
			a.setDrawings(nil)
		}
		a.sel, a.creating = 0, nil
	case "undo":
		a.undoDrawings()
	case "redo":
		a.redoDrawings()
	case "copy":
		d, _ := a.duplicate(*src)
		req.ID = d.ID
	case "select":
		if req.OpenSettings {
			a.activate(settingsWindow)
			if settingsWindow.os != nil {
				settingsWindow.os.Focus()
			}
			a.setActive(settingsChart)
			a.openDrawing(req.ID)
		} else {
			a.sel = req.ID
		}
	case "reorder":
		a.restack(req.ID, move)
	case "state":
		if req.Hidden != nil {
			a.set.HideDrawings = *req.Hidden
		}
		if req.Locked != nil {
			a.set.LockDrawings = *req.Locked
		}
	}
	if mutating {
		a.clearStaleDrawingSelections()
		switch operation {
		case "update", "delete", "clear", "state":
			a.save()
		}
		a.publishUI()
	}
	out.OK, out.Symbol, out.ChartID, out.State = true, a.symbol, slices.Index(a.cells, a.cell)+1, a.drawingState()
	out.ID = req.ID
	if req.ID != 0 && operation != "delete" {
		if d := a.drawingByID(req.ID); d != nil {
			value := a.drawingWithContext(*d, false)
			out.Drawing = &value
		}
	}
	return out, nil
}

func (a *application) handleAPIDrawingOperation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	a.handleDrawingOperation(w, r, strings.TrimPrefix(r.URL.Path, "/api/drawing/"))
}

func (a *application) handleDrawingOperation(w http.ResponseWriter, r *http.Request, operation string) {
	var raw []byte
	if operation == "delete" && r.URL.Query().Get("id") != "" {
		filter, err := drawingFilterFromQuery(r.URL.Query())
		if err != nil || filter.Kind != "" || filter.PaneID != nil || filter.Offset != 0 || filter.Limit != 0 || filter.Detail {
			writeAPIError(w, http.StatusBadRequest, "delete query accepts id, symbol and chartId")
			return
		}
		raw, _ = json.Marshal(apiDrawingOperation{apiDrawingTarget: filter.apiDrawingTarget, ID: filter.ID})
	} else {
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		defer r.Body.Close()
		var err error
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	out, err := a.apiDrawingOperation(r.Context(), operation, raw)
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
