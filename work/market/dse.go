package market

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// DSE reads Bangladesh's Dhaka Stock Exchange (#216) from DSE Intelligence's
// public API, stockchartbd.com: no key, free for any use as long as it and
// dsebd.org are named as the source. The exchange's own site forbids copying
// its prices. The API has days alone, since August 2024, so there are no
// minutes or hours, and takes 120 requests an hour from an address: a
// history is kept for a while, and prices are asked for minutes apart.
//
// OpenBar names its markets DSEBD:GP, DSEBD:DSEX, as TradingView does. They
// trade Sunday to Thursday from 10:00 to 14:30 in Dhaka. Holidays are not
// known: on one, the last day stands.
type DSE struct {
	HTTP  *http.Client
	Base  string        // the API, "" for stockchartbd.com's; for the tests
	Every time.Duration // how often Stream and Watch ask while the DSE trades; 0, 5 minutes
}

var _ Feed = DSE{}

const dseBase = "https://stockchartbd.com/api/v1.php"

// dseKeep is how long a market's history is used again: a chart asks for it
// page by page.
const dseKeep = 10 * time.Minute

var dhaka = zone("Asia/Dhaka", 6)

func dseStock(code string) Instrument {
	return Instrument{ID: "DSEBD:" + code, Code: code, Ticker: code, Tick: 0.1, Loc: dhaka, Opens: hm(10, 0), Closes: hm(14, 30),
		Currency: "BDT", Venue: "达卡证券交易所"}
}

func dseIndex(code, name, alias string) Instrument {
	in := dseStock(code)
	in.Name, in.Alias, in.Pinyin, in.Tick, in.Index = name, alias, "meng jia la da ka", 0.01, true
	return in
}

// dseCode is whether code can be a DSE share's: capitals and digits, and the
// signs of KAY&QUE and AL-HAJTEX.
func dseCode(code string) bool {
	return code != "" && len(code) <= 12 && !strings.ContainsFunc(code, func(r rune) bool {
		return r > 0x7f || !isAlnumUpper(byte(r)) && !strings.ContainsRune("&-", r)
	})
}

// IsDSE is whether OpenBar's name for a market is the DSE's.
func IsDSE(id string) bool { return strings.HasPrefix(id, "DSEBD:") }

// DaysOnly is whether id's feed has no bars shorter than a day.
func DaysOnly(id string) bool { return IsDSE(id) }

// dseList is the API's endpoint=companies as code and name, a line each,
// but its indices and AMCL(PRAN), whose code it cannot be asked for: kept here, as asking for it at every start would spend its small server's
// requests on those who never look at Dhaka.
//
//go:embed dse_symbols.txt
var dseList string

// Dhaka are the DSE's shares and funds.
var Dhaka = func() []Instrument {
	var out []Instrument
	for line := range strings.Lines(dseList) {
		code, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if in := dseStock(code); dseCode(code) {
			if name != code {
				in.Name = name
			}
			out = append(out, in)
		}
	}
	return out
}()

func (d DSE) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsDSE(symbol) {
		return Instrument{}, fmt.Errorf("dse: no market %q", symbol)
	}
	return in, nil
}

// dsePage is the most days the API gives at once: more than it has.
const dsePage = 1000

var dseKept = struct {
	sync.Mutex
	by map[string]dseHistory // by the address asked
}{by: map[string]dseHistory{}}

type dseHistory struct {
	bars []Bar
	at   time.Time
}

// ask asks for in's newest n days, oldest first.
func (d DSE) ask(ctx context.Context, in Instrument, n int) ([]Bar, error) {
	u := cmp.Or(d.Base, dseBase) + "?" + url.Values{"endpoint": {"history"}, "symbol": {in.Ticker}, "limit": {fmt.Sprint(n)}}.Encode()
	body, err := get(ctx, d.HTTP, u)
	if err != nil {
		return nil, fmt.Errorf("dse %s: %w", in.Code, err)
	}
	return in.dseDays(body)
}

