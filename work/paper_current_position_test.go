package main

import (
	"strings"
	"testing"

	"candle/lang"
)

func TestPaperReportShowsCurrentPositionAndOwnMarketPnL(t *testing.T) {
	a := testApp()
	acct := newPaperAccount(10000, 1)
	acct.Positions = []paperPosition{{ID: 1, Symbol: "ETHUSDT", Side: 1, Qty: 25, Entry: 100, Time: 123}}
	acct.Marks, acct.ReportOpen = map[string]float64{"ETHUSDT": 110}, true
	acct.Positions[0].SL, acct.Positions[0].TP = 90, 120
	a.set.Paper.Acct = acct
	tt := newTester(a, true)
	if !tt.HasText("当前持仓") {
		t.Fatal("current position missing from paper report")
	}
	if !tt.HasText(lang.F("%s · %s · 持仓数量 %s", "ETH/USDT", lang.T("多"), "25")) {
		t.Fatal("current position market or size missing", tt.Texts())
	}
	want := lang.F("持仓未实现盈亏 %s", formatSignedUSD(acct.unrealized("ETHUSDT", 110)))
	if !tt.HasText(want) {
		t.Fatalf("report valued ETH position using another chart: want %q", want)
	}
	shot(t, tt, "paper-report-current-position")
}

// The live account trades one market after another: each closed trade
// keeps its market, shown in the report, its prices at that market's step.
func TestPaperReportShowsEachTradesMarket(t *testing.T) {
	a := testApp()
	acct := newPaperAccount(10000, 1)
	for _, tr := range []struct {
		sym         string
		entry, exit float64
	}{{"ETHUSDT", 3000.25, 3100.5}, {"DOGEUSDT", 0.12345, 0.13}} {
		if !acct.open(tr.sym, 1, 1, tr.entry, 1) || !acct.closeAll(tr.sym, 0, tr.exit, 2, exitManual) {
			t.Fatalf("no %s trade", tr.sym)
		}
	}
	acct.ReportOpen = true
	a.set.Paper.Acct = acct
	tt := newTester(a, true)
	texts := strings.Join(tt.Texts(), "|")
	for _, want := range []string{
		"#|品种|方向|开仓价",
		"|1|ETH/USDT|多|" + a.commaPrice("ETHUSDT", 3000.25) + "|",
		"|2|DOGE/USDT|多|" + a.commaPrice("DOGEUSDT", 0.12345) + "|",
	} {
		if !strings.Contains(texts, want) {
			t.Errorf("report without %q: %s", want, texts)
		}
	}
	shot(t, tt, "paper-report-markets")
	if got := acct.Trades[0].Symbol; got != "ETHUSDT" {
		t.Errorf("first trade's market %q", got)
	}
}

func TestPaperReplayReportShowsCurrentPositionInEnglish(t *testing.T) {
	defer lang.Set("")
	lang.Set("en")
	a := testApp()
	a.replay.active = true
	a.replay.sim = newPaperAccount(10000, 1)
	if !a.replay.sim.open("", -1, 0.25, 100, 123) {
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
