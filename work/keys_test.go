package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// openKeysPage opens the settings on 快捷键, as the user does.
func openKeysPage(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, lang.T("图表设置"))
	click(t, tt, lang.T("快捷键"))
}

// record clicks the key shown for c and presses k.
func record(t *testing.T, tt *ui.Tester, a *application, c cmdID, k ui.KeyShortcut) {
	t.Helper()
	click(t, tt, a.keyOf(c).String())
	tt.Key(k.Mods, k.Key)
	tt.Frame()
}

var altJ = ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyJ}

func TestKeysPageListsEveryShortcut(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	openKeysPage(t, tt)
	for c := range cmdCount {
		if !tt.HasText(lang.T(commands[c].name)) || !tt.HasText(commands[c].def.String()) {
			t.Errorf("no row for %s with %s", commands[c].name, commands[c].def)
		}
	}
	for _, g := range fixedKeys {
		for _, f := range g.keys {
			if !tt.HasText(f.name) {
				t.Errorf("no row for %s", f.name)
			}
			for i, k := range f.keys {
				if f.span && i != 0 && i != len(f.keys)-1 {
					continue
				}
				if !tt.HasText(k.String()) && !tt.HasText(keyWords[k]) {
					t.Errorf("%s has no cap for %s", f.name, k)
				}
			}
		}
	}
}

func TestRebindRunsTheNewKeyEverywhere(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	old := a.keyOf(cmdScreener)
	openKeysPage(t, tt)
	record(t, tt, a, cmdScreener, altJ)
	click(t, tt, lang.T("确认"))

	tt.Key(old.Mods, old.Key)
	tt.Frame()
	if a.scr.Open {
		t.Fatalf("%s still opens the screener", old)
	}
	tt.Key(altJ.Mods, altJ.Key)
	tt.Frame()
	if !a.scr.Open {
		t.Fatalf("%s does not open the screener", altJ)
	}
	a.scr.Open = false
	a.publishUI()
	tt.Frame()
	click(t, tt, lang.T("工具"))
	if !tt.HasText(altJ.String()) || tt.HasText(old.String()) {
		t.Errorf("the tools menu does not show %s in place of %s", altJ, old)
	}

	// Only the key changed is kept, and it binds the next start.
	saved := loadSettings(a.file)
	if len(saved.Keys) != 1 || saved.Keys["screener"] != altJ {
		t.Fatalf("settings keep %v", saved.Keys)
	}
	b := testAppFrom(saved)
	tb := newTester(b, false)
	tb.Key(altJ.Mods, altJ.Key)
	tb.Frame()
	if !b.scr.Open {
		t.Fatalf("after loading the settings %s does not open the screener", altJ)
	}
}

