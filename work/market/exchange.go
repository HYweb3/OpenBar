package market

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Crypto is a feed of a crypto exchange's spot pairs or of its perpetuals:
// a Feed that also lists every market it has, for the search.
type Crypto interface {
	Feed
	Tickers(ctx context.Context) ([]Ticker, error)
}

// A Funder tells a perpetual's mark price and funding.
type Funder interface {
	Funding(ctx context.Context, symbol string) (Funding, error)
}

var (
	_ Crypto = Binance{}
	_ Crypto = Perp{}
	_ Crypto = Bybit{}
	_ Crypto = Mexc{}
	_ Crypto = MexcPerp{}
	_ Funder = Perp{}
	_ Funder = Bybit{}
	_ Funder = MexcPerp{}
)

// An Exchange is a crypto exchange whose spot pairs and USDT perpetuals
// OpenBar shows. OpenBar names its markets as TradingView does: Prefix,
// the exchange's own symbol, and ".P" for a perpetual: "BYBIT:BTCUSDT",
// "BYBIT:BTCUSDT.P". Binance's have no prefix, as they had before the
// others came, so the settings, watchlists and drawings keyed by them stay.
type Exchange struct {
	Prefix     string
	Name       string // as the legend shows it: "Bybit"
	Spot, Perp func(*http.Client) Crypto
}

// Exchanges are the crypto exchanges, Binance first: for a pair all of
// them have, the search shows Binance's first.
var Exchanges = []Exchange{
	{"", "Binance", func(c *http.Client) Crypto { return Binance{HTTP: c} }, func(c *http.Client) Crypto { return Perp{HTTP: c} }},
	{bybitPrefix, "Bybit", func(c *http.Client) Crypto { return Bybit{HTTP: c, Category: "spot"} }, func(c *http.Client) Crypto { return Bybit{HTTP: c, Category: "linear"} }},
	{mexcPrefix, "MEXC", func(c *http.Client) Crypto { return Mexc{HTTP: c} }, func(c *http.Client) Crypto { return MexcPerp{HTTP: c} }},
}

// ExchangeOf is the exchange a crypto market is on; false for a future's,
// a stock's or an index's.
func ExchangeOf(id string) (Exchange, bool) {
	if IsListed(id) {
		return Exchange{}, false
	}
	for _, ex := range Exchanges[1:] {
		if strings.HasPrefix(id, ex.Prefix) {
			return ex, true
		}
	}
	return Exchanges[0], true
}

// Feed is the feed of a crypto market: its exchange's spot pairs' or
// perpetuals'.
func (ex Exchange) Feed(c *http.Client, id string) Crypto {
	if IsPerp(id) {
		return ex.Perp(c)
	}
	return ex.Spot(c)
}

// barLength is one of OpenBar's bar lengths ("1h"), as the exchanges whose
// names for them are not Binance's write it. MEXC has no 3 minutes, 2 hours
// or 12 hours: those are made of mexcN of its mexcOf bars, from midnight UTC
// as Binance's are.
type barLength struct {
	ms       int64
	bybit    string // "60"
	mexc     string // MEXC's spot REST API: "60m"
	mexcFull string // its spot streams and its perpetuals: "Min60"
	mexcOf   string // what MEXC's are made of where it has none: "1h"
	mexcN    int
}

