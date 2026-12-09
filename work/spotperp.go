// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): lib/engine/spotPerpCvd.ts, rewritten in Go and changed.

package main

import (
	"context"
	"math"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
)

// Spot against perpetual: the same coin's aggressive flow split by market,
// in quote notional so a spot coin and a perpetual one weigh the same. The
// chart's market's trades come from its stream (footprint.go), the other
// market's from a stream of their own; both from when the kind was shown.
const (
	spKeep     = 6 * 3600      // the 1-second bars kept: six hours
	spLate     = 30            // a late trade finds its second among this many newest bars
	spLead     = 1.5           // a market leads with at least this many times the other's net
	spNoise    = 0.1           // a side under this share of the larger's net is noise
	spWindowMs = 5 * 60 * 1000 // the stretch the leader is judged over
)

// spBar is a second's net aggressive flow, bought less sold, and volume,
// in quote notional, by market; its price the last perpetual trade's, else
// the last spot one's.
type spBar struct {
	t                int64
	spot, perp       float64
	spotVol, perpVol float64
	price            float64
	perpPriced       bool
}

// spotPerp is a chart's spot against perpetual flow: the main thread's.
type spotPerp struct {
	gen    int
	paired string // the other market
	stop   context.CancelFunc
	bars   []spBar // a second each, oldest first
	since  int64   // when it began, Unix ms
	rev    int64
}

// add counts trades of the spot pair or the perpetual into their seconds.
func (s *spotPerp) add(trades []market.Trade, perp bool) {
	for _, t := range trades {
		v := t.Price * t.Qty
		if v <= 0 {
			continue
		}
		b := s.barAt(t.T - t.T%1000)
		if b == nil {
			continue
		}
		signed := v
		if !t.Buy {
			signed = -v
		}
		if perp {
			b.perp, b.perpVol, b.price, b.perpPriced = b.perp+signed, b.perpVol+v, t.Price, true
		} else {
			b.spot, b.spotVol = b.spot+signed, b.spotVol+v
			if !b.perpPriced {
				b.price = t.Price
			}
		}
	}
	if len(trades) > 0 {
		s.rev = tradeRevs.Add(1)
	}
}

// barAt is the second from t: the newest, a new one after it, or a late
// one's among the spLate newest, made in place; nil for older.
func (s *spotPerp) barAt(t int64) *spBar {
	n := len(s.bars)
	if n == 0 || t > s.bars[n-1].t {
		var price float64
		if n > 0 {
			price = s.bars[n-1].price
		}
		s.bars = append(s.bars, spBar{t: t, price: price})
		if over := len(s.bars) - spKeep; over > 0 {
			s.bars = s.bars[over:]
		}
		return &s.bars[len(s.bars)-1]
	}
	for i, seen := n-1, 0; i >= 0 && seen < spLate; i, seen = i-1, seen+1 {
		switch b := &s.bars[i]; {
		case b.t == t:
			return b
		case b.t < t:
			s.bars = append(s.bars[:i+1], append([]spBar{{t: t, price: b.price}}, s.bars[i+1:]...)...)
			return &s.bars[i+1]
		}
	}
	return nil
}

// spSummary is the net flow by market over a stretch, and who led it: 1
// spot, -1 the perpetual, 0 neither by spLead (or no flow: none); and
// whether the two went the same way, a side under spNoise of the other's
// counting as none.
type spSummary struct {
	spot, perp float64
	leader     int
	none       bool
	diverging  bool
}

func summarizeSpotPerp(bars []spBar, windowMs int64) (s spSummary) {
	if len(bars) == 0 {
		s.none = true
		return s
	}
	end := bars[len(bars)-1].t
	for i := len(bars) - 1; i >= 0 && bars[i].t > end-windowMs; i-- {
		s.spot += bars[i].spot
		s.perp += bars[i].perp
	}
	sa, pa := math.Abs(s.spot), math.Abs(s.perp)
	switch {
	case sa == 0 && pa == 0:
		s.none = true
	case sa >= pa*spLead:
		s.leader = 1
	case pa >= sa*spLead:
		s.leader = -1
	}
	floor := max(sa, pa) * spNoise
	s.diverging = sa > floor && pa > floor && (s.spot > 0) != (s.perp > 0)
	return s
}

