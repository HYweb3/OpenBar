package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// TwelveData reads markets from Twelve Data's REST API with the user's own
// API key (#136): the currency pairs, with deeper history than Yahoo's, and
// the markets Yahoo has late, as the key's plan has them: Europe's
// exchanges, Tokyo's, Seoul's and B3's. Without a key nothing asks it.
// https://twelvedata.com/docs
type TwelveData struct {
	HTTP  *http.Client
	Base  string        // "" for Twelve Data's own; the tests stand in for it
	Key   string        // the user's API key
	Every time.Duration // how often Stream asks for the newest bars; 0 for 15 seconds
}

var _ Feed = TwelveData{}

const twelveBase = "https://api.twelvedata.com"

var (
	ErrTwelveKey     = errors.New("Twelve Data 不认这个 API Key，到「设置 › 数据源」里检查一下")
	ErrTwelveCredits = errors.New("Twelve Data 的 API 额度用完了，等一会儿再看，或换更高的套餐")
	ErrTwelvePlan    = errors.New("你的 Twelve Data 套餐没有这个品种，换更高的套餐或关掉「优先用于外汇与延迟市场」")
)

// twelveMICs are the exchanges beyond Europe's whose markets Twelve Data
// has, by OpenBar's prefix.
var twelveMICs = map[string]string{"TSE": "XJPX", "KRX": "XKRX", "BMFBOVESPA": "BVMF"}

// TwelveSymbol is how Twelve Data names id: its symbol, and for a share its
// exchange's MIC (SAP, XETR; BT.A, XLON); a currency pair alone (EUR/USD).
// False for a market it is not asked for: the CME's futures, the indices,
// and the US, Indian and Chinese markets, which come as they trade already.
func TwelveSymbol(id string) (symbol, mic string, ok bool) {
	in, found := InstrumentOf(id)
	if !found || in.Future || in.Index {
		return "", "", false
	}
	if in.FX {
		pair := strings.TrimPrefix(id, "FX:")
		return pair[:3] + "/" + pair[3:], "", true
	}
	prefix, code, _ := strings.Cut(id, ":")
	if e, ok := euByPrefix(prefix); ok {
		return strings.ReplaceAll(code, "-", "."), e.mic, true
	}
	if mic := twelveMICs[prefix]; mic != "" {
		return code, mic, true
	}
	return "", "", false
}

// TwelveServes is whether Twelve Data, with a key, is asked for id's bars
// and prices: the currency pairs and the markets Yahoo has late.
func TwelveServes(id string) bool {
	_, _, ok := TwelveSymbol(id)
	return ok
}

// twelveIntervals are Twelve Data's bar sizes, by OpenBar's keys.
var twelveIntervals = map[string]string{
	"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "45m": "45min",
	"1h": "1h", "2h": "2h", "4h": "4h", "8h": "8h", "1d": "1day", "1w": "1week", "1M": "1month",
}

func (td TwelveData) base() string { return cmp.Or(td.Base, twelveBase) }

