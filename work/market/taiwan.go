package market

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Taiwan reads the shares and funds of the Taiwan Stock Exchange (TWSE:2330)
// and the Taipei Exchange (TPEX:6488), and the TAIEX (TWSE:TAIEX). Their
// history is Yahoo's (2330.TW, 6488.TWO), whose newest minutes come about
// twenty minutes late. Their prices are the exchanges' own, from the site they
// show them on (mis.twse.com.tw), seconds late: the newest bars are made of
// those, until Yahoo has them. That site has no published interface, and may
// change or turn away who asks too often.
//
// Volumes are in shares. The exchanges' are in lots of a thousand, without the
// odd lots; Yahoo's minutes lack the closing auction's.
//
// After hgfs7273-pixel's Android port of OpenBar (MIT).
type Taiwan struct {
	Yahoo
	MIS   string        // the exchanges' quotes, "" for theirs; for the tests
	Days  string        // the TAIEX's days by month, "" for the exchange's; for the tests
	Every time.Duration // how often Stream and Watch ask while Taiwan trades; 0, 5 seconds
}

var _ Feed = Taiwan{}

const (
	twMIS = "https://mis.twse.com.tw/stock/api/getStockInfo.jsp"
	// twBatch is how many markets a request for quotes asks for.
	twBatch = 50
	// twHistory is how many of the bars while Stream asks the exchanges it
	// asks Yahoo once.
	twHistory = 6
	// twPage is how many of Yahoo's newest bars that brings: its delay's
	// minutes, and some more.
	twPage   = 60
	twMonths = "https://www.twse.com.tw/rwd/zh/TAIEX/MI_5MINS_HIST"
	// twTail is how many of the TAIEX's newest days are looked over for ones
	// Yahoo lacks.
	twTail = 10
	// twAgain is when a month that may have changed is asked for again.
	twAgain = 10 * time.Minute
)

var taipei = zone("Asia/Taipei", 8)

// twStock is a share or a fund. A price steps by a cent to five dollars, the
// higher the more; two decimals show them all.
func twStock(ex, code string) Instrument {
	in := Instrument{ID: ex + ":" + code, Code: code, Ticker: code + ".TW", Tick: 0.01, Loc: taipei, Opens: hm(9, 0), Closes: hm(13, 30),
		Currency: "TWD", Venue: "台湾证券交易所"}
	if ex == "TPEX" {
		in.Ticker, in.Venue = code+".TWO", "台湾柜买中心"
	}
	return in
}

func twIndex(code, ticker, name, alias string) Instrument {
	in := twStock("TWSE", code)
	in.Ticker, in.Name, in.Alias, in.Pinyin, in.Index = ticker, name, alias, "tai wan jia quan", true
	return in
}

// IsTaiwan is whether OpenBar's name for a market is one of Taiwan's two
// exchanges'.
func IsTaiwan(id string) bool {
	return strings.HasPrefix(id, "TWSE:") || strings.HasPrefix(id, "TPEX:")
}

// twCode is whether code can be a Taiwan share's or fund's: 2330, 0050,
// 00631L.
func twCode(code string) bool {
	return len(code) >= 4 && len(code) <= 6 && digits(code[:4], 4) &&
		!strings.ContainsFunc(code[4:], func(r rune) bool { return (r < '0' || r > '9') && (r < 'A' || r > 'Z') })
}

// twTrading is whether Taiwan trades at t. Holidays are not known: on one, the
// last prices stand.
func twTrading(t time.Time) bool {
	n := t.In(taipei)
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, taipei))
	return n.Weekday() != time.Saturday && n.Weekday() != time.Sunday && tod >= hm(8, 55) && tod < hm(13, 35)
}

func (t Taiwan) pace() time.Duration {
	every := cmp.Or(t.Every, 5*time.Second)
	if !twTrading(time.Now()) {
		return 12 * every
	}
	return every
}

// twQuote is a market's day so far on its exchange.
type twQuote struct {
	at                     time.Time // when it last traded
	last, prev             float64
	open, high, low, total float64 // 0 before the day's first trade; total in shares, 0 for an index
}

