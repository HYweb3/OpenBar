package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// China's futures have seconds' bars once a 快期 account is confirmed, which
// opens Shinnytech's (TqSdk) to them: before, the menu leaves 5, 15 and 30
// seconds out and a chart opened at 15 seconds shows minutes; after, the
// menu offers them and the chart takes them (#113).
func TestCnFutureSecondsFollowTheAccount(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	a.open("SHFE:au", "15s")
	tt.Frame()
	if a.interval != "1m" {
		t.Fatalf("with no account, opened at 15 seconds: showing %s", a.interval)
	}
	click(t, tt, "切换周期")
	if tt.HasText("15秒") || tt.HasText("5秒") || tt.HasText("30秒") {
		t.Fatal("the menu offers seconds on a future with no account")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	openSettings(t, tt, "数据源")
	a.set.TqUser, a.set.TqPass = "me", "secret"
	click(t, tt, "确认")
	if !a.tq.HasLogin() {
		t.Fatal("确认 did not log TqSdk in")
	}
	click(t, tt, "切换周期")
	for _, s := range []string{"5秒", "15秒", "30秒"} {
		if !tt.HasText(s) {
			t.Fatalf("no %s in the menu on a future with an account", s)
		}
	}
	click(t, tt, "30秒")
	if a.interval != "30s" || a.symbol != "SHFE:au" {
		t.Fatalf("30秒 picked on SHFE:au: showing %s %s", a.symbol, a.interval)
	}
	a.open("SHFE:au2608", "5s")
	if a.interval != "5s" {
		t.Fatalf("a month opened at 5 seconds shows %s", a.interval)
	}
}
