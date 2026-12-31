package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Yahoo reads the chart, spark and search endpoints behind Yahoo Finance's
// own pages, for CME futures, US stocks and currency pairs. They need no
// key, are not a published API, and can change or throttle without notice.
// From mainland China they take a proxy (the system's, like binance.com's).
//
// CME futures come 10 minutes late: Yahoo has no licence to show them live,
// and no free source does. The prices are the exchange's own trades, on the
// contract's tick; mainland portals' live futures prices are smoothed
// estimates instead, off by points.
type Yahoo struct {
	HTTP  *http.Client
	Base  string        // the endpoints' host, "" for Yahoo's; for the tests
	Every time.Duration // how often Stream and Watch ask, 0 for 5 and 10 seconds
	// Backup takes over when one of Yahoo's own requests fails. NewYahoo
	// installs Sina/Naver/Cboe; tests of Yahoo itself leave it nil.
	Backup yahooBackup
	// rest is shared by the copies the app hands to its charts: once Yahoo
	// has failed, they all go to the backup for a while rather than retry a
	// throttled endpoint on every frame.
	rest *yahooRest
	// RTH keeps a future's intraday bars to the regular trading hours, 8:30
	// to 15:15 in Chicago (9:30 to 16:15 New York time), as TradingView's
	// RTH does for every CME, CBOT, NYMEX and COMEX contract; without it
	// they cover the whole electronic session (ETH). Days and weeks are the
	// same either way.
	RTH bool
	// ETH adds a US stock's pre-market (4:00 to 9:30 New York time) and
	// after-hours (16:00 to 20:00) to its intraday bars, as TradingView's
	// ETH does. Yahoo has nothing from 20:00 to 4:00, and gives the bars
	// outside the regular hours no volume.
	ETH bool
}

// yahooRest is the shared cool-off after a failed request. Yahoo answers
// 429 for a while once it has throttled an address; asking again at once
// from every chart only keeps it shut.
type yahooRest struct {
	mu    sync.Mutex
	until time.Time
}

func (r *yahooRest) resting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Now().Before(r.until)
}

func (r *yahooRest) fail() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.until = time.Now().Add(15 * time.Minute)
}

func (r *yahooRest) passed() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.until = time.Time{}
}

// NewYahoo is the app's Yahoo with the free backup sources installed. The
// backup only ever runs after one of Yahoo's requests has failed.
func NewYahoo(h *http.Client) Yahoo {
	return Yahoo{HTTP: h, Backup: NewBackup(h), rest: &yahooRest{}}
}

// backup is Backup with y's own hours, so that its bars open when y's do.
func (y Yahoo) backup() yahooBackup {
	if b, ok := y.Backup.(Backup); ok {
		b.RTH, b.ETH = y.RTH, y.ETH
		return b
	}
	return y.Backup
}

func (y Yahoo) onBackup() bool { return y.rest != nil && y.rest.resting() }

// failedOver is whether err is Yahoo failing, so the backup should answer:
// a request the caller gave up on (a chart switched away) is not.
func (y Yahoo) failedOver(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && y.Backup != nil
}

func (y Yahoo) failed() {
	if y.rest != nil {
		y.rest.fail()
	}
}

func (y Yahoo) passed() {
	if y.rest != nil {
		y.rest.passed()
	}
}

const yahooBase = "https://query1.finance.yahoo.com"

func (y Yahoo) base() string {
	if y.Base != "" {
		return y.Base
	}
	return yahooBase
}

// An Instrument is a market Yahoo serves, as OpenBar names it: "CME:NQ" for a
// futures contract (the front month, rolled as Yahoo rolls it), "US:AAPL"
// for a stock or ETF listed in New York, "FX:EURUSD" for a currency pair.
type Instrument struct {
	ID     string // "CME:NQ", "US:AAPL"
	Code   string // what it reads as: "NQ", "AAPL"
	Name   string // "纳指 E-mini", or a company's name
	Ticker string // Yahoo's: "NQ=F", "AAPL"
	Alias  string // other names it is found by: "英伟达"
	Pinyin string // the pinyin of its Chinese names, a syllable a word: "ying wei da"
	Venue  string // where it trades, for the legend: "上交所", "Cboe"; "", the CME's or New York's
	// Loc and Opens are its exchange's clock and when its day opens there,
	// for the day lines and the 4-hour bars; nil, New York's at 9:30.
	Loc   *time.Location
	Opens time.Duration
	// Closes is when its day closes there, for a market trading straight
	// through (Europe's); 0, its sessions told by its clock.
	Closes time.Duration
	// Currency is what its prices are in, where the name does not say:
	// "EUR", "GBX" (London's pence); "", not shown.
	Currency string
	// Night is when a future in China closes at night, from 21:00 the
	// evening before its day, past midnight counted on (25:00 for 1:00); 0,
	// a day session only.
	Night  time.Duration
	Tick   float64       // the smallest price step; 0 unknown
	Delay  time.Duration // how late Yahoo shows it
	Rank   int           // its place among the most looked up (Popular), 1 first, 0 none
	Future bool
	// Spot is a market OANDA or biquote quotes as a CFD or a pair: how long
	// its trading day lasts, from Opens on its clock — 23 hours from 18:00 in
	// New York for the CME's metals, index CFDs and energy, 21 from 01:00 in
	// London for Brent, 18 for the LME's metals; 0, not one.
	Spot  time.Duration
	Index bool // an index (上证指数, VIX), found by its names as a future is
	FX    bool // a currency pair, which Yahoo has with no volume
	// HoursOnly is a market Yahoo has no days, weeks or months of but the
	// newest: they are made of its hours, 730 days back.
	HoursOnly bool
}

// The CME contracts OpenBar offers. Yahoo has the micro contracts' own trades
// too: MNQ is not NQ's prices under another name.
var Futures = []Instrument{
	future("NQ", "纳指 E-mini", "na zhi", 0.25),
	future("MNQ", "微型纳指", "wei xing na zhi", 0.25),
	future("ES", "标普 E-mini", "biao pu", 0.25),
	future("MES", "微型标普", "wei xing biao pu", 0.25),
	future("YM", "道指 E-mini", "dao zhi", 1),
	future("MYM", "微型道指", "wei xing dao zhi", 1),
	future("RTY", "罗素 2000 E-mini", "luo su", 0.1),
	future("M2K", "微型罗素 2000", "wei xing luo su", 0.1),
	future("GC", "黄金", "huang jin", 0.1),
	future("MGC", "微型黄金", "wei xing huang jin", 0.1),
	future("SI", "白银", "bai yin", 0.005),
	future("CL", "原油 WTI", "yuan you", 0.01),
	future("MCL", "微型原油", "wei xing yuan you", 0.01),
}

func future(code, name, pinyin string, tick float64) Instrument {
	return Instrument{ID: "CME:" + code, Code: code, Name: name, Pinyin: pinyin, Ticker: code + "=F", Tick: tick, Future: true, Delay: 10 * time.Minute}
}

