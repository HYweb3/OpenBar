package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// MOEX reads the Moscow Exchange's own free API, ISS (iss.moex.com, #158):
// no key, the TQBR board's shares 15 minutes late and the indices as they
// move, bars of
// 1 and 10 minutes, hours, days, weeks and months, 500 to a request. It is
// asked over HTTP: its HTTPS certificate is signed by the Russian Trusted
// Root CA, which the systems outside Russia do not trust.
//
// OpenBar names its markets MOEX:SBER, MOEX:IMOEX, as TradingView does.
// They trade on Moscow's clock from 6:50 (the morning session) to 23:50
// (the evening's) on weekdays, from 9:50 to 19:00 at the weekend. Holidays
// are not known: on one, the last bars stand.
type MOEX struct {
	HTTP  *http.Client
	Base  string        // ISS, "" for the exchange's; for the tests
	Every time.Duration // how often Stream and Watch ask while MOEX trades; 0, 20 seconds
}

var _ Feed = MOEX{}

const moexBase = "http://iss.moex.com/iss"

var moscow = zone("Europe/Moscow", 3)

func (m MOEX) base() string { return cmp.Or(m.Base, moexBase) }

// moexStock is a share (or a depositary receipt) on the TQBR board, a
// kopeck its step until ISS tells its own.
func moexStock(code string) Instrument {
	return Instrument{ID: "MOEX:" + code, Code: code, Ticker: code, Tick: 0.01, Loc: moscow, Opens: hm(6, 50), Closes: hm(23, 50),
		Delay: 15 * time.Minute, Currency: "RUB", Venue: "莫斯科交易所"}
}

func moexIndex(code, name, alias string) Instrument {
	in := moexStock(code)
	in.Name, in.Alias, in.Pinyin, in.Index, in.Delay = name, alias, "e luo si", true, 0
	return in
}

// moexCode is whether code can be a TQBR share's: capitals and digits, a
// hyphen inside (VEON-RX).
func moexCode(code string) bool {
	return code != "" && len(code) <= 12 && isAlnumUpper(code[0]) &&
		!strings.ContainsFunc(code, func(r rune) bool { return r > 0x7f || !isAlnumUpper(byte(r)) && r != '-' })
}

// IsMOEX is whether OpenBar's name for a market is the Moscow Exchange's.
func IsMOEX(id string) bool { return strings.HasPrefix(id, "MOEX:") }

// moexSessions are when MOEX trades on wd, on Moscow's clock.
func moexSessions(wd time.Weekday) []session {
	if wd == time.Saturday || wd == time.Sunday {
		return []session{{hm(9, 50), hm(19, 0)}}
	}
	return []session{{hm(6, 50), hm(23, 50)}}
}

// moexTrading is whether MOEX trades at t, or has within its delay.
func moexTrading(t time.Time) bool {
	n := t.Add(-15 * time.Minute).In(moscow)
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, moscow))
	return slices.ContainsFunc(moexSessions(n.Weekday()), func(s session) bool { return tod >= s.open && tod < s.close+5*time.Minute })
}

// moexIntervals are ISS's bar sizes, by OpenBar's keys.
var moexIntervals = map[string]int{"1m": 1, "10m": 10, "1h": 60, "1d": 24, "1w": 7, "1M": 31}

// moexNatives are ISS's sizes of bars shorter than a day, for groupingOf.
var moexNatives = []string{"1m", "10m", "1h"}

// path is where ISS keeps in under: the indices', the TQBR board's shares'.
func (in Instrument) moexPath() string {
	if in.Index {
		return "/engines/stock/markets/index/securities"
	}
	return "/engines/stock/markets/shares/boards/TQBR/securities"
}

func (m MOEX) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsMOEX(symbol) {
		return Instrument{}, fmt.Errorf("moex: no market %q", symbol)
	}
	return in, nil
}

// issTable is a table ISS answers with: its columns' names and its rows.
type issTable struct {
	Columns []string            `json:"columns"`
	Data    [][]json.RawMessage `json:"data"`
}

// rows are t's rows as maps by column.
func (t issTable) rows() []map[string]json.RawMessage {
	out := make([]map[string]json.RawMessage, 0, len(t.Data))
	for _, d := range t.Data {
		r := make(map[string]json.RawMessage, len(t.Columns))
		for i, c := range t.Columns {
			if i < len(d) {
				r[c] = d[i]
			}
		}
		out = append(out, r)
	}
	return out
}

func issString(raw json.RawMessage) string {
	var s string
	json.Unmarshal(raw, &s)
	return s
}

