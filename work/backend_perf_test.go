package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"candle/market"
)

func TestSettingsWriteKeepsIndentedFormat(t *testing.T) {
	s := defaultSettings()
	s.Watch = []string{"US:BRK-B", "FOO<>&"}
	cs := s.Charts[s.Active]
	want, err := json.MarshalIndent(savedSettings{settings: s, Symbol: cs.Symbol, Interval: cs.Interval, Indicators: cs.Indicators}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettings(file, s); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("saved settings differ from MarshalIndent, err %v", err)
	}
}

func BenchmarkSettingsWrite(b *testing.B) {
	s := defaultSettings()
	for i := range 256 {
		s.Watch = append(s.Watch, fmt.Sprintf("COIN%dUSDT", i))
	}
	file := filepath.Join(b.TempDir(), "settings.json")
	for b.Loop() {
		if err := saveSettings(file, s); err != nil {
			b.Fatal(err)
		}
	}
	if got := loadSettings(file); len(got.Watch) != len(s.Watch) {
		b.Fatalf("saved %d watchlist entries, want %d", len(got.Watch), len(s.Watch))
	}
}

func BenchmarkChartFrameMath(b *testing.B) {
	bars := make([]market.Bar, 1000)
	for i := range bars {
		bars[i] = market.Bar{T: 1700000000000 + int64(i)*60000, H: 101 + float64(i%13), L: 98 + float64(i%7)}
	}
	v := defaultView()
	from, to := v.span(1200, len(bars))
	for b.Loop() {
		lo, hi := priceRange(bars[from : to+1])
		prices := priceTicks(lo, hi, 12, false)
		times := timeTicks(bars, from, to, 60000, v.spacing, time.UTC, false)
		if len(prices) < 2 || len(times) < 2 || v.x(to, 1200, len(bars)) <= 0 {
			b.Fatal("empty frame")
		}
	}
}

func BenchmarkSymbolTables(b *testing.B) {
	var rows strings.Builder
	rows.WriteString("Nasdaq Traded|Symbol|Security Name|a|b|c|d|Test Issue\n")
	for i := range 11000 {
		fmt.Fprintf(&rows, "Y|A%c%c%c|Company %d - Common Stock|Q|X|N|100|N\n", 'A'+i/676, 'A'+i/26%26, 'A'+i%26, i)
	}
	data := []byte(rows.String())
	path := filepath.Join(b.TempDir(), "symbols.json")
	a := new(application)
	makeCache := func() {
		list := make(map[string]market.Symbol, 12000)
		for i := range 12000 {
			base := fmt.Sprintf("COIN%d", i)
			name := base + "USDT"
			list[name] = market.Symbol{Name: name, Base: base, Quote: "USDT", Tick: 0.001}
		}
		a.writeSymbolCache(path, list)
	}
	makeCache()
	if _, err := os.Stat(path); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var totalBytes, totalObjects int64
	for range b.N {
		b.StopTimer()
		runtime.GC()
		runtime.GC() // release sync.Pool victims from fixture setup and decoding
		var m, n runtime.MemStats
		runtime.ReadMemStats(&m)
		b.StartTimer()
		us, err := market.ParseUSList(data)
		crypto, ok, _ := a.readSymbolCache(path)
		if err != nil || len(us) < 11000 || !ok || len(crypto) != 12000 {
			b.Fatalf("tables %d %d %v", len(us), len(crypto), err)
		}
		b.StopTimer()
		runtime.GC()
		runtime.GC() // release sync.Pool victims from fixture setup and decoding
		runtime.ReadMemStats(&n)
		totalBytes += int64(n.HeapAlloc) - int64(m.HeapAlloc)
		totalObjects += int64(n.HeapObjects) - int64(m.HeapObjects)
		runtime.KeepAlive(us)
		runtime.KeepAlive(crypto)
		runtime.KeepAlive(data)
		b.StartTimer()
	}
	b.ReportMetric(float64(totalBytes)/float64(b.N), "retained-B")
	b.ReportMetric(float64(totalObjects)/float64(b.N), "retained-objects")
}
