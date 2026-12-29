package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDrawingTargetResolutionAndIsolation(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var original *cell
			onMain(func() {
				original = a.cell
				peer := newCell(original.saved(), a.set.Chart)
				peer.symbol, peer.bars, peer.loading = "ETHUSDT", fakeBars(80, 3_600_000), false
				a.cells = append(a.cells, peer)
				a.active = 1
				a.cell = original
			})
			call := func(name, raw string, dst any) {
				t.Helper()
				if err := drawingOperationCall(t, base, transport, "drawing_"+name, raw, dst); err != "" {
					t.Fatal(err)
				}
			}
			var active, targeted apiDrawingResult
			call("create", `{"kind":"hline","points":[{"price":80000}]}`, &active)
			call("create", `{"symbol":"BTCUSDT","kind":"hline","points":[{"price":81000}]}`, &targeted)
			if active.Symbol != "ETHUSDT" || targeted.Symbol != "BTCUSDT" {
				t.Fatalf("active/target: %+v %+v", active, targeted)
			}
			var out apiDrawingOperationResult
			call("update", fmt.Sprintf(`{"chartId":1,"symbol":"BTCUSDT","id":%d,"text":"target"}`, targeted.ID), &out)
			if out.Symbol != "BTCUSDT" || out.ChartID != 1 || out.Drawing == nil || out.Drawing.Style["text"] != "target" {
				t.Fatalf("target update: %+v", out)
			}
			call("select", fmt.Sprintf(`{"chartId":1,"id":%d}`, targeted.ID), &out)
			onMain(func() {
				if a.active != 1 || a.cell != original || original.sel != targeted.ID || a.cells[1].sel != 0 {
					t.Error("target operation changed active/caller/other selection")
				}
			})
			call("undo", `{"chartId":1}`, &out)
			call("redo", `{"symbol":"BTCUSDT"}`, &out)
			var list apiDrawingList
			call("list", `{"chartId":1}`, &list)
			if list.Total != 1 || list.Symbol != "BTCUSDT" || list.Drawings[0].Style["text"] != "target" {
				t.Fatalf("target list: %+v", list)
			}
			call("list", `{}`, &list)
			if list.Total != 1 || list.Symbol != "ETHUSDT" || list.Drawings[0].ID != active.ID {
				t.Fatalf("active list: %+v", list)
			}
			var before string
			onMain(func() { before = drawingMutationSnapshot(a) })
			disk, _ := os.ReadFile(a.file)
			for _, raw := range []string{
				fmt.Sprintf(`{"chartId":2,"symbol":"BTCUSDT","id":%d}`, targeted.ID),
				fmt.Sprintf(`{"chartId":99,"id":%d}`, targeted.ID),
				fmt.Sprintf(`{"symbol":"UNOPENED","id":%d}`, targeted.ID),
				fmt.Sprintf(`{"chartId":2,"id":%d}`, targeted.ID),
			} {
				if err := drawingOperationCall(t, base, transport, "drawing_delete", raw, nil); err == "" {
					t.Errorf("accepted mismatched target: %s", raw)
				}
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("bad target mutated drawings")
				}
			})
			if after, _ := os.ReadFile(a.file); !bytes.Equal(disk, after) {
				t.Error("bad target saved settings")
			}
			onMain(func() {
				peer := newCell(original.saved(), a.set.Chart)
				peer.symbol, peer.bars, peer.loading = "BTCUSDT", fakeBars(80, 3_600_000), false
				a.cells = append(a.cells, peer)
			})
			if err := drawingOperationCall(t, base, transport, "drawing_list", `{"symbol":"BTCUSDT"}`, nil); err == "" {
				t.Fatal("ambiguous symbol accepted")
			}
			onMain(func() { a.active = 0 })
			call("list", `{"symbol":"BTCUSDT"}`, &list)
			if list.ChartID != 1 {
				t.Fatal("matching active chart not preferred")
			}
			call("clear", `{"chartId":1}`, &out)
			onMain(func() {
				tt.Frame()
				if len(a.set.Drawings["BTCUSDT"]) != 0 || len(a.set.Drawings["ETHUSDT"]) != 1 || original.sel != 0 {
					t.Error("target clear affected other symbol or kept selection")
				}
			})
		})
	}
}

