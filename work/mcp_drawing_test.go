package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestMCPDrawingEveryTool(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	init := c.call("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	for _, name := range []string{"drawing_tools", "drawing_create", "drawing_list", "all current UI drawing tools"} {
		if !strings.Contains(init["instructions"].(string), name) {
			t.Errorf("initialize missing %s", name)
		}
	}
	names := []string{}
	for _, item := range c.call("tools/list", nil)["tools"].([]any) {
		tool := item.(map[string]any)
		name := tool["name"].(string)
		names = append(names, name)
		if name == "drawing_create" {
			props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
			kind := props["kind"].(map[string]any)
			if _, static := kind["enum"]; static || !strings.Contains(kind["description"].(string), "drawing_tools") {
				t.Fatalf("kind schema must use discovery: %v", kind)
			}
		}
	}
	for _, name := range []string{"drawing_tools", "drawing_create", "drawing_list"} {
		if !slices.Contains(names, name) {
			t.Fatalf("missing MCP %s", name)
		}
	}
	res, bad, text := c.tool("drawing_tools", nil)
	if bad {
		t.Fatal(text)
	}
	data, _ := json.Marshal(res)
	var catalog apiDrawingTools
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Tools) != len(drawTools) {
		t.Fatal("MCP catalog differs from UI registry")
	}
	for _, tool := range catalog.Tools {
		t.Run(tool.Kind, func(t *testing.T) {
			var raw string
			onMain(func() { raw = drawingToolRequest(a, tool) })
			var args map[string]any
			json.Unmarshal([]byte(raw), &args)
			res, bad, text := c.tool("drawing_create", args)
			if bad {
				t.Fatal(text)
			}
			data, _ := json.Marshal(res)
			var out apiDrawingResult
			if err := json.Unmarshal(data, &out); err != nil || !out.OK || out.ID <= 0 || out.Kind != tool.Kind {
				t.Fatalf("create: %s", text)
			}
			saved := loadSettings(a.file).Drawings[out.Symbol]
			if len(saved) != 1 || saved[0].ID != out.ID || saved[0].Kind != tool.Kind || len(saved[0].Pts) != len(out.Drawing.Points) {
				t.Fatalf("not persisted: %+v", saved)
			}
			listed, bad, text := c.tool("drawing_list", nil)
			if bad {
				t.Fatal(text)
			}
			data, _ = json.Marshal(listed)
			var list apiDrawingList
			json.Unmarshal(data, &list)
			if list.Symbol != out.Symbol || len(list.Drawings) != 1 || !reflect.DeepEqual(list.Drawings[0], out.Drawing) {
				t.Fatalf("list: %s", text)
			}
			verifyDrawingUI(t, a, tt, onMain, out)
		})
	}
}

func TestMCPDrawingInvalidNoSideEffects(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	var before string
	onMain(func() { before = drawingMutationSnapshot(a) })
	disk, err := os.ReadFile(a.file)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range invalidDrawingRequests() {
		if !json.Valid([]byte(raw)) {
			if _, err := mcpCreateDrawing(context.Background(), a, json.RawMessage(raw)); err == nil {
				t.Errorf("invalid MCP JSON accepted: %s", raw)
			}
			continue
		}
		res := c.call("tools/call", map[string]any{"name": "drawing_create", "arguments": json.RawMessage(raw)})
		if res["isError"] != true {
			t.Errorf("invalid MCP request accepted: %s", raw)
		}
	}
	onMain(func() {
		if before != drawingMutationSnapshot(a) {
			t.Error("invalid MCP request mutated app")
		}
	})
	if after, err := os.ReadFile(a.file); err != nil || !bytes.Equal(disk, after) {
		t.Fatal("invalid MCP requests saved settings")
	}
	res, bad, text := c.tool("drawing_create", map[string]any{
		"kind": "long", "points": []any{map[string]any{"time": 0, "price": 0}, map[string]any{"price": -5}, map[string]any{"price": 5}, map[string]any{"time": 100}},
		"style": map[string]any{"riskAmt": true, "risk": 1000, "width": 0, "bold": false, "levels": []any{map[string]any{"v": 0, "c": "#12345678", "off": false}}},
	})
	if bad {
		t.Fatal(text)
	}
	drawing := res["drawing"].(map[string]any)
	style := drawing["style"].(map[string]any)
	if style["risk"] != 1000.0 || style["width"] != 0.0 || style["bold"] != false || style["levels"].([]any)[0].(map[string]any)["c"] != "#12345678" {
		t.Fatalf("style: %s", text)
	}
	pts := drawing["points"].([]any)
	for _, i := range []int{1, 2} {
		if pts[i].(map[string]any)["time"] != 0.0 || pts[i].(map[string]any)["price"] != 0.0 {
			t.Fatalf("position did not normalize: %s", text)
		}
	}
	if pts[3].(map[string]any)["price"] != 0.0 {
		t.Fatal("position right boundary price was not normalized")
	}
	res, bad, text = c.tool("drawing_create", map[string]any{"kind": "text", "points": []any{map[string]any{"time": 0, "price": -10}}})
	if bad || res["drawing"].(map[string]any)["points"].([]any)[0].(map[string]any)["price"] != -10.0 {
		t.Fatalf("negative explicit MCP price rejected: %s", text)
	}
}

