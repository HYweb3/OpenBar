package market

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PSX reads the Pakistan Stock Exchange's own Data Portal, dps.psx.com.pk
// (#159): no key, its shares' and indices' days back ten years in one page
// (/historical) and the trades of the last session (/timeseries/int), so
// minutes and hours reach back that one session only. The trades come in
// batches every five or six minutes (measured 2026-12-21: 09:34:40, then
// 09:40:28), so OpenBar has them 5 minutes late. Since 2026-09-24 its
// data answers 403 unless asked with the X-Req-Id its pages carry
// (window.__ps._k), which changes every few minutes.
//
// OpenBar names its markets PSX:HBL, PSX:KSE100, as TradingView does. They
// trade Monday to Thursday from 9:30 to 15:30 in Karachi, on Friday from
// 9:15 to 12:00 and from 14:30 to 16:30, after the prayers; the trades of
// the post-close session after it, at the close, count in the last bar.
// Holidays are not known: on one, the last session's trades stand.
type PSX struct {
	HTTP  *http.Client
	Base  string        // the portal, "" for PSX's; for the tests
	Every time.Duration // how often Stream and Watch ask while PSX trades; 0, 30 seconds
}

var _ Feed = PSX{}

const psxBase = "https://dps.psx.com.pk"

var karachi = zone("Asia/Karachi", 5)

func (p PSX) base() string { return cmp.Or(p.Base, psxBase) }

// psxStock is a share or a fund of the PSX. Its prices step by a paisa.
func psxStock(code string) Instrument {
	return Instrument{ID: "PSX:" + code, Code: code, Ticker: code, Tick: 0.01, Loc: karachi, Opens: hm(9, 15),
		Delay: 5 * time.Minute, Currency: "PKR", Venue: "巴基斯坦证券交易所"}
}

func psxIndex(code, name, alias string) Instrument {
	in := psxStock(code)
	in.Name, in.Alias, in.Pinyin, in.Index = name, alias, "ba ji si tan", true
	return in
}

// psxCode is whether code can be a PSX symbol: capitals and digits (786,
// HBL, JSKSE100ETF).
func psxCode(code string) bool {
	return code != "" && len(code) <= 12 && !strings.ContainsFunc(code, func(r rune) bool { return r > 0x7f || !isAlnumUpper(byte(r)) })
}

// IsPSX is whether OpenBar's name for a market is the PSX's.
func IsPSX(id string) bool { return strings.HasPrefix(id, "PSX:") }

// psxSessions are the parts of the PSX's trading day on wd, on Karachi's
// clock; none at the weekend.
func psxSessions(wd time.Weekday) []session {
	switch wd {
	case time.Saturday, time.Sunday:
		return nil
	case time.Friday:
		return []session{{hm(9, 15), hm(12, 0)}, {hm(14, 30), hm(16, 30)}}
	}
	return []session{{hm(9, 30), hm(15, 30)}}
}

// psxTrading is whether the PSX trades at t, or has just: from 5 minutes
// before a part of the day to 20 after, the post-close session's.
func psxTrading(t time.Time) bool {
	n := t.In(karachi)
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, karachi))
	return slices.ContainsFunc(psxSessions(n.Weekday()), func(s session) bool {
		return tod >= s.open-5*time.Minute && tod < s.close+20*time.Minute
	})
}

// psxKeys are the X-Req-Id the portal's pages last carried, by portal.
var psxKeys = struct {
	sync.Mutex
	byBase map[string]string
}{byBase: map[string]string{}}

var psxKeyRe = regexp.MustCompile(`window\.__ps\s*=\s*\{[^<]*?"_k"\s*:\s*"([^"]+)"`)

// key is the X-Req-Id to ask the portal's data with: the one its page last
// carried, or with fresh, the one it carries now.
func (p PSX) key(ctx context.Context, fresh bool) (string, error) {
	psxKeys.Lock()
	k := psxKeys.byBase[p.base()]
	psxKeys.Unlock()
	if k != "" && !fresh {
		return k, nil
	}
	page, err := get(ctx, p.HTTP, p.base()+"/")
	if err != nil {
		return "", fmt.Errorf("psx: %w", err)
	}
	m := psxKeyRe.FindSubmatch(page)
	if m == nil {
		return "", errors.New("psx: the data portal's page carries no key (window.__ps._k)")
	}
	psxKeys.Lock()
	psxKeys.byBase[p.base()] = string(m[1])
	psxKeys.Unlock()
	return string(m[1]), nil
}

