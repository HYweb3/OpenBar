package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func drawingTestApp(t *testing.T) (*application, *ui.Tester, func(func()), string) {
	t.Helper()
	a := testApp()
	a.set.Magnet = false
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	queue := make(chan func(), 64)
	stopped := make(chan struct{})
	a.post = func(f func()) { queue <- f }
	go func() {
		defer close(stopped)
		for f := range queue {
			f()
		}
	}()
	onMain := func(f func()) {
		t.Helper()
		if err := a.callMain(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	onMain(func() { a.save() })
	if err := a.startLocalAPIOn("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	base := "http://" + a.apiAddr
	t.Cleanup(func() {
		onMain(a.shutdown)
		close(queue)
		<-stopped
	})
	return a, tt, onMain, base
}

func drawingHTTP(t *testing.T, base, method, path, raw string, dst any) int {
	t.Helper()
	req, err := http.NewRequest(method, base+path, strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if dst != nil {
		if err := json.Unmarshal(data, dst); err != nil {
			t.Fatalf("%s %s: %s (%v)", method, path, data, err)
		}
	}
	return res.StatusCode
}

func drawingToolRequest(a *application, tool apiDrawingTool) string {
	n := tool.MinPoints
	if tool.Points <= 0 {
		n += 3
	}
	m := a.mapper()
	pts := make([]map[string]any, n)
	for i := range pts {
		p := m.snap(250+float32(i)*65, 220+float32(i%3)*45, magnet{})
		anchor := tool.Anchors[min(i, len(tool.Anchors)-1)]
		pts[i] = map[string]any{}
		if anchor.Time {
			pts[i]["time"] = p.T
		}
		if anchor.Price {
			pts[i]["price"] = p.P
		}
	}
	if tool.Kind == "long" || tool.Kind == "short" {
		e := pts[0]["price"].(float64)
		dir := 1.0
		if tool.Kind == "short" {
			dir = -1
		}
		pts[1]["price"], pts[2]["price"] = e+300*dir, e-150*dir
	}
	raw, _ := json.Marshal(map[string]any{"kind": tool.Kind, "points": pts, "text": "agent drawing"})
	return string(raw)
}

func verifyDrawingUI(t *testing.T, a *application, tt *ui.Tester, onMain func(func()), result apiDrawingResult) {
	t.Helper()
	var persisted drawing
	onMain(func() {
		persisted = cloneDrawing(drawings(a)[0])
		a.sel = 0
		a.publishUI()
		a.chartEl.Repaint()
		tt.Frame()
		tt.Frame()
		with := bytes.Clone(tt.Image().Pix)
		a.setDrawings(nil)
		a.chartEl.Repaint()
		tt.Frame()
		tt.Frame()
		if bytes.Equal(with, tt.Image().Pix) {
			t.Errorf("%s did not paint on the offscreen chart", result.Kind)
		}
		a.setDrawings([]drawing{persisted})
		a.sel = result.ID
		a.publishUI()
		a.chartEl.Repaint()
		tt.Frame()
		tt.Frame()
		click(t, tt, "画线设置")
		if !a.drawDialog {
			t.Errorf("%s did not open normal UI settings", result.Kind)
		}
		click(t, tt, "取消")
		click(t, tt, "锁定画线")
		if !drawings(a)[0].Locked {
			t.Errorf("%s did not accept normal UI editing", result.Kind)
		}
		press(tt, ui.Cmd, ui.KeyZ)
		if drawings(a)[0].Locked {
			t.Errorf("%s UI edit did not undo", result.Kind)
		}
		press(tt, ui.Cmd, ui.KeyZ)
		if len(drawings(a)) != 0 {
			t.Errorf("%s API creation did not undo", result.Kind)
		}
	})
	if saved := loadSettings(a.file); len(saved.Drawings[result.Symbol]) != 0 {
		t.Errorf("%s undo was not persisted", result.Kind)
	}
}

func TestAPIDrawingEveryTool(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	var catalog apiDrawingTools
	if code := drawingHTTP(t, base, "GET", "/api/drawing/tools", "", &catalog); code != 200 {
		t.Fatalf("catalog status %d", code)
	}
	if len(catalog.Tools) != len(drawTools) {
		t.Fatalf("catalog has %d tools, registry has %d", len(catalog.Tools), len(drawTools))
	}
	for _, tool := range catalog.Tools {
		t.Run(tool.Kind, func(t *testing.T) {
			var raw string
			onMain(func() { raw = drawingToolRequest(a, tool) })
			var result apiDrawingResult
			if code := drawingHTTP(t, base, "POST", "/api/drawing", raw, &result); code != 200 || !result.OK || result.ID <= 0 || result.Kind != tool.Kind {
				t.Fatalf("create %s: status %d, %+v", raw, code, result)
			}
			saved := loadSettings(a.file).Drawings[result.Symbol]
			if len(saved) != 1 || saved[0].Kind != tool.Kind || saved[0].ID != result.ID || saved[0].Text != "agent drawing" {
				t.Fatalf("not persisted: %+v", saved)
			}
			var list apiDrawingList
			if code := drawingHTTP(t, base, "GET", "/api/drawing", "", &list); code != 200 || list.Symbol != result.Symbol || len(list.Drawings) != 1 || !reflect.DeepEqual(list.Drawings[0], result.Drawing) {
				t.Fatalf("list differs from creation: %+v / %+v", list, result)
			}
			if isPosition(tool.Kind) && (saved[0].Pts[1].T != saved[0].Pts[0].T || saved[0].Pts[2].T != saved[0].Pts[0].T || saved[0].Pts[3].P != saved[0].Pts[0].P) {
				t.Fatalf("position was not normalized: %+v", saved[0].Pts)
			}
			verifyDrawingUI(t, a, tt, onMain, result)
		})
	}
}

func TestAPIDrawingStyleSchemaAndRoundtrip(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	var catalog apiDrawingTools
	drawingHTTP(t, base, "GET", "/api/drawing/tools", "", &catalog)
	props := catalog.StyleSchema["properties"].(map[string]any)
	typ := reflect.TypeFor[drawing]()
	wantFields := 0
	for i := range typ.NumField() {
		f := typ.Field(i)
		if f.Name == "ID" || f.Name == "Kind" || f.Name == "Pts" || f.Name == "Pane" {
			if _, ok := props[lowerDrawingKey(f.Name)]; ok {
				t.Errorf("identity/geometry field exposed: %s", f.Name)
			}
			continue
		}
		wantFields++
		if _, ok := props[lowerDrawingKey(f.Name)]; !ok {
			t.Errorf("persisted field missing: %s", f.Name)
		}
	}
	if len(props) != wantFields || props["color"].(map[string]any)["type"] != "string" || props["back"].(map[string]any)["type"] != "integer" {
		t.Fatalf("wrong schema: %+v", props)
	}
	levelProps := props["levels"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if len(levelProps) != 3 || levelProps["v"] == nil || levelProps["c"] == nil || levelProps["off"] == nil {
		t.Fatalf("wrong nested schema: %v", levelProps)
	}
	onMain(func() {
		d := builtinDrawing("fib")
		d.Width, d.Bold, d.ExtR, d.Opacity = 3, true, true, 0.4
		a.set.DrawDefaults = map[string]drawing{"fib": d}
	})
	create := func(style string) apiDrawingResult {
		t.Helper()
		var out apiDrawingResult
		raw := `{"kind":"fib","points":[{"time":1,"price":0},{"time":2,"price":-2}]` + style + `}`
		if code := drawingHTTP(t, base, "POST", "/api/drawing", raw, &out); code != 200 {
			t.Fatalf("style creation: %d %+v", code, out)
		}
		return out
	}
	d := create("").Drawing
	if d.Style["width"] != 3.0 || d.Style["bold"] != true || d.Style["extR"] != true || d.Style["opacity"] != 0.4 {
		t.Fatalf("defaults were lost: %v", d.Style)
	}
	style := `,"style":{"width":0,"bold":false,"extR":false,"opacity":0,"color":"","text":"","size":0,"account":0,"risk":0,"riskAmt":false,"points":true,"style":2,"back":2,"fill":"#11223344","mid":1,"labels":2,"stats":1,"startHead":1,"endHead":2,"color2":"#445566","border":true,"textColor":"#778899","italic":true,"textH":3,"textV":2,"levels":[{"v":-0.5,"c":"#123456","off":false}],"oneColor":true,"reverse":true,"levelText":2,"labelSide":1,"priceLevels":2,"timeLevels":1,"diagonals":2,"trend":1,"bandMult":0,"hideOn":["1m"],"locked":true,"hidden":true,"behind":true}`
	out := create(style)
	for _, k := range []string{"width", "opacity", "size", "account", "risk", "bandMult"} {
		if out.Drawing.Style[k] != 0.0 {
			t.Errorf("explicit zero lost for %s", k)
		}
	}
	if out.Drawing.Style["bold"] != false || out.Drawing.Style["extR"] != false || out.Drawing.Style["color"] != "" || out.Drawing.Style["text"] != "" {
		t.Fatalf("explicit false/empty values lost: %v", out.Drawing.Style)
	}
	saved := loadSettings(a.file).Drawings[out.Symbol][1]
	if saved.Width != 0 || saved.Bold || saved.ExtR || saved.Style != 2 || saved.Back != triOff || !saved.Locked || !saved.Hidden || !saved.Behind || !saved.Points || !saved.Border || !saved.Italic || len(saved.Levels) != 1 || saved.Levels[0].V != -0.5 || saved.Levels[0].Off || saved.Levels[0].C != hx("#123456") {
		t.Fatalf("style did not persist: %+v", saved)
	}
	var list apiDrawingList
	drawingHTTP(t, base, "GET", "/api/drawing", "", &list)
	if !reflect.DeepEqual(list.Drawings[1], out.Drawing) {
		t.Fatal("style changed on list roundtrip")
	}
	var override apiDrawingResult
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"text","points":[{"time":0,"price":0}],"style":{"text":"style","color":"#123456"},"text":"","color":""}`, &override)
	if override.Drawing.Style["text"] != "" || override.Drawing.Style["color"] != "" || *override.Drawing.Points[0].Time != 0 || *override.Drawing.Points[0].Price != 0 {
		t.Fatalf("top-level override or explicit coordinate zero lost: %+v", override)
	}
}

func invalidDrawingRequests() []string {
	out := []string{
		`null`, `[]`, `{}`, `{"kind":"unknown","points":[{"time":1,"price":1}]}`,
		`{"kind":"circle","price":123}`, `{"kind":"hline","points":null}`,
		`{"kind":"hline","points":[{}]}`, `{"kind":"vline","points":[{"price":1}]}`,
		`{"kind":"avwap","points":[{"price":1}]}`, `{"kind":"text","points":[{"price":1}]}`,
		`{"kind":"trend","points":[{"time":1,"price":1}]}`,
		`{"kind":"hline","points":[{"price":1},{"price":2}]}`,
		`{"kind":"long","points":[{"time":1,"price":1},{"price":2},{"price":0}]}`,
		`{"kind":"short","points":[{"time":1,"price":1},{"price":0},{"price":2},{}]}`,
		`{"kind":"brush","points":[{"time":1,"price":1}]}`,
		`{"kind":"path","points":[]}`, `{"kind":"hline","points":[null]}`,
		`{"kind":"hline","points":[{"price":"1"}]}`,
		`{"kind":"hline","points":[{"price":1e999}]}`,
		`{"kind":"hline","points":[{"price":1,"typo":2}]}`,
		`{"kind":"hline","points":[{"price":1,"time":null}]}`,
		`{"kind":"vline","points":[{"time":1,"price":null}]}`,
		`{"kind":"long","points":[{"time":1,"price":1},{"price":2,"time":null},{"price":0},{"time":2}]}`,
		`{"kind":"hline","points":[{"price":1}],"price":0}`,
		`{"kind":"hline","points":[{"price":1}],"time2":0}`,
		`{"kind":"hline","points":[{"price":1}],"Price":0}`,
		`{"Kind":"hline","points":[{"price":1}]}`,
		`{"kind":"hline","price":0}`, `{"kind":"trend","price":1,"price2":-1}`,
		`{"kind":"hline","price":1,"color":"red"}`, `{"kind":"hline","price":1,"text":null}`,
		`{"kind":"hline","price":1,"typo":0}`, `{"kind":"hline","price":1} {}`,
	}
	for _, style := range []string{
		`null`, `[]`, `{"id":1}`, `{"kind":"trend"}`, `{"pts":[]}`, `{"unknown":false}`,
		`{"width":null}`, `{"width":"2"}`, `{"width":-1}`, `{"width":5}`, `{"size":41}`,
		`{"width":1e999}`, `{"bold":null}`, `{"bold":0}`, `{"color":123}`, `{"color":"bad"}`,
		`{"style":3}`, `{"style":1.5}`, `{"back":3}`, `{"back":-1}`, `{"opacity":1.1}`,
		`{"account":-1}`, `{"account":1e13}`, `{"risk":101}`, `{"bandMult":4}`,
		`{"textH":4}`, `{"textV":-1}`, `{"levelText":3}`, `{"labelSide":2}`,
		`{"levels":[null]}`, `{"levels":[{"v":101}]}`, `{"levels":[{"v":1,"c":null}]}`,
		`{"levels":[{"v":1,"off":0}]}`, `{"levels":[{"v":1,"typo":0}]}`,
		`{"hideOn":[null]}`, `{"hideOn":[1]}`, `{"points":[]}`,
	} {
		out = append(out, `{"kind":"hline","points":[{"price":1}],"style":`+style+`}`)
	}
	return out
}

func drawingMutationSnapshot(a *application) string {
	b, _ := json.Marshal([]any{a.nextID, a.undo, a.redo, a.sel, a.lastEdit, a.set.Drawings, a.set.DrawDefaults,
		a.drag, a.creating, a.tool, a.handle, a.orig, a.dragBefore, a.stage,
		a.drawDialog, a.drawEditing, a.drawEdit, a.drawBefore, a.drawOpened})
	return string(b)
}

func TestAPIDrawingInvalidNoSideEffects(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	var before string
	onMain(func() { before = drawingMutationSnapshot(a) })
	disk, _ := os.ReadFile(a.file)
	for _, raw := range invalidDrawingRequests() {
		if code := drawingHTTP(t, base, "POST", "/api/drawing", raw, nil); code != 400 {
			t.Errorf("invalid request accepted (%d): %s", code, raw)
		}
	}
	pts := make([]map[string]any, maxDrawingPoints+1)
	for i := range pts {
		pts[i] = map[string]any{"time": 1, "price": 1}
	}
	raw, _ := json.Marshal(map[string]any{"kind": "brush", "points": pts})
	if code := drawingHTTP(t, base, "POST", "/api/drawing", string(raw), nil); code != 400 {
		t.Errorf("point cap accepted: %d", code)
	}
	if code := drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","price":1,"text":"`+strings.Repeat("x", 1<<20)+`"}`, nil); code != 400 {
		t.Errorf("body cap accepted: %d", code)
	}
	onMain(func() {
		if got := drawingMutationSnapshot(a); got != before {
			t.Errorf("invalid requests changed application: %s / %s", before, got)
		}
	})
	after, _ := os.ReadFile(a.file)
	if !bytes.Equal(disk, after) {
		t.Fatal("invalid requests saved settings")
	}
	for _, path := range []string{"/api/drawing", "/api/drawing/tools"} {
		if code := drawingHTTP(t, base, "DELETE", path, "", nil); code != 405 {
			t.Errorf("DELETE %s status %d", path, code)
		}
	}
}

func TestAPIDrawingLegacyTimes(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	for _, n := range []int{600, 5, 0} {
		onMain(func() { a.bars = a.bars[:n] })
		for _, kind := range []string{"hline", "text", "trend"} {
			var out apiDrawingResult
			raw := fmt.Sprintf(`{"kind":%q,"price":100,"price2":120,"text":" legacy ","color":"#ff9800"}`, kind)
			start := time.Now().UnixMilli()
			if code := drawingHTTP(t, base, "POST", "/api/drawing", raw, &out); code != 200 {
				t.Fatalf("legacy %s status %d", raw, code)
			}
			p := out.Drawing.Points
			onMain(func() {
				if n > 0 {
					want := a.bars[n-1].T
					if kind == "trend" {
						want = a.bars[max(0, n-20)].T
						if *p[1].Time != a.bars[n-1].T {
							t.Error("legacy trend end changed")
						}
					}
					if *p[0].Time != want {
						t.Errorf("legacy timestamp %d, want %d", *p[0].Time, want)
					}
				} else if kind == "trend" {
					if *p[1].Time < start || *p[0].Time != *p[1].Time-a.intervalMs()*10 {
						t.Error("empty-chart trend default changed")
					}
				} else if *p[0].Time < start {
					t.Error("empty-chart default changed")
				}
			})
			if out.Drawing.Style["text"] != "legacy" || out.Drawing.Style["color"] != "#ff9800" {
				t.Fatal("legacy text/color changed")
			}
		}
	}
	var explicit apiDrawingResult
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"trend","price":1,"price2":2,"time":123,"time2":456}`, &explicit)
	if *explicit.Drawing.Points[0].Time != 123 || *explicit.Drawing.Points[1].Time != 456 {
		t.Fatal("legacy explicit times changed")
	}
	onMain(func() {
		d := builtinDrawing("hline")
		d.Color = hx("#123456")
		a.set.DrawDefaults = map[string]drawing{"hline": d}
	})
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","price":1,"color":" "}`, &explicit)
	if explicit.Drawing.Style["color"] != "#123456" {
		t.Fatal("legacy empty color no longer preserves the tool default")
	}
}

func TestAPIDrawingOmittedCoordinatesGrips(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	for _, kind := range []string{"hline", "vline"} {
		var raw string
		var want point
		onMain(func() {
			bars, _ := a.displayBars()
			b := bars[len(bars)-1]
			want = point{b.T, b.C}
			if kind == "hline" {
				raw = fmt.Sprintf(`{"kind":"hline","points":[{"price":%g}]}`, b.C)
			} else {
				raw = fmt.Sprintf(`{"kind":"vline","points":[{"time":%d}]}`, b.T)
			}
		})
		var out apiDrawingResult
		if code := drawingHTTP(t, base, "POST", "/api/drawing", raw, &out); code != 200 {
			t.Fatalf("%s: %d", raw, code)
		}
		onMain(func() {
			tt.Frame()
			tt.Frame()
			d := a.drawingByID(out.ID)
			if d.Pts[0] != want {
				t.Errorf("%s anchor %+v, want %+v", kind, d.Pts[0], want)
			}
			m := a.mapper()
			x, y := grips(d)[0].xy(m, d)
			if x < 0 || x > a.plotW || y < 0 || y > a.plotH || a.gripAt(m, d, x, y) < 0 {
				t.Errorf("%s grip is not visible/selectable: %v,%v", kind, x, y)
			}
			wx, wy := win(a, x, y)
			tt.Advance(time.Second)
			tt.Press(testPoint(wx, wy), 0)
			tt.MoveTo(testPoint(wx-40, wy+30))
			tt.Release(testPoint(wx-40, wy+30))
			tt.Frame()
			if d.Pts[0] == want {
				t.Errorf("%s grip did not drag", kind)
			}
			press(tt, ui.Cmd, ui.KeyZ)
			if a.drawingByID(out.ID).Pts[0] != want {
				t.Errorf("%s grip edit did not undo", kind)
			}
			press(tt, ui.Cmd, ui.KeyZ)
		})
	}
	for _, raw := range []string{
		`{"kind":"hline","points":[{"price":0,"time":0}]}`,
		`{"kind":"vline","points":[{"time":0,"price":0}]}`,
	} {
		var out apiDrawingResult
		drawingHTTP(t, base, "POST", "/api/drawing", raw, &out)
		if *out.Drawing.Points[0].Time != 0 || *out.Drawing.Points[0].Price != 0 {
			t.Fatal("explicit zero was replaced by chart anchor")
		}
	}
}

func TestAPIDrawingReplayAVWAP(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	var future, cutoff int64
	onMain(func() {
		full := slices.Clone(a.bars)
		a.replay = replayState{active: true, full: full, cut: 300}
		a.bars = slices.Clone(full[:301])
		future, cutoff = full[599].T, full[300].T
		tt.Frame()
		tt.Frame()
	})
	var out apiDrawingResult
	if code := drawingHTTP(t, base, "POST", "/api/drawing", fmt.Sprintf(`{"kind":"avwap","points":[{"time":%d}]}`, future), &out); code != 200 {
		t.Fatalf("AVWAP status %d", code)
	}
	if *out.Drawing.Points[0].Time != cutoff {
		t.Fatalf("AVWAP snapped into future replay bars: %d, cutoff %d", *out.Drawing.Points[0].Time, cutoff)
	}
	onMain(func() {
		tt.Frame()
		d := a.drawingByID(out.ID)
		x, y, ok := avwapAnchorXY(a.mapper(), d)
		if !ok || a.gripAt(a.mapper(), d, x, y) < 0 || math.IsNaN(float64(y)) {
			t.Error("replay AVWAP has no selectable displayed grip")
		}
	})
	var legacy apiDrawingResult
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","price":100}`, &legacy)
	if *legacy.Drawing.Points[0].Time != cutoff {
		t.Fatal("legacy replay timestamp no longer uses a.bars")
	}
}

func TestAPIDrawingMainDispatchCancellation(t *testing.T) {
	a := testApp()
	t.Cleanup(a.shutdown)
	queue := make(chan func(), 8)
	a.post = func(f func()) { queue <- f }
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() {
		_, err := a.apiCreateDrawing(ctx, apiDrawingRequest{Kind: "hline", Points: json.RawMessage(`[{"price":100}]`)}, false)
		finished <- err
	}()
	f := <-queue
	before := drawingMutationSnapshot(a)
	cancel()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v", err)
	}
	f()
	if before != drawingMutationSnapshot(a) {
		t.Fatal("cancelled queued creation mutated app")
	}
	for _, run := range []func(context.Context) error{
		func(ctx context.Context) error { _, err := a.apiDrawingTools(ctx); return err },
		func(ctx context.Context) error { _, err := a.apiListDrawings(ctx); return err },
	} {
		if err := run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled read returned %v", err)
		}
	}
	if len(queue) != 0 {
		t.Fatal("pre-cancelled read dispatched work")
	}
	a.post = func(f func()) { f() }
	r := httptest.NewRequest("GET", "/api/drawing", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	a.handleAPIDrawing(w, r)
	if w.Code != 503 {
		t.Fatalf("cancelled HTTP status %d", w.Code)
	}
}