// IsYahoo is whether OpenBar's name for a market is one of Yahoo's: a CME
// future, a US stock, a Korean, a Japanese, an Indian or a European one,
// the VIX, the Nikkei 225, a currency pair, or Taiwan's, whose prices are not
// (Taiwan).
func IsYahoo(id string) bool {
	for _, p := range []string{"CME:", "US:", "KRX:", "TSE:", "NSE:", "BSE:", "CBOE:", "TVC:", "FX:", "BMFBOVESPA:", "TWSE:", "TPEX:"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return IsEurope(id)
}

// InstrumentOf is the market OpenBar names id.
func InstrumentOf(id string) (Instrument, bool) {
	if code, ok := strings.CutPrefix(id, "US:"); ok && code != "" {
		// A cent, until Symbols reads the stock's own (a hundredth of one under a dollar).
		return Instrument{ID: id, Code: code, Ticker: code, Tick: 0.01}, true
	}
	if i := slices.IndexFunc(Futures, func(f Instrument) bool { return f.ID == id }); i >= 0 {
		return Futures[i], true
	}
	if in, ok := cnFutureOf(id); ok {
		return in, true
	}
	if in, ok := historyOf(id); ok {
		return in, true
	}
	if i := slices.IndexFunc(Forex, func(f Instrument) bool { return f.ID == id }); i >= 0 {
		return Forex[i], true
	}
	return listedOf(id)
}

// A yahooInterval is a bar size of Yahoo's: its name, how far back it goes
// and how much one request may span.
type yahooInterval struct {
	name string
	ms   int64         // of Yahoo's bars
	back time.Duration // 0: all the history there is
	span time.Duration // 0: no limit
}

const day = 24 * time.Hour

// Yahoo keeps 1-minute bars for 30 days, 7 to a request, 5 to 30 minutes for
// 60 days and hours for 730; the limits are checked against its clock, so a
// day short of them.
var yahooIntervals = map[string]yahooInterval{
	"1m":  {"1m", 60_000, 29 * day, 7 * day},
	"5m":  {"5m", 300_000, 59 * day, 0},
	"15m": {"15m", 900_000, 59 * day, 0},
	"30m": {"30m", 1_800_000, 59 * day, 0},
	"1h":  {"1h", 3_600_000, 729 * day, 0},
	"1d":  {"1d", 86_400_000, 0, 0},
	"1wk": {"1wk", 604_800_000, 0, 0},
	"1mo": {"1mo", 30 * 86_400_000, 0, 0},
}

// A barPlan is how OpenBar's bars of a size are made from Yahoo's: from its
// bars of src, group of them to one (1: as they are) counting from start,
// when the session holding a time began, and of them only those keep
// takes (nil: all).
type barPlan struct {
	src     yahooInterval
	group   int
	start   func(int64) int64
	keep    func(int64) bool
	prepost bool // a US stock's hours before and after the regular ones too
}

// size is the plan's bars' length, in ms.
func (p barPlan) size() int64 { return p.src.ms * int64(p.group) }

// The regular trading hours of CME's contracts, New York time: 9:30 to 16:15.
const (
	rthOpen  = (9*60 + 30) * 60_000
	rthClose = (16*60 + 15) * 60_000
)

// sinceMidnight is the time of day in New York at t, Unix ms, in ms.
func sinceMidnight(t int64) int64 {
	n := time.UnixMilli(t).In(newYork)
	return int64(n.Hour()*3600+n.Minute()*60+n.Second())*1000 + int64(n.Nanosecond()/1e6)
}

// InRTH is whether a bar opening at t (Unix ms) is in a future's regular
// trading hours.
func InRTH(t int64) bool {
	d := sinceMidnight(t)
	return d >= rthOpen && d < rthClose
}

// rthStart is when the regular session holding t began: 9:30 New York time
// that day.
func rthStart(t int64) int64 {
	n := time.UnixMilli(t).In(newYork)
	return time.Date(n.Year(), n.Month(), n.Day(), 9, 30, 0, 0, newYork).UnixMilli()
}

// ethStart is when a US stock's extended session holding t began: its
// pre-market, at 4:00 New York time that day.
func ethStart(t int64) int64 {
	n := time.UnixMilli(t).In(newYork)
	return time.Date(n.Year(), n.Month(), n.Day(), 4, 0, 0, 0, newYork).UnixMilli()
}

// A Session is the part of a US stock's trading day a bar is in.
type Session int8

const (
	SessionRegular Session = iota
	SessionPre             // 4:00 to 9:30 New York time
	SessionPost            // 16:00 to 20:00
)

// USSession is the session of a US stock's bar opening at t, Unix ms, by
// New York's clock.
func USSession(t int64) Session {
	switch d := sinceMidnight(t); {
	case d < rthOpen:
		return SessionPre
	case d >= 16*3_600_000 || d >= 13*3_600_000 && halfDay(time.UnixMilli(t).In(newYork)):
		return SessionPost
	}
	return SessionRegular
}

// halfDay is whether New York's stock exchanges close at 13:00 on n's day:
// the one after Thanksgiving, and the eves of Independence Day and of
// Christmas when the holiday itself falls on a weekday.
func halfDay(n time.Time) bool {
	_, m, d := n.Date()
	wd := n.Weekday()
	switch m {
	case time.July:
		return d == 3 && wd >= time.Monday && wd <= time.Thursday
	case time.November:
		return wd == time.Friday && d >= 23 && d <= 29
	case time.December:
		return d == 24 && wd >= time.Monday && wd <= time.Thursday
	}
	return false
}

// usHoliday is whether New York's stock exchanges are closed all of n's day
// for a holiday. One on a Sunday is kept on Monday, one on a Saturday on
// Friday, but for New Year's Day, whose Friday trades.
func usHoliday(n time.Time) bool {
	y, m, d := n.Date()
	wd := n.Weekday()
	on := func(month time.Month, day int) bool {
		return m == month && (d == day || d == day+1 && wd == time.Monday || d == day-1 && wd == time.Friday)
	}
	// Good Friday is two days before Easter (the anonymous Gregorian computus).
	a, b, c := y%19, y/100, y%100
	h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
	l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
	e := h + l - 7*((a+11*h+22*l)/451) + 114
	if m == time.April || m == time.March {
		friday := time.Date(y, time.Month(e/31), e%31-1, 0, 0, 0, 0, time.UTC)
		return m == friday.Month() && d == friday.Day()
	}
	switch wd {
	case time.Monday:
		if m == time.January && d >= 15 && d <= 21 || m == time.February && d >= 15 && d <= 21 || m == time.May && d >= 25 || m == time.September && d <= 7 {
			return true // Martin Luther King's, Washington's, Memorial and Labor Day
		}
	case time.Thursday:
		if m == time.November && d >= 22 && d <= 28 {
			return true // Thanksgiving
		}
	}
	return on(time.January, 1) || on(time.June, 19) || on(time.July, 4) || on(time.December, 25)
}

// USOpen is whether New York's stock exchanges are in their regular session
// at now.
func USOpen(now time.Time) bool {
	n := now.In(newYork)
	return n.Weekday() != time.Saturday && n.Weekday() != time.Sunday && !usHoliday(n) && USSession(now.UnixMilli()) == SessionRegular
}

// IsUSStock is whether id is a stock or an ETF listed in New York.
func IsUSStock(id string) bool { return strings.HasPrefix(id, "US:") }

// grouping is how in's bars of interval are made of its days, weeks or
// months, false for those Yahoo has or plan makes. Europe's weeks and months
// are made of its days, as Yahoo's own hold the stray ones withoutStrays
// leaves out; Taiwan's, for today's volume and the days Yahoo lacks.
func (in Instrument) grouping(interval string) (grouping, bool) {
	if days := map[string]int{"1w": 5, "1M": 23}[interval]; (in.HoursOnly || IsEurope(in.ID) || IsTaiwan(in.ID)) && days > 0 {
		iv, _ := ParseInterval(interval)
		return grouping{iv: iv, base: "1d", n: days, loc: in.clock(), shift: 12 * 3_600_000}, true
	}
	return calendarGrouping(interval, in.clock())
}

// plan is how y makes in's bars of interval: as Yahoo has them, or grouped
// from the session's start (3 minutes of 1, 2, 4 and 12 hours of hours),
// and for a future's regular hours bars
// opening from 9:30 on, from Yahoo's that divide both (its hours open on
// the hour: an hour from 9:30 is two half hours, which go back 60 days).
//
// A currency pair's days are its hours from midnight in London: Yahoo's own
// days close at the day before's close (over two years of EUR/USD, 23 basis
// points off the hours' close at the median, 3 off the next day's), so they
// go back as far as its hours do, 730 days.
func (y Yahoo) plan(in Instrument, interval string) (barPlan, bool) {
	p := barPlan{group: 1, start: in.SessionStart}
	switch interval {
	case "1m", "5m", "15m", "30m", "1h":
		p.src = yahooIntervals[interval]
	case "3m":
		p.src, p.group = yahooIntervals["1m"], 3
	case "2h":
		p.src, p.group = yahooIntervals["1h"], 2
	case "4h":
		p.src, p.group = yahooIntervals["1h"], 4
	case "12h":
		p.src, p.group = yahooIntervals["1h"], 12
	case "1d":
		p.src = yahooIntervals["1d"]
		if in.FX || in.HoursOnly {
			p.src, p.group = yahooIntervals["1h"], 24
		}
	case "1w":
		p.src = yahooIntervals["1wk"]
	case "1M":
		p.src = yahooIntervals["1mo"]
	default: // minutes or hours of the user's own: of the longest of Yahoo's that divides them
		iv, ok := ParseInterval(interval)
		if !ok || !iv.Intraday() {
			return barPlan{}, false
		}
		for _, name := range []string{"1h", "30m", "15m", "5m", "1m"} {
			if s := yahooIntervals[name]; iv.Ms()%s.ms == 0 {
				p.src, p.group = s, int(iv.Ms()/s.ms)
				break
			}
		}
	}
	if y.ETH && IsUSStock(in.ID) && p.src.ms < 86_400_000 {
		// Yahoo's hours with the pre-market are uneven (9:00, 9:30, 10:30):
		// hours are made of half hours, counted from 4:00.
		size := p.size()
		for _, name := range []string{"30m", "15m", "5m", "1m"} {
			if s := yahooIntervals[name]; size%s.ms == 0 {
				p.src, p.group = s, int(size/s.ms)
				break
			}
		}
		p.start, p.prepost = ethStart, true
		return p, true
	}
	if !y.RTH || !in.Future || p.src.ms >= 86_400_000 {
		return p, true
	}
	size := p.size()
	for _, name := range []string{"1h", "30m", "15m", "5m", "1m"} {
		if s := yahooIntervals[name]; size%s.ms == 0 && rthOpen%s.ms == 0 {
			p.src, p.group = s, int(size/s.ms)
			break
		}
	}
	p.start, p.keep = rthStart, InRTH
	return p, true
}

// newYork tells the sessions apart: a stock's begins at 9:30 there, a CME
// contract's at 18:00 the day before.
var newYork = func() *time.Location {
	l, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.FixedZone("EST", -5*3600)
	}
	return l
}()

