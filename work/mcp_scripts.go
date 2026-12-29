package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"candle/lang"
	"candle/pine"
)

// The tools for the user's Pine scripts, over MCP and HTTP. The chart's tools
// read what is on screen; these read the user's own code and change it, so
// they also ask for the key in the command the settings give, and saving is
// off until the user turns it on there.

const (
	maxMCPScript = 256 << 10
	backupDir    = "backup" // in the scripts' folder, whose watcher skips folders
)

func init() {
	name := map[string]any{"type": "string", "description": "the script's name: its file's in the scripts folder, without .pine"}
	mcpTools = append(mcpTools, mcpTool{
		Name:        "pine_read",
		Description: "The user's own Pine scripts (indicators and strategies). Without a name, lists them all: title, compile error, whether it is on the active chart and the runtime error it stops with there, and why it may not be changed if so. With a name, that script with its source.",
		Schema:      mcpObject(map[string]any{"name": name}),
		Call:        mcpReadScript,
	}, mcpTool{
		Name:        "pine_write",
		Description: "Compiles a Pine script and saves it to the user's scripts, over the one of that name or as a new one. Charts showing it update at once, and the answer has the runtime error it stops with on the active chart. A script that does not compile is not saved: the error says the line and column. The version before is kept in the scripts folder's backup folder. With check_only it compiles and saves nothing.",
		Schema: mcpObject(map[string]any{
			"name":       name,
			"source":     map[string]any{"type": "string", "description": "the whole script"},
			"check_only": map[string]any{"type": "boolean", "default": false, "description": "compile only"},
		}, "name", "source"),
		Call: mcpWriteScript,
	})
}

// mcpAuth keys a request's Authorization header in its context.
type mcpAuth struct{}

// errNoAPIKey is a script tool called without the key.
var errNoAPIKey = errors.New("no valid OpenBar key")

// withAPIAuth is r's context with its Authorization header.
func withAPIAuth(r *http.Request) context.Context {
	return context.WithValue(r.Context(), mcpAuth{}, r.Header.Get("Authorization"))
}

// ensureLocalAPIKey makes the key once. It reports whether it did.
func (a *application) ensureLocalAPIKey() bool {
	if a.set.LocalAPIKey != "" {
		return false
	}
	a.set.LocalAPIKey = rand.Text()
	return true
}

// mcpScriptAccess refuses a client without the key, and one that is to save
// while the user has not allowed it.
func (a *application) mcpScriptAccess(ctx context.Context, write bool) error {
	auth, _ := ctx.Value(mcpAuth{}).(string)
	var fail error
	err := a.callMain(ctx, func() {
		page := lang.T("设置") + " › " + lang.T("本地接口")
		switch {
		case a.set.LocalAPIKey == "" || subtle.ConstantTimeCompare([]byte(auth), []byte("Bearer "+a.set.LocalAPIKey)) != 1:
			fail = fmt.Errorf("this client has %w, which the script tools need. Ask the user to copy the MCP command in OpenBar's %s: run it again for an MCP client (after `claude mcp remove openbar`), or send its Authorization: Bearer <key> header over HTTP", errNoAPIKey, page)
		case write && (!a.set.AIScripts || a.editing && !a.aiScriptsBefore):
			fail = fmt.Errorf("the user has not allowed AI to change scripts. Ask them to tick “%s” in OpenBar's %s and press %s. Nothing was saved", lang.T("允许 AI 修改脚本"), page, lang.T("确认"))
		}
	})
	return cmp.Or(err, fail)
}

type mcpScript struct {
	Name         string `json:"name"`
	Title        string `json:"title"`
	Strategy     bool   `json:"strategy"`
	CompileError string `json:"compileError,omitempty"`
	OnChart      bool   `json:"onActiveChart"`
	RuntimeError string `json:"runtimeError,omitempty"`
	Locked       string `json:"locked,omitempty"`
	Source       string `json:"source,omitempty"`
}

func (a *application) mcpScriptOf(k *indKind) mcpScript {
	s := mcpScript{Name: strings.TrimPrefix(k.key, "pine:"), Title: k.name, CompileError: k.broken}
	s.Strategy = k.script != nil && k.script.IsStrategy
	s.Locked = a.scriptLock(k.key, s.Strategy)
	a.on(a.activeCell(), func() {
		for i := range a.indicators {
			ind := &a.indicators[i]
			if ind.Kind != k.key {
				continue
			}
			s.OnChart = true
			if ind.Hidden || k.script == nil || s.RuntimeError != "" {
				continue
			}
			err := a.seriesFor(ind).vm.Err
			if err == nil {
				continue
			}
			s.RuntimeError = err.Error()
			if e, ok := err.(*pine.RunError); ok {
				s.RuntimeError = fmt.Sprintf("at bar_index %d: %s", e.Bar, e.Msg)
			}
		}
	})
	return s
}

