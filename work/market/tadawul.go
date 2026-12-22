package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tadawul reads the Saudi Exchange's shares and its TASI (#172) from the
// chart service of CNBC's site, ts-api.cnbc.com: no key; days, weeks and
// months back to each share's listing (TASI's to 1998), and 1- and 5-minute
// bars back about a hundred days. CNBC stamps each minute 15 minutes after
// it traded, so its bars are moved back 15 minutes, and they are 15 minutes
// late. Its own 10-minute, half-hour and hour bars are not used: they are
// cut by the late stamps, an hour's from 9:45 to 10:45. Its days come a
// session late, so the sessions since its last day are made of 5-minute
// bars, and the last two weeks or months of days; the minutes' volumes are
// lower than the days' (2026-12-20, Aramco: 0.76M shares, 3.95M in its day).
// The service now and then answers 503 after ten seconds, for a while; it is
// asked twice more.
//
// OpenBar names its markets TADAWUL:2222, TADAWUL:TASI, as TradingView does.
// They trade Sunday to Thursday on Riyadh's clock, from 10:00 to 15:00, then
// the closing auction to 15:10 and trade at last, at the closing price, to
// 15:20; the auction's and the last trades are the day's last bars.
// Holidays are not known: on one, the last bars stand.
type Tadawul struct {
	HTTP  *http.Client
	Base  string        // CNBC's chart service, "" for CNBC's; for the tests
	Every time.Duration // how often Stream and Watch ask while Tadawul trades; 0, 30 seconds
}

var _ Feed = Tadawul{}

const tadawulBase = "https://ts-api.cnbc.com/harmony/app/bars"

var riyadh = zone("Asia/Riyadh", 3)

// cnbcLate is how late CNBC stamps a Saudi minute.
const cnbcLate = 15 * time.Minute

func (t Tadawul) base() string { return cmp.Or(t.Base, tadawulBase) }

// tadawulStock is a share, a REIT or a fund on the Main Market or Nomu,
// CNBC's 2222-SA.
func tadawulStock(code string) Instrument {
	return Instrument{ID: "TADAWUL:" + code, Code: code, Ticker: code + "-SA", Tick: 0.01, Loc: riyadh, Opens: hm(10, 0), Closes: hm(15, 20),
		Delay: cnbcLate, Currency: "SAR", Venue: "沙特交易所"}
}

func tadawulIndex(code, ticker, name, alias string) Instrument {
	in := tadawulStock(code)
	in.Ticker, in.Name, in.Alias, in.Pinyin, in.Index = ticker, name, alias, "sha te", true
	return in
}

// tadawulCode is whether code can be a Saudi share's: four digits.
func tadawulCode(code string) bool { return digits(code, 4) }

// IsTadawul is whether OpenBar's name for a market is the Saudi Exchange's.
func IsTadawul(id string) bool { return strings.HasPrefix(id, "TADAWUL:") }

// tadawulTrading is whether Tadawul trades at t, or has within CNBC's delay.
func tadawulTrading(t time.Time) bool {
	n := t.In(riyadh)
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, riyadh))
	return n.Weekday() != time.Friday && n.Weekday() != time.Saturday && tod >= hm(10, 0) && tod < hm(15, 20)+cnbcLate+5*time.Minute
}

func (t Tadawul) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsTadawul(symbol) {
		return Instrument{}, fmt.Errorf("tadawul: no market %q", symbol)
	}
	return in, nil
}

// cnbcStamp is how CNBC's chart service takes a time: New York's, as the
// path's EST5EDT says; an hour off in summer is within the margins asked.
func cnbcStamp(ms int64) string {
	return time.UnixMilli(ms).In(time.FixedZone("EST", -5*3600)).Format("20060102150405")
}

// riyadhMidnight is the midnight in Riyadh before t, after days more days.
func riyadhMidnight(t int64, days int) int64 {
	d := time.UnixMilli(t).In(riyadh)
	return time.Date(d.Year(), d.Month(), d.Day()+days, 0, 0, 0, 0, riyadh).UnixMilli()
}

