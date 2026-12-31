package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The keyboard's shortcuts, all of them listed in the settings' 快捷键 page.
// Commands are the app's own, run from anywhere the chart takes the keys;
// the user binds each to a key of their own there. The fixed keys go with
// what is being done (a drawing, the replay, the list, the window's zoom)
// and stay as they are. Every tip and menu writing a key takes it from here.

// cmdID is a command the user can bind a key to.
type cmdID int

const (
	cmdSearch cmdID = iota
	cmdNewTab
	cmdAlerts
	cmdStrategy
	cmdOrderBook
	cmdGoto
	cmdNotes
	cmdMarketMap
	cmdTree
	cmdScreener
	cmdWatch
	cmdResetChart
	cmdTrend
	cmdHLine
	cmdVLine
	cmdCross
	cmdCount
)

// command is a command's row: id keys it in the settings file, name says it
// (a lang key), def is its key until the user binds another.
type command struct {
	id   string
	name string
	def  ui.KeyShortcut
	run  func(a *application)
}

var commands [cmdCount]command

// Set here, as a command can open a window, whose keys run commands.
func init() {
	commands = [cmdCount]command{
		cmdSearch:     {"search", "搜索品种", ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyK}, func(a *application) { a.openSymSearch("") }},
		cmdNewTab:     {"new-tab", "克隆当前标签", ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyT}, (*application).cloneTab},
		cmdAlerts:     {"alerts", "价格警报", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyA}, func(a *application) { a.openAlerts(0) }},
		cmdStrategy:   {"strategy", "策略回测", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyB}, func(a *application) { a.openStrategyTester(0) }},
		cmdOrderBook:  {"order-book", "盘口深度", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyD}, (*application).toggleOrderBook},
		cmdGoto:       {"goto", "转到日期", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyG}, (*application).openGoto},
		cmdNotes:      {"notes", "交易笔记", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyN}, (*application).openNotes},
		cmdMarketMap:  {"market-map", "市场热力图", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyM}, (*application).openMarketMap},
		cmdTree:       {"tree", "对象树", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyO}, (*application).openTree},
		cmdScreener:   {"screener", "技术扫描器", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyS}, (*application).openScreener},
		cmdWatch:      {"watch", "加入或移出自选", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyW}, (*application).toggleWatchCurrent},
		cmdResetChart: {"reset-chart", "重置图表", ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyR}, (*application).resetView},
		// The lines' keys are TradingView's.
		cmdTrend: {"draw-trend", "趋势线", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyT}, func(a *application) { a.takeTool("trend") }},
		cmdHLine: {"draw-hline", "水平线", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyH}, func(a *application) { a.takeTool("hline") }},
		cmdVLine: {"draw-vline", "垂直线", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyV}, func(a *application) { a.takeTool("vline") }},
		cmdCross: {"draw-cross", "十字线|画线", ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyC}, func(a *application) { a.takeTool("cross") }},
	}
}

// toolCmds are the commands taking up a drawing tool, by the tool's kind.
var toolCmds = map[string]cmdID{"trend": cmdTrend, "hline": cmdHLine, "vline": cmdVLine, "cross": cmdCross}

// toolKey writes the key that takes up the drawing tool kind, "" for none.
func (a *application) toolKey(kind string) string {
	if c, ok := toolCmds[kind]; ok {
		return a.keyOf(c).String()
	}
	return ""
}

// toolTip is a drawing tool's name with its key, kept to the key bound now.
func (a *application) toolTip(tl drawTool) func() string {
	return modelValue(a, func() string { return withKey(lang.T(tl.label), a.toolKey(tl.kind)) }).Get
}

// takeTool takes up a drawing tool by its key: never puts it down, as a
// second press or the key held would, nor in the middle of a drag or while
// text is typed, where Windows and Linux hand Alt and a letter on.
func (a *application) takeTool(kind string) {
	if a.tool != kind && a.drag == dragNone && !a.typing() && !ui.Current().FocusTakesText() {
		a.pickTool(kind)
	}
}

// keyBinds are the keys the user bound in place of commands' defaults, by
// command id: only those changed, a zero KeyShortcut for none. The file
// keeps each as an accelerator, "Alt+J"; one no longer read is dropped.
type keyBinds map[string]ui.KeyShortcut