func drawingTestCreate(t *testing.T, base, transport, raw string) (apiDrawingResult, string) {
	t.Helper()
	if transport == "MCP" {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		c := &mcpClient{t: t, url: base + "/mcp"}
		res, bad, text := c.tool("drawing_create", args)
		if bad {
			return apiDrawingResult{}, text
		}
		data, _ := json.Marshal(res)
		var out apiDrawingResult
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out, ""
	}
	var out struct {
		apiDrawingResult
		Error string `json:"error"`
	}
	code := drawingHTTP(t, base, "POST", "/api/drawing", raw, &out)
	if code != 200 {
		return out.apiDrawingResult, out.Error
	}
	return out.apiDrawingResult, ""
}

func TestAPIDrawingCreationEndsOldDrag(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var raw string
			onMain(func() {
				raw = drawingToolRequest(a, apiDrawingTool{Kind: "rect", Points: 2, MinPoints: 2, Anchors: drawingAnchors("rect", 2)})
			})
			rect, err := drawingTestCreate(t, base, transport, raw)
			if err != "" {
				t.Fatal(err)
			}
			var original, moved []point
			var wx, wy float32
			onMain(func() {
				tt.Frame()
				tt.Frame()
				d := a.drawingByID(rect.ID)
				original = slices.Clone(d.Pts)
				x, y := grips(d)[len(grips(d))-1].xy(a.mapper(), d)
				wx, wy = win(a, x, y)
				tt.Advance(time.Second)
				tt.Press(testPoint(wx, wy), 0)
				tt.MoveTo(testPoint(wx-35, wy+25))
				if a.drag != dragDrawing || a.handle <= 0 || slices.Equal(d.Pts, original) {
					t.Error("did not reproduce rectangle handle drag")
				}
				moved = slices.Clone(d.Pts)
			})
			var before string
			onMain(func() { before = drawingMutationSnapshot(a) })
			if _, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":80000}],"style":{"width":5}}`); err == "" {
				t.Fatal("invalid request accepted during drag")
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("invalid request ended or changed old drag")
				}
			})
			line, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":80000}]}`)
			if err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				if a.drag != dragNone || a.sel != rect.ID || a.drawingByID(line.ID) == nil {
					t.Error("the new drawing did not end the drag, or took the selection")
				}
				tt.MoveTo(testPoint(wx-55, wy+45))
				tt.Release(testPoint(wx-55, wy+45))
				tt.Frame()
				if !slices.Equal(a.drawingByID(rect.ID).Pts, moved) {
					t.Error("old pointer move altered rectangle after API creation")
				}
				press(tt, ui.Cmd, ui.KeyZ)
				if len(drawings(a)) != 1 || !slices.Equal(a.drawingByID(rect.ID).Pts, moved) {
					t.Error("creation undo did not retain completed old drag")
				}
				press(tt, ui.Cmd, ui.KeyZ)
				if !slices.Equal(a.drawingByID(rect.ID).Pts, original) {
					t.Error("old drag lost its separate undo step")
				}
			})
			if saved := loadSettings(a.file).Drawings[rect.Symbol]; len(saved) != 1 || !slices.Equal(saved[0].Pts, original) {
				t.Fatal("drag undo was not persisted")
			}
		})
	}
}

