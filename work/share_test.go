package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"candle/trading"
)

// shareSource is a chart worth sharing: a script of the user's, a built-in
// indicator, drawings and a note on BTCUSDT 4h, and every secret the
// settings can hold.
func shareSource(t *testing.T) *application {
	t.Helper()
	a := setupApp(t) // a script of the user's on the chart, and the 快期 login
	a.openSynced("BTCUSDT", "4h")
	a.set.Chart.Type = "heikin"
	a.addIndicator(&indKinds[0])
	a.set.Drawings = map[string][]drawing{"BTCUSDT": {{ID: 7, Kind: "trend", Pts: []point{{T: 1, P: 1}, {T: 2, P: 2}}}, {ID: 8, Kind: "rect", Pts: []point{{T: 1, P: 3}, {T: 2, P: 4}}}}}
	a.set.Notes = map[string][]chartNote{"BTCUSDT": {{ID: 9, Text: "突破后回踩", CreatedAt: 5}}}
	a.set.Oanda = oandaSettings{Token: "oanda-secret-token", Account: "001-001-1234567-001"}
	a.set.TradeNotify.Webhook = "https://hooks.example/notify-secret"
	a.set.AutoTrade.SignalWebhook = "https://hooks.example/signal-secret"
	a.trading.Profiles = []trading.Config{{ID: "acct", Exchange: trading.Binance, Market: trading.Spot, APIKey: "api-key-secret", Secret: "api-secret-secret"}}
	a.realTrade.Config = a.trading.Profiles[0]
	return a
}

var shareSecrets = []string{"a-secret", "a-user", "oanda-secret-token", "001-001-1234567-001", "notify-secret", "signal-secret", "api-key-secret", "api-secret-secret", "TqPass", "Oanda"}

// unpack is what a share link carries, as JSON.
func unpack(t *testing.T, link string) string {
	t.Helper()
	packed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, shareScheme))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.ReadFrom(zr)
	return buf.String()
}

// The link copied from 分享图表 opens, on another machine, the same market,
// bars, type, indicators (the user's script with them), drawings and note,
// and carries none of the sender's secrets.
func TestShareLinkOpensTheChartElsewhere(t *testing.T) {
	a := shareSource(t)
	var link string
	a.copyText = func(s string) { link = s }
	tt := newTester(a, true)
	click(t, tt, "工具")
	click(t, tt, "分享图表…")
	if !a.sharing.Open || !a.modalOpen() {
		t.Fatal("分享图表… did not open its dialog")
	}
	click(t, tt, "复制分享链接")
	if !strings.HasPrefix(link, shareScheme) {
		t.Fatalf("copied %q", link)
	}
	carried := unpack(t, link)
	for _, s := range shareSecrets {
		if strings.Contains(carried, s) {
			t.Errorf("the link carries %q", s)
		}
	}

	b := testApp()
	b.indDir, b.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	tb := newTester(b, true)
	b.openShare()
	b.sharing.Link = "  " + link + "\n" // as pasted
	tb.Frame()
	click(t, tb, "打开链接")
	if b.sharing.Failed {
		t.Fatalf("opening failed: %s", b.sharing.Message)
	}
	if b.symbol != "BTCUSDT" || b.interval != "4h" || b.set.Chart.Type != "heikin" {
		t.Fatalf("opened %s %s %q", b.symbol, b.interval, b.set.Chart.Type)
	}
	if len(b.indicators) != len(a.indicators) || findInd(b, "pine:Mine") == nil || findInd(b, indKinds[0].key) == nil {
		t.Fatalf("indicators %+v, want those of %+v", b.indicators, a.indicators)
	}
	if k, ok := kindOf("pine:Mine"); !ok || k.broken != "" {
		t.Fatalf("the shared script does not run: %+v", k)
	}
	if src, err := os.ReadFile(filepath.Join(b.indDir, "Mine.pine")); err != nil || !strings.Contains(string(src), "indicator(\"Mine\")") {
		t.Fatalf("the script was not written: %v", err)
	}
	if got := b.set.Drawings["BTCUSDT"]; len(got) != 2 || got[0].Kind != a.set.Drawings["BTCUSDT"][0].Kind {
		t.Fatalf("drawings %+v", got)
	}
	if got := b.set.Notes["BTCUSDT"]; len(got) != 1 || got[0].Text != "突破后回踩" {
		t.Fatalf("notes %+v", got)
	}
	if b.set.TqPass != "" || b.set.Oanda.Token != "" || len(b.trading.Profiles) != 0 {
		t.Fatal("the link gave the other machine a credential")
	}
	if s := loadSettings(b.file); len(s.Drawings["BTCUSDT"]) != 2 || s.Charts[0].Symbol != "BTCUSDT" {
		t.Fatalf("the opened chart was not saved: %+v", s.Charts)
	}
	// Opened again, nothing doubles.
	click(t, tb, "打开链接")
	if len(b.set.Drawings["BTCUSDT"]) != 2 || len(b.set.Notes["BTCUSDT"]) != 1 {
		t.Fatal("opening the link twice doubled the drawings or notes")
	}
}

