package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// mailSettings is the user's own mail account, which the alerts asked to go by
// mail are sent through. It is this machine's alone: no export has it.
//
// After hgfs7273-pixel's Android port of OpenBar (MIT).
type mailSettings struct {
	Host string `json:",omitempty"`
	Port string `json:",omitempty"` // "" for 465
	User string `json:",omitempty"` // the address it is sent from
	// Pass is kept in the system's vault where there is one, as TqPass is.
	Pass   string `json:",omitempty"`
	PassIn string `json:",omitempty"`
	To     string `json:",omitempty"` // addresses, a comma between them; "" for User
}

func (m mailSettings) ready() bool { return m.Host != "" && m.User != "" }

// mailTest is the settings' 发送测试邮件: gen tells its answers apart.
type mailTest struct {
	gen     int
	running bool
	ok      bool
	text    string
}

// mailRoots checks a mail server's certificate; the tests have their own.
var mailRoots = &tls.Config{}

// sendMail sends a plain text through m's server, encrypted from the start on
// port 465, else once the server has agreed to it (STARTTLS). It sends nothing,
// the password least of all, to one that does not encrypt.
func sendMail(m mailSettings, subject, body string) error {
	from, err := mail.ParseAddress(strings.TrimSpace(m.User))
	if err != nil {
		return errors.New(lang.T("邮箱账号要写完整的地址，如 name@example.com"))
	}
	to, err := mail.ParseAddressList(cmp.Or(strings.TrimSpace(strings.ReplaceAll(m.To, "，", ",")), from.Address))
	if err != nil {
		return errors.New(lang.T("收件人地址不对，多个地址用逗号隔开"))
	}
	host, port := strings.TrimSpace(m.Host), cmp.Or(strings.TrimSpace(m.Port), "465")
	conf := mailRoots.Clone()
	conf.ServerName = host
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	if port == "465" {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Close()
	if port != "465" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New(lang.T("这个端口不支持加密，没有发送。换成 465 或 587 试试"))
		}
		if err := c.StartTLS(conf); err != nil {
			return err
		}
	}
	if m.Pass != "" {
		if err := c.Auth(smtp.PlainAuth("", from.Address, m.Pass, host)); err != nil {
			return errors.New(lang.F("登录邮箱失败：%s。很多邮箱要用单独的授权码或应用专用密码，不是登录密码", shorten(err.Error(), 120)))
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	var all []string
	for _, a := range to {
		if err := c.Rcpt(a.Address); err != nil {
			return err
		}
		all = append(all, a.String())
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "From: OpenBar <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n",
		from.Address, strings.Join(all, ", "), mime.BEncoding.Encode("UTF-8", subject), time.Now().Format(time.RFC1123Z))
	for text := base64.StdEncoding.EncodeToString([]byte(body)); text != ""; {
		n := min(len(text), 76)
		fmt.Fprintf(w, "%s\r\n", text[:n])
		text = text[n:]
	}
	if err := w.Close(); err != nil {
		return err
	}
	c.Quit() // it is sent, whatever the server says to this
	return nil
}

// mailAlert sends an alert that fired by mail, and says so if it could not.
func (a *application) mailAlert(text, msg string) {
	if !a.set.Mail.ready() {
		return
	}
	m, send, body := a.set.Mail, a.sendMail, text
	if msg != "" {
		body += "\n\n" + msg
	}
	a.spawn(func() {
		if err := send(m, "OpenBar · "+text, body); err != nil {
			a.post(func() { a.notify(lang.F("警报邮件没发出去：%s", shorten(err.Error(), 200)), "") })
		}
	})
}

func (a *application) testMail() {
	t := &a.mailTest
	t.gen++
	gen, m, send := t.gen, a.set.Mail, a.sendMail
	t.running, t.ok, t.text = true, false, lang.T("正在发送…")
	subject, body := lang.T("OpenBar 测试邮件"), lang.T("收到这封信，说明警报邮件设置好了。")
	a.spawn(func() {
		err := send(m, subject, body)
		a.post(func() {
			if t.gen != gen {
				return
			}
			if t.running, t.ok, t.text = false, err == nil, lang.T("已发送，去收件箱看看"); err != nil {
				t.text = lang.F("没发出去：%s", shorten(err.Error(), 200))
			}
			a.publishUI()
		})
	})
}

// mailSection is the mail account, on the settings' 网络 page.
func (a *application) mailSection(t *ui.Theme, k palette) {
	m := &a.set.Mail
	field := func(label, key, hint string, value *string, password bool) {
		row(label, func() {
			text := ui.NewSignal(*value)
			ui.TextInput(text).OnChange(func() { *value = text.Peek(); a.publishUI() }).Password(password).Placeholder(hint).Key(key).
				Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.FontSize(13), s.Background(k.field)).Label(lang.T(label))
		})
	}
	section(t, "警报邮件")
	sectionNote(t, "填好自己的邮箱后，警报的「通知」里会多出「邮件」。")
	field("SMTP 服务器", "mail-host", "smtp.gmail.com", &m.Host, false)
	field("SMTP 端口", "mail-port", "465", &m.Port, false)
	field("邮箱账号", "mail-user", "name@example.com", &m.User, false)
	field("授权码", "mail-pass", lang.T("邮箱的授权码或应用专用密码"), &m.Pass, true)
	field("收件人", "mail-to", lang.T("留空就发给自己"), &m.To, false)
	test := modelValue(a, func() mailTest { return a.mailTest })
	ready := modelValue(a, func() bool { return a.set.Mail.ready() })
	row("试一下", func() {
		ui.Button(lang.T("发送测试邮件")).Key("mail-test").Disabled(func() bool { return test.Get().running || !ready.Get() }).OnClick(func() {
			a.testMail()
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
		where := "授权码存在这台设备的设置文件里，不会进导出；设了同步密码才会加密同步。"
		if vault != nil {
			where = "授权码存在系统凭据库里，不会进导出；设了同步密码才会加密同步。"
		}
		ui.Text(lang.T(where)).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		ui.Text(lang.T("邮件直接连邮箱服务器，不走代理。")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
	})
}
