package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"candle/market"
)

// replayAPI is a layout of two markets by the hour, served over the API.
func replayAPI(t *testing.T) (a *application, onMain func(func()), base string, bars []market.Bar) {
	a, tt, onMain, base := drawingTestApp(t)
	onMain(func() {
		a.set.Chart.Zone = "UTC"
		a.setLayout("2h")
		bars = fakeBars(600, hourMs)
		for i, sym := range []string{"BTCUSDT", "ETHUSDT"} {
			c := a.cells[i]
			a.on(c, func() { a.open(sym, "1h") })
			c.loading, c.atStart, c.stream, c.bars = false, true, live, fakeBars(600, hourMs)
		}
		tt.Frame()
	})
	return a, onMain, base, bars
}

// An agent opens the replay at a moment, walks on by bars and to a time, and
// leaves it: both markets show only what had closed by then.
func TestAgentReplay(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	if out := capabilityOK(t, base, "", "replay_state", nil); out["active"] != false {
		t.Fatalf("before: %v", out)
	}
	at := time.UnixMilli(bars[500].T).UTC()
	check := func(out map[string]any, i int) {
		t.Helper()
		if out["active"] != true || out["loading"] != false || out["until"] != float64(bars[i].T+hourMs) {
			t.Fatalf("until %v, want %d: %v", out["until"], bars[i].T+hourMs, out)
		}
		for _, c := range out["charts"].([]any) {
			if c := c.(map[string]any); c["barOpen"] != float64(bars[i].T) {
				t.Fatalf("chart %v, want the bar at %d", c, bars[i].T)
			}
		}
	}
	// New York's clock, and a time inside a bar: that bar had not closed.
	ny, _ := time.LoadLocation("America/New_York")
	out := capabilityOK(t, base, "", "replay_start", map[string]any{"time": at.Add(30 * time.Minute).In(ny).Format("2006-01-02 15:04"), "timezone": "America/New_York"})
	check(out, 499)
	check(capabilityOK(t, base, "", "replay_step", nil), 500)
	check(capabilityOK(t, base, "", "replay_step", map[string]any{"bars": -3}), 497)
	out = capabilityOK(t, base, "", "replay_step", map[string]any{"time": bars[520].T})
	check(out, 519)
	if out["stepped"] != float64(22) {
		t.Fatalf("stepped %v", out["stepped"])
	}
	// The footprint reads no bar after it.
	onMain(func() {
		c := a.cells[0]
		c.fp = newFootprint(c.gen, 1)
		c.fp.stop = func() {}
		for _, b := range bars {
			c.fp.bars[b.T] = &fpBar{Buy: 1}
		}
	})
	if got := capabilityOK(t, base, "", "footprint", nil); got["time"] != float64(bars[519].T) {
		t.Fatalf("the footprint of the bar at %v, want %d", got["time"], bars[519].T)
	}
	if out, code := capabilityHTTP(t, base, "", "footprint", map[string]any{"time": bars[520].T}); code != http.StatusBadRequest {
		t.Fatalf("the footprint of a bar to come: %v", out)
	}
	// On the chart following too, and what chart_bars reads of it.
	capabilityOK(t, base, "", "chart_select", map[string]any{"chartId": 2})
	check(capabilityOK(t, base, "", "replay_step", nil), 520)
	got := capabilityOK(t, base, "", "chart_bars", map[string]any{"limit": 1})
	if got["symbol"] != "ETHUSDT" || got["bars"].([]any)[0].(map[string]any)["t"] != float64(bars[520].T) {
		t.Fatalf("bars of the chart selected: %v", got)
	}
	if out := capabilityOK(t, base, "", "replay_stop", nil); out["active"] != false {
		t.Fatalf("after: %v", out)
	}
	onMain(func() {
		if len(a.cells[0].bars) != 600 || len(a.cells[1].bars) != 600 {
			t.Errorf("after: %d and %d bars", len(a.cells[0].bars), len(a.cells[1].bars))
		}
	})
}

