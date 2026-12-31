package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The setup can sync through the user's own Google Drive: its appDataFolder,
// a hidden folder each app has to itself, holds the file a sync folder would.
// Sign-in is OAuth for installed apps with PKCE: a computer hears back on a
// loopback address, a phone or a tablet through the scheme of its client ID.

// googleTarget is settings.SyncTo for Google Drive.
const googleTarget = "google"

const googleScope = "https://www.googleapis.com/auth/drive.appdata"

// OpenBar's clients at Google, project openbar-519117. IDs are public; the
// desktop one's secret, which Google wants though it is none in an app, comes
// with release builds: see googleapp/README.md.
const (
	googleDesktopID = "110909047992-ioaqnpdepvoueatt5ladrt8quq6i4unr"
	googleIOSID     = "110909047992-tlbj8kh3sb67frj7pnlg58o8jnd0cfcd"
	googleIOSDevID  = "110909047992-s4qmsikmdclnskbg02t5crvlt7svimp6"
	googleAndroidID = "110909047992-nmavvqcpbti4noip2d4odrulkt16t944"
	googleIDSuffix  = ".apps.googleusercontent.com"
)

//go:embed googleapp
var googleApp embed.FS

// googleClient is who asks Google: a client ID, its secret if it has one, and
// the address its answers come to, "" for a loopback one.
type googleClient struct{ id, secret, redirect string }

// googleClientHere is this build's client, not ok when it has none.
func googleClientHere() (googleClient, bool) {
	switch runtime.GOOS {
	case "ios":
		id := googleIOSID
		if exe, err := os.Executable(); err == nil {
			if plist, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "Info.plist")); err == nil && bytes.Contains(plist, []byte("dev.margbug.candle.dev")) {
				id = googleIOSDevID
			}
		}
		return deviceClient(id), true
	case "android":
		// Google's own way there takes Play services, which many a phone in
		// China is without: the client has custom URI schemes switched on.
		return deviceClient(googleAndroidID), true
	}
	secret, _ := googleApp.ReadFile("googleapp/desktop-secret")
	home, _ := os.UserHomeDir()
	return desktopGoogleClient(home, secret), true
}

// desktopGoogleClient picks the desktop OAuth client. Sign-in uses PKCE with
// a loopback redirect, so it is offered even without a secret. A personal
// OAuth client JSON at ~/.config/openbar-google/desktop.json (the same file
// tools/release.go reads for its secret) overrides the ID and secret.
func desktopGoogleClient(home string, embeddedSecret []byte) googleClient {
	c := googleClient{id: googleDesktopID + googleIDSuffix}
	if home != "" {
		var f struct {
			Installed struct {
				ID     string `json:"client_id"`
				Secret string `json:"client_secret"`
			} `json:"installed"`
		}
		if data, err := os.ReadFile(filepath.Join(home, ".config", "openbar-google", "desktop.json")); err == nil && json.Unmarshal(data, &f) == nil && f.Installed.ID != "" {
			c.id, c.secret = f.Installed.ID, strings.TrimSpace(f.Installed.Secret)
			return c
		}
	}
	if s := strings.TrimSpace(string(embeddedSecret)); s != "" {
		c.secret = s
	}
	return c
}

// deviceClient is a phone's or a tablet's client, whose answers come to the
// scheme of its ID: one of mygo.json's urlSchemes.
func deviceClient(id string) googleClient {
	return googleClient{id + googleIDSuffix, "", "com.googleusercontent.apps." + id + ":/oauth2redirect"}
}

// googleAPI is where Google answers: fields, for the tests.
type googleAPI struct{ auth, token, drive, upload string }

var googleLive = googleAPI{
	auth:   "https://accounts.google.com/o/oauth2/v2/auth",
	token:  "https://oauth2.googleapis.com/token",
	drive:  "https://www.googleapis.com/drive/v3",
	upload: "https://www.googleapis.com/upload/drive/v3",
}

// googleToken is the sign-in kept, in the credential store.
type googleToken struct{ Refresh, Email string }

const googleTokenName = "google-token"

var errGoogleSignedOut = errors.New("google: signed out")

