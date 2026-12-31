package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"candle/market"
)

const klineCacheVersion = 1
const defaultKlineCacheMB = 10
const maxKlineCacheMB = 1024

type klineCacheKey struct {
	Source, Market, Symbol, Interval, Profile string
}

type klineCoverage struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

type klineSnapshot struct {
	Version  int             `json:"version"`
	Key      klineCacheKey   `json:"key"`
	Bars     []market.Bar    `json:"bars"`
	Coverage []klineCoverage `json:"coverage"`
}

type klineCache struct {
	disk   sync.Mutex
	policy klineCachePolicy
	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	known  map[string]bool
	recent *klineMemory
	limit  atomic.Int64
}

func normalizedKlineCacheMB(mb int) int {
	if mb < 1 || mb > maxKlineCacheMB {
		return defaultKlineCacheMB
	}
	return mb
}

func (c *klineCache) setLimitMB(mb int) {
	c.limit.Store(int64(normalizedKlineCacheMB(mb)) * 1024 * 1024)
}

func (c *klineCache) maxBytes() int64 {
	if limit := c.limit.Load(); limit > 0 {
		return limit
	}
	return defaultKlineCacheMB * 1024 * 1024
}

type klineMemory struct {
	file     string
	info     os.FileInfo
	snapshot klineSnapshot
}

type cachedBarFeed struct {
	market.Feed
	cache    *klineCache
	root     string
	identity klineCacheKey
	ticket   klineCacheTicket
}

func (a *application) klineProfile(sym string) (source, kind, profile string) {
	switch {
	case a.twelveServes(sym): // the user's own source: never the free one's bars
		source, kind, profile = "TwelveData", strings.ToLower(strings.SplitN(sym, ":", 2)[0]), "user-key"
	case market.IsYahoo(sym):
		source, kind, profile = "Yahoo", strings.ToLower(strings.SplitN(sym, ":", 2)[0]), "default"
		if strings.HasPrefix(sym, "CME:") && a.set.FuturesRTH {
			profile = "regular-hours"
		} else if market.IsUSStock(sym) && a.set.StocksETH {
			profile = "extended-hours"
		} else if market.IsEurope(sym) { // apart from those kept with Yahoo's stray days in them
			profile = "no-strays"
		}
	case market.IsEastmoney(sym):
		source, kind, profile = "Eastmoney", strings.ToLower(strings.SplitN(sym, ":", 2)[0]), "adjusted"
		if market.IsAShare(sym) {
			switch a.east.AShareSource {
			case market.AShareEastmoney:
				source = "EastmoneyDirect"
			case market.AShareTencent:
				source = "Tencent"
			case market.AShareTDX:
				source = "TDX"
			}
		}
		switch a.priceAdjustment(sym, "1d") {
		case market.AdjustmentNone:
			profile = "unadjusted"
		case market.AdjustmentBackward:
			profile = "backward-adjusted"
		}
	case market.IsCnFuture(sym):
		source, kind, profile = "Shinnytech", "futures", "default"
	case market.IsOanda(sym):
		source, kind, profile = "OANDA", "forex", "practice"
		if a.set.Oanda.Live {
			profile = "live"
		}
	case market.IsBiquote(sym):
		source, kind, profile = "Biquote", "forex", "default"
	case market.IsExness(sym):
		source, kind, profile = "Exness", "cfd", "default"
	case market.IsMT5(sym):
		source, kind, profile = "MT5", "cfd", "default"
	case market.IsHistory(sym):
		source, kind, profile = "HIST", "local", "default"
	case market.IsPSX(sym):
		source, kind, profile = "PSX", "psx", "default"
	case market.IsMOEX(sym):
		source, kind, profile = "MOEX", "moex", "default"
	case market.IsTadawul(sym):
		source, kind, profile = "CNBC", "tadawul", "default"
	case market.IsCryptoCap(sym):
		source, kind, profile = "CoinMarketCap", "cap", "default"
	case market.IsDSE(sym):
		source, kind, profile = "DSEIntelligence", "dse", "default"
	default:
		ex, _ := market.ExchangeOf(sym)
		source, kind, profile = ex.Name, "spot", "default"
		if market.IsPerp(sym) {
			kind = "perpetual"
		}
	}
	return source, kind, profile
}