// dseDays reads the API's days, newest first, each opening at in.Opens. Many
// of an index's have its close for the high and the low too, the open
// outside them.
func (in Instrument) dseDays(body []byte) ([]Bar, error) {
	var r struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		History []struct {
			Date                           string
			Open, High, Low, Close, Volume float64
		} `json:"history"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("dse %s: %w", in.Code, err)
	}
	if !r.OK {
		return nil, fmt.Errorf("dse %s: %s", in.Code, cmp.Or(r.Error, "no days"))
	}
	var out []Bar
	for _, h := range r.History {
		day, err := time.ParseInLocation(time.DateOnly, h.Date, dhaka)
		if err != nil || h.Close <= 0 {
			continue
		}
		b := Bar{T: day.Add(in.Opens).UnixMilli(), O: h.Open, H: h.High, L: h.Low, C: h.Close, V: h.Volume}
		for _, p := range []*float64{&b.O, &b.H, &b.L} { // a day without a trade
			if *p <= 0 {
				*p = b.C
			}
		}
		b.H, b.L = max(b.O, b.H, b.C), min(b.O, b.L, b.C)
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return slices.CompactFunc(out, func(a, b Bar) bool { return a.T == b.T }), nil
}

// days is in's whole history, asked for once in dseKeep.
func (d DSE) days(ctx context.Context, in Instrument) ([]Bar, error) {
	key := d.Base + " " + in.ID
	dseKept.Lock()
	h := dseKept.by[key]
	dseKept.Unlock()
	if time.Since(h.at) < dseKeep {
		return slices.Clone(h.bars), nil
	}
	bars, err := d.ask(ctx, in, dsePage)
	if err != nil {
		return nil, err
	}
	dseKept.Lock()
	dseKept.by[key] = dseHistory{bars, time.Now()}
	dseKept.Unlock()
	return slices.Clone(bars), nil
}

// dseInterval is the bar size interval names, an error for one shorter than
// a day.
func dseInterval(interval string) (Interval, error) {
	iv, ok := ParseInterval(interval)
	if !ok || iv.Intraday() {
		return Interval{}, fmt.Errorf("dse: no bars of %q, days and longer only", interval)
	}
	return iv, nil
}

// dseGrouping is how days make the longer bars of iv: days counted on
// trading days, weeks from Sunday, months.
func dseGrouping(iv Interval) (grouping, bool) {
	if iv == (Interval{1, 'd'}) {
		return grouping{}, false
	}
	g := grouping{iv: iv, base: "1d", n: iv.N * map[byte]int{'d': 1, 'w': 5, 'M': 23}[iv.Unit], loc: dhaka, shift: 12 * 3_600_000, weekdays: true}
	if iv.Unit == 'w' { // Sunday to Thursday, moved on to Monday to Friday, are one of the Monday weeks
		g.shift = 36 * 3_600_000
	}
	return g, true
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first: days, and weeks and months made of them.
func (d DSE) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := d.market(symbol)
	if err != nil {
		return nil, err
	}
	iv, err := dseInterval(interval)
	if err != nil {
		return nil, err
	}
	bars, err := d.days(ctx, in)
	if err != nil {
		return nil, err
	}
	if g, ok := dseGrouping(iv); ok {
		bars = g.group(bars)
	}
	if end > 0 {
		bars = bars[:upTo(bars, end)]
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// dseTrading is whether the DSE trades at t, or has within the hour and a
// half before, for the day's last prices to come.
func dseTrading(t time.Time) bool {
	n := t.In(dhaka)
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, dhaka))
	return n.Weekday() != time.Friday && n.Weekday() != time.Saturday && tod >= hm(10, 0) && tod < hm(16, 0)
}

func (d DSE) pace(now time.Time) time.Duration {
	every := cmp.Or(d.Every, 5*time.Minute)
	if dseTrading(now) {
		return every
	}
	return 6 * every
}

// Stream asks for the newest two days every 5 minutes while the DSE trades,
// every half hour otherwise. Longer bars are days grouped.
func (d DSE) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := d.market(symbol)
	if err != nil {
		return err
	}
	iv, err := dseInterval(interval)
	if err != nil {
		return err
	}
	if g, ok := dseGrouping(iv); ok {
		return g.stream(ctx, d, symbol, fn)
	}
	var delay pollDelay
	for {
		bars, err := d.ask(ctx, in, 2)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, b := range bars {
			fn(b, false, now.UnixMilli())
		}
		if err := delay.wait(ctx, d.pace(now)); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names as OpenBar lists them, asking nothing.
func (d DSE) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, err := d.market(n)
		if err != nil {
			return nil, err
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Quotes are the last prices of ids, each moving from the close of the day
// before: a request each.
func (d DSE) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var out []Ticker
	var failed error
	for _, id := range ids {
		in, err := d.market(id)
		if err != nil {
			continue
		}
		days, err := d.ask(ctx, in, 2)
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

// Watch passes on the prices of symbols as often as Stream asks, but no more
// than one a minute, to stay within the API's requests, until ctx ends or no
// price comes.
func (d DSE) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := d.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		if err := delay.wait(ctx, max(d.pace(time.Now()), time.Duration(len(symbols))*cmp.Or(d.Every, 5*time.Minute)/5)); err != nil {
			return err
		}
	}
}