// bars are in's bars of size, CNBC's "1M" or "5M", or its "1D", "1W" or
// "1MO", from the midnight before from to the one after to, in Riyadh: the
// same address all day, which CNBC's cache keeps (days for two hours). A
// failed address fails again for a while, so another is asked, a second
// later. Oldest first; a minute's opens at the minute it traded, a day's, a
// week's (from Sunday, a holiday too) and a month's at 10:00 on their first
// day.
func (t Tadawul) bars(ctx context.Context, in Instrument, size string, from, to int64) ([]Bar, error) {
	var err error
	var pause pollDelay
	for try := 0; try < 3; try++ {
		if try > 0 {
			if pause.wait(ctx, time.Duration(try)*time.Second) != nil {
				break
			}
		}
		u := fmt.Sprintf("%s/%s/%s/%s/%s/adjusted/EST5EDT.json", t.base(), in.Ticker, size, cnbcStamp(riyadhMidnight(from, 0)), cnbcStamp(riyadhMidnight(to, 1)+int64(try)*1000))
		var body []byte
		if body, err = get(ctx, t.HTTP, u); err == nil {
			var bars []Bar
			if bars, err = in.cnbcBars(body, !strings.HasSuffix(size, "M")); err == nil {
				return bars, nil
			}
		}
		var se *StatusError
		if ctx.Err() != nil || errors.As(err, &se) && se.Code < 500 {
			break
		}
	}
	return nil, fmt.Errorf("tadawul %s: %w", in.Code, err)
}

func (in Instrument) cnbcBars(body []byte, days bool) ([]Bar, error) {
	var r struct {
		BarData *struct {
			PriceBars []struct {
				Open, High, Low, Close string
				Volume                 float64
				TradeTimeinMills       int64
			}
		}
	}
	if err := json.Unmarshal(body, &r); err != nil || r.BarData == nil {
		return nil, fmt.Errorf("no bars: %.200s", body)
	}
	out := make([]Bar, 0, len(r.BarData.PriceBars))
	for _, p := range r.BarData.PriceBars {
		var v [4]float64
		var err error
		for i, s := range []string{p.Open, p.High, p.Low, p.Close} {
			if v[i], err = strconv.ParseFloat(s, 64); err != nil {
				break
			}
		}
		if err != nil || v[3] <= 0 {
			continue
		}
		// A price CNBC does not have is -9999401: a thin share's day of
		// negotiated deals only has its close, and its week and month no low.
		if v[0] <= 0 {
			v[0] = v[3]
		}
		v[1] = max(v[1], v[0], v[3])
		if v[2] <= 0 {
			v[2] = v[3]
		}
		v[2] = min(v[2], v[0], v[3])
		at := time.UnixMilli(p.TradeTimeinMills).Add(-cnbcLate)
		if days {
			d := time.UnixMilli(p.TradeTimeinMills).In(riyadh)
			at = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, riyadh).Add(in.Opens)
		}
		out = append(out, Bar{T: at.UnixMilli(), O: v[0], H: v[1], L: v[2], C: v[3], V: p.Volume})
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return slices.CompactFunc(out, func(a, b Bar) bool { return a.T == b.T }), nil
}

// tadawulBucket is when the bar of iv holding t opens: minutes and hours
// from 10:00, a bar after the trade at last (an index's settling prints) in
// the day's last; a day's at 10:00, a week's at 10:00 on its Sunday, a
// month's on its first, as CNBC's own.
func tadawulBucket(t int64, iv Interval) int64 {
	d := time.UnixMilli(t).In(riyadh)
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, riyadh)
	open, close := hm(10, 0), hm(15, 20)
	switch iv.Unit {
	case 'd':
		return day.Add(open).UnixMilli()
	case 'w':
		return day.AddDate(0, 0, -int(d.Weekday())).Add(open).UnixMilli()
	case 'M':
		return day.AddDate(0, 0, 1-d.Day()).Add(open).UnixMilli()
	}
	step := time.Duration(iv.Ms()) * time.Millisecond
	tod := min(max(d.Sub(day), open), close-time.Minute)
	return day.Add(open + (tod-open)/step*step).UnixMilli()
}

// tadawulGroup merges bars into iv's buckets on Tadawul's day.
func tadawulGroup(bars []Bar, iv Interval) []Bar {
	var out []Bar
	var key int64
	for _, b := range bars {
		k := tadawulBucket(b.T, iv)
		if len(out) > 0 && k == key {
			out[len(out)-1] = joinBar(out[len(out)-1], b)
			continue
		}
		key, b.T = k, k
		out = append(out, b)
	}
	return out
}

// tadawulGrouping is how days, weeks and months more than one are made of
// single ones: days counted on trading days, weeks from Sunday.
func tadawulGrouping(iv Interval) (grouping, bool) {
	if iv.Intraday() || iv.N == 1 {
		return grouping{}, false
	}
	g := grouping{iv: iv, base: "1" + string(iv.Unit), n: iv.N, loc: riyadh, shift: 12 * 3_600_000, weekdays: true}
	if iv.Unit == 'w' { // Sunday to Thursday, moved on to Monday to Friday, are one of the Monday weeks
		g.shift = 36 * 3_600_000
	}
	return g, true
}

