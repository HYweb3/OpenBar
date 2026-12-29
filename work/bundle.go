package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"candle/lang"
)

// A bundle is OpenBar's setup in one JSON file, for another machine to
// take: the settings, with the watchlists, workspaces, indicator templates,
// drawings, alerts and notes they hold, and the user's own Pine scripts.
// What is this machine's alone stays out (machineOwn). The settings export
// one and import one; a sync folder merges them item by item: see sync.go.
type configBundle struct {
	App      string            `json:"app"`
	Version  int               `json:"version"`
	Saved    time.Time         `json:"saved"`
	Settings json.RawMessage   `json:"settings"`
	Scripts  map[string]string `json:"scripts,omitempty"` // by file name in the indicators folder
}

const bundleApp, bundleVersion = "OpenBar", 1

// machineOwn is s with what is this machine's alone as from has it: the
// 快期 login, the mail account, the OANDA account and its token, the Twelve Data key, the proxy, the local API and the sync
// folder. A token trades the account, live ones included, so it stays with
// the machine the settings page says keeps it: never in an export, never in
// a sync folder in the clear (sync_secrets.go seals them there).
func machineOwn(s, from settings) settings {
	s.TqUser, s.TqPass, s.TqPassIn = from.TqUser, from.TqPass, from.TqPassIn
	s.Oanda, s.Proxy, s.Mail = from.Oanda, from.Proxy, from.Mail
	s.TwelveData.Key, s.TwelveData.KeyIn = from.TwelveData.Key, from.TwelveData.KeyIn
	s.LocalAPI, s.LocalAPIPort = from.LocalAPI, from.LocalAPIPort
	s.LocalAPIKey, s.AIScripts = from.LocalAPIKey, from.AIScripts
	s.SyncDir, s.SyncTo, s.SyncAt = from.SyncDir, from.SyncTo, from.SyncAt
	s.TradeNotify.Webhook = from.TradeNotify.Webhook
	s.AutoTrade.SignalWebhook = from.AutoTrade.SignalWebhook
	return s
}

// bundle is the setup as it is, saved at saved. It leaves this machine, so its alerts have no
// webhooks: the address alone lets anyone post to a Discord or Slack. One
// that had nothing else to tell by shows a toast instead.
func (a *application) bundle(saved time.Time) ([]byte, error) {
	s := a.current()
	s.Alerts = withoutWebhooks(s.Alerts)
	return a.bundleOf(s, saved)
}

// withoutWebhooks are alerts for another machine to have: see bundle.
func withoutWebhooks(alerts []priceAlert) []priceAlert {
	alerts = slices.Clone(alerts)
	for i := range alerts {
		al := &alerts[i]
		if hookOnly(*al) {
			al.NoToast = false
		}
		al.Webhook, al.WebhookErr = "", ""
	}
	return alerts
}

func hookOnly(al priceAlert) bool { return al.Webhook != "" && al.NoToast && al.NoDesktop }

// keepWebhooks gives alerts of a bundle that came without their webhooks the
// ones own, this machine's, have.
func keepWebhooks(alerts, own []priceAlert) {
	for i := range alerts {
		al := &alerts[i]
		if j := slices.IndexFunc(own, func(o priceAlert) bool { return o.ID == al.ID && o.Symbol == al.Symbol }); j >= 0 && al.Webhook == "" {
			al.Webhook = own[j].Webhook
			al.NoToast = al.NoToast || al.NoDesktop && hookOnly(own[j])
		}
	}
}

func (a *application) bundleOf(s settings, saved time.Time) ([]byte, error) {
	b := configBundle{App: bundleApp, Version: bundleVersion, Saved: saved}
	var err error
	if b.Settings, err = json.Marshal(machineOwn(s, settings{})); err != nil {
		return nil, err
	}
	if dir := a.indicatorsDir(); dir != "" {
		files, _ := readScripts(dir, nil)
		for p, f := range files {
			if b.Scripts == nil {
				b.Scripts = map[string]string{}
			}
			b.Scripts[filepath.Base(p)] = f.src
		}
	}
	return json.MarshalIndent(b, "", "  ")
}

// parseBundle reads a bundle, refusing what is not one this version takes.
func parseBundle(data []byte) (configBundle, settings, error) {
	var b configBundle
	if err := json.Unmarshal(data, &b); err != nil || b.App != bundleApp {
		return b, settings{}, errors.New(lang.T("这不是 OpenBar 的配置文件"))
	}
	if !bytes.HasPrefix(bytes.TrimSpace(b.Settings), []byte("{")) { // a sync folder's file, for one
		return b, settings{}, errors.New(lang.T("配置文件里没有设置"))
	}
	if b.Version < 1 || b.Version > bundleVersion {
		return b, settings{}, errors.New(lang.T("这个配置文件来自更新版本的 OpenBar，请先升级"))
	}
	for name := range b.Scripts {
		if !scriptFileName(name) {
			return b, settings{}, errors.New(lang.F("配置文件里的脚本名不对：%s", name))
		}
	}
	return b, parseSettings(b.Settings), nil
}