// ask asks the portal for path, as its own pages do, POSTing form when it
// is not nil; a 403 asks once more with the key the page carries now.
func (p PSX) ask(ctx context.Context, path string, form url.Values) ([]byte, error) {
	for fresh := false; ; fresh = true {
		k, err := p.key(ctx, fresh)
		if err != nil {
			return nil, err
		}
		method, body := http.MethodGet, ""
		if form != nil {
			method, body = http.MethodPost, form.Encode()
		}
		req, err := http.NewRequestWithContext(ctx, method, p.base()+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("X-Req-Id", k)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		got, err := send(p.HTTP, req)
		var se *StatusError
		if !fresh && errors.As(err, &se) && se.Code == http.StatusForbidden {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("psx %s: %w", path, err)
		}
		return got, nil
	}
}

func (p PSX) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsPSX(symbol) {
		return Instrument{}, fmt.Errorf("psx: no market %q", symbol)
	}
	return in, nil
}

var (
	psxRowRe  = regexp.MustCompile(`<tr><td data-order="(\d+)">[^<]*</td>((?:<td[^>]*>[^<]*</td>){5})</tr>`)
	psxCellRe = regexp.MustCompile(`<td[^>]*>([^<]*)</td>`)
)

// days are in's days, oldest first, from the table /historical answers
// with, newest first: date, open, high, low, close and volume. A day opens
// at in.Opens.
func (p PSX) days(ctx context.Context, in Instrument) ([]Bar, error) {
	page, err := p.ask(ctx, "/historical", url.Values{"symbol": {in.Ticker}})
	if err != nil {
		return nil, err
	}
	return in.psxDays(page)
}

func (in Instrument) psxDays(page []byte) ([]Bar, error) {
	if !bytes.Contains(page, []byte(`id="historicalTable"`)) {
		return nil, fmt.Errorf("psx %s: not the table of days: %.200s", in.Code, page)
	}
	var out []Bar
	for _, row := range psxRowRe.FindAllSubmatch(page, -1) {
		at, err := strconv.ParseInt(string(row[1]), 10, 64)
		if err != nil {
			continue
		}
		var v [5]float64
		cells := psxCellRe.FindAllSubmatch(row[2], -1)
		for i, c := range cells {
			if v[i], err = strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(string(c[1])), ",", ""), 64); err != nil {
				break
			}
		}
		if err != nil {
			continue
		}
		d := time.Unix(at, 0).In(karachi)
		t := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, karachi).Add(in.Opens)
		out = append(out, Bar{T: t.UnixMilli(), O: v[0], H: v[1], L: v[2], C: v[3], V: v[4]})
	}
	slices.SortFunc(out, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return slices.CompactFunc(out, func(a, b Bar) bool { return a.T == b.T }), nil
}

// A psxTrade is one of the last session's trades: Unix seconds, price,
// shares.
type psxTrade struct {
	t    int64
	p, v float64
}

// trades are the last session's trades of in, oldest first.
func (p PSX) trades(ctx context.Context, in Instrument) ([]psxTrade, error) {
	body, err := p.ask(ctx, "/timeseries/int/"+url.PathEscape(in.Ticker), nil)
	if err != nil {
		return nil, err
	}
	return parsePSXTrades(body)
}

