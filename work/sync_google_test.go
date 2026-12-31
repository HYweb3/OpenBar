package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

// fakeGoogle is Google's sign-in and one account's hidden Drive folder, as
// strict about the protocol as Google is.
type fakeGoogle struct {
	t            *testing.T
	srv          *httptest.Server
	challenge    string // of the sign-in under way
	refresh      string // the token it takes, "" once revoked
	access       string
	issued       int
	files        []fakeDriveFile // the oldest first
	next         int
	gets         int
	deny         bool // the user says no
	scope        string
	lists, looks int
}

type fakeDriveFile struct {
	id   string
	data []byte
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{t: t, refresh: "refresh-1", scope: googleScope}
	g.srv = httptest.NewServer(g)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGoogle) meta(f fakeDriveFile) map[string]string {
	sum := md5.Sum(f.data)
	return map[string]string{"id": f.id, "md5Checksum": hex.EncodeToString(sum[:])}
}

func (g *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, body string) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
	if r.URL.Path == "/token" {
		r.ParseForm()
		if r.Form.Get("client_id") != "client" || r.Form.Get("client_secret") != "shh" {
			fail(401, `{"error":"invalid_client"}`)
			return
		}
		out := map[string]any{"expires_in": 3600, "scope": g.scope}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
				fail(400, `{"error":"invalid_grant"}`)
				return
			}
			out["refresh_token"] = g.refresh
		default:
			if g.refresh == "" || r.Form.Get("refresh_token") != g.refresh {
				fail(400, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
				return
			}
		}
		g.issued++
		g.access = fmt.Sprint("access-", g.issued)
		out["access_token"] = g.access
		json.NewEncoder(w).Encode(out)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+g.access {
		fail(401, `{"error":{"message":"Invalid Credentials"}}`)
		return
	}
	id := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	at := slices.IndexFunc(g.files, func(f fakeDriveFile) bool { return f.id == id })
	body, _ := io.ReadAll(r.Body)
	switch route := r.Method + " " + strings.TrimSuffix(r.URL.Path, "/"+id); {
	case r.Method+" "+r.URL.Path == "GET /drive/about":
		io.WriteString(w, `{"user":{"emailAddress":"me@example.com"}}`)
	case r.Method+" "+r.URL.Path == "GET /drive/files":
		if q := r.URL.Query(); q.Get("spaces") != "appDataFolder" || q.Get("orderBy") != "createdTime" {
			g.t.Errorf("listed %v", q)
		}
		g.lists++
		files := []map[string]string{}
		for _, f := range g.files {
			files = append(files, g.meta(f))
		}
		json.NewEncoder(w).Encode(map[string]any{"files": files})
	case r.Method+" "+r.URL.Path == "POST /upload/files":
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		parts := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
		p, err := parts.NextPart()
		if err != nil {
			fail(400, "{}")
			return
		}
		var meta struct {
			Name    string
			Parents []string
		}
		json.NewDecoder(p).Decode(&meta)
		p, _ = parts.NextPart()
		data, _ := io.ReadAll(p)
		if meta.Name != syncFile || !slices.Equal(meta.Parents, []string{"appDataFolder"}) {
			g.t.Errorf("made %+v", meta)
		}
		g.add(data)
		json.NewEncoder(w).Encode(g.meta(g.files[len(g.files)-1]))
	case at < 0:
		fail(404, `{"error":{"message":"File not found"}}`)
	case route == "GET /drive/files" && r.URL.Query().Get("alt") == "":
		g.looks++
		json.NewEncoder(w).Encode(g.meta(g.files[at]))
	case route == "GET /drive/files" && r.URL.Query().Get("alt") == "media":
		g.gets++
		w.Write(g.files[at].data)
	case route == "PATCH /upload/files":
		g.files[at].data = body
		json.NewEncoder(w).Encode(g.meta(g.files[at]))
	case route == "DELETE /drive/files":
		g.files = slices.Delete(g.files, at, at+1)
		w.WriteHeader(204)
	default:
		fail(400, "{}")
	}
}

func (g *fakeGoogle) add(data []byte) {
	g.next++
	g.files = append(g.files, fakeDriveFile{fmt.Sprint("file-", g.next), data})
}