func (b keyBinds) MarshalJSON() ([]byte, error) {
	m := make(map[string]string, len(b))
	for id, k := range b {
		m[id] = k.Accelerator()
	}
	return json.Marshal(m)
}

func (b *keyBinds) UnmarshalJSON(data []byte) error {
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	*b = keyBinds{}
	for id, acc := range m {
		if k, err := ui.ParseKeyShortcut(acc); err == nil {
			(*b)[id] = k
		}
	}
	return nil
}

// keyOf is the key that runs c now: none when the user gave its default to
// another command, as before c had it.
func (a *application) keyOf(c cmdID) ui.KeyShortcut {
	if k, ok := a.set.Keys[commands[c].id]; ok {
		return k
	}
	for _, k := range a.set.Keys {
		if k == commands[c].def {
			return ui.KeyShortcut{}
		}
	}
	return commands[c].def
}

// bindKey binds k to c, keeping only what differs from the default.
func (a *application) bindKey(c cmdID, k ui.KeyShortcut) {
	if k == commands[c].def {
		delete(a.set.Keys, commands[c].id)
		return
	}
	if a.set.Keys == nil {
		a.set.Keys = keyBinds{}
	}
	a.set.Keys[commands[c].id] = k
}

// commandShortcuts registers the commands' keys.
func (a *application) commandShortcuts() {
	for c := range cmdCount {
		if c == cmdNewTab && a.chartWindow != a.mainWindow() {
			continue // the tabs are the main window's
		}
		if k := a.keyOf(c); !k.IsZero() {
			ui.Shortcut(k.Mods, k.Key, func() { commands[c].run(a) })
		}
	}
}

// withKey is a tip naming what label does, with the key that does it.
func withKey(label, key string) string {
	if key == "" {
		return label
	}
	return lang.F("%s（%s）", label, key)
}

// tip is withKey for a command.
func (a *application) tip(label string, c cmdID) string {
	return withKey(label, a.keyOf(c).String())
}

// fixedKey is a key that goes with what is being done: name says it (a
// lang key), keys are those that do it, the first the one menus show; span
// writes them as a range, first to last.
type fixedKey struct {
	name string
	keys []ui.KeyShortcut
	span bool
}

// on registers every key of f to do fn.
func (f fixedKey) on(fn func()) {
	for _, k := range f.keys {
		ui.Shortcut(k.Mods, k.Key, fn)
	}
}

// String writes f's keys, as the tips show them.
func (f fixedKey) String() string {
	if f.span {
		return f.keys[0].String() + " – " + f.keys[len(f.keys)-1].String()
	}
	parts := make([]string, len(f.keys))
	for i, k := range f.keys {
		parts[i] = k.String()
	}
	return strings.Join(parts, " / ")
}

func chord(mods ui.Modifiers, key ui.Key) ui.KeyShortcut { return ui.KeyShortcut{Mods: mods, Key: key} }

// keyRange is the keys from first to last with mods.
func keyRange(mods ui.Modifiers, first, last ui.Key) []ui.KeyShortcut {
	var ks []ui.KeyShortcut
	for k := first; k <= last; k++ {
		ks = append(ks, chord(mods, k))
	}
	return ks
}

// tabKeys are the keys to the tab beside: Ctrl and page everywhere, and on the
// Mac, whose keyboards may lack that, ⌥⌘ and arrow.
func tabKeys(page, arrow ui.Key) []ui.KeyShortcut {
	ks := []ui.KeyShortcut{chord(ui.Ctrl, page)}
	if runtime.GOOS == "darwin" {
		ks = append(ks, chord(ui.Cmd|ui.Alt, arrow))
	}
	return ks
}