// clock is where in's days are told: New York for the US stocks and the
// CME's futures, which leave Loc out.
func (in Instrument) clock() *time.Location {
	if in.Loc != nil {
		return in.Loc
	}
	return newYork
}

// SessionStart is when the session holding t (Unix ms) began: a stock's at
// 9:30 New York time that day, a future's at 18:00 the evening before (one
// in China's, t its trading day, at its night or its open: cnSessionStart),
// and another market's when it opens on its own clock that day (Shanghai's at
// 9:30, Seoul's at 9:00, the VIX's at 3:00 in New York, a currency pair's at
// midnight in London).
func (in Instrument) SessionStart(t int64) int64 {
	if IsCnFuture(in.ID) {
		return in.cnSessionStart(t)
	}
	if in.Spot > 0 {
		loc, opens := in.clock(), in.Opens
		n := time.UnixMilli(t).In(loc)
		s := time.Date(n.Year(), n.Month(), n.Day(), int(opens/time.Hour), int(opens%time.Hour/time.Minute), 0, 0, loc)
		if n.Before(s) {
			s = time.Date(n.Year(), n.Month(), n.Day()-1, int(opens/time.Hour), int(opens%time.Hour/time.Minute), 0, 0, loc)
		}
		return s.UnixMilli()
	}
	if !in.Future {
		loc, opens := newYork, hm(9, 30)
		if in.Loc != nil {
			loc, opens = in.Loc, in.Opens
		}
		n := time.UnixMilli(t).In(loc)
		return time.Date(n.Year(), n.Month(), n.Day(), int(opens/time.Hour), int(opens%time.Hour/time.Minute), 0, 0, loc).UnixMilli()
	}
	n := time.UnixMilli(t).In(newYork)
	s := time.Date(n.Year(), n.Month(), n.Day(), 18, 0, 0, 0, newYork)
	if n.Before(s) {
		s = time.Date(n.Year(), n.Month(), n.Day()-1, 18, 0, 0, 0, newYork)
	}
	return s.UnixMilli()
}

// Klines asks Yahoo first and falls back to the free sources if it does not
// answer. The fallback is skipped entirely while Yahoo is cooling off.
func (y Yahoo) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if y.onBackup() && y.Backup != nil && y.Backup.Has(symbol) {
		return y.backup().Klines(ctx, symbol, interval, end, limit)
	}
	got, err := y.klines(ctx, symbol, interval, end, limit)
	if y.failedOver(ctx, err) && y.Backup.Has(symbol) {
		y.failed()
		return y.backup().Klines(ctx, symbol, interval, end, limit)
	}
	if err == nil {
		y.passed()
	}
	return got, err
}

