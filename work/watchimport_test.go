package main

import (
	"slices"
	"strings"
	"testing"
)

// A file of codes, as TradingView exports a watchlist or as typed, adds
// its markets to the list shown from the list's menu, each once, in its
// sections on a list of the user's own, and says what it could not read.
func TestImportWatchFile(t *testing.T) {
	const file = "\ufeff###Crypto,BINANCE:BTCUSDT,BINANCE:PEPEUSDT,BTC\n" +
		"###Stocks\r\nNASDAQ:TSLA, AAPL ; NYSE:AAPL\tzzzz\n" +
		"600519 SZSE:000001 HKEX:700\n"
	pick := func(t *testing.T, a *application) string {
		t.Helper()
		a.openTickers = func() ([]byte, error) { return []byte(file), nil }
		tt := newTester(a, false)
		click(t, tt, "切换自选列表")
		click(t, tt, "从文件导入品种…")
		return a.notices[len(a.notices)-1].text
	}
	want := []string{"PEPEUSDT", "US:TSLA", "SSE:600519", "SZSE:000001", "HKEX:00700"}

	a := mixedApp()
	before := slices.Clone(a.set.Watch)
	said := pick(t, a)
	if got := a.set.Watch; !slices.Equal(got, append(before, want...)) {
		t.Fatalf("the list by market holds %v, want %v then %v", got, before, want)
	}
	if !strings.Contains(said, "已导入 5 个品种") || !strings.Contains(said, "3 个已在列表里") || !strings.Contains(said, "2 个没认出：BTC ZZZZ") {
		t.Fatalf("said %q", said)
	}

	a = mixedApp()
	a.addDeck("Mine", []watchGroup{{Name: "Crypto", Symbols: []string{"BTCUSDT"}}}, nil)
	pick(t, a)
	d := a.deck()
	if len(d.Groups) != 2 || d.Groups[1].Name != "Stocks" ||
		!slices.Equal(d.Groups[0].Symbols, []string{"BTCUSDT", "PEPEUSDT"}) ||
		!slices.Equal(d.Groups[1].Symbols, []string{"US:TSLA", "US:AAPL", "SSE:600519", "SZSE:000001", "HKEX:00700"}) {
		t.Fatalf("the list Mine holds %+v", d.Groups)
	}
}

// A code under an exchange's prefix names a share of that exchange only:
// one of the same code elsewhere is another company (#242). What trades
// alike everywhere is still found by its code.
func TestImportKeepsToTheExchange(t *testing.T) {
	a := mixedApp()
	a.importWatch("GPW:CIG,GPW:WIG20,OSL:EQNR,NEWCONNECT:TSLA,TWSE:ABC,CAPITALCOM:EURUSD")
	if got, want := a.set.Watch[7:], []string{"GPW:CIG", "GPW:WIG20", "XOSL:EQNR", "FX:EURUSD"}; !slices.Equal(got, want) {
		t.Fatalf("imported %v, want %v", got, want)
	}
	if said := a.notices[len(a.notices)-1].text; !strings.Contains(said, "2 个没认出：NEWCONNECT:TSLA TWSE:ABC") {
		t.Fatalf("said %q", said)
	}
}
