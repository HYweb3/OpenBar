package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// proxySettings are the app's own proxy, Mode "" for the system's. It is
// this machine's: no export has it, and the sync folder only sealed.
type proxySettings struct {
	Mode string `json:",omitempty"` // "http", "https" or "socks5"
	Host string `json:",omitempty"`
	Port string `json:",omitempty"`
	User string `json:",omitempty"`
	// Pass is kept in the system's vault where there is one, as TqPass is:
	// in the file PassIn names it, Pass blank.
	Pass   string `json:",omitempty"`
	PassIn string `json:",omitempty"`
}

var proxyModes = []option{{"", "跟随系统"}, {"http", "HTTP"}, {"https", "HTTPS"}, {"socks5", "SOCKS5"}}

// url is the proxy to go through, nil for the system's.
func (p proxySettings) url() (*url.URL, error) {
	switch p.Mode {
	case "":
		return nil, nil
	case "http", "https", "socks5":
	default:
		return nil, errors.New(lang.T("不支持这种代理"))
	}
	host := strings.Trim(strings.TrimSpace(p.Host), "[]")
	if host == "" || strings.ContainsAny(host, "/@ ") {
		return nil, errors.New(lang.T("主机只填域名或 IP，如 127.0.0.1"))
	}
	port, err := strconv.Atoi(strings.TrimSpace(p.Port))
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New(lang.T("端口是 1 到 65535 的数字"))
	}
	u := &url.URL{Scheme: p.Mode, Host: net.JoinHostPort(host, strconv.Itoa(port))}
	if p.User != "" {
		u.User = url.UserPassword(p.User, p.Pass)
	}
	return u, nil
}

// applyProxy goes through the proxy of the settings from now on; one that
// cannot be is told, the system's taking its place.
func (a *application) applyProxy() {
	u, err := a.set.Proxy.url()
	if err != nil {
		a.notify(lang.F("代理设置无效，暂时跟随系统：%s", err.Error()), "")
	}
	market.SetProxy(u)
}