func cachePart(name string) string {
	var out strings.Builder
	for _, b := range []byte(name) {
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_' {
			out.WriteByte(b)
		} else {
			out.WriteByte('~')
			var code [2]byte
			hex.Encode(code[:], []byte{b})
			out.Write(code[:])
		}
	}
	name = strings.TrimRight(out.String(), ". ")
	if name == "" || strings.EqualFold(name, "con") || strings.EqualFold(name, "prn") || strings.EqualFold(name, "aux") || strings.EqualFold(name, "nul") || len(name) == 4 && strings.EqualFold(name[:3], "com") && name[3] >= '1' && name[3] <= '9' || len(name) == 4 && strings.EqualFold(name[:3], "lpt") && name[3] >= '1' && name[3] <= '9' {
		name = "_" + name
	}
	return name
}

func intervalPart(key string) string {
	iv, ok := market.ParseInterval(key)
	if !ok {
		return cachePart(key)
	}
	unit := map[byte]string{'s': "second", 'm': "minute", 'h': "hour", 'd': "day", 'w': "week", 'M': "month"}[iv.Unit]
	return strconv.Itoa(iv.N) + "-" + unit
}

func (k klineCacheKey) path(root string) string {
	marketDir := filepath.Join(root, cachePart(k.Source), cachePart(k.Market))
	readable := cachePart(k.Symbol)
	if len(readable) > 64 {
		readable = readable[:64]
	}
	digest := sha256.Sum256([]byte(k.Symbol))
	symbolDir := readable + "-" + hex.EncodeToString(digest[:8])
	return filepath.Join(marketDir, symbolDir, intervalPart(k.Interval), cachePart(k.Profile), "data.json")
}

func (c *klineCache) lock(key string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locks == nil {
		c.locks = map[string]*sync.Mutex{}
	}
	if c.known == nil {
		c.known = map[string]bool{}
	}
	if c.locks[key] == nil {
		c.locks[key] = &sync.Mutex{}
	}
	return c.locks[key]
}

func (c *klineCache) has(key klineCacheKey, root string) bool {
	c.disk.Lock()
	defer c.disk.Unlock()
	if e := c.policy.entries[key.group()]; !c.policy.members[key.Symbol] && !e.Deadline.IsZero() && !c.nowLocked().Before(e.Deadline) {
		return false
	}
	file := key.path(root)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.known[file] {
		return false
	}
	if _, err := os.Stat(file); err != nil {
		delete(c.known, file)
		return false
	}
	return true
}

func (c *klineCache) wasCached(key klineCacheKey, root string) bool {
	c.disk.Lock()
	defer c.disk.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.known[key.path(root)]
}

func readKlineSnapshot(file string, key klineCacheKey) (klineSnapshot, bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return klineSnapshot{}, false
	}
	var snapshot klineSnapshot
	if json.Unmarshal(data, &snapshot) != nil || snapshot.Version != klineCacheVersion || snapshot.Key != key || !validCacheBars(snapshot.Bars) || repeatedKlines(key, snapshot.Bars) {
		return klineSnapshot{}, false
	}
	for _, span := range snapshot.Coverage {
		if span.From > span.To {
			return klineSnapshot{}, false
		}
	}
	return snapshot, true
}

func (c *klineCache) read(file string, key klineCacheKey) (klineSnapshot, bool) {
	c.disk.Lock()
	defer c.disk.Unlock()
	return c.readLocked(file, key, c.policy.members[key.Symbol])
}

func (c *klineCache) readLocked(file string, key klineCacheKey, trim bool) (klineSnapshot, bool) {
	info, err := os.Stat(file)
	c.mu.Lock()
	recent := c.recent
	if recent != nil && recent.file == file {
		if err == nil && info.Size() <= c.maxBytes() && recent.snapshot.Key == key && recent.info.Size() == info.Size() && recent.info.ModTime() == info.ModTime() && os.SameFile(recent.info, info) {
			c.mu.Unlock()
			return recent.snapshot, true
		}
		c.recent = nil
	}
	c.mu.Unlock()
	if err != nil {
		return klineSnapshot{}, false
	}
	snapshot, ok := readKlineSnapshot(file, key)
	if ok {
		if trim && info.Size() > c.maxBytes() {
			if trimmed, saved := c.storeLocked(file, snapshot); saved {
				return trimmed, true
			}
		}
		c.mu.Lock()
		c.recent = &klineMemory{file: file, info: info, snapshot: snapshot}
		c.mu.Unlock()
	}
	return snapshot, ok
}

func validCacheBars(bars []market.Bar) bool {
	for i, b := range bars {
		if b.T <= 0 || !finiteBar(b) || i > 0 && bars[i-1].T >= b.T {
			return false
		}
	}
	return true
}

