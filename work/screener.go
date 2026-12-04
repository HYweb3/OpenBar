package main

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Live Watchlist Technical Scanner / Screener: scans every symbol in the active
// watchlist in parallel for Wilder RSI(14), MACD(12,26,9) histogram & recent
// crossover, EMA(20/50) trend structure, relative volume (RVOL), Bollinger(20,2)
// %B position, and a composite Buy/Sell rating, with filtering, column sorting,
// and one-click chart switching.

type screenerRating int

const (
	ratingStrongSell screenerRating = -2
	ratingSell       screenerRating = -1
	ratingNeutral    screenerRating = 0
	ratingBuy        screenerRating = 1
	ratingStrongBuy  screenerRating = 2
)

type screenerRow struct {
	Symbol    string
	Last      float64
	ChangePct float64
	RSI       float64
	MACDHist  float64
	RVOL      float64
	BBPos     float64
	MACDCross int
	EMATrend  int
	Score     int
	Rating    screenerRating
	Ready     bool
	Loading   bool
	Err       string
}

// screenerPrefs are the screener's bar size, filter and sort as last
// picked, kept in the settings.
type screenerPrefs struct {
	Interval, Filter, SortCol string `json:",omitempty"`
	SortDesc                  bool   `json:",omitempty"`
}

type screenerState struct {
	Open    bool
	Rows    []screenerRow
	Gen     int
	stop    context.CancelFunc
	fetchFn func(ctx context.Context, sym, iv string) ([]market.Bar, error)
}

var screenerIntervals = []string{"5m", "15m", "1h", "4h", "1d"}

var screenerFilters = []option{
	{"", "全部"},
	{"buy", "买入"},
	{"sell", "卖出"},
	{"oversold", "超卖 RSI<30"},
	{"overbought", "超买 RSI>70"},
	{"rvol", "放量 >1.5x"},
}

var refreshIcon = svg("<path d='M13 8a5 5 0 1 1-1.3-3.4'/><path d='M13 2.5v2.8h-2.8'/>")

type screenerCol struct {
	key, label string
	w          float32
	align      ui.Align
}

var screenerCols = []screenerCol{
	{"sym", "品种", 0, ui.Start},
	{"last", "最新价", 96, ui.End},
	{"chg", "涨跌", 72, ui.End},
	{"rsi", "RSI(14)", 66, ui.End},
	{"macd", "MACD", 88, ui.Center},
	{"ema", "EMA 趋势", 92, ui.Center},
	{"rvol", "量比", 64, ui.End},
	{"rating", "综合评级", 104, ui.Center},
}

// evaluateScreenerRow computes technical indicators and composite Buy/Sell
// rating for sym from completed/historical OHLCV bars.
func evaluateScreenerRow(sym string, bars []market.Bar) screenerRow {
	return evaluateScreenerRowAt(sym, bars, 0, 0)
}