// call asks Twelve Data for path with q and the key, and reads its answer
// into out. Its errors come in the body, with the HTTP status 200 or their
// own: 401 a key it does not know, 403 a plan without the market, 429 the
// credits run out; 400 "No data is available" is no bars, not a failure.
func (td TwelveData) call(ctx context.Context, path string, q url.Values, out any) error {
	if strings.TrimSpace(td.Key) == "" {
		return ErrTwelveKey
	}
	q.Set("apikey", strings.TrimSpace(td.Key))
	c := td.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, td.base()+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("twelve data: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("twelve data: %w", err)
	}
	var status struct {
		Status  string `json:"status"`
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	json.Unmarshal(body, &status)
	code := status.Code
	if resp.StatusCode != http.StatusOK {
		code = cmp.Or(code, resp.StatusCode)
	}
	if status.Status == "error" || code != 0 {
		switch {
		case code == 401:
			return ErrTwelveKey
		case code == 403 || code == 404 && strings.Contains(status.Message, "plan"):
			return ErrTwelvePlan
		case code == 429:
			return ErrTwelveCredits
		case code == 400 && strings.Contains(status.Message, "No data"):
			return errTwelveNoData
		}
		return fmt.Errorf("twelve data %d: %s", code, cmp.Or(status.Message, resp.Status))
	}
	return json.Unmarshal(body, out)
}

var errTwelveNoData = errors.New("twelve data: no data")

// series asks /time_series for up to size bars of iv opening at or before
// end (Unix ms, 0 for now), oldest first.
func (td TwelveData) series(ctx context.Context, in Instrument, iv string, end int64, size int) ([]Bar, error) {
	sym, mic, ok := TwelveSymbol(in.ID)
	if !ok {
		return nil, fmt.Errorf("twelve data: no market %q", in.ID)
	}
	q := url.Values{"symbol": {sym}, "interval": {twelveIntervals[iv]}, "outputsize": {strconv.Itoa(min(max(size, 1), 5000))}, "timezone": {"UTC"}}
	if mic != "" {
		q.Set("mic_code", mic)
	}
	if end > 0 { // a second on, whether Twelve Data's end is inclusive or not
		q.Set("end_date", time.UnixMilli(end+1000).UTC().Format(time.DateTime))
	}
	var r struct {
		Values []struct {
			Datetime               string
			Open, High, Low, Close string
			Volume                 string
		} `json:"values"`
	}
	if err := td.call(ctx, "/time_series", q, &r); err != nil {
		if errors.Is(err, errTwelveNoData) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w (%s)", err, in.Code)
	}
	bars := make([]Bar, 0, len(r.Values))
	for _, v := range r.Values {
		t, err := in.twelveTime(v.Datetime)
		if err != nil {
			return nil, fmt.Errorf("twelve data %s: %w", in.Code, err)
		}
		b := Bar{T: t}
		for _, f := range []struct {
			s string
			p *float64
		}{{v.Open, &b.O}, {v.High, &b.H}, {v.Low, &b.L}, {v.Close, &b.C}, {v.Volume, &b.V}} {
			if f.s != "" {
				*f.p, _ = strconv.ParseFloat(f.s, 64)
			}
		}
		if end > 0 && b.T > end {
			continue
		}
		bars = append(bars, b)
	}
	slices.SortFunc(bars, func(a, b Bar) int { return cmp.Compare(a.T, b.T) })
	return slices.CompactFunc(bars, func(a, b Bar) bool { return a.T == b.T }), nil
}

// twelveTime reads a bar's time as Twelve Data writes it in UTC: a minute's
// "2026-01-14 08:00:00"; a day's "2026-01-14", which opens at its
// exchange's open on its clock, as Yahoo's days do (a pair's at midnight in
// London).
func (in Instrument) twelveTime(s string) (int64, error) {
	if t, err := time.Parse(time.DateTime, s); err == nil {
		return t.UnixMilli(), nil
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return 0, err
	}
	loc := in.clock()
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc).Add(in.Opens).UnixMilli(), nil
}

// grouping is how bars Twelve Data has no size of are made: of the longest
// of its sizes dividing them, from midnight on the market's clock.
func (td TwelveData) grouping(in Instrument, interval string) (grouping, bool, error) {
	if twelveIntervals[interval] != "" {
		return grouping{}, false, nil
	}
	g, ok, err := groupingOf(interval, slices.Collect(func(yield func(string) bool) {
		for k := range twelveIntervals {
			if !yield(k) {
				return
			}
		}
	}), in.clock())
	if err != nil {
		return grouping{}, false, fmt.Errorf("twelve data: %w", err)
	}
	return g, ok, nil
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first.
func (td TwelveData) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !TwelveServes(symbol) {
		return nil, fmt.Errorf("twelve data: no market %q", symbol)
	}
	g, grouped, err := td.grouping(in, interval)
	if err != nil {
		return nil, err
	}
	if grouped {
		return g.klines(ctx, td, symbol, end, limit, 5000)
	}
	return td.series(ctx, in, interval, end, limit)
}

