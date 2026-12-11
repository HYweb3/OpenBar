// Ported from https://github.com/zadescoxp/order-flow-screener (Apache-2.0, commit d65197f): hooks/useLiquidationHistory.ts and lib/render/liquidationHeatmap.ts, rewritten in Go and changed.

package main

import (
	"context"
	"math"
	"sort"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/lang"
	"candle/market"
)

// 订单流 › 爆仓价位热力图: where the positions opened over a window would be
// liquidated, by the model of deriv.BuildMap, drawn faintly behind the
// candles. It reads its own bars and open interest, Binance's at the
// window's period, whatever the chart's bars are.

// liqMapWindows are the windows the model runs over: the period of its
// bars and how many.
var liqMapWindows = []liqMapWindow{{"12h", "5m", 300_000, 144}, {"24h", "5m", 300_000, 288}, {"3d", "15m", 900_000, 288}, {"7d", "1h", 3_600_000, 168}}

type liqMapWindow struct {
	name, period string
	periodMs     int64
	bars         int
}

// liqMapBins are the rows of prices the map has.
const liqMapBins = 240

// liqMapState is the chart's map, worked out again as each period closes.
// Only the main thread touches it.
type liqMapState struct {
	sym  string
	gen  int
	win  int
	stop context.CancelFunc
	m    deriv.Map
	err  string
	rev  int64
}

// liqMapKind is 爆仓价位热力图（估算）. It has no plots: drawLiqMap draws it.
type liqMapKind struct{}

// liqMapWin is the window of the chart's first map, -1 for none.
func (a *application) liqMapWin() int {
	for _, ind := range a.indicators {
		if ind.Kind == "liqmap" && !ind.Hidden {
			if len(ind.Params) > 0 {
				return min(max(int(ind.Params[0]), 0), len(liqMapWindows)-1)
			}
			return 1
		}
	}
	return -1
}

func (liqMapKind) rev(a *application) int64 {
	win := a.liqMapWin()
	if win < 0 || !binancePerp(a.symbol) {
		return 0
	}
	if s := a.lmap; s != nil && s.sym == a.symbol && s.gen == a.gen && s.win == win {
		return s.rev
	}
	src, ok := a.derivsOf(a.symbol)
	if !ok {
		return 0
	}
	a.stopLiqMap()
	ctx, stop := context.WithCancel(context.Background())
	s := &liqMapState{sym: a.symbol, gen: a.gen, win: win, stop: stop}
	a.lmap = s
	c := a.cell
	a.spawn(func() {
		for {
			m, err := loadLiqMap(ctx, src, s.sym, liqMapWindows[win])
			if ctx.Err() != nil {
				return
			}
			a.postStream("", c, func() {
				if c.lmap != s {
					return
				}
				if err != nil {
					s.err = errText(err)
				} else {
					s.m, s.err = m, ""
				}
				s.rev++
			})
			// Again once the period after this one has closed, and Binance
			// has put out its open interest, some seconds after.
			p := liqMapWindows[win].periodMs
			now := time.Now().UnixMilli()
			wait := time.Duration(max((now/p+1)*p-now+20_000, 30_000)) * time.Millisecond
			if err != nil {
				wait = 30 * time.Second
			}
			if !sleep(ctx, wait) {
				return
			}
		}
	})
	return s.rev
}

func (liqMapKind) fill(*application, []market.Bar, []float64, [][]float64) {}

func (liqMapKind) status(a *application) (string, bool) { return perpStatus(a) }

func (a *application) stopLiqMap() {
	if a.lmap != nil {
		a.lmap.stop()
		a.lmap = nil
	}
}

// syncLiqMap stops the chart's map once it has none or shows another market.
func (a *application) syncLiqMap() {
	if s := a.lmap; s != nil && (s.sym != a.symbol || s.gen != a.gen || s.win != a.liqMapWin()) {
		a.stopLiqMap()
	}
}