// evaluateScreenerRowAt computes technical indicators and composite rating for
// sym at wall-clock time nowMs on bars of length ivMs. When the newest bar is
// still early in its forming period (<15% elapsed) and has not yet surpassed
// the previous completed bar's volume, RVOL uses the just-completed candle so
// top-of-hour scans do not collapse to 0.0x across every symbol.
func evaluateScreenerRowAt(sym string, bars []market.Bar, ivMs, nowMs int64) screenerRow {
	row := screenerRow{
		Symbol:    sym,
		Last:      math.NaN(),
		ChangePct: math.NaN(),
		RSI:       math.NaN(),
		MACDHist:  math.NaN(),
		RVOL:      math.NaN(),
		BBPos:     math.NaN(),
		Rating:    ratingNeutral,
		Ready:     true,
	}
	n := len(bars)
	if n == 0 {
		return row
	}
	last := bars[n-1]
	row.Last = last.C
	if n >= 2 && bars[n-2].C != 0 {
		row.ChangePct = (last.C - bars[n-2].C) / bars[n-2].C * 100
	}

	closeSrc := func(i int) float64 { return bars[i].C }

	// Wilder RSI(14).
	rsiOut := [][]float64{make([]float64, n), make([]float64, n), make([]float64, n)}
	calcRSI(bars, closeSrc, []float64{14}, rsiOut, 0)
	row.RSI = rsiOut[0][n-1]

	// EMA(20) and EMA(50).
	ema20Out := [][]float64{make([]float64, n)}
	calcEMA(bars, closeSrc, []float64{20}, ema20Out, 0)
	e20 := ema20Out[0][n-1]

	ema50Out := [][]float64{make([]float64, n)}
	calcEMA(bars, closeSrc, []float64{50}, ema50Out, 0)
	e50 := ema50Out[0][n-1]

	if !math.IsNaN(e20) {
		switch {
		case last.C > e20 && !math.IsNaN(e50) && e20 > e50:
			row.EMATrend = 2
		case last.C > e20:
			row.EMATrend = 1
		case last.C < e20 && !math.IsNaN(e50) && e20 < e50:
			row.EMATrend = -2
		case last.C < e20:
			row.EMATrend = -1
		}
	}

	// MACD(12, 26, 9) histogram and recent crossover within the last 3 bars.
	macdOut := [][]float64{
		make([]float64, n), make([]float64, n), make([]float64, n),
		make([]float64, n), make([]float64, n),
	}
	calcMACD(bars, closeSrc, []float64{12, 26, 9}, macdOut, 0)
	hist := macdOut[2]
	row.MACDHist = hist[n-1]
	for i := max(1, n-3); i < n; i++ {
		prevH, curH := hist[i-1], hist[i]
		if math.IsNaN(prevH) || math.IsNaN(curH) {
			continue
		}
		if prevH <= 0 && curH > 0 {
			row.MACDCross = 1
		} else if prevH >= 0 && curH < 0 {
			row.MACDCross = -1
		}
	}

	// Relative volume: target bar volume divided by mean of its prior 20 bars.
	rvolIdx := n - 1
	if ivMs > 0 && nowMs > 0 && n >= 22 {
		if elapsed := nowMs - last.T; elapsed >= 0 && elapsed < ivMs*15/100 && last.V < bars[n-2].V {
			rvolIdx = n - 2
		}
	}
	if rvolIdx >= 20 {
		sumV := 0.0
		for i := rvolIdx - 20; i < rvolIdx; i++ {
			sumV += bars[i].V
		}
		if avgV := sumV / 20; avgV > 0 {
			row.RVOL = bars[rvolIdx].V / avgV
		}
	}

	// Bollinger(20, 2) %B position: (C - lower) / (upper - lower).
	bollOut := [][]float64{make([]float64, n), make([]float64, n), make([]float64, n)}
	calcBOLL(bars, closeSrc, []float64{20, 2}, bollOut, 0)
	upper, lower := bollOut[1][n-1], bollOut[2][n-1]
	if !math.IsNaN(upper) && !math.IsNaN(lower) && upper > lower {
		row.BBPos = (last.C - lower) / (upper - lower)
	}

	// Composite Score and Rating.
	score := row.EMATrend
	if !math.IsNaN(row.MACDHist) {
		if row.MACDHist > 0 {
			score++
		} else if row.MACDHist < 0 {
			score--
		}
	}
	score += row.MACDCross
	if !math.IsNaN(row.RSI) {
		switch {
		case row.RSI < 35 || (row.RSI >= 55 && row.RSI <= 70):
			score++
		case row.RSI > 75 || (row.RSI >= 30 && row.RSI <= 45):
			score--
		}
	}
	row.Score = score
	switch {
	case score >= 3:
		row.Rating = ratingStrongBuy
	case score >= 1:
		row.Rating = ratingBuy
	case score <= -3:
		row.Rating = ratingStrongSell
	case score <= -1:
		row.Rating = ratingSell
	default:
		row.Rating = ratingNeutral
	}
	return row
}

