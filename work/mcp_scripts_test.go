package main

import (
	"bytes"
	"image"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

const (
	aiBefore = "//@version=6\nindicator(\"AI 线\", overlay = true)\nplot(close, \"旧\", color = color.orange)\n"
	aiAfter  = "//@version=6\nindicator(\"AI 线\", overlay = true)\nplot(close * 1.01, \"新\", color = color.red, linewidth = 4)\n"
	aiStrat  = "//@version=6\nstrategy(\"AI 策略\", overlay = true)\nif close > open\n    strategy.entry(\"L\", strategy.long)\n"
)

// serveScripts serves a's MCP with a main thread of its own, and returns a
// client holding the key and what runs a func on that thread.
func serveScripts(t *testing.T, a *application) (*mcpClient, func(func())) {
	t.Helper()
	main, stop := make(chan func(), 64), make(chan struct{})
	a.post = func(f func()) { main <- f }
	go func() {
		for {
			select {
			case f := <-main:
				f()
			case <-stop:
				return
			}
		}
	}()
	onMain := func(fn func()) {
		done := make(chan struct{})
		main <- func() { defer close(done); fn() }
		<-done
	}
	var err error
	onMain(func() {
		a.ensureLocalAPIKey()
		err = a.startLocalAPIOn("127.0.0.1:0")
		if err == nil {
			a.set.LocalAPI, a.set.LocalAPIPort = true, a.api.ln.Addr().(*net.TCPAddr).Port
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { onMain(a.stopLocalAPI); close(stop) })
	return &mcpClient{t: t, url: "http://" + a.apiAddr + "/mcp", key: a.set.LocalAPIKey}, onMain
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// An assistant changes a script the chart shows, over HTTP: refused till the
// user allows it in the settings, told where the source does not compile,
// and then the chart draws the new version, the old one kept.
func TestMCPChangesAScript(t *testing.T) {
	a, dir := customApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	file := filepath.Join(dir, "AI 线.pine")
	write(t, file, aiBefore)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.addIndicator(customs["pine:AI 线"])
	c, onMain := serveScripts(t, a)
	var tt *ui.Tester
	frame := func() (img *image.RGBA) {
		onMain(func() { tt.Frame(); tt.Frame(); img = tt.Image() })
		return img
	}
	onMain(func() { tt = newTester(a, true) })

	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	var names []string
	for _, tl := range c.call("tools/list", nil)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if !slices.Contains(names, "pine_read") || !slices.Contains(names, "pine_write") {
		t.Fatalf("tools %v", names)
	}

	nokey := *c
	nokey.key = ""
	if _, bad, text := nokey.tool("pine_read", nil); !bad || strings.Contains(text, "AI 线") {
		t.Fatalf("a client without the key read the scripts: %s", text)
	}
	list, bad, text := c.tool("pine_read", nil)
	if bad || len(list["scripts"].([]any)) != 1 {
		t.Fatalf("list: %s", text)
	}
	got, bad, text := c.tool("pine_read", map[string]any{"name": "AI 线"})
	if bad || got["source"] != aiBefore || got["onActiveChart"] != true {
		t.Fatalf("read: %s", text)
	}

	save := func(src string) (map[string]any, bool, string) {
		t.Helper()
		return c.tool("pine_write", map[string]any{"name": "AI 线", "source": src})
	}
	if _, bad, text := save(aiAfter); !bad || !strings.Contains(text, "允许 AI 修改脚本") || readFile(t, file) != aiBefore {
		t.Fatalf("saved while not allowed: %s", text)
	}
	if res, bad, text := c.tool("pine_write", map[string]any{"name": "x", "source": aiAfter, "check_only": true}); bad || res["saved"] != false {
		t.Fatalf("check only: %s", text)
	}
	onMain(func() {
		click(t, tt, "工具")
		click(t, tt, "本地 AI / API")
		click(t, tt, "允许 AI 修改脚本")
	})
	if _, bad, text := save(aiAfter); !bad {
		t.Fatalf("saved before the user pressed 确认: %s", text)
	}
	onMain(func() { click(t, tt, "确认") })
	if !loadSettings(a.file).AIScripts {
		t.Fatal("the switch was not kept")
	}

	if _, bad, text := save("//@version=6\nindicator(\"AI 线\")\nplot(clsoe)\n"); !bad || !strings.Contains(text, "Line 3, column 6") || readFile(t, file) != aiBefore {
		t.Fatalf("a script that does not compile: %s", text)
	}

	onMain(func() { a.notices = nil })
	before := frame()
	res, bad, text := save(aiAfter)
	if bad || res["saved"] != true || res["onActiveChart"] != true || res["runtimeError"] != nil || readFile(t, file) != aiAfter {
		t.Fatalf("save: %s", text)
	}
	if kept := readFile(t, filepath.Join(dir, res["backup"].(string))); kept != aiBefore {
		t.Fatalf("the version kept: %q", kept)
	}
	onMain(func() {
		if !noticeHas(a, "AI 改了「AI 线」") {
			t.Errorf("notices %v", a.notices)
		}
		a.notices = nil
	})
	after := frame()
	onMain(func() { shot(t, tt, "mcp-script-updated") })
	red := func(img *image.RGBA) (n int) {
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 220 && img.Pix[i+1] > 60 && img.Pix[i+1] < 100 && img.Pix[i+2] > 60 && img.Pix[i+2] < 100 {
				n++
			}
		}
		return n
	}
	if was, is := red(before), red(after); is < was+500 {
		t.Fatalf("the chart did not draw the new line: %d red pixels, then %d", was, is)
	}

	res, bad, text = save("//@version=6\nindicator(\"AI 线\", overlay = true)\na = array.new_float(0)\nplot(array.get(a, 5))\n")
	if e, _ := res["runtimeError"].(string); bad || !strings.Contains(e, "bar_index") {
		t.Fatalf("a script that stops as it runs: %s", text)
	}
}

// A new indicator goes onto the chart; a new strategy is the user's to add,
// as one on the chart may trade or signal.
func TestMCPAddsAScript(t *testing.T) {
	a, dir := customApp(t)
	a.set.AIScripts = true
	c, onMain := serveScripts(t, a)
	if _, bad, text := c.tool("pine_write", map[string]any{"name": "新线", "source": aiAfter}); bad || readFile(t, filepath.Join(dir, "新线.pine")) != aiAfter {
		t.Fatalf("a new indicator: %s", text)
	}
	if _, bad, text := c.tool("pine_write", map[string]any{"name": "新策略", "source": aiStrat}); bad || readFile(t, filepath.Join(dir, "新策略.pine")) != aiStrat {
		t.Fatalf("a new strategy: %s", text)
	}
	onMain(func() {
		if findInd(a, "pine:新线") == nil || findInd(a, "pine:新策略") != nil {
			t.Errorf("on the chart: %v", a.indicators)
		}
	})
}

// A script Notepad saved with a BOM reads without it, and saves with it too.
func TestMCPScriptWithBOM(t *testing.T) {
	a, dir := customApp(t)
	a.set.AIScripts = true
	file := filepath.Join(dir, "S.pine")
	write(t, file, "\ufeff"+aiBefore)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	c, _ := serveScripts(t, a)
	if got, _, text := c.tool("pine_read", map[string]any{"name": "S"}); got["source"] != aiBefore {
		t.Fatalf("read: %s", text)
	}
	if _, bad, text := c.tool("pine_write", map[string]any{"name": "S", "source": "\ufeff" + aiAfter}); bad || readFile(t, file) != aiAfter {
		t.Fatalf("save: %s", text)
	}
}

// Nothing but a plain new .pine in the scripts folder can be made.
func TestMCPRefusesBadNames(t *testing.T) {
	a, dir := customApp(t)
	a.set.AIScripts = true
	outside := filepath.Join(t.TempDir(), "outside.pine")
	write(t, outside, aiBefore)
	if err := os.Symlink(outside, filepath.Join(dir, "link.pine")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	c, _ := serveScripts(t, a)
	for _, name := range []string{"", ".", "..", "../x", "a/b", `a\b`, `C:\x`, "/tmp/x", "CON", "nul", "com1.v2", "LPT9 ", "x.", ".x", "a:b", strings.Repeat("长", 61), "link"} {
		if _, bad, text := c.tool("pine_write", map[string]any{"name": name, "source": aiAfter}); !bad {
			t.Errorf("%q was saved: %s", name, text)
		}
	}
	if _, bad, _ := c.tool("pine_write", map[string]any{"name": "big", "source": aiAfter + strings.Repeat("// x\n", maxMCPScript/5)}); !bad {
		t.Error("a script over the limit was saved")
	}
	res, err := http.Post(c.url, "application/json", bytes.NewReader(make([]byte, 1<<20+1)))
	if err != nil || res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit: %v %v", res, err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != "link.pine" && e.Name() != "_status.json" {
			t.Errorf("made %s", e.Name())
		}
	}
	if readFile(t, outside) != aiBefore {
		t.Error("wrote through a link")
	}
}

// A script real orders or outgoing signals depend on stays as it is until
// the user stops that.
func TestMCPLeavesLiveScripts(t *testing.T) {
	const key = "pine:S"
	for _, tc := range []struct {
		name        string
		start, stop func(a *application, ind *indicator)
	}{
		{"an armed run", func(a *application, ind *indicator) {
			a.autoRuns = []autoTradeRuntime{{On: true, Key: "k", IndID: ind.ID, Symbol: a.symbol, Interval: a.interval}}
		}, func(a *application, _ *indicator) { a.autoRuns[0].On = false }},
		{"an armed run whose chart shows another market", func(a *application, ind *indicator) {
			a.autoTrade = autoTradeRuntime{On: true, Key: "k", IndID: ind.ID, Symbol: "ETHUSDT.P", Interval: "1m"}
		}, func(a *application, _ *indicator) { a.autoTrade.On = false }},
		{"the signal webhook", func(a *application, _ *indicator) {
			a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://example.com/hook"
		}, func(a *application, _ *indicator) { a.set.AutoTrade.SignalHook = false }},
		{"an alert's webhook", func(a *application, _ *indicator) {
			a.set.Alerts = []priceAlert{{ID: 1, Active: true, IndKind: key, Symbol: "BTCUSDT", Cond: "call", Webhook: "https://example.com/hook"}}
		}, func(a *application, _ *indicator) { a.set.Alerts[0].Active = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, dir := customApp(t)
			a.set.AIScripts = true
			file := filepath.Join(dir, "S.pine")
			write(t, file, aiStrat)
			files, _ := readScripts(dir, nil)
			a.takeScripts(files, true)
			a.addIndicator(customs[key])
			c, onMain := serveScripts(t, a)
			change := map[string]any{"name": "S", "source": aiStrat + "// v2\n"}

			onMain(func() { tc.start(a, findInd(a, key)) })
			if _, bad, text := c.tool("pine_write", change); !bad || readFile(t, file) != aiStrat {
				t.Fatalf("changed while live: %s", text)
			}
			if got, _, text := c.tool("pine_read", map[string]any{"name": "S"}); got["locked"] == nil {
				t.Fatalf("not said to be locked: %s", text)
			}
			onMain(func() { tc.stop(a, findInd(a, key)) })
			if _, bad, text := c.tool("pine_write", change); bad || readFile(t, file) == aiStrat {
				t.Fatalf("not changed once stopped: %s", text)
			}
		})
	}
}

// An indicator on the chart may not turn into a strategy while the signal
// webhook is on: it would start sending signals.
func TestMCPMakesNoSignaller(t *testing.T) {
	a, _ := customApp(t)
	a.set.AIScripts = true
	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://example.com/hook"
	c, _ := serveScripts(t, a)
	for _, src := range []string{aiBefore, aiAfter} {
		if _, bad, text := c.tool("pine_write", map[string]any{"name": "线", "source": src}); bad {
			t.Fatalf("an indicator: %s", text)
		}
	}
	if _, bad, text := c.tool("pine_write", map[string]any{"name": "线", "source": aiStrat}); !bad || !strings.Contains(text, "webhook") {
		t.Fatalf("became a strategy: %s", text)
	}
}

// The switch is the machine's own: another's setup cannot turn it on, and
// the key leaves with none.
func TestMCPKeyStaysHere(t *testing.T) {
	from := defaultSettings()
	from.LocalAPIKey, from.AIScripts = "theirs", true
	if got := machineOwn(from, settings{LocalAPIKey: "ours"}); got.LocalAPIKey != "ours" || got.AIScripts {
		t.Fatalf("key %q, switch %v", got.LocalAPIKey, got.AIScripts)
	}
}

func TestMCPSettingsShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS is not set")
	}
	t.Cleanup(func() { lang.Set("") })
	for _, tag := range []string{"", "en"} {
		for _, dark := range []bool{true, false} {
			lang.Set(tag)
			a := testApp()
			a.set.LocalAPI, a.set.AIScripts, a.apiAddr = true, true, "127.0.0.1:19836"
			tt := ui.NewTesterWith(a.render, 1320, 820, ui.TesterOptions{Dark: dark})
			tt.SetScale(2)
			tt.Frame()
			a.openSettingsPage("本地接口")
			tt.Frame()
			tt.Frame()
			tt.Wheel(testPoint(760, 500), 0, 2000, false, 0)
			tt.Frame()
			shot(t, tt, "mcp-settings-"+map[bool]string{true: "dark", false: "light"}[dark]+"-"+map[string]string{"": "zh", "en": "en"}[tag])
		}
	}
}