// googleDrive is the signed-in account's file.
type googleDrive struct {
	http   *http.Client
	api    googleAPI
	client googleClient
	tok    googleToken

	mu      sync.Mutex // the rest, asked for from more than one goroutine
	access  string
	expires time.Time
	file    string    // its ID, "" until found
	listed  time.Time // when it was last seen to be the only one
	sum     string    // of data, as Google has it
	data    []byte    // as last read or written
}

// errorOf is Google's error in an answer.
func googleError(status int, body []byte) error {
	var token struct{ Error, Error_description string }
	var api struct{ Error struct{ Message string } }
	if json.Unmarshal(body, &token) == nil && token.Error != "" {
		if token.Error == "invalid_grant" {
			return errGoogleSignedOut
		}
		return fmt.Errorf("Google: %s", cmp.Or(token.Error_description, token.Error))
	}
	if json.Unmarshal(body, &api) == nil && api.Error.Message != "" {
		return fmt.Errorf("Google: %s", shorten(api.Error.Message, 160))
	}
	return fmt.Errorf("Google: HTTP %d", status)
}

func googleDo(c *http.Client, req *http.Request) (int, []byte, error) {
	resp, err := c.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the address
		}
		return 0, nil, err
	}
	defer resp.Body.Close()
	const most = 32 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err == nil && len(body) > most {
		err = errors.New("Google: the file is too large")
	}
	return resp.StatusCode, body, err
}

// tokenRequest asks for tokens with v, a code or a refresh token.
func (g *googleDrive) tokenRequest(v url.Values) (access, refresh, scope string, life time.Duration, err error) {
	v.Set("client_id", g.client.id)
	if g.client.secret != "" {
		v.Set("client_secret", g.client.secret)
	}
	req, err := http.NewRequest("POST", g.api.token, strings.NewReader(v.Encode()))
	if err != nil {
		return "", "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, body, err := googleDo(g.http, req)
	if err != nil {
		return "", "", "", 0, err
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if status != http.StatusOK {
		return "", "", "", 0, googleError(status, body)
	}
	if json.Unmarshal(body, &out) != nil || out.AccessToken == "" {
		return "", "", "", 0, fmt.Errorf("Google: HTTP %d", status)
	}
	return out.AccessToken, out.RefreshToken, out.Scope, time.Duration(out.ExpiresIn) * time.Second, nil
}

// call asks Drive, with a new access token when there is none or it is
// refused. The caller holds mu.
func (g *googleDrive) call(method, address, contentType string, body []byte) ([]byte, int, error) {
	for try := 0; ; try++ {
		if g.access == "" || time.Now().After(g.expires) {
			access, _, _, life, err := g.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.tok.Refresh}})
			if err != nil {
				return nil, 0, err
			}
			g.access, g.expires = access, time.Now().Add(life-time.Minute)
		}
		req, err := http.NewRequest(method, address, bytes.NewReader(body))
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+g.access)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		status, out, err := googleDo(g.http, req)
		if err != nil {
			return nil, 0, err
		}
		if status == http.StatusUnauthorized && try == 0 {
			g.access = ""
			continue
		}
		if status < 200 || status > 299 {
			return nil, status, googleError(status, out)
		}
		return out, status, nil
	}
}

type driveFile struct {
	ID  string `json:"id"`
	MD5 string `json:"md5Checksum"`
}

// list are the files of the sync's name, the oldest first: one, unless two
// machines made theirs at once.
func (g *googleDrive) list() ([]driveFile, error) {
	q := url.Values{"spaces": {"appDataFolder"}, "q": {"name = '" + syncFile + "' and trashed = false"},
		"orderBy": {"createdTime"}, "fields": {"files(id,md5Checksum)"}, "pageSize": {"100"}}
	body, _, err := g.call("GET", g.api.drive+"/files?"+q.Encode(), "", nil)
	if err != nil {
		return nil, err
	}
	var out struct{ Files []driveFile }
	return out.Files, json.Unmarshal(body, &out)
}

