package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func drawingOperationCall(t *testing.T, base, transport, name, raw string, dst any) string {
	t.Helper()
	if transport == "MCP" {
		var args map[string]any
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		c := &mcpClient{t: t, url: base + "/mcp"}
		out, bad, message := c.tool(name, args)
		if bad {
			return message
		}
		data, _ := json.Marshal(out)
		if dst != nil {
			reflect.ValueOf(dst).Elem().SetZero()
			if err := json.Unmarshal(data, dst); err != nil {
				t.Fatal(err)
			}
		}
		return ""
	}
	var out json.RawMessage
	code := drawingHTTP(t, base, "POST", "/api/tools/"+name, raw, &out)
	if code != 200 {
		return string(out)
	}
	if dst != nil {
		reflect.ValueOf(dst).Elem().SetZero()
		if err := json.Unmarshal(out, dst); err != nil {
			t.Fatal(err)
		}
	}
	return ""
}

func TestDrawingOperationsCrossTransport(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			call := func(name, raw string, dst any) {
				t.Helper()
				if err := drawingOperationCall(t, base, transport, "drawing_"+name, raw, dst); err != "" {
					t.Fatal(err)
				}
			}
			var created apiDrawingResult
			call("create", `{"kind":"hline","points":[{"price":80000}],"text":"original"}`, &created)
			var defaults map[string]drawing
			onMain(func() { defaults = a.set.DrawDefaults })
			var out apiDrawingOperationResult
			call("update", fmt.Sprintf(`{"id":%d,"points":[{"price":81000}],"style":{"text":"updated","width":3,"color":"#123456"}}`, created.ID), &out)
			if out.Drawing == nil || out.Drawing.ID != created.ID || out.Drawing.Style["text"] != "updated" || *out.Drawing.Points[0].Price != 81000 {
				t.Fatalf("updated: %+v", out)
			}
			call("undo", `{}`, &out)
			if !out.State.CanRedo {
				t.Fatal("undo did not expose redo")
			}
			onMain(func() {
				if d := a.drawingByID(created.ID); d == nil || d.Text != "original" || d.Pts[0].P != 80000 {
					t.Errorf("undo: %+v", d)
				}
			})
			call("redo", `{}`, &out)
			call("select", fmt.Sprintf(`{"id":%d}`, created.ID), &out)
			if out.State.SelectedID != created.ID || out.Drawing == nil || !out.Drawing.Selected {
				t.Fatalf("select: %+v", out)
			}
			call("select", `{}`, &out)
			if out.State.SelectedID != 0 {
				t.Fatalf("no-args select did not deselect: %+v", out)
			}
			call("select", fmt.Sprintf(`{"id":%d}`, created.ID), &out)
			onMain(func() {
				tt.Frame()
				if d := a.selected(); d == nil || d.Text != "updated" {
					t.Errorf("UI selected: %+v", d)
				}
				if !reflect.DeepEqual(defaults, a.set.DrawDefaults) {
					t.Error("API update changed tool defaults")
				}
			})
			var before drawing
			var expected []point
			onMain(func() {
				before = cloneDrawing(*a.drawingByID(created.ID))
				m, ok := a.mapperOf(&before)
				if !ok {
					t.Fatal("offscreen mapper unavailable")
				}
				expected = m.move(before.Pts, 3, 16)
			})
			call("copy", fmt.Sprintf(`{"id":%d}`, created.ID), &out)
			copyID := out.ID
			if copyID == created.ID || copyID <= 0 || out.State.SelectedID != copyID || out.Drawing == nil {
				t.Fatalf("copy: %+v", out)
			}
			onMain(func() {
				cp := a.drawingByID(copyID)
				if cp == nil || cp.Locked || !slices.Equal(cp.Pts, expected) || cp.Text != before.Text {
					t.Errorf("native copy: %+v", cp)
				}
			})
			call("reorder", fmt.Sprintf(`{"id":%d,"move":"back"}`, copyID), &out)
			if out.Drawing == nil || out.Drawing.Style["behind"] != true {
				t.Fatalf("reorder: %+v", out)
			}
			call("undo", `{}`, &out)
			onMain(func() {
				if a.drawingByID(copyID).Behind {
					t.Error("order did not undo")
				}
			})
			call("delete", fmt.Sprintf(`{"id":%d}`, created.ID), &out)
			if out.Deleted != 1 {
				t.Fatalf("delete: %+v", out)
			}
			call("clear", `{}`, &out)
			if out.Deleted != 1 || out.State.SelectedID != 0 {
				t.Fatalf("clear: %+v", out)
			}
			onMain(func() {
				tt.Frame()
				if len(drawings(a)) != 0 || a.sel != 0 {
					t.Error("clear left drawing or selection")
				}
			})
			call("undo", `{}`, &out)
			if saved := loadSettings(a.file).Drawings[created.Symbol]; len(saved) != 1 || saved[0].ID != copyID || saved[0].Text != "updated" {
				t.Fatalf("clear undo not persisted: %+v", saved)
			}
		})
	}
}