// Stream asks for the two newest bars every Every, as Twelve Data has no
// stream for a REST key, until ctx ends or an answer fails.
func (td TwelveData) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, ok := InstrumentOf(symbol)
	if !ok || !TwelveServes(symbol) {
		return fmt.Errorf("twelve data: no market %q", symbol)
	}
	g, grouped, err := td.grouping(in, interval)
	if err != nil {
		return err
	}
	if grouped {
		return g.stream(ctx, td, symbol, fn)
	}
	every := cmp.Or(td.Every, 15*time.Second)
	var delay pollDelay
	for {
		got, err := td.series(ctx, in, interval, 0, 2)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		for _, b := range got {
			fn(b, false, now)
		}
		if err := delay.wait(ctx, every); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names as OpenBar lists them, asking nothing.
func (td TwelveData) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, ok := InstrumentOf(n)
		if !ok || !TwelveServes(n) {
			return nil, fmt.Errorf("twelve data: no market %q", n)
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Quotes are the last prices of ids from /quote, each moving from the
// close before: the currency pairs in one request, a share a request, as
// each names its exchange.
func (td TwelveData) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	type quote struct {
		Close         string `json:"close"`
		PreviousClose string `json:"previous_close"`
	}
	ticker := func(id string, q quote) (Ticker, bool) {
		last, err1 := strconv.ParseFloat(q.Close, 64)
		prev, err2 := strconv.ParseFloat(q.PreviousClose, 64)
		if err1 != nil || err2 != nil {
			return Ticker{}, false
		}
		return Ticker{Symbol: id, Last: last, Open: prev}, true
	}
	var out []Ticker
	var failed error
	var pairs []string
	byPair := map[string]string{}
	for _, id := range ids {
		sym, mic, ok := TwelveSymbol(id)
		if !ok {
			continue
		}
		if mic == "" {
			pairs = append(pairs, sym)
			byPair[sym] = id
			continue
		}
		var q quote
		if err := td.call(ctx, "/quote", url.Values{"symbol": {sym}, "mic_code": {mic}}, &q); err != nil {
			failed = err
			continue
		}
		if t, ok := ticker(id, q); ok {
			out = append(out, t)
		}
	}
	switch len(pairs) {
	case 0:
	case 1:
		var q quote
		if err := td.call(ctx, "/quote", url.Values{"symbol": pairs}, &q); err != nil {
			failed = err
		} else if t, ok := ticker(byPair[pairs[0]], q); ok {
			out = append(out, t)
		}
	default: // several: by symbol
		var qs map[string]quote
		if err := td.call(ctx, "/quote", url.Values{"symbol": {strings.Join(pairs, ",")}}, &qs); err != nil {
			failed = err
		}
		for sym, q := range qs {
			if t, ok := ticker(byPair[sym], q); ok && t.Symbol != "" {
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 && failed != nil {
		return nil, failed
	}
	slices.SortFunc(out, func(a, b Ticker) int { return cmp.Compare(a.Symbol, b.Symbol) })
	return out, nil
}

// Watch passes on the prices of symbols once a minute, sparing the key's
// credits, until ctx ends or an answer fails.
func (td TwelveData) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := td.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, t := range got {
			fn(t)
		}
		if err := delay.wait(ctx, cmp.Or(4*td.Every, time.Minute)); err != nil {
			return err
		}
	}
}

// twelvePrefixes are OpenBar's prefixes by the MICs Twelve Data's search
// gives, the US exchanges' among them.
var twelvePrefixes = func() map[string]string {
	m := map[string]string{"XNGS": "US", "XNAS": "US", "XNMS": "US", "XNCM": "US", "XNYS": "US", "ARCX": "US", "BATS": "US", "XASE": "US"}
	for _, e := range euExchanges {
		m[e.mic] = e.prefix
	}
	for prefix, mic := range twelveMICs {
		m[mic] = prefix
	}
	return m
}()

// Search finds the shares and funds q names among those Twelve Data has,
// on the exchanges OpenBar knows, by OpenBar's names.
func (td TwelveData) Search(ctx context.Context, q string) ([]Instrument, error) {
	var r struct {
		Data []struct {
			Symbol string `json:"symbol"`
			Name   string `json:"instrument_name"`
			MIC    string `json:"mic_code"`
		} `json:"data"`
	}
	if err := td.call(ctx, "/symbol_search", url.Values{"symbol": {q}, "outputsize": {"30"}}, &r); err != nil {
		return nil, err
	}
	var out []Instrument
	for _, d := range r.Data {
		prefix := twelvePrefixes[d.MIC]
		if prefix == "" {
			continue
		}
		code := d.Symbol
		if prefix != "US" {
			code = strings.ReplaceAll(code, ".", "-") // BT.A is Yahoo's BT-A
		}
		in, ok := InstrumentOf(prefix + ":" + code)
		if !ok || slices.ContainsFunc(out, func(o Instrument) bool { return o.ID == in.ID }) {
			continue
		}
		in.Name = cmp.Or(in.Name, d.Name)
		out = append(out, in)
	}
	return out, nil
}

// TwelveUsage is what /api_usage says of a key: its plan, and the credits
// used of it this minute and today.
type TwelveUsage struct {
	Plan      string `json:"plan_category"`
	Used      int    `json:"current_usage"`
	Limit     int    `json:"plan_limit"`
	UsedToday int    `json:"daily_usage"`
	DayLimit  int    `json:"plan_daily_limit"`
}

// Usage asks /api_usage, which spends no credits: the settings' test of a
// key.
func (td TwelveData) Usage(ctx context.Context) (TwelveUsage, error) {
	var u TwelveUsage
	err := td.call(ctx, "/api_usage", url.Values{}, &u)
	return u, err
}