// cnbcRecent is whether to is within the week before now, when CNBC's days
// may not have its last session yet.
func cnbcRecent(to int64) bool { return time.Since(time.UnixMilli(to)) < 7*day }

// days are in's days opening from from to to, CNBC's, and when to is
// recent, the sessions since its last day made of 5-minute bars.
func (t Tadawul) days(ctx context.Context, in Instrument, from, to int64) ([]Bar, error) {
	days, err := t.bars(ctx, in, "1D", from, to)
	if err != nil || !cnbcRecent(to) {
		return days, err
	}
	since := max(from, time.Now().Add(-7*day).UnixMilli())
	if n := len(days); n > 0 {
		since = max(since, riyadhMidnight(days[n-1].T, 1))
	}
	mins, err := t.bars(ctx, in, "5M", since, to)
	if err != nil {
		return nil, err
	}
	return append(days, tadawulGroup(mins, Interval{1, 'd'})...), nil
}

// intraday are in's bars of iv opening from from to to, of CNBC's 5-minute
// bars where they divide iv, of its minutes where not.
func (t Tadawul) intraday(ctx context.Context, in Instrument, iv Interval, from, to int64) ([]Bar, error) {
	size := "5M"
	if iv.Ms()%300_000 != 0 {
		size = "1M"
	}
	got, err := t.bars(ctx, in, size, from, to)
	if err != nil {
		return nil, err
	}
	return tadawulGroup(got, iv), nil
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first, in one window long enough for them: minutes and hours
// back 120 days at most, as far as CNBC keeps them.
func (t Tadawul) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := t.market(symbol)
	if err != nil {
		return nil, err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return nil, fmt.Errorf("tadawul: no bars of %q", interval)
	}
	to := end
	if to <= 0 {
		to = time.Now().UnixMilli()
	}
	var bars []Bar
	if iv.Intraday() {
		perDay := max(int(320*time.Minute/(time.Duration(iv.Ms())*time.Millisecond)), 1)
		sessions := (limit+perDay-1)/perDay + 1
		span := min(time.Duration(sessions*7/5+5)*day, 120*day)
		bars, err = t.intraday(ctx, in, iv, to-span.Milliseconds(), to)
	} else {
		bars, err = t.calendar(ctx, in, iv, to, limit)
	}
	if err != nil {
		return nil, err
	}
	bars = bars[:upTo(bars, to)]
	return bars[max(len(bars)-limit, 0):], nil
}

// calendar are up to limit and more of in's days, weeks or months of iv
// opening at or before to: CNBC's, its last week or month and the one
// before made again of days where to is recent.
func (t Tadawul) calendar(ctx context.Context, in Instrument, iv Interval, to int64, limit int) ([]Bar, error) {
	one := Interval{1, iv.Unit}
	periods := (limit + 1) * iv.N
	var bars []Bar
	var err error
	switch iv.Unit {
	case 'd':
		bars, err = t.days(ctx, in, to-(time.Duration(periods*8/5+20)*day).Milliseconds(), to)
	case 'w', 'M':
		size, long := "1W", 7*day
		if iv.Unit == 'M' {
			size, long = "1MO", 31*day
		}
		if bars, err = t.bars(ctx, in, size, to-(time.Duration(periods)*long).Milliseconds(), to); err != nil || !cnbcRecent(to) {
			break
		}
		last := riyadhMidnight(tadawulBucket(to, one), 0)
		days, err := t.days(ctx, in, riyadhMidnight(tadawulBucket(last-1, one), 0), to)
		if err != nil {
			return nil, err
		}
		if made := tadawulGroup(days, one); len(made) > 0 {
			bars = append(bars[:upTo(bars, made[0].T-1)], made...)
		}
	}
	if g, ok := tadawulGrouping(iv); ok && err == nil {
		bars = g.group(bars)
	}
	return bars, err
}

func (t Tadawul) pace(now time.Time) time.Duration {
	every := cmp.Or(t.Every, 30*time.Second)
	if tadawulTrading(now) {
		return every
	}
	return 4 * every
}

