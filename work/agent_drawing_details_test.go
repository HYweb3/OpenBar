package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"candle/market"
)

func drawingDetailsClose(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.IsNaN(got) || math.IsInf(got, 0) || math.Abs(got-want) > 1e-10*max(1, math.Abs(want)) {
		t.Errorf("%s = %.15g, want %.15g", label, got, want)
	}
}

func drawingDetailsBars() []market.Bar {
	return []market.Bar{
		{T: 60000, O: 10, H: 10, L: 10, C: 10, V: 1},
		{T: 120000, O: 20, H: 20, L: 20, C: 20, V: 3},
		{T: 180000, O: 30, H: 30, L: 30, C: 30, V: 100},
	}
}

func TestDrawingDetailsPositionAndMeasurementMetrics(t *testing.T) {
	a, tt, onMain, _ := drawingTestApp(t)
	onMain(func() {
		a.interval, a.bars = "1m", drawingDetailsBars()
		tt.Frame()
		tt.Frame()
		for _, kind := range []string{"long", "short"} {
			d := drawing{Kind: kind, Account: 2000, Risk: 2, Pts: []point{{60000, 20}, {60000, 30}, {60000, 15}, {180000, 20}}}
			if kind == "short" {
				d.Pts[1].P, d.Pts[2].P = 10, 25
			}
			out := a.apiDrawingMetrics(&d)
			if out == nil || out.Position == nil {
				t.Fatalf("no %s position metrics", kind)
			}
			p := out.Position
			if p.Quantity == nil || p.RiskReward == nil || p.RewardMoney == nil || p.CurrentPrice == nil || p.CurrentPnL == nil {
				t.Fatalf("incomplete %s position: %+v", kind, p)
			}
			drawingDetailsClose(t, "risk money", p.RiskMoney, 40)
			drawingDetailsClose(t, "quantity", *p.Quantity, 8)
			drawingDetailsClose(t, "risk/reward", *p.RiskReward, 2)
			drawingDetailsClose(t, "reward money", *p.RewardMoney, 80)
			drawingDetailsClose(t, "current price", *p.CurrentPrice, 30)
			wantPnL := 80.0
			if kind == "short" {
				wantPnL = -80
			}
			drawingDetailsClose(t, "current pnl", *p.CurrentPnL, wantPnL)
			d.RiskAmt, d.Risk = true, 25
			drawingDetailsClose(t, "money risk quantity", *a.apiDrawingMetrics(&d).Position.Quantity, 5)
			d.Pts[2].P = d.Pts[0].P
			zero := a.apiDrawingMetrics(&d).Position
			if zero.Quantity != nil || zero.RiskReward != nil || zero.RewardMoney != nil || zero.CurrentPnL != nil || zero.CurrentPrice == nil {
				t.Fatalf("undefined position values must be omitted: %+v", zero)
			}
		}
		for _, kind := range []string{"trend", "ray", "range"} {
			d := drawing{Kind: kind, Pts: []point{{60000, 10}, {120000, 20}}}
			out := a.apiDrawingMetrics(&d)
			want := &apiDrawingMeasurementMetrics{PriceDelta: 10, PercentDelta: 100, Bars: 1, DurationMs: 60000, Volume: 4}
			if out == nil || !reflect.DeepEqual(out.Measurement, want) {
				t.Fatalf("%s measurement = %+v, want %+v", kind, out, want)
			}
			if kind != "range" {
				line := out.Line
				if line == nil || line.Time != 180000 || line.SlopePerBar == nil || line.SlopePerMs == nil || line.AngleDegrees == nil {
					t.Fatalf("line metrics = %+v", line)
				}
				drawingDetailsClose(t, "latest line value", line.Value, 30)
				drawingDetailsClose(t, "line slope per bar", *line.SlopePerBar, 10)
				drawingDetailsClose(t, "line slope per ms", *line.SlopePerMs, 10.0/60000)
				m := a.mapper()
				x0, y0 := m.xy(d.Pts[0])
				x1, y1 := m.xy(d.Pts[1])
				drawingDetailsClose(t, "UI trend angle", *line.AngleDegrees, -math.Atan2(float64(y1-y0), float64(x1-x0))*180/math.Pi)
			}
		}
		for _, kind := range []string{"hline", "hray"} {
			out := a.apiDrawingMetrics(&drawing{Kind: kind, Pts: []point{{60000, -5}}})
			if out.Line.Value != -5 || *out.Line.SlopePerBar != 0 || out.Line.Time != 180000 {
				t.Fatalf("horizontal line = %+v", out.Line)
			}
		}
		for _, kind := range []string{"trend", "ray", "range"} {
			d := drawing{Kind: kind, Pts: []point{{60000, -10}, {120000, -5}}}
			drawingDetailsClose(t, kind+" negative start percent", a.apiDrawingMetrics(&d).Measurement.PercentDelta, 50)
			d.Pts[0].P = 0
			drawingDetailsClose(t, kind+" zero start percent", a.apiDrawingMetrics(&d).Measurement.PercentDelta, 0)
		}
		if a.apiDrawingMetrics(nil) != nil || a.apiDrawingMetrics(&drawing{Kind: "rect", Pts: []point{{60000, 10}}}) != nil {
			t.Fatal("unsupported or empty drawings returned metrics")
		}
	})
}