func (m MOEX) tables(ctx context.Context, path string, q url.Values) (map[string]issTable, error) {
	q.Set("iss.meta", "off")
	body, err := get(ctx, m.HTTP, m.base()+path+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("moex: %w", err)
	}
	var out map[string]issTable
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("moex: %w: %.200s", err, body)
	}
	return out, nil
}

// candles are up to 500 of in's bars of interval, one of ISS's sizes,
// newest first from end (Unix ms, 0 for now), returned oldest first. A
// day's, a week's and a month's open at in.Opens.
func (m MOEX) candles(ctx context.Context, in Instrument, interval string, end int64) ([]Bar, error) {
	iv, _ := ParseInterval(interval)
	q := url.Values{"interval": {fmt.Sprint(moexIntervals[interval])}, "iss.reverse": {"true"}}
	if end > 0 {
		if !iv.Intraday() { // ISS's days begin at midnight, OpenBar's at the open
			end -= in.Opens.Milliseconds()
		}
		q.Set("till", time.UnixMilli(end).In(moscow).Format(time.DateTime))
	}
	t, err := m.tables(ctx, in.moexPath()+"/"+url.PathEscape(in.Ticker)+"/candles.json", q)
	if err != nil {
		return nil, err
	}
	return in.moexBars(t["candles"], !iv.Intraday())
}

func (in Instrument) moexBars(t issTable, days bool) ([]Bar, error) {
	var out []Bar
	for _, r := range t.rows() {
		at, err := time.ParseInLocation(time.DateTime, issString(r["begin"]), moscow)
		if err != nil {
			return nil, fmt.Errorf("moex %s: a bar from %s", in.Code, r["begin"])
		}
		if days {
			at = time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, moscow).Add(in.Opens)
		}
		b := Bar{T: at.UnixMilli(), O: number(r["open"]), H: number(r["high"]), L: number(r["low"]), C: number(r["close"]), V: number(r["volume"])}
		if b.O > 0 {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return out, nil
}

// grouping is how bars of interval are made of ISS's: none for its own
// sizes; minutes and hours of its shorter ones (5 of 1 minute, 3 of 10, 4
// hours of hours), days, weeks and months more than one of single ones.
func (m MOEX) grouping(interval string) (grouping, bool, error) {
	if _, ok := moexIntervals[interval]; ok {
		return grouping{}, false, nil
	}
	if g, ok := calendarGrouping(interval, moscow); ok {
		return g, true, nil
	}
	return groupingOf(interval, moexNatives, moscow)
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first, 500 to a request.
func (m MOEX) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := m.market(symbol)
	if err != nil {
		return nil, err
	}
	g, grouped, err := m.grouping(interval)
	if err != nil {
		return nil, err
	}
	if grouped {
		return g.klines(ctx, m, symbol, end, limit, 5000)
	}
	var out []Bar
	for len(out) < limit {
		got, err := m.candles(ctx, in, interval, end)
		if err != nil {
			return nil, err
		}
		out = append(got, out...)
		if len(got) < 500 {
			break
		}
		end = got[0].T - 1000 // ISS's till is to the second
	}
	return out[max(len(out)-limit, 0):], nil
}

func (m MOEX) pace(now time.Time) time.Duration {
	every := cmp.Or(m.Every, 20*time.Second)
	if moexTrading(now) {
		return every
	}
	return 6 * every
}

// Stream asks for the two newest bars every Every while MOEX trades, every
// two minutes otherwise, as ISS has no stream without a subscription.
func (m MOEX) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := m.market(symbol)
	if err != nil {
		return err
	}
	g, grouped, err := m.grouping(interval)
	if err != nil {
		return err
	}
	if grouped {
		return g.stream(ctx, m, symbol, fn)
	}
	var delay pollDelay
	for {
		got, err := m.candles(ctx, in, interval, 0)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, b := range got[max(len(got)-2, 0):] {
			fn(b, false, now.UnixMilli())
		}
		if err := delay.wait(ctx, m.pace(now)); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names with their English names and price
// steps as ISS has them, the shares' in one request; an index keeps its
// own name. One ISS does not know fails them all.
func (m MOEX) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	var shares []string
	for _, n := range names {
		in, err := m.market(n)
		if err != nil {
			return nil, err
		}
		if in.Index {
			out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
		} else {
			shares = append(shares, in.Ticker)
		}
	}
	if len(shares) == 0 {
		return out, nil
	}
	t, err := m.tables(ctx, moexStock("").moexPath()+".json", url.Values{"securities": {strings.Join(shares, ",")},
		"iss.only": {"securities"}, "securities.columns": {"SECID,LATNAME,MINSTEP"}})
	if err != nil {
		return nil, err
	}
	for _, r := range t["securities"].rows() {
		in := moexStock(issString(r["SECID"]))
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: cmp.Or(number(r["MINSTEP"]), in.Tick), Desc: issString(r["LATNAME"])})
	}
	if len(out) < len(names) {
		return nil, fmt.Errorf("moex: no share among %v", shares)
	}
	return out, nil
}