// quotes are ids' as the exchanges have them, without those they do not know.
func (t Taiwan) quotes(ctx context.Context, ids []string) (map[string]twQuote, error) {
	out := map[string]twQuote{}
	for chunk := range slices.Chunk(ids, twBatch) {
		byChannel := map[string]Instrument{}
		var channels []string
		for _, id := range chunk {
			in, ok := InstrumentOf(id)
			if !ok || !IsTaiwan(id) {
				continue
			}
			ch := "tse_" + in.Code + ".tw"
			switch {
			case in.Index:
				ch = "tse_t00.tw"
			case strings.HasPrefix(id, "TPEX:"):
				ch = "otc_" + in.Code + ".tw"
			}
			byChannel[ch], channels = in, append(channels, ch)
		}
		if len(channels) == 0 {
			continue
		}
		body, err := get(ctx, t.HTTP, cmp.Or(t.MIS, twMIS)+"?json=1&delay=0&ex_ch="+url.QueryEscape(strings.Join(channels, "|")))
		if err != nil {
			return nil, fmt.Errorf("taiwan: %w", err)
		}
		var r struct {
			MsgArray []struct {
				Ex, Ch, D, T, Z, Y, O, H, L, V, B string
				Trade                             struct{ Z, T string }
			}
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, fmt.Errorf("taiwan: no quotes: %.200s", body)
		}
		for _, m := range r.MsgArray {
			in, ok := byChannel[m.Ex+"_"+m.Ch]
			if !ok {
				continue
			}
			q := twQuote{last: twNum(m.Z), prev: twNum(m.Y), open: twNum(m.O), high: twNum(m.H), low: twNum(m.L)}
			if !in.Index {
				q.total = twNum(m.V) * 1000
			}
			clock := m.T
			if q.last == 0 { // nothing traded in the last few seconds: the trade before
				q.last, clock = twNum(m.Trade.Z), cmp.Or(m.Trade.T, m.T)
			}
			if q.last == 0 && q.open > 0 {
				first, _, _ := strings.Cut(m.B, "_")
				q.last = twNum(first)
			}
			if q.last == 0 { // not traded today
				q.last = q.prev
			}
			at, err := time.ParseInLocation("20060102 15:04:05", m.D+" "+clock, taipei)
			if err != nil || q.last == 0 {
				continue
			}
			q.at = at
			out[in.ID] = q
		}
	}
	return out, nil
}

// twNum is s as a number, 0 for the "-" the exchanges write for none.
func twNum(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// Quotes are the last prices of ids, moving from yesterday's close, with what
// traded today in Taiwan dollars. Where the exchanges do not answer, they are
// Yahoo's.
func (t Taiwan) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	got, err := t.quotes(ctx, ids)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return t.Yahoo.Quotes(ctx, ids)
	}
	var out []Ticker
	for _, id := range ids {
		if q, ok := got[id]; ok {
			out = append(out, Ticker{Symbol: id, Open: cmp.Or(q.prev, q.last), Last: q.last, QuoteVolume: q.last * q.total})
		}
	}
	return out, nil
}

func (t Taiwan) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := t.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, tk := range got {
			fn(tk)
		}
		if err := delay.wait(ctx, t.pace()); err != nil {
			return err
		}
	}
}