func TestMCPDrawingFutureAndActiveCell(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	original := slices.Clone(drawTools)
	t.Cleanup(func() { onMain(func() { drawTools = original }) })
	onMain(func() {
		drawTools = append(slices.Clip(drawTools), drawTool{kind: "future_generic", label: "Future generic", points: 5})
		peer := newCell(a.cells[0].saved(), a.set.Chart)
		peer.symbol, peer.bars, peer.loading = "ETHUSDT", fakeBars(80, 3_600_000), false
		a.cells = append(a.cells, peer)
		a.active = 1
		a.cell = a.cells[0]
		a.set.Drawings = map[string][]drawing{"BTCUSDT": {{ID: 42, Kind: "hline", Pts: []point{{T: 1, P: 99}}}}}
	})
	var httpCatalog apiDrawingTools
	drawingHTTP(t, base, "GET", "/api/drawing/tools", "", &httpCatalog)
	mcpCatalog, bad, text := c.tool("drawing_tools", nil)
	if bad {
		t.Fatal(text)
	}
	data, _ := json.Marshal(mcpCatalog)
	var catalog apiDrawingTools
	json.Unmarshal(data, &catalog)
	if !reflect.DeepEqual(catalog, httpCatalog) {
		t.Fatal("HTTP/MCP catalogs differ")
	}
	future := catalog.Tools[len(catalog.Tools)-1]
	if future.Kind != "future_generic" || future.Points != 5 || future.MinPoints != 5 || len(future.Anchors) != 5 {
		t.Fatalf("future tool not exposed: %+v", future)
	}
	for _, anchor := range future.Anchors {
		if !anchor.Time || !anchor.Price {
			t.Fatal("future anchor did not fall back to generic coordinates")
		}
	}
	args := map[string]any{"kind": future.Kind, "points": []any{
		map[string]any{"time": 1, "price": 1}, map[string]any{"time": 2, "price": 2}, map[string]any{"time": 3, "price": 3}, map[string]any{"time": 4, "price": 4}, map[string]any{"time": 5, "price": 5},
	}}
	res, bad, text := c.tool("drawing_create", args)
	if bad || res["symbol"] != "ETHUSDT" {
		t.Fatalf("future MCP create: %s", text)
	}
	raw, _ := json.Marshal(args)
	var httpResult apiDrawingResult
	if code := drawingHTTP(t, base, "POST", "/api/drawing", string(raw), &httpResult); code != 200 || httpResult.Symbol != "ETHUSDT" {
		t.Fatalf("future HTTP create: %d %+v", code, httpResult)
	}
	listed, bad, text := c.tool("drawing_list", nil)
	if bad || listed["symbol"] != "ETHUSDT" || len(listed["drawings"].([]any)) != 2 {
		t.Fatalf("active MCP list: %s", text)
	}
	var list apiDrawingList
	drawingHTTP(t, base, "GET", "/api/drawing", "", &list)
	if list.Symbol != "ETHUSDT" || len(list.Drawings) != 2 {
		t.Fatalf("active HTTP list: %+v", list)
	}
	onMain(func() {
		if a.cell != a.cells[0] || len(a.set.Drawings["BTCUSDT"]) != 1 {
			t.Error("active helpers did not restore caller cell")
		}
		a.active = 0
	})
	listed, bad, text = c.tool("drawing_list", nil)
	if bad || listed["symbol"] != "BTCUSDT" || len(listed["drawings"].([]any)) != 1 {
		t.Fatalf("switched MCP list: %s", text)
	}
	drawingHTTP(t, base, "GET", "/api/drawing", "", &list)
	if list.Symbol != "BTCUSDT" || len(list.Drawings) != 1 || list.Drawings[0].ID != 42 {
		t.Fatalf("switched HTTP list: %+v", list)
	}
	if saved := loadSettings(a.file); len(saved.Drawings["ETHUSDT"]) != 2 {
		t.Fatal("future tools did not persist")
	}
}