func TestDrawingOperationsInvalidAtomicAndSettings(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var created apiDrawingResult
			if err := drawingOperationCall(t, base, transport, "drawing_create", `{"kind":"hline","points":[{"price":80000}]}`, &created); err != "" {
				t.Fatal(err)
			}
			var before string
			onMain(func() { before = drawingMutationSnapshot(a) })
			disk, _ := os.ReadFile(a.file)
			for _, invalid := range []struct{ op, raw string }{
				{"update", fmt.Sprintf(`{"id":%d,"kind":"trend","text":"bad"}`, created.ID)},
				{"update", fmt.Sprintf(`{"id":%d,"style":{"id":2}}`, created.ID)},
				{"update", fmt.Sprintf(`{"id":%d,"points":[{}]}`, created.ID)},
				{"update", fmt.Sprintf(`{"id":%d,"style":{"hideOn":["garbage"]}}`, created.ID)},
				{"update", fmt.Sprintf(`{"id":%d,"style":{"width":5}}`, created.ID)},
				{"update", fmt.Sprintf(`{"id":%d}`, created.ID)},
				{"delete", `{}`}, {"delete", `{"id":999999}`}, {"clear", `{"id":1}`},
				{"select", `{"id":0,"openSettings":true}`},
				{"reorder", fmt.Sprintf(`{"id":%d,"move":"invalid"}`, created.ID)},
				{"state", `{"hidden":null}`}, {"undo", `{"chartId":-1}`},
			} {
				if err := drawingOperationCall(t, base, transport, "drawing_"+invalid.op, invalid.raw, nil); err == "" {
					t.Errorf("accepted %s %s", invalid.op, invalid.raw)
				}
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("invalid operations changed model")
				}
			})
			if after, _ := os.ReadFile(a.file); !bytes.Equal(disk, after) {
				t.Error("invalid operations saved settings")
			}
			var out apiDrawingOperationResult
			if err := drawingOperationCall(t, base, transport, "drawing_select", fmt.Sprintf(`{"id":%d,"openSettings":true}`, created.ID), &out); err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				tt.Frame()
				if !a.drawEditing || !a.drawDialog || a.selected() == nil {
					t.Fatal("normal UI settings not opened")
				}
				before = drawingMutationSnapshot(a)
			})
			disk, _ = os.ReadFile(a.file)
			for _, op := range []string{"update", "delete", "clear", "undo", "redo", "copy", "select", "reorder", "state"} {
				raw := `{}`
				if slices.Contains([]string{"update", "delete", "copy", "select", "reorder"}, op) {
					raw = fmt.Sprintf(`{"id":%d}`, created.ID)
				}
				if op == "update" {
					raw = fmt.Sprintf(`{"id":%d,"text":"rejected"}`, created.ID)
				}
				if op == "reorder" {
					raw = fmt.Sprintf(`{"id":%d,"move":"back"}`, created.ID)
				}
				if op == "state" {
					raw = `{"hidden":true}`
				}
				if err := drawingOperationCall(t, base, transport, "drawing_"+op, raw, nil); !strings.Contains(err, "drawing settings") {
					t.Errorf("%s transaction: %s", op, err)
				}
			}
			if err := drawingOperationCall(t, base, transport, "drawing_state", `{}`, &out); err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("rejected operation changed settings transaction")
				}
				a.closeDrawing(false)
				tt.Frame()
			})
			if after, _ := os.ReadFile(a.file); !bytes.Equal(disk, after) {
				t.Error("settings transaction rejection saved data")
			}
		})
	}
}