func (a *application) openScreener() {
	a.toolsMenu = false
	a.scr.Open = true
	if a.set.Screener.Interval == "" {
		if slices.Contains(screenerIntervals, a.interval) {
			a.set.Screener.Interval = a.interval
		} else {
			a.set.Screener.Interval = "1h"
		}
	}
	if a.set.Screener.SortCol == "" {
		a.set.Screener.SortCol = "rating"
		a.set.Screener.SortDesc = true
	}
	a.runScreener()
}

func (a *application) closeScreener() {
	a.scr.Open = false
	a.scr.Gen++
	if a.scr.stop != nil {
		a.scr.stop()
		a.scr.stop = nil
	}
}

func (a *application) runScreener() {
	if a.scr.stop != nil {
		a.scr.stop()
		a.scr.stop = nil
	}
	a.scr.Gen++
	gen := a.scr.Gen
	if a.set.Screener.Interval == "" {
		a.set.Screener.Interval = "1h"
	}
	iv := a.set.Screener.Interval

	watched := a.watchedSymbols()
	syms := make([]string, 0, len(watched)+1)
	if a.symbol != "" && !slices.Contains(watched, a.symbol) {
		syms = append(syms, a.symbol)
	}
	for _, s := range watched {
		if s != "" && !slices.Contains(syms, s) {
			syms = append(syms, s)
		}
	}

	type scanJob struct {
		idx  int
		sym  string
		feed market.Feed
	}

	rows := make([]screenerRow, len(syms))
	var jobs []scanJob
	fetchFn := a.scr.fetchFn

	ivObj, _ := intervalOf(iv)
	ivMs := ivObj.ms
	nowMs := time.Now().UnixMilli() + a.clock

	for i, sym := range syms {
		if cached := a.loadedCellBars(sym, iv); len(cached) > 0 {
			rows[i] = evaluateScreenerRowAt(sym, cached, ivMs, nowMs)
			continue
		}
		rows[i] = screenerRow{
			Symbol:    sym,
			Last:      math.NaN(),
			ChangePct: math.NaN(),
			RSI:       math.NaN(),
			MACDHist:  math.NaN(),
			RVOL:      math.NaN(),
			BBPos:     math.NaN(),
			Loading:   true,
		}
		var feed market.Feed
		if fetchFn == nil {
			feed = a.barFeed(sym)
		}
		jobs = append(jobs, scanJob{idx: i, sym: sym, feed: feed})
	}
	a.scr.Rows = rows
	if len(jobs) == 0 {
		return
	}

	ctx, stop := context.WithCancel(context.Background())
	a.scr.stop = stop

	ch := make(chan scanJob, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)

	const maxWorkers = 4
	workers := min(maxWorkers, len(jobs))
	for range workers {
		a.spawn(func() {
			for job := range ch {
				if ctx.Err() != nil {
					return
				}
				var (
					bars []market.Bar
					err  error
				)
				if fetchFn != nil {
					bars, err = fetchFn(ctx, job.sym, iv)
				} else {
					reqCtx, reqCancel := context.WithTimeout(ctx, 12*time.Second)
					bars, err = job.feed.Klines(reqCtx, job.sym, iv, 0, 120)
					reqCancel()
				}
				if ctx.Err() != nil {
					return
				}
				var row screenerRow
				if err != nil {
					row = screenerRow{
						Symbol:    job.sym,
						Last:      math.NaN(),
						ChangePct: math.NaN(),
						RSI:       math.NaN(),
						MACDHist:  math.NaN(),
						RVOL:      math.NaN(),
						BBPos:     math.NaN(),
						Err:       shorten(errText(err), 80),
					}
				} else {
					row = evaluateScreenerRowAt(job.sym, bars, ivMs, time.Now().UnixMilli()+a.clock)
				}
				idx := job.idx
				a.post(func() {
					if a.scr.Gen != gen || idx < 0 || idx >= len(a.scr.Rows) {
						return
					}
					a.scr.Rows[idx] = row
				})
			}
		})
	}
}