// browse is the user in the browser: they sign in and Google sends them back.
func (g *fakeGoogle) browse(raw string) error {
	u, _ := url.Parse(raw)
	q := u.Query()
	if q.Get("scope") != googleScope || q.Get("code_challenge_method") != "S256" || q.Get("access_type") != "offline" || q.Get("client_id") != "client" {
		g.t.Errorf("asked %v", q)
	}
	g.challenge = q.Get("code_challenge")
	back := q.Get("redirect_uri")
	if resp, err := http.Get(back + "/?state=forged&code=evil"); err != nil || resp.StatusCode != http.StatusNotFound {
		g.t.Errorf("an answer to no sign-in: %v, %v", resp, err)
	}
	answer := url.Values{"state": {q.Get("state")}, "code": {"the-code"}}
	if g.deny {
		answer = url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}
	}
	resp, err := http.Get(back + "/?" + answer.Encode())
	if err != nil {
		g.t.Error(err)
		return nil
	}
	defer resp.Body.Close()
	if page, _ := io.ReadAll(resp.Body); !strings.Contains(string(page), "回到 OpenBar") {
		g.t.Errorf("the page said %s", page)
	}
	return nil
}

// machine is one that can sign in to g.
func (g *fakeGoogle) machine() *application {
	a := syncMachine(g.t, "")
	a.syncer.http = g.srv.Client()
	a.syncer.google = googleAPI{auth: g.srv.URL + "/auth", token: g.srv.URL + "/token", drive: g.srv.URL + "/drive", upload: g.srv.URL + "/upload"}
	a.syncer.client, a.syncer.hasGoogle = googleClient{id: "client", secret: "shh"}, true
	a.openBrowser = g.browse
	return a
}

// accountOf opens the account's panel, from the right end of the tabs.
func accountOf(t *testing.T, a *application) *ui.Tester {
	t.Helper()
	tt := newTester(a, true)
	click(t, tt, "谷歌账号")
	return tt
}

// The account is at the window's top right: signed in, its panel leads to the
// sync settings, which no longer hold it, and signs out.
func TestGoogleAccountButton(t *testing.T) {
	noSyncDelay(t)
	a := newFakeGoogle(t).machine()
	tt := accountOf(t, a)
	click(t, tt, "用谷歌账号登录")
	if face, add := findBounds(t, tt, "谷歌账号"), findBounds(t, tt, "新建标签"); face.X < a.winW*0.8 || face.Y > tabBarHeight || face.X < add.X {
		t.Errorf("the button is at %+v in a window %v wide", face, a.winW)
	}
	click(t, tt, "同步设置…")
	if !a.dialog || a.accountMenu || !tt.HasText("配置文件") || tt.HasText("me@example.com") {
		t.Fatalf("the sync settings: %v", tt.Texts())
	}
	shot(t, tt, "google-settings")
	right := func(label string) float32 { r := findBounds(t, tt, label); return r.X + r.W }
	if in, start, ok := right("导入配置…"), right("开始同步账号和密钥"), right("确认"); in != start || ok-start > 20 {
		t.Errorf("the buttons end at %v and %v, the dialog's at %v", in, start, ok)
	}
	click(t, tt, "取消")
	click(t, tt, "谷歌账号")
	click(t, tt, "退出登录")
	if a.set.SyncTo != "" || !tt.HasText("用谷歌账号登录") {
		t.Errorf("signed out: to %q, %v", a.set.SyncTo, tt.Texts())
	}
}