func TestDrawingExactPaneCreationAndFiltering(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var firstID, secondID int64
			var price float64
			var empty []byte
			onMain(func() {
				k, _ := kindOf("rsi")
				a.addIndicator(k)
				a.addIndicator(k)
				a.publishUI()
				tt.Frame()
				tt.Frame()
				firstID, secondID = a.indicators[0].ID, a.indicators[1].ID
				m := paneM(t, a, 1)
				price = (m.sc.lo + m.sc.hi) / 2
				empty = bytes.Clone(tt.Image().Pix)
			})
			var created apiDrawingResult
			raw := fmt.Sprintf(`{"kind":"hline","pane":"rsi","paneId":%d,"points":[{"price":%g}]}`, secondID, price)
			if err := drawingOperationCall(t, base, transport, "drawing_create", raw, &created); err != "" {
				t.Fatal(err)
			}
			if created.Drawing.Pane != "rsi" || created.Drawing.PaneID != secondID || !created.Drawing.EffectiveVisible {
				t.Fatalf("exact pane: %+v", created.Drawing)
			}
			onMain(func() {
				a.chartEl.Repaint()
				tt.Frame()
				tt.Frame()
				if bytes.Equal(empty, tt.Image().Pix) {
					t.Error("API pane drawing did not paint")
				}
				if pane, ok := a.paneOf(a.drawingByID(created.ID)); !ok || pane != secondID {
					t.Error("drawing used wrong RSI pane")
				}
			})
			var list apiDrawingList
			if err := drawingOperationCall(t, base, transport, "drawing_list", fmt.Sprintf(`{"paneId":%d}`, secondID), &list); err != "" {
				t.Fatal(err)
			}
			if list.Total != 1 || len(list.Drawings) != 1 || !reflect.DeepEqual(created.Drawing, list.Drawings[0]) {
				t.Fatalf("pane create/list differ: %+v %+v", created.Drawing, list)
			}
			var out apiDrawingOperationResult
			if err := drawingOperationCall(t, base, transport, "drawing_copy", fmt.Sprintf(`{"id":%d}`, created.ID), &out); err != "" {
				t.Fatal(err)
			}
			if out.Drawing == nil || out.Drawing.PaneID != secondID {
				t.Fatalf("pane copy: %+v", out)
			}
			if err := drawingOperationCall(t, base, transport, "drawing_update", fmt.Sprintf(`{"id":%d,"paneId":%d}`, created.ID, firstID), &out); err != "" {
				t.Fatal(err)
			}
			if out.Drawing.PaneID != firstID {
				t.Fatal("update did not move to exact pane")
			}
			if err := drawingOperationCall(t, base, transport, "drawing_reorder", fmt.Sprintf(`{"id":%d,"move":"back"}`, created.ID), &out); err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				if a.drawingByID(list.Drawings[0].ID).Pane.ID != firstID {
					t.Error("reorder moved between panes")
				}
			})
			for _, invalid := range []string{
				`{"kind":"hline","pane":"rsi","points":[{"price":50}]}`,
				`{"kind":"hline","paneId":999,"points":[{"price":50}]}`,
				fmt.Sprintf(`{"kind":"hline","pane":"macd","paneId":%d,"points":[{"price":50}]}`, firstID),
				fmt.Sprintf(`{"kind":"avwap","paneId":%d,"points":[{"time":0}]}`, firstID),
			} {
				var before string
				onMain(func() { before = drawingMutationSnapshot(a) })
				if err := drawingOperationCall(t, base, transport, "drawing_create", invalid, nil); err == "" {
					t.Errorf("accepted invalid pane: %s", invalid)
				}
				onMain(func() {
					if before != drawingMutationSnapshot(a) {
						t.Error("invalid pane changed model")
					}
				})
			}
			if err := drawingOperationCall(t, base, transport, "drawing_update", fmt.Sprintf(`{"id":%d,"paneId":0}`, created.ID), &out); err != "" {
				t.Fatal(err)
			}
			if out.Drawing.Pane != "" || out.Drawing.PaneID != 0 {
				t.Fatal("zero paneId did not restore candles")
			}
		})
	}
}