func (a *application) loadedCellBars(sym, iv string) []market.Bar {
	for _, cl := range a.cells {
		if cl.symbol == sym && cl.interval == iv && !cl.loading {
			if bars := cl.live(); len(bars) > 0 {
				return bars
			}
		}
	}
	return nil
}

func matchesScreenerFilter(r screenerRow, filter string) bool {
	if filter == "" {
		return true
	}
	if !r.Ready {
		return false
	}
	switch filter {
	case "buy":
		return r.Rating >= ratingBuy
	case "sell":
		return r.Rating <= ratingSell
	case "oversold":
		return !math.IsNaN(r.RSI) && r.RSI < 30
	case "overbought":
		return !math.IsNaN(r.RSI) && r.RSI > 70
	case "rvol":
		return !math.IsNaN(r.RVOL) && r.RVOL >= 1.5
	}
	return true
}

func macdSortRank(r screenerRow) (int, float64) {
	rank := 0
	switch {
	case r.MACDCross > 0:
		rank = 2
	case r.MACDCross < 0:
		rank = -2
	case !math.IsNaN(r.MACDHist) && r.MACDHist > 0:
		rank = 1
	case !math.IsNaN(r.MACDHist) && r.MACDHist < 0:
		rank = -1
	}
	norm := math.NaN()
	if !math.IsNaN(r.MACDHist) && !math.IsNaN(r.Last) && r.Last != 0 {
		norm = r.MACDHist / r.Last
	}
	return rank, norm
}

func cmpFloatNaNLast(x, y float64, desc bool) int {
	xn, yn := math.IsNaN(x), math.IsNaN(y)
	switch {
	case xn && yn:
		return 0
	case xn:
		return 1
	case yn:
		return -1
	}
	d := cmp.Compare(x, y)
	if desc {
		return -d
	}
	return d
}

func (a *application) screenerVisibleRows() []screenerRow {
	out := make([]screenerRow, 0, len(a.scr.Rows))
	for _, r := range a.scr.Rows {
		if matchesScreenerFilter(r, a.set.Screener.Filter) {
			out = append(out, r)
		}
	}
	col, desc := a.set.Screener.SortCol, a.set.Screener.SortDesc
	if col == "" {
		return out
	}
	slices.SortStableFunc(out, func(x, y screenerRow) int {
		if x.Ready != y.Ready {
			if x.Ready {
				return -1
			}
			return 1
		}
		if !x.Ready && !y.Ready {
			if x.Loading != y.Loading {
				if x.Loading {
					return -1
				}
				return 1
			}
			return strings.Compare(x.Symbol, y.Symbol)
		}
		var d int
		switch col {
		case "sym":
			d = strings.Compare(x.Symbol, y.Symbol)
			if desc {
				d = -d
			}
		case "last":
			d = cmpFloatNaNLast(x.Last, y.Last, desc)
		case "chg":
			d = cmpFloatNaNLast(x.ChangePct, y.ChangePct, desc)
		case "rsi":
			d = cmpFloatNaNLast(x.RSI, y.RSI, desc)
		case "macd":
			rx, nx := macdSortRank(x)
			ry, ny := macdSortRank(y)
			if d = cmp.Compare(rx, ry); d != 0 && desc {
				d = -d
			}
			if d == 0 {
				d = cmpFloatNaNLast(nx, ny, desc)
			}
		case "ema":
			d = cmp.Compare(x.EMATrend, y.EMATrend)
			if desc {
				d = -d
			}
		case "rvol":
			d = cmpFloatNaNLast(x.RVOL, y.RVOL, desc)
		case "rating":
			if d = cmp.Compare(x.Rating, y.Rating); d != 0 && desc {
				d = -d
			}
			if d == 0 {
				if d = cmp.Compare(x.Score, y.Score); d != 0 && desc {
					d = -d
				}
			}
			if d == 0 {
				d = cmpFloatNaNLast(x.ChangePct, y.ChangePct, desc)
			}
		}
		if d != 0 {
			return d
		}
		return strings.Compare(x.Symbol, y.Symbol)
	})
	return out
}

