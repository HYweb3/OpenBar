package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"candle/lang"
)

func capabilityHTTP(t *testing.T, base, key, name string, args any) (map[string]any, int) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/tools/"+name, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %d %s", name, res.StatusCode, raw)
	}
	return out, res.StatusCode
}

func capabilityOK(t *testing.T, base, key, name string, args any) map[string]any {
	t.Helper()
	out, code := capabilityHTTP(t, base, key, name, args)
	if code != http.StatusOK {
		t.Fatalf("HTTP %s: %d %v", name, code, out)
	}
	return out
}

func TestAgentCapabilitiesCatalogParity(t *testing.T) {
	_, _, _, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	mcp := c.call("tools/list", nil)
	var httpCatalog map[string]any
	if code := drawingHTTP(t, base, http.MethodGet, "/api/tools", "", &httpCatalog); code != http.StatusOK {
		t.Fatalf("catalog: %d %v", code, httpCatalog)
	}
	if !reflect.DeepEqual(httpCatalog["tools"], mcp["tools"]) {
		t.Fatalf("HTTP/MCP catalogs differ:\nHTTP %v\nMCP %v", httpCatalog, mcp)
	}
	registered := map[string]bool{}
	for _, item := range httpCatalog["tools"].([]any) {
		tool := item.(map[string]any)
		registered[tool["name"].(string)] = true
	}
	for _, name := range []string{
		"pine_read", "pine_write", "chart_list", "chart_update", "chart_snapshot", "chart_export",
		"chart_select", "chart_goto", "replay_start", "replay_step", "replay_state", "replay_stop",
		"alert_create", "notes_list", "notes_create", "drawing_tools", "drawing_create", "drawing_list",
		"drawing_update", "drawing_delete", "drawing_clear", "drawing_copy", "drawing_select",
		"drawing_reorder", "drawing_undo", "drawing_redo", "drawing_state", "drawing_defaults", "drawing_measure",
	} {
		if !registered[name] {
			t.Errorf("missing shared capability %s", name)
		}
	}
	for _, name := range []string{"chart_state", "chart_bars", "drawing_tools", "drawing_list", "chart_list", "drawing_state", "notes_list"} {
		httpResult := capabilityOK(t, base, "", name, nil)
		mcpResult, bad, text := c.tool(name, nil)
		if bad || !reflect.DeepEqual(httpResult, mcpResult) {
			t.Errorf("%s parity: HTTP %v MCP %v error=%s", name, httpResult, mcpResult, text)
		}
	}
}

func TestAgentCapabilitiesDrawingRoundtrip(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	var at int64
	var price float64
	onMain(func() { at, price = a.bars[len(a.bars)-1].T, a.bars[len(a.bars)-1].C })
	created := capabilityOK(t, base, "", "drawing_create", map[string]any{
		"kind": "hline", "points": []any{map[string]any{"time": at, "price": price}},
		"style": map[string]any{"text": "before", "color": "#123456"},
	})
	id := created["id"]
	updated, bad, message := c.tool("drawing_update", map[string]any{"id": id, "style": map[string]any{"text": "after", "color": "#ff9800"}})
	if bad || updated["ok"] != true {
		t.Fatalf("update: %v %s", updated, message)
	}
	assertText := func(want string) {
		t.Helper()
		list := capabilityOK(t, base, "", "drawing_list", nil)
		mcpList, bad, text := c.tool("drawing_list", nil)
		if bad || !reflect.DeepEqual(list, mcpList) {
			t.Fatalf("list parity: %v %v %s", list, mcpList, text)
		}
		ds := list["drawings"].([]any)
		if len(ds) != 1 || ds[0].(map[string]any)["style"].(map[string]any)["text"] != want {
			t.Fatalf("expected text %q: %v", want, list)
		}
	}
	assertText("after")
	capabilityOK(t, base, "", "drawing_undo", nil)
	assertText("before")
	if _, bad, text := c.tool("drawing_redo", nil); bad {
		t.Fatal(text)
	}
	assertText("after")
	if _, bad, text := c.tool("drawing_select", map[string]any{"id": id}); bad {
		t.Fatal(text)
	}
	onMain(func() {
		tt.Frame()
		if d := a.selected(); d == nil || d.Text != "after" || d.Color != hx("#ff9800") {
			t.Errorf("UI did not select updated drawing: %+v", d)
		}
	})
	copied := capabilityOK(t, base, "", "drawing_copy", map[string]any{"id": id})
	if copied["id"] == id {
		t.Fatal("copy reused original ID")
	}
	if _, bad, text := c.tool("drawing_delete", map[string]any{"id": id}); bad {
		t.Fatal(text)
	}
	list := capabilityOK(t, base, "", "drawing_list", nil)
	if len(list["drawings"].([]any)) != 1 {
		t.Fatalf("delete: %v", list)
	}
	capabilityOK(t, base, "", "drawing_clear", nil)
	onMain(func() {
		tt.Frame()
		if len(a.set.Drawings[a.symbol]) != 0 || a.selected() != nil {
			t.Error("clear left drawings or a stale UI selection")
		}
	})
}

