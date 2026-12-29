package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func agentHTTP(t *testing.T, base, key, method, path, raw string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if raw != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, data
}

func agentJSON(t *testing.T, base, key, method, path, raw string) map[string]any {
	t.Helper()
	status, header, data := agentHTTP(t, base, key, method, path, raw)
	var out map[string]any
	if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("%s %s: %d %s", method, path, status, data)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPIToolsRegistryAndRawArguments(t *testing.T) {
	before := mcpTools
	mcpTools = append(mcpTools, mcpTool{
		Name: "transport_test", Description: "Echo raw arguments and request authorization.", Schema: mcpObject(map[string]any{}),
		Call: func(ctx context.Context, _ *application, raw json.RawMessage) (any, error) {
			auth, _ := ctx.Value(mcpAuth{}).(string)
			return map[string]any{"arguments": raw, "authorization": auth}, nil
		},
	})
	t.Cleanup(func() { mcpTools = before })
	_, _, _, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp", key: "transport-key"}
	catalog := agentJSON(t, base, "", http.MethodGet, "/api/tools", "")
	if !reflect.DeepEqual(catalog, c.call("tools/list", nil)) {
		t.Fatal("HTTP and MCP catalogs differ")
	}
	names := map[string]bool{}
	for _, item := range catalog["tools"].([]any) {
		tool := item.(map[string]any)
		name := tool["name"].(string)
		if names[name] || tool["description"] == "" || tool["inputSchema"].(map[string]any)["type"] != "object" {
			t.Fatalf("invalid tool description: %v", tool)
		}
		names[name] = true
	}
	if !names["transport_test"] || len(names) != len(mcpTools) {
		t.Fatal("HTTP catalog did not expose the added registry tool")
	}
	for _, raw := range []string{`{"name":"直传","nested":{"items":[0,false,null]}}`, `null`} {
		httpResult := agentJSON(t, base, c.key, http.MethodPost, "/api/tools/transport_test", raw)
		var args any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		mcpResult, bad, text := c.tool("transport_test", args)
		if bad || !reflect.DeepEqual(httpResult, mcpResult) || !reflect.DeepEqual(httpResult["arguments"], args) || httpResult["authorization"] != "Bearer "+c.key {
			t.Fatalf("raw arguments/auth parity: HTTP %v MCP %v %s", httpResult, mcpResult, text)
		}
	}
}

func TestAPIToolsRejectNonObjectArgumentsInBothTransports(t *testing.T) {
	_, _, _, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	for _, raw := range []string{`[]`, `"text"`, `42`, `false`} {
		status, _, data := agentHTTP(t, base, "", http.MethodPost, "/api/tools/chart_state", raw)
		var args any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		_, bad, text := c.tool("chart_state", args)
		var out map[string]string
		if err := json.Unmarshal(data, &out); err != nil || status != 400 || !bad || out["error"] != text {
			t.Fatalf("arguments %s: HTTP %d %s MCP error=%v %s", raw, status, data, bad, text)
		}
	}
}

func TestAPIToolsHistoryPreservesPartialError(t *testing.T) {
	bars := historyBars(1300)
	end := bars[len(bars)-1].T + 60_000
	newClient := func() *http.Client {
		baseTransport := historyData(bars, 0)
		rt := &historyTransport{reply: func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("endTime") != fmt.Sprint(end) {
				return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader("history throttled")), Request: r}, nil
			}
			return baseTransport.RoundTrip(r)
		}}
		return &http.Client{Transport: rt}
	}
	a, _, onMain, base := drawingTestApp(t)
	onMain(func() { a.bin.HTTP = newClient() })
	status, _, data := agentHTTP(t, base, "", http.MethodPost, "/api/tools/history_bars", fmt.Sprintf(`{"limit":1200,"interval":"1m","end":%d}`, end))
	var got apiHistoryResult
	if err := json.Unmarshal(data, &got); err != nil || status != 400 || got.Count != 1000 || got.NextEnd == nil || *got.NextEnd != bars[300].T-1 || got.Error == nil {
		t.Fatalf("partial history: %d count=%d next=%v error=%v decode=%v", status, got.Count, got.NextEnd, got.Error, err)
	}
	checkHistoryBars(t, got, bars[300:])
	if got.Error.UpstreamStatus != 429 || got.Error.RetryAfterMs != 60000 || !strings.Contains(got.Error.Message, "history throttled") {
		t.Fatalf("partial upstream error was lost: %+v", got.Error)
	}
	onMain(func() { a.bin.HTTP = newClient() })
	c := &mcpClient{t: t, url: base + "/mcp"}
	mcp, bad, text := c.tool("history_bars", map[string]any{"limit": 1200, "interval": "1m", "end": end})
	if !bad || mcp["count"] != 1000.0 || !reflect.DeepEqual(mcp["error"], map[string]any{"code": got.Error.Code, "message": got.Error.Message, "upstreamStatus": 429.0, "retryAfterMs": 60000.0}) {
		t.Fatalf("partial MCP/HTTP parity: %v %s", mcp, text)
	}
}

