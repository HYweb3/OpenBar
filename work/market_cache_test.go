package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"candle/market"
)

func writeTickerCacheAt(file string, at time.Time, list []market.Ticker, key string) {
	data, _ := json.Marshal(cachedTickers{Cache: key, At: at, List: list})
	writeFile(file, data)
}

func writeSymbolCacheAt(file string, at time.Time, list map[string]market.Symbol, key string) {
	data, _ := json.Marshal(cachedSymbols{Cache: key, At: at, List: list})
	writeFile(file, data)
}

func TestMarketCacheDayTTL(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	file := a.marketCacheFile("search-all.json")
	list := []market.Ticker{{Symbol: "BTCUSDT", Last: 1}}

	a.writeTickerCache(file, list)
	got, ok, fresh := a.readTickerCache(file)
	if !ok || !fresh || !reflect.DeepEqual(got, list) {
		t.Fatalf("fresh cache = %v, %v, %v", got, ok, fresh)
	}

	writeTickerCacheAt(file, time.Now().Add(-marketCacheAge-time.Hour), list, marketCacheKey())
	got, ok, fresh = a.readTickerCache(file)
	if !ok || fresh || !reflect.DeepEqual(got, list) {
		t.Fatalf("stale cache = %v, %v, %v; want usable but not fresh", got, ok, fresh)
	}

	writeTickerCacheAt(file, time.Now(), list, "before-Bitget")
	if _, ok, _ := a.readTickerCache(file); ok {
		t.Fatal("a cache from another exchange list must be ignored")
	}
}

func TestLoadAllUsesFreshCacheWithoutFetch(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.spawn = func(f func()) { f() }
	a.allState, a.all = 0, nil
	list := []market.Ticker{{Symbol: "BTCUSDT", Last: 1}}
	a.writeTickerCache(a.marketCacheFile("search-all.json"), list)

	fetches := 0
	a.allFetch = func(context.Context) ([]market.Ticker, error) {
		fetches++
		return nil, errors.New("must not fetch a fresh cache")
	}
	a.loadAll()
	if fetches != 0 {
		t.Fatalf("fetched %d times with a fresh cache", fetches)
	}
	if a.allState != 2 || !reflect.DeepEqual(a.all, list) {
		t.Fatalf("state=%d all=%v; want loaded from cache", a.allState, a.all)
	}
}

func TestLoadAllRefreshesStaleCacheInBackground(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.spawn = func(f func()) { f() }
	a.allState, a.all = 0, nil
	old := []market.Ticker{{Symbol: "OLDT", Last: 1}}
	writeTickerCacheAt(a.marketCacheFile("search-all.json"),
		time.Now().Add(-marketCacheAge-time.Hour), old, marketCacheKey())

	fresh := []market.Ticker{{Symbol: "NEWT", Last: 2}}
	fetches := 0
	a.allFetch = func(context.Context) ([]market.Ticker, error) {
		fetches++
		return fresh, nil
	}
	a.loadAll()
	if fetches != 1 {
		t.Fatalf("fetched %d times with a stale cache", fetches)
	}
	if a.allState != 2 || !reflect.DeepEqual(a.all, fresh) {
		t.Fatalf("state=%d all=%v; want refreshed list", a.allState, a.all)
	}
	got, ok, freshCache := a.readTickerCache(a.marketCacheFile("search-all.json"))
	if !ok || !freshCache || !reflect.DeepEqual(got, fresh) {
		t.Fatalf("refreshed cache = %v, %v, %v", got, ok, freshCache)
	}
}

func TestLoadExchangesUsesFreshCache(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.spawn = func(f func()) { f() }
	list := []market.Ticker{{Symbol: "BYBIT:BTCUSDT", Last: 1}}
	a.writeTickerCache(a.marketCacheFile("search-others.json"), list)

	fetches := 0
	a.othersFetch = func(context.Context) ([]market.Ticker, error) {
		fetches++
		return nil, errors.New("must not fetch a fresh cache")
	}
	a.loadExchanges()
	if fetches != 0 || !a.othersDone {
		t.Fatalf("fetches=%d done=%v with a fresh cache", fetches, a.othersDone)
	}
	if !reflect.DeepEqual(a.others, list) {
		t.Fatalf("others = %v; want %v", a.others, list)
	}
}

func TestSymbolInfoCacheLoadsBeforeStartupLookup(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	cached := map[string]market.Symbol{
		"CACHEDUSDT": {Name: "CACHEDUSDT", Base: "CACHED", Quote: "USDT", Tick: 0.01},
	}
	a.writeSymbolCache(a.marketCacheFile("symbol-info.json"), cached)
	if refresh := a.loadSymbolInfoCache(); len(refresh) != 0 {
		t.Fatalf("fresh symbol cache asked for a refresh: %v", refresh)
	}
	if got := a.infos["CACHEDUSDT"]; got.Name != "CACHEDUSDT" || got.Tick != 0.01 {
		t.Fatalf("cached tick step not loaded: %+v", got)
	}

	a.set.Watch = []string{"CACHEDUSDT"}
	writeSymbolCacheAt(a.marketCacheFile("symbol-info.json"),
		time.Now().Add(-marketCacheAge-time.Hour), cached, marketCacheKey())
	if refresh := a.loadSymbolInfoCache(); !reflect.DeepEqual(refresh, []string{"CACHEDUSDT"}) {
		t.Fatalf("stale symbol cache refresh = %v", refresh)
	}
}