func finiteBar(b market.Bar) bool {
	return !math.IsNaN(b.O) && !math.IsInf(b.O, 0) && !math.IsNaN(b.H) && !math.IsInf(b.H, 0) && !math.IsNaN(b.L) && !math.IsInf(b.L, 0) && !math.IsNaN(b.C) && !math.IsInf(b.C, 0) && !math.IsNaN(b.V) && !math.IsInf(b.V, 0) && !math.IsNaN(b.Buy) && !math.IsInf(b.Buy, 0)
}

func spansCover(spans []klineCoverage, from, to int64) bool {
	if from > to {
		return false
	}
	spans = slices.Clone(spans)
	slices.SortFunc(spans, func(a, b klineCoverage) int { return cmp.Compare(a.From, b.From) })
	reached := from
	for _, span := range spans {
		if span.To < reached {
			continue
		}
		if span.From > reached {
			return false
		}
		if span.To >= to {
			return true
		}
		if span.To == math.MaxInt64 {
			return true
		}
		reached = span.To + 1
	}
	return false
}

func mergeKlineCoverage(spans []klineCoverage, next klineCoverage) []klineCoverage {
	spans = append(spans, next)
	slices.SortFunc(spans, func(a, b klineCoverage) int { return cmp.Compare(a.From, b.From) })
	out := spans[:0]
	for _, span := range spans {
		if len(out) == 0 || out[len(out)-1].To < span.From-1 {
			out = append(out, span)
		} else {
			out[len(out)-1].To = max(out[len(out)-1].To, span.To)
		}
	}
	return out
}

func (f *cachedBarFeed) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]market.Bar, error) {
	return f.klines(ctx, symbol, interval, end, limit, true)
}

// CachedHistoryBefore is the cached bars before before in the span the
// cache covers across before, none when it covers none: a Pine script's
// history, where the page before the chart's first bar is not all cached.
func (f *cachedBarFeed) CachedHistoryBefore(ctx context.Context, symbol, interval string, before int64) []market.Bar {
	if f.root == "" || before <= 0 || ctx.Err() != nil {
		return nil
	}
	key := f.identity
	key.Symbol, key.Interval = symbol, interval
	lock := f.cache.lock(key.path(f.root))
	lock.Lock()
	defer lock.Unlock()
	snapshot, ok := f.read(key)
	if !ok {
		return nil
	}
	for _, span := range snapshot.Coverage {
		if span.From <= before && before <= span.To {
			start := sort.Search(len(snapshot.Bars), func(i int) bool { return snapshot.Bars[i].T >= span.From })
			stop := sort.Search(len(snapshot.Bars), func(i int) bool { return snapshot.Bars[i].T >= before })
			return slices.Clone(snapshot.Bars[start:stop])
		}
	}
	return nil
}

func (f *cachedBarFeed) InitialKlines(ctx context.Context, symbol, interval string, limit int, preview func([]market.Bar)) ([]market.Bar, error) {
	if preview != nil && limit > 0 && f.root != "" && ctx.Err() == nil {
		key := f.identity
		key.Symbol, key.Interval = symbol, interval
		file := key.path(f.root)
		lock := f.cache.lock(file)
		lock.Lock()
		snapshot, ok := f.read(key)
		var bars []market.Bar
		if ok {
			bars = cachedTail(snapshot, max(limit, fullPageBars))
		}
		lock.Unlock()
		if len(bars) >= limit && ctx.Err() == nil {
			preview(bars)
		}
	}
	return f.klines(ctx, symbol, interval, 0, limit, false)
}

func initialKlines(ctx context.Context, feed market.Feed, symbol, interval string, limit int, preview func([]market.Bar)) ([]market.Bar, error) {
	if f, ok := feed.(interface {
		InitialKlines(context.Context, string, string, int, func([]market.Bar)) ([]market.Bar, error)
	}); ok {
		return f.InitialKlines(ctx, symbol, interval, limit, preview)
	}
	return feed.Klines(ctx, symbol, interval, 0, limit)
}

