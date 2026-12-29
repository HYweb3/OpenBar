package main

import (
	"context"
	"encoding/json"
	"reflect"
)

func init() {
	mcpTools = append(mcpTools,
		mcpTool{
			Name:        "drawing_tools",
			Description: "Discover every current UI drawing tool, its anchor count and required time/price coordinates, and all persisted style fields. Variable tools accept 2 or more points. Call this before drawing_create.",
			Schema:      mcpObject(map[string]any{}),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				return a.apiDrawingTools(ctx)
			},
		},
		mcpTool{
			Name:        "drawing_create",
			Description: "Create and persist any UI drawing with the user's tool defaults and normal undo. Call drawing_tools first. Optional symbol/chartId target an already-open chart; pane/paneId target an existing indicator pane. Times are Unix milliseconds; prices are finite and may be zero or negative. Position points are normalized; anchored VWAP snaps to chart bars. Text/color override style.text/style.color.",
			Schema: mcpObject(map[string]any{
				"kind": map[string]any{"type": "string", "description": "Use a kind returned by drawing_tools; call drawing_tools first"},
				"points": map[string]any{"type": "array", "minItems": 1, "maxItems": maxDrawingPoints,
					"items": mcpObject(map[string]any{
						"time":  map[string]any{"type": "integer", "description": "Unix milliseconds, when this anchor requires time"},
						"price": map[string]any{"type": "number", "description": "Finite price, when this anchor requires price"},
					})},
				"style":   drawingStyleSchema(),
				"text":    map[string]any{"type": "string"},
				"color":   drawingStyleFieldSchema(reflect.TypeFor[hexColor](), "Color"),
				"symbol":  drawingTargetSchema()["symbol"],
				"chartId": drawingTargetSchema()["chartId"],
				"pane":    map[string]any{"type": "string", "description": "Kind of an existing indicator pane; specify paneId when multiple panes have this kind"},
				"paneId":  map[string]any{"type": "integer", "minimum": 0.0, "description": "Exact indicator ID in the target chart; 0 is the candles"},
			}, "kind", "points"),
			Call: mcpCreateDrawing,
		},
		mcpTool{
			Name:        "drawing_list",
			Description: "List drawings on an already-open target chart, including exact pane IDs, effective visibility/lock/selection, metrics, total matching count and undo/redo/global state. Filter by id/kind/paneId and paginate with offset/limit. 0 limit means all. Pane prices are indicator values.",
			Schema:      drawingListSchema(),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				filter, err := decodeDrawingFilter(raw)
				if err != nil {
					return nil, err
				}
				return a.apiListDrawingsFiltered(ctx, filter)
			},
		},
	)
	for _, op := range []struct{ name, description string }{
		{"update", "Update a drawing's points/style/text/color/pane without changing its identity or tool defaults; one undo step."},
		{"delete", "Delete a drawing by ID and clear stale selection; undo restores it."},
		{"clear", "Explicitly clear all drawings on the target symbol and its selection; undo restores drawings."},
		{"undo", "Undo the target chart's last drawing edit."},
		{"redo", "Redo the target chart's last undone drawing edit."},
		{"copy", "Native duplicate: new ID, unlocked, three bars right and 16 DIPs down, selected, one undo step."},
		{"select", "Select a visible drawing by ID, or 0 to deselect. Optional openSettings opens its normal UI settings on the target chart."},
		{"reorder", "Move a drawing front/forward/backward/back in its pane's visual stack, crossing candles or indicator; undo restores order."},
		{"state", "Read target chart drawing state; optional hidden/locked set global drawing visibility/lock without changing individual flags."},
	} {
		operation := op.name
		mcpTools = append(mcpTools, mcpTool{Name: "drawing_" + operation, Description: op.description, Schema: drawingOperationSchema(operation), Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
			return a.apiDrawingOperation(ctx, operation, raw)
		}})
	}
}

func drawingTargetSchema() map[string]any {
	return map[string]any{
		"symbol":  map[string]any{"type": "string", "description": "Exact symbol of an already-open chart; active matching chart preferred, otherwise unique match. Never switches a market."},
		"chartId": map[string]any{"type": "integer", "minimum": 0.0, "description": "1-based chart in the main window's current tab; 0 or omitted uses its active chart, unless symbol selects a unique open match"},
	}
}

func drawingListSchema() map[string]any {
	props := drawingTargetSchema()
	for _, name := range []string{"id", "paneId", "offset", "limit"} {
		props[name] = map[string]any{"type": "integer", "minimum": 0.0}
	}
	props["kind"] = map[string]any{"type": "string"}
	props["detail"] = map[string]any{"type": "boolean", "description": "Adds each anchored VWAP's value at every bar and each volume profile's bins. Large: use it with id"}
	return mcpObject(props)
}

func drawingOperationSchema(operation string) map[string]any {
	props := drawingTargetSchema()
	var required []string
	switch operation {
	case "update", "delete", "copy", "select", "reorder":
		props["id"] = map[string]any{"type": "integer", "minimum": 0.0}
		if operation == "select" {
			props["id"].(map[string]any)["default"] = 0
		} else {
			required = append(required, "id")
		}
	}
	switch operation {
	case "update":
		props["points"] = map[string]any{"type": "array", "minItems": 1, "maxItems": maxDrawingPoints, "items": mcpObject(map[string]any{"time": map[string]any{"type": "integer"}, "price": map[string]any{"type": "number"}})}
		props["style"] = bareDrawingStyleSchema()
		props["style"].(map[string]any)["description"] = "Style fields as drawing_create describes them"
		props["text"] = map[string]any{"type": "string"}
		props["color"] = drawingStyleFieldSchema(reflect.TypeFor[hexColor](), "Color")
		props["pane"] = map[string]any{"type": "string"}
		props["paneId"] = map[string]any{"type": "integer", "minimum": 0.0}
	case "select":
		props["openSettings"] = map[string]any{"type": "boolean"}
	case "reorder":
		props["move"] = map[string]any{"type": "string", "enum": []string{"front", "forward", "backward", "back"}}
		required = append(required, "move")
	case "state":
		props["hidden"] = map[string]any{"type": "boolean"}
		props["locked"] = map[string]any{"type": "boolean"}
	}
	return mcpObject(props, required...)
}

func mcpCreateDrawing(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	req, err := decodeDrawingRequest(raw, false)
	if err != nil {
		return nil, err
	}
	return a.apiCreateDrawing(ctx, req, false)
}