// A phone also keeps the Google account button at the top right of its chart
// and watchlist headers, while settings still holds the sync page.
func TestGoogleOnPhone(t *testing.T) {
	noSyncDelay(t)
	a, tt := phoneApp(393, 759)
	g := newFakeGoogle(t).machine()
	a.syncer, a.openBrowser, a.file, a.spawn = g.syncer, g.openBrowser, g.file, g.spawn
	a.publishUI()
	tt.Frame()
	tt.Frame()

	// Chart header: account button sits at top right, right of 更多功能, with 指标 folded to icon-only.
	shot(t, tt, "phone-chart-header")
	acct := findBounds(t, tt, "谷歌账号")
	more := findBounds(t, tt, "更多功能")
	ind := findBounds(t, tt, "指标")
	sym := findBounds(t, tt, "切换品种")
	if acct.X < more.X+more.W-1 || acct.X+acct.W > 393 || acct.Y > phoneHeadH {
		t.Fatalf("chart header account at %+v (more %+v, symbol %+v)", acct, more, sym)
	}
	if sym.X+sym.W > ind.X {
		t.Fatalf("symbol button %+v overlaps right controls %+v", sym, ind)
	}
	if ind.W > 40 {
		t.Fatalf("portrait phone indicators button is %v wide (expected icon-only <= 40)", ind.W)
	}

	// Tap top-right account button to sign in directly from the chart screen.
	click(t, tt, "谷歌账号")
	shot(t, tt, "phone-account-popover-out")
	signIn := findBounds(t, tt, "用谷歌账号登录")
	if signIn.X < 0 || signIn.X+signIn.W > 393 {
		t.Fatalf("phone account popover overflows screen: button %+v", signIn)
	}
	click(t, tt, "用谷歌账号登录")
	if !tt.HasText("me@example.com") {
		t.Fatalf("signed in from phone header: %v", tt.Texts())
	}
	shot(t, tt, "phone-account-popover-in")

	// Watchlist header: account button sits at top right too.
	a.setPopup(&a.accountMenu, false)
	a.showPhoneWatch(true)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "phone-watchlist-header")
	wAcct := findBounds(t, tt, "谷歌账号")
	wCols := findBounds(t, tt, "自选列表的列")
	if wAcct.X < wCols.X+wCols.W-1 || wAcct.X+wAcct.W > 393 || wAcct.Y > phoneHeadH {
		t.Fatalf("watchlist header account at %+v (columns %+v)", wAcct, wCols)
	}
	if wAcct.X != acct.X || wAcct.Y-acct.Y > 1 || acct.Y-wAcct.Y > 1 {
		t.Fatalf("account button jumps between chart %+v and watchlist %+v", acct, wAcct)
	}

	// Sync settings page still shows the signed-in Google account on phone.
	a.openSettingsPage("同步")
	tt.Frame()
	if !tt.HasText("me@example.com") || tt.HasText("同步设置…") {
		t.Fatalf("sync settings on phone: %v", tt.Texts())
	}
}

// Two machines signed in to one Google account share their setup, the
// accounts with a sync password, and nobody's token or key is in the file.
func TestGoogleSync(t *testing.T) {
	noSyncDelay(t)
	g := newFakeGoogle(t)
	a := g.machine()
	a.set.Watch = []string{"AAA"}
	a.set.Oanda = oandaSettings{Token: "PLAIN-OANDA", Account: "001-001-1234567-001"}
	ta := accountOf(t, a)
	shot(t, ta, "google-out")
	click(t, ta, "用谷歌账号登录")
	if a.set.SyncTo != googleTarget || !ta.HasText("me@example.com") || len(g.files) != 1 || a.syncer.err+a.syncer.googleErr != "" {
		t.Fatalf("signed in: to %q, %d files, %q %q", a.set.SyncTo, len(g.files), a.syncer.err, a.syncer.googleErr)
	}
	shot(t, ta, "google-in")
	a.setSyncPassword(testSyncPassword, false)

	b := g.machine()
	b.set.Watch = []string{"BBB"}
	tb := accountOf(t, b)
	click(t, tb, "用谷歌账号登录")
	click(t, tb, "用已同步的")
	b.setSyncPassword(testSyncPassword, true)
	a.pullSync()
	for _, m := range []*application{a, b} {
		if watch := slices.Sorted(slices.Values(m.set.Watch)); !slices.Equal(watch, []string{"AAA"}) || m.set.Oanda.Token != "PLAIN-OANDA" {
			t.Fatalf("watching %v, OANDA %q, %q", watch, m.set.Oanda.Token, m.syncer.err)
		}
	}
	if data := string(g.files[0].data); len(g.files) != 1 || strings.Contains(data, "PLAIN") || strings.Contains(data, "refresh-1") {
		t.Fatalf("%d files, the first %s", len(g.files), data)
	}
	if data, _ := os.ReadFile(a.file); strings.Contains(string(data), "refresh-1") {
		t.Fatal("settings.json has the token")
	}

	held, gets := string(g.files[0].data), g.gets
	a.save()
	b.save()
	a.pullSync()
	if string(g.files[0].data) != held || g.gets != gets {
		t.Fatalf("nothing changed, yet %d downloads or a write", g.gets-gets)
	}

	c := testAppFrom(loadSettings(a.file)) // a, started again
	c.file, c.indDir, c.spawn = a.file, a.indDir, spawnSync
	c.syncer.http, c.syncer.google, c.syncer.client, c.syncer.hasGoogle = a.syncer.http, a.syncer.google, a.syncer.client, true
	b.set.Watch = append(slices.Clone(b.set.Watch), "CCC")
	b.save()
	c.pullSync()
	if !slices.Contains(c.set.Watch, "CCC") || c.syncLockNow() != syncUnlocked {
		t.Fatalf("started again: %v, %q", c.set.Watch, c.syncer.err)
	}
}

