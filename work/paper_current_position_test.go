package main

import (
	"testing"

	"candle/lang"
)

func TestPaperReportShowsCurrentPositionAndOwnMarketPnL(t *testing.T) {
	a := testApp()
	acct := newPaperAccount(10000, 1)
	acct.Pos = paperPosition{Side: 1, Qty: 25, Entry: 100, Time: 123}
	acct.Symbol, acct.Last, acct.ReportOpen = "ETHUSDT", 110, true
	acct.Pos.SL, acct.Pos.TP = 90, 120
	a.set.Paper.Acct = acct
	tt := newTester(a, true)
	if !tt.HasText("当前持仓") {
		t.Fatal("current position missing from paper report")
	}
	if !tt.HasText(lang.F("%s · %s · 持仓数量 %s", "ETHUSDT", lang.T("多"), "25")) {
		t.Fatal("current position market or size missing", tt.Texts())
	}
	want := lang.F("持仓未实现盈亏 %s", formatSignedUSD(acct.unrealized(110)))
	if !tt.HasText(want) {
		t.Fatalf("report valued ETH position using another chart: want %q", want)
	}
	shot(t, tt, "paper-report-current-position")
}

func TestPaperReplayReportShowsCurrentPositionInEnglish(t *testing.T) {
	defer lang.Set("")
	lang.Set("en")
	a := testApp()
	a.replay.active = true
	a.replay.sim = newPaperAccount(10000, 1)
	if !a.replay.sim.market(-1, 0.25, 100, 123) {
		t.Fatal("cannot create position")
	}
	a.replay.sim.ReportOpen = true
	tt := newTester(a, true)
	if !tt.HasText("Current position") {
		t.Fatal("replay report current position missing")
	}
	for _, s := range tt.Texts() {
		if han(s) {
			t.Fatalf("Chinese text in English paper report: %q", s)
		}
	}
}