// An agent draws beside the user: the tool in hand and what is half drawn
// with it stay, to be finished.
func TestAPIDrawingCreationKeepsDraft(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		for _, kind := range []string{"trend", "path", "brush"} {
			t.Run(transport+"/"+kind, func(t *testing.T) {
				a, tt, onMain, base := drawingTestApp(t)
				onMain(func() {
					a.pickTool(kind)
					if kind == "brush" {
						wx, wy := win(a, 250, 220)
						tt.Press(testPoint(wx, wy), 0)
						tt.MoveTo(testPoint(wx+30, wy+30))
					} else {
						clickPlot(tt, a, 250, 220)
						if kind == "path" {
							clickPlot(tt, a, 350, 300)
						}
					}
					if a.creating == nil {
						t.Error("did not create pending UI draft")
					}
				})
				if _, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":80000}]}`); err != "" {
					t.Fatal(err)
				}
				onMain(func() {
					if a.creating == nil || a.tool != kind {
						t.Fatal("API creation took the user's draft away")
					}
					switch kind {
					case "brush":
						wx, wy := win(a, 300, 300)
						tt.MoveTo(testPoint(wx, wy))
						tt.Release(testPoint(wx, wy))
					case "path":
						press(tt, 0, ui.KeyEnter)
					default:
						clickPlot(tt, a, 400, 320)
					}
					tt.Frame()
					if ds := drawings(a); len(ds) != 2 || ds[0].Kind != "hline" || ds[1].Kind != kind {
						t.Fatalf("after finishing the %s: %+v", kind, ds)
					}
					press(tt, ui.Cmd, ui.KeyZ)
					if ds := drawings(a); len(ds) != 1 || ds[0].Kind != "hline" {
						t.Errorf("undoing the %s left %+v", kind, ds)
					}
				})
			})
		}
	}
}