// Two machines that signed in at once each made a file: they become one,
// with what both held.
func TestGoogleTwoFiles(t *testing.T) {
	noSyncDelay(t)
	g := newFakeGoogle(t)
	a, b := g.machine(), g.machine()
	a.set.Watch, b.set.Watch = []string{"AAA"}, []string{"BBB"}
	a.googleSignIn()
	first := g.files
	g.files = nil
	b.googleSignIn()
	g.files = append(slices.Clone(first), g.files...)
	a.pullSync()
	b.pullSync()
	if len(g.files) != 1 || g.files[0].id != first[0].id {
		t.Fatalf("%d files", len(g.files))
	}
	for _, m := range []*application{a, b} {
		if !slices.Equal(slices.Sorted(slices.Values(m.set.Watch)), []string{"AAA", "BBB"}) {
			t.Fatalf("watching %v", m.set.Watch)
		}
	}
}

// A look asks for the one file, a twentieth of what listing costs; the list
// comes back once that is gone, or now and then for a second one.
func TestGoogleLooksCheaply(t *testing.T) {
	noSyncDelay(t)
	g := newFakeGoogle(t)
	a := g.machine()
	a.googleSignIn()
	d := a.googleAccount()
	d.rev()
	lists, looks := g.lists, g.looks
	for range 20 {
		if rev, err := d.rev(); err != nil || rev != a.syncer.mod {
			t.Fatalf("rev %q, %v, last %q", rev, err, a.syncer.mod)
		}
	}
	if g.lists != lists || g.looks != looks+20 {
		t.Fatalf("20 looks: %d lists, %d files asked for", g.lists-lists, g.looks-looks)
	}
	g.add(slices.Clone(g.files[0].data))
	d.listed = time.Now().Add(-googleList)
	if rev, _ := d.rev(); rev != "" || g.lists != lists+1 {
		t.Fatalf("a second file: rev %q, %d lists", rev, g.lists-lists)
	}
	a.pullSync()
	if len(g.files) != 1 || a.syncer.err != "" {
		t.Fatalf("%d files, %q", len(g.files), a.syncer.err)
	}
	g.files = nil
	a.pullSync()
	if len(g.files) != 1 || a.syncer.err != "" {
		t.Fatalf("the file gone, %d made again, %q", len(g.files), a.syncer.err)
	}
}

// A refused sign-in, one without Drive's box ticked, and one Google has
// taken back say so and lose nothing; an expired access token is renewed.
func TestGoogleTrouble(t *testing.T) {
	noSyncDelay(t)
	g := newFakeGoogle(t)
	a := g.machine()
	a.set.Watch = []string{"AAA"}
	g.deny = true
	a.googleSignIn()
	if a.syncer.googleErr != "你取消了授权" || a.set.SyncTo != "" {
		t.Fatalf("refused: %q, to %q", a.syncer.googleErr, a.set.SyncTo)
	}
	g.deny, g.scope = false, "openid"
	a.googleSignIn()
	if a.syncer.googleErr != "没有拿到云端硬盘的权限，请重新登录并勾选它" || a.set.SyncTo != "" {
		t.Fatalf("without the scope: %q", a.syncer.googleErr)
	}
	g.scope = googleScope
	a.googleSignIn()
	g.access = "expired early"
	a.set.Watch = []string{"AAA", "BBB"}
	a.save()
	if !strings.Contains(string(g.files[0].data), "watch/BBB") {
		t.Fatalf("after the token expired: %q", a.syncer.err)
	}

	g.refresh, g.access = "", "none"
	a.set.Watch = []string{"AAA", "BBB", "CCC"}
	a.save()
	tt := accountOf(t, a)
	shot(t, tt, "google-trouble")
	if !a.syncer.signedOut || !tt.HasText("谷歌登录已失效，请重新登录") || len(a.set.Watch) != 3 {
		t.Fatalf("taken back: %q, %v", a.syncer.err, a.set.Watch)
	}
	g.refresh = "refresh-2"
	click(t, tt, "用谷歌账号登录")
	if a.syncer.signedOut || a.syncer.err != "" || !strings.Contains(string(g.files[0].data), "watch/CCC") || len(a.set.Watch) != 3 {
		t.Fatalf("signed in again: %q, %v", a.syncer.err, a.set.Watch)
	}
	a.stopSync()
	if _, err := os.Stat(a.googleTokenPath()); err == nil || a.set.SyncTo != "" || len(g.files) != 1 || len(a.set.Watch) != 3 {
		t.Fatal("signing out left the token, or took the data")
	}
}