// reconnect has all that streams connect again, as through a new proxy.
func (a *application) reconnect() {
	var open []*cell
	for _, c := range a.allCells() {
		if c.share != nil {
			open = append(open, c)
		}
	}
	for _, c := range open { // all first: a feed goes with the last chart on it
		a.on(c, a.park)
	}
	for _, c := range open {
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
	for sym, f := range a.books {
		f.stop()
		delete(a.books, sym)
	}
	for sym, f := range a.liqs {
		f.stop()
		delete(a.liqs, sym)
	}
	a.syncBooks()
	a.syncLiqs()
	a.watchQuotes()
	a.loadAll()
	a.loadPerps()
	a.loadExchanges()
	a.loadStocks()
}

// proxyTest is the settings' 测试连接: gen tells its answers apart.
type proxyTest struct {
	gen     int
	running bool
	ok      bool
	text    string
}

// proxyTestURL answers from anywhere, so that what fails is the proxy.
var proxyTestURL = "https://data-api.binance.vision/api/v3/ping"

func (a *application) testProxy() {
	t := &a.proxyTest
	t.gen++
	gen := t.gen
	u, err := a.set.Proxy.url()
	if err != nil {
		t.running, t.ok, t.text = false, false, err.Error()
		return
	}
	t.running, t.ok, t.text = true, false, lang.T("正在连接…")
	a.spawn(func() {
		took, err := tryProxy(u)
		a.post(func() {
			if t.gen != gen {
				return
			}
			t.running, t.ok = false, err == nil
			if err != nil {
				t.text = proxyErrText(err)
			} else {
				t.text = lang.F("连接成功，用时 %d 毫秒", took.Milliseconds())
			}
		})
	})
}

// tryProxy asks for proxyTestURL through u, the system's proxy for nil.
func tryProxy(u *url.URL) (time.Duration, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	defer tr.CloseIdleConnections()
	tr.Proxy = market.SystemProxy
	if u != nil {
		tr.Proxy = http.ProxyURL(u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxyTestURL, nil)
	if err != nil {
		return 0, err
	}
	began := time.Now()
	res, err := tr.RoundTrip(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode == http.StatusProxyAuthRequired {
		return 0, errors.New(http.StatusText(res.StatusCode))
	}
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %s", res.Status)
	}
	return time.Since(began), nil
}

// proxyErrText is why the test failed, in the user's words.
func proxyErrText(err error) string {
	text := err.Error()
	var dns *net.DNSError
	var netErr net.Error
	switch {
	case strings.Contains(text, http.StatusText(http.StatusProxyAuthRequired)),
		strings.Contains(text, "username/password authentication failed"),
		strings.Contains(text, "no acceptable authentication methods"):
		return lang.T("代理要求登录：检查用户名和密码")
	case errors.As(err, &dns):
		return lang.F("找不到主机 %s", dns.Name)
	case strings.Contains(text, "refused"):
		return lang.T("连不上代理：检查主机和端口，以及代理软件是否在运行")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return lang.T("连接超时：10 秒内没有回应")
	case strings.Contains(text, "first record does not look like a TLS handshake"),
		strings.Contains(text, "proxyconnect") && (strings.Contains(text, "reset by peer") || strings.HasSuffix(text, "EOF")),
		strings.Contains(text, "malformed HTTP response"),
		strings.Contains(text, "unexpected protocol version"):
		return lang.T("代理类型不对：换成 HTTP 或 SOCKS5 再试")
	}
	return lang.F("连接失败：%s", shorten(text, 160))
}

// networkPage is the app's own proxy, and the mail account.
func (a *application) networkPage(t *ui.Theme, k palette) {
	p := &a.set.Proxy
	field := func(label, key, hint string, value *string, password bool) {
		row(label, func() {
			text := ui.NewSignal(*value)
			ui.TextInput(text).OnChange(func() { *value = text.Peek() }).Password(password).Placeholder(hint).Key(key).
				Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T(label))
		})
	}
	section(t, "代理")
	sectionNote(t, "行情、交易、提醒和更新都走这里选的代理，确认后马上生效，不用重启。跟随系统时，用系统设置里的代理或 HTTPS_PROXY 环境变量。")
	ui.DynamicOn(modelValue(a, func() string { return p.Mode }).Get, func(mode string) {
		row("代理类型", func() {
			a.dropdown("代理类型", proxyModes, mode, func(v string) {
				p.Mode = v
				a.publishUI()
			})
		})
		if mode != "" {
			field("主机", "proxy-host", "127.0.0.1", &p.Host, false)
			field("端口", "proxy-port", "7890", &p.Port, false)
			field("用户名", "proxy-user", lang.T("没有就留空"), &p.User, false)
			field("密码", "proxy-pass", lang.T("没有就留空"), &p.Pass, true)
		}
	})
	test := modelValue(a, func() proxyTest { return a.proxyTest })
	row("连接", func() {
		ui.Button(lang.T("测试连接")).Key("proxy-test").Disabled(func() bool { return test.Get().running }).OnClick(func() {
			a.testProxy()
			a.publishUI()
		})
		ui.Text(func() string { return test.Get().text }).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.Padding(s.Pad(0, 0, 0, 10).Logical()), s.TextColor(func() s.Color {
			switch r := test.Get(); {
			case r.running:
				return t.TextMuted
			case r.ok:
				return k.up
			}
			return k.down
		}))
	})
	rowHint(func() {
		where := "密码存在这台电脑的设置文件里，不会进导出；设了同步密码才会加密同步。"
		if vault != nil {
			where = "密码存在系统凭据库里，不会进导出；设了同步密码才会加密同步。"
		}
		ui.Text(lang.T(where)).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		ui.Text(lang.T("不走代理的：本机地址（MT5、本地接口）和通达信行情。不支持 PAC 脚本和 SOCKS4。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
	})
	a.mailSection(t, k)
}
