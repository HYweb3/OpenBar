package main

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"candle/market"
)

// The watchlist's turnover and market cap (#263). Both read in US dollars,
// whatever a market is priced in: the yen of Toyota's turnover beside the
// dollars of Apple's would sort by the currency. The stocks' come from
// TradingView's screener, already in dollars, as does what a coin is worth;
// a pair's turnover comes with its quote, in the money it is quoted in.

// sizesEvery is how often they are asked for: the stocks' turnover is 15
// minutes late anyway.
const sizesEvery = 5 * time.Minute

type watchSizes struct {
	asked  time.Time
	of     []string // what was asked for
	stocks map[string]market.Size
	coins  []market.Coin
	usd    map[string]float64 // pairs' prices, for dollarsOf
	usdGen int
}

// askSizes asks for them, sizesEvery apart or as a market comes that was not
// asked for, while a column shows them or the list is sorted by one: the
// stocks in one request, the coins in another.
func (a *application) askSizes() {
	uses := func(key string) bool {
		return a.set.WatchSort.Col == key || slices.ContainsFunc(a.watchCols(math.MaxFloat32), func(c shownCol) bool { return c.key == key })
	}
	caps := uses("cap")
	if !caps && !uses("vol") {
		return
	}
	var stocks, coins []string
	for _, sym := range a.watchedSymbols() {
		if market.IsListed(sym) {
			stocks = append(stocks, sym)
		} else if code, _ := a.coinOf(sym); caps && code != "" && !slices.Contains(coins, code) {
			coins = append(coins, code)
		}
	}
	z, want := &a.sizes, slices.Concat(stocks, coins)
	if time.Since(z.asked) < sizesEvery && !slices.ContainsFunc(want, func(s string) bool { return !slices.Contains(z.of, s) }) {
		return
	}
	z.asked, z.of = time.Now(), want
	tv := a.tv
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		gotStocks, stocksErr := tv.Sizes(ctx, stocks)
		gotCoins, coinsErr := tv.Coins(ctx, coins)
		a.post(func() {
			if stocksErr == nil { // else the last ones stay
				z.stocks = gotStocks
			}
			if coinsErr == nil && caps {
				z.coins = gotCoins
			}
			a.refreshWatch()
		})
	})
}

// coinOf is the coin a crypto market trades and how many of it a price is
// for: PEPE and 1000 of 1000PEPEUSDT.
func (a *application) coinOf(sym string) (string, float64) {
	base, _ := a.names(sym)
	if k, ok := strings.CutPrefix(base, "k"); ok && strings.ToUpper(k) == k { // Hyperliquid's kPEPE
		return k, 1000
	}
	coin := iconCoin(base)
	switch many := strings.TrimSuffix(base, coin); many {
	case "":
		return coin, 1
	case "1M":
		return coin, 1e6
	default:
		n, _ := strconv.ParseFloat(many, 64)
		return coin, n
	}
}

// dollarsOf is what one of a pair's quote money is worth in dollars, 0
// unknown.
func (a *application) dollarsOf(quote string) float64 {
	if z := &a.sizes; !dollarMoney(quote) && (z.usd == nil || z.usdGen != a.searchGen) {
		z.usd, z.usdGen = pairPrices(a.all), a.searchGen
	}
	return dollarRate(a.sizes.usd, quote)
}

// turnover is sym's over the day, in dollars.
func (a *application) turnover(sym string) (float64, bool) {
	v := a.sizes.stocks[sym].Turnover
	if !market.IsListed(sym) {
		_, quote := a.names(sym)
		if q := a.quotes[sym]; q.QuoteVolume > 0 {
			v = q.QuoteVolume * a.dollarsOf(quote)
		}
	}
	return v, v > 0
}

// marketCap is sym's, in dollars. Of the coins of its code it is the one
// priced as sym is, none when none is within 30%.
func (a *application) marketCap(sym string) (float64, bool) {
	if market.IsListed(sym) {
		v := a.sizes.stocks[sym].Cap
		return v, v > 0
	}
	code, many := a.coinOf(sym)
	_, quote := a.names(sym)
	price := a.quotes[sym].Last / many * a.dollarsOf(quote)
	v, off := 0.0, math.Log(1.3)
	for _, c := range a.sizes.coins {
		if d := math.Abs(math.Log(c.Price / price)); c.Code == code && d < off {
			v, off = c.Cap, d
		}
	}
	return v, v > 0
}