// Every client of a phone or a tablet hears back: its scheme is one the app is
// built to open.
func TestGoogleSchemesAreTheApps(t *testing.T) {
	var conf struct{ URLSchemes []string }
	data, err := os.ReadFile("mygo.json")
	if err != nil || json.Unmarshal(data, &conf) != nil {
		t.Fatal(err)
	}
	for _, id := range []string{googleIOSID, googleIOSDevID, googleAndroidID} {
		if scheme, _, _ := strings.Cut(deviceClient(id).redirect, ":"); !slices.Contains(conf.URLSchemes, scheme) {
			t.Errorf("mygo.json's urlSchemes have no %s", scheme)
		}
	}
}

// A phone or a tablet hears back through the app's own scheme; an answer to
// another sign-in is not taken.
func TestGoogleSignInOnDevice(t *testing.T) {
	noSyncDelay(t)
	g := newFakeGoogle(t)
	a := g.machine()
	const back = "com.googleusercontent.apps.x:/oauth2redirect"
	a.syncer.client.redirect = back
	a.openBrowser = func(raw string) error {
		u, _ := url.Parse(raw)
		q := u.Query()
		if q.Get("redirect_uri") != back {
			t.Errorf("back to %q", q.Get("redirect_uri"))
		}
		g.challenge = q.Get("code_challenge")
		a.googleBack(back + "?state=other&code=evil")
		a.googleBack(back + "?state=" + q.Get("state") + "&code=the-code")
		return nil
	}
	a.googleSignIn()
	if a.set.SyncTo != googleTarget || len(g.files) != 1 {
		t.Fatalf("signed in: %q, %q", a.set.SyncTo, a.syncer.googleErr)
	}
}

// Google is asked now and then, and less while it does not answer.
func TestGoogleWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := testApp()
		a.file = filepath.Join(t.TempDir(), "settings.json")
		var asked int
		a.syncer.http = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { asked++; return nil, io.ErrUnexpectedEOF })}
		a.syncer.drive, a.syncer.driveRead = a.newGoogleDrive(googleToken{Refresh: "x"}), true
		a.set.SyncTo = googleTarget
		a.spawn = func(func()) {}
		a.watchSync()
		time.Sleep(time.Hour)
		synctest.Wait()
		a.set.SyncTo = ""
		a.updateSyncWatch()
		if asked < 50 || asked > 70 {
			t.Fatalf("asked %d times in an hour without an answer", asked)
		}
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDesktopGoogleClient(t *testing.T) {
	c := desktopGoogleClient(t.TempDir(), nil)
	if c.id != googleDesktopID+googleIDSuffix || c.secret != "" {
		t.Fatalf("default desktop client: %+v", c)
	}
	if c2 := desktopGoogleClient(t.TempDir(), []byte("release-secret\n")); c2.id != c.id || c2.secret != "release-secret" {
		t.Fatalf("embedded secret: %+v", c2)
	}
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "openbar-google")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	data := `{"installed":{"client_id":"my-id.apps.googleusercontent.com","client_secret":"my-secret"}}`
	if err := os.WriteFile(filepath.Join(cfg, "desktop.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	c3 := desktopGoogleClient(home, []byte("release-secret"))
	if c3.id != "my-id.apps.googleusercontent.com" || c3.secret != "my-secret" {
		t.Fatalf("personal client: %+v", c3)
	}
}