// loadLiqMap reads a window's bars, with one more so that the first has a
// change of open interest, and its open interest, and runs the model.
func loadLiqMap(ctx context.Context, src derivSource, sym string, w liqMapWindow) (deriv.Map, error) {
	kl, err := src.Klines(ctx, sym, w.period, 0, w.bars+1)
	if err != nil {
		return deriv.Map{}, err
	}
	hist, err := src.OpenInterestHist(ctx, sym, w.period, 0, min(500, w.bars+1))
	if err != nil {
		return deriv.Map{}, err
	}
	bars := make([]deriv.LevelBar, 0, len(kl))
	for _, b := range kl {
		if b.H > 0 && b.L > 0 && b.C > 0 {
			bars = append(bars, deriv.LevelBar{T: b.T, H: b.H, L: b.L, C: b.C, V: b.V, Buy: b.Buy})
		}
	}
	samples := make([]deriv.OISample, len(hist))
	for i, h := range hist {
		samples[i] = deriv.OISample{T: h.T, OI: h.OI}
	}
	deriv.AttachOI(bars, samples, w.periodMs)
	r, ok := deriv.PriceRange(bars)
	if !ok || len(bars) < 2 {
		return deriv.Map{}, nil
	}
	return deriv.BuildMap(bars, r, liqMapBins), nil
}

// clusters are the strongest bands of the chart's map about price.
func (s *liqMapState) clusters(price float64) deriv.Clusters {
	return deriv.SummarizeClusters(s.m, price, 2)
}

// legend says it is a model's, and its strongest bands either side.
func (l liqMapKind) legend(a *application, k palette) []ui.Span {
	if !binancePerp(a.symbol) {
		return nil
	}
	s := a.lmap
	out := []ui.Span{span(lang.T("估算模型"), 12, k.amber, 0)}
	switch {
	case s == nil || s.rev == 0:
		return append(out, span("  "+lang.T("计算中…"), 12, k.muted, 0))
	case s.err != "":
		return append(out, span("  "+lang.F("未取得：%s", shorten(s.err, 60)), 12, k.down, 0))
	}
	bars := a.live()
	if len(bars) == 0 {
		return out
	}
	c := s.clusters(bars[len(bars)-1].C)
	if c.Above != nil {
		out = append(out, span("  "+lang.T("上方空头"), 12, k.muted, 0),
			span(" $"+formatVolume(c.Above.Notional)+" ≈ "+a.commaPrice(a.symbol, c.Above.Price), 12, k.upInk, 0))
	}
	if c.Below != nil {
		out = append(out, span("  "+lang.T("下方多头"), 12, k.muted, 0),
			span(" $"+formatVolume(c.Below.Notional)+" ≈ "+a.commaPrice(a.symbol, c.Below.Price), 12, k.downInk, 0))
	}
	return out
}

// The heatmap's colors, faint to strong: violet to amber.
var (
	liqMapLow  = mygostyle.Hex("#5e35b1")
	liqMapHigh = mygostyle.Hex("#ffca28")
)

// drawLiqMap draws the chart's map behind the candles: each of its columns
// over the time it stands for, the newest on to the right edge, each band
// of prices as strong as what waits there against the map's scale.
func (a *application) drawLiqMap(p *ui.Painter, plot ui.Rect, bars []market.Bar, x func(int) float32, sp float32, y func(float64) float32) {
	s := a.lmap
	if s == nil || s.m.Scale <= 0 || len(bars) == 0 || a.liqMapWin() < 0 {
		return
	}
	m := s.m
	ivMs := max(a.intervalMs(), 1)
	period := liqMapWindows[s.win].periodMs
	at := func(t int64) float32 { // where time t is on the chart
		i := sort.Search(len(bars), func(i int) bool { return bars[i].T > t }) - 1
		if i < 0 {
			return float32(math.Inf(-1))
		}
		return x(i) + (float32(t-bars[i].T)/float32(ivMs)-0.5)*sp
	}
	const levels = 16
	step := (m.Range.Max - m.Range.Min) / float64(m.Bins)
	for c, t := range m.Times {
		x0, x1 := at(t), at(t+period)
		if c == len(m.Times)-1 {
			x1 = plot.X + plot.W
		}
		if x1 < plot.X || x0 > plot.X+plot.W || math.IsInf(float64(x0), -1) {
			continue
		}
		col := m.Long[c*m.Bins : (c+1)*m.Bins]
		sh := m.Short[c*m.Bins : (c+1)*m.Bins]
		for b := 0; b < m.Bins; {
			lv := int(min(1, float64(col[b]+sh[b])/m.Scale) * levels)
			e := b + 1
			for e < m.Bins && int(min(1, float64(col[e]+sh[e])/m.Scale)*levels) == lv {
				e++
			}
			if lv > 0 {
				t := float32(lv) / levels
				top, bot := y(m.Range.Min+float64(e)*step), y(m.Range.Min+float64(b)*step)
				p.Fill(ui.Rect{X: x0, Y: top, W: max(x1-x0, 1), H: max(bot-top, 1)}, liqMapLow.Mix(liqMapHigh, t).Alpha(0.05+0.25*t), 0)
			}
			b = e
		}
	}
}