func TestDrawingListPaginationEffectiveState(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			call := func(name, raw string, dst any) {
				t.Helper()
				if err := drawingOperationCall(t, base, transport, "drawing_"+name, raw, dst); err != "" {
					t.Fatal(err)
				}
			}
			var ids []int64
			for range 3 {
				var out apiDrawingResult
				call("create", `{"kind":"hline","points":[{"price":80000}]}`, &out)
				ids = append(ids, out.ID)
			}
			var list apiDrawingList
			call("list", `{"kind":"hline","paneId":0,"offset":1,"limit":1}`, &list)
			if list.Total != 3 || len(list.Drawings) != 1 || list.Drawings[0].ID != ids[1] {
				t.Fatalf("pagination: %+v", list)
			}
			var httpList apiDrawingList
			if code := drawingHTTP(t, base, "GET", "/api/drawing?kind=hline&paneId=0&offset=1&limit=1", "", &httpList); code != 200 || !reflect.DeepEqual(list, httpList) {
				t.Fatalf("GET list parity: %d %+v %+v", code, httpList, list)
			}
			call("list", `{"offset":99}`, &list)
			if list.Total != 3 || list.Drawings == nil || len(list.Drawings) != 0 {
				t.Fatalf("empty page: %+v", list)
			}
			var out apiDrawingOperationResult
			call("select", fmt.Sprintf(`{"id":%d}`, ids[0]), &out)
			call("state", `{"hidden":true,"locked":true}`, &out)
			if !out.State.Hidden || !out.State.Locked || out.State.SelectedID != 0 {
				t.Fatalf("global state: %+v", out)
			}
			call("list", `{}`, &list)
			for _, d := range list.Drawings {
				if d.EffectiveVisible || !d.EffectiveLocked || d.Selected || d.Style["hidden"] != false || d.Style["locked"] != false {
					t.Errorf("effective global state: %+v", d)
				}
			}
			call("state", `{"hidden":false,"locked":false}`, &out)
			call("select", fmt.Sprintf(`{"id":%d}`, ids[0]), &out)
			call("update", fmt.Sprintf(`{"id":%d,"style":{"hideOn":["1h"]}}`, ids[0]), &out)
			if out.State.SelectedID != 0 || out.Drawing.EffectiveVisible {
				t.Fatal("interval hidden drawing retained selection")
			}
			call("list", fmt.Sprintf(`{"id":%d}`, ids[0]), &list)
			if list.Total != 1 || list.Drawings[0].EffectiveVisible {
				t.Fatal("interval visibility incorrect")
			}
			for _, query := range []string{"offset=-1", "limit=no", "chartId=999", "unknown=1", "limit=1&limit=2"} {
				if code := drawingHTTP(t, base, "GET", "/api/drawing?"+query, "", nil); code != 400 {
					t.Errorf("accepted invalid query %s (%d)", query, code)
				}
			}
			onMain(func() {
				tt.Frame()
				if a.sel != 0 {
					t.Error("hidden selected drawing retained in UI")
				}
			})
		})
	}
}

func TestDrawingUpdateCompletesDragSeparately(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var raw string
			onMain(func() {
				raw = drawingToolRequest(a, apiDrawingTool{Kind: "rect", Points: 2, MinPoints: 2, Anchors: drawingAnchors("rect", 2)})
			})
			created, message := drawingTestCreate(t, base, transport, raw)
			if message != "" {
				t.Fatal(message)
			}
			var original, moved []point
			var wx, wy float32
			onMain(func() {
				tt.Frame()
				d := a.drawingByID(created.ID)
				original = slices.Clone(d.Pts)
				x, y := grips(d)[len(grips(d))-1].xy(a.mapper(), d)
				wx, wy = win(a, x, y)
				tt.Press(testPoint(wx, wy), 0)
				tt.MoveTo(testPoint(wx-35, wy+25))
				if a.drag != dragDrawing {
					t.Fatal("did not reproduce drawing drag")
				}
				moved = slices.Clone(d.Pts)
			})
			var before string
			onMain(func() { before = drawingMutationSnapshot(a) })
			if err := drawingOperationCall(t, base, transport, "drawing_update", fmt.Sprintf(`{"id":%d,"style":{"width":5}}`, created.ID), nil); err == "" {
				t.Fatal("invalid update accepted during drag")
			}
			onMain(func() {
				if before != drawingMutationSnapshot(a) {
					t.Error("invalid update ended drag")
				}
			})
			var out apiDrawingOperationResult
			if err := drawingOperationCall(t, base, transport, "drawing_update", fmt.Sprintf(`{"id":%d,"text":"API edit"}`, created.ID), &out); err != "" {
				t.Fatal(err)
			}
			onMain(func() {
				if a.drag != dragNone || !slices.Equal(a.drawingByID(created.ID).Pts, moved) {
					t.Error("update lost moved points")
				}
				tt.MoveTo(testPoint(wx-55, wy+45))
				tt.Release(testPoint(wx-55, wy+45))
				tt.Frame()
				press(tt, ui.Cmd, ui.KeyZ)
				if d := a.drawingByID(created.ID); d.Text == "API edit" || !slices.Equal(d.Pts, moved) {
					t.Errorf("API undo: %+v", d)
				}
				press(tt, ui.Cmd, ui.KeyZ)
				if !slices.Equal(a.drawingByID(created.ID).Pts, original) {
					t.Error("drag lost separate undo")
				}
			})
			if saved := loadSettings(a.file).Drawings[created.Symbol]; len(saved) != 1 || !slices.Equal(saved[0].Pts, original) {
				t.Fatalf("drag undo not persisted: %+v", saved)
			}
		})
	}
}

func TestDrawingSelectSchemaAllowsNoArguments(t *testing.T) {
	schema := drawingOperationSchema("select")
	data, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	if _, required := schema["required"]; required || schema["properties"].(map[string]any)["id"].(map[string]any)["default"] != 0 {
		t.Fatalf("select schema disagrees with deselect: %s", data)
	}
}