// Microseconds sent as milliseconds anchor a drawing some 50,000 years off:
// its dashes are drawn only where they show, and the chart goes on.
func TestAPIDrawingFarOffDashedLine(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	if _, err := drawingTestCreate(t, base, "MCP", `{"kind":"hray","points":[{"time":1700000000000000,"price":80000}],"style":{"style":1}}`); err != "" {
		t.Fatal(err)
	}
	onMain(func() {
		tt.Frame()
		if len(drawings(a)) != 1 {
			t.Errorf("drawings %+v", drawings(a))
		}
	})
}

func TestAPIDrawingSettingsTransaction(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			first, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":80000}]}`)
			if err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				a.sel = first.ID
				a.publishUI()
				tt.Frame()
				tt.Frame()
				click(t, tt, "画线设置")
				click(t, tt, "线宽 3")
			})
			var before string
			onMain(func() { before = drawingMutationSnapshot(a) })
			disk, _ := os.ReadFile(a.file)
			if _, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":81000}]}`); !strings.Contains(err, "drawing settings") {
				t.Fatalf("expected clear drawing transaction rejection, got %q", err)
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("rejected creation changed drawing transaction or ID/undo")
				}
			})
			if after, _ := os.ReadFile(a.file); !bytes.Equal(disk, after) {
				t.Fatal("rejected transaction creation saved settings")
			}
			onMain(func() {
				click(t, tt, "取消")
				if len(drawings(a)) != 1 || drawings(a)[0].ID != first.ID || drawings(a)[0].Width != 2 {
					t.Error("cancel did not preserve pre-dialog drawing")
				}
				a.openSettings()
				a.set.Chart.Scale = "log"
				tt.Frame()
				tt.Frame()
			})
			second, err := drawingTestCreate(t, base, transport, `{"kind":"hline","points":[{"price":81000}]}`)
			if err != "" {
				t.Fatalf("general settings incorrectly blocked creation: %s", err)
			}
			if saved := loadSettings(a.file); len(saved.Drawings[first.Symbol]) != 2 || saved.Chart.Scale == "log" {
				t.Fatal("general settings did not persist new drawing independently of chart preview")
			}
			onMain(func() {
				if !a.editing || !a.dialog {
					t.Error("creation closed general settings transaction")
				}
				a.closeSettings(false)
				tt.Frame()
				tt.Frame()
				if len(drawings(a)) != 2 || a.drawingByID(second.ID) == nil || a.set.Chart.Scale == "log" {
					t.Error("general settings cancel removed API drawing or committed preview")
				}
			})
			if saved := loadSettings(a.file).Drawings[first.Symbol]; len(saved) != 2 {
				t.Fatal("general settings cancel lost persisted drawing")
			}
		})
	}
}

// A drawing in an indicator's pane is listed as there, its prices being the
// indicator's values; one is made on the candles only.
func TestDrawingListTellsThePane(t *testing.T) {
	d := builtinDrawing("hline")
	d.Pts, d.Pane = []point{{T: 1, P: 65}}, paneRef{"rsi", 3}
	got := canonicalDrawing(d)
	if _, ok := got.Style["pane"]; ok || got.Pane != "rsi" {
		t.Fatalf("listed %+v", got)
	}
	if _, ok := drawingStyleSchema()["properties"].(map[string]any)["pane"]; ok {
		t.Fatal("pane offered as a style")
	}
}
