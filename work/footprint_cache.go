package main

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"candle/market"
)

// fpCacheDays is how many UTC days of a market's footprint the cache keeps,
// the newest.
const fpCacheDays = 7

// fpCacheVersion is the cache's layout: a file of another is read as none.
// 2 added the bars' order flow.
const fpCacheVersion = 2

// fpCacheFile is the bars of a footprint whose every trade was in and which
// had closed, one stretch [From, To) of them, as the cache keeps it.
type fpCacheFile struct {
	V    int          `json:"v"`
	Step float64      `json:"step"`
	IvMs int64        `json:"ivMs"`
	From int64        `json:"from"`
	To   int64        `json:"to"`
	Bars []fpCacheBar `json:"bars"`
}

type fpCacheBar struct {
	T     int64         `json:"t"`
	First [2]int64      `json:"f"` // the oldest trade's id and time
	Rows  [][3]float64  `json:"r"` // price/step, sold, bought
	N     int           `json:"n"`
	PQ    [2]float64    `json:"pq"` // Σ price×qty, Σ price²×qty
	Big   [2][3]float64 `json:"b"`  // the largest trade bought, then sold: time, price, qty
}

// footprintCache is the file a market's footprint in bars ivMs long, rows
// step high, is cached in.
func (a *application) footprintCache(sym string, ivMs int64, step float64) string {
	return a.marketCacheFile("footprint-" + sym + "-" + strconv.FormatInt(ivMs, 10) + "-" + strconv.FormatFloat(step, 'g', -1, 64) + ".json")
}

// readFootprintCache is the cached stretch of bars in file, as an island,
// if it is of bars ivMs long and rows step high.
func readFootprintCache(file string, ivMs int64, step float64) (fpIsland, map[int64]*fpBar, bool) {
	if file == "" {
		return fpIsland{}, nil, false
	}
	footprintWrites.Lock()
	c := footprintWrites.latest[file]
	footprintWrites.Unlock()
	if c == nil {
		data, err := os.ReadFile(file)
		c = new(fpCacheFile)
		if err != nil || json.Unmarshal(data, c) != nil {
			return fpIsland{}, nil, false
		}
	}
	if c.V != fpCacheVersion || c.Step != step || c.IvMs != ivMs || c.From >= c.To || len(c.Bars) == 0 {
		return fpIsland{}, nil, false
	}
	s := fpIsland{from: c.From, to: c.To}
	bars := make(map[int64]*fpBar, len(c.Bars))
	for _, cb := range c.Bars {
		if cb.T < c.From || cb.T >= c.To || cb.T%ivMs != 0 {
			return fpIsland{}, nil, false
		}
		b := &fpBar{cells: make([]fpCell, 0, len(cb.Rows)), first: market.Trade{ID: cb.First[0], T: cb.First[1]},
			N: cb.N, PQ: cb.PQ[0], P2Q: cb.PQ[1]}
		if big := cb.Big[0]; big[2] > 0 {
			b.bigBuy = market.Trade{T: int64(big[0]), Price: big[1], Qty: big[2], Buy: true}
		}
		if big := cb.Big[1]; big[2] > 0 {
			b.bigSell = market.Trade{T: int64(big[0]), Price: big[1], Qty: big[2]}
		}
		for _, r := range cb.Rows {
			b.cells = append(b.cells, fpCell{int64(r[0]), fpRow{Bid: r[1], Ask: r[2]}})
			b.Sell += r[1]
			b.Buy += r[2]
		}
		// Version 2 files written from maps can have rows in any order.
		slices.SortFunc(b.cells, func(a, b fpCell) int { return cmp.Compare(a.key, b.key) })
		bars[cb.T] = b
		if s.first.ID == 0 || b.first.ID != 0 && b.first.ID < s.first.ID {
			s.first = b.first
		}
	}
	return s, bars, true
}

// cacheable is the stretch of bars the footprint has every trade of and
// that have closed: from the first bar after since to the one the newest
// trade is in, the last a dropped stream's hole leaves whole, the newest
// fpCacheDays UTC days of them.
func (fp *footprint) cacheable() (from, to int64) {
	iv := fp.ivMs
	if iv <= 0 || fp.since == math.MaxInt64 {
		return 0, 0
	}
	to = fp.newest - fp.newest%iv
	if fp.holes > 0 {
		to = min(to, fp.hole-fp.hole%iv)
	}
	from = math.MinInt64
	if fp.since != math.MinInt64 {
		from = fp.since + 1
		if r := from % iv; r != 0 {
			from += iv - r
		}
	}
	end := to - 1
	from = max(from, end-end%dayMs-(fpCacheDays-1)*dayMs)
	return from, to
}

// While a write is pending, reopening the chart can read the latest snapshot.
var footprintWrites = struct {
	sync.Mutex
	latest map[string]*fpCacheFile
}{latest: make(map[string]*fpCacheFile)}

// saveFootprint copies closed bars before their owner resumes receiving trades.
func (a *application) saveFootprint(fp *footprint) {
	if fp.cache == "" {
		return
	}
	from, to := fp.cacheable()
	if from >= to || [2]int64{from, to} == fp.saved {
		return
	}
	c := &fpCacheFile{V: fpCacheVersion, Step: fp.step, IvMs: fp.ivMs, From: from, To: to,
		Bars: make([]fpCacheBar, 0, min(int64(len(fp.bars)), (to-from)/fp.ivMs))}
	for t := from; t < to; t += fp.ivMs {
		b := fp.bars[t]
		if b == nil {
			continue
		}
		b.seal()
		cb := fpCacheBar{T: t, First: [2]int64{b.first.ID, b.first.T}, Rows: make([][3]float64, 0, len(b.cells)),
			N: b.N, PQ: [2]float64{b.PQ, b.P2Q}, Big: [2][3]float64{
				{float64(b.bigBuy.T), b.bigBuy.Price, b.bigBuy.Qty}, {float64(b.bigSell.T), b.bigSell.Price, b.bigSell.Qty}}}
		for _, r := range b.cells {
			cb.Rows = append(cb.Rows, [3]float64{float64(r.key), r.Bid, r.Ask})
		}
		c.Bars = append(c.Bars, cb)
	}
	if len(c.Bars) == 0 {
		return
	}
	file := fp.cache
	if a.spawn == nil {
		if err := c.write(file); err != nil {
			return
		}
	} else {
		footprintWrites.Lock()
		running := footprintWrites.latest[file] != nil
		footprintWrites.latest[file] = c
		footprintWrites.Unlock()
		if !running {
			a.spawn(func() { flushFootprint(file) })
		}
	}
	fp.saved, fp.savedAt = [2]int64{from, to}, time.Now()
}

func (c *fpCacheFile) write(file string) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return writeAtomic(file, data, 0o644)
}

func flushFootprint(file string) {
	footprintWrites.Lock()
	for {
		c := footprintWrites.latest[file]
		footprintWrites.Unlock()
		c.write(file)
		footprintWrites.Lock()
		if footprintWrites.latest[file] == c {
			delete(footprintWrites.latest, file)
			footprintWrites.Unlock()
			return
		}
	}
}