// A snapshot exported to a file imports back as the same chart.
func TestSnapshotFileExportsAndImports(t *testing.T) {
	a := shareSource(t)
	var data []byte
	a.sharing.saveFile = func(name string, d []byte) (string, error) {
		if !strings.HasSuffix(name, ".json") {
			t.Errorf("exported as %q", name)
		}
		data = d
		return "/exports/" + name, nil
	}
	tt := newTester(a, true)
	a.openShare()
	tt.Frame()
	click(t, tt, "导出快照文件…")
	if data == nil || a.sharing.Failed {
		t.Fatalf("exported nothing: %s", a.sharing.Message)
	}
	for _, s := range shareSecrets {
		if strings.Contains(string(data), s) {
			t.Errorf("the file carries %q", s)
		}
	}
	var sn chartSnapshot
	if json.Unmarshal(data, &sn) != nil || sn.Version != snapshotVersion || len(sn.Scripts) != 1 {
		t.Fatalf("exported %s", data)
	}

	b := testApp()
	b.indDir, b.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	b.sharing.openFile = func() ([]byte, error) { return data, nil }
	tb := newTester(b, true)
	b.openShare()
	tb.Frame()
	click(t, tb, "导入快照文件…")
	if b.sharing.Failed || b.symbol != "BTCUSDT" || b.interval != "4h" || len(b.set.Drawings["BTCUSDT"]) != 2 || findInd(b, "pine:Mine") == nil {
		t.Fatalf("imported %s %s, drawings %d: %s", b.symbol, b.interval, len(b.set.Drawings["BTCUSDT"]), b.sharing.Message)
	}
	if !tb.HasText(b.sharing.Message) {
		t.Fatal("the dialog does not say the snapshot opened")
	}
}

// A link that is not one, is damaged, too long or unzips past the limit
// is refused, the chart left as it was.
func TestBadShareLinksAreRefused(t *testing.T) {
	pack := func(raw []byte) string {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(raw)
		zw.Close()
		return shareScheme + base64.RawURLEncoding.EncodeToString(buf.Bytes())
	}
	for name, link := range map[string]string{
		"another scheme": "https://example.com/chart",
		"not base64":     shareScheme + "!!!",
		"not gzip":       shareScheme + base64.RawURLEncoding.EncodeToString([]byte("plain")),
		"too long":       shareScheme + strings.Repeat("A", maxShareLink+1),
		"zip bomb":       pack(bytes.Repeat([]byte(" "), maxSnapshot+10)),
		"not a snapshot": pack([]byte(`{"app":"Other","kind":"chart","version":1}`)),
		"newer version":  pack([]byte(`{"app":"OpenBar","kind":"chart","version":99,"symbol":"BTCUSDT","interval":"1h"}`)),
		"bad interval":   pack([]byte(`{"app":"OpenBar","kind":"chart","version":1,"symbol":"BTCUSDT","interval":"7x"}`)),
		"bad script":     pack([]byte(`{"app":"OpenBar","kind":"chart","version":1,"symbol":"BTCUSDT","interval":"1h","scripts":{"../evil.pine":""}}`)),
	} {
		if _, err := decodeShareLink(link); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	a := testApp()
	tt := newTester(a, true)
	a.openShare()
	a.sharing.Link = shareScheme + "!!!"
	tt.Frame()
	click(t, tt, "打开链接")
	if !a.sharing.Failed || a.symbol != "BTCUSDT" || !tt.HasText("分享链接已损坏") {
		t.Fatalf("a damaged link: failed %v, chart %s, says %q", a.sharing.Failed, a.symbol, a.sharing.Message)
	}
}