var (
	keyZoomIn     = fixedKey{name: "放大", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyEqual), chord(ui.Cmd|ui.Shift, ui.KeyEqual)}}
	keyZoomOut    = fixedKey{name: "缩小", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyMinus)}}
	keyZoomReset  = fixedKey{name: "实际大小", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.Key0)}}
	keyShowTab    = fixedKey{name: "切换到第 1–8 个标签，9 为最后一个", keys: keyRange(ui.Cmd, ui.Key1, ui.Key9), span: true}
	keyPrevTab    = fixedKey{name: "上一个标签", keys: tabKeys(ui.KeyPageUp, ui.KeyLeft)}
	keyNextTab    = fixedKey{name: "下一个标签", keys: tabKeys(ui.KeyPageDown, ui.KeyRight)}
	keySettings   = fixedKey{name: "设置…", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyComma)}}
	keyNextSymbol = fixedKey{name: "下一个品种", keys: []ui.KeyShortcut{chord(0, ui.KeySpace), chord(0, ui.KeyDown)}}
	keyPrevSymbol = fixedKey{name: "上一个品种", keys: []ui.KeyShortcut{chord(ui.Shift, ui.KeySpace), chord(0, ui.KeyUp)}}
	keyTypeSearch = fixedKey{name: "输入代码打开品种搜索", keys: keyRange(0, ui.KeyA, ui.KeyZ), span: true}
	keyTypeIv     = fixedKey{name: "输入数字切换周期", keys: keyRange(0, ui.Key1, ui.Key9), span: true}
	keyUnwatch    = fixedKey{name: "将当前品种移出自选", keys: []ui.KeyShortcut{chord(0, ui.KeyDelete), chord(0, ui.KeyBackspace)}}
	keyDrawEsc    = fixedKey{name: "放下工具、取消选中", keys: []ui.KeyShortcut{chord(0, ui.KeyEscape)}}
	keyEndPath    = fixedKey{name: "结束路径", keys: []ui.KeyShortcut{chord(0, ui.KeyEnter)}}
	keyDelete     = fixedKey{name: "删除画线", keys: []ui.KeyShortcut{chord(0, ui.KeyDelete), chord(0, ui.KeyBackspace)}}
	keyUndo       = fixedKey{name: "撤销画线", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyZ)}}
	keyRedo       = fixedKey{name: "重做画线", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyY), chord(ui.Cmd|ui.Shift, ui.KeyZ)}}
	keyCopy       = fixedKey{name: "复制选中的画线", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyC)}}
	keyPaste      = fixedKey{name: "粘贴画线", keys: []ui.KeyShortcut{chord(ui.Cmd, ui.KeyV)}}
	keyReplayStep = fixedKey{name: "步进", keys: []ui.KeyShortcut{chord(ui.Shift, ui.KeyRight)}}
	keyReplayBack = fixedKey{name: "退一步", keys: []ui.KeyShortcut{chord(ui.Shift, ui.KeyLeft)}}
	keyPickCancel = fixedKey{name: "取消选择起点", keys: []ui.KeyShortcut{chord(0, ui.KeyEscape)}}
	keyDayBefore  = fixedKey{name: "前一天", keys: []ui.KeyShortcut{chord(0, ui.KeyLeft), chord(0, ui.KeyPageUp)}}
	keyDayAfter   = fixedKey{name: "后一天", keys: []ui.KeyShortcut{chord(0, ui.KeyRight), chord(0, ui.KeyPageDown)}}
)

// fixedGroup is a section of the fixed keys on the 快捷键 page.
type fixedGroup struct {
	name string
	keys []fixedKey
}

// fixedKeys are the fixed keys by what they go with. Settings (⌘,) is the
// macOS menu's only.
var fixedKeys []fixedGroup

func init() {
	window := []fixedKey{keyZoomIn, keyZoomOut, keyZoomReset, keyShowTab, keyPrevTab, keyNextTab}
	if runtime.GOOS == "darwin" {
		// The menu shows redo as the Mac writes it.
		keyRedo.keys[0], keyRedo.keys[1] = keyRedo.keys[1], keyRedo.keys[0]
		window = append(window, keySettings)
	}
	fixedKeys = []fixedGroup{
		{"窗口", window},
		{"自选列表", []fixedKey{keyNextSymbol, keyPrevSymbol, keyTypeSearch, keyTypeIv, keyUnwatch}},
		{"画线", []fixedKey{keyDrawEsc, keyEndPath, keyDelete, keyUndo, keyRedo, keyCopy, keyPaste}},
		{"回放", []fixedKey{keyReplayStep, keyReplayBack, keyPickCancel}},
		{"分时图", []fixedKey{keyDayBefore, keyDayAfter}},
	}
}

