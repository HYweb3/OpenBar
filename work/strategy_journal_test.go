package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"candle/pine"
	"candle/trading"
)

func TestAutoOrderJournalFailureIsVisible(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(filepath.Join(filepath.Dir(a.file), "trading"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.appendAutoOrder(autoOrderLog{Signal: "entry"})
	if a.autoOrdersErr == "" {
		t.Fatal("journal write failed silently; next automatic entry remains enabled")
	}
	if len(a.autoOrders) != 1 {
		t.Fatal("failed disk write discarded in-memory audit record")
	}
}

func TestAutoOrderJournalFailedReplacementPreservesHistory(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.appendAutoOrder(autoOrderLog{Signal: "first"})
	before, err := os.ReadFile(a.autoOrdersPath())
	if err != nil {
		t.Fatal(err)
	}
	a.appendAutoOrder(autoOrderLog{Signal: "invalid", Price: math.NaN()})
	after, err := os.ReadFile(a.autoOrdersPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || a.autoOrdersErr == "" {
		t.Fatal("failed replacement did not preserve the last durable history with an error")
	}
}

func TestAutoJournalErrorBlocksEntriesButAllowsExit(t *testing.T) {
	a, _, f := liveAuto(t)
	run := a.autoState()
	a.autoOrdersLoaded, a.autoOrdersErr = true, "history unavailable"
	a.autoEntry(run, pine.StrategySignal{Kind: "entry", Side: 1, SL: math.NaN(), TP: math.NaN()})
	if len(f.places) != 0 || run.Error != a.autoOrdersErr {
		t.Fatal("journal error allowed new entry")
	}
	run.Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("history unavailable") {
		t.Fatalf("journal error not shown in manager: %v", tt.Texts())
	}
	st := a.autoAccountStateFor(run.Cfg.Account)
	st.Positions = []trading.Position{{Symbol: a.realTrade.Symbol, Side: "long", Amount: "0.002"}}
	f.positions = st.Positions
	a.autoExit(run, pine.StrategySignal{Kind: "exit", Side: 1})
	if len(f.closes) != 1 {
		t.Fatal("journal error blocked risk-reducing close")
	}
}

func TestAutoOrderJournalCorruptionStopsEntries(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := os.MkdirAll(filepath.Dir(a.autoOrdersPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.autoOrdersPath(), []byte("[{truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.loadAutoOrders()
	if a.autoOrdersErr == "" {
		t.Fatal("corrupt journal was treated as empty successful history")
	}
	before, _ := os.ReadFile(a.autoOrdersPath())
	a.appendAutoOrder(autoOrderLog{Signal: "close"})
	after, _ := os.ReadFile(a.autoOrdersPath())
	if string(before) != string(after) {
		t.Fatal("corrupt journal overwritten without recovery")
	}
}