// pairedOf is the market a spot pair or perpetual is paired with.
func pairedOf(sym string) string {
	if market.IsPerp(sym) {
		return strings.TrimSuffix(sym, ".P")
	}
	return sym + ".P"
}

// syncSpotPerp streams the other market's trades while the chart shows
// the spot against perpetual kind, its own coming from its stream.
func (a *application) syncSpotPerp() {
	var tf tradeFeed
	want := a.wanted().paired && a.fp != nil
	if want {
		tf, want = a.tradesOf(pairedOf(a.symbol))
	}
	if a.sp != nil && (!want || a.sp.gen != a.gen) {
		a.sp.stop()
		a.sp = nil
	}
	if !want || a.sp != nil {
		return
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithCancel(parent)
	paired := pairedOf(a.symbol)
	s := &spotPerp{gen: a.gen, paired: paired, stop: stop, since: time.Now().UnixMilli()}
	a.sp = s
	c, perp := a.cell, market.IsPerp(paired)
	pace := spotTradePace
	if perp {
		pace = perpTradePace
	}
	// The stream as the footprint's, its holes filled; what it would tell
	// the footprint of them is not the flow's.
	deliver := func(trades []market.Trade, _ func(*footprint)) {
		a.post(func() {
			if c.sp == s {
				s.add(trades, perp)
			}
		})
	}
	anchor := make(chan market.Trade, 1)
	a.spawn(func() { streamTrades(ctx, tf, paired, pace, anchor, deliver) })
}

// spotPerpKind draws both markets' CVD.
type spotPerpKind struct{}

func (spotPerpKind) wants() liveWant { return liveWant{trades: true, paired: true} }

func (spotPerpKind) rev(a *application) int64 {
	if a.sp == nil {
		return 0
	}
	return a.sp.rev
}

// fill is each bar's running sums of the seconds up to its end, from the
// first second, by market.
func (spotPerpKind) fill(a *application, bars []market.Bar, _ []float64, out [][]float64) {
	s := a.sp
	if s == nil || len(s.bars) == 0 {
		return
	}
	iv := a.intervalMs()
	j := 0
	var spot, perp float64
	last := s.bars[len(s.bars)-1].t
	for i, b := range bars {
		if b.T+iv <= s.bars[0].t || b.T > last {
			for j < len(s.bars) && s.bars[j].t < b.T+iv {
				j++
			}
			continue
		}
		for ; j < len(s.bars) && s.bars[j].t < b.T+iv; j++ {
			spot, perp = spot+s.bars[j].spot, perp+s.bars[j].perp
		}
		out[0][i], out[1][i] = spot, perp
	}
}

// status says who leads the last five minutes, and whether they agree.
func (spotPerpKind) status(a *application) (string, bool) {
	_, own := a.tradesOf(a.symbol)
	_, other := a.tradesOf(pairedOf(a.symbol))
	if !own || !other {
		return lang.T("需要同一个币的币安现货和永续"), false
	}
	s := a.sp
	if s == nil || len(s.bars) == 0 {
		return lang.T("载入成交中…"), true
	}
	var spotVol, perpVol float64
	for _, b := range s.bars {
		spotVol, perpVol = spotVol+b.spotVol, perpVol+b.perpVol
	}
	switch {
	case spotVol == 0:
		return lang.T("还没有现货成交"), true
	case perpVol == 0:
		return lang.T("还没有永续成交"), true
	}
	sum := summarizeSpotPerp(s.bars, spWindowMs)
	lead := map[int]string{1: "现货领先", -1: "永续领先", 0: "势均力敌"}[sum.leader]
	if sum.none {
		lead = "无成交"
	}
	way := "同向"
	if sum.diverging {
		way = "背离"
	}
	return lang.F("近 5 分钟%s · %s · 记录自 %s", lang.T(lead), lang.T(way), time.UnixMilli(s.since).Format("15:04")), true
}
