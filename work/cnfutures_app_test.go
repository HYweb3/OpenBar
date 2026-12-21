package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"candle/market"
)

func TestCnFutureRouting(t *testing.T) {
	a := testApp()
	if sectionOf("SHFE:au") != "futures" || sectionOf("CFFEX:IF2606") != "futures" {
		t.Fatal("not with the futures")
	}
	if _, ok := a.feedOf("SHFE:au2606").(*market.TqSdk); !ok {
		t.Fatalf("feed %T", a.feedOf("SHFE:au2606"))
	}
	if got := byFeed([]string{"SHFE:au", "CME:NQ", "DCE:i", "BTCUSDT"}); len(got) != 3 {
		t.Fatalf("groups %v", got)
	}
	if v := a.venue("SHFE:au"); v != "上期所" {
		t.Fatalf("venue %q", v)
	}
	// Monday's minutes, from Friday's night to the day's close.
	sh, _ := time.LoadLocation("Asia/Shanghai")
	monday := time.Date(2026, 6, 1, 0, 0, 0, 0, sh).UnixMilli()
	friday := time.Date(2026, 5, 29, 21, 0, 0, 0, sh).UnixMilli()
	if from, open, to, minutes := dayWindow("SHFE:au", monday); from != friday-600_000 || open != friday || to != monday+18*3_600_000 || minutes != 555 {
		t.Errorf("Monday's window %v %v %v %d", time.UnixMilli(from), time.UnixMilli(open), time.UnixMilli(to), minutes)
	}
	for q, want := range map[string]string{"au": "SHFE:au", "hj": "SHFE:au", "au2606": "SHFE:au2606", "shfe:AU2606": "SHFE:au2606", "SR2605": "CZCE:SR605"} {
		if !slices.ContainsFunc(a.findings(q, 6), func(h market.Ticker) bool { return h.Symbol == want }) {
			t.Errorf("%s finds %v, not %s", q, a.findings(q, 6), want)
		}
	}
}

// With no 快期 account a future's chart says so and takes you to the
// account; 确认 keeps it, 取消 puts back the one before.
func TestCnFutureAccount(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	a.open("SHFE:au", "1h")
	a.loading, a.bars, a.err = false, nil, errText(market.ErrTqLogin)
	a.publishUI()
	tt.Frame()
	if !tt.HasText(market.ErrTqLogin.Error()) {
		t.Fatal("the chart does not say why")
	}
	if tt.HasText("RTH") {
		t.Fatal("the CME's trading hours on a future of China's")
	}
	click(t, tt, "填写快期账号")
	if !a.dialog || settingsPages[a.page].label != "数据源" {
		t.Fatalf("dialog %v on %q", a.dialog, settingsPages[a.page].label)
	}
	a.set.TqUser, a.set.TqPass = "me", "secret"
	click(t, tt, "确认")
	if s := loadSettings(a.file); s.TqUser != "me" || s.TqPass != "secret" {
		t.Fatalf("saved %q %q", s.TqUser, s.TqPass)
	}
	if !a.loading {
		t.Fatal("the chart did not load again")
	}
	openSettings(t, tt, "数据源")
	a.set.TqUser = "other"
	click(t, tt, "取消")
	if a.set.TqUser != "me" {
		t.Fatalf("取消 left %q", a.set.TqUser)
	}
}
