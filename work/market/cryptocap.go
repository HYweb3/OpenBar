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
	"time"
)

// CryptoCap reads how much all coins are worth and Bitcoin's and Ether's
// share of it (#231), under TradingView's names: CRYPTOCAP:TOTAL, BTC.D.
// They come from what CoinMarketCap's own charts ask, without a key; it is
// no published API, and may change. It has no share of USDT and no worth of
// the coins past the first ten.
//
// It tells values at moments, 5 minutes apart at the closest and back to
// April 2013, not bars: a bar is made of those within it, closer together
// than it is long, from the one at its open to the one at the next's.
type CryptoCap struct {
	HTTP  *http.Client
	Base  string        // "" for CoinMarketCap's; for the tests
	Every time.Duration // how often Stream and Watch ask; 0, a minute
}

var _ Feed = CryptoCap{}

const (
	capPrefix = "CRYPTOCAP:"
	capBase   = "https://api.coinmarketcap.com/data-api/v3/global-metrics/quotes/historical"
	// capPage is how many values one request asks for: it gives 2200.
	capPage = 2000
	// capDelay is how far apart its newest values are.
	capDelay = 5 * time.Minute
)

// capSince is its first value.
var capSince = time.Date(2013, 4, 29, 0, 0, 0, 0, time.UTC).UnixMilli()

// capSamples is, for each bar size made of its values alone, how far apart
// those are.
var capSamples = map[string]string{"5m": "5m", "15m": "5m", "1h": "15m", "4h": "1h", "1d": "4h"}

// capIndex is one of the indices. A market cap is in billions of dollars.
func capIndex(code, name, alias, currency string) Instrument {
	return Instrument{ID: capPrefix + code, Code: code, Name: name, Alias: alias, Tick: 0.01, Index: true, Loc: time.UTC, Closes: 24 * time.Hour,
		Delay: capDelay, Venue: "CoinMarketCap", Currency: currency}
}

// IsCryptoCap is whether id is a market cap or a share of it.
func IsCryptoCap(id string) bool { return strings.HasPrefix(id, capPrefix) }

// HasBars is whether id's feed has bars of iv, of what it is known to lack:
// a market cap has none shorter than 5 minutes or not made of those.
func HasBars(id string, iv Interval) bool {
	return !IsCryptoCap(id) || !iv.Intraday() || iv.Ms()%capDelay.Milliseconds() == 0
}

// capPoint is all the values at a moment.
type capPoint struct {
	t                    int64
	total, alt, btc, eth float64 // dollars, and percent
}

// value is what the index named code was at p, false where it is not known:
// Ether's share is 0 before October 2020.
func (p capPoint) value(code string) (float64, bool) {
	const billion = 1e9
	v := 0.0
	switch code {
	case "BTC.D":
		v = p.btc
	case "ETH.D":
		v = p.eth
	case "TOTAL":
		v = p.total / billion
	case "TOTAL2":
		v = p.alt / billion
	case "TOTAL3":
		if p.eth > 0 {
			v = (p.alt - p.total*p.eth/100) / billion
		}
	}
	return v, v > 0
}

func (c CryptoCap) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsCryptoCap(symbol) {
		return Instrument{}, fmt.Errorf("coinmarketcap: no market %q", symbol)
	}
	return in, nil
}

// points are the values every step from from to to (Unix ms), oldest first.
func (c CryptoCap) points(ctx context.Context, step string, from, to int64) ([]capPoint, error) {
	u := cmp.Or(c.Base, capBase) + "?" + url.Values{"format": {"chart"}, "interval": {step},
		"timeStart": {strconv.FormatInt(from/1000, 10)}, "timeEnd": {strconv.FormatInt(to/1000, 10)}}.Encode()
	body, err := get(ctx, c.HTTP, u)
	if err != nil {
		return nil, fmt.Errorf("coinmarketcap: %w", err)
	}
	var r struct {
		Data struct {
			Quotes []struct {
				Timestamp    time.Time
				BtcDominance float64
				EthDominance float64
				Quote        []struct{ TotalMarketCap, AltcoinMarketCap float64 }
			}
		}
		Status struct {
			Code    json.RawMessage `json:"error_code"`
			Message string          `json:"error_message"`
		}
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("coinmarketcap: %w", err)
	}
	if code := strings.Trim(string(r.Status.Code), `"`); code != "0" {
		return nil, errors.New("coinmarketcap: " + cmp.Or(r.Status.Message, "error "+code))
	}
	var out []capPoint
	for _, q := range r.Data.Quotes {
		if len(q.Quote) > 0 {
			out = append(out, capPoint{q.Timestamp.UnixMilli(), q.Quote[0].TotalMarketCap, q.Quote[0].AltcoinMarketCap, q.BtcDominance, q.EthDominance})
		}
	}
	slices.SortFunc(out, func(a, b capPoint) int { return cmp.Compare(a.t, b.t) })
	return out, nil
}