func TestDrawingDetailsIndicatorPaneAngle(t *testing.T) {
	a, tt := paneApp(t, "rsi")
	t.Cleanup(a.shutdown)
	a.on(a.activeCell(), func() {
		m := paneM(t, a, 0)
		d := drawing{Kind: "trend", Pane: paneRef{"rsi", a.indicators[0].ID}, Pts: []point{{a.bars[500].T, 40}, {a.bars[550].T, 60}}}
		x0, y0 := m.xy(d.Pts[0])
		x1, y1 := m.xy(d.Pts[1])
		out := a.apiDrawingMetrics(&d)
		if out.Line == nil || out.Line.AngleDegrees == nil {
			t.Fatalf("missing pane angle: %+v", out)
		}
		drawingDetailsClose(t, "indicator pane angle", *out.Line.AngleDegrees, -math.Atan2(float64(y1-y0), float64(x1-x0))*180/math.Pi)
		if out.Measurement.Bars != 50 || out.Measurement.PriceDelta != 20 || out.Measurement.PercentDelta != 50 {
			t.Fatalf("pane measurement = %+v", out.Measurement)
		}
		tt.Frame()
	})
}

func TestDrawingDetailsLineValueAxisTransports(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			for _, tc := range []struct {
				name, scale    string
				from, to, want float64
			}{
				{"linear_positive", "", 100, 200, 300},
				{"log_positive", "log", 100, 200, 400},
				{"log_descending", "log", 100, 50, 25},
				{"linear_negative", "", -100, -200, -300},
				{"log_negative_clamped", "log", -100, -200, 1e-12},
			} {
				for _, kind := range []string{"ray", "trend"} {
					t.Run(tc.name+"/"+kind, func(t *testing.T) {
						onMain(func() {
							a.setDrawings(nil)
							a.interval, a.set.Chart.Scale = "1m", tc.scale
							a.bars = []market.Bar{
								{T: 60000, O: 100, H: 110, L: 90, C: 100, V: 1},
								{T: 120000, O: 200, H: 220, L: 180, C: 200, V: 1},
								{T: 180000, O: 400, H: 440, L: 360, C: 400, V: 1},
							}
							a.chartEl.Repaint()
							tt.Frame()
							tt.Frame()
							if a.mapper().ax.log != (tc.scale == "log") {
								t.Fatal("offscreen chart did not apply requested axis")
							}
						})
						raw := fmt.Sprintf(`{"kind":%q,"points":[{"time":60000,"price":%g},{"time":120000,"price":%g}]}`, kind, tc.from, tc.to)
						var created apiDrawingResult
						if !drawingDetailsToolCall(t, base, transport, "drawing_create", raw, &created) || created.Drawing.Metrics == nil || created.Drawing.Metrics.Line == nil {
							t.Fatalf("create line metrics: %+v", created)
						}
						line := created.Drawing.Metrics.Line
						drawingDetailsClose(t, "line.value", line.Value, tc.want)
						if math.Abs(tc.want) < 1e-10 {
							drawingDetailsClose(t, "line.value relative to log floor", line.Value/tc.want, 1)
						}
						if line.Time != 180000 || line.SlopePerBar == nil || line.SlopePerMs == nil {
							t.Fatalf("incomplete line metrics: %+v", line)
						}
						drawingDetailsClose(t, "raw price slope per bar", *line.SlopePerBar, tc.to-tc.from)
						drawingDetailsClose(t, "raw price slope per ms", *line.SlopePerMs, (tc.to-tc.from)/60000)
						var listed apiDrawingList
						if !drawingDetailsToolCall(t, base, transport, "drawing_list", `{}`, &listed) || len(listed.Drawings) != 1 || !reflect.DeepEqual(listed.Drawings[0].Metrics, created.Drawing.Metrics) {
							t.Fatalf("list line metrics differ from creation: %+v", listed)
						}
						onMain(func() {
							m := a.mapper()
							from, to := point{60000, tc.from}, point{120000, tc.to}
							_, y0 := m.xy(from)
							_, y1 := m.xy(to)
							fraction := (m.idx(line.Time) - m.idx(from.T)) / (m.idx(to.T) - m.idx(from.T))
							uiValue := m.sc.at(y0+float32(fraction)*(y1-y0), m.ax)
							if math.Abs(line.Value-uiValue) > 1e-5*max(math.Abs(uiValue), 1e-12) {
								t.Errorf("line.value %g differs from UI line at %g", line.Value, uiValue)
							}
						})
					})
				}
			}
			onMain(func() {
				a.setDrawings(nil)
				a.set.Chart.Scale = "log"
				a.chartEl.Repaint()
				tt.Frame()
			})
			var overflow apiDrawingResult
			if !drawingDetailsToolCall(t, base, transport, "drawing_create", `{"kind":"ray","points":[{"time":60000,"price":1},{"time":120000,"price":1e200}]}`, &overflow) || overflow.Drawing.Metrics == nil || overflow.Drawing.Metrics.Line != nil || overflow.Drawing.Metrics.Measurement == nil {
				t.Fatalf("log overflow did not omit only the unrepresentable line: %+v", overflow)
			}
		})
	}
}