func (a *application) toggleScreenerSort(col string) {
	if a.set.Screener.SortCol == col {
		a.set.Screener.SortDesc = !a.set.Screener.SortDesc
	} else {
		a.set.Screener.SortCol = col
		a.set.Screener.SortDesc = col != "sym"
	}
	a.save()
}

func screenerRatingBadge(r screenerRating, t *ui.Theme, k palette) (text string, bg, border, ink ui.Color, weight int) {
	switch r {
	case ratingStrongBuy:
		return lang.T("强烈买入"), k.up.Alpha(0.24), k.up.Alpha(0.55), k.upInk, 700
	case ratingBuy:
		return lang.T("买入"), k.up.Alpha(0.13), ui.Color{}, k.upInk, 600
	case ratingSell:
		return lang.T("卖出"), k.down.Alpha(0.13), ui.Color{}, k.downInk, 600
	case ratingStrongSell:
		return lang.T("强烈卖出"), k.down.Alpha(0.24), k.down.Alpha(0.55), k.downInk, 700
	default:
		return lang.T("中性"), k.field, ui.Color{}, t.TextMuted, 500
	}
}

func screenerMACDBadge(r screenerRow, t *ui.Theme, k palette) (text string, bg, ink ui.Color, weight int) {
	switch {
	case r.MACDCross > 0:
		return lang.T("金叉"), k.up.Alpha(0.2), k.upInk, 600
	case r.MACDCross < 0:
		return lang.T("死叉"), k.down.Alpha(0.2), k.downInk, 600
	case !math.IsNaN(r.MACDHist) && r.MACDHist > 0:
		return lang.T("多头"), k.up.Alpha(0.1), k.upInk, 500
	case !math.IsNaN(r.MACDHist) && r.MACDHist < 0:
		return lang.T("空头"), k.down.Alpha(0.1), k.downInk, 500
	default:
		return "—", ui.Color{}, t.TextMuted, 400
	}
}

func screenerEMABadge(trend int, t *ui.Theme, k palette) (text string, bg, ink ui.Color, weight int) {
	switch {
	case trend >= 2:
		return lang.T("多头排列"), k.up.Alpha(0.16), k.upInk, 600
	case trend <= -2:
		return lang.T("空头排列"), k.down.Alpha(0.16), k.downInk, 600
	default:
		return lang.T("震荡|趋势"), k.field, t.TextMuted, 500
	}
}