func mcpReadScript(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var args struct{ Name string }
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	if err := a.mcpScriptAccess(ctx, false); err != nil {
		return nil, err
	}
	var out any
	var fail error
	err := a.callMain(ctx, func() {
		if args.Name == "" {
			list := []mcpScript{}
			for _, k := range customList() {
				list = append(list, a.mcpScriptOf(k))
			}
			out = map[string]any{"scripts": list}
			return
		}
		k := customs["pine:"+args.Name]
		if k == nil {
			fail = fmt.Errorf("no script is named %q: call pine_read without a name for the list", args.Name)
			return
		}
		src, err := os.ReadFile(k.custom)
		if err != nil {
			fail = err
			return
		}
		s := a.mcpScriptOf(k)
		s.Source = strings.TrimPrefix(string(src), "\ufeff") // Notepad's, which the compiler does not take
		out = s
	})
	return out, cmp.Or(err, fail)
}

func mcpWriteScript(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
	var args struct {
		Name, Source string
		CheckOnly    bool `json:"check_only"`
	}
	if err := mcpArgs(raw, &args); err != nil {
		return nil, err
	}
	if err := a.mcpScriptAccess(ctx, !args.CheckOnly); err != nil {
		return nil, err
	}
	args.Source = strings.TrimPrefix(args.Source, "\ufeff")
	if len(args.Source) > maxMCPScript {
		return nil, fmt.Errorf("the script is %d bytes, over the limit of %d. Nothing was saved", len(args.Source), maxMCPScript)
	}
	script, err := pine.Compile(args.Source)
	if err != nil {
		return nil, fmt.Errorf("it does not compile, so nothing was saved. %s", scriptProblem(args.Source, err))
	}
	out := struct {
		mcpScript
		Saved    bool     `json:"saved"`
		Backup   string   `json:"backup,omitempty"`
		Warnings []string `json:"warnings,omitempty"`
	}{mcpScript: mcpScript{Name: args.Name, Title: script.Title, Strategy: script.IsStrategy}}
	for _, w := range script.Warnings {
		out.Warnings = append(out.Warnings, scriptProblem(args.Source, w))
	}
	if args.CheckOnly {
		return out, nil
	}
	var fail error
	err = a.callMain(ctx, func() {
		var k *indKind
		if k, out.Backup, fail = a.saveAIScript(args.Name, args.Source, script.IsStrategy); fail == nil {
			out.mcpScript, out.Saved = a.mcpScriptOf(k), true
		}
	})
	return out, cmp.Or(err, fail)
}

// scriptProblem is a compile error or warning with where in src it is.
func scriptProblem(src string, err error) string {
	e, ok := err.(*pine.Error)
	if !ok {
		return err.Error()
	}
	before := src[:min(max(e.Start, 0), len(src))]
	col := utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]) + 1
	return fmt.Sprintf("Line %d, column %d: %s", pine.Line(src, e.Start), col, e.Msg)
}