// Symbols names the markets as Taiwan does, without asking: the shares' own
// names come from the exchanges' lists (TaiwanList).
func (t Taiwan) Symbols(_ context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, ok := InstrumentOf(n)
		if !ok || !IsTaiwan(n) {
			return nil, fmt.Errorf("taiwan: no market %q", n)
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Klines are Yahoo's, with the TAIEX's days it lacks. Weeks and months are
// made of days, as Stream makes them.
func (t Taiwan) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, ok := InstrumentOf(symbol)
	if g, cal := in.grouping(interval); ok && cal {
		return g.klines(ctx, t, symbol, end, limit, 5000)
	}
	bars, err := t.Yahoo.Klines(ctx, symbol, interval, end, limit)
	if err != nil || !in.Index || interval != "1d" || len(bars) == 0 {
		return bars, err
	}
	to := time.Now()
	if end > 0 {
		to = time.UnixMilli(end)
	}
	bars = t.withLacking(ctx, bars, to)
	return bars[max(len(bars)-limit, 0):], nil
}

// withLacking adds the TAIEX's days before to's that Yahoo has no prices for,
// as it had none for 2026-12-28 the day after, to its newest bars. They are
// the exchange's own, without a volume; where it does not answer they stay
// missing.
func (t Taiwan) withLacking(ctx context.Context, bars []Bar, to time.Time) []Bar {
	date := func(ms int64) string { return time.UnixMilli(ms).In(taipei).Format(time.DateOnly) }
	tail := bars[max(len(bars)-twTail, 0):]
	have := map[string]bool{}
	for _, b := range tail {
		have[date(b.T)] = true
	}
	today := date(to.UnixMilli())
	for d := time.UnixMilli(tail[0].T).In(taipei); date(d.UnixMilli()) < today; d = d.AddDate(0, 0, 1) {
		key := date(d.UnixMilli())
		if have[key] || d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		for _, b := range t.month(ctx, d) {
			if date(b.T) == key {
				bars = append(bars, b)
			}
		}
	}
	slices.SortFunc(bars, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return bars
}

// twMonth is a month of the TAIEX's days as the exchange had them at at.
type twMonth struct {
	at   time.Time
	bars []Bar
}

var twMonthsKept sync.Map // twMonth by address: every chart asks for the same few

// month is the TAIEX's days in d's month, nil when the exchange does not say.
func (t Taiwan) month(ctx context.Context, d time.Time) []Bar {
	first := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, taipei)
	u := cmp.Or(t.Days, twMonths) + "?response=json&date=" + first.Format("20060102")
	if v, ok := twMonthsKept.Load(u); ok {
		m := v.(twMonth)
		if time.Since(m.at) < twAgain || len(m.bars) > 0 && m.at.After(first.AddDate(0, 1, 0)) {
			return m.bars
		}
	}
	// The chart waits for this: not for long.
	asking, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := get(asking, t.HTTP, u)
	if ctx.Err() != nil {
		return nil
	}
	var r struct{ Data [][]string }
	if err == nil {
		json.Unmarshal(body, &r) // anything else has no days
	}
	m := twMonth{at: time.Now()}
	for _, row := range r.Data {
		if len(row) < 5 {
			continue
		}
		var y, mon, day int // the years count from 1911: 115/12/28
		if n, _ := fmt.Sscanf(row[0], "%d/%d/%d", &y, &mon, &day); n != 3 {
			continue
		}
		num := func(i int) float64 { return twNum(strings.ReplaceAll(row[i], ",", "")) }
		b := Bar{T: time.Date(y+1911, time.Month(mon), day, 9, 0, 0, 0, taipei).UnixMilli(), O: num(1), H: num(2), L: num(3), C: num(4)}
		if b.O > 0 && b.H > 0 && b.L > 0 && b.C > 0 {
			m.bars = append(m.bars, b)
		}
	}
	twMonthsKept.Store(u, m)
	return m.bars
}

// Stream follows a market's bars: Yahoo's as it has them, and since its last,
// ones made of the exchange's prices as they are seen here.
func (t Taiwan) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsTaiwan(symbol) {
		return fmt.Errorf("taiwan: no market %q", symbol)
	}
	if g, ok := in.grouping(interval); ok {
		return g.stream(ctx, t, symbol, fn)
	}
	p, ok := t.plan(in, interval)
	if !ok {
		return fmt.Errorf("taiwan: no %s bars", interval)
	}
	live := twBars{in: in, size: p.size()}
	var sent int64 // the newest of Yahoo's bars passed on
	var delay pollDelay
	for n := 0; ; n++ {
		now := time.Now()
		var failed error
		if n%twHistory == 0 {
			var past []Bar
			if past, failed = t.Klines(ctx, symbol, interval, now.Add(time.Minute).UnixMilli(), twPage); failed == nil {
				live.trust(past)
				if sent == 0 && len(past) > 2 {
					past = past[len(past)-2:] // the chart has those before
				}
				for _, b := range past {
					if b.T >= sent {
						fn(live.over(b), false, now.UnixMilli())
						sent = b.T
					}
				}
			}
		}
		got, err := t.quotes(ctx, []string{symbol})
		if q, ok := got[symbol]; ok && q.open > 0 {
			for _, b := range live.take(q) {
				fn(b, false, now.UnixMilli())
			}
		} else if err != nil && (n == 0 && failed != nil || ctx.Err() != nil) {
			return errors.Join(err, failed)
		}
		if err := delay.wait(ctx, t.pace()); err != nil {
			return err
		}
	}
}

// twBars are the bars made here of an exchange's prices, of size ms: those
// Yahoo does not have yet, oldest first.
type twBars struct {
	in      Instrument
	size    int64
	bars    []Bar
	last    Bar     // Yahoo's newest, which more may trade in
	day     string  // of the last price
	total   float64 // that traded by then
	started bool
}

func (l *twBars) daily() bool { return l.size >= 86_400_000 }

// trust drops the bars made here that Yahoo has whole.
func (l *twBars) trust(past []Bar) {
	if len(past) == 0 {
		return
	}
	l.last = past[len(past)-1]
	l.bars = slices.DeleteFunc(l.bars, func(b Bar) bool { return b.T < l.last.T })
}

// over is Yahoo's bar b with what was seen here since in it.
func (l *twBars) over(b Bar) Bar {
	if len(l.bars) > 0 && l.bars[0].T == b.T {
		s := l.bars[0]
		b.H, b.L, b.C, b.V = max(b.H, s.H), min(b.L, s.L), s.C, max(b.V, s.V)
	}
	return b
}