func TestMCPDrawingNoHTTPCancellationAndReplay(t *testing.T) {
	a := testApp()
	t.Cleanup(a.shutdown)
	if a.api != nil {
		t.Fatal("test must have no HTTP server")
	}
	full := slices.Clone(a.bars)
	a.replay = replayState{active: true, full: full, cut: 10}
	a.bars = slices.Clone(full[:11])
	raw, _ := json.Marshal(map[string]any{"kind": "avwap", "points": []map[string]any{{"time": full[599].T}}})
	result, err := mcpCreateDrawing(context.Background(), a, raw)
	if err != nil {
		t.Fatal(err)
	}
	if *result.(apiDrawingResult).Drawing.Points[0].Time != full[10].T {
		t.Fatal("MCP AVWAP snapped into future replay")
	}
	for _, name := range []string{"drawing_tools", "drawing_list"} {
		idx := slices.IndexFunc(mcpTools, func(t mcpTool) bool { return t.Name == name })
		if _, err := mcpTools[idx].Call(context.Background(), a, nil); err != nil {
			t.Fatalf("%s without HTTP: %v", name, err)
		}
	}
	queue := make(chan func(), 1)
	a.post = func(f func()) { queue <- f }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := mcpCreateDrawing(ctx, a, json.RawMessage(`{"kind":"hline","points":[{"price":0}]}`))
		done <- err
	}()
	f := <-queue
	before := drawingMutationSnapshot(a)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("MCP cancellation: %v", err)
	}
	f()
	if before != drawingMutationSnapshot(a) {
		t.Fatal("cancelled MCP mutated app")
	}
	a.post = func(f func()) { f() }
	if _, err := mcpCreateDrawing(context.Background(), a, json.RawMessage(`{"kind":"hline","price":1}`)); err == nil {
		t.Fatal("MCP accepted HTTP legacy coordinates")
	}
}

// Clients refuse a whole answer for one -0 in it (issue 237).
func TestMCPAnswersHaveNoNegativeZero(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	onMain(func() {
		a.interval, a.bars = "1m", drawingDetailsBars()
		tt.Frame()
		tt.Frame()
		a.set.Drawings = map[string][]drawing{a.symbol: {
			{ID: 1, Kind: "trend", Pts: []point{{60000, 20}, {180000, 20}}, Text: " -0,"},
			{ID: 2, Kind: "trend", Pts: []point{{180000, 20}, {60000, 20}}},
			{ID: 3, Kind: "short", Pts: []point{{60000, 30}, {60000, 10}, {60000, 40}}},
			{ID: 4, Kind: "trend", Pts: []point{{60000, 20}, {180000, 10}}},
		}}
	})
	c := &mcpClient{t: t, url: base + "/mcp"}
	negativeZero := regexp.MustCompile(`"(\w+)": -0,?\n`)
	for _, call := range [][2]string{
		{"drawing_list", `{}`},
		{"drawing_measure", `{"points":[{"time":60000,"price":-5},{"time":180000,"price":-5}]}`},
	} {
		_, bad, text := c.tool(call[0], json.RawMessage(call[1]))
		if bad {
			t.Fatalf("%s: %s", call[0], text)
		}
		for _, m := range negativeZero.FindAllStringSubmatch(text, -1) {
			t.Errorf("%s: %s is -0", call[0], m[1])
		}
		if call[0] == "drawing_list" {
			var list apiDrawingList
			if err := json.Unmarshal([]byte(text), &list); err != nil || len(list.Drawings) != 4 {
				t.Fatalf("drawing_list: %v %s", err, text)
			}
			if got := *list.Drawings[3].Metrics.Line.AngleDegrees; got >= 0 {
				t.Errorf("a falling line's angle = %v", got)
			}
			if !strings.Contains(text, `" -0,"`) {
				t.Error("a drawing's text was changed")
			}
		}
	}
}