// look is list, but for the file known alone while it was not long ago the
// only one: that costs a twentieth of a list.
func (g *googleDrive) look() ([]driveFile, error) {
	if g.file != "" && time.Since(g.listed) < googleList {
		body, status, err := g.call("GET", g.api.drive+"/files/"+url.PathEscape(g.file)+"?fields=id,md5Checksum,trashed", "", nil)
		if err == nil {
			var f struct {
				driveFile
				Trashed bool
			}
			if err := json.Unmarshal(body, &f); err != nil {
				return nil, err
			}
			if !f.Trashed {
				return []driveFile{f.driveFile}, nil
			}
		} else if status != http.StatusNotFound {
			return nil, err
		}
	}
	files, err := g.list()
	if g.listed = (time.Time{}); err == nil && len(files) == 1 {
		g.listed = time.Now()
	}
	return files, err
}

func (g *googleDrive) rev() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	files, err := g.look()
	if err != nil || len(files) == 0 {
		return "", err
	}
	if len(files) > 1 {
		return "", nil // read puts them together
	}
	return files[0].MD5, nil
}

func (g *googleDrive) get(f driveFile) ([]byte, error) {
	if f.MD5 != "" && f.MD5 == g.sum {
		return g.data, nil
	}
	data, _, err := g.call("GET", g.api.drive+"/files/"+url.PathEscape(f.ID)+"?alt=media", "", nil)
	return data, err
}

func (g *googleDrive) read() (data []byte, rev string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	files, err := g.look()
	if err != nil {
		return nil, "", err
	}
	g.file = ""
	if len(files) == 0 {
		return nil, "", nil
	}
	if data, err = g.get(files[0]); err != nil {
		return nil, "", err
	}
	g.file, g.sum, g.data = files[0].ID, files[0].MD5, data
	if len(files) == 1 {
		return data, g.sum, nil
	}
	// Two machines signed in at once, each making a file: the oldest takes
	// what the others hold, on whichever machine sees them first.
	doc, _, err := parseSync(data)
	if err != nil {
		return nil, "", err
	}
	for _, f := range files[1:] {
		more, err := g.get(f)
		if err != nil {
			return nil, "", err
		}
		other, _, err := parseSync(more)
		if err != nil {
			return nil, "", err
		}
		doc.Items = mergeItems(doc.Items, other.Items)
	}
	if data, err = json.Marshal(doc); err != nil {
		return nil, "", err
	}
	if rev, err = g.put(data); err != nil {
		return nil, "", err
	}
	for _, f := range files[1:] {
		if _, status, err := g.call("DELETE", g.api.drive+"/files/"+url.PathEscape(f.ID), "", nil); err != nil && status != http.StatusNotFound {
			return nil, "", err
		}
	}
	return data, rev, nil
}

func (g *googleDrive) write(data []byte) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.put(data)
}

func (g *googleDrive) put(data []byte) (string, error) {
	const fields = "&fields=id,md5Checksum"
	var out []byte
	var err error
	if g.file != "" {
		var status int
		if out, status, err = g.call("PATCH", g.api.upload+"/files/"+url.PathEscape(g.file)+"?uploadType=media"+fields, "application/json", data); status == http.StatusNotFound {
			g.file = ""
		}
	} else {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		meta, _ := json.Marshal(map[string]any{"name": syncFile, "parents": []string{"appDataFolder"}, "mimeType": "application/json"})
		for _, part := range [][]byte{meta, data} {
			p, _ := w.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
			p.Write(part)
		}
		w.Close()
		out, _, err = g.call("POST", g.api.upload+"/files?uploadType=multipart"+fields, "multipart/related; boundary="+w.Boundary(), body.Bytes())
	}
	if err != nil {
		return "", err
	}
	var f driveFile
	if err := json.Unmarshal(out, &f); err != nil {
		return "", err
	}
	g.file, g.sum, g.data = f.ID, f.MD5, data
	return f.MD5, nil
}

// email is the account signed in, to show whose it is: Drive tells it within
// the one permission asked for.
func (g *googleDrive) email() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	body, _, err := g.call("GET", g.api.drive+"/about?fields=user(emailAddress)", "", nil)
	if err != nil {
		return "", err
	}
	var out struct{ User struct{ EmailAddress string } }
	return out.User.EmailAddress, json.Unmarshal(body, &out)
}

