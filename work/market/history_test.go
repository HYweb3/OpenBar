package market

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// historyDir writes minutes from from to to, those keep takes, by their
// months, as the downloader does; a minute's price counts the minutes.
func historyDir(t *testing.T, code string, from, to time.Time, keep func(time.Time) bool) (string, []Bar) {
	t.Helper()
	dir := t.TempDir()
	months := map[string][]Bar{}
	var all []Bar
	for m := from; m.Before(to); m = m.Add(time.Minute) {
		if !keep(m) {
			continue
		}
		p := float64(1000 + len(all)%997)
		b := Bar{T: m.UnixMilli(), O: p, H: p + 2, L: p - 3, C: p + 1, V: 1}
		k := m.UTC().Format("2006-01")
		months[k], all = append(months[k], b), append(all, b)
	}
	if err := os.MkdirAll(filepath.Join(dir, code), 0o755); err != nil {
		t.Fatal(err)
	}
	for k, bars := range months {
		f, err := os.Create(filepath.Join(dir, code, k+".csv.gz"))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		for _, b := range bars {
			fmt.Fprintf(z, "%d,%.2f,%.2f,%.2f,%.2f,%.4f\n", b.T, b.O, b.H, b.L, b.C, b.V)
		}
		if z.Close() != nil || f.Close() != nil {
			t.Fatal("not written")
		}
	}
	return dir, all
}

// cmeOpen is whether the CME's futures trade at m: from 18:00 on Sunday to
// 17:00 on Friday in New York, an hour off a day.
func cmeOpen(m time.Time) bool {
	n := m.In(newYork)
	switch n.Weekday() {
	case time.Saturday:
		return false
	case time.Sunday:
		return n.Hour() >= 18
	case time.Friday:
		return n.Hour() < 17
	}
	return n.Hour() != 17
}

// Bars of every size are made of the minutes on file by the CME's day, over
// the edges of months and the night the clocks change, the same whichever
// page they are asked for in.
func TestHistoryBars(t *testing.T) {
	from := time.Date(2026, 9, 27, 18, 0, 0, 0, newYork)
	to := time.Date(2026, 12, 4, 17, 0, 0, 0, newYork)
	dir, minutes := historyDir(t, "NQ", from, to, cmeOpen)
	h, ctx := History{dir}, context.Background()
	for _, iv := range []string{"1m", "3m", "5m", "30m", "1h", "4h", "1d", "1w", "1M"} {
		all, err := h.Klines(ctx, "HIST:NQ", iv, 0, 1_000_000)
		if err != nil {
			t.Fatal(iv, err)
		}
		// Every minute is in the bar it opens in, once.
		var volume float64
		m := 0
		for i, b := range all {
			volume += b.V
			if i > 0 && b.T <= all[i-1].T {
				t.Fatalf("%s: bar %d opens at %d after %d", iv, i, b.T, all[i-1].T)
			}
			first := minutes[m]
			hi, lo, last := first.H, first.L, first
			for ; m < len(minutes) && (i+1 == len(all) || minutes[m].T < all[i+1].T); m++ {
				last = minutes[m]
				hi, lo = max(hi, last.H), min(lo, last.L)
			}
			if first.T < b.T || b.O != first.O || b.C != last.C || b.H != hi || b.L != lo {
				t.Fatalf("%s: bar %+v of minutes from %+v to %+v", iv, b, first, last)
			}
		}
		if volume != float64(len(minutes)) {
			t.Fatalf("%s: %v minutes in the bars, of %d", iv, volume, len(minutes))
		}
		// Page by page, back from the end.
		size := max(len(all)/9, 10)
		var paged []Bar
		for end := int64(0); ; {
			page, err := h.Klines(ctx, "HIST:NQ", iv, end, size)
			if err != nil {
				t.Fatal(iv, err)
			}
			paged = append(append([]Bar{}, page...), paged...)
			if len(page) < size {
				break
			}
			end = page[0].T - 1
		}
		if !slices.Equal(paged, all) {
			t.Fatalf("%s: %d bars page by page, %d at once", iv, len(paged), len(all))
		}
	}
	for iv, want := range map[string]string{
		"4h": "[18:00 22:00 02:00 06:00 10:00 14:00]", // of the Wednesday
		"1d": "[18:00]",
	} {
		end := time.Date(2026, 11, 25, 16, 59, 0, 0, newYork).UnixMilli()
		n := map[string]int{"4h": 6, "1d": 1}[iv]
		got, err := h.Klines(ctx, "HIST:NQ", iv, end, n)
		var at []string
		for _, b := range got {
			at = append(at, time.UnixMilli(b.T).In(newYork).Format("15:04"))
		}
		if err != nil || fmt.Sprint(at) != want {
			t.Fatalf("%s opens at %v, want %s (%v)", iv, at, want, err)
		}
	}
	weeks, _ := h.Klines(ctx, "HIST:NQ", "1w", 0, 3)
	for _, w := range weeks {
		if n := time.UnixMilli(w.T).In(newYork); n.Weekday() != time.Sunday || n.Hour() != 18 {
			t.Fatalf("a week opens at %v", n)
		}
	}
}

