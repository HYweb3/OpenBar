package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"candle/market"
)

// marketCacheAge is how long cached price steps stay good enough to skip
// asking the exchange for them.
const marketCacheAge = 24 * time.Hour

// cachedTickers is the search's instrument lists from the last session:
// which symbols exist and how much they trade, to rank them. It makes the
// search work at once; the lists are fetched again every session for prices.
type cachedTickers struct {
	Cache string          `json:"cache"`
	List  []market.Ticker `json:"list"`
}

type cachedSymbols struct {
	Cache string                   `json:"cache"`
	At    time.Time                `json:"at"`
	List  map[string]market.Symbol `json:"list"`
}

// marketCacheKey changes when the exchanges we search change, so a cache
// written before a new feed was added is never mistaken for a fresh one.
func marketCacheKey() string {
	key := ""
	for _, ex := range market.Exchanges {
		if key != "" {
			key += "|"
		}
		key += ex.Name
	}
	return key
}

func (a *application) marketCacheFile(name string) string {
	if a.icons.dir == "" {
		return ""
	}
	return filepath.Join(a.icons.dir, name)
}

func marketCacheFresh(at time.Time) bool {
	return !at.IsZero() && time.Since(at) < marketCacheAge && time.Since(at) > -time.Minute
}

// readTickerCache returns the last session's list without its prices: they
// are as old as the file, and the search shows a list's own price.
func (a *application) readTickerCache(file string) ([]market.Ticker, bool) {
	if file == "" {
		return nil, false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var c cachedTickers
	if json.Unmarshal(data, &c) != nil || c.Cache != marketCacheKey() || len(c.List) == 0 {
		return nil, false
	}
	for i := range c.List {
		c.List[i].Open, c.List[i].Last = 0, 0
	}
	return c.List, true
}

func (a *application) writeTickerCache(file string, list []market.Ticker) {
	if file == "" || len(list) == 0 {
		return
	}
	if data, err := json.Marshal(cachedTickers{Cache: marketCacheKey(), List: list}); err == nil {
		writeFile(file, data)
	}
}

func (a *application) readSymbolCache(file string) (map[string]market.Symbol, bool, bool) {
	if file == "" {
		return nil, false, false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false, false
	}
	var c cachedSymbols
	if json.Unmarshal(data, &c) != nil || c.Cache != marketCacheKey() || len(c.List) == 0 {
		return nil, false, false
	}
	// The map key usually already owns the pair name and its base asset.
	quotes := make(map[string]string)
	for key, sym := range c.List {
		if sym.Name == key {
			sym.Name = key
		}
		if strings.HasPrefix(sym.Name, sym.Base) {
			sym.Base = sym.Name[:len(sym.Base)]
		}
		if quote, ok := quotes[sym.Quote]; ok {
			sym.Quote = quote
		} else {
			quotes[sym.Quote] = sym.Quote
		}
		c.List[key] = sym
	}
	return c.List, true, marketCacheFresh(c.At)
}

func (a *application) writeSymbolCache(file string, list map[string]market.Symbol) {
	if file == "" || len(list) == 0 {
		return
	}
	if data, err := json.Marshal(cachedSymbols{Cache: marketCacheKey(), At: time.Now(), List: list}); err == nil {
		writeFile(file, data)
	}
}