// take adds the price q, and returns the bar it is in.
func (l *twBars) take(q twQuote) []Bar {
	day := q.at.Format("20060102")
	if l.daily() {
		return l.takeDay(q)
	}
	if day != l.day {
		l.day, l.started = day, false
	}
	// What traded before the first price seen is in no bar known here.
	traded := 0.0
	if l.started {
		traded = max(q.total-l.total, 0)
	}
	same := l.started && traded == 0 && len(l.bars) > 0 && l.bars[len(l.bars)-1].C == q.last
	l.total, l.started = q.total, true
	open := l.in.SessionStart(q.at.UnixMilli())
	// The closing auction's trade, at 13:30, is the last bar's.
	at := min(max(q.at.UnixMilli(), open), open+int64(l.in.Closes-l.in.Opens)/int64(time.Millisecond)-1)
	at = open + (at-open)/l.size*l.size
	if at < l.last.T || same {
		return nil
	}
	if n := len(l.bars); n == 0 || l.bars[n-1].T < at {
		b := Bar{T: at, O: q.last, H: q.last, L: q.last, C: q.last}
		if at == l.last.T {
			b = l.last
		}
		l.bars = append(l.bars, b)
	}
	b := &l.bars[len(l.bars)-1]
	b.H, b.L, b.C, b.V = max(b.H, q.last), min(b.L, q.last), q.last, b.V+traded
	return []Bar{*b}
}

// takeDay is the day's bar as the exchange has it.
func (l *twBars) takeDay(q twQuote) []Bar {
	open := l.in.SessionStart(q.at.UnixMilli())
	b := Bar{T: open, O: q.open, H: max(q.high, q.last), L: min(cmp.Or(q.low, q.last), q.last), C: q.last, V: q.total}
	if b.V == 0 && l.last.T == open {
		b.V = l.last.V
	}
	if open < l.last.T {
		return nil
	}
	l.bars = []Bar{b}
	return []Bar{b}
}

//go:embed taiwan_symbols.txt
var taiwanSymbols string

// TaiwanKnown are the shares and funds of the two lists on 2026-12-28, for
// when they do not come: the exchanges' servers turn away who asks often.
func TaiwanKnown() []Instrument {
	var out []Instrument
	for line := range strings.Lines(taiwanSymbols) {
		id, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		ex, code, _ := strings.Cut(id, ":")
		in := twStock(ex, code)
		in.Name, in.Alias = name, Simplified(name)
		out = append(out, in)
	}
	return out
}

// TaiwanList downloads the two exchanges' lists of what they trade, and keeps
// of them what ParseTaiwanList reads: five megabytes come, with every warrant.
func TaiwanList(ctx context.Context, c *http.Client) ([]byte, error) {
	var l twLists
	for _, of := range []struct {
		url string
		to  any
	}{
		{"https://openapi.twse.com.tw/v1/exchangeReport/STOCK_DAY_ALL", &l.TWSE},
		{"https://www.tpex.org.tw/openapi/v1/tpex_mainboard_daily_close_quotes", &l.TPEX},
	} {
		body, err := get(ctx, c, of.url)
		if err == nil {
			err = json.Unmarshal(body, of.to)
		}
		if err != nil {
			return nil, fmt.Errorf("taiwan's list: %w", err)
		}
	}
	l.TPEX = slices.DeleteFunc(l.TPEX, func(r tpexRow) bool { return twWarrant(r.SecuritiesCompanyCode) })
	data, err := json.Marshal(l)
	if err == nil {
		_, err = ParseTaiwanList(data)
	}
	return data, err
}

type (
	twseRow struct{ Code, Name string }
	tpexRow struct{ SecuritiesCompanyCode, CompanyName string }
	twLists struct {
		TWSE []twseRow
		TPEX []tpexRow
	}
)

// twWarrant is whether code is a warrant's: six digits from 7, as 700001.
func twWarrant(code string) bool { return len(code) == 6 && code[0] == '7' }

// ParseTaiwanList reads the shares and funds of the two lists by code, a code
// on both the Taiwan Stock Exchange's, without the warrants.
func ParseTaiwanList(data []byte) ([]Instrument, error) {
	var l twLists
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("not taiwan's lists: %w", err)
	}
	var out []Instrument
	seen := map[string]bool{}
	add := func(ex, code, name string) {
		code, name = strings.TrimSpace(code), strings.TrimSpace(name)
		if !twCode(code) || twWarrant(code) || name == "" || seen[code] {
			return
		}
		seen[code] = true
		in := twStock(ex, code)
		in.Name, in.Alias = name, Simplified(name)
		out = append(out, in)
	}
	for _, r := range l.TWSE {
		add("TWSE", r.Code, r.Name)
	}
	for _, r := range l.TPEX {
		add("TPEX", r.SecuritiesCompanyCode, r.CompanyName)
	}
	if len(out) == 0 {
		return nil, errors.New("no shares in taiwan's lists")
	}
	slices.SortFunc(out, func(a, b Instrument) int { return cmp.Compare(a.Code, b.Code) })
	return out, nil
}