func TestDrawingDetailsVWAPReplayAndDisplayMetrics(t *testing.T) {
	a, tt, onMain, _ := drawingTestApp(t)
	onMain(func() {
		a.interval = "1m"
		full := drawingDetailsBars()
		a.replay = replayState{active: true, full: slices.Clone(full), cut: 1}
		a.bars = slices.Clone(full[:2])
		tt.Frame()
		d := drawing{Kind: "avwap", BandMult: 2, Pts: []point{{60000, 0}}}
		v := a.apiDrawingMetrics(&d).AnchoredVWAP
		if v.Latest.Time != 120000 || len(v.Series) != 2 || v.Series[0].Time != 60000 {
			t.Fatalf("VWAP leaked replay future: %+v", v)
		}
		drawingDetailsClose(t, "VWAP", v.Latest.VWAP, 17.5)
		drawingDetailsClose(t, "stdev", v.Latest.Stdev, math.Sqrt(18.75))
		drawingDetailsClose(t, "upper band", v.Latest.Upper, 17.5+2*math.Sqrt(18.75))
		drawingDetailsClose(t, "lower band", v.Latest.Lower, 17.5-2*math.Sqrt(18.75))
		d.BandMult = 0
		v = a.apiDrawingMetrics(&d).AnchoredVWAP
		if v.Latest.Upper != v.Latest.VWAP || v.Latest.Lower != v.Latest.VWAP {
			t.Fatal("disabled bands are not collapsed to VWAP")
		}
		position := drawing{Kind: "long", Pts: []point{{60000, 10}, {60000, 20}, {60000, 5}}, RiskAmt: true, Risk: 10}
		p := a.apiDrawingMetrics(&position).Position
		if *p.CurrentPrice != 20 || *p.CurrentPnL != 20 {
			t.Fatalf("position PnL leaked replay future: %+v", p)
		}
		for _, typ := range []string{"heikin", "renko"} {
			a.set.Chart.Type, a.set.Chart.RenkoBox = typ, 5
			displayed, _ := a.displayBars()
			_, want := computeAnchoredVWAP(displayed, d.Pts[0].T)
			got := a.apiDrawingMetrics(&d)
			if len(want) == 0 {
				if got != nil {
					t.Fatalf("%s returned metrics without display bars", typ)
				}
				continue
			}
			if len(got.AnchoredVWAP.Series) != len(want) {
				t.Fatalf("%s used raw bars", typ)
			}
			for i, value := range want {
				drawingDetailsClose(t, typ+" displayed VWAP", got.AnchoredVWAP.Series[i].VWAP, value.VWAP)
				if got.AnchoredVWAP.Series[i].Time != displayed[value.Idx].T {
					t.Fatal("display series time mismatch")
				}
			}
		}
		a.set.Chart.Type = "candles"
		d.Pts[0].T = 180000
		if a.apiDrawingMetrics(&d) != nil {
			t.Fatal("VWAP anchored after the replay returned metrics")
		}
	})
}