// screenerDialog renders the Live Watchlist Technical Scanner modal.
func (a *application) screenerDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.scr.Open {
		if a.scr.stop != nil {
			a.scr.stop()
			a.scr.stop = nil
		}
		return
	}
	ww, wh := c.Size()
	ui.DialogBase(c.Key("screener-dialog"), &a.scr.Open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(min(920, ww-48)).Height(min(660, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("技术扫描器"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "技术扫描器", "关闭扫描器", a.closeScreener)

			// Controls bar: interval pills + Refresh button + scanned status.
			done := 0
			for _, r := range a.scr.Rows {
				if !r.Loading {
					done++
				}
			}
			ui.Row(c.Key("scr-controls")).FillWidth().Shrink(0).Padding(0, 24, 10, 24).Gap(6).AlignItems(ui.Center).Children(func() {
				for _, iv := range screenerIntervals {
					chosen := a.set.Screener.Interval == iv
					b := ui.ButtonBase(c.Key("scr-iv-" + iv)).Height(28).PaddingX(10).Center().Radius(6).Cursor(ui.CursorPointer).Label(iv)
					ink := t.TextMuted
					switch {
					case chosen:
						b.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
						ink = k.accent
					case b.Hovered():
						b.Background(k.hover).Border(1, k.line)
						ink = t.Text
					default:
						b.Background(k.field).Border(1, k.line)
					}
					if b.Children(func() {
						fixedText(c, ui.Span{Text: iv, Size: 12, Weight: 600, Color: ink, Features: "tnum"})
					}).Clicked() && !chosen {
						nextIv := iv
						a.afterBuild(func() {
							a.set.Screener.Interval = nextIv
							a.save()
							a.runScreener()
						})
					}
				}
				ref := ui.ButtonBase(c.Key("scr-refresh")).Height(28).PaddingX(10).Margin(0, 0, 0, 6).Center().Radius(6).
					Cursor(ui.CursorPointer).Background(k.field).Border(1, k.line).
					Label(lang.T("刷新")).Tooltip(lang.T("重新扫描自选列表"))
				if ref.Hovered() {
					ref.Background(k.hover)
				}
				if ref.Children(func() {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, refreshIcon).Size(13, 13).TextColor(t.Text)
						fixedText(c, ui.Span{Text: lang.T("刷新"), Size: 12, Weight: 500, Color: t.Text})
					})
				}).Clicked() {
					a.afterBuild(a.runScreener)
				}
				ui.Box(c).Grow(1)
				ui.Text(c, lang.F("已扫描 %d/%d", done, len(a.scr.Rows))).
					FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
			})

			// Filter pills row.
			ui.Row(c.Key("scr-filters")).FillWidth().Shrink(0).Padding(0, 24, 10, 24).Gap(6).AlignItems(ui.Center).Children(func() {
				for _, f := range screenerFilters {
					chosen := a.set.Screener.Filter == f.key
					cnt := 0
					for _, r := range a.scr.Rows {
						if matchesScreenerFilter(r, f.key) {
							cnt++
						}
					}
					lbl := lang.T(f.label)
					pill := ui.ButtonBase(c.Key("scr-filter-" + f.key)).Height(26).PaddingX(10).Center().Radius(13).
						Cursor(ui.CursorPointer).Label(lbl)
					ink, cntCol := t.TextMuted, k.muted
					switch {
					case chosen:
						pill.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
						ink, cntCol = k.accent, k.accent.Alpha(0.85)
					case pill.Hovered():
						pill.Background(k.hover).Border(1, k.line)
						ink = t.Text
					default:
						pill.Background(k.field).Border(1, k.line)
					}
					if pill.Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							fixedText(c, ui.Span{Text: lbl, Size: 12, Weight: 500, Color: ink})
							if cnt > 0 || f.key == "" {
								fixedText(c, ui.Span{Text: fmt.Sprintf("%d", cnt), Size: 11, Weight: 500, Color: cntCol, Features: "tnum"})
							}
						})
					}).Clicked() && a.set.Screener.Filter != f.key {
						a.set.Screener.Filter = f.key
						a.save()
					}
				}
			})

			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)

			// Clickable sortable table headers.
			ui.Row(c.Key("scr-header")).FillWidth().Height(32).Shrink(0).Padding(0, 24).Gap(8).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
				for _, col := range screenerCols {
					lbl := lang.T(col.label)
					active := a.set.Screener.SortCol == col.key
					hdr := ui.Row(c.Key("scr-sort-" + col.key)).FillHeight().AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(lbl)
					if col.w > 0 {
						hdr.Width(col.w).Shrink(0)
					} else {
						hdr.Grow(1).MinWidth(140)
					}
					switch col.align {
					case ui.End:
						hdr.Justify(ui.End)
					case ui.Center:
						hdr.Justify(ui.Center)
					}
					fg := t.TextMuted
					if active || hdr.Hovered() {
						fg = t.Text
					}
					display := lbl
					if active {
						if a.set.Screener.SortDesc {
							display += " ▼"
						} else {
							display += " ▲"
						}
					}
					if hdr.Children(func() {
						ui.Text(c, display).FontSize(11.5).FontWeight(map[bool]int{true: 600, false: 500}[active]).TextColor(fg).SingleLine()
					}).Clicked() {
						a.toggleScreenerSort(col.key)
					}
				}
			})

			// Scrollable result rows.
			visible := a.screenerVisibleRows()
			ui.Scroll(c.Key("scr-rows")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				if len(visible) == 0 {
					msg := lang.T("当前筛选条件下没有匹配的品种")
					if len(a.scr.Rows) == 0 {
						msg = lang.T("自选列表为空，请先添加品种")
					}
					ui.Column(c).FillWidth().Padding(48, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Text(c, msg).FontSize(13).TextColor(t.TextMuted).TextAlign(ui.Center)
					})
					return
				}
				ui.Column(c).FillWidth().Padding(2, 0, 8, 0).Children(func() {
					for _, r := range visible {
						a.screenerResultRow(c, t, k, r)
					}
				})
			})

			// Footer.
			ui.Row(c).FillWidth().Height(52).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).
				BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				ui.Text(c, lang.T("点击任意一行切换到对应品种与周期")).FontSize(12).TextColor(t.TextMuted).Grow(1).SingleLine()
				if ui.PrimaryButton(c.Key("scr-close"), lang.T("关闭")).Clicked() {
					a.closeScreener()
				}
			})
		})
	})
	if !a.scr.Open && a.scr.stop != nil {
		a.scr.stop()
		a.scr.stop = nil
	}
}

