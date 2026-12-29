package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A chartSnapshot is the chart shown, to hand to someone else: its market,
// bars, type, indicators with the user's own Pine scripts they run, the
// market's drawings and notes. It is built field by field from the chart,
// never from the settings, so no account, password, token or API key can
// ride along.
type chartSnapshot struct {
	App        string            `json:"app"`
	Kind       string            `json:"kind"`
	Version    int               `json:"version"`
	Symbol     string            `json:"symbol"`
	Interval   string            `json:"interval"`
	Type       string            `json:"type,omitempty"`
	Indicators []indicator       `json:"indicators,omitempty"`
	Scripts    map[string]string `json:"scripts,omitempty"` // by file name in the indicators folder
	Drawings   []drawing         `json:"drawings,omitempty"`
	Notes      []chartNote       `json:"notes,omitempty"`
}

const (
	snapshotKind, snapshotVersion = "chart", 1
	shareScheme                   = "openbar://chart/v1/"
	// A link longer than maxShareLink, or one unpacking past maxSnapshot,
	// is refused before it is read further: a small link can unzip huge.
	maxShareLink = 512 << 10
	maxSnapshot  = 4 << 20
)

// shareState is the 分享图表 dialog's.
type shareState struct {
	Open     bool
	Link     string // the link pasted to open
	Message  string
	Failed   bool
	rev      int                                            // bumped by each change the dialog shows
	saveFile func(name string, data []byte) (string, error) // where an export goes, "" for none
	openFile func() ([]byte, error)                         // what to import, nil for none
}

var shareIcon = svg("<circle cx='4' cy='8' r='2'/><circle cx='12' cy='3.5' r='2'/><circle cx='12' cy='12.5' r='2'/><path d='M5.8 7l4.4-2.5M5.8 9l4.4 2.5'/>")

// shareSnapshot is the active chart as a chartSnapshot.
func (a *application) shareSnapshot() chartSnapshot {
	sn := chartSnapshot{App: bundleApp, Kind: snapshotKind, Version: snapshotVersion,
		Symbol: a.symbol, Interval: a.interval, Type: a.set.Chart.Type,
		Indicators: cloneChart(chartSettings{Indicators: a.indicators}).Indicators,
		Drawings:   slices.Clone(a.set.Drawings[a.symbol]),
		Notes:      slices.Clone(a.set.Notes[a.symbol]),
	}
	for _, ind := range sn.Indicators {
		k := customs[ind.Kind]
		if k == nil || k.custom == "" {
			continue
		}
		if src, err := os.ReadFile(k.custom); err == nil {
			if sn.Scripts == nil {
				sn.Scripts = map[string]string{}
			}
			sn.Scripts[filepath.Base(k.custom)] = string(src)
		}
	}
	return sn
}