// googleLogin is a sign-in under way in the browser.
type googleLogin struct {
	state, verifier, redirect string
	back                      chan url.Values
	cancel                    context.CancelFunc
}

// take is an answer from the browser: whether it is this sign-in's.
func (l *googleLogin) take(v url.Values) bool {
	if v.Get("state") != l.state || v.Get("code") == "" && v.Get("error") == "" {
		return false
	}
	select {
	case l.back <- v:
	default:
	}
	return true
}

func (a *application) googleTokenPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "OpenBar-google")
}

func (a *application) newGoogleDrive(tok googleToken) *googleDrive {
	sy := &a.syncer
	return &googleDrive{http: sy.http, api: sy.google, client: sy.client, tok: tok}
}

// googleAccount is the account signed in, nil for none.
func (a *application) googleAccount() *googleDrive {
	sy := &a.syncer
	if sy.driveRead {
		return sy.drive
	}
	sy.driveRead = true
	raw := ""
	if vault != nil {
		raw, _ = vault.Get(googleTokenName)
	}
	if raw == "" {
		data, _ := os.ReadFile(a.googleTokenPath())
		raw = string(data)
	}
	var tok googleToken
	if json.Unmarshal([]byte(raw), &tok) == nil && tok.Refresh != "" {
		sy.drive = a.newGoogleDrive(tok)
	}
	return sy.drive
}

// keepGoogle keeps g as the account signed in, nil for none. Google is not
// told of a sign-out: it would sign out the user's other machines with it.
func (a *application) keepGoogle(g *googleDrive) error {
	a.syncer.drive, a.syncer.driveRead = g, true
	path := a.googleTokenPath()
	if g == nil {
		if vault != nil {
			vault.Delete(googleTokenName)
		}
		if path != "" {
			os.Remove(path)
		}
		return nil
	}
	data, err := json.Marshal(g.tok)
	if err != nil {
		return err
	}
	if vault != nil && vault.Set(googleTokenName, string(data)) == nil || path == "" {
		return nil
	}
	return writeAtomic(path, data, 0o600)
}

// googleSignIn opens Google's sign-in in the browser and syncs through the
// account's Drive once the user is back.
func (a *application) googleSignIn() {
	defer a.publishUI()
	sy := &a.syncer
	if sy.login != nil {
		return
	}
	sy.googleErr = ""
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	l := &googleLogin{state: rand.Text(), verifier: rand.Text() + rand.Text(), redirect: sy.client.redirect, back: make(chan url.Values, 1), cancel: cancel}
	var srv *http.Server
	if l.redirect == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			cancel()
			sy.googleErr = err.Error()
			return
		}
		l.redirect = "http://" + ln.Addr().String()
		srv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if !l.take(r.URL.Query()) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `<!DOCTYPE html><meta name="viewport" content="width=device-width"><title>OpenBar</title><body style="font:16px system-ui;display:grid;place-items:center;min-height:90vh;color-scheme:light dark"><p>%s</p>`,
				html.EscapeString(lang.T("可以关掉这个页面，回到 OpenBar 了。")))
		})}
		go srv.Serve(ln)
	}
	sum := sha256.Sum256([]byte(l.verifier))
	q := url.Values{"client_id": {sy.client.id}, "redirect_uri": {l.redirect}, "response_type": {"code"}, "scope": {googleScope},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {l.state}, "access_type": {"offline"}, "prompt": {"consent"}} // consent, or a second sign-in brings no refresh token
	sy.login = l
	done := func(g *googleDrive, err error) {
		a.post(func() {
			defer a.publishUI()
			if sy.login != l {
				return // canceled
			}
			sy.login = nil
			was := a.googleAccount()
			if err == nil {
				err = a.keepGoogle(g)
			}
			if err != nil {
				sy.googleErr = googleTrouble(err)
				return
			}
			if a.set.SyncTo == googleTarget && was != nil && was.tok.Email == g.tok.Email && a.lastSync() != nil {
				sy.err, sy.mod, sy.signedOut = "", "", false // the same account again: what changed here meanwhile goes to it
				sy.unwatch()
				a.updateSyncWatch()
				a.pullSync()
			} else {
				a.startSync(googleTarget)
			}
			if a.toFront != nil {
				a.toFront()
			}
		})
	}
	if err := a.openBrowser(sy.google.auth + "?" + q.Encode()); err != nil {
		cancel()
		if srv != nil {
			srv.Close()
		}
		sy.login, sy.googleErr = nil, err.Error()
		return
	}
	a.spawn(func() {
		defer cancel()
		var v url.Values
		select {
		case v = <-l.back:
		case <-ctx.Done():
		}
		if srv != nil { // the page that says so goes out first
			quit, stop := context.WithTimeout(context.Background(), 2*time.Second)
			srv.Shutdown(quit)
			stop()
		}
		if v == nil {
			done(nil, errors.New(lang.T("登录超时，请重试")))
			return
		}
		if e := v.Get("error"); e != "" {
			if e == "access_denied" {
				e = lang.T("你取消了授权")
			}
			done(nil, errors.New(e))
			return
		}
		g := a.newGoogleDrive(googleToken{})
		access, refresh, scope, life, err := g.tokenRequest(url.Values{"grant_type": {"authorization_code"}, "code": {v.Get("code")},
			"code_verifier": {l.verifier}, "redirect_uri": {l.redirect}})
		if err == nil && (refresh == "" || !slices.Contains(strings.Fields(scope), googleScope)) {
			err = errors.New(lang.T("没有拿到云端硬盘的权限，请重新登录并勾选它"))
		}
		if err == nil {
			g.tok.Refresh, g.access, g.expires = refresh, access, time.Now().Add(life-time.Minute)
			g.tok.Email, err = g.email()
		}
		done(g, err)
	})
}

