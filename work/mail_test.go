package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"candle/lang"
)

// mailServer is an SMTP server on this machine, returning its port and what
// it heard once a session ends.
func mailServer(t *testing.T, encrypts bool) (port string, heard chan string) {
	t.Helper()
	web := httptest.NewUnstartedServer(nil)
	web.StartTLS()
	t.Cleanup(web.Close)
	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	was := mailRoots
	mailRoots = &tls.Config{RootCAs: roots}
	t.Cleanup(func() { mailRoots = was })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	heard = make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		var log strings.Builder
		defer func() { conn.Close(); heard <- log.String() }()
		r, say := bufio.NewReader(conn), func(s string) { conn.Write([]byte(s + "\r\n")) }
		say("220 here")
		for data := false; ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			log.WriteString(line)
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case data:
				if cmd == "." {
					data = false
					say("250 taken")
				}
			case strings.HasPrefix(cmd, "EHLO"):
				if _, over := conn.(*tls.Conn); over || !encrypts {
					say("250-here\r\n250 AUTH PLAIN")
				} else {
					say("250-here\r\n250 STARTTLS")
				}
			case cmd == "STARTTLS":
				say("220 go")
				conn = tls.Server(conn, web.TLS)
				r = bufio.NewReader(conn)
				log.WriteString("[encrypted]\n")
			case strings.HasPrefix(cmd, "AUTH"):
				say("235 in")
			case cmd == "DATA":
				data = true
				say("354 go")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	_, port, _ = net.SplitHostPort(l.Addr().String())
	return port, heard
}

func TestSendMail(t *testing.T) {
	port, heard := mailServer(t, true)
	body := strings.Repeat("BTC 上穿 80,000。", 20)
	err := sendMail(mailSettings{Host: "127.0.0.1", Port: port, User: "me@example.com", Pass: "app-pass", To: "a@example.com，b@example.com"}, "OpenBar · 警报", body)
	if err != nil {
		t.Fatal(err)
	}
	log := <-heard
	before, after, ok := strings.Cut(log, "[encrypted]\n")
	if !ok || strings.Contains(before, "AUTH") || strings.Contains(before, "MAIL") {
		t.Errorf("before it was encrypted the server heard %q", before)
	}
	_, text, _ := strings.Cut(after, "base64\r\n\r\n")
	text, _, _ = strings.Cut(text, ".\r\n")
	got, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(text, "\r\n", ""))
	if string(got) != body || !strings.Contains(after, "RCPT TO:<a@example.com>") || !strings.Contains(after, "RCPT TO:<b@example.com>") {
		t.Errorf("the server heard\n%s\nthe text %q", after, got)
	}
}

func TestMailStaysOffAnOpenLine(t *testing.T) {
	port, heard := mailServer(t, false)
	err := sendMail(mailSettings{Host: "127.0.0.1", Port: port, User: "me@example.com", Pass: "app-pass"}, "s", "b")
	if err == nil {
		t.Fatal("sent without encryption")
	}
	if log := <-heard; strings.Contains(log, "AUTH") || strings.Contains(log, "MAIL") {
		t.Errorf("the server heard %q", log)
	}
}

// An alert asked to goes by mail; the choice shows once there is an account,
// which no export has.
func TestAlertsByMail(t *testing.T) {
	a := testApp()
	a.spawn = func(f func()) { f() }
	var sent []string
	fails := false
	a.sendMail = func(m mailSettings, subject, body string) error {
		sent = append(sent, m.User+"|"+subject)
		if fails {
			return errors.New("no route")
		}
		return nil
	}
	tt := newTester(a, true)
	a.openAlerts(0)
	tt.Frame()
	tt.Frame()
	if tt.HasText("邮件") {
		t.Fatal("offered without an account")
	}
	click(t, tt, "关闭警报")
	a.set.Mail = mailSettings{Host: "smtp.example.com", User: "me@example.com", Pass: "app-pass"}
	a.openAlerts(0)
	tt.Frame()
	tt.Frame()
	click(t, tt, "邮件")
	a.af.price = "99999"
	click(t, tt, "创建警报")
	if len(a.set.Alerts) != 1 || !a.set.Alerts[0].Mail {
		t.Fatalf("alerts %+v", a.set.Alerts)
	}
	al := a.set.Alerts[0]
	a.fireAlert(al, 99999, 0, "", time.Now())
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "me@example.com|OpenBar · 警报触发：") {
		t.Errorf("sent %q", sent)
	}
	fails = true
	a.fireAlert(al, 99999, 0, "", time.Now())
	if said := a.notices[len(a.notices)-1].text; !strings.Contains(said, "no route") {
		t.Errorf("a failure says %q", said)
	}
	if data, err := a.bundle(time.Now()); err != nil || strings.Contains(string(data), "app-pass") || strings.Contains(string(data), "smtp.example.com") {
		t.Errorf("an export has the account: %v", err)
	}
}

func TestMailSettings(t *testing.T) {
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.sendMail = func(m mailSettings, _, _ string) error { return errors.New(m.Host + " says no") }
	tt := newTester(a, true)
	a.openSettings()
	tt.Frame()
	click(t, tt, "网络")
	a.set.Mail = mailSettings{Host: "smtp.example.com", User: "me@example.com"}
	a.publishUI()
	tt.Frame()
	click(t, tt, "发送测试邮件")
	tt.Frame()
	if want := lang.F("没发出去：%s", "smtp.example.com says no"); !tt.HasText(want) {
		t.Errorf("no %q among %q", want, tt.Texts())
	}
	shot(t, tt, "settings-mail")
	click(t, tt, "取消")
	if a.set.Mail != (mailSettings{}) {
		t.Errorf("取消 kept %+v", a.set.Mail)
	}
}