// capBars makes bars of ms out of the values of code.
func capBars(points []capPoint, code string, ms int64) []Bar {
	var out []Bar
	for _, p := range points {
		v, ok := p.value(code)
		if !ok {
			continue
		}
		open := p.t - p.t%ms
		if n := len(out); n > 0 && (out[n-1].T == open || p.t == out[n-1].T+ms) {
			b := &out[n-1]
			b.H, b.L, b.C = max(b.H, v), min(b.L, v), v
		}
		if n := len(out); n == 0 || out[n-1].T != open {
			out = append(out, Bar{T: open, O: v, H: v, L: v, C: v})
		}
	}
	return out
}

// Klines returns up to limit bars opening at or before end (Unix ms, 0 for
// now), oldest first.
func (c CryptoCap) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := c.market(symbol)
	if err != nil {
		return nil, err
	}
	step, ok := capSamples[interval]
	if !ok {
		g, err := capGrouping(interval)
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, c, symbol, end, limit, 1000)
	}
	iv, _ := ParseInterval(interval)
	sample, _ := ParseInterval(step)
	ms := iv.Ms()
	now := time.Now().UnixMilli()
	to := now
	if end > 0 {
		to = min(end-end%ms+ms, now)
	}
	var out []Bar
	// Values are missing here and there, and a bar with them: it goes on
	// until there are enough, no fewer than 50 bars at a time, for a gap not
	// to look like the beginning.
	for len(out) < limit && to > capSince {
		n := min(max(int64(limit-len(out)), 50), capPage*sample.Ms()/ms)
		from := max((to-1)/ms*ms-(n-1)*ms, capSince)
		points, err := c.points(ctx, step, from, to)
		if err != nil {
			if len(out) > 0 {
				return out, err
			}
			return nil, err
		}
		got := capBars(points, in.Code, ms)
		if end > 0 {
			got = got[:upTo(got, end)]
		}
		if len(out) > 0 { // the value at to opened the bar had already
			got = got[:upTo(got, out[0].T-1)]
		}
		if len(got) == 0 {
			break
		}
		out = append(got, out...)
		to = from
	}
	return out[max(len(out)-limit, 0):], nil
}

// capGrouping is how the bars of interval are made of those of capSamples:
// weeks and months of days, every one of which has values.
func capGrouping(interval string) (grouping, error) {
	if iv, ok := ParseInterval(interval); ok && (iv.Unit == 'w' || iv.Unit == 'M') {
		return grouping{iv: iv, base: "1d", n: iv.N * map[byte]int{'w': 7, 'M': 31}[iv.Unit], loc: time.UTC}, nil
	}
	var natives []string
	for k := range capSamples {
		natives = append(natives, k)
	}
	g, _, err := groupingOf(interval, natives, time.UTC)
	if err != nil {
		return grouping{}, fmt.Errorf("coinmarketcap: %w", err)
	}
	return g, nil
}

// Stream asks for the newest two bars every minute.
func (c CryptoCap) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if _, ok := capSamples[interval]; !ok {
		g, err := capGrouping(interval)
		if err != nil {
			return err
		}
		return g.stream(ctx, c, symbol, fn)
	}
	var delay pollDelay
	for {
		bars, err := c.Klines(ctx, symbol, interval, 0, 2)
		if err != nil {
			return err
		}
		for _, b := range bars {
			fn(b, false, time.Now().UnixMilli())
		}
		if err := delay.wait(ctx, cmp.Or(c.Every, time.Minute)); err != nil {
			return err
		}
	}
}

// Symbols are the markets of names as OpenBar lists them, asking nothing.
func (c CryptoCap) Symbols(_ context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, err := c.market(n)
		if err != nil {
			return nil, err
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Watch passes on the newest values of symbols every minute, each moving
// from 24 hours before, all from one request, until ctx ends or none comes.
func (c CryptoCap) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		now := time.Now().UnixMilli()
		points, err := c.points(ctx, "5m", now-24*3_600_000, now)
		if err != nil {
			return err
		}
		for _, id := range symbols {
			in, err := c.market(id)
			if err != nil {
				continue
			}
			if b := capBars(points, in.Code, math.MaxInt64); len(b) > 0 {
				fn(Ticker{Symbol: id, Open: b[0].O, Last: b[0].C})
			}
		}
		if err := delay.wait(ctx, cmp.Or(c.Every, time.Minute)); err != nil {
			return err
		}
	}
}