// saveAIScript saves src, which compiles, to the script named name and says
// so on the chart. It returns the script and where the version before is.
func (a *application) saveAIScript(name, src string, strategy bool) (*indKind, string, error) {
	dir, key := a.indicatorsDir(), "pine:"+name
	if dir == "" {
		return nil, "", errors.New("OpenBar has no scripts folder")
	}
	old := customs[key]
	if why := a.scriptLock(key, strategy || old != nil && old.script != nil && old.script.IsStrategy); why != "" {
		return nil, "", errors.New(why + " Nothing was saved. Save the change under another name, or ask the user to stop that first")
	}
	if a.ed != nil && a.ed.key == key {
		return nil, "", errors.New("the user has this script open in OpenBar's editor. Ask them to close it first. Nothing was saved")
	}
	if old == nil {
		if err := newScriptName(dir, name); err != nil {
			return nil, "", err
		}
		if _, err := a.writeScript(filepath.Join(dir, name+".pine"), src); err != nil {
			return nil, "", err
		}
		k := customs[key]
		// A strategy is the user's to add: on a chart it may take the id an
		// auto-trading run follows, or post to the signal webhook.
		if strategy {
			a.notify(lang.F("AI 新建了策略「%s」，在「指标 › 自定义」里添加", k.name), key)
			return k, "", nil
		}
		if !a.onAnyChart(key) {
			a.addIndicator(k)
		}
		a.notify(lang.F("已把「%s」加到图上", k.name), key)
		return k, "", nil
	}
	info, err := os.Lstat(old.custom)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%s is a link, not a file in the scripts folder. Nothing was saved", filepath.Base(old.custom))
	}
	was, err := os.ReadFile(old.custom)
	if err != nil {
		return nil, "", err
	}
	if string(was) == src {
		return old, "", nil
	}
	backup := filepath.Join(backupDir, name+" "+time.Now().Format("20060102-150405.000000")+".pine")
	if err := keepBackup(filepath.Join(dir, backup), was); err != nil {
		return nil, "", fmt.Errorf("the version before could not be kept, so nothing was saved: %w", err)
	}
	if _, err := a.writeScript(old.custom, src); err != nil {
		return nil, "", err
	}
	k := customs[key]
	a.notify(lang.F("AI 改了「%s」，上一版在脚本文件夹的 backup 里", k.name), key)
	return k, filepath.ToSlash(backup), nil
}

func keepBackup(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return cmp.Or(err, f.Close())
}

// windowsDevice is a name Windows opens a device for, whatever follows its
// first dot. The folder may be synced to Windows, so no system takes one.
var windowsDevice = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[0-9¹²³]) *(\.|$)`)

// newScriptName refuses a name that is not a plain, unused file name in dir.
func newScriptName(dir, name string) error {
	if name == "" || fileName(name) != name || windowsDevice.MatchString(name) {
		return fmt.Errorf("%q cannot name a script: use up to 60 letters, digits, spaces, - or _, with no path and no Windows device name. Nothing was saved", name)
	}
	// The file system has the last word: it may ignore case.
	if _, err := os.Lstat(filepath.Join(dir, name+".pine")); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("a file named like %s.pine is there already: call pine_read for the scripts' exact names. Nothing was saved", name)
	}
	return nil
}

// scriptLock is why an assistant may not change the script keyed key, or ""
// when it may: a run places real orders by it, or its signals or alerts go
// out to a webhook, which may trade on them. strategy is whether it is a
// strategy, or is to become one.
func (a *application) scriptLock(key string, strategy bool) string {
	for _, run := range append([]autoTradeRuntime{a.autoTrade}, a.autoRuns...) {
		if run.On && a.runFollows(&run, key) {
			return fmt.Sprintf("It is running live: automatic trading places real orders by it on %s %s.", run.Symbol, run.Interval)
		}
	}
	for _, c := range a.allCells() {
		for i := range c.indicators {
			ind := &c.indicators[i]
			if !strategy || ind.Kind != key {
				continue
			}
			keys := []string{""}
			for _, run := range a.findAutoRunsForChart(ind.ID, c.symbol, c.interval) {
				keys = append(keys, run.Key)
			}
			if slices.ContainsFunc(keys, func(k string) bool {
				on, hook, _ := a.signalAlertSettings(k, strategyEntry{ind: ind}, c.symbol, c.interval)
				return on && strings.TrimSpace(hook) != ""
			}) {
				return fmt.Sprintf("It is a strategy on the %s %s chart while the strategy signal webhook is on, so its signals are sent out.", c.symbol, c.interval)
			}
		}
	}
	for _, al := range a.set.Alerts {
		if al.Active && al.Webhook != "" && slices.ContainsFunc(al.parts(), func(p alertPart) bool { return p.IndKind == key }) {
			return fmt.Sprintf("An active alert on %s sends its signals to a webhook.", al.Symbol)
		}
	}
	return ""
}

// runFollows is whether run trades by the script keyed key. Indicators' ids
// are a chart's own, so it looks on the run's chart; when no chart shows the
// run's market now, on any, as the run goes on once its chart is back.
func (a *application) runFollows(run *autoTradeRuntime, key string) bool {
	bound, elsewhere := false, false
	for _, c := range a.allCells() {
		here := c.symbol == run.Symbol && c.interval == run.Interval
		for _, ind := range c.indicators {
			if run.IndID > 0 && ind.ID != run.IndID {
				continue
			}
			if here && ind.Kind == key {
				return true
			}
			bound = bound || here
			elsewhere = elsewhere || ind.Kind == key
		}
	}
	return !bound && elsewhere
}