// klines returns up to limit bars opening at or before end, oldest first, as
// Binance.Klines does: end is Unix ms, 0 for now, and fewer than limit means
// the history Yahoo keeps begins there. It asks back in widening steps until
// it has limit bars or reaches that beginning.
func (y Yahoo) klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsYahoo(symbol) {
		return nil, fmt.Errorf("yahoo: no market %q", symbol)
	}
	if g, ok := in.grouping(interval); ok {
		return g.klines(ctx, y, symbol, end, limit, 5000)
	}
	p, ok := y.plan(in, interval)
	if !ok {
		return nil, fmt.Errorf("yahoo: no %s bars", interval)
	}
	yi := p.src
	now := time.Now()
	to := now.Add(time.Minute)
	if end > 0 {
		to = time.UnixMilli(end + 1)
	}
	// Nothing older than this to ask for: 1970, a second in, as chart asks
	// from a second before.
	floor := time.Unix(1, 0)
	if yi.back > 0 {
		floor = now.Add(-yi.back)
	}
	if !to.After(floor) {
		return nil, nil
	}
	want := limit * p.group
	// Counted in milliseconds, no further back than floor: a thousand bars
	// of three months, as a Duration, would be longer than one holds.
	span := time.Duration(min(int64(want)*yi.ms*2, to.Sub(floor).Milliseconds())) * time.Millisecond
	var base []Bar // Yahoo's bars from from onwards, oldest first
	var out []Bar
	for {
		if yi.span > 0 {
			span = min(span, yi.span)
		}
		from := to.Add(-span)
		atFloor := !from.After(floor)
		if atFloor {
			from = floor
		}
		got, err := y.chart(ctx, in, yi, from.Unix(), to.Unix(), p.prepost)
		if err != nil {
			return nil, err
		}
		// Yahoo stretches the range to whole days for daily bars: keep to it,
		// or pages overlap.
		got = slices.DeleteFunc(got, func(b Bar) bool {
			return b.T < from.UnixMilli() || b.T >= to.UnixMilli() || p.keep != nil && !p.keep(b.T)
		})
		base = append(got, base...)
		out = base
		if p.group > 1 {
			out = groupBars(base, p.group, yi.ms, p.start, from.UnixMilli())
		}
		if len(out) >= limit || atFloor {
			break
		}
		// Short of limit: what is left goes back to where Yahoo's history
		// begins (a week at a time for minutes), in one request rather than
		// widening steps: a stock listed last year has its days in two.
		to, span = from, from.Sub(floor)
	}
	return out[max(len(out)-limit, 0):], nil
}

// Repeats is whether bars, oldest first, have a period of interval twice, as
// a cache of Yahoo's bars and the backup's does where the two open at
// different times. A bar opening at an odd time alone is not one: Yahoo has
// a few such days.
func (y Yahoo) Repeats(symbol, interval string, bars []Bar) bool {
	_, ok := backupMarketOf(symbol)
	iv, ok2 := ParseInterval(interval)
	if !ok || !ok2 {
		return false
	}
	in, _ := InstrumentOf(symbol)
	open := func(t int64) int64 { return iv.bucket(t, in.clock(), false) }
	if g, ok := in.grouping(interval); ok {
		open = g.key
	} else if iv.Intraday() {
		p, ok := y.plan(in, interval)
		if !ok || p.size() == 0 {
			return false
		}
		open = func(t int64) int64 {
			s := p.start(t)
			return s + (t-s)/p.size()*p.size()
		}
	}
	for i := 1; i < len(bars); i++ {
		if open(bars[i-1].T) == open(bars[i].T) {
			return true
		}
	}
	return false
}

// groupBars merges bars of ms each into bars of n of them, starting from the
// session's first: four hours from 18:00 for a future, from 9:30 for a stock
// or a future's regular hours; a day of them is the session, 23 or 25 hours
// long when the clocks change.
// Groups beginning before from are missing bars and left out.
func groupBars(bars []Bar, n int, ms int64, sessionStart func(int64) int64, from int64) []Bar {
	size := ms * int64(n)
	var out []Bar
	for _, b := range bars {
		s := sessionStart(b.T)
		key := s + (b.T-s)/size*size
		if size >= 86_400_000 {
			key = s
		}
		if key < from {
			continue
		}
		if k := len(out) - 1; k >= 0 && out[k].T == key {
			o := &out[k]
			o.H, o.L, o.C, o.V = max(o.H, b.H), min(o.L, b.L), b.C, o.V+b.V
			continue
		}
		b.T = key
		out = append(out, b)
	}
	return out
}

// chart asks for in's bars of yi opening in [from, to), Unix seconds, those
// before and after the regular hours too with prepost.
//
// Yahoo gives the bar holding period1 no volume, whatever it traded, so it
// is asked from a second earlier: that bar opens before from and is left out.
func (y Yahoo) chart(ctx context.Context, in Instrument, yi yahooInterval, from, to int64, prepost bool) ([]Bar, error) {
	// Ask for the split/dividend events and Yahoo's adjusted close: stocks
	// are drawn 前复权 by default, as Chinese apps show them. The ratio of
	// adjclose to close scales a bar's whole OHLC onto the latest basis.
	q := url.Values{
		"interval": {yi.name}, "period1": {strconv.FormatInt(from-1, 10)}, "period2": {strconv.FormatInt(to, 10)},
		"events": {"div,split"}, "includeAdjustedClose": {"true"},
	}
	if prepost {
		q.Set("includePrePost", "true")
	}
	u := y.base() + "/v8/finance/chart/" + url.PathEscape(in.Ticker) + "?" + q.Encode()
	body, err := get(ctx, y.HTTP, u)
	var ue *url.Error
	if errors.As(err, &ue) && ctx.Err() == nil { // the connection dropped, as through a proxy it now and then does
		body, err = get(ctx, y.HTTP, u)
	}
	if err != nil {
		// Asked for days before the market's first, Yahoo answers 400.
		if strings.Contains(err.Error(), "Data doesn't exist") {
			return nil, nil
		}
		return nil, fmt.Errorf("yahoo %s: %w", in.Code, err)
	}
	c, err := parseChart(body, yi.name)
	if err != nil {
		return nil, fmt.Errorf("yahoo %s: %w", in.Code, err)
	}
	return slices.DeleteFunc(c.Bars, func(b Bar) bool { return b.T < from*1000 }), nil
}

// Stream calls fn with the newest bars as Yahoo has them, every few seconds,
// until ctx ends or a request fails. Yahoo has no stream to follow; this
// asks for the last few bars again and again, from a few days back the
// first time, so that a closed market has its last bar too.
func (y Yahoo) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if y.onBackup() && y.Backup != nil && y.Backup.Has(symbol) {
		return y.backup().Stream(ctx, symbol, interval, fn)
	}
	err := y.stream(ctx, symbol, interval, fn)
	if y.failedOver(ctx, err) && y.Backup.Has(symbol) {
		y.failed()
		return y.backup().Stream(ctx, symbol, interval, fn)
	}
	if err == nil || ctx.Err() != nil {
		y.passed()
	}
	return err
}

