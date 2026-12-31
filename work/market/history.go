package market

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// History reads minutes the user keeps on this computer, for replays further
// back than the free sources go: Dir/NQ/2026-11.csv holds a month (UTC) of the
// market "HIST:NQ", a minute a line: when it opened (Unix ms), open, high,
// low, close, volume, with no header. A minute nothing traded in may be left
// out. The file may be gzipped, 2026-11.csv.gz, and that of a month still
// running be named 2026-12.part.csv. Every other bar is made of the minutes,
// by the CME's day from 18:00 in New York. Nothing of it is live.
type History struct{ Dir string }

const historyPrefix = "HIST:"

// IsHistory is whether OpenBar's name for a market is one kept on disk.
func IsHistory(id string) bool { return strings.HasPrefix(id, historyPrefix) }

func historyOf(id string) (Instrument, bool) {
	code, ok := strings.CutPrefix(id, historyPrefix)
	if !ok || code == "" || code != filepath.Base(code) || strings.HasPrefix(code, ".") {
		return Instrument{}, false
	}
	return Instrument{ID: id, Code: code, Name: code, Alias: "HIST", Venue: "本地历史", Tick: 0.01, Future: true}, true
}

// Markets are the markets Dir has, for the search.
func (h History) Markets() []Instrument {
	dirs, _ := os.ReadDir(h.Dir)
	var out []Instrument
	for _, d := range dirs {
		if in, ok := historyOf(historyPrefix + d.Name()); ok && d.IsDir() && len(h.months(in.Code)) > 0 {
			out = append(out, in)
		}
	}
	return out
}

// A historyMonth is a file of minutes: those opening in [from, to).
type historyMonth struct {
	path     string
	from, to int64
	changed  int64
}