func (a *application) cancelGoogle() {
	if l := a.syncer.login; l != nil {
		a.syncer.login = nil
		l.cancel()
	}
	a.publishUI()
}

// googleBack is a URL the app was opened with: a sign-in's answer, on a phone
// or a tablet.
func (a *application) googleBack(raw string) {
	l := a.syncer.login
	if l == nil || !strings.HasPrefix(raw, l.redirect) {
		return
	}
	if u, err := url.Parse(raw); err == nil {
		l.take(u.Query())
	}
}

func googleTrouble(err error) string {
	if errors.Is(err, errGoogleSignedOut) {
		return lang.T("谷歌登录已失效，请重新登录")
	}
	return err.Error()
}

// googleStatus is what the account's button and panel show.
type googleStatus struct {
	email, trouble string // email "" signed out
	at             time.Time
	login          bool // under way in the browser
	chosen         bool // the setup syncs there, if it can
	waits          bool // the charts here stay as they are for now
}

func (a *application) googleStatusNow() googleStatus {
	sy := &a.syncer
	st := googleStatus{login: sy.login != nil, trouble: sy.googleErr, chosen: a.set.SyncTo == googleTarget, waits: sy.waits}
	if st.chosen {
		if g := a.googleAccount(); g != nil && !sy.signedOut {
			st.email, st.at = g.tok.Email, a.set.SyncAt
		}
		st.trouble = cmp.Or(st.trouble, sy.err)
	}
	return st
}

// hasGoogleAccount is whether this build signs in to Google, or did.
func (a *application) hasGoogleAccount() bool {
	return a.syncer.hasGoogle || a.set.SyncTo == googleTarget
}

var personIcon = svg("<circle cx='8' cy='5.4' r='2.9'/><path d='M2.6 14c.5-3 2.6-4.6 5.4-4.6s4.9 1.6 5.4 4.6'/>")

// accountFace is the account's round picture, size across: its first letter,
// or a figure signed out.
func accountFace(t *ui.Theme, k palette, email string, size float32) {
	face := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Align(s.Center), s.Justify(s.Center))
	face.Children(func() {
		if email == "" {
			ui.Icon(personIcon).Style(s.Width(size*0.7), s.Height(size*0.7), s.TextColor(t.TextMuted))
			return
		}
		face.Style(s.Background(k.accent))
		ui.Text(strings.ToUpper(string([]rune(email)[:1]))).Style(s.FontSize(size*0.5), s.FontWeight(600), s.TextColor(s.Hex("#ffffff")))
	})
}