func TestAPIToolsRequestErrorsAndGuard(t *testing.T) {
	_, _, _, base := drawingTestApp(t)
	for i, tc := range []struct {
		method, path, raw, contentType, origin, site, host string
		status                                             int
	}{
		{method: http.MethodPost, path: "/api/tools/missing", raw: `{}`, contentType: "application/json", status: 404},
		{method: http.MethodGet, path: "/api/tools/missing", status: 404},
		{method: http.MethodGet, path: "/api/tools/chart_state", status: 405},
		{method: http.MethodPost, path: "/api/tools", raw: `{}`, contentType: "application/json", status: 405},
		{method: http.MethodPost, path: "/api/tools/chart_update", raw: `{}`, contentType: "application/json", status: 400},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{bad`, contentType: "application/json", status: 400},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{} {}`, contentType: "application/json", status: 400},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{}`, status: 415},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{}`, contentType: "text/plain", status: 415},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{"text":"` + strings.Repeat("x", 1<<20) + `"}`, contentType: "application/json", status: 413},
		{method: http.MethodPost, path: "/api/tools/chart_state", raw: `{}` + strings.Repeat(" ", 1<<20), contentType: "application/json", status: 413},
		{method: http.MethodGet, path: "/api/tools", origin: "https://other.example", status: 403},
		{method: http.MethodPost, path: "/api/tools/notes_create", raw: `{"text":"blocked"}`, contentType: "application/json", site: "cross-site", status: 403},
		{method: http.MethodGet, path: "/api/tools", host: "other.example", status: 403},
	} {
		t.Run(fmt.Sprintf("%d %s %s", i, tc.method, tc.path), func(t *testing.T) {
			req, err := http.NewRequest(tc.method, base+tc.path, strings.NewReader(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			if tc.host != "" {
				req.Host = tc.host
			}
			res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var out map[string]string
			if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != tc.status || out["error"] == "" {
				t.Fatalf("status=%d want=%d body=%v decode=%v", res.StatusCode, tc.status, out, err)
			}
		})
	}
}

func TestAPIToolsChartNotesAlertsAndExport(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	c := &mcpClient{t: t, url: base + "/mcp"}
	onMain(func() {
		a.addIndicator(&indKinds[0])
		k, _ := kindOf("RSI")
		if k == nil {
			k, _ = kindOf("rsi")
		}
		if k == nil {
			t.Fatal("missing RSI kind")
		}
		a.addIndicator(k)
		a.setLayout("2h")
		a.on(a.cells[1], func() { a.open("ETHUSDT", "4h") })
		tt.Frame()
		tt.Frame()
	})
	list := agentJSON(t, base, "", http.MethodPost, "/api/tools/chart_list", `{}`)
	charts := list["charts"].([]any)
	if len(charts) < 2 {
		t.Fatalf("missing charts: %v", list)
	}
	first, second := charts[0].(map[string]any), charts[1].(map[string]any)
	if first["id"] != 1.0 || first["active"] != true || second["id"] != 2.0 || second["symbol"] != "ETHUSDT" || second["active"] != false {
		t.Fatalf("chart identities: %v", list)
	}
	inds := first["indicators"].([]any)
	if len(inds) != 2 || inds[0].(map[string]any)["pane"] != 0.0 || inds[1].(map[string]any)["pane"] != inds[1].(map[string]any)["id"] {
		t.Fatalf("indicator instances/panes: %v", inds)
	}
	if mcpList, bad, text := c.tool("chart_list", nil); bad || !reflect.DeepEqual(list, mcpList) {
		t.Fatalf("chart_list parity: %v %s", mcpList, text)
	}
	created := agentJSON(t, base, "", http.MethodPost, "/api/tools/notes_create", `{"text":"Transport note"}`)
	if created["ok"] != true || created["note"].(map[string]any)["author"] != "agent" {
		t.Fatalf("note create: %v", created)
	}
	if _, bad, text := c.tool("notes_create", map[string]any{"symbol": "ETHUSDT", "text": "Other market"}); bad {
		t.Fatal(text)
	}
	notes := agentJSON(t, base, "", http.MethodPost, "/api/tools/notes_list", `{"symbol":"*"}`)
	legacy := agentJSON(t, base, "", http.MethodGet, "/api/notes?symbol=*", "")
	if !reflect.DeepEqual(notes, legacy) || len(notes["notes"].([]any)) != 2 {
		t.Fatalf("notes REST parity: %v %v", notes, legacy)
	}
	onMain(func() {
		a.openNotes()
		tt.Frame()
		tt.Frame()
		if !tt.HasText("Transport note") || !tt.HasText("AI") {
			t.Error("agent note/AI badge missing from UI")
		}
		a.notesOpen = false
	})
	alert := agentJSON(t, base, "", http.MethodPost, "/api/tools/alert_create", `{"price":85000,"once":false}`)
	if alert["ok"] != true || alert["symbol"] != "BTCUSDT" || alert["cond"] != "cross" {
		t.Fatalf("alert create: %v", alert)
	}
	saved := loadSettings(a.file)
	if len(saved.Alerts) != 1 || saved.Alerts[0].Once || saved.Alerts[0].Price != 85000 || len(saved.Notes["BTCUSDT"]) != 1 {
		t.Fatalf("service mutations did not persist: alerts=%v notes=%v", saved.Alerts, saved.Notes)
	}
	export := agentJSON(t, base, "", http.MethodPost, "/api/tools/chart_export", `{}`)
	status, header, csv := agentHTTP(t, base, "", http.MethodGet, "/api/export.csv", "")
	if status != 200 || header.Get("Content-Type") != "text/csv; charset=utf-8" || export["data"] != string(csv) || export["filename"] != "BTCUSDT-1h.csv" || export["mimeType"] != "text/csv" {
		t.Fatalf("CSV parity: %v status=%d headers=%v", export, status, header)
	}
	if mcpExport, bad, text := c.tool("chart_export", nil); bad || !reflect.DeepEqual(export, mcpExport) {
		t.Fatalf("MCP CSV parity: %v %s", mcpExport, text)
	}
	updated := agentJSON(t, base, "", http.MethodPost, "/api/tools/chart_update", `{"symbol":"ETHUSDT.P","interval":"15s"}`)
	if updated["ok"] != true || updated["symbol"] != "ETHUSDT.P" || updated["interval"] != "1m" {
		t.Fatalf("actual chart interval fallback: %v", updated)
	}
	if result, bad, text := c.tool("chart_update", map[string]any{"symbol": "BTCUSDT", "interval": "1h"}); bad || result["symbol"] != "BTCUSDT" || result["interval"] != "1h" {
		t.Fatalf("MCP chart update: %v %s", result, text)
	}
}

func TestAPIToolsSnapshotImageAndLegacyPNG(t *testing.T) {
	_, tt, onMain, base := drawingTestApp(t)
	onMain(func() { tt.Frame() })
	snapshot := agentJSON(t, base, "", http.MethodPost, "/api/tools/chart_snapshot", `{}`)
	data, err := base64.StdEncoding.DecodeString(snapshot["data"].(string))
	if err != nil || snapshot["mimeType"] != "image/png" {
		t.Fatalf("snapshot: MIME=%v decode=%v", snapshot["mimeType"], err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	status, header, legacy := agentHTTP(t, base, "", http.MethodGet, "/api/snapshot.png", "")
	if status != 200 || header.Get("Content-Type") != "image/png" || !bytes.Equal(data, legacy) {
		t.Fatal("legacy PNG differs from generic snapshot")
	}
	c := &mcpClient{t: t, url: base + "/mcp"}
	result := c.call("tools/call", map[string]any{"name": "chart_snapshot", "arguments": map[string]any{}})
	if !reflect.DeepEqual(snapshot, result["structuredContent"]) || result["isError"] == true {
		t.Fatal("MCP structured snapshot differs")
	}
	found := false
	for _, block := range result["content"].([]any) {
		content := block.(map[string]any)
		if content["type"] == "image" {
			found = content["mimeType"] == "image/png" && content["data"] == snapshot["data"]
		}
	}
	if !found {
		t.Fatal("MCP snapshot has no matching image content")
	}
}

func TestAPIPineNeedsKey(t *testing.T) {
	a, dir := customApp(t)
	const name = "HTTP read"
	file := filepath.Join(dir, name+".pine")
	write(t, file, aiBefore)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.set.AIScripts = true
	c, _ := serveScripts(t, a)
	base := strings.TrimSuffix(c.url, "/mcp")
	body := func(checkOnly bool) string {
		raw, _ := json.Marshal(map[string]any{"name": name, "source": aiAfter, "check_only": checkOnly})
		return string(raw)
	}
	for _, key := range []string{"", "wrong-key"} {
		for _, r := range []struct{ method, path, raw string }{
			{http.MethodGet, "/api/pine", ""},
			{http.MethodGet, "/api/pine?name=" + url.QueryEscape(name), ""},
			{http.MethodPost, "/api/tools/pine_read", `{"name":"HTTP read"}`},
			{http.MethodPost, "/api/pine", body(false)},
			{http.MethodPost, "/api/tools/pine_write", body(false)},
			{http.MethodPost, "/api/tools/pine_write", body(true)},
		} {
			status, _, data := agentHTTP(t, base, key, r.method, r.path, r.raw)
			if status != http.StatusUnauthorized || !strings.Contains(string(data), "valid OpenBar key") || strings.Contains(string(data), "plot(") {
				t.Errorf("key %q, %s %s: %d %s", key, r.method, r.path, status, data)
			}
		}
	}
	if readFile(t, file) != aiBefore {
		t.Fatal("a client without the key changed the script")
	}
	if got := agentJSON(t, base, "", http.MethodPost, "/api/tools/chart_state", "{}"); got["symbol"] == nil {
		t.Fatalf("a chart tool asked for the key: %v", got)
	}
	for _, args := range []string{`{}`, `{"name":"HTTP read"}`} {
		path := "/api/pine"
		if args != `{}` {
			path += "?name=" + url.QueryEscape(name)
		}
		alias := agentJSON(t, base, c.key, http.MethodGet, path, "")
		generic := agentJSON(t, base, c.key, http.MethodPost, "/api/tools/pine_read", args)
		mcp, bad, text := c.tool("pine_read", json.RawMessage(args))
		if bad || !reflect.DeepEqual(alias, generic) || !reflect.DeepEqual(alias, mcp) {
			t.Fatalf("reads differ: %v %v %v %s", alias, generic, mcp, text)
		}
	}
}

func TestAPIPineAliasesGatesBackupsAndLocks(t *testing.T) {
	for _, route := range []string{"/api/pine", "/api/tools/pine_write"} {
		t.Run(route, func(t *testing.T) {
			a, dir := customApp(t)
			a.file = filepath.Join(t.TempDir(), "settings.json")
			c, onMain := serveScripts(t, a)
			key := c.key
			base := strings.TrimSuffix(c.url, "/mcp")
			onMain(func() { newTester(a, true) })
			const name = "HTTP Pine"
			file := filepath.Join(dir, name+".pine")
			writeArgs := func(src string, checkOnly bool) string {
				data, err := json.Marshal(map[string]any{"name": name, "source": src, "check_only": checkOnly})
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			status, _, data := agentHTTP(t, base, key, http.MethodPost, route, writeArgs(aiBefore, false))
			if status != http.StatusBadRequest || !strings.Contains(string(data), "not allowed AI") || strings.Contains(string(data), "valid OpenBar key") {
				t.Fatalf("Pine permission gate: %d %s", status, data)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("refused Pine write created a file")
			}
			checked := agentJSON(t, base, key, http.MethodPost, route, writeArgs(aiBefore, true))
			if checked["saved"] != false || checked["title"] != "AI 线" {
				t.Fatalf("check_only: %v", checked)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("check_only created a file")
			}
			onMain(func() {
				a.set.AIScripts = true
				a.editing = true
				a.aiScriptsBefore = false
			})
			status, _, data = agentHTTP(t, base, key, http.MethodPost, route, writeArgs(aiBefore, false))
			if status != http.StatusBadRequest || !strings.Contains(string(data), "not allowed AI") {
				t.Fatalf("unconfirmed Pine permission: %d %s", status, data)
			}
			onMain(func() { a.editing = false })
			created := agentJSON(t, base, key, http.MethodPost, route, writeArgs(aiBefore, false))
			if created["saved"] != true || created["onActiveChart"] != true || readFile(t, file) != aiBefore {
				t.Fatalf("Pine create: %v", created)
			}
			path := "/api/pine?name=" + url.QueryEscape(name)
			read := agentJSON(t, base, key, http.MethodGet, path, "")
			if mcpRead, bad, text := c.tool("pine_read", map[string]any{"name": name}); bad || !reflect.DeepEqual(read, mcpRead) {
				t.Fatalf("Pine read alias parity: %v %s", mcpRead, text)
			}
			if generic := agentJSON(t, base, key, http.MethodPost, "/api/tools/pine_read", `{"name":"HTTP Pine"}`); !reflect.DeepEqual(read, generic) {
				t.Fatal("Pine generic/alias read differs")
			}
			changed := agentJSON(t, base, key, http.MethodPost, route, writeArgs(aiAfter, false))
			backup, _ := changed["backup"].(string)
			if changed["saved"] != true || backup == "" || readFile(t, file) != aiAfter || readFile(t, filepath.Join(dir, filepath.FromSlash(backup))) != aiBefore {
				t.Fatalf("Pine replacement/backup: %v", changed)
			}
			assertBackup := func() {
				t.Helper()
				entries, err := os.ReadDir(filepath.Join(dir, backupDir))
				if err != nil || len(entries) != 1 || readFile(t, filepath.Join(dir, filepath.FromSlash(backup))) != aiBefore {
					t.Fatalf("refused/check_only write changed backups: %v %v", entries, err)
				}
			}
			status, _, data = agentHTTP(t, base, key, http.MethodPost, route, writeArgs("//@version=6\nindicator(\"Broken\")\nplot(clsoe)\n", false))
			if status != http.StatusBadRequest || !strings.Contains(string(data), "Line 3") || readFile(t, file) != aiAfter {
				t.Fatalf("Pine compile guard: %d %s", status, data)
			}
			assertBackup()
			onMain(func() { a.openEditor("pine:"+name, aiAfter) })
			status, _, data = agentHTTP(t, base, key, http.MethodPost, route, writeArgs(aiBefore, false))
			if status != http.StatusBadRequest || !strings.Contains(string(data), "editor") || readFile(t, file) != aiAfter {
				t.Fatalf("Pine editor lock: %d %s", status, data)
			}
			assertBackup()
			checked = agentJSON(t, base, key, http.MethodPost, route, writeArgs(aiBefore, true))
			if checked["saved"] != false || readFile(t, file) != aiAfter {
				t.Fatal("check_only changed a script open in the editor")
			}
			onMain(func() {
				a.ed = nil
				a.set.AIScripts = false
			})
			checked = agentJSON(t, base, key, http.MethodPost, route, writeArgs(aiBefore, true))
			if checked["saved"] != false || readFile(t, file) != aiAfter {
				t.Fatal("check_only replaced the existing Pine source")
			}
			assertBackup()
		})
	}
}

func TestAPIToolsAllRegisteredRoutesAndCancellation(t *testing.T) {
	a := testApp()
	newTester(a, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tool := range mcpTools {
		req := httptest.NewRequest(http.MethodPost, "/api/tools/"+tool.Name, strings.NewReader(`{}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.handleAPITools(w, req)
		if status := w.Code; status != 200 && status != 400 {
			t.Errorf("registered tool %s returned %d instead of a service result/error", tool.Name, status)
		}
	}
	onMainCalls := 0
	a.post = func(func()) { onMainCalls++ }
	for _, name := range []string{"chart_update", "alert_create", "notes_create"} {
		raw := map[string]string{"chart_update": `{"symbol":"ETHUSDT"}`, "alert_create": `{"price":123}`, "notes_create": `{"text":"canceled"}`}[name]
		req := httptest.NewRequest(http.MethodPost, "/api/tools/"+name, strings.NewReader(raw)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.handleAPITools(w, req)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "context canceled") {
			t.Errorf("%s cancellation: %d %s", name, w.Code, w.Body.String())
		}
	}
	if onMainCalls != 0 || len(a.set.Notes["BTCUSDT"]) != 0 || len(a.set.Alerts) != 0 || a.symbol != "BTCUSDT" {
		t.Fatal("canceled requests posted or mutated application state")
	}
}
