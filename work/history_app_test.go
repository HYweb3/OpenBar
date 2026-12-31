package main

import (
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"candle/market"
)

// Markets kept on disk are found by the search, read past the bars cache and
// replay together as any two markets do, their newest bars forming.
func TestHistoryMarketsReplay(t *testing.T) {
	a, _, _ := syncApp("2h")
	dir := t.TempDir()
	a.file = filepath.Join(dir, "settings.json")
	a.icons.dir = t.TempDir()                               // where the bars cache would be
	start := time.Date(2026, 11, 22, 23, 0, 0, 0, time.UTC) // 18:00 in New York
	for i, code := range []string{"NQ", "YM"} {
		if err := os.MkdirAll(filepath.Join(dir, "history", code), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, "history", code, "2026-11.csv.gz"))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		for m := range 23 * 60 {
			p := 1000*(i+1) + m%200
			fmt.Fprintf(z, "%d,%d,%d,%d,%d,1\n", start.UnixMilli()+int64(m)*60_000, p, p+3, p-2, p+1)
		}
		if z.Close() != nil || f.Close() != nil {
			t.Fatal("not written")
		}
	}
	var found []string
	for _, hit := range a.foundFor("NQ").hits {
		found = append(found, hit.Symbol)
	}
	if !slices.Contains(found, "HIST:NQ") {
		t.Fatalf("the search finds %v", found)
	}
	if _, ok := a.barFeedFor("HIST:NQ", "5m").(market.History); !ok {
		t.Fatalf("read by %T", a.barFeedFor("HIST:NQ", "5m"))
	}
	if v, s := a.venue("HIST:NQ"), sectionOf("HIST:NQ"); v != "本地历史" || s != "futures" {
		t.Fatalf("venue %q, section %q", v, s)
	}

	nq, ym := a.cells[0], a.cells[1]
	for i, c := range []*cell{nq, ym} {
		sym, iv := []string{"HIST:NQ", "HIST:YM"}[i], []string{"5m", "4h"}[i]
		a.on(c, func() { a.open(sym, iv) })
		bars, err := a.history().Klines(t.Context(), sym, iv, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		c.loading, c.atStart, c.stream, c.bars = false, true, live, bars
	}
	var jobs []func()
	a.spawn = func(f func()) { jobs = append(jobs, f) }
	answer := func() {
		for len(jobs) > 0 {
			f := jobs[0]
			jobs = jobs[1:]
			f()
		}
	}
	a.on(nq, func() { a.cutAt(60) }) // 23:00 in New York: an hour into YM's second bar
	answer()
	at := time.UnixMilli(a.replayMoment().at)
	last := ym.bars[len(ym.bars)-1]
	if want := start.Add(4 * time.Hour).UnixMilli(); last.T != want || last.V != float64(at.UnixMilli()-want)/60_000 {
		t.Fatalf("at %v YM's bar is %+v, want one from %d", at.UTC(), last, want)
	}
}

// historyOnce reads the files and ends a chart's stream, as tickFeed does.
type historyOnce struct {
	market.History
	stop func()
}

func (h historyOnce) Stream(context.Context, string, string, func(market.Bar, bool, int64)) error {
	h.stop()
	return nil
}

// historySwitched replays sym's hours up to at and switches the chart to iv,
// its first page read as a chart reads it.
func historySwitched(t *testing.T, a *application, sym, iv string, at time.Time) {
	t.Helper()
	a.open(sym, "1h")
	hours, err := a.history().Klines(t.Context(), sym, "1h", 0, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	a.loading, a.atStart, a.stream, a.bars = false, true, live, hours
	a.cutAt(firstBarAt(hours, at.UnixMilli()) - 1)
	a.open(sym, iv)
	var pages []func()
	a.spawn = func(f func()) { pages = append(pages, f) }
	ctx, cancel := context.WithCancel(t.Context())
	a.feed(ctx, a.share, historyOnce{a.history(), cancel}, sym, iv, false)
	for ; len(pages) > 0; pages = pages[1:] {
		pages[0]()
	}
	clock := time.UnixMilli(a.replayMoment().at)
	if !a.replay.active || a.replay.restoring() || len(a.bars) == 0 || !clock.Equal(at) {
		t.Fatalf("%s in %s: active %v, waiting %v, %d bars, at %v, want %v", sym, iv, a.replay.active, a.replay.restoring(), len(a.bars), clock, at)
	}
	n, _ := market.ParseInterval(iv)
	if last := a.bars[len(a.bars)-1].T; last >= at.UnixMilli() || last < at.UnixMilli()-n.Ms() {
		t.Fatalf("%s in %s: the last bar opens %v, the replay is at %v", sym, iv, time.UnixMilli(last), at)
	}
}

// A replay two years back goes on in half days and days, which the first
// page does not reach back to.
func TestHistoryReplayKeepsInDays(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "history", "NQ"), 0o755); err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 12, 24, 17, 0, 0, 0, newYork)
	for month := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); month.Year() < 2027; month = month.AddDate(0, 1, 0) {
		f, err := os.Create(filepath.Join(dir, "history", "NQ", month.Format("2006-01")+".csv.gz"))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		for m := month; m.Before(month.AddDate(0, 1, 0)) && m.Before(end); m = m.Add(time.Hour) {
			if n := m.In(newYork); n.Hour() == 17 || n.Weekday() == time.Saturday || n.Weekday() == time.Sunday && n.Hour() < 17 || n.Weekday() == time.Friday && n.Hour() > 17 {
				continue
			}
			p := 1000 + m.Hour()
			fmt.Fprintf(z, "%d,%d,%d,%d,%d,1\n", m.UnixMilli(), p, p+3, p-2, p+1)
		}
		if z.Close() != nil || f.Close() != nil {
			t.Fatal("not written")
		}
	}
	for _, iv := range []string{"12h", "1d"} {
		a := testApp()
		a.set.DrawTools = false
		a.file, a.icons.dir = filepath.Join(dir, "settings.json"), t.TempDir()
		historySwitched(t, a, "HIST:NQ", iv, time.Date(2024, 10, 2, 11, 0, 0, 0, newYork))
	}
}