// The user's paper trades in a replay are not thrown away unasked.
func TestAgentReplayKeepsPaperTrades(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	start := map[string]any{"time": bars[400].T}
	capabilityOK(t, base, "", "replay_start", start)
	onMain(func() { a.on(a.cells[0], func() { a.replayOrder(1) }) })
	for name, args := range map[string]map[string]any{"replay_start": start, "replay_stop": {}} {
		if out, code := capabilityHTTP(t, base, "", name, args); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "discardTrades") {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if out := capabilityOK(t, base, "", "replay_state", nil); out["paperPositions"] != float64(1) {
		t.Fatalf("the position is gone: %v", out)
	}
	if out := capabilityOK(t, base, "", "replay_stop", map[string]any{"discardTrades": true}); out["active"] != false {
		t.Fatalf("told to: %v", out)
	}
}

// Going to a time centers its bar.
func TestAgentGoto(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	out := capabilityOK(t, base, "", "chart_goto", map[string]any{"time": bars[300].T, "chartId": 2})
	if out["loading"] != false || out["symbol"] != "ETHUSDT" {
		t.Fatalf("goto: %v", out)
	}
	onMain(func() {
		a.on(a.cells[1], func() {
			if i := int(a.view.index(a.plotW/2, a.plotW, len(a.bars)) + 0.5); i < 299 || i > 301 {
				t.Errorf("bar %d in the middle, want 300", i)
			}
		})
	})
}

// A replay before the bars loaded asks for older ones, and a market with
// none that far back says so instead of showing later ones.
func TestAgentReplayLoadsOlder(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	var later func()
	onMain(func() {
		a.setLayout("")
		c := a.cells[0]
		c.bars, c.atStart = append([]market.Bar{}, bars[500:]...), false
		a.spawn = func(func()) { // the page before, answered below
			later = func() {
				a.on(c, func() { a.older = false; a.replayOlderCame(append([]market.Bar{}, bars[300:500]...), nil) })
			}
		}
	})
	done := make(chan apiReplayState, 1)
	go func() {
		raw, _ := json.Marshal(bars[400].T)
		out, _ := a.apiReplayStart(context.Background(), apiMoment{Time: raw}, 0, false)
		done <- out
	}()
	for ready := false; !ready; time.Sleep(5 * time.Millisecond) {
		onMain(func() { ready = later != nil })
	}
	if out := capabilityOK(t, base, "", "replay_state", nil); out["loading"] != true || out["charts"].([]any)[0].(map[string]any)["barOpen"] != nil {
		t.Fatalf("while loading: %v", out)
	}
	onMain(later)
	if out := <-done; !out.Active || out.Until != bars[400].T {
		t.Fatalf("loaded: %+v", out)
	}
	onMain(func() { a.cells[0].atStart = true })
	if out, code := capabilityHTTP(t, base, "", "replay_start", map[string]any{"time": bars[100].T}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "no bars back") {
		t.Fatalf("too far back: %d %v", code, out)
	}
}

func TestAgentReplayRefuses(t *testing.T) {
	_, _, base, bars := replayAPI(t)
	for name, args := range map[string]map[string]any{
		"replay_step":  {},
		"replay_start": {"time": bars[599].T + 1},
		"chart_goto":   {"time": "soon"},
		"chart_select": {"chartId": 3},
	} {
		if out, code := capabilityHTTP(t, base, "", name, args); code != http.StatusBadRequest {
			t.Errorf("%s %v: %d %v", name, args, code, out)
		}
	}
	if _, code := capabilityHTTP(t, base, "", "replay_start", map[string]any{"time": "2026-12-02", "timezone": "Mars/Base"}); code != http.StatusBadRequest {
		t.Errorf("a timezone of no place: %d", code)
	}
}

// A time inside a day does not show that day, nor stepping to one the bar it
// is in, and a bar's own times say their offset.
func TestAgentReplayStopsBeforeTheTime(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	out := capabilityOK(t, base, "", "replay_start", map[string]any{"time": bars[400].T})
	out = capabilityOK(t, base, "", "replay_step", map[string]any{"time": bars[410].T + hourMs/2})
	if out["until"] != float64(bars[410].T) || out["stepped"] != float64(10) {
		t.Errorf("stepped %v, until %v, want 10 and %d", out["stepped"], out["until"], bars[410].T)
	}
	if got, err := time.Parse(time.RFC3339, out["untilTime"].(string)); err != nil || got.UnixMilli() != bars[410].T {
		t.Errorf("untilTime %v", out["untilTime"])
	}
	capabilityOK(t, base, "", "replay_stop", nil)
	days := fakeBars(60, dayMs)
	for i := range days {
		days[i].T += 10_000 * dayMs
	}
	onMain(func() {
		c := a.cells[0]
		a.on(c, func() { a.open("BTCUSDT", "1d") })
		c.loading, c.atStart, c.stream, c.bars = false, true, live, days
	})
	out = capabilityOK(t, base, "", "replay_start", map[string]any{"time": days[40].T + 12*hourMs})
	if out["until"] != float64(days[40].T) {
		t.Errorf("at noon the day shown closed at %v, want the one before, at %d", out["until"], days[40].T)
	}
}

// An agent does not take the market from under an open order bar, nor act
// behind a dialog, which the user could not either; the chart it picks is one
// in sight.
func TestAgentChartSelectKeepsTheOrderBar(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	refused := func(name string, args map[string]any, why string) {
		t.Helper()
		if out, code := capabilityHTTP(t, base, "", name, args); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), why) {
			t.Errorf("%s %v: %d %v, want it to say %q", name, args, code, out, why)
		}
	}
	onMain(func() { a.realTrade.On = true })
	refused("chart_select", map[string]any{"chartId": 2}, "live trading")
	refused("replay_start", map[string]any{"time": bars[400].T}, "live trading")
	capabilityOK(t, base, "", "chart_goto", map[string]any{"time": bars[300].T, "chartId": 2})
	onMain(func() {
		if a.active != 0 || a.cells[0].replay.active {
			t.Errorf("chart %d active, replay %v", a.active, a.cells[0].replay.active)
		}
		a.on(a.cells[1], func() { a.open("BTCUSDT", "4h") }) // the same market is no other to order in
	})
	capabilityOK(t, base, "", "chart_select", map[string]any{"chartId": 2})
	onMain(func() { a.realTrade.On, a.gotoOpen = false, true })
	refused("chart_select", map[string]any{"chartId": 1}, "dialog")
	refused("replay_start", map[string]any{"time": bars[400].T}, "dialog")
	onMain(func() { a.gotoOpen, a.maxed = false, 1 })
	capabilityOK(t, base, "", "chart_select", map[string]any{"chartId": 1})
	onMain(func() {
		if a.active != 0 || a.maxed != 0 {
			t.Errorf("chart %d active, %d maximized", a.active, a.maxed)
		}
	})
}