var keysIcon = svg("<rect x='1.5' y='3.5' width='13' height='9' rx='1.5'/><path d='M4 6.5h1M7.5 6.5h1M11 6.5h1M5 9.5h6'/>")

// keysPage, the settings' 快捷键, lists every key: a click on a command's
// and the next key pressed binds that one, a key taken refused; the fixed
// keys only show.
func (a *application) keysPage(t *ui.Theme, k palette) {
	keyRow := func(name string, controls func()) {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(36), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text(lang.T(name)).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0))
			ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(controls)
		})
	}
	section(t, "可修改的快捷键")
	sectionNote(t, "点一下快捷键再按新的组合键；Esc 取消，Delete 清除，已占用的键不接受。")
	for c := range cmdCount {
		cmd := commands[c]
		keyRow(cmd.name, func() {
			bound := modelValue(a, func() bool { _, ok := a.set.Keys[cmd.id]; return ok })
			ui.Show(bound.Get, func() {
				ui.Button(lang.T("重置")).Label(lang.F("恢复「%s」的默认快捷键", lang.T(cmd.name))).OnClick(func() {
					a.bindKey(c, cmd.def)
					a.settingsRevision++
					a.publishUI()
				})
			})
			key := ui.NewSignal(a.keyOf(c))
			ui.Watch(key.Get, func(v, _ ui.KeyShortcut) {
				if v != a.keyOf(c) {
					a.bindKey(c, v)
					a.publishUI()
				}
			})
			ui.ShortcutRecorder(key).Label(lang.T(cmd.name)).Placeholder(lang.T("未设置")).
				Validate(func(ks ui.KeyShortcut) error {
					if name := a.keyTaken(c, ks); name != "" {
						return errors.New(lang.F("已被「%s」占用", lang.T(name)))
					}
					return nil
				}).Style(s.Width(200))
		})
	}
	section(t, "固定快捷键")
	sectionNote(t, "这些键跟着正在做的事走：画线、回放、自选列表和窗口缩放，不能修改。")
	for _, g := range fixedKeys {
		ui.Text(lang.T(g.name)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(t.TextMuted), s.Padding(10, 0, 2, 0))
		for _, f := range g.keys {
			keyRow(f.name, func() {
				keys, between := f.keys, "/"
				if f.span {
					keys, between = []ui.KeyShortcut{f.keys[0], f.keys[len(f.keys)-1]}, "–"
				}
				for i, key := range keys {
					if i > 0 {
						ui.Text(between).Style(s.FontSize(12), s.TextColor(t.TextMuted))
					}
					keycap(t, k, key)
				}
			})
		}
	}
}

// keyWords are the keys a cap names in a word: the Mac's signs for them, ⎋ ⌫,
// are not on every keyboard.
var keyWords = map[ui.KeyShortcut]string{
	chord(0, ui.KeyEscape): "Esc", chord(0, ui.KeyEnter): "Enter", chord(0, ui.KeyDelete): "Delete", chord(0, ui.KeyBackspace): "Backspace",
}

// keycap is a key drawn as one on a keyboard, its lower edge thicker. It only
// shows: it takes no click.
func keycap(t *ui.Theme, k palette, key ui.KeyShortcut) {
	text := cmp.Or(keyWords[key], key.String())
	ui.Row().Style(s.Height(26), s.MinWidth(30), s.Padding(0, 8), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(5), s.Background(k.field), s.BorderColor(k.line), s.BorderWidth(1, 1, 2, 1)).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(t.Text), s.SingleLine(true))
	})
}

// keyTaken is the name of what k already does other than c, "" for nothing.
func (a *application) keyTaken(c cmdID, k ui.KeyShortcut) string {
	for o := range cmdCount {
		if o != c && a.keyOf(o) == k {
			return commands[o].name
		}
	}
	for _, g := range fixedKeys {
		for _, f := range g.keys {
			for _, fk := range f.keys {
				if fk == k {
					return f.name
				}
			}
		}
	}
	return ""
}
