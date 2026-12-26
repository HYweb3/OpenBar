package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"candle/market"
	"candle/secret"
)

// startProxy is a proxy asking for me and s3cret that takes every
// connection to target, counting them: SOCKS5, or HTTP with CONNECT.
func startProxy(t *testing.T, socks bool, target string) (port string, through *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	through = &atomic.Int32{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				ok := false
				if socks {
					ok = socksHello(c, r)
				} else {
					ok = connectHello(c, r)
				}
				if !ok {
					return
				}
				through.Add(1)
				up, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer up.Close()
				go io.Copy(up, r)
				io.Copy(c, up)
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, through
}

func connectHello(c net.Conn, r *bufio.Reader) bool {
	req, err := http.ReadRequest(r)
	if err != nil {
		return false
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("me:s3cret"))
	if req.Method != http.MethodConnect || req.Header.Get("Proxy-Authorization") != want {
		io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
		return false
	}
	io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
	return true
}

func socksHello(c net.Conn, r *bufio.Reader) bool {
	head := make([]byte, 2)
	io.ReadFull(r, head)
	io.CopyN(io.Discard, r, int64(head[1]))
	c.Write([]byte{5, 2})
	field := func() string {
		n, _ := r.ReadByte()
		b := make([]byte, n)
		io.ReadFull(r, b)
		return string(b)
	}
	r.ReadByte()
	if user, pass := field(), field(); user != "me" || pass != "s3cret" {
		c.Write([]byte{1, 1})
		return false
	}
	c.Write([]byte{1, 0})
	io.ReadFull(r, make([]byte, 3))
	switch kind, _ := r.ReadByte(); kind {
	case 1:
		io.ReadFull(r, make([]byte, 4))
	case 3:
		field()
	default:
		io.ReadFull(r, make([]byte, 16))
	}
	var port uint16
	binary.Read(r, binary.BigEndian, &port)
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	return true
}

// REST and WebSocket connections both go through the proxy of the settings,
// logging in, and the test button tells what is wrong with one.
func TestAppProxyCarriesRESTAndWebSocket(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			c, err := websocket.Accept(w, r, nil)
			if err == nil {
				c.Write(r.Context(), websocket.MessageText, []byte("tick"))
				c.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
		io.WriteString(w, "{}")
	}))
	defer srv.Close()
	target := srv.Listener.Addr().String()
	was := http.DefaultTransport
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = market.Proxy
	http.DefaultTransport = tr
	wasURL := proxyTestURL
	proxyTestURL = "https://example.com/ping" // the server's certificate is for it
	defer func() { http.DefaultTransport, proxyTestURL = was, wasURL; market.SetProxy(nil) }()

	for _, mode := range []string{"http", "socks5"} {
		port, through := startProxy(t, mode == "socks5", target)
		a := testApp()
		a.set.Proxy = proxySettings{Mode: mode, Host: "127.0.0.1", Port: port, User: "me", Pass: "s3cret"}
		a.applyProxy()
		client := &http.Client{Transport: tr}
		res, err := client.Get("https://example.com/")
		if err != nil {
			t.Fatal(mode, err)
		}
		res.Body.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "wss://example.com/ws", &websocket.DialOptions{HTTPClient: client})
		if err != nil {
			t.Fatal(mode, err)
		}
		if _, msg, err := ws.Read(ctx); err != nil || string(msg) != "tick" {
			t.Fatalf("%s: %q %v", mode, msg, err)
		}
		if n := through.Load(); n != 2 {
			t.Errorf("%s: %d connections through the proxy, want 2", mode, n)
		}
		tr.CloseIdleConnections()

		u, _ := a.set.Proxy.url()
		if _, err := tryProxy(u); err != nil {
			t.Errorf("%s: the test failed: %v", mode, err)
		}
		u.User = url.UserPassword("me", "wrong")
		_, err = tryProxy(u)
		if err == nil || proxyErrText(err) != "代理要求登录：检查用户名和密码" {
			t.Errorf("%s: a wrong password reads %v", mode, err)
		}
	}
	_, err := tryProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:1"})
	if err == nil || !strings.HasPrefix(proxyErrText(err), "连不上代理") {
		t.Errorf("no proxy there reads %v", err)
	}
	market.SetProxy(&url.URL{Scheme: "http", Host: "10.0.0.1:1"})
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:9/hook", nil)
	if u, _ := market.Proxy(req); u != nil {
		t.Errorf("this machine is reached through %v", u)
	}
}

// The settings' page sets the proxy: kept on 确认 without the password in
// the file or an export, put back on 取消.
func TestProxySettingsPage(t *testing.T) {
	defer market.SetProxy(nil)
	dir := t.TempDir()
	vault = secret.NewMemory()
	defer func() { vault = nil }()
	a := testApp()
	a.file = filepath.Join(dir, "settings.json")
	tt := ui.NewTester(a.render, 1320, 820)
	a.openSettingsPage("网络")
	tt.Frame()
	click(t, tt, "跟随系统")
	click(t, tt, "SOCKS5")
	for label, text := range map[string]string{"主机": "127.0.0.1", "端口": "7890", "用户名": "me", "密码": "s3cret"} {
		field, ok := tt.AccessByRole(ui.RoleTextField, label)
		if !ok {
			t.Fatal("no field", label)
		}
		tt.ClickAt(testPoint(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2))
		tt.Type(text)
	}
	tt.Frame()
	shoot(t, "network", tt)
	click(t, tt, "确认")
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if u, _ := market.Proxy(req); u == nil || u.String() != "socks5://me:s3cret@127.0.0.1:7890" {
		t.Fatalf("the proxy is %v, settings %+v", u, a.set.Proxy)
	}
	data, _ := os.ReadFile(a.file)
	if strings.Contains(string(data), "s3cret") || !strings.Contains(string(data), "7890") {
		t.Errorf("the file has the password, or not the proxy")
	}
	if got := loadSettings(a.file).Proxy; got.Pass != "s3cret" || got.Mode != "socks5" {
		t.Errorf("read back %+v", got)
	}
	if got := machineOwn(a.set, settings{}).Proxy; got != (proxySettings{}) {
		t.Errorf("an export carries %+v", got)
	}

	a.openSettingsPage("网络")
	a.set.Proxy.Port = "1"
	if a.current().Proxy.Port != "7890" {
		t.Error("a proxy still being typed is saved")
	}
	a.closeSettings(false)
	if a.set.Proxy.Port != "7890" {
		t.Error("取消 kept the change")
	}
}