func TestDrawingRESTOperations(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	var created apiDrawingResult
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","points":[{"price":80000}]}`, &created)
	for _, method := range []string{"PATCH", "PUT"} {
		var out apiDrawingOperationResult
		if code := drawingHTTP(t, base, method, "/api/drawing", fmt.Sprintf(`{"id":%d,"text":"%s"}`, created.ID, method), &out); code != 200 || out.Drawing == nil || out.Drawing.Style["text"] != method {
			t.Fatalf("%s update: %d %+v", method, code, out)
		}
	}
	for _, operation := range []string{"update", "select", "copy", "reorder", "delete", "undo", "redo", "state", "clear"} {
		raw := `{}`
		if slices.Contains([]string{"select", "copy", "reorder", "delete"}, operation) {
			raw = fmt.Sprintf(`{"id":%d}`, created.ID)
		}
		if operation == "reorder" {
			raw = fmt.Sprintf(`{"id":%d,"move":"front"}`, created.ID)
		}
		if operation == "update" {
			raw = fmt.Sprintf(`{"id":%d,"text":"REST update"}`, created.ID)
		}
		if code := drawingHTTP(t, base, "POST", "/api/drawing/"+operation, raw, nil); code != 200 {
			t.Fatalf("REST %s: %d", operation, code)
		}
	}
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","points":[{"price":80000}]}`, &created)
	if code := drawingHTTP(t, base, "DELETE", fmt.Sprintf("/api/drawing?id=%d", created.ID), "", nil); code != 200 {
		t.Fatalf("DELETE query: %d", code)
	}
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"hline","points":[{"price":80000}]}`, &created)
	if code := drawingHTTP(t, base, "DELETE", "/api/drawing", fmt.Sprintf(`{"id":%d}`, created.ID), nil); code != 200 {
		t.Fatalf("DELETE body: %d", code)
	}
	onMain(func() {
		tt.Frame()
		if len(drawings(a)) != 0 {
			t.Error("REST delete left drawings")
		}
	})
}

func TestDrawingOperationCancellation(t *testing.T) {
	a := testApp()
	t.Cleanup(a.shutdown)
	newTester(a, true).Frame()
	if _, err := mcpCreateDrawing(context.Background(), a, json.RawMessage(`{"kind":"hline","points":[{"price":80000}]}`)); err != nil {
		t.Fatal(err)
	}
	queue := make(chan func(), 1)
	a.post = func(f func()) { queue <- f }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := a.apiDrawingOperation(ctx, "clear", json.RawMessage(`{}`)); done <- err }()
	f := <-queue
	before := drawingMutationSnapshot(a)
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
	f()
	if before != drawingMutationSnapshot(a) {
		t.Error("cancelled operation mutated model")
	}
	a.post = func(f func()) { f() }
}

type drawingSettingsWindow struct {
	focused func()
	focuses int
}

func (w *drawingSettingsWindow) Focus() {
	w.focuses++
	w.focused()
}
func (w *drawingSettingsWindow) Destroy()        {}
func (w *drawingSettingsWindow) SetTitle(string) {}

func drawingSettingsWindows(t *testing.T) (*application, *ui.Tester, *ui.Tester, func(func()), string, *drawingSettingsWindow, int64, int64) {
	t.Helper()
	a, main, onMain, base := drawingTestApp(t)
	dispatch := a.post
	a.post = func(fn func()) {
		dispatch(func() { a.in(a.mainWindow(), fn); a.publishUI() })
	}
	var other *ui.Tester
	var targetID, peerID int64
	var targetOS *drawingSettingsWindow
	onMain(func() {
		target := a.mainWindow()
		targetOS = &drawingSettingsWindow{focused: func() { a.activate(target) }}
		target.os = targetOS
		c := newCell(chartSettings{Symbol: "ETHUSDT", Interval: "1h"}, a.set.Chart)
		c.bars, c.loading = fakeBars(600, 3_600_000), false
		peer := windowFrom(windowSettings{Key: "drawing-peer"}, []*cell{c})
		peer.os = &drawingSettingsWindow{focused: func() { a.activate(peer) }}
		a.windows = append(a.windows, peer)
		other = ui.NewTesterWith(func() { a.renderWindow(peer) }, 960, 640, ui.TesterOptions{Dark: true})
		other.Frame()
		other.Frame()
		for _, w := range []*chartWindow{target, peer} {
			a.in(w, func() {
				d := a.newDrawing("hline", a.newID(), 1)
				d.Pts[0] = point{T: a.bars[len(a.bars)-1].T, P: 80000}
				d.Text = a.symbol + " original"
				a.add(d)
				if w == target {
					targetID = d.ID
				} else {
					peerID = d.ID
				}
			})
		}
		peer.os.Focus()
		main.Frame()
		other.Frame()
	})
	t.Cleanup(func() { onMain(other.Close) })
	return a, main, other, onMain, base, targetOS, targetID, peerID
}

func TestDrawingOpenSettingsOwnsTargetWindow(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		for _, keep := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/keep=%t", transport, keep), func(t *testing.T) {
				a, main, other, onMain, base, targetOS, id, peerID := drawingSettingsWindows(t)
				var out apiDrawingOperationResult
				raw := fmt.Sprintf(`{"symbol":"BTCUSDT","id":%d,"openSettings":true}`, id)
				if err := drawingOperationCall(t, base, transport, "drawing_select", raw, &out); err != "" {
					t.Fatal(err)
				}
				var ready bool
				onMain(func() {
					ready = a.front == a.mainWindow() && targetOS.focuses == 1 && a.drawEditing && a.drawDialog && a.drawEdit == id
					main.Frame()
					other.Frame()
					main.Frame()
					ready = ready && main.HasText("确认") && !other.HasText("确认") && a.drawEditing
				})
				if !ready || out.Symbol != "BTCUSDT" || out.State.SelectedID != id {
					t.Fatalf("settings did not focus and stay in BTC window: %+v", out)
				}
				onMain(func() {
					click(t, main, "线宽 3")
					a.save()
				})
				preview := loadSettings(a.file)
				if ds := preview.Drawings["BTCUSDT"]; len(ds) != 1 || ds[0].ID != id || ds[0].Width != 2 {
					t.Fatalf("preview persisted target transaction: %+v", ds)
				}
				if ds := preview.Drawings["ETHUSDT"]; len(ds) != 1 || ds[0].ID != peerID || ds[0].Text != "ETHUSDT original" {
					t.Fatalf("preview saved wrong symbol: %+v", ds)
				}
				onMain(func() {
					button := "取消"
					if keep {
						button = "确认"
					}
					click(t, main, button)
					other.Frame()
					wantWidth, wantUndo := float64(2), 1
					if keep {
						wantWidth, wantUndo = 3, 2
					}
					if a.drawEditing || a.drawDialog || a.front != a.mainWindow() || a.drawingByID(id).Width != wantWidth || len(a.undo) != wantUndo {
						t.Errorf("target close keep=%t: drawing=%+v undo=%d", keep, a.drawingByID(id), len(a.undo))
					}
					peer := a.windows[1].cells[0]
					if peer.sel != peerID || len(peer.undo) != 1 {
						t.Error("target dialog changed ETH selection or undo")
					}
				})
				saved := loadSettings(a.file)
				wantWidth := float64(2)
				if keep {
					wantWidth = 3
				}
				if ds := saved.Drawings["BTCUSDT"]; len(ds) != 1 || ds[0].ID != id || ds[0].Width != wantWidth {
					t.Fatalf("target close not persisted: %+v", ds)
				}
				if ds := saved.Drawings["ETHUSDT"]; len(ds) != 1 || ds[0].ID != peerID || ds[0].Width != 2 {
					t.Fatalf("target close changed ETH: %+v", ds)
				}
			})
		}
	}
}

func TestDrawingOpenSettingsBlockedSwitchIsAtomic(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		for _, block := range []string{"dialog", "typing"} {
			t.Run(transport+"/"+block, func(t *testing.T) {
				a, _, _, onMain, base, targetOS, id, _ := drawingSettingsWindows(t)
				snapshot := func() string {
					peer := a.windows[1].cells[0]
					data, _ := json.Marshal([]any{drawingMutationSnapshot(a), a.front.key, a.mainWindow().active, a.windows[1].active, peer.sel, peer.creating, peer.drag, targetOS.focuses, a.dialog, a.tplNaming})
					return string(data)
				}
				var before string
				onMain(func() {
					a.dragBefore, a.orig = cloneDrawings(drawings(a)), slices.Clone(a.drawingByID(id).Pts)
					a.drawingByID(id).Pts[0].P++
					a.drag = dragDrawing
					peer := a.windows[1].cells[0]
					draft := builtinDrawing("trend")
					peer.creating, peer.drag = &draft, dragCreate
					if block == "dialog" {
						a.dialog = true
					} else {
						a.tplNaming = true
					}
					before = snapshot()
				})
				disk, _ := os.ReadFile(a.file)
				raw := fmt.Sprintf(`{"symbol":"BTCUSDT","id":%d,"openSettings":true}`, id)
				if err := drawingOperationCall(t, base, transport, "drawing_select", raw, nil); err == "" {
					t.Error("blocked switch returned success")
				}
				onMain(func() {
					if after := snapshot(); before != after {
						t.Errorf("blocked settings switch changed state:\nbefore %s\nafter %s", before, after)
					}
					a.dialog, a.tplNaming = false, false
				})
				if after, _ := os.ReadFile(a.file); !bytes.Equal(disk, after) {
					t.Error("blocked settings switch saved drag or drawing state")
				}
			})
		}
	}
}