// accountButton, at the top right of the tabs (or of a phone's chart and
// watchlist headers), is the Google account the setup syncs through: a click
// shows it, or signs in. A red dot says it has trouble.
func (a *application) accountButton(t *ui.Theme, k palette) {
	status := modelValue(a, a.googleStatusNow)
	open := a.popup(&a.accountMenu)
	size, dotInset := float32(32), float32(3)
	margin := s.Margin(0, 10, 4+(tabHeight-4-32)/2, 0)
	if a.phone {
		size, dotInset = 36, 4
		margin = s.Margin(0)
	}
	b := ui.ButtonBase().Key("account").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(size/2), margin, s.Cursor(s.CursorPointer), popupButtonStyle(k, open.Get)).
		Label(lang.T("谷歌账号")).Tooltip(func() string { return cmp.Or(status.Get().email, lang.T("谷歌账号")) })
	b.Children(func() {
		ui.DynamicOn(status.Get, func(st googleStatus) {
			accountFace(t, k, st.email, 24)
			if st.trouble != "" {
				ui.Box().Style(s.Position(s.Absolute), s.Right(dotInset), s.Top(dotInset), s.Width(8), s.Height(8), s.Radius(4), s.Background(k.down))
			}
		})
	})
	b.OnClick(func() { a.setPopup(&a.accountMenu, !a.accountMenu) })
	a.popover(b, open, func(_ ui.Element, m *menuKeys) {
		w := float32(320)
		if a.phone && a.winW > 0 {
			w = min(w, a.winW-24)
		}
		ui.Column().Style(s.Width(w), s.Padding(16)).Children(func() {
			ui.DynamicOn(status.Get, func(st googleStatus) {
				if st.email == "" {
					ui.Text(lang.T("谷歌账号")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text), s.Padding(0, 0, 6, 0))
				}
				a.googlePanel(t, k, st, func() {
					ui.Button(lang.T("同步设置…")).OnClick(func() {
						a.setPopup(&a.accountMenu, false)
						a.openSettingsPage("同步")
					})
				})
			})
		})
	})
}

// googlePanel signs in to Google and out: under accountButton, and in the
// settings of a phone, which has no tabs. more are its other buttons once
// signed in.
func (a *application) googlePanel(t *ui.Theme, k palette, st googleStatus, more func()) {
	if st.email != "" {
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
			accountFace(t, k, st.email, 36)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(st.email).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text), s.SingleLine(true))
				if st.trouble == "" && !st.at.IsZero() {
					ui.Text(lang.T("上次同步")+" "+st.at.Local().Format("2006-01-02 15:04:05")).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(t.TextMuted), s.SingleLine(true))
				}
			})
		})
	} else {
		sectionNote(t, "登录后，所有设备都是同一份：自选、图表、指标、画线和警报，改哪台都一样。第一次登录时，如果账号里和这台各有一份，会问你用哪份。数据存在你自己的谷歌云端硬盘里，我们看不到。")
	}
	if st.trouble != "" {
		ui.Text(st.trouble).Style(s.FontSize(12), s.TextColor(k.down), s.Padding(6, 0, 0, 0))
	}
	if st.email != "" && st.waits {
		a.syncWaits(t)
	}
	buttonsRight(func() {
		switch {
		case st.login:
			ui.Text(lang.T("请在浏览器里完成登录…")).Style(s.FontSize(12.5), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0))
			ui.Button(lang.T("取消")).Label(lang.T("取消谷歌登录")).OnClick(a.cancelGoogle)
		case st.email != "":
			more()
			ui.Button(lang.T("退出登录")).OnClick(a.stopSync)
		default:
			if st.chosen {
				ui.Button(lang.T("停止同步")).OnClick(a.stopSync)
			}
			ui.PrimaryButton(lang.T("用谷歌账号登录")).Key("google-sign-in").OnClick(a.googleSignIn)
		}
	})
}