// A page has the bars asked for while older ones are on file, whatever its
// size and end: fewer tell a chart that the market starts there. Bars over
// the edge of a month, in the files of both, count once.
func TestHistoryPagesAreFull(t *testing.T) {
	from := time.Date(2024, 12, 29, 18, 0, 0, 0, newYork)
	to := time.Date(2026, 12, 4, 17, 0, 0, 0, newYork)
	dir, _ := historyDir(t, "NQ", from, to, func(m time.Time) bool { return m.Minute() == 0 && cmeOpen(m) })
	h, ctx := History{dir}, context.Background()
	for _, iv := range []string{"4h", "6h", "12h", "1d", "1w", "1M"} {
		all, err := h.Klines(ctx, "HIST:NQ", iv, 0, 1_000_000)
		if err != nil {
			t.Fatal(iv, err)
		}
		for _, limit := range []int{1, 2, 7, 20, 100, 300, 450} {
			for _, upTo := range []int{len(all), len(all) - 1, len(all) * 9 / 10, len(all) * 2 / 3, limit + 1, limit} {
				if upTo < 1 || upTo > len(all) {
					continue
				}
				end := int64(0)
				if upTo < len(all) {
					end = all[upTo].T - 1
				}
				got, err := h.Klines(ctx, "HIST:NQ", iv, end, limit)
				if want := all[max(upTo-limit, 0):upTo]; err != nil || !slices.Equal(got, want) {
					t.Errorf("%s: %d bars of %d before bar %d, want %d (%v)", iv, len(got), limit, upTo, len(want), err)
				}
			}
		}
		for _, size := range []int{20, 300} {
			var paged []Bar
			for end := int64(0); ; {
				page, err := h.Klines(ctx, "HIST:NQ", iv, end, size)
				if err != nil {
					t.Fatal(iv, err)
				}
				paged = slices.Concat(page, paged)
				if len(page) < size {
					break
				}
				end = page[0].T - 1
			}
			if !slices.Equal(paged, all) {
				t.Errorf("%s: %d bars in pages of %d, %d at once", iv, len(paged), size, len(all))
			}
		}
	}
}

// What is wrong with a file or a name is said; a month still running stands
// in until the whole one is there.
func TestHistoryFiles(t *testing.T) {
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	dir, _ := historyDir(t, "YM", from, from.Add(3*time.Hour), func(time.Time) bool { return true })
	h, ctx := History{dir}, context.Background()
	whole := filepath.Join(dir, "YM", "2026-11.csv.gz")
	part := filepath.Join(dir, "YM", "2026-11.part.csv.gz")
	data, err := os.ReadFile(whole)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Klines(ctx, "HIST:YM", "1h", 0, 10); err != nil || len(got) != 3 || got[0].V != 60 {
		t.Fatalf("beside its part: %v %v", got, err)
	}
	if err := os.Remove(whole); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Klines(ctx, "HIST:YM", "1h", 0, 10); err != nil || len(got) != 3 {
		t.Fatalf("a month still running: %v %v", got, err)
	}
	plain := filepath.Join(dir, "YM", "2026-11.csv")
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := h.Klines(ctx, "HIST:YM", "1h", 0, 10); err != nil || len(got) != 3 || got[0].V != 60 {
		t.Fatalf("not gzipped, beside its part: %v %v", got, err)
	}
	if err := os.Remove(plain); err != nil {
		t.Fatal(err)
	}
	if m := h.Markets(); len(m) != 1 || m[0].ID != "HIST:YM" {
		t.Fatalf("markets %+v", m)
	}
	if s, err := h.Symbols(ctx, "HIST:YM"); err != nil || s[0].Tick != 1 {
		t.Fatalf("whole prices: %+v %v", s, err)
	}
	for _, bad := range []string{"HIST:ES", "HIST:../YM", "HIST:", "CME:YM"} {
		if _, err := h.Klines(ctx, bad, "1h", 0, 10); err == nil {
			t.Fatalf("%s: no error", bad)
		}
	}
	fx := filepath.Join(dir, "EURUSD")
	if err := os.Mkdir(fx, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("%d,1.0851,1.08532,1.08505,1.0852,7\n", from.UnixMilli())
	if err := os.WriteFile(filepath.Join(fx, "2026-11.csv"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := h.Symbols(ctx, "HIST:EURUSD"); err != nil || math.Abs(s[0].Tick-1e-5) > 1e-12 {
		t.Fatalf("five decimals: %+v %v", s, err)
	}
	if err := os.WriteFile(part, []byte("not gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Klines(ctx, "HIST:YM", "1h", 0, 10); err == nil {
		t.Fatal("a broken file reads")
	}
}
