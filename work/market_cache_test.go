package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"candle/market"
)

func writeSymbolCacheAt(file string, at time.Time, list map[string]market.Symbol, key string) {
	data, _ := json.Marshal(cachedSymbols{Cache: key, At: at, List: list})
	writeFile(file, data)
}

func TestSymbolCacheDayTTL(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	file := a.marketCacheFile("symbol-info.json")
	list := map[string]market.Symbol{"BTCUSDT": {Name: "BTCUSDT", Tick: 0.01}}

	a.writeSymbolCache(file, list)
	got, ok, fresh := a.readSymbolCache(file)
	if !ok || !fresh || !reflect.DeepEqual(got, list) {
		t.Fatalf("fresh cache = %v, %v, %v", got, ok, fresh)
	}

	writeSymbolCacheAt(file, time.Now().Add(-marketCacheAge-time.Hour), list, marketCacheKey())
	got, ok, fresh = a.readSymbolCache(file)
	if !ok || fresh || !reflect.DeepEqual(got, list) {
		t.Fatalf("stale cache = %v, %v, %v; want usable but not fresh", got, ok, fresh)
	}

	writeSymbolCacheAt(file, time.Now(), list, "before-Bitget")
	if _, ok, _ := a.readSymbolCache(file); ok {
		t.Fatal("a cache from another exchange list must be ignored")
	}
}

// The list fetched this session is what the next one searches at once.
func TestLoadAllCachesFetchedList(t *testing.T) {
	a := testApp()
	a.icons.dir = t.TempDir()
	a.spawn = func(f func()) { f() }
	a.allState, a.all = 0, nil
	a.allFetch = func(context.Context) ([]market.Ticker, error) {
		return []market.Ticker{{Symbol: "NEWT", Last: 2, QuoteVolume: 3}}, nil
	}
	a.loadAll()
	got, ok := a.readTickerCache(a.marketCacheFile("search-all.json"))
	if want := []market.Ticker{{Symbol: "NEWT", QuoteVolume: 3}}; !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("next session's list = %v, %v; want %v", got, ok, want)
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

// A cached instrument list makes the search work at once, but the prices it
// shows come from this session's fetch, never from the file: the file's are
// up to a day old.
func TestSearchShowsNoCachedPrice(t *testing.T) {
	stale := market.Ticker{Symbol: "NEARUSDT", Open: 4, Last: 5}  // +25.00% yesterday
	live := market.Ticker{Symbol: "NEARUSDT", Open: 6, Last: 6.6} // +10.00% now
	for _, tc := range []struct {
		name  string
		fetch error
		want  string // the 24h change shown, "" for none
	}{
		{"fetched", nil, "+10.00%"},
		{"offline", errors.New("offline"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.icons.dir = t.TempDir()
			a.writeTickerCache(a.marketCacheFile("search-all.json"), []market.Ticker{stale})
			a.allState, a.all = 0, nil
			a.allFetch = func(context.Context) ([]market.Ticker, error) {
				if tc.fetch != nil {
					return nil, tc.fetch
				}
				return []market.Ticker{live}, nil
			}
			a.spawn = func(f func()) { f() }
			a.loadAll()
			a.spawn = func(func()) {}

			tt := newTester(a, true)
			click(t, tt, "切换品种")
			tt.Type("near")
			tt.Frame()
			if !symbolRowShown(t, a, tt, "NEARUSDT") {
				t.Fatal("the cached list did not make NEAR searchable")
			}
			texts := strings.Join(tt.Texts(), "\n")
			if strings.Contains(texts, "+25.00%") {
				t.Fatal("search shows the cached list's day-old 24h change +25.00%")
			}
			if tc.want != "" && !strings.Contains(texts, tc.want) {
				t.Fatalf("search does not show the fetched 24h change %s", tc.want)
			}
		})
	}
}