func (y Yahoo) stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, ok := InstrumentOf(symbol)
	if g, cal := in.grouping(interval); ok && cal {
		return g.stream(ctx, y, symbol, fn)
	}
	p, ok2 := y.plan(in, interval)
	if !ok || !ok2 || !IsYahoo(symbol) {
		return fmt.Errorf("yahoo: no %s bars of %q", interval, symbol)
	}
	yi := p.src
	every := y.Every
	if every == 0 {
		every = 5 * time.Second
	}
	size := p.size()
	var last int64 // the newest bar's open, Unix ms
	var delay pollDelay
	for {
		now := time.Now()
		from := now.Add(-4 * day).UnixMilli()
		switch {
		case yi.name == "1mo": // two months, whatever the day: this one opened up to 31 days ago
			from = now.Add(-62 * day).UnixMilli()
		case yi.ms >= 86_400_000:
			from = now.Add(-30 * day).UnixMilli()
		}
		// The bar before too, in case the newest is the first of a new one.
		// Days and longer keep the weeks back: asked from after its last
		// day, Yahoo answers the latest quote alone, nothing to place it by.
		if last > 0 && yi.ms < 86_400_000 {
			from = last - size
		}
		got, err := y.chart(ctx, in, yi, from/1000, now.Add(time.Minute).Unix(), p.prepost)
		if err != nil {
			return fmt.Errorf("yahoo stream: %w", err)
		}
		if p.keep != nil {
			got = slices.DeleteFunc(got, func(b Bar) bool { return !p.keep(b.T) })
		}
		if p.group > 1 {
			got = groupBars(got, p.group, yi.ms, p.start, from)
		}
		if n := len(got); n > 0 {
			got = got[max(n-2, 0):]
			last = got[len(got)-1].T
			for _, b := range got {
				fn(b, false, now.UnixMilli())
			}
		}
		if err := delay.wait(ctx, every); err != nil {
			return err
		}
	}
}

func (y Yahoo) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	if y.onBackup() && y.Backup != nil {
		var all []string
		for _, n := range names {
			if y.Backup.Has(n) {
				all = append(all, n)
			}
		}
		if len(all) == len(names) {
			return y.Backup.Symbols(ctx, all...)
		}
	}
	got, err := y.symbols(ctx, names...)
	if err == nil {
		y.passed()
		return got, nil
	}
	if y.failedOver(ctx, err) {
		var use []string
		for _, n := range names {
			if y.Backup.Has(n) {
				use = append(use, n)
			}
		}
		if len(use) > 0 {
			back, berr := y.Backup.Symbols(ctx, use...)
			if berr == nil {
				y.failed()
				return back, nil
			}
		}
	}
	return got, err
}

// symbols looks markets up: a future or a currency pair from the table, a
// stock from its chart's heading, for its name and how many decimals its
// prices take.
func (y Yahoo) symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, ok := InstrumentOf(n)
		if !ok || !IsYahoo(n) {
			return nil, fmt.Errorf("yahoo: no market %q", n)
		}
		s := Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name}
		if !in.Future && !in.FX { // Yahoo's priceHint is 4 for every pair, USD/JPY's too
			body, err := get(ctx, y.HTTP, y.base()+"/v8/finance/chart/"+url.PathEscape(in.Ticker)+"?interval=1d&range=1d")
			if err != nil {
				return nil, fmt.Errorf("yahoo %s: %w", in.Code, err)
			}
			m, err := parseMeta(body)
			if err != nil {
				return nil, fmt.Errorf("yahoo %s: %w", in.Code, err)
			}
			s.Desc = cmp.Or(in.Name, m.Long, m.Short) // the VIX keeps its Chinese name
			s.Tick = math.Pow(10, -float64(cmp.Or(m.PriceHint, 2)))
			if (in.Loc == seoul || in.Loc == tokyo) && !in.Index { // won and yen, which Yahoo gives two decimals
				s.Tick = in.Tick
			}
		}
		out = append(out, s)
	}
	return out, nil
}

type yahooMeta struct {
	Short     string `json:"shortName"`
	Long      string `json:"longName"`
	PriceHint int    `json:"priceHint"`
}