func encodeShareLink(sn chartSnapshot) (string, error) {
	raw, err := json.Marshal(sn)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(raw)
	if err := zw.Close(); err != nil {
		return "", err
	}
	return shareScheme + base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

// decodeShareLink is the snapshot a link holds, refusing what is not one,
// is damaged, or is too big, packed or unpacked.
func decodeShareLink(link string) (chartSnapshot, error) {
	body, ok := strings.CutPrefix(strings.TrimSpace(link), shareScheme)
	if !ok {
		return chartSnapshot{}, errors.New(lang.T("这不是 OpenBar 的图表分享链接"))
	}
	if len(body) > maxShareLink {
		return chartSnapshot{}, errors.New(lang.T("分享链接太长"))
	}
	packed, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return chartSnapshot{}, errors.New(lang.T("分享链接已损坏"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return chartSnapshot{}, errors.New(lang.T("分享链接已损坏"))
	}
	raw, err := io.ReadAll(io.LimitReader(zr, maxSnapshot+1))
	if err != nil {
		return chartSnapshot{}, errors.New(lang.T("分享链接已损坏"))
	}
	return parseSnapshot(raw)
}

// parseSnapshot reads a snapshot file or a link's, keeping of its drawings
// and notes those that can be shown.
func parseSnapshot(raw []byte) (chartSnapshot, error) {
	if len(raw) > maxSnapshot {
		return chartSnapshot{}, errors.New(lang.T("图表快照太大"))
	}
	var sn chartSnapshot
	if json.Unmarshal(raw, &sn) != nil || sn.App != bundleApp || sn.Kind != snapshotKind {
		return chartSnapshot{}, errors.New(lang.T("这不是 OpenBar 的图表快照"))
	}
	if sn.Version < 1 || sn.Version > snapshotVersion {
		return chartSnapshot{}, errors.New(lang.T("这个图表快照来自更新版本的 OpenBar，请先升级"))
	}
	if !validSymbol(sn.Symbol) {
		return chartSnapshot{}, errors.New(lang.T("图表快照里的品种不对"))
	}
	if _, ok := intervalOf(sn.Interval); !ok {
		return chartSnapshot{}, errors.New(lang.T("图表快照里的周期不对"))
	}
	for name := range sn.Scripts {
		if name != filepath.Base(name) || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".pine") {
			return chartSnapshot{}, errors.New(lang.F("图表快照里的脚本名不对：%s", name))
		}
	}
	sn.Drawings = slices.DeleteFunc(sn.Drawings, func(d drawing) bool {
		t, ok := toolOf(d.Kind)
		if t.points <= 0 {
			return !ok || len(d.Pts) < 2
		}
		return !ok || len(d.Pts) != t.points
	})
	sn.Notes = slices.DeleteFunc(sn.Notes, func(n chartNote) bool { return !n.valid() })
	return sn, nil
}

func validSymbol(s string) bool {
	return s != "" && len(s) <= 64 && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// applySnapshot shows sn on the active chart: its scripts go into the
// indicators folder, a script named alike that differs staying as it is;
// its market, bars, type and indicators become the chart's; its drawings
// and notes join this machine's of the market, once each.
func (a *application) applySnapshot(sn chartSnapshot) (kept []string, err error) {
	if len(sn.Scripts) > 0 {
		dir := a.indicatorsDir()
		if dir == "" {
			return nil, errors.New(lang.T("没有放指标的文件夹"))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		for _, name := range sortedKeys(sn.Scripts) {
			src, path := sn.Scripts[name], filepath.Join(dir, name)
			if have, err := os.ReadFile(path); err == nil {
				if string(have) != src {
					kept = append(kept, name)
				}
				continue
			}
			if err := writeAtomic(path, []byte(src), 0o644); err != nil {
				return nil, err
			}
		}
		files, _ := readScripts(dir, nil)
		a.takeScripts(files, true)
	}
	a.openSynced(sn.Symbol, sn.Interval)
	a.indicators = fixIndicators(cloneChart(chartSettings{Indicators: sn.Indicators}).Indicators)
	clear(a.series)
	clear(a.paneViews)
	if sn.Type != a.set.Chart.Type {
		a.set.Chart.Type = sn.Type
		a.set.Chart.fix()
	}
	ds := slices.Clone(a.set.Drawings[sn.Symbol])
	for _, d := range sn.Drawings {
		if !slices.ContainsFunc(ds, func(x drawing) bool { return x.Kind == d.Kind && x.Pane == d.Pane && slices.Equal(x.Pts, d.Pts) }) {
			d.ID = a.newID()
			ds = append(ds, d)
		}
	}
	if len(ds) > 0 {
		if a.set.Drawings == nil {
			a.set.Drawings = map[string][]drawing{}
		}
		a.set.Drawings[sn.Symbol] = ds
	}
	ns := slices.Clone(a.set.Notes[sn.Symbol])
	for _, n := range sn.Notes {
		if !slices.ContainsFunc(ns, func(x chartNote) bool { return x.Text == n.Text && x.CreatedAt == n.CreatedAt }) {
			a.noteID = nextID(a.noteID)
			n.ID = a.noteID
			ns = append(ns, n)
		}
	}
	if len(ns) > 0 {
		if a.set.Notes == nil {
			a.set.Notes = map[string][]chartNote{}
		}
		a.set.Notes[sn.Symbol] = ns
	}
	a.save()
	return kept, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (a *application) openShare() {
	defer a.publishUI()
	a.sharing.Open, a.sharing.Link, a.sharing.Message, a.sharing.Failed = true, "", "", false
	a.sharing.rev++
}

func (a *application) shareSaid(msg string, failed bool) {
	a.sharing.Message, a.sharing.Failed = msg, failed
	a.sharing.rev++
	a.publishUI()
}

// opened applies sn and says how it went.
func (a *application) shareOpened(sn chartSnapshot, err error) {
	if err == nil {
		var kept []string
		if kept, err = a.applySnapshot(sn); err == nil {
			msg := lang.F("已打开 %s 的图表快照", a.alertName(sn.Symbol))
			if len(kept) > 0 {
				msg += lang.F("；本机已有同名脚本，保留了本机版本：%s", strings.Join(kept, ", "))
			}
			a.shareSaid(msg, false)
			return
		}
	}
	a.shareSaid(err.Error(), true)
}

func (a *application) exportSnapshot() {
	sn := a.shareSnapshot()
	data, err := json.MarshalIndent(sn, "", "  ")
	if err != nil || a.sharing.saveFile == nil {
		return
	}
	name := "OpenBar-" + strings.NewReplacer(":", "_", "/", "_", "\\", "_").Replace(sn.Symbol) + "-" + sn.Interval + ".json"
	path, err := a.sharing.saveFile(name, data)
	switch {
	case err != nil:
		a.shareSaid(lang.F("导出失败：%s", err), true)
	case path != "":
		a.shareSaid(lang.F("图表快照已导出到 %s", path), false)
	}
}

func (a *application) importSnapshot() {
	if a.sharing.openFile == nil {
		return
	}
	data, err := a.sharing.openFile()
	if err != nil {
		a.shareSaid(lang.F("导入失败：%s", err), true)
		return
	}
	if data == nil {
		return
	}
	sn, err := parseSnapshot(data)
	a.shareOpened(sn, err)
}

func (a *application) copyShareLink() {
	link, err := encodeShareLink(a.shareSnapshot())
	if err != nil {
		a.shareSaid(err.Error(), true)
		return
	}
	a.copyText(link)
	a.shareSaid(lang.F("分享链接已复制（%d 个字符）", len(link)), false)
}

func (a *application) openShareLink() {
	sn, err := decodeShareLink(a.sharing.Link)
	a.shareOpened(sn, err)
}

func (a *application) shareDialog(t *ui.Theme, k palette) {
	if !a.sharing.Open {
		return
	}
	closeShare := func() { a.sharing.Open = false; a.publishUI() }
	dialogBase(&a.sharing.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panel.Style(mygostyle.Width(560), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("分享图表"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "分享图表", "关闭分享", closeShare)
			ui.DynamicOn(modelValue(a, func() int { return a.sharing.rev }).Get, func(int) { a.shareBody(t, k) })
		})
	}, closeShare)
}

func (a *application) shareBody(t *ui.Theme, k palette) {
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 24, 20, 24), mygostyle.Gap(12)).Children(func() {
		sn := a.shareSnapshot()
		ivName := sn.Interval
		if iv, ok := intervalOf(sn.Interval); ok {
			ivName = iv.name()
		}
		ui.Row().Key("share-summary").Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			a.symIcon(sn.Symbol, 20)
			ui.Text(a.alertName(sn.Symbol)).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
			pill(ivName, t.TextMuted, 18)
			ui.Text(lang.F("%d 个指标 · %d 个画线 · %d 条笔记", len(sn.Indicators), len(sn.Drawings), len(sn.Notes))).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		})
		ui.Text(lang.T("快照只含品种、周期、图表类型、指标（及其用到的自定义 Pine 源码）、画线和笔记，不含任何账户、密码或 API Key。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(mygostyle.Fill))
		ui.Row().Style(mygostyle.Gap(8), mygostyle.Width(mygostyle.Fill)).Children(func() {
			ui.PrimaryButton(lang.T("复制分享链接")).Key("share-copy").OnClick(a.copyShareLink)
			ui.Button(lang.T("导出快照文件…")).Key("share-export").OnClick(a.exportSnapshot)
			ui.Button(lang.T("导入快照文件…")).Key("share-import").OnClick(a.importSnapshot)
		})
		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Background(k.line))
		ui.Row().Style(mygostyle.Gap(8), mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
			link := ui.NewSignal(a.sharing.Link)
			in := ui.TextInput(link).OnChange(func() { a.sharing.Link = link.Peek() }).Placeholder("openbar://chart/v1/…")
			in.Key("share-link").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(12.5), mygostyle.Background(k.field)).Label(lang.T("粘贴分享链接"))
			in.OnSubmit(a.openShareLink)
			ui.Button(lang.T("打开链接")).Key("share-open").OnClick(a.openShareLink)
		})
		if a.sharing.Message != "" {
			color := k.up
			if a.sharing.Failed {
				color = k.down
			}
			ui.Text(a.sharing.Message).Key("share-message").Style(mygostyle.FontSize(12), mygostyle.TextColor(color), mygostyle.Width(mygostyle.Fill))
		}
	})
}
