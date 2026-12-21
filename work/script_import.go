package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// Taking a script from a link: a raw Pine file's, a GitHub file's, or a
// GitHub Gist's. What comes opens in the editor, which shows its name, its
// code and whether it runs, to be saved and put on the chart from there.

// maxScriptBytes is the most a fetched script may hold.
const maxScriptBytes = 1 << 20

// scriptImport is the dialog that takes a script from a link.
type scriptImport struct {
	Open     bool
	URL      string
	Busy     bool
	Err      string
	fromList bool // opened from the indicator list, which it goes back to as it closes
	rev      int  // bumped by each change the dialog shows
	gen      int  // the fetch the dialog waits for
}

// scriptFetcher fetches scripts from links, refusing all but http and https
// and hosts on this machine's network.
type scriptFetcher struct {
	HTTP    *http.Client
	GistAPI string                                                   // "https://api.github.com/gists/"
	lookup  func(ctx context.Context, host string) ([]net.IP, error) // nil: the system's
}

func newScriptFetcher() *scriptFetcher {
	f := &scriptFetcher{GistAPI: "https://api.github.com/gists/"}
	f.HTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New(lang.T("跳转太多次"))
		}
		return f.allowed(req.Context(), req.URL)
	}}
	return f
}

// allowed refuses a link that is not http or https, or whose host is this
// machine or on its network.
func (f *scriptFetcher) allowed(ctx context.Context, u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return errors.New(lang.T("只能导入 http 或 https 链接"))
	}
	lookup := f.lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	ips, err := lookup(ctx, u.Hostname())
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return errors.New(lang.T("不能从本机或局域网的地址导入"))
		}
	}
	return nil
}

// fetch is the script at link, and the name of the file it came from.
func (f *scriptFetcher) fetch(ctx context.Context, link string) (src, name string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return "", "", errors.New(lang.T("链接写得不对"))
	}
	switch u.Hostname() {
	case "gist.github.com":
		return f.gist(ctx, u)
	case "github.com": // a file's page: its raw text
		if parts := strings.SplitN(strings.Trim(u.Path, "/"), "/", 5); len(parts) == 5 && parts[2] == "blob" {
			u = &url.URL{Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + strings.Join([]string{parts[0], parts[1], parts[3], parts[4]}, "/")}
		}
	}
	body, err := f.get(ctx, u)
	return body, path.Base(u.Path), err
}