func parsePSXTrades(body []byte) ([]psxTrade, error) {
	var r struct {
		Status  int          `json:"status"`
		Message string       `json:"message"`
		Data    [][3]float64 `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("psx trades: %w", err)
	}
	if r.Status != 1 {
		return nil, fmt.Errorf("psx trades: %s", cmp.Or(r.Message, "status "+strconv.Itoa(r.Status)))
	}
	out := make([]psxTrade, 0, len(r.Data))
	for _, d := range r.Data {
		if d[1] > 0 {
			out = append(out, psxTrade{t: int64(d[0]), p: d[1], v: d[2]})
		}
	}
	slices.SortStableFunc(out, func(a, b psxTrade) int { return cmp.Compare(a.t, b.t) })
	return out, nil
}

// psxBars are trades in bars of iv: minutes and hours from the open of
// each part of their day (Friday's hour from 11:15 the three quarters to
// noon), a trade before the day's first in its first and one after its
// last part in its last; a day's from its open on the Karachi clock.
func psxBars(trades []psxTrade, iv Interval, opens time.Duration) []Bar {
	var out []Bar
	var key int64
	for _, tr := range trades {
		k := psxBucket(tr.t*1000, iv, opens)
		if len(out) > 0 && k == key {
			b := &out[len(out)-1]
			b.H, b.L, b.C, b.V = max(b.H, tr.p), min(b.L, tr.p), tr.p, b.V+tr.v
			continue
		}
		key = k
		out = append(out, Bar{T: k, O: tr.p, H: tr.p, L: tr.p, C: tr.p, V: tr.v})
	}
	return out
}

func psxBucket(t int64, iv Interval, opens time.Duration) int64 {
	d := time.UnixMilli(t).In(karachi)
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, karachi)
	if !iv.Intraday() {
		return day.Add(opens).UnixMilli()
	}
	step := time.Duration(iv.Ms()) * time.Millisecond
	var starts []time.Duration
	for _, s := range psxSessions(d.Weekday()) {
		for at := s.open; at < s.close; at += step {
			starts = append(starts, at)
		}
	}
	if len(starts) == 0 { // a trade at the weekend: its own clock's bucket
		return iv.bucket(t, karachi, false)
	}
	i, _ := slices.BinarySearch(starts, d.Sub(day)+1) // after the last start at or before it
	return day.Add(starts[max(i-1, 0)]).UnixMilli()
}

// psxGrouping is how days make the longer bars of iv: weeks and months, and
// days more than one, counted on weekdays.
func psxGrouping(iv Interval) (grouping, bool) {
	if iv.Intraday() || iv == (Interval{1, 'd'}) {
		return grouping{}, false
	}
	n := iv.N * map[byte]int{'d': 1, 'w': 5, 'M': 23}[iv.Unit]
	return grouping{iv: iv, base: "1d", n: n, loc: karachi, shift: 12 * 3_600_000, weekdays: true}, true
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first: days, weeks and months from the whole history of
// days, minutes and hours of the last session from its trades.
func (p PSX) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := p.market(symbol)
	if err != nil {
		return nil, err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return nil, fmt.Errorf("psx: no bars of %q", interval)
	}
	var bars []Bar
	if iv.Intraday() {
		trades, err := p.trades(ctx, in)
		if err != nil {
			return nil, err
		}
		bars = psxBars(trades, iv, in.Opens)
	} else {
		if bars, err = p.days(ctx, in); err != nil {
			return nil, err
		}
		if g, ok := psxGrouping(iv); ok {
			bars = g.group(bars)
		}
	}
	if end > 0 {
		bars = bars[:upTo(bars, end)]
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// upTo is how many of bars open at or before t.
func upTo(bars []Bar, t int64) int {
	i, _ := slices.BinarySearchFunc(bars, t+1, func(b Bar, t int64) int { return cmp.Compare(b.T, t) })
	return i
}

func (p PSX) pace(now time.Time) time.Duration {
	every := cmp.Or(p.Every, 30*time.Second)
	if psxTrading(now) {
		return every
	}
	return 4 * every
}

// Stream asks for the last session's trades every half minute while the
// PSX trades, every two minutes otherwise, and passes on the two newest
// bars of them: the day's own too, sparing /historical's ten years a
// request. Weeks and months are its days grouped.
func (p PSX) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := p.market(symbol)
	if err != nil {
		return err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("psx: no bars of %q", interval)
	}
	if g, ok := psxGrouping(iv); ok {
		return g.stream(ctx, p, symbol, fn)
	}
	var delay pollDelay
	for {
		trades, err := p.trades(ctx, in)
		if err != nil {
			return err
		}
		bars := psxBars(trades, iv, in.Opens)
		now := time.Now()
		for _, b := range bars[max(len(bars)-2, 0):] {
			fn(b, false, now.UnixMilli())
		}
		if err := delay.wait(ctx, p.pace(now)); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names as OpenBar lists them, asking nothing;
// a share's name comes from the list of shares (PSXList).
func (p PSX) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, err := p.market(n)
		if err != nil {
			return nil, err
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Quotes are the last prices of ids, each moving from the close before,
// from its last session's trades and its closes, two requests each.
func (p PSX) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	return p.quotes(ctx, ids, map[string]psxCloses{})
}

// psxCloses are a market's last two closes, /timeseries/eod's: the last
// day's, dated on Karachi's clock, and the one before; asked for the
// session of the day after.
type psxCloses struct {
	day, after string
	last, prev float64
}

func psxDay(sec int64) string { return time.Unix(sec, 0).In(karachi).Format(time.DateOnly) }

// quotes are ids' quotes, their closes taken from closes and asked again
// for a session of another day, then kept there.
func (p PSX) quotes(ctx context.Context, ids []string, closes map[string]psxCloses) ([]Ticker, error) {
	var out []Ticker
	var failed error
	for _, id := range ids {
		in, err := p.market(id)
		if err != nil {
			continue
		}
		trades, err := p.trades(ctx, in)
		if err != nil {
			failed = err
			continue
		}
		session := ""
		if n := len(trades); n > 0 {
			session = psxDay(trades[n-1].t)
		}
		c, ok := closes[id]
		if !ok || c.after != session {
			body, err := p.ask(ctx, "/timeseries/eod/"+url.PathEscape(in.Ticker), nil)
			if err == nil {
				c, err = parsePSXCloses(body)
			}
			if err != nil {
				failed = fmt.Errorf("psx %s: %w", in.Code, err)
				continue
			}
			c.after = session
			closes[id] = c
		}
		out = append(out, psxQuote(id, trades, c))
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
}

// parsePSXCloses reads /timeseries/eod's rows of Unix seconds, close,
// volume and open, newest first.
func parsePSXCloses(eod []byte) (psxCloses, error) {
	var r struct {
		Data [][]float64 `json:"data"`
	}
	if err := json.Unmarshal(eod, &r); err != nil || len(r.Data) == 0 || len(r.Data[0]) < 2 {
		return psxCloses{}, fmt.Errorf("no days: %.200s", eod)
	}
	slices.SortFunc(r.Data, func(a, b []float64) int { return cmp.Compare(b[0], a[0]) })
	c := psxCloses{day: psxDay(int64(r.Data[0][0])), last: r.Data[0][1], prev: r.Data[0][1]}
	if len(r.Data) > 1 && len(r.Data[1]) > 1 {
		c.prev = r.Data[1][1]
	}
	return c, nil
}

// psxQuote is a market's last price and its move from the close before the
// session: the day before's once the session is among the closes, the
// last close's while it is not.
func psxQuote(id string, trades []psxTrade, c psxCloses) Ticker {
	t := Ticker{Symbol: id, Open: c.prev, Last: c.last}
	if n := len(trades); n > 0 {
		t.Last = trades[n-1].p
		if psxDay(trades[n-1].t) != c.day {
			t.Open = c.last
		}
	}
	for _, tr := range trades {
		t.QuoteVolume += tr.p * tr.v
	}
	return t
}

// Watch passes on the prices of symbols as often as Stream asks, until ctx
// ends or no price comes. Each market's closes are asked once a session.
func (p PSX) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	closes := map[string]psxCloses{}
	var delay pollDelay
	for {
		got, err := p.quotes(ctx, symbols, closes)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		if err := delay.wait(ctx, p.pace(time.Now())); err != nil {
			return err
		}
	}
}

// PSXList downloads the portal's list of what the PSX lists, for
// ParsePSXList.
func PSXList(ctx context.Context, c *http.Client) ([]byte, error) {
	body, err := PSX{HTTP: c}.ask(ctx, "/symbols", nil)
	if err != nil {
		return nil, fmt.Errorf("psx list: %w", err)
	}
	if _, err := ParsePSXList(body); err != nil {
		return nil, fmt.Errorf("psx list: %w", err)
	}
	return body, nil
}

// ParsePSXList reads the portal's list into the shares and funds as OpenBar
// names them (PSX:HBL), with the companies' names; the bonds and bills
// (isDebt) are left out.
func ParsePSXList(data []byte) ([]Instrument, error) {
	var rows []struct {
		Symbol string `json:"symbol"`
		Name   string `json:"name"`
		IsDebt bool   `json:"isDebt"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("not the PSX's list: %w", err)
	}
	var out []Instrument
	for _, r := range rows {
		code := strings.TrimSpace(r.Symbol)
		if r.IsDebt || !psxCode(code) {
			continue
		}
		in := psxStock(code)
		in.Name = strings.TrimSpace(r.Name)
		out = append(out, in)
	}
	if len(out) == 0 {
		return nil, errors.New("no shares in the PSX's list")
	}
	return out, nil
}