func TestDrawingDetailsVolumeProfileMetrics(t *testing.T) {
	a, tt, onMain, _ := drawingTestApp(t)
	onMain(func() {
		a.interval = "1m"
		full := []market.Bar{
			{T: 60000, O: 10, H: 34, L: 10, C: 10},
			{T: 120000, O: 20, H: 20, L: 20, C: 20, V: 100},
			{T: 180000, O: 30, H: 30, L: 30, C: 30, V: 1000},
		}
		a.replay = replayState{active: true, full: slices.Clone(full), cut: 1}
		a.bars = slices.Clone(full[:2])
		tt.Frame()
		d := drawing{Kind: "vprange", Pts: []point{{60000, 0}, {180000, 0}}}
		p := a.apiDrawingMetrics(&d).VolumeProfile
		if p.POC != 20.5 || p.VAH != 21 || p.VAL != 20 || p.Volume != 100 || len(p.Bins) != frvpRows {
			t.Fatalf("profile values or replay cutoff = %+v", p)
		}
		if p.Bins[10] != (apiDrawingVolumeBin{Low: 20, High: 21, Up: 100, Volume: 100}) {
			t.Fatalf("profile bin = %+v", p.Bins[10])
		}
		d.Pts[0], d.Pts[1] = d.Pts[1], d.Pts[0]
		if !reflect.DeepEqual(p, a.apiDrawingMetrics(&d).VolumeProfile) {
			t.Fatal("reversed anchors changed volume profile")
		}
		a.set.Chart.Type = "heikin"
		display, _ := a.displayBars()
		want := computeVPVR(display, frvpRows, frvpValueArea)
		got := a.apiDrawingMetrics(&d).VolumeProfile
		drawingDetailsClose(t, "display profile POC", got.POC, want.POC)
		drawingDetailsClose(t, "display profile volume", got.Volume, want.TotalVol)
		a.bars = nil
		if a.apiDrawingMetrics(&d) != nil {
			t.Fatal("empty chart returned profile")
		}
	})
}

func TestDrawingDetailsStyleSchemaSemantics(t *testing.T) {
	global := drawingStyleSchema()
	props := global["properties"].(map[string]any)
	if len(props) != len(drawingStyleFields()) {
		t.Fatal("global persisted style fields narrowed")
	}
	for _, field := range drawingStyleFields() {
		key := lowerDrawingKey(field.Name)
		s := props[key].(map[string]any)
		if s["description"] == "" || s["description"] == nil {
			t.Errorf("missing semantics for %s: %v", key, s)
		}
	}
	for key, words := range map[string][]string{
		"textH":     {"0=", "1=left", "Vertical line", "3=top"},
		"textV":     {"1=above/top", "Vertical line", "3=right"},
		"levelText": {"0=ratio", "1=percent", "2=none"},
		"labelSide": {"0=left", "1=right"},
		"hideOn":    {"1m", "1M", "custom interval"},
	} {
		for _, word := range words {
			if !strings.Contains(props[key].(map[string]any)["description"].(string), word) {
				t.Errorf("%s missing %q", key, word)
			}
		}
	}
	for _, tool := range drawTools {
		fields := drawingToolStyleFields(tool.kind)
		if !slices.Contains(fields, "color") {
			t.Errorf("%s has no color", tool.kind)
		}
		defaults := drawingDefaultsStyleSchema(tool.kind)["properties"].(map[string]any)
		for key := range defaults {
			if !slices.Contains(fields, key) {
				t.Errorf("%s offers default %s, which it does not use", tool.kind, key)
			}
		}
		for _, excluded := range []string{"text", "hidden", "locked", "behind", "id", "pts", "pane"} {
			if _, ok := defaults[excluded]; ok {
				t.Errorf("%s offers default %s", tool.kind, excluded)
			}
		}
	}
	trend := drawingToolStyleFields("trend")
	if slices.Contains(trend, "levels") || slices.Contains(trend, "bandMult") || slices.Contains(trend, "risk") || !slices.Contains(trend, "textH") {
		t.Fatalf("trend applicability: %v", trend)
	}
	if !slices.Contains(drawingToolStyleFields("gann_box"), "fill") {
		t.Fatal("Gann box background color is missing from applicable fields")
	}
	if err := validateDrawingStyle(json.RawMessage(`{"levels":[{"v":0.5}],"bold":false}`), global, "style"); err != nil {
		t.Fatalf("global schema broke legacy roundtrip: %v", err)
	}
}

func drawingDetailsToolCall(t *testing.T, base, transport, tool, raw string, dst any) bool {
	t.Helper()
	if transport == "HTTP" {
		return drawingHTTP(t, base, "POST", "/api/tools/"+tool, raw, dst) == http.StatusOK
	}
	c := &mcpClient{t: t, url: base + "/mcp"}
	result, bad, text := c.tool(tool, json.RawMessage(raw))
	if !bad && dst != nil {
		data, _ := json.Marshal(result)
		if err := json.Unmarshal(data, dst); err != nil {
			t.Fatalf("decode %s: %v (%s)", tool, err, text)
		}
	}
	return !bad
}