// gist is the Pine file of the Gist at u: the one its #file- anchor names,
// else the first ending in .pine, else its first.
func (f *scriptFetcher) gist(ctx context.Context, u *url.URL) (string, string, error) {
	id := path.Base(strings.TrimSuffix(u.Path, "/"))
	if id == "" || id == "." || id == "/" {
		return "", "", errors.New(lang.T("链接里没有 Gist 的编号"))
	}
	api, err := url.Parse(f.GistAPI + id)
	if err != nil {
		return "", "", err
	}
	body, err := f.get(ctx, api)
	if err != nil {
		return "", "", err
	}
	var g struct {
		Files map[string]struct {
			Filename  string `json:"filename"`
			RawURL    string `json:"raw_url"`
			Content   string `json:"content"`
			Truncated bool   `json:"truncated"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(body), &g); err != nil || len(g.Files) == 0 {
		return "", "", errors.New(lang.T("这个 Gist 里没有文件"))
	}
	names := make([]string, 0, len(g.Files))
	for n := range g.Files {
		names = append(names, n)
	}
	slices.Sort(names)
	pick := names[0]
	anchor := strings.TrimPrefix(u.Fragment, "file-")
	for _, n := range slices.Backward(names) {
		if strings.HasSuffix(strings.ToLower(n), ".pine") {
			pick = n
		}
	}
	for _, n := range names {
		if anchor != "" && gistAnchor(n) == anchor {
			pick = n
		}
	}
	file := g.Files[pick]
	if !file.Truncated && file.Content != "" {
		return file.Content, pick, nil
	}
	raw, err := url.Parse(file.RawURL)
	if err != nil {
		return "", "", err
	}
	src, err := f.get(ctx, raw)
	return src, pick, err
}

// gistAnchor is how a Gist's page names a file in its #file- anchors.
func gistAnchor(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
}

// get is the text at u: refused when it is too big, a web page or not text.
func (f *scriptFetcher) get(ctx context.Context, u *url.URL) (string, error) {
	if err := f.allowed(ctx, u); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "OpenBar")
	res, err := f.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errors.New(lang.F("链接打不开：%s", res.Status))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxScriptBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxScriptBytes {
		return "", errors.New(lang.T("脚本超过 1 MB，不像是 Pine 脚本"))
	}
	text := strings.TrimSpace(string(data))
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mt == "text/html" || strings.HasPrefix(strings.ToLower(text), "<!doctype") || strings.HasPrefix(strings.ToLower(text), "<html") {
		return "", errors.New(lang.T("这个链接打开的是网页，不是脚本：请用 raw 链接或 Gist 链接"))
	}
	if !utf8.ValidString(text) {
		return "", errors.New(lang.T("链接里的内容不是文字"))
	}
	return text, nil
}

func (a *application) openScriptImport() {
	defer a.publishUI()
	a.urlImport = scriptImport{Open: true, fromList: a.indList, rev: a.urlImport.rev + 1, gen: a.urlImport.gen}
	a.indList = false
}

func (a *application) closeScriptImport() {
	defer a.publishUI()
	a.indList = a.urlImport.fromList
	a.urlImport.Open = false
	a.urlImport.gen++
}

// fetchScript takes the script at the dialog's link and opens it in the
// editor.
func (a *application) fetchScript() {
	defer a.publishUI()
	im := &a.urlImport
	link := strings.TrimSpace(im.URL)
	if link == "" || im.Busy {
		return
	}
	im.gen++
	im.Busy, im.Err = true, ""
	im.rev++
	gen, fetcher := im.gen, a.scripts
	a.spawn(func() {
		src, name, err := fetcher.fetch(context.Background(), link)
		a.post(func() {
			if !im.Open || im.gen != gen {
				return
			}
			defer a.publishUI()
			im.Busy = false
			im.rev++
			if err != nil {
				im.Err = err.Error()
				return
			}
			title := strings.TrimSuffix(name, ".pine")
			if s, err := pine.Compile(src); err == nil {
				title = s.Title
			}
			fromList := im.fromList
			im.Open = false
			a.indList = fromList
			a.openEditor("", src+"\n")
			a.ed.message = lang.F("已取到「%s」，看过代码后保存", title)
		})
	})
}

func (a *application) scriptImportDialog(t *ui.Theme, k palette) {
	if !a.urlImport.Open {
		return
	}
	closeIt := a.closeScriptImport
	dialogBase(&a.urlImport.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))
		panel.Style(mygostyle.Width(560), mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("从 URL / Gist 导入"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "从 URL / Gist 导入", "关闭导入", closeIt)
			ui.DynamicOn(modelValue(a, func() int { return a.urlImport.rev }).Get, func(int) { a.scriptImportBody(t, k) })
		})
	}, closeIt)
}

func (a *application) scriptImportBody(t *ui.Theme, k palette) {
	im := &a.urlImport
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 24, 20, 24), mygostyle.Gap(12)).Children(func() {
		ui.Text(lang.T("贴上 Pine 脚本的 raw 链接、GitHub 文件链接或 Gist 链接，取到后在编辑器里看过代码再保存。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(mygostyle.Fill))
		ui.Row().Style(mygostyle.Gap(8), mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
			link := ui.NewSignal(im.URL)
			in := ui.TextInput(link).OnChange(func() { im.URL = link.Peek() }).Placeholder("https://gist.github.com/…")
			in.Key("script-url").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(12.5), mygostyle.Background(k.field)).Label(lang.T("脚本链接"))
			in.OnSubmit(a.fetchScript)
			label := lang.T("获取")
			if im.Busy {
				label = lang.T("获取中…")
			}
			ui.PrimaryButton(label).Key("script-fetch").Label(lang.T("获取脚本")).OnClick(a.fetchScript)
		})
		if im.Err != "" {
			ui.Text(im.Err).Key("script-url-error").Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.Width(mygostyle.Fill))
		}
	})
}