// Stream asks for the bars of today, this week or this month every Every
// while Tadawul trades, every two minutes otherwise, and passes on the two
// newest: today's day made of 5-minute bars, a week or a month of days.
// Days, weeks and months more than one are single ones grouped.
func (t Tadawul) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := t.market(symbol)
	if err != nil {
		return err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("tadawul: no bars of %q", interval)
	}
	if g, ok := tadawulGrouping(iv); ok {
		return g.stream(ctx, t, symbol, fn)
	}
	var delay pollDelay
	for {
		now := time.Now()
		from := riyadhMidnight(tadawulBucket(now.UnixMilli(), Interval{1, iv.Unit}), 0)
		var bars []Bar
		if iv.Unit == 'w' || iv.Unit == 'M' {
			bars, err = t.days(ctx, in, from, now.UnixMilli())
			bars = tadawulGroup(bars, iv)
		} else {
			bars, err = t.intraday(ctx, in, iv, from, now.UnixMilli())
		}
		if err != nil {
			return err
		}
		for _, b := range bars[max(len(bars)-2, 0):] {
			fn(b, false, now.UnixMilli())
		}
		if err := delay.wait(ctx, t.pace(now)); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names as OpenBar lists them, asking nothing;
// a share's name comes from the list of shares (TadawulList).
func (t Tadawul) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, err := t.market(n)
		if err != nil {
			return nil, err
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Quotes are the last prices of ids, each moving from the close of the day
// before, from their last two days: two requests each.
func (t Tadawul) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var out []Ticker
	var failed error
	for _, id := range ids {
		days, err := t.Klines(ctx, id, "1d", 0, 2)
		if err != nil {
			failed = err
			continue
		}
		if n := len(days); n > 0 {
			last := days[n-1]
			out = append(out, Ticker{Symbol: id, Open: days[max(n-2, 0)].C, Last: last.C, QuoteVolume: last.C * last.V})
		}
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
}

// Watch passes on the prices of symbols as often as Stream asks, until ctx
// ends or no price comes.
func (t Tadawul) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := t.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, tk := range got {
			fn(tk)
		}
		if err := delay.wait(ctx, t.pace(time.Now())); err != nil {
			return err
		}
	}
}

// tadawulListURL is stockanalysis.com's list of the Saudi Exchange's
// stocks, as its page's own data: the Main Market's and Nomu's shares,
// REITs and funds, about 380.
const tadawulListURL = "https://stockanalysis.com/list/saudi-stock-exchange/__data.json"

// TadawulList downloads the list of the Saudi Exchange's stocks, for
// ParseTadawulList. It is asked as OpenBar: Cloudflare, in front of it,
// challenges a bare "Mozilla/5.0" (403, "Just a moment...").
func TadawulList(ctx context.Context, c *http.Client) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tadawulListURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "OpenBar")
	body, err := send(c, req)
	if err != nil {
		return nil, fmt.Errorf("tadawul list: %w", err)
	}
	if _, err := ParseTadawulList(body); err != nil {
		return nil, fmt.Errorf("tadawul list: %w", err)
	}
	return body, nil
}

// ParseTadawulList reads the list as OpenBar names its stocks
// (TADAWUL:2222), with their English names. The page's data is SvelteKit's
// flattened JSON: one array of values, each object's and array's members the
// indices of theirs; the node holding stockData has the rows of symbol
// ("tadawul/2222") and name.
func ParseTadawulList(data []byte) ([]Instrument, error) {
	var page struct {
		Nodes []struct {
			Data []json.RawMessage `json:"data"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("not the list of Saudi stocks: %w", err)
	}
	for _, n := range page.Nodes {
		vals := n.Data
		at := func(i int, v any) bool { return i >= 0 && i < len(vals) && json.Unmarshal(vals[i], v) == nil }
		var root map[string]int
		var stocks struct{ Columns, Rows int }
		var cols, rows []int
		if len(vals) == 0 || !at(0, &root) || !at(root["stockData"], &stocks) || !at(stocks.Columns, &cols) || !at(stocks.Rows, &rows) {
			continue
		}
		col := map[string]int{}
		for i, c := range cols {
			var name string
			at(c, &name)
			col[name] = i
		}
		sym, okS := col["s"]
		name, okN := col["n"]
		if !okS || !okN {
			continue
		}
		var out []Instrument
		for _, r := range rows {
			var row []int
			var s, nm string
			if !at(r, &row) || len(row) <= max(sym, name) || !at(row[sym], &s) {
				continue
			}
			at(row[name], &nm)
			code, ok := strings.CutPrefix(s, "tadawul/")
			if !ok || !tadawulCode(code) {
				continue
			}
			in := tadawulStock(code)
			in.Name = strings.TrimSpace(nm)
			out = append(out, in)
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, errors.New("no stocks in the list of Saudi stocks")
}