func TestDrawingDetailsDefaultsTransportsAndPersistence(t *testing.T) {
	for _, transport := range []string{"HTTP", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			a, tt, onMain, base := drawingTestApp(t)
			var all apiDrawingDefaultsResult
			if !drawingDetailsToolCall(t, base, transport, "drawing_defaults", `{}`, &all) || !all.OK || all.Action != "get" || len(all.Defaults) != len(drawTools) {
				t.Fatalf("all defaults: %+v", all)
			}
			var out apiDrawingDefaultsResult
			if !drawingDetailsToolCall(t, base, transport, "drawing_defaults", `{"action":"set","kind":"trend","style":{"color":"#12345678","width":4,"style":1,"textH":3,"hideOn":["7m"]}}`, &out) {
				t.Fatal("set failed")
			}
			if out.Defaults["trend"]["width"] != 4.0 || out.Defaults["trend"]["color"] != "#12345678" {
				t.Fatalf("set defaults: %+v", out)
			}
			var wrapped apiDrawingDefaultsResult
			if code := drawingHTTP(t, base, "GET", "/api/drawing/defaults?kind=trend", "", &wrapped); code != 200 || !reflect.DeepEqual(wrapped.Defaults, out.Defaults) {
				t.Fatalf("GET wrapper differs: %d %+v", code, wrapped)
			}
			if !drawingDetailsToolCall(t, base, transport, "drawing_defaults", `{"action":"set","kind":"trend","style":{"italic":true}}`, &out) || out.Defaults["trend"]["width"] != 4.0 || out.Defaults["trend"]["italic"] != true {
				t.Fatal("set did not merge existing defaults")
			}
			saved := loadSettings(a.file).DrawDefaults["trend"]
			if saved.ID != 0 || saved.Pts != nil || saved.Locked || saved.Hidden || saved.Behind || saved.Text != "" || saved.Pane != (paneRef{}) || saved.Width != 4 || !saved.Italic || !slices.Equal(saved.HideOn, []string{"7m"}) {
				t.Fatalf("persisted default has geometry/state or lost style: %+v", saved)
			}
			onMain(func() {
				clickTool(t, tt, "趋势线")
				clickPlot(tt, a, 300, 280)
				clickPlot(tt, a, 600, 210)
				if got := a.selected(); got == nil || got.Width != 4 || got.Style != lineDashed || got.Color != hx("#12345678") || !got.Italic {
					t.Fatalf("UI drawing did not use API defaults: %+v", got)
				}
				tt.Frame()
			})
			if code := drawingHTTP(t, base, "POST", "/api/drawing/defaults", `{"action":"reset","kind":"trend"}`, &out); code != 200 || out.Defaults["trend"]["width"] != 2.0 {
				t.Fatalf("reset builtin defaults: %d %+v", code, out)
			}
			if _, ok := loadSettings(a.file).DrawDefaults["trend"]; ok {
				t.Fatal("reset retained persisted defaults")
			}
			if !drawingDetailsToolCall(t, base, transport, "drawing_defaults", `{"action":"set","kind":"gann_box","style":{"fill":"#aabbcc88","priceLevels":2}}`, &out) || out.Defaults["gann_box"]["fill"] != "#aabbcc88" {
				t.Fatal("Gann box did not accept its background default")
			}
			if d := loadSettings(a.file).DrawDefaults["gann_box"]; d.Fill != hx("#aabbcc88") || d.PriceLevels != triOff {
				t.Fatalf("Gann box defaults were not persisted: %+v", d)
			}
			onMain(func() {
				if got := a.selected(); got == nil || got.Width != 4 || !got.Italic {
					t.Fatal("reset changed an existing drawing")
				}
			})
		})
	}
}