func TestAgentCapabilitiesPineCrossTransport(t *testing.T) {
	a, dir := customApp(t)
	c, onMain := serveScripts(t, a)
	base := strings.TrimSuffix(c.url, "/mcp")
	const name = "transport-contract"
	const before = "//@version=6\nindicator(\"Transport contract\", overlay=true)\nplot(close)\n"
	const after = "//@version=6\nindicator(\"Transport contract\", overlay=true)\nplot(close * 2)\n"
	args := map[string]any{"name": name, "source": before}
	out, code := capabilityHTTP(t, base, c.key, "pine_write", args)
	if message, _ := out["error"].(string); code != http.StatusBadRequest || !strings.Contains(message, "not allowed AI") {
		t.Fatalf("HTTP Pine permission refusal: %d %v", code, out)
	}
	onMain(func() { a.set.AIScripts = true })
	created := capabilityOK(t, base, c.key, "pine_write", args)
	if created["saved"] != true {
		t.Fatalf("HTTP Pine not saved: %v", created)
	}
	readArgs := map[string]any{"name": name}
	checkParity := func(source string) {
		t.Helper()
		httpRead := capabilityOK(t, base, c.key, "pine_read", readArgs)
		mcpRead, bad, text := c.tool("pine_read", readArgs)
		if bad || httpRead["source"] != source || !reflect.DeepEqual(httpRead, mcpRead) {
			t.Fatalf("Pine read parity: HTTP %v MCP %v %s", httpRead, mcpRead, text)
		}
	}
	checkParity(before)
	changed, bad, text := c.tool("pine_write", map[string]any{"name": name, "source": after})
	if bad || changed["saved"] != true || changed["backup"] == "" {
		t.Fatalf("MCP Pine update: %v %s", changed, text)
	}
	checkParity(after)
	if source := readFile(t, dir+"/"+name+".pine"); source != after {
		t.Fatalf("saved source: %s", source)
	}
	if _, code := capabilityHTTP(t, base, c.key, "pine_write", map[string]any{"name": name, "source": "indicator(\"bad\")\nplot(clsoe)"}); code == http.StatusOK {
		t.Fatal("invalid Pine replaced the saved script")
	}
	checkParity(after)
	if checked := capabilityOK(t, base, c.key, "pine_write", map[string]any{"name": name, "source": before, "check_only": true}); checked["saved"] != false {
		t.Fatalf("check_only saved a script: %v", checked)
	}
	checkParity(after)
	onMain(func() { newTester(a, true).Frame() })
}

func TestAgentCapabilitiesSnapshotParity(t *testing.T) {
	_, tt, onMain, base := drawingTestApp(t)
	onMain(func() { tt.Frame() })
	snapshot := capabilityOK(t, base, "", "chart_snapshot", nil)
	if snapshot["mimeType"] != "image/png" {
		t.Fatalf("snapshot MIME: %v", snapshot)
	}
	data, err := base64.StdEncoding.DecodeString(snapshot["data"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("HTTP snapshot is not a PNG: %v", err)
	}
	c := &mcpClient{t: t, url: base + "/mcp"}
	result := c.call("tools/call", map[string]any{"name": "chart_snapshot", "arguments": map[string]any{}})
	var imageFound bool
	for _, item := range result["content"].([]any) {
		content := item.(map[string]any)
		if content["type"] == "image" && content["mimeType"] == "image/png" {
			imageFound = true
			image, err := base64.StdEncoding.DecodeString(content["data"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := png.Decode(bytes.NewReader(image)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !imageFound || result["isError"] == true {
		t.Fatalf("MCP snapshot did not return an image: %v", result)
	}
}

func TestAgentCapabilitiesSettingsBilingual(t *testing.T) {
	for _, tag := range []string{"zh-CN", "en"} {
		t.Run(tag, func(t *testing.T) {
			lang.Set(tag)
			t.Cleanup(func() { lang.Set("") })
			a := testApp()
			tt := newTester(a, true)
			a.openSettingsPage("本地接口")
			tt.Frame()
			tt.Frame()
			for _, text := range []string{"/api/tools  /api/pine  /api/drawing/defaults", "/api/tools/{name}  /api/pine  /api/drawing/{operation}"} {
				if !tt.HasText(text) {
					t.Errorf("%s settings missing %s", tag, text)
				}
			}
			if err := tt.Click(lang.T("允许 AI 修改脚本")); err != nil {
				t.Fatalf("%s AI script permission is not clickable without scrolling: %v", tag, err)
			}
			tt.Frame()
			if !a.set.AIScripts {
				t.Fatalf("%s AI script permission did not change", tag)
			}
			if err := tt.Click(lang.T("复制")); err != nil {
				t.Fatalf("%s MCP command is not clickable without scrolling: %v", tag, err)
			}
			if a.set.LocalAPIKey == "" || !strings.Contains(tt.Clipboard(), "Bearer "+a.set.LocalAPIKey) {
				t.Fatalf("%s copied command has no API key", tag)
			}
		})
	}
}