// scriptFileName is whether name is a script's in the indicators folder, and
// not a way out of it.
func scriptFileName(name string) bool {
	return name == filepath.Base(name) && !strings.ContainsAny(name, "/\\") && !strings.HasPrefix(name, ".") && strings.EqualFold(filepath.Ext(name), ".pine")
}

// takeBundle makes b, with its settings s, the setup here: its scripts go
// into the indicators folder, over those named alike, then its settings
// over these, but for this machine's own, the charts opening again on
// theirs. The scripts written, nothing else can fail halfway.
func (a *application) takeBundle(b configBundle, s settings) error {
	dir := a.indicatorsDir()
	if len(b.Scripts) > 0 {
		if dir == "" {
			return errors.New(lang.T("没有放指标的文件夹"))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		for name, src := range b.Scripts {
			if err := writeAtomic(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				return err
			}
		}
	}
	a.closeWindows()
	a.enter(a.mainWindow())
	for _, c := range a.allCells() { // the tabs not shown keep their feeds too
		a.on(c, a.park)
	}
	keepWebhooks(s.Alerts, a.set.Alerts)
	a.set = machineOwn(s, a.set)
	a.twelve.Key = a.set.TwelveData.key() // this machine's key, used as the bundle prefers
	// A bundle holds the one chart area: its charts are the one tab.
	a.set.Tab, a.set.Tabs, a.set.Windows = 0, nil, nil
	a.set.Tabs = tabsOf(a.set)
	applyTheme(a.set.Chart.Theme)
	a.cells = nil
	for _, cs := range a.set.Charts {
		a.cells = append(a.cells, newCell(cs, a.set.Chart))
	}
	a.tabs = []*tab{{tabSettings: a.set.Tabs[0], cells: a.cells}}
	a.active, a.maxed, a.sel, a.creating, a.paper = a.set.Active, -1, 0, nil, paperForm{}
	a.cell = a.activeCell()
	a.nextID, a.alertID, a.noteID = maxDrawingID(a.set.Drawings, a.set.Alerts), maxAlertID(a.set.Alerts), maxNoteID(a.set.Notes)
	if dir != "" {
		files, _ := readScripts(dir, nil)
		a.takeScripts(files, true) // on the charts where the settings have them, and fixed there
	}
	for _, c := range a.cells[:a.shownCells()] {
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
	if a.stopWatch != nil { // following quotes: now the bundle's watchlist's and alerts'
		a.watchQuotes()
	}
	return nil
}

// exportBundle saves the setup where the user says.
func (a *application) exportBundle() {
	if a.syncer.saveFile == nil {
		return
	}
	data, err := a.bundle(time.Now().UTC())
	path := ""
	if err == nil {
		path, err = a.syncer.saveFile("OpenBar-"+time.Now().Format("20060102")+".json", data)
	}
	switch {
	case err != nil:
		a.notify(lang.F("配置没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出配置：%s", path), "")
	}
}

// importBundle takes the bundle the user picks, the setup it replaces kept
// beside the settings (backup). The settings dialog it is picked from
// closes: what it showed is gone.
func (a *application) importBundle() {
	if a.syncer.openFile == nil {
		return
	}
	data, err := a.syncer.openFile()
	if err != nil {
		a.notify(lang.F("配置没导入：%s", err), "")
		return
	}
	if data == nil {
		return
	}
	b, s, err := parseBundle(data)
	if err == nil {
		err = a.replaceSetup(b, s)
	}
	if err != nil {
		a.notify(lang.F("配置没导入：%s", err), "")
		return
	}
	a.save()
}

// replaceSetup closes the settings dialog and takes b, the setup there was
// written to a backup first.
func (a *application) replaceSetup(b configBundle, s settings) error {
	backup := a.backup()
	a.editing, a.dialog = false, false
	if err := a.takeBundle(b, s); err != nil {
		return err
	}
	if backup != "" {
		a.notify(lang.F("已换成另一份配置，原来的备份在 %s", backup), "")
	} else {
		a.notify(lang.T("已换成另一份配置"), "")
	}
	return nil
}

// backup writes the setup as it is beside the settings file, before
// another's replaces it, and returns where; "" when it could not. It stays on
// this machine, for its user alone, so its alerts keep their webhooks.
func (a *application) backup() string {
	if a.file == "" {
		return ""
	}
	path := filepath.Join(filepath.Dir(a.file), "OpenBar-backup.json")
	data, err := a.bundleOf(a.current(), time.Now().UTC())
	if err != nil || writeAtomic(path, data, 0o600) != nil {
		return ""
	}
	return path
}

// usableDir is why the setup cannot sync through dir, nil when it can.
func usableDir(dir string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return errors.New(lang.F("找不到文件夹 %s", dir))
	}
	f, err := os.CreateTemp(dir, ".openbar-*")
	if err != nil {
		return errors.New(lang.F("这个文件夹写不进去：%s", err))
	}
	f.Close()
	os.Remove(f.Name())
	return nil
}