// Quotes are the last prices of ids, each moving from the day before's
// official close, and what each traded today in roubles: the shares in one
// request, the indices in another.
func (m MOEX) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var shares, indices []string
	for _, id := range ids {
		if in, err := m.market(id); err == nil && in.Index {
			indices = append(indices, in.Ticker)
		} else if err == nil {
			shares = append(shares, in.Ticker)
		}
	}
	var out []Ticker
	var failed error
	if len(shares) > 0 {
		t, err := m.tables(ctx, moexStock("").moexPath()+".json", url.Values{"securities": {strings.Join(shares, ",")},
			"iss.only": {"securities,marketdata"}, "securities.columns": {"SECID,PREVLEGALCLOSEPRICE,PREVPRICE"},
			"marketdata.columns": {"SECID,LAST,VALTODAY"}})
		if err != nil {
			failed = err
		}
		prev := map[string]float64{}
		for _, r := range t["securities"].rows() {
			prev[issString(r["SECID"])] = cmp.Or(number(r["PREVLEGALCLOSEPRICE"]), number(r["PREVPRICE"]))
		}
		for _, r := range t["marketdata"].rows() {
			code := issString(r["SECID"])
			if last := cmp.Or(number(r["LAST"]), prev[code]); last > 0 {
				out = append(out, Ticker{Symbol: "MOEX:" + code, Open: prev[code], Last: last, QuoteVolume: number(r["VALTODAY"])})
			}
		}
	}
	if len(indices) > 0 {
		t, err := m.tables(ctx, moexIndex("", "", "").moexPath()+".json", url.Values{"securities": {strings.Join(indices, ",")},
			"iss.only": {"marketdata"}, "marketdata.columns": {"SECID,CURRENTVALUE,PREV_DAY_CLOSE,VALTODAY"}})
		if err != nil {
			failed = err
		}
		seen := map[string]bool{}
		for _, r := range t["marketdata"].rows() {
			code := issString(r["SECID"])
			if last := number(r["CURRENTVALUE"]); last > 0 && !seen[code] {
				seen[code] = true
				out = append(out, Ticker{Symbol: "MOEX:" + code, Open: number(r["PREV_DAY_CLOSE"]), Last: last, QuoteVolume: number(r["VALTODAY"])})
			}
		}
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
}

// Watch passes on the prices of symbols as often as Stream asks, until ctx
// ends or no price comes.
func (m MOEX) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := m.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		if err := delay.wait(ctx, m.pace(time.Now())); err != nil {
			return err
		}
	}
}

const moexListPath = "/engines/stock/markets/shares/boards/TQBR/securities.json?iss.meta=off&iss.only=securities&securities.columns=SECID,LATNAME,MINSTEP,STATUS"

// MOEXList downloads ISS's list of the TQBR board's shares, about 500, for
// ParseMOEXList.
func MOEXList(ctx context.Context, c *http.Client) ([]byte, error) {
	body, err := get(ctx, c, moexBase+moexListPath)
	if err != nil {
		return nil, fmt.Errorf("moex list: %w", err)
	}
	if _, err := ParseMOEXList(body); err != nil {
		return nil, fmt.Errorf("moex list: %w", err)
	}
	return body, nil
}

// ParseMOEXList reads ISS's list into the shares trading (STATUS A) as
// OpenBar names them (MOEX:SBER), with their English names and price steps.
func ParseMOEXList(data []byte) ([]Instrument, error) {
	var r map[string]issTable
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("not ISS's list of shares: %w", err)
	}
	var out []Instrument
	for _, row := range r["securities"].rows() {
		code := issString(row["SECID"])
		if !moexCode(code) || issString(row["STATUS"]) != "A" {
			continue
		}
		in := moexStock(code)
		in.Name, in.Tick = issString(row["LATNAME"]), cmp.Or(number(row["MINSTEP"]), in.Tick)
		out = append(out, in)
	}
	if len(out) == 0 {
		return nil, errors.New("no shares in ISS's list")
	}
	return out, nil
}