func (f *cachedBarFeed) klines(ctx context.Context, symbol, interval string, end int64, limit int, fallback bool) ([]market.Bar, error) {
	if limit <= 0 || f.root == "" {
		return f.Feed.Klines(ctx, symbol, interval, end, limit)
	}
	request := *f
	request.ticket.Symbol = f.cache.ticket(f.identity.group()).Symbol
	f = &request
	key := f.identity
	key.Symbol, key.Interval = symbol, interval
	file := key.path(f.root)
	lock := f.cache.lock(file)
	if !lock.TryLock() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !lock.TryLock() {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-tick.C:
			}
		}
	}
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, ok := f.read(key)
	if end > 0 {
		if ok {
			if bars := cachedPage(snapshot, end, limit); bars != nil {
				return bars, nil
			}
		}
		got, err := f.Feed.Klines(ctx, symbol, interval, end, limit)
		if err != nil {
			return got, err
		}
		f.save(file, key, got, end)
		return got, nil
	}
	if ok {
		if cached := cachedLatest(snapshot, limit); cached != nil {
			if limit <= 2 {
				got, err := f.Feed.Klines(ctx, symbol, interval, 0, limit)
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if err != nil {
					if !fallback {
						return nil, err
					}
					return cached, nil
				}
				if len(got) == limit && validCacheBars(got) && got[0].T <= cached[len(cached)-1].T && got[len(got)-1].T >= cached[len(cached)-1].T {
					f.save(file, key, got, 0)
					merged := mergeKlines(snapshot.Bars, got)
					return slices.Clone(merged[len(merged)-min(limit, len(merged)):]), nil
				}
				return got, nil
			}
			// The newest bars, a closed one the cache has among them to tell
			// the feed has not adjusted its history since.
			probe, err := f.Feed.Klines(ctx, symbol, interval, 0, 3)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				if !fallback {
					return nil, err
				}
				return cached, nil
			}
			last := cached[len(cached)-1].T
			if len(probe) == 3 && (probe[1].T == last || probe[2].T == last) && validCacheBars(probe) && !revisedKlines(snapshot.Bars, probe) {
				f.save(file, key, probe, 0)
				merged := mergeKlines(snapshot.Bars, probe)
				return slices.Clone(merged[len(merged)-min(limit, len(merged)):]), nil
			}
		}
	}
	got, err := f.Feed.Klines(ctx, symbol, interval, 0, limit)
	if err != nil {
		return got, err
	}
	f.save(file, key, got, 0)
	return got, nil
}

func cachedPage(snapshot klineSnapshot, end int64, limit int) []market.Bar {
	stop := sort.Search(len(snapshot.Bars), func(i int) bool { return snapshot.Bars[i].T > end })
	if stop < limit {
		return nil
	}
	start := stop - limit
	if !spansCover(snapshot.Coverage, snapshot.Bars[start].T, end) {
		return nil
	}
	return slices.Clone(snapshot.Bars[start:stop])
}

func cachedLatest(snapshot klineSnapshot, limit int) []market.Bar {
	if len(snapshot.Bars) < limit {
		return nil
	}
	start := len(snapshot.Bars) - limit
	if !spansCover(snapshot.Coverage, snapshot.Bars[start].T, snapshot.Bars[len(snapshot.Bars)-1].T) {
		return nil
	}
	return slices.Clone(snapshot.Bars[start:])
}

// cachedTail is the newest bars, up to limit, as far back as they are covered
// without a gap.
func cachedTail(snapshot klineSnapshot, limit int) []market.Bar {
	n := len(snapshot.Bars)
	if n == 0 {
		return nil
	}
	last := snapshot.Bars[n-1].T
	for _, span := range snapshot.Coverage {
		if span.From <= last && last <= span.To {
			start := sort.Search(n, func(i int) bool { return snapshot.Bars[i].T >= span.From })
			return slices.Clone(snapshot.Bars[max(start, n-limit):])
		}
	}
	return nil
}

func (f *cachedBarFeed) save(file string, key klineCacheKey, got []market.Bar, end int64) {
	if len(got) == 0 || !validCacheBars(got) {
		return
	}
	c := f.cache
	c.disk.Lock()
	if !c.ticketValidLocked(key.group(), f.ticket) || !c.policy.members[key.Symbol] || c.policy.err != nil {
		c.disk.Unlock()
		return
	}
	if err := safeKlinePath(f.root, file); err != nil {
		c.policy.err = err
		c.disk.Unlock()
		return
	}
	if !c.admitLocked(key.group()) {
		c.disk.Unlock()
		return
	}
	now := c.nowLocked().UnixMilli()
	c.disk.Unlock()
	snapshot, ok := c.readLocked(file, key, false)
	if !ok || revisedKlines(snapshot.Bars, got) || repeatedKlines(key, mergeKlines(snapshot.Bars, got)) {
		snapshot = klineSnapshot{Version: klineCacheVersion, Key: key}
	}
	snapshot.Bars = mergeKlines(snapshot.Bars, got)
	// A page short of its limit has every bar from its first up to end as
	// well, but for those still to come.
	to := min(end, now)
	if end == 0 {
		to = got[len(got)-1].T
	}
	if got[0].T <= to {
		snapshot.Coverage = mergeKlineCoverage(snapshot.Coverage, klineCoverage{From: got[0].T, To: to})
	}
	snapshot, data, err := boundedKlineSnapshot(snapshot, c.maxBytes())
	if err != nil {
		return
	}
	c.disk.Lock()
	defer c.disk.Unlock()
	if !c.ticketValidLocked(key.group(), f.ticket) || !c.policy.members[key.Symbol] || c.policy.err != nil {
		return
	}
	if int64(len(data)) > c.maxBytes() {
		return
	}
	c.writeLocked(file, snapshot, data)
}