func (a *application) screenerResultRow(c *ui.Context, t *ui.Theme, k palette, r screenerRow) {
	base, quote := a.names(r.Symbol)
	tag := exchangeTag(r.Symbol)
	head, sub := a.after(r.Symbol), tag
	if market.IsListed(r.Symbol) {
		head, sub = "", strings.TrimSpace(a.after(r.Symbol))
	}
	rowName := base + suffix(quote)
	if market.IsPerp(r.Symbol) {
		rowName += ".P"
	}
	if tag != "" {
		rowName += " " + tag
	}
	row := ui.Row(c.Key("scr-row-"+r.Symbol)).FillWidth().Height(42).Shrink(0).Padding(0, 24).Gap(8).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.5)).
		Cursor(ui.CursorPointer).Label(lang.F("切换到 %s", rowName))
	if !math.IsNaN(r.BBPos) {
		row.Tooltip(fmt.Sprintf("%s · BB %%B %.0f%%", rowName, r.BBPos*100))
	} else if r.Err != "" {
		row.Tooltip(r.Err)
	}
	switch {
	case r.Symbol == a.symbol && a.set.Screener.Interval == a.interval:
		row.Background(k.chosen.Alpha(0.5))
	case row.Hovered():
		row.Background(k.hover)
	}
	row.Children(func() {
		// Symbol column.
		ui.Row(c).Grow(1).MinWidth(140).Gap(8).AlignItems(ui.Center).Children(func() {
			a.symIcon(c, r.Symbol, 20)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.RichText(c,
					ui.Span{Text: base, Size: 13, Weight: 600, Color: k.text},
					ui.Span{Text: head, Size: 11.5, Color: t.TextMuted},
				).SingleLine().MinWidth(0)
				if sub != "" {
					ui.Text(c, sub).FontSize(10.5).TextColor(t.TextMuted).SingleLine().MinWidth(0)
				}
			})
		})

		if r.Loading {
			ui.Text(c, lang.T("加载中…")).FontSize(12).TextColor(t.TextMuted).Shrink(0).SingleLine()
			return
		}
		if r.Err != "" {
			ui.Text(c, lang.T("扫描失败")).FontSize(12).TextColor(k.downInk).Shrink(0).SingleLine()
			return
		}

		// Last price.
		priceTxt := "—"
		if !math.IsNaN(r.Last) {
			priceTxt = a.commaPrice(r.Symbol, r.Last)
		}
		ui.Text(c, priceTxt).FontSize(13).FontWeight(500).FontFeatures("tnum").TextColor(t.Text).
			Width(96).Shrink(0).TextAlign(ui.End).SingleLine()

		// Change %.
		chgTxt, chgCol := "—", t.TextMuted
		if !math.IsNaN(r.ChangePct) {
			chgTxt, chgCol = pctText(r.ChangePct, 2), k.move(r.ChangePct)
		}
		ui.Text(c, chgTxt).FontSize(12.5).FontFeatures("tnum").TextColor(chgCol).
			Width(72).Shrink(0).TextAlign(ui.End).SingleLine()

		// RSI(14).
		rsiTxt, rsiCol, rsiW := "—", t.TextMuted, 400
		if !math.IsNaN(r.RSI) {
			rsiTxt = fmt.Sprintf("%.1f", r.RSI)
			rsiCol = t.Text
			switch {
			case r.RSI < 30:
				rsiCol, rsiW = k.upInk, 600
			case r.RSI > 70:
				rsiCol, rsiW = k.downInk, 600
			}
		}
		ui.Text(c, rsiTxt).FontSize(12.5).FontWeight(rsiW).FontFeatures("tnum").TextColor(rsiCol).
			Width(66).Shrink(0).TextAlign(ui.End).SingleLine()

		// MACD badge.
		macdTxt, macdBg, macdInk, macdW := screenerMACDBadge(r, t, k)
		ui.Row(c).Width(88).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			if macdBg.A == 0 {
				ui.Text(c, macdTxt).FontSize(12).TextColor(macdInk).SingleLine()
				return
			}
			ui.Box(c).Padding(2, 8).Radius(4).Background(macdBg).Children(func() {
				ui.Text(c, macdTxt).FontSize(11.5).FontWeight(macdW).TextColor(macdInk).SingleLine()
			})
		})

		// EMA trend badge.
		emaTxt, emaBg, emaInk, emaW := screenerEMABadge(r.EMATrend, t, k)
		ui.Row(c).Width(92).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Padding(2, 8).Radius(4).Background(emaBg).Children(func() {
				ui.Text(c, emaTxt).FontSize(11.5).FontWeight(emaW).TextColor(emaInk).SingleLine()
			})
		})

		// Relative volume (RVOL).
		rvolTxt, rvolCol, rvolW := "—", t.TextMuted, 400
		if !math.IsNaN(r.RVOL) {
			rvolTxt = fmt.Sprintf("%.1fx", r.RVOL)
			if r.RVOL >= 1.5 {
				rvolCol, rvolW = k.amber, 600
			} else {
				rvolCol = t.Text
			}
		}
		ui.Text(c, rvolTxt).FontSize(12.5).FontWeight(rvolW).FontFeatures("tnum").TextColor(rvolCol).
			Width(64).Shrink(0).TextAlign(ui.End).SingleLine()

		// Composite Rating badge.
		ratTxt, ratBg, ratBorder, ratInk, ratW := screenerRatingBadge(r.Rating, t, k)
		ui.Row(c).Width(104).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			badge := ui.Box(c).Padding(3, 10).Radius(11).Background(ratBg)
			if ratBorder.A > 0 {
				badge.Border(1, ratBorder)
			}
			badge.Children(func() {
				ui.Text(c, ratTxt).FontSize(11.5).FontWeight(ratW).TextColor(ratInk).SingleLine()
			})
		})
	})

	if row.Clicked() {
		sym, iv := r.Symbol, a.set.Screener.Interval
		a.afterBuild(func() {
			a.closeScreener()
			a.openSynced(sym, iv)
		})
	}
}
