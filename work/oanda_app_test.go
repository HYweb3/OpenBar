package main

import (
	"context"
	"os"
	"slices"
	"testing"

	"candle/market"
)

// OANDA's markets come from its own feed, in a section of their own, and the
// search finds them by their code.
func TestOandaMarkets(t *testing.T) {
	a := testApp()
	a.oandaList = []market.Instrument{{ID: "Oanda:XAUUSD", Code: "XAUUSD", Name: "Gold/USD", Tick: 0.01}}
	a.oandaByID = map[string]int{"Oanda:XAUUSD": 0}
	a.oandaKinds = map[string]string{"Oanda:XAUUSD": "oanda_commodity"}
	if _, ok := a.feedOf("Oanda:XAUUSD").(market.Oanda); !ok {
		t.Fatal("not OANDA's feed")
	}
	if got := sectionOf("Oanda:XAUUSD"); got != "oanda" {
		t.Errorf("section %q", got)
	}
	if tag := exchangeTag("Oanda:XAUUSD"); tag != "Oanda" {
		t.Errorf("tag %q", tag)
	}
	if got := a.venue("Oanda:XAUUSD"); got != "Oanda" {
		t.Errorf("venue %q", got)
	}
	if got := a.tick("Oanda:XAUUSD"); got != 0.01 {
		t.Errorf("tick %v", got)
	}
	hits := searchAll("xauusd", nil, append(localMarkets, a.oandaList...), nil, nil, 10)
	if len(hits) != 1 || hits[0].Symbol != "Oanda:XAUUSD" {
		t.Fatalf("%+v", hits)
	}
	if groups := groupHits(hits, a.oandaKinds); len(groups) != 1 || groups[0].sec.key != "oanda_commodity" {
		t.Fatalf("%+v", groups)
	}
	// Nothing typed still lists its markets, and OANDA is an exchange of the search.
	if !slices.ContainsFunc(browseHits(nil, nil, a.oandaList), func(t market.Ticker) bool { return t.Symbol == "Oanda:XAUUSD" }) {
		t.Error("gold not among the markets shown with nothing typed")
	}
	if sectionLabel("oanda_forex") != "Oanda 外汇" || sectionLabel("oanda") != "Oanda" {
		t.Error("OANDA's sections are not the search's")
	}
	if got := byFeed([]string{"Oanda:XAUUSD"}); len(got) != 1 || len(got[0]) != 1 || got[0][0] != "Oanda:XAUUSD" {
		t.Fatalf("%v", got)
	}
}

// 确认 keeps the account the OANDA page was filled with, and 取消 puts the
// one before back.
func TestOandaSettings(t *testing.T) {
	a := testApp()
	a.oanda = market.Oanda{Token: "old"}
	a.openSettings()
	a.set.Oanda = oandaSettings{Token: "new", Account: "101-001", Live: true}
	a.applyOanda()
	if a.oanda.Token != "new" || a.oanda.Account != "101-001" || !a.oanda.Live {
		t.Fatalf("%+v", a.oanda)
	}
	a.openSettings()
	a.set.Oanda = oandaSettings{}
	a.closeSettings(false)
	if a.set.Oanda.Token != "new" || a.oanda.Token != "new" {
		t.Fatalf("取消 kept %+v, feed %+v", a.set.Oanda, a.oanda)
	}
}

// Switching accounts throws away a load still in flight: the old account's
// markets must not come back into the search under the new one.
func TestOandaSwitchDropsStaleLoad(t *testing.T) {
	a := testApp()
	a.set.Watch, a.tabs = nil, nil // no quote followers spawned by applyOanda
	var spawned, posted []func()
	a.spawn = func(f func()) { spawned = append(spawned, f) }
	a.post = func(f func()) { posted = append(posted, f) }

	calls := 0
	a.oandaFetch = func(context.Context) ([]byte, error) {
		calls++
		if calls == 1 {
			return []byte(`{"instruments":[{"name":"EUR_USD","type":"CURRENCY","displayName":"Euro / US Dollar","pipLocation":-4}]}`), nil
		}
		return []byte(`{"instruments":[{"name":"USD_JPY","type":"CURRENCY","displayName":"US Dollar / Japanese Yen","pipLocation":-2}]}`), nil
	}

	// The old account's load is out.
	a.oanda = market.Oanda{Token: "old-token", Account: "001-001-1234567-001"}
	a.loadOanda()
	if len(spawned) != 1 || !a.oandaLoading {
		t.Fatalf("old load not started: %d spawned, loading %v", len(spawned), a.oandaLoading)
	}

	// The user switches accounts before it answers.
	a.set.Oanda = oandaSettings{Token: "new-token", Account: "002-002-7654321-002"}
	a.applyOanda()
	if len(spawned) != 2 || !a.oandaLoading {
		t.Fatalf("new load not started: %d spawned, loading %v", len(spawned), a.oandaLoading)
	}

	// The old answer arrives last and must be thrown away.
	spawned[0]()
	for _, f := range posted {
		f()
	}
	posted = nil
	if !a.oandaLoading || a.oandaList != nil {
		t.Fatalf("stale load changed the app: loading %v, list %+v", a.oandaLoading, a.oandaList)
	}

	// The new account's answer lands.
	spawned[1]()
	for _, f := range posted {
		f()
	}
	if _, ok := a.oandaByID["Oanda:USDJPY"]; !ok || a.oandaLoading {
		t.Fatalf("new markets not loaded: loading %v, %+v", a.oandaLoading, a.oandaByID)
	}
	if _, ok := a.oandaByID["Oanda:EURUSD"]; ok {
		t.Fatal("the old account's market came back")
	}
}

// An account number that does not read as OANDA's is taken for none: it names
// the cache file, and a "../" in it would put that file outside the folder.
func TestOandaAccountMustReadAsOne(t *testing.T) {
	for _, good := range []string{"001-001-1234567-001", "101-001-1234567-001"} {
		if !oandaAccountOK(good) {
			t.Fatalf("the account OANDA hands out was refused: %q", good)
		}
	}
	for _, bad := range []string{
		"", "001-001", "001-001-1234567-001 ", "001 001 1234567 001", "001/001/1234567/001",
		"../../oanda", "001-001-1234567-00a", "101-001-1234567-001-0000-0000",
	} {
		if oandaAccountOK(bad) {
			t.Errorf("%q was taken for an account", bad)
		}
	}
	a := testApp()
	a.icons.dir = t.TempDir()
	a.spawn = func(f func()) { f() } // the load would run, and write, were it not refused
	a.oanda = market.Oanda{Token: "token", Account: "../../escape"}
	a.oandaFetch = func(context.Context) ([]byte, error) {
		t.Fatal("asked OANDA with a malformed account")
		return nil, nil
	}
	a.loadOanda()
	if a.oandaLoading {
		t.Fatal("the load ran with a malformed account")
	}
	if files, err := os.ReadDir(a.icons.dir); err != nil || len(files) != 0 {
		t.Fatalf("the cache folder holds %v (%v)", files, err)
	}
}