func TestKeyTakenIsRefused(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	openKeysPage(t, tt)
	for _, c := range []struct {
		k  ui.KeyShortcut
		by string
	}{
		{a.keyOf(cmdStrategy), commands[cmdStrategy].name},
		{keyUndo.keys[0], keyUndo.name},
	} {
		record(t, tt, a, cmdAlerts, c.k)
		if msg := lang.F("已被「%s」占用", lang.T(c.by)); !tt.HasText(msg) {
			t.Errorf("%s: no %q among %q", c.k, msg, tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
	click(t, tt, lang.T("确认"))
	if k := a.keyOf(cmdAlerts); k != commands[cmdAlerts].def || len(a.set.Keys) != 0 {
		t.Fatalf("alerts bound to %s, keys %v", k, a.set.Keys)
	}
	tt.Key(commands[cmdAlerts].def.Mods, commands[cmdAlerts].def.Key)
	tt.Frame()
	if !a.alertsOpen {
		t.Fatal("the alerts' own key no longer opens them")
	}
}

func TestKeysReset(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	openKeysPage(t, tt)
	record(t, tt, a, cmdAlerts, altJ)
	if a.keyOf(cmdAlerts) != altJ {
		t.Fatalf("alerts bound to %s", a.keyOf(cmdAlerts))
	}
	click(t, tt, lang.F("恢复「%s」的默认快捷键", lang.T(commands[cmdAlerts].name)))
	if a.keyOf(cmdAlerts) != commands[cmdAlerts].def || len(a.set.Keys) != 0 {
		t.Fatalf("after its reset alerts bound to %s, keys %v", a.keyOf(cmdAlerts), a.set.Keys)
	}

	record(t, tt, a, cmdAlerts, altJ)
	record(t, tt, a, cmdNotes, ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyU})
	click(t, tt, lang.T("恢复默认"))
	if len(a.set.Keys) != 0 || !tt.HasText(commands[cmdAlerts].def.String()) {
		t.Fatalf("after 恢复默认 keys %v", a.set.Keys)
	}

	record(t, tt, a, cmdAlerts, altJ)
	click(t, tt, lang.T("取消"))
	if len(a.set.Keys) != 0 {
		t.Fatalf("取消 kept %v", a.set.Keys)
	}
}

// TestKeysShots saves the page, light and dark, in Chinese and English,
// with a key refused, to look at: CANDLE_SHOTS names the folder.
func TestKeysShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	t.Cleanup(func() { lang.Set("") })
	for _, en := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			name := map[bool]string{false: "zh", true: "en"}[en] + "-" + map[bool]string{false: "light", true: "dark"}[dark]
			lang.Set(map[bool]string{false: "", true: "en"}[en])
			a := testApp()
			tt := newTester(a, dark)
			openKeysPage(t, tt)
			shot(t, tt, "keys-"+name)
			record(t, tt, a, cmdWatch, keyUndo.keys[0])
			shot(t, tt, "keys-refused-"+name)
			tt.Key(0, ui.KeyEscape)
			tt.Scroll(testPoint(700, 500), 0, 2000)
			tt.Frame()
			shot(t, tt, "keys-fixed-"+name)
		}
	}
}

// The lines' keys, TradingView's, take up their tools (#280): a second press
// keeps the tool in hand, one typing a text leaves it, and a key the user
// gave another command before stays that one's.
func TestLineToolKeys(t *testing.T) {
	a, tt := drawApp(t)
	for i, c := range []struct {
		key  ui.Key
		kind string
	}{{ui.KeyT, "trend"}, {ui.KeyH, "hline"}, {ui.KeyV, "vline"}, {ui.KeyC, "cross"}} {
		press(tt, ui.Alt, c.key)
		press(tt, ui.Alt, c.key)
		if a.tool != c.kind {
			t.Fatalf("Alt+%v twice: tool %q, want %s", c.key, a.tool, c.kind)
		}
		clickPlot(tt, a, 300+40*float32(i), 200)
		if c.kind == "trend" {
			clickPlot(tt, a, 500, 260)
		}
		if ds := drawings(a); len(ds) != i+1 || ds[i].Kind != c.kind {
			t.Fatalf("Alt+%v drew %+v", c.key, ds)
		}
	}

	clickTool(t, tt, "文字")
	clickPlot(tt, a, 600, 400)
	if !tt.Focused("文字内容") {
		t.Fatal("the text just drawn does not take the keys")
	}
	press(tt, ui.Alt, ui.KeyT)
	if a.tool != "" || a.selected() == nil {
		t.Fatalf("Alt+T while typing took up %q", a.tool)
	}

	set := defaultSettings()
	set.Keys = keyBinds{"alerts": ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyT}}
	b := testAppFrom(set)
	tb := newTester(b, true)
	press(tb, ui.Alt, ui.KeyT)
	if !b.alertsOpen || b.tool != "" || b.toolKey("trend") != "" {
		t.Fatalf("Alt+T bound to the alerts: open %v, tool %q, the trend line's key %q", b.alertsOpen, b.tool, b.toolKey("trend"))
	}
}
