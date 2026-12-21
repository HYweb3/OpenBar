package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

const gistScript = `//@version=6
indicator("RSI 交叉")
plot(ta.rsi(close, 14), "RSI")`

// publicLookup tells every host to be out on the internet, so that a test
// server on this machine stands in for GitHub.
func publicLookup(context.Context, string) ([]net.IP, error) {
	return []net.IP{net.ParseIP("140.82.112.3")}, nil
}

// A Gist's link, pasted in the dialog 从 URL / Gist 导入, takes its Pine file
// into the editor, which shows its name and code; from there the script is
// copied, saved and put on the chart.
func TestImportScriptFromGist(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/gists/0a1b2c", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"files": map[string]any{
			"README.md":      map[string]any{"filename": "README.md", "content": "# notes"},
			"rsi cross.pine": map[string]any{"filename": "rsi cross.pine", "truncated": true, "raw_url": "http://" + r.Host + "/raw/rsi.pine"},
		}})
	})
	mux.HandleFunc("/raw/rsi.pine", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(gistScript)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a, _ := customApp(t)
	a.scripts.GistAPI, a.scripts.lookup = srv.URL+"/gists/", publicLookup
	posts := make(chan func(), 16)
	a.post = func(fn func()) { posts <- fn }
	var wg sync.WaitGroup
	a.spawn = func(fn func()) { wg.Go(fn) }
	defer wg.Wait()
	var copied string
	a.copyText = func(s string) { copied = s }

	a.indList, a.indPage = true, indPageMine
	tt := newTester(a, false)
	click(t, tt, "从 URL / Gist 导入…")
	if !a.urlImport.Open || a.indList {
		t.Fatal("the import dialog did not open")
	}
	click(t, tt, "脚本链接")
	tt.Type("https://gist.github.com/someone/0a1b2c")
	tt.Frame()
	click(t, tt, "获取脚本")
	drainPosts(t, posts, func() bool { return a.ed != nil })
	tt.Frame()
	if got := a.ed.st.Buffer.String(); !strings.Contains(got, `indicator("RSI 交叉")`) || !strings.Contains(a.ed.message, "RSI 交叉") || a.ed.err != "" {
		t.Fatalf("editor holds %q, says %q, error %q", got, a.ed.message, a.ed.err)
	}
	click(t, tt, "复制脚本代码")
	if !strings.Contains(copied, "ta.rsi(close, 14)") {
		t.Fatalf("copied %q", copied)
	}
	click(t, tt, "保存并加到图上")
	if a.ed != nil || findInd(a, "pine:RSI 交叉") == nil {
		t.Fatalf("not on the chart: %+v", a.indicators)
	}
}

// A script taken from a link and saved lands in 我的脚本 under its file
// name, named after its title; taken again it is saved beside it as "… 2",
// with the title it shares as that row's second line.
func TestImportedScriptInMyScriptsList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(gistScript)) }))
	defer srv.Close()

	a, _ := customApp(t)
	a.scripts.lookup = publicLookup
	posts := make(chan func(), 16)
	a.post = func(fn func()) { posts <- fn }
	var wg sync.WaitGroup
	a.spawn = func(fn func()) { wg.Go(fn) }
	defer wg.Wait()

	a.indList, a.indPage = true, indPageMine
	tt := newTester(a, true)
	for range 2 {
		click(t, tt, "从 URL / Gist 导入…")
		click(t, tt, "脚本链接")
		tt.Type(srv.URL + "/rsi.pine")
		tt.Frame()
		click(t, tt, "获取脚本")
		drainPosts(t, posts, func() bool { return a.ed != nil })
		tt.Frame()
		click(t, tt, "保存并加到图上")
		if a.ed != nil {
			t.Fatalf("editor still open: %q", a.ed.err)
		}
		if !a.indList {
			click(t, tt, "指标")
		}
		click(t, tt, lang.T(indPageMine))
		tt.Frame()
		tt.Frame()
	}

	if !tt.HasText(lang.T("脚本名称")) {
		t.Fatalf("我的脚本 lost its 脚本名称 column: %v", tt.Texts())
	}
	first := findBounds(t, tt, lang.F("添加 %s", "RSI 交叉"))
	second := findBounds(t, tt, lang.F("添加 %s", "RSI 交叉 2"))
	name := findBounds(t, tt, "RSI 交叉 2")
	var titles []ui.Rect // where the text RSI 交叉 shows
	for _, n := range tt.AccessAll() {
		if n.Name == "RSI 交叉" {
			titles = append(titles, n.Bounds)
		}
	}
	under := func(row ui.Rect) bool {
		for _, b := range titles {
			if containsBounds(row, b) && b.Y >= name.Y+name.H-1 {
				return true
			}
		}
		return false
	}
	if !under(second) {
		t.Fatalf("row %v has no title line under its file name %v: %v", second, name, titles)
	}
	if under(first) {
		t.Fatalf("row %v repeats its title under a file name that is the title: %v", first, titles)
	}
	if !tt.HasText("从 URL / Gist 导入…") {
		t.Fatal("我的脚本 lost its 从 URL / Gist 导入… button")
	}
	shot(t, tt, "my-scripts-imported")
}

// Links that are not http or https, point into this machine's network, or
// open a web page in place of a script are refused with why.
func TestScriptLinksRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<!DOCTYPE html><html></html>"))
	}))
	defer srv.Close()
	f := newScriptFetcher()
	for link, why := range map[string]string{
		"file:///etc/passwd":       "http",
		"ftp://example.com/x.pine": "http",
		srv.URL + "/x.pine":        "局域网",
		"http://10.0.0.8/x.pine":   "局域网",
	} {
		if _, _, err := f.fetch(context.Background(), link); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v, want it refused for %s", link, err, why)
		}
	}
	f.lookup = publicLookup
	if _, _, err := f.fetch(context.Background(), srv.URL+"/x.pine"); err == nil || !strings.Contains(err.Error(), "网页") {
		t.Errorf("web page: %v", err)
	}
}