func TestDrawingDetailsDefaultsRejectAtomicAndSettings(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	var before string
	onMain(func() { before = drawingMutationSnapshot(a) })
	disk, _ := os.ReadFile(a.file)
	for _, transport := range []string{"HTTP", "MCP"} {
		for _, raw := range []string{
			`[]`, `{"unknown":1}`, `{"action":"invalid"}`, `{"action":"set","style":{}}`,
			`{"action":"reset"}`, `{"action":"set","kind":"missing","style":{}}`, `{"kind":"trend","style":{}}`,
			`{"action":"set","kind":"trend"}`, `{"action":"set","kind":"trend","style":null}`,
			`{"action":"set","kind":"trend","style":{"width":5}}`, `{"action":"set","kind":"trend","style":{"width":null}}`,
			`{"action":"set","kind":"trend","style":{"color":"not-a-color"}}`, `{"action":"set","kind":"trend","style":{"levels":[]}}`,
			`{"action":"set","kind":"trend","style":{"hideOn":["invalid"]}}`, `{"action":"set","kind":"long","style":{"risk":101}}`,
			`{"action":"set","kind":"fib","style":{"levels":[{"v":101}]}}`,
		} {
			if drawingDetailsToolCall(t, base, transport, "drawing_defaults", raw, nil) {
				t.Errorf("%s accepted invalid defaults: %s", transport, raw)
			}
		}
		for _, field := range []string{"id", "pts", "pane", "text", "locked", "hidden", "behind"} {
			raw := fmt.Sprintf(`{"action":"set","kind":"trend","style":{%q:false}}`, field)
			if drawingDetailsToolCall(t, base, transport, "drawing_defaults", raw, nil) {
				t.Errorf("%s accepted non-default %s", transport, field)
			}
		}
	}
	onMain(func() {
		if drawingMutationSnapshot(a) != before {
			t.Fatal("invalid defaults changed model")
		}
	})
	if got, _ := os.ReadFile(a.file); !bytes.Equal(disk, got) {
		t.Fatal("invalid defaults changed persisted settings")
	}
	var created apiDrawingResult
	drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"trend","points":[{"time":1,"price":1},{"time":2,"price":2}]}`, &created)
	onMain(func() {
		a.openDrawing(created.ID)
		tt.Frame()
	})
	for _, action := range []string{"set", "reset"} {
		raw := fmt.Sprintf(`{"action":%q,"kind":"trend"`, action) + `}`
		if action == "set" {
			raw = `{"action":"set","kind":"trend","style":{"width":3}}`
		}
		if drawingDetailsToolCall(t, base, "MCP", "drawing_defaults", raw, nil) {
			t.Errorf("%s changed defaults during drawing transaction", action)
		}
	}
	if !drawingDetailsToolCall(t, base, "MCP", "drawing_defaults", `{"kind":"trend"}`, nil) {
		t.Fatal("read defaults failed during drawing transaction")
	}
	onMain(func() { a.closeDrawing(false) })
}

func TestDrawingDetailsMeasureTransportsPreserveUI(t *testing.T) {
	a, tt, onMain, base := drawingTestApp(t)
	var before string
	var beforeRuler ruler
	onMain(func() {
		a.interval, a.bars = "1m", drawingDetailsBars()[:2]
		a.replay = replayState{active: true, full: drawingDetailsBars(), cut: 1}
		a.ruler = ruler{state: rulerPinned, from: point{60000, 10}, to: point{120000, 20}}
		a.tool = "measure"
		tt.Frame()
		before, beforeRuler = drawingMutationSnapshot(a), a.ruler
	})
	disk, _ := os.ReadFile(a.file)
	for _, transport := range []string{"HTTP", "MCP"} {
		for _, tc := range []struct {
			raw  string
			want apiDrawingMeasurementMetrics
		}{
			{`{"points":[{"time":60000,"price":10},{"time":180000,"price":30}]}`, apiDrawingMeasurementMetrics{20, 200, 2, 120000, 4}},
			{`{"points":[{"time":180000,"price":30},{"time":60000,"price":10}]}`, apiDrawingMeasurementMetrics{-20, -200.0 / 3, -2, -120000, 4}},
			{`{"points":[{"time":60000,"price":0},{"time":60000,"price":-5}]}`, apiDrawingMeasurementMetrics{-5, 0, 0, 0, 1}},
			{`{"points":[{"time":60000,"price":-10},{"time":120000,"price":-5}]}`, apiDrawingMeasurementMetrics{5, -50, 1, 60000, 4}},
		} {
			var out apiDrawingMeasureResult
			if !drawingDetailsToolCall(t, base, transport, "drawing_measure", tc.raw, &out) || out.Symbol != "BTCUSDT" || out.ChartID != 1 || len(out.Points) != 2 || out.Measurement == nil {
				t.Fatalf("%s measure: %+v", transport, out)
			}
			drawingDetailsClose(t, "price delta", out.Measurement.PriceDelta, tc.want.PriceDelta)
			drawingDetailsClose(t, "percent delta", out.Measurement.PercentDelta, tc.want.PercentDelta)
			if out.Measurement.Bars != tc.want.Bars || out.Measurement.DurationMs != tc.want.DurationMs || out.Measurement.Volume != tc.want.Volume {
				t.Fatalf("%s measurement = %+v, want %+v", transport, out.Measurement, tc.want)
			}
		}
		for _, raw := range []string{
			`{}`, `{"points":[]}`, `{"points":[{},{}]}`, `{"points":[{"time":-1,"price":1},{"time":1,"price":1}]}`,
			`{"points":[{"time":1,"price":null},{"time":1,"price":1}]}`, `{"points":[{"time":1,"price":1,"x":2},{"time":1,"price":1}]}`,
			`{"chartId":999,"points":[{"time":1,"price":1},{"time":1,"price":1}]}`,
			`{"symbol":"NOTOPEN","points":[{"time":1,"price":1},{"time":1,"price":1}]}`,
			`{"points":[{"time":1,"price":-1e308},{"time":2,"price":1e308}]}`,
		} {
			if drawingDetailsToolCall(t, base, transport, "drawing_measure", raw, nil) {
				t.Errorf("%s accepted invalid measurement: %s", transport, raw)
			}
		}
	}
	var dedicated apiDrawingMeasureResult
	if code := drawingHTTP(t, base, "POST", "/api/drawing/measure", `{"points":[{"time":60000,"price":10},{"time":120000,"price":20}]}`, &dedicated); code != 200 || dedicated.Measurement.Volume != 4 {
		t.Fatalf("measure wrapper: %d %+v", code, dedicated)
	}
	onMain(func() {
		if drawingMutationSnapshot(a) != before || a.ruler != beforeRuler {
			t.Fatal("transient measurements changed drawing or ruler state")
		}
		tt.Frame()
	})
	if got, _ := os.ReadFile(a.file); !bytes.Equal(disk, got) {
		t.Fatal("transient measurements persisted data")
	}
}

func TestDrawingDetailsMeasureResolvedChartAndCancellation(t *testing.T) {
	a, tt, onMain, _ := drawingTestApp(t)
	onMain(func() {
		a.setLayout("2h")
		a.on(a.cells[1], func() {
			a.open("ETHUSDT", "1m")
			a.loading, a.bars, a.atStart = false, drawingDetailsBars(), true
		})
		tt.Frame()
	})
	var req apiDrawingMeasureRequest
	json.Unmarshal([]byte(`{"symbol":"ETHUSDT","points":[{"time":60000,"price":10},{"time":120000,"price":20}]}`), &req)
	out, err := a.apiMeasureDrawing(context.Background(), req)
	if err != nil || out.ChartID != 2 || out.Symbol != "ETHUSDT" || out.Measurement.Volume != 4 {
		t.Fatalf("symbol resolved chart: %+v, %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.apiMeasureDrawing(ctx, req); err != context.Canceled {
		t.Fatalf("canceled measurement: %v", err)
	}
	if _, err := a.apiDrawingDefaults(ctx, apiDrawingDefaultsRequest{Action: "reset", Kind: "trend"}); err != context.Canceled {
		t.Fatalf("canceled defaults: %v", err)
	}
	onMain(func() {
		if a.active != 0 {
			t.Fatal("measurement changed active chart")
		}
		a.bars = nil
		m := drawingMeasurement(a.mapper(), point{60000, 10}, point{120000, 20})
		if m.Volume != 0 || m.PriceDelta != 10 {
			t.Fatalf("empty chart measurement: %+v", m)
		}
	})
}

func TestDrawingDetailsMetricsJSONSafeExtremePrices(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	onMain(func() {
		for _, d := range []drawing{
			{Kind: "trend", Pts: []point{{1, -1e308}, {2, 1e308}}},
			{Kind: "range", Pts: []point{{1, -1e308}, {2, 1e308}}},
			{Kind: "long", RiskAmt: true, Risk: 1e12, Pts: []point{{1, 0}, {1, 1e308}, {1, -math.SmallestNonzeroFloat64}}},
		} {
			if _, err := json.Marshal(a.apiDrawingMetrics(&d)); err != nil {
				t.Errorf("%s metrics cannot encode: %v", d.Kind, err)
			}
		}
		d := drawing{Kind: "long", RiskAmt: true, Risk: 1e12, Pts: []point{{1, 0}, {1, 1e308}, {1, -math.SmallestNonzeroFloat64}}}
		p := a.apiDrawingMetrics(&d).Position
		if p == nil || p.CurrentPrice == nil || p.Quantity != nil || p.RiskReward != nil || p.RewardMoney != nil || p.CurrentPnL != nil {
			t.Fatalf("valid position metrics lost or overflow leaked: %+v", p)
		}
		d = drawing{Kind: "trend", Pts: []point{{1, math.SmallestNonzeroFloat64}, {2, 1}}}
		out := a.apiDrawingMetrics(&d)
		if out == nil || out.Measurement != nil || out.Line == nil {
			t.Fatalf("finite line metrics dropped with percentage overflow: %+v", out)
		}
	})
	var out apiDrawingResult
	if code := drawingHTTP(t, base, "POST", "/api/drawing", `{"kind":"trend","points":[{"time":1,"price":-1e308},{"time":2,"price":1e308}]}`, &out); code != 200 || !out.OK || out.ID == 0 {
		t.Fatalf("finite huge drawing saved but response failed: %d %+v", code, out)
	}
	var list apiDrawingList
	if code := drawingHTTP(t, base, "GET", "/api/drawing", "", &list); code != 200 || len(list.Drawings) != 1 {
		t.Fatalf("huge drawing list response: %d %+v", code, list)
	}
}

func TestDrawingDetailsHTTPBoundary(t *testing.T) {
	a := testApp()
	t.Cleanup(a.shutdown)
	for _, tc := range []struct {
		method, path, body, contentType string
		status                          int
	}{
		{"DELETE", "/api/drawing/defaults", "", "", 405},
		{"GET", "/api/drawing/defaults?kind=trend&kind=fib", "", "", 400},
		{"GET", "/api/drawing/defaults?unknown=1", "", "", 400},
		{"POST", "/api/drawing/defaults", `{}`, "text/plain", 415},
		{"POST", "/api/drawing/defaults", `{`, "application/json", 400},
		{"POST", "/api/drawing/defaults", strings.Repeat(" ", (1<<20)+1), "application/json", 400},
		{"GET", "/api/drawing/measure", "", "", 405},
		{"POST", "/api/drawing/measure", `{}`, "text/plain", 415},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.contentType)
		w := httptest.NewRecorder()
		if strings.HasPrefix(tc.path, "/api/drawing/defaults") {
			a.handleAPIDrawingDefaults(w, r)
		} else {
			a.handleAPIDrawingMeasure(w, r)
		}
		if w.Code != tc.status {
			t.Errorf("%s %s = %d, want %d: %s", tc.method, tc.path, w.Code, tc.status, w.Body.String())
		}
	}
}

// An assistant reads the tools' list as it connects, and drawing_tools before
// it draws: neither may fill its context, nor a list of drawings unasked.
func TestDrawingAnswersStaySmall(t *testing.T) {
	a, _, onMain, base := drawingTestApp(t)
	onMain(func() {
		a.interval = "1m"
		bars := make([]market.Bar, 1300)
		for i := range bars {
			p := 100 + float64(i%37)*1.2345678
			bars[i] = market.Bar{T: int64(i+1) * 60000, O: p, H: p + 1, L: p - 1, C: p, V: 10.123}
		}
		a.bars = bars
		vwap, profile := a.newDrawing("avwap", 1, 1), a.newDrawing("vprange", 2, 2)
		vwap.Pts, profile.Pts = []point{{60000, 100}}, []point{{60000, 100}, {60000 * 1300, 100}}
		a.setDrawings([]drawing{vwap, profile})
	})
	for path, limit := range map[string]int{"/api/tools": 36 << 10, "/api/drawing/tools": 24 << 10, "/api/drawing": 4 << 10} {
		if _, _, data := agentHTTP(t, base, "", http.MethodGet, path, ""); len(data) > limit {
			t.Errorf("%s answers %d bytes, over %d", path, len(data), limit)
		}
	}
	var list apiDrawingList
	if code := drawingHTTP(t, base, http.MethodGet, "/api/drawing", "", &list); code != 200 || len(list.Drawings) != 2 {
		t.Fatalf("list: %d %+v", code, list)
	}
	if v, p := list.Drawings[0].Metrics.AnchoredVWAP, list.Drawings[1].Metrics.VolumeProfile; v.Latest.Time != 60000*1300 || v.Series != nil || p.POC == 0 || p.Bins != nil {
		t.Fatalf("readings: %+v %+v", v, p)
	}
	for _, transport := range []string{"HTTP", "MCP"} {
		if !drawingDetailsToolCall(t, base, transport, "drawing_list", `{"detail":true}`, &list) || len(list.Drawings[0].Metrics.AnchoredVWAP.Series) != 1300 || len(list.Drawings[1].Metrics.VolumeProfile.Bins) == 0 {
			t.Fatalf("%s detail: %+v", transport, list)
		}
	}
	if code := drawingHTTP(t, base, http.MethodGet, "/api/drawing?id=1&detail=true", "", &list); code != 200 || len(list.Drawings) != 1 || len(list.Drawings[0].Metrics.AnchoredVWAP.Series) != 1300 {
		t.Fatalf("detail by query: %d", code)
	}
}