var barLengths = map[string]barLength{
	"1m":  {ms: 60_000, bybit: "1", mexc: "1m", mexcFull: "Min1"},
	"3m":  {ms: 180_000, bybit: "3", mexcOf: "1m", mexcN: 3},
	"5m":  {ms: 300_000, bybit: "5", mexc: "5m", mexcFull: "Min5"},
	"15m": {ms: 900_000, bybit: "15", mexc: "15m", mexcFull: "Min15"},
	"30m": {ms: 1_800_000, bybit: "30", mexc: "30m", mexcFull: "Min30"},
	"1h":  {ms: 3_600_000, bybit: "60", mexc: "60m", mexcFull: "Min60"},
	"2h":  {ms: 7_200_000, bybit: "120", mexcOf: "1h", mexcN: 2},
	"4h":  {ms: 14_400_000, bybit: "240", mexc: "4h", mexcFull: "Hour4"},
	"12h": {ms: 43_200_000, bybit: "720", mexcOf: "4h", mexcN: 3},
	"1d":  {ms: 86_400_000, bybit: "D", mexc: "1d", mexcFull: "Day1"},
	"1w":  {ms: 604_800_000, bybit: "W", mexc: "1W", mexcFull: "Week1"},
	// The shortest month: MEXC reads a page's window from its start, so one
	// holding more than a page of bars would leave the newest out.
	"1M": {ms: 28 * 86_400_000, bybit: "M", mexc: "1M", mexcFull: "Month1"},
}

// groupUTC merges bars into bars of size ms from midnight UTC, leaving out
// a first group whose first bars are missing.
func groupUTC(bars []Bar, size int64) []Bar {
	var out []Bar
	partial := int64(-1)
	for i, b := range bars {
		key := b.T / size * size
		if i == 0 && key < b.T {
			partial = key
		}
		if key == partial {
			continue
		}
		if k := len(out) - 1; k >= 0 && out[k].T == key {
			out[k] = joinBar(out[k], b)
			continue
		}
		b.T = key
		out = append(out, b)
	}
	return out
}

func joinBar(o, b Bar) Bar {
	o.H, o.L, o.C, o.V = max(o.H, b.H), min(o.L, b.L), b.C, o.V+b.V
	return o
}

// grouper follows the newest group of size ms as its bars stream in, for
// a stream of MEXC's shorter bars: seeded with the group's bars so far, it
// turns each bar into the group holding it.
type grouper struct {
	size  int64
	parts []Bar // the newest group's, by open
}

func (g *grouper) add(b Bar) Bar {
	key := b.T / g.size * g.size
	g.parts = slices.DeleteFunc(g.parts, func(p Bar) bool { return p.T/g.size*g.size != key || p.T == b.T })
	g.parts = append(g.parts, b)
	slices.SortFunc(g.parts, func(x, y Bar) int { return cmp.Compare(x.T, y.T) })
	out := g.parts[0]
	for _, p := range g.parts[1:] {
		out = joinBar(out, p)
	}
	out.T = key
	return out
}

// klinesGrouped are f's Klines of iv made of its shorter bars: want of
// those, grouped, the newest limit kept.
func klinesGrouped(ctx context.Context, f Feed, symbol string, iv barLength, end int64, limit, want int) ([]Bar, error) {
	src, err := f.Klines(ctx, symbol, iv.mexcOf, end, want)
	if err != nil {
		return nil, err
	}
	bars := groupUTC(src, iv.ms)
	return bars[max(len(bars)-limit, 0):], nil
}

// streamGrouped follows f's bars of iv made of its shorter ones: the newest
// group's bars so far first, then each update of them.
func streamGrouped(ctx context.Context, f Feed, symbol string, iv barLength, fn func(bar Bar, closed bool, at int64)) error {
	seed, err := f.Klines(ctx, symbol, iv.mexcOf, 0, iv.mexcN)
	if err != nil {
		return err
	}
	g := grouper{size: iv.ms}
	for _, b := range seed {
		g.add(b)
	}
	return f.Stream(ctx, symbol, iv.mexcOf, func(b Bar, _ bool, at int64) { fn(g.add(b), false, at) })
}

func barLengthOf(interval string) (barLength, error) {
	b, ok := barLengths[interval]
	if !ok {
		return barLength{}, fmt.Errorf("no bars of %q", interval)
	}
	return b, nil
}

// Code is a crypto market's symbol on its exchange, without the exchange
// and the perpetual's ".P": "BTCUSDT" for "BYBIT:BTCUSDT.P".
func Code(id string) string {
	ex, _ := ExchangeOf(id)
	return strings.TrimSuffix(strings.TrimPrefix(id, ex.Prefix), ".P")
}