func boundedKlineSnapshot(snapshot klineSnapshot, limit int64) (klineSnapshot, []byte, error) {
	data, err := json.Marshal(snapshot)
	trimmed := false
	for err == nil && int64(len(data)) > limit {
		if len(snapshot.Bars) == 0 {
			return snapshot, nil, errors.New("kline cache metadata exceeds file limit")
		}
		excess := int64(len(data)) - limit
		drop := 0
		for excess > 0 && drop < len(snapshot.Bars) {
			bar, marshalErr := json.Marshal(snapshot.Bars[drop])
			if marshalErr != nil {
				return snapshot, nil, marshalErr
			}
			excess -= int64(len(bar) + 1)
			drop++
		}
		snapshot.Bars = snapshot.Bars[drop:]
		var coverage []klineCoverage
		if len(snapshot.Bars) > 0 {
			from := snapshot.Bars[0].T
			for _, span := range snapshot.Coverage {
				if span.To >= from {
					coverage = append(coverage, klineCoverage{From: max(span.From, from), To: span.To})
				}
			}
		}
		snapshot.Coverage = coverage
		trimmed = true
		data, err = json.Marshal(snapshot)
	}
	if trimmed {
		snapshot.Bars = slices.Clone(snapshot.Bars)
	}
	return snapshot, data, err
}

func (c *klineCache) store(file string, snapshot klineSnapshot) (klineSnapshot, bool) {
	c.disk.Lock()
	defer c.disk.Unlock()
	return c.storeLocked(file, snapshot)
}

func (c *klineCache) storeLocked(file string, snapshot klineSnapshot) (klineSnapshot, bool) {
	snapshot, data, err := boundedKlineSnapshot(snapshot, c.maxBytes())
	if err != nil {
		return snapshot, false
	}
	return c.writeLocked(file, snapshot, data)
}

func (c *klineCache) writeLocked(file string, snapshot klineSnapshot, data []byte) (klineSnapshot, bool) {
	if atomicKlineWrite(file, data) == nil {
		if info, err := os.Stat(file); err == nil {
			c.mu.Lock()
			c.recent = &klineMemory{file: file, info: info, snapshot: snapshot}
			c.mu.Unlock()
		}
		c.markKnown(file)
		return snapshot, true
	}
	return snapshot, false
}

// revisedKlines is whether got prices a bar old has closed, every one but
// its last, otherwise: the feed has adjusted its history since, as 前复权
// does after a dividend and a split does, and old no longer goes with it.
func revisedKlines(old, got []market.Bar) bool {
	if len(old) < 2 {
		return false
	}
	closed := old[:len(old)-1]
	for _, b := range got {
		i := sort.Search(len(closed), func(i int) bool { return closed[i].T >= b.T })
		if i < len(closed) && closed[i].T == b.T && (closed[i].O != b.O || closed[i].H != b.H || closed[i].L != b.L || closed[i].C != b.C) {
			return true
		}
	}
	return false
}

// repeatedKlines is whether bars have a period of key's twice: Yahoo's own
// and its backup's, which opened at other times up to v0.20.4.
func repeatedKlines(key klineCacheKey, bars []market.Bar) bool {
	y := market.Yahoo{RTH: key.Profile == "regular-hours", ETH: key.Profile == "extended-hours"}
	return key.Source == "Yahoo" && y.Repeats(key.Symbol, key.Interval, bars)
}

func mergeKlines(old, got []market.Bar) []market.Bar {
	byTime := make(map[int64]market.Bar, len(old)+len(got))
	for _, bar := range old {
		byTime[bar.T] = bar
	}
	for _, bar := range got {
		byTime[bar.T] = bar
	}
	out := make([]market.Bar, 0, len(byTime))
	for _, bar := range byTime {
		out = append(out, bar)
	}
	slices.SortFunc(out, func(a, b market.Bar) int { return cmp.Compare(a.T, b.T) })
	return out
}

func atomicKlineWrite(file string, data []byte) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kline-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, file)
}

func (c *klineCache) markKnown(file string) {
	c.mu.Lock()
	if c.known == nil {
		c.known = map[string]bool{}
	}
	c.known[file] = true
	c.mu.Unlock()
}

var _ market.Feed = (*cachedBarFeed)(nil)