// A time before the market's first bar is told as it was read, seconds taken
// for milliseconds too.
func TestAgentTimesOutOfReach(t *testing.T) {
	_, _, base, bars := replayAPI(t)
	for _, c := range []struct {
		name string
		at   any
		why  string
	}{
		{"chart_goto", bars[0].T - 100*dayMs, "no bars back"},
		{"replay_start", "1960-01-01", "no bars back"},
		{"replay_start", 1_790_000_000, "1970-01-21"},
	} {
		if out, code := capabilityHTTP(t, base, "", c.name, map[string]any{"time": c.at}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), c.why) {
			t.Errorf("%s %v: %d %v", c.name, c.at, code, out)
		}
	}
}

// Neither path to chart_update takes another market under an open order bar,
// on any chart the layout's sync or a linked window would take along, nor
// behind a dialog. Another bar size of the same market is no such change.
func TestAgentChartUpdateKeepsTheOrderBar(t *testing.T) {
	a, onMain, base, _ := replayAPI(t)
	charts := func() (got string) {
		onMain(func() {
			for _, c := range a.windowCells() {
				got += c.symbol + " " + c.interval + ", "
			}
		})
		return got
	}
	onMain(func() {
		a.set.Sync.Symbol = true
		w := windowFrom(windowSettings{Key: "chart-1", Link: true}, []*cell{newCell(chartSettings{Symbol: "BTCUSDT", Interval: "1h"}, a.set.Chart)})
		a.windows = append(a.windows, w)
	})
	paths := []string{"/api/chart", "/api/tools/chart_update"}
	mcp := &mcpClient{t: t, url: base + "/mcp"}
	refused := func(why string) {
		t.Helper()
		was := charts()
		for _, raw := range []string{`{"symbol":"SOLUSDT"}`, `{"symbol":"SOLUSDT","interval":"4h"}`} {
			for _, path := range paths {
				var out map[string]any
				if code := drawingHTTP(t, base, http.MethodPost, path, raw, &out); code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), why) {
					t.Errorf("%s %s: %d %v, want it to say %q", path, raw, code, out, why)
				}
			}
		}
		if _, bad, text := mcp.tool("chart_update", map[string]any{"symbol": "SOLUSDT"}); !bad || !strings.Contains(text, why) {
			t.Errorf("MCP: %v %s, want it to say %q", bad, text, why)
		}
		if got := charts(); got != was {
			t.Errorf("refused, the charts went from %s to %s", was, got)
		}
	}
	resized := func(iv string) {
		t.Helper()
		for i, path := range paths {
			var out map[string]any
			raw := []string{`{"interval":"` + iv + `"}`, `{"symbol":"BTCUSDT","interval":"1h"}`}[i]
			if code := drawingHTTP(t, base, http.MethodPost, path, raw, &out); code != http.StatusOK || out["symbol"] != "BTCUSDT" {
				t.Errorf("%s %s: %d %v", path, raw, code, out)
			}
		}
	}
	onMain(func() { a.realTrade.On = true })
	refused("live trading")
	resized("4h")
	onMain(func() { a.realTrade.On, a.gotoOpen = false, true })
	refused("dialog")
	resized("15m")
	onMain(func() { a.gotoOpen = false })
	capabilityOK(t, base, "", "chart_update", map[string]any{"symbol": "SOLUSDT"})
	if got := charts(); strings.Count(got, "SOLUSDT") != 3 {
		t.Errorf("with nothing open, the charts are %s", got)
	}
}