// months are the files of code, oldest first, a whole month's before one
// still running.
func (h History) months(code string) []historyMonth {
	files, _ := os.ReadDir(filepath.Join(h.Dir, code))
	var out []historyMonth
	for _, f := range files {
		name, ok := strings.CutSuffix(strings.TrimSuffix(f.Name(), ".gz"), ".csv")
		if !ok {
			continue
		}
		t, err := time.Parse("2006-01", strings.TrimSuffix(name, ".part"))
		if err != nil {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		m := historyMonth{filepath.Join(h.Dir, code, f.Name()), t.UnixMilli(), t.AddDate(0, 1, 0).UnixMilli(), info.ModTime().UnixNano()}
		if n := len(out); n > 0 && out[n-1].from == m.from { // 2026-12.csv sorts before 2026-12.part.csv
			continue
		}
		out = append(out, m)
	}
	return out
}

// historyBuckets tells when the bar of iv holding a minute opens, false for
// bars that days are grouped into (calendarGrouping).
func historyBuckets(iv Interval) (func(t int64) int64, bool) {
	start := Instrument{Future: true}.SessionStart
	// opens is 18:00 the evening before the day y-m-d.
	opens := func(y int, m time.Month, d int) int64 {
		return time.Date(y, m, d-1, 18, 0, 0, 0, newYork).UnixMilli()
	}
	switch {
	case iv.Unit == 's':
		return nil, false
	case iv.Intraday():
		// The session's start is looked up once a session: there are a
		// thousand minutes to it.
		var s, next int64
		return func(t int64) int64 {
			if t < s || t >= next {
				s = start(t)
				next = s + 86_400_000
				if e := start(next + 7_200_000); e > s { // 23 or 25 hours on the days the clocks change
					next = e
				}
			}
			return s + (t-s)/iv.Ms()*iv.Ms()
		}, true
	case iv.N != 1:
		return nil, false
	}
	day := func(t int64) time.Time { return time.UnixMilli(start(t)).In(newYork).Add(12 * time.Hour) }
	switch iv.Unit {
	case 'd':
		return start, true
	case 'w':
		return func(t int64) int64 {
			d := day(t)
			return opens(d.Year(), d.Month(), d.Day()-(int(d.Weekday())+6)%7)
		}, true
	case 'M':
		return func(t int64) int64 { d := day(t); return opens(d.Year(), d.Month(), 1) }, true
	}
	return nil, false
}

// historyKept are months read, as bars of the sizes asked for: a chart asks
// for page after page of the same.
var historyKept = struct {
	sync.Mutex
	bars map[string][]Bar
	n    int
}{bars: map[string][]Bar{}}

const historyKeep = 1_000_000 // bars, some 60 MB

// bars is the month's bars of iv, those at its ends as far as its minutes
// make them.
func (m historyMonth) bars(iv Interval, open func(int64) int64) ([]Bar, error) {
	key := fmt.Sprint(m.path, m.changed, iv.Key())
	k := &historyKept
	k.Lock()
	defer k.Unlock()
	if got, ok := k.bars[key]; ok {
		return got, nil
	}
	f, err := os.Open(m.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var text io.Reader = f
	if strings.HasSuffix(m.path, ".gz") {
		if text, err = gzip.NewReader(f); err != nil {
			return nil, fmt.Errorf("%s: %w", m.path, err)
		}
	}
	var out []Bar
	var last int64
	lines := bufio.NewScanner(text)
	for lines.Scan() {
		b, ok := historyLine(lines.Text())
		if !ok || b.T <= last {
			return nil, fmt.Errorf("%s: bad line %q", m.path, lines.Text())
		}
		last = b.T
		b.T = open(b.T)
		out = addMinutes(out, b)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", m.path, err)
	}
	if k.n += len(out); k.n > historyKeep {
		clear(k.bars)
		k.n = len(out)
	}
	k.bars[key] = out
	return out, nil
}

func historyLine(s string) (Bar, bool) {
	var v [6]float64
	for i := range v {
		field, rest, more := strings.Cut(s, ",")
		x, err := strconv.ParseFloat(field, 64)
		if err != nil || more != (i < 5) {
			return Bar{}, false
		}
		v[i], s = x, rest
	}
	return Bar{T: int64(v[0]), O: v[1], H: v[2], L: v[3], C: v[4], V: v[5]}, true
}

// addMinutes adds b to bars, to the last if it is of the same.
func addMinutes(bars []Bar, b Bar) []Bar {
	if n := len(bars); n > 0 && bars[n-1].T == b.T {
		p := &bars[n-1]
		p.H, p.L, p.C, p.V = max(p.H, b.H), min(p.L, b.L), b.C, p.V+b.V
		return bars
	}
	return append(bars, b)
}

// Klines returns up to limit bars opening at or before end (the newest when
// end is 0), oldest first.
func (h History) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, ok := historyOf(symbol)
	if !ok {
		return nil, fmt.Errorf("history: %q is not a market", symbol)
	}
	iv, ok := ParseInterval(interval)
	if !ok || iv.Unit == 's' {
		return nil, fmt.Errorf("history: no bars of %q", interval)
	}
	if g, ok := calendarGrouping(interval, newYork); ok {
		return g.klines(ctx, h, symbol, end, limit, 1000)
	}
	open, _ := historyBuckets(iv)
	months := h.months(in.Code)
	if len(months) == 0 {
		return nil, fmt.Errorf("history: no files of %s in %s: %w", in.Code, h.Dir, fs.ErrNotExist)
	}
	var parts [][]Bar // newest first
	n := 0
	for _, m := range slices.Backward(months) {
		// A bar opening by end may go on into the next month.
		if end > 0 && m.from > end+iv.Ms()+2*86_400_000 {
			continue
		}
		// One more than asked, as the oldest may lack its first minutes, and
		// one for each month, whose last bar may be the next one's first.
		if n-len(parts) >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		got, err := m.bars(iv, open)
		if err != nil {
			return nil, err
		}
		if end > 0 {
			after, _ := slices.BinarySearchFunc(got, end, func(b Bar, t int64) int {
				if b.T <= t {
					return -1
				}
				return 1
			})
			got = got[:after]
		}
		parts = append(parts, got)
		n += len(got)
	}
	out := make([]Bar, 0, n)
	for _, part := range slices.Backward(parts) {
		for i, b := range part {
			if i > 0 {
				out = append(out, part[i:]...)
				break
			}
			out = addMinutes(out, b)
		}
	}
	return out[max(len(out)-limit, 0):], nil
}

// Stream tells the newest bar, and nothing more: the files have no live one.
func (h History) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	got, err := h.Klines(ctx, symbol, interval, 0, 1)
	if err != nil {
		return err
	}
	if len(got) > 0 {
		fn(got[0], true, time.Now().UnixMilli())
	}
	<-ctx.Done()
	return ctx.Err()
}

// Symbols tells each market's step by the decimals its newest days have.
func (h History) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, ok := historyOf(n)
		if !ok {
			return nil, fmt.Errorf("history: %q is not a market", n)
		}
		days, err := h.Klines(ctx, n, "1d", 0, 20)
		if err != nil {
			return nil, err
		}
		decimals := 0
		for _, b := range days {
			for _, p := range []float64{b.O, b.H, b.L, b.C} {
				_, after, _ := strings.Cut(strconv.FormatFloat(p, 'f', -1, 64), ".")
				decimals = max(decimals, len(after))
			}
		}
		out = append(out, Symbol{Name: n, Base: in.Code, Tick: math.Pow10(-decimals), Desc: in.Name})
	}
	return out, nil
}

// Watch tells each market's newest price, once.
func (h History) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var failed error
	for _, s := range symbols {
		got, err := h.Klines(ctx, s, "1d", 0, 1)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		if len(got) > 0 {
			fn(Ticker{Symbol: s, Open: got[0].O, Last: got[0].C})
		}
	}
	if failed != nil {
		return failed
	}
	<-ctx.Done()
	return ctx.Err()
}