func parseMeta(body []byte) (yahooMeta, error) {
	var r struct {
		Chart struct {
			Result []struct {
				Meta yahooMeta `json:"meta"`
			} `json:"result"`
			Error *struct{ Code, Description string } `json:"error"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return yahooMeta{}, err
	}
	if e := r.Chart.Error; e != nil {
		return yahooMeta{}, fmt.Errorf("%s: %s", e.Code, e.Description)
	}
	if len(r.Chart.Result) != 1 {
		return yahooMeta{}, fmt.Errorf("unexpected chart shape: %.200s", body)
	}
	return r.Chart.Result[0].Meta, nil
}

func (y Yahoo) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	usable := func() []string {
		var use []string
		if y.Backup == nil {
			return use
		}
		for _, id := range ids {
			if y.Backup.Has(id) {
				use = append(use, id)
			}
		}
		return use
	}
	if y.onBackup() {
		if use := usable(); len(use) == len(ids) {
			return y.Backup.Quotes(ctx, use)
		}
	}
	got, err := y.quotes(ctx, ids)
	if err != nil {
		if use := usable(); y.failedOver(ctx, err) && len(use) > 0 {
			back, berr := y.Backup.Quotes(ctx, use)
			if berr == nil {
				y.failed()
				return back, nil
			}
		}
		return got, err
	}
	y.passed()
	return got, nil
}

// quotes is the last price and the last session's close of each market, in
// one request a score of them. A currency pair's come from its hours, one
// request a pair: spark rounds a pair to four decimals (its priceHint), and
// its days close at the day before's close (see plan). A request failing
// leaves out only its markets: the error comes back with none to show.
func (y Yahoo) quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var rest []string
	var out []Ticker
	var failed error
	for _, id := range ids {
		in, _ := InstrumentOf(id)
		if !in.FX {
			rest = append(rest, id)
			continue
		}
		t, ok, err := y.pairQuote(ctx, in)
		if err != nil {
			failed = err
		}
		if ok {
			out = append(out, t)
		}
	}
	got, err := y.spark(ctx, rest)
	if err != nil {
		failed = err
	}
	out = append(out, got...)
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	slices.SortFunc(out, func(a, b Ticker) int { return cmp.Compare(a.Symbol, b.Symbol) })
	return out, nil
}

// pairQuote is a currency pair's last hour's close, moving from the close
// of the last hour before its day began, as its day bar does.
func (y Yahoo) pairQuote(ctx context.Context, in Instrument) (Ticker, bool, error) {
	now := time.Now().Unix()
	bars, err := y.chart(ctx, in, yahooIntervals["1h"], now-5*86_400, now+3600, false)
	if err != nil || len(bars) == 0 {
		return Ticker{}, false, err
	}
	last := bars[len(bars)-1]
	t := Ticker{Symbol: in.ID, Last: last.C, Open: last.C}
	start := in.SessionStart(last.T)
	for _, b := range slices.Backward(bars) {
		if b.T < start {
			t.Open = b.C
			break
		}
	}
	return t, true, nil
}

// spark asks for the quotes of ids over a day of days, a score at a time:
// those of the requests that came, and the last error of those that did not.
func (y Yahoo) spark(ctx context.Context, ids []string) ([]Ticker, error) {
	var out []Ticker
	var failed error
	for i := 0; i < len(ids); i += 20 {
		chunk := ids[i:min(i+20, len(ids))]
		var tickers []string
		byTicker := map[string]string{}
		for _, id := range chunk {
			if in, ok := InstrumentOf(id); ok && IsYahoo(id) {
				tickers = append(tickers, in.Ticker)
				byTicker[in.Ticker] = id
			}
		}
		if len(tickers) == 0 {
			continue
		}
		q := url.Values{"symbols": {strings.Join(tickers, ",")}, "range": {"1d"}, "interval": {"1d"}}
		body, err := get(ctx, y.HTTP, y.base()+"/v8/finance/spark?"+q.Encode())
		if err != nil {
			failed = fmt.Errorf("yahoo quotes: %w", err)
			continue
		}
		got, err := parseSpark(body, byTicker)
		if err != nil {
			failed = fmt.Errorf("yahoo quotes: %w", err)
			continue
		}
		out = append(out, got...)
	}
	return out, failed
}

// parseSpark reads {"NQ=F": {"close": [...], "chartPreviousClose": p}, ...}:
// the last close is the price now, the move is from p.
func parseSpark(body []byte, byTicker map[string]string) ([]Ticker, error) {
	var r map[string]struct {
		Close     []*float64 `json:"close"`
		PrevClose *float64   `json:"chartPreviousClose"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	var out []Ticker
	for tk, s := range r {
		id, ok := byTicker[tk]
		if !ok {
			continue
		}
		var last float64
		for _, c := range s.Close {
			if c != nil {
				last = *c
			}
		}
		if last == 0 {
			continue
		}
		t := Ticker{Symbol: id, Last: last, Open: last}
		if s.PrevClose != nil && *s.PrevClose > 0 {
			t.Open = *s.PrevClose
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Ticker) int { return cmp.Compare(a.Symbol, b.Symbol) })
	return out, nil
}

// Watch calls fn with each market's quote every five seconds or so, as
// often as Stream asks for the chart's bars, until ctx ends or no quote
// comes.
func (y Yahoo) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	every := y.Every
	if every == 0 {
		every = 5 * time.Second
	}
	var delay pollDelay
	for {
		got, err := y.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		if err := delay.wait(ctx, every); err != nil {
			return err
		}
	}
}

// usExchanges are Yahoo's codes for the exchanges in New York: Nasdaq's
// markets, the NYSE, NYSE American and Arca, and Cboe's BZX.
var usExchanges = map[string]bool{"NMS": true, "NGM": true, "NCM": true, "NYQ": true, "ASE": true, "PCX": true, "BTS": true}

func (y Yahoo) Search(ctx context.Context, query string) ([]Instrument, error) {
	if y.onBackup() && y.Backup != nil {
		return y.Backup.Search(ctx, query)
	}
	got, err := y.search(ctx, query)
	if y.failedOver(ctx, err) {
		y.failed()
		return y.Backup.Search(ctx, query)
	}
	if err == nil {
		y.passed()
	}
	return got, err
}

// search finds US stocks and ETFs, and Europe's shares and UCITS ETFs, by
// symbol or name.
func (y Yahoo) search(ctx context.Context, query string) ([]Instrument, error) {
	q := url.Values{"q": {query}, "quotesCount": {"12"}, "newsCount": {"0"}, "listsCount": {"0"}}
	base := y.base()
	if base == yahooBase {
		base = "https://query2.finance.yahoo.com"
	}
	body, err := get(ctx, y.HTTP, base+"/v1/finance/search?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("yahoo search: %w", err)
	}
	return parseSearch(body)
}

func parseSearch(body []byte) ([]Instrument, error) {
	var r struct {
		Quotes []struct {
			Symbol   string `json:"symbol"`
			Type     string `json:"quoteType"`
			Exchange string `json:"exchange"`
			Short    string `json:"shortname"`
			Long     string `json:"longname"`
		} `json:"quotes"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	var out []Instrument
	for _, q := range r.Quotes {
		if q.Type != "EQUITY" && q.Type != "ETF" || q.Symbol == "" {
			continue
		}
		name := strings.TrimSpace(cmp.Or(q.Long, q.Short))
		if in, ok := euOfTicker(q.Symbol); ok { // a European share or UCITS ETF: SAP.DE is XETR:SAP
			if in.Name == "" {
				in.Name = name
			}
			out = append(out, in)
			continue
		}
		if !usExchanges[q.Exchange] || strings.ContainsAny(q.Symbol, ".=^") {
			continue
		}
		out = append(out, Instrument{ID: "US:" + q.Symbol, Code: q.Symbol, Ticker: q.Symbol, Tick: 0.01, Name: name})
	}
	return out, nil
}

// Chart returns a ticker's bars between from and to (Unix seconds) as Yahoo
// names them ("^GSPC", "60m"), for cmd/probe's look at what it answers.
func (y Yahoo) Chart(ctx context.Context, ticker, interval string, from, to int64) (Chart, error) {
	q := url.Values{"interval": {interval}, "period1": {strconv.FormatInt(from, 10)}, "period2": {strconv.FormatInt(to, 10)}, "events": {"split"}}
	body, err := get(ctx, y.HTTP, y.base()+"/v8/finance/chart/"+url.PathEscape(ticker)+"?"+q.Encode())
	if err != nil {
		return Chart{}, fmt.Errorf("yahoo %s: %w", ticker, err)
	}
	c, err := parseChart(body, interval)
	if err != nil {
		return Chart{}, fmt.Errorf("yahoo %s: %w", ticker, err)
	}
	return c, nil
}

// Chart is one symbol's bars and what is needed to label them.
type Chart struct {
	Bars     []Bar
	Timezone string // the exchange's IANA zone, e.g. America/New_York
	Skipped  int    // rows without prices or outside the regular session
	Splits   int    // splits inside the range; prices are already adjusted for them
}

type chartResponse struct {
	Chart struct {
		Result []chartResult `json:"result"`
		Error  *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

// A chartResult is a symbol's bars in Yahoo's chart, and in its v7 spark.
type chartResult struct {
	Meta struct {
		Timezone    string  `json:"exchangeTimezoneName"`
		Type        string  `json:"instrumentType"` // FUTURE for the CME's
		Granularity string  `json:"dataGranularity"`
		Regular     float64 `json:"regularMarketPrice"`
		// Intraday only: see tradingPeriods.
		Sessions json.RawMessage `json:"tradingPeriods"`
	} `json:"meta"`
	Timestamp []int64 `json:"timestamp"`
	Events    struct {
		Splits map[string]json.RawMessage `json:"splits"`
	} `json:"events"`
	Indicators struct {
		Quote []struct {
			Open   []*float64 `json:"open"`
			High   []*float64 `json:"high"`
			Low    []*float64 `json:"low"`
			Close  []*float64 `json:"close"`
			Volume []*float64 `json:"volume"`
		} `json:"quote"`
		Adjusted []struct {
			AdjClose []*float64 `json:"adjclose"`
		} `json:"adjclose"`
	} `json:"indicators"`
}

// sameSize says 60m and 1h are the same bars.
func sameSize(a, b string) bool {
	norm := func(s string) string {
		if s == "60m" {
			return "1h"
		}
		return s
	}
	return norm(a) == norm(b)
}

// granularity is a bar size of Yahoo's in seconds.
func granularity(name string) int64 {
	switch name {
	case "1m":
		return 60
	case "5m":
		return 300
	case "15m":
		return 900
	case "30m":
		return 1800
	case "1h", "60m":
		return 3600
	case "1d":
		return 86400
	case "1wk":
		return 7 * 86400
	case "1mo":
		return 28 * 86400 // the shortest
	}
	return 0
}

func parseChart(body []byte, interval string) (Chart, error) {
	var r chartResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return Chart{}, err
	}
	if e := r.Chart.Error; e != nil {
		return Chart{}, fmt.Errorf("%s: %s", e.Code, e.Description)
	}
	if len(r.Chart.Result) != 1 || len(r.Chart.Result[0].Indicators.Quote) > 1 {
		return Chart{}, fmt.Errorf("unexpected chart shape: %.200s", body)
	}
	res := r.Chart.Result[0]
	if len(res.Timestamp) == 0 { // nothing traded in the range
		return Chart{Timezone: res.Meta.Timezone}, nil
	}
	// Yahoo quietly answers with coarser bars than asked for (range=max turns 1d
	// into 3mo); drawing those as the asked size would be wrong.
	if !sameSize(res.Meta.Granularity, interval) {
		return Chart{}, fmt.Errorf("asked for %s bars, got %s", interval, res.Meta.Granularity)
	}
	if len(res.Indicators.Quote) != 1 {
		return Chart{}, fmt.Errorf("unexpected chart shape: %.200s", body)
	}
	q := res.Indicators.Quote[0]
	var adj []*float64
	if len(res.Indicators.Adjusted) > 0 {
		adj = res.Indicators.Adjusted[0].AdjClose
	}
	var sessions [][2]int64
	for _, p := range tradingPeriods(res.Meta.Sessions) {
		sessions = append(sessions, [2]int64{p.start, p.end})
	}
	size := granularity(interval)
	c := Chart{Timezone: res.Meta.Timezone, Splits: len(res.Events.Splits), Bars: make([]Bar, 0, len(res.Timestamp))}
	untraded := map[int64]bool{} // the bars of one price and no volume, by open
	j := 0
	for i, ts := range res.Timestamp {
		o, h, l, cl := at(q.Open, i), at(q.High, i), at(q.Low, i), at(q.Close, i)
		if o == nil || h == nil || l == nil || cl == nil {
			c.Skipped++
			continue
		}
		// Yahoo's adjclose is the close of this same bar on the latest
		// dividend/split basis. Scaling the whole OHLC by adjclose/close
		// gives 前复权 prices without shifting with the chart's end date.
		factor := 1.0
		if a := at(adj, i); a != nil && *cl > 0 && *a > 0 {
			if f := *a / *cl; f > 0 && !math.IsNaN(f) && !math.IsInf(f, 0) {
				factor = f
			}
		}
		// B3's latest rows carry the close alone, the rest 0: it is all that
		// is known of them.
		known := func(p float64) float64 {
			if p == 0 {
				return *cl
			}
			return p
		}
		b := Bar{T: ts * 1000, O: known(*o) * factor, H: known(*h) * factor, L: known(*l) * factor, C: *cl * factor}
		if v := at(q.Volume, i); v != nil {
			b.V = *v
		}
		// After the close Yahoo appends the closing quote as one more intraday
		// bar opening right at the session's end, with no volume. (A bar with
		// trades outside the sessions it lists is kept: a future's Sunday
		// evening may not be listed.)
		if len(sessions) > 0 {
			for j < len(sessions) && sessions[j][1] <= ts {
				j++
			}
			if (j == len(sessions) || ts < sessions[j][0]) && b.V == 0 {
				c.Skipped++
				continue
			}
		}
		untraded[b.T] = b.V == 0 && *o == *cl && *h == *cl && *l == *cl
		c.Bars = append(c.Bars, b)
	}
	if interval == "1d" {
		n := len(c.Bars)
		c.Bars = withoutStrays(c.Bars, untraded)
		c.Skipped += n - len(c.Bars)
	}
	// While it trades, the last row is the latest quote, at its own time
	// (12:05:23 among 1-minute bars, Thursday among weeks beginning on
	// Monday): it belongs to the bar it falls in, its volume not that bar's
	// (none on a minute, the day's on a week). Past the last day listed (a
	// future's Sunday evening) it opens the day Yahoo lists from midnight.
	if n := len(c.Bars); n >= 2 && size > 0 {
		last, prev := c.Bars[n-1], &c.Bars[n-2]
		open := last.T
		if size >= 86400 {
			loc, err := time.LoadLocation(res.Meta.Timezone)
			if err != nil || res.Meta.Timezone == "" {
				loc = newYork
			}
			open = periodOpen(last.T, prev.T, interval, loc, res.Meta.Type == "FUTURE")
		} else if last.T-prev.T < size*1000 {
			open = prev.T
		}
		if open <= prev.T {
			prev.H, prev.L, prev.C = max(prev.H, last.H), min(prev.L, last.L), last.C
			c.Bars, c.Skipped = c.Bars[:n-1], c.Skipped+1
		} else {
			c.Bars[n-1].T = open
		}
	}
	// One left that is no bar's opening, with nothing before it to fold into.
	if n := len(c.Bars); n > 0 && size < 86400 && c.Bars[n-1].T%60_000 != 0 {
		c.Bars, c.Skipped = c.Bars[:n-1], c.Skipped+1
	}
	return c, nil
}

// strayDay is how far from the trades around it an untraded day's price is
// not the market's. Yahoo has some of Europe's funds at another currency's
// price on days nobody traded, 6% off and more; a quiet fund's untraded days
// it has within 3%.
const strayDay = 0.05

// withoutStrays is days without the untraded ones further than strayDay from
// the first trade after and the last before, if there is one. With none
// after it, a day stays: the newest is the latest quote, which can be far
// from the day before and have no volume yet.
func withoutStrays(days []Bar, untraded map[int64]bool) []Bar {
	far := func(price, trade float64) bool { return math.Abs(price/trade-1) > strayDay }
	next := make([]float64, len(days)) // the first trade after each day, 0 for none
	for i := len(days) - 2; i >= 0; i-- {
		if next[i] = next[i+1]; days[i+1].V > 0 {
			next[i] = days[i+1].O
		}
	}
	var out []Bar
	prev := 0.0 // the last trade before
	for i, b := range days {
		if b.V > 0 {
			prev = b.C
		} else if untraded[b.T] && next[i] > 0 && far(b.C, next[i]) && (prev == 0 || far(b.C, prev)) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// periodOpen is when Yahoo's day, week or month (by interval) holding the
// quote at t opens, Unix ms: at the time of day prev, a bar of its, opens
// on loc's clock (so across a change of the clocks too), a week on Monday,
// a month on the 1st. A future trades from 18:00 New York time for the
// next day.
func periodOpen(t, prev int64, interval string, loc *time.Location, future bool) int64 {
	day, p := time.UnixMilli(t).In(loc), time.UnixMilli(prev).In(loc)
	if future && time.UnixMilli(t).In(newYork).Hour() >= 18 {
		day = day.AddDate(0, 0, 1)
	}
	y, m, d := day.Date()
	switch interval {
	case "1wk":
		d -= (int(day.Weekday()) + 6) % 7
	case "1mo":
		d = 1
	}
	return time.Date(y, m, d, p.Hour(), p.Minute(), p.Second(), 0, loc).UnixMilli()
}

// A tradingPeriod is a session of a day of Yahoo's chart, [start, end) in
// Unix seconds.
type tradingPeriod struct {
	start, end int64
	session    Session
}

// tradingPeriods reads the chart's tradingPeriods, oldest first: one list of
// {start, end} a day, regular; or, with includePrePost, {"pre": [[...]],
// "regular": [[...]], "post": [[...]]}, each of those lists alike. None
// for days and longer.
func tradingPeriods(raw json.RawMessage) []tradingPeriod {
	type period struct {
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	}
	var out []tradingPeriod
	var days [][]period
	parts := map[string][][]period{}
	if json.Unmarshal(raw, &days) == nil {
		parts = map[string][][]period{"regular": days}
	} else if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	for name, s := range map[string]Session{"pre": SessionPre, "regular": SessionRegular, "post": SessionPost} {
		for _, d := range parts[name] {
			for _, p := range d {
				out = append(out, tradingPeriod{p.Start, p.End, s})
			}
		}
	}
	slices.SortFunc(out, func(a, b tradingPeriod) int { return cmp.Compare(a.start, b.start) })
	return out
}

// An ExtQuote is a US stock's price outside its regular hours: the last
// trade of its pre-market or after-hours, and the regular close it moves
// from (the day before's in the pre-market, the day's after it).
type ExtQuote struct {
	Session     Session
	Price, Base float64
	At          int64 // the moment it was the newest, Unix ms: when asked, less the source's delay
}

// Change is the move from the regular close, as a fraction.
func (q ExtQuote) Change() float64 { return q.Price/q.Base - 1 }

// extStale is how long an ExtQuote stands unconfirmed: asked for each
// minute, with TradingView's 15 minutes of delay.
const extStale = 20 * time.Minute

// Live is whether there is a q and it still stands at now: neither left
// unconfirmed nor from before the regular session now running opened. (The
// clock alone would open it on a holiday too: there the next answer, a
// minute on, brings the quote back.)
func (q ExtQuote) Live(now time.Time) bool {
	at := time.UnixMilli(q.At)
	if q.Base <= 0 || now.Sub(at) > extStale {
		return false
	}
	n := now.In(newYork)
	open := time.UnixMilli(rthStart(now.UnixMilli()))
	weekday := n.Weekday() != time.Saturday && n.Weekday() != time.Sunday
	return !weekday || now.Before(open) || !at.Before(open)
}

// Over is whether q is of an after-hours that has ended at now, at 20:00 in
// New York, 17:00 on a half day: its price stands still till the pre-market,
// whatever trades overnight, which neither source has.
func (q ExtQuote) Over(now time.Time) bool {
	n := now.In(newYork)
	opens, ends := 16*time.Hour, 20*time.Hour
	if halfDay(n) {
		opens, ends = 13*time.Hour, 17*time.Hour
	}
	clock := time.Duration(sinceMidnight(now.UnixMilli())) * time.Millisecond
	return q.Session == SessionPost && (n.Weekday() == time.Saturday || n.Weekday() == time.Sunday || clock < opens || clock >= ends)
}

// Extended is the pre-market or after-hours prices of the US stocks ids at
// now, a score to a request: one without a price for a stock that has none,
// as while the regular session runs. The stocks of a request that failed
// are left out, with the error. Of Yahoo's two spark endpoints v8 fails
// with includePrePost; v7 answers as the chart does, each stock's bars with
// the day's own sessions. Half hours end in the same last trade as minutes
// do, in an eighth of the bytes.
func (y Yahoo) Extended(ctx context.Context, ids []string, now time.Time) (map[string]ExtQuote, error) {
	if y.onBackup() {
		return nil, errors.New("yahoo extended hours: resting after a failure")
	}
	out := map[string]ExtQuote{}
	var failed error
	for chunk := range slices.Chunk(ids, 20) {
		byTicker := map[string]string{}
		var tickers []string
		for _, id := range chunk {
			if in, ok := InstrumentOf(id); ok && IsUSStock(id) {
				tickers = append(tickers, in.Ticker)
				byTicker[in.Ticker] = id
			}
		}
		if len(tickers) == 0 {
			continue
		}
		v := url.Values{"symbols": {strings.Join(tickers, ",")}, "interval": {"30m"}, "range": {"1d"}, "includePrePost": {"true"}}
		body, err := get(ctx, y.HTTP, y.base()+"/v7/finance/spark?"+v.Encode())
		if err == nil {
			err = parseExtended(body, byTicker, now, out)
		}
		if err != nil {
			failed = fmt.Errorf("yahoo extended hours: %w", err)
		}
	}
	return out, failed
}

// parseExtended reads {"spark": {"result": [{"symbol": "AAPL", "response":
// [a chart's result]}, ...]}} into out, by id: each of byTicker's stocks.
func parseExtended(body []byte, byTicker map[string]string, now time.Time, out map[string]ExtQuote) error {
	var r struct {
		Spark struct {
			Result []struct {
				Symbol   string        `json:"symbol"`
				Response []chartResult `json:"response"`
			} `json:"result"`
		} `json:"spark"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	if len(r.Spark.Result) == 0 {
		return fmt.Errorf("unexpected spark shape: %.200s", body)
	}
	for _, id := range byTicker {
		out[id] = ExtQuote{At: now.UnixMilli()}
	}
	for _, s := range r.Spark.Result {
		if id, ok := byTicker[s.Symbol]; ok && len(s.Response) == 1 {
			out[id] = s.Response[0].extended(now)
		}
	}
	return nil
}

// extended is the last trade of r, a day's bars with the hours around the
// regular ones, when it was outside those and they do not run at now.
func (r chartResult) extended(now time.Time) ExtQuote {
	none := ExtQuote{At: now.UnixMilli()}
	if len(r.Indicators.Quote) != 1 || r.Meta.Regular <= 0 {
		return none
	}
	periods := tradingPeriods(r.Meta.Sessions)
	for _, p := range periods {
		// A stock yet to trade since the open still ends in the pre-market.
		if p.session == SessionRegular && now.Unix() >= p.start && now.Unix() < p.end {
			return none
		}
	}
	closes := r.Indicators.Quote[0].Close
	for i := len(r.Timestamp) - 1; i >= 0; i-- {
		c := at(closes, i)
		if c == nil {
			continue
		}
		ts := r.Timestamp[i]
		// The newest first: a period ends as the next starts, and the
		// closing quote can come at the last one's very end.
		for _, p := range slices.Backward(periods) {
			if ts < p.start {
				continue
			}
			if ts > p.end || p.session == SessionRegular {
				break
			}
			return ExtQuote{Session: p.session, Price: *c, Base: r.Meta.Regular, At: now.UnixMilli()}
		}
		break
	}
	return none
}

func at(s []*float64, i int) *float64 {
	if i < len(s) {
		return s[i]
	}
	return nil
}
