package main

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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
	Window                    bool   `json:",omitempty"` // in a window of its own
}

type screenerState struct {
	Open     bool
	Rows     []screenerRow
	Gen      int
	revision int
	stop     context.CancelFunc
	fetchFn  func(ctx context.Context, sym, iv string) ([]market.Bar, error)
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
	align      mygostyle.Alignment
}

var screenerCols = []screenerCol{
	{"sym", "品种", 0, mygostyle.Start},
	{"last", "最新价", 96, mygostyle.End},
	{"chg", "涨跌", 72, mygostyle.End},
	{"rsi", "RSI(14)", 66, mygostyle.End},
	{"macd", "MACD", 88, mygostyle.Center},
	{"ema", "EMA 趋势", 92, mygostyle.Center},
	{"rvol", "量比", 64, mygostyle.End},
	{"rating", "综合评级", 104, mygostyle.Center},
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
	defer a.publishUI()
	a.setPopup(&a.toolsMenu, false)
	if i := slices.IndexFunc(a.panels, func(p *panelWindow) bool { return p.kind == "screener" }); i >= 0 {
		if os := a.panels[i].os; os != nil {
			os.Focus()
		}
		return
	}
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
	defer a.publishUI()
	a.scr.Open = false
	a.scr.Rows = nil
	a.scr.revision++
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
	a.scr.revision++
	a.publishUI()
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
				if err != nil && len(bars) == 0 {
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
					a.scr.revision++
					a.publishUI()
				})
			}
		})
	}
}

func (a *application) loadedCellBars(sym, iv string) []market.Bar {
	for _, cl := range a.windowCells() {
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

func screenerRatingBadge(r screenerRating, t *ui.Theme, k palette) (text string, bg, border, ink mygostyle.Color, weight int) {
	switch r {
	case ratingStrongBuy:
		return lang.T("强烈买入"), k.up.Alpha(0.24), k.up.Alpha(0.55), k.up, 700
	case ratingBuy:
		return lang.T("买入"), k.up.Alpha(0.13), mygostyle.Color{}, k.up, 600
	case ratingSell:
		return lang.T("卖出"), k.down.Alpha(0.13), mygostyle.Color{}, k.down, 600
	case ratingStrongSell:
		return lang.T("强烈卖出"), k.down.Alpha(0.24), k.down.Alpha(0.55), k.down, 700
	default:
		return lang.T("中性"), k.field, mygostyle.Color{}, t.TextMuted, 500
	}
}

func screenerMACDBadge(r screenerRow, t *ui.Theme, k palette) (text string, bg, ink mygostyle.Color, weight int) {
	switch {
	case r.MACDCross > 0:
		return lang.T("金叉"), k.up.Alpha(0.2), k.up, 600
	case r.MACDCross < 0:
		return lang.T("死叉"), k.down.Alpha(0.2), k.down, 600
	case !math.IsNaN(r.MACDHist) && r.MACDHist > 0:
		return lang.T("多头"), k.up.Alpha(0.1), k.up, 500
	case !math.IsNaN(r.MACDHist) && r.MACDHist < 0:
		return lang.T("空头"), k.down.Alpha(0.1), k.down, 500
	default:
		return "—", mygostyle.Color{}, t.TextMuted, 400
	}
}

func screenerEMABadge(trend int, t *ui.Theme, k palette) (text string, bg, ink mygostyle.Color, weight int) {
	switch {
	case trend >= 2:
		return lang.T("多头排列"), k.up.Alpha(0.16), k.up, 600
	case trend <= -2:
		return lang.T("空头排列"), k.down.Alpha(0.16), k.down, 600
	default:
		return lang.T("震荡|趋势"), k.field, t.TextMuted, 500
	}
}

// screenerDialog renders the Live Watchlist Technical Scanner modal.
func (a *application) screenerDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.scr.Open {
		if a.scr.stop != nil && !a.set.Screener.Window {
			a.scr.stop()
			a.scr.stop = nil
		}
		return
	}
	size := c.Size()
	dialogBase(&a.scr.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(920, size.Get().Width-48) })).Style(mygostyle.Height(func() float32 { return min(660, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("技术扫描器"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "技术扫描器", "关闭扫描器", a.closeScreener)

			a.screenerBody(t, k)
			// Footer.
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(52), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text(lang.T("点击任意一行切换到对应品种与周期")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.SingleLine(true))
				ui.Button(lang.T("独立窗口")).Key("scr-window").Tooltip(lang.T("放到单独的窗口，可以拖到另一个显示器")).OnClick(func() {
					a.scr.Open, a.set.Screener.Window = false, true
					a.save()
				})
				ui.PrimaryButton(lang.T("关闭")).Key("scr-close").OnClick(func() {
					a.closeScreener()
				})
			})
		})
	}, a.closeScreener)
	if !a.scr.Open && a.scr.stop != nil && !a.set.Screener.Window {
		a.scr.stop()
		a.scr.stop = nil
	}
}

// screenerBody is the scanner's bar sizes, filters and rows, in its dialog or
// its window.
func (a *application) screenerBody(t *ui.Theme, k palette) {
	type tableState struct {
		prefs    screenerPrefs
		revision int
	}
	state := modelValue(a, func() tableState { return tableState{a.set.Screener, a.scr.revision} })
	ui.DynamicOn(state.Get, func(tableState) {
		// Controls bar: interval pills + Refresh button + scanned status.
		done := 0
		for _, r := range a.scr.Rows {
			if !r.Loading {
				done++
			}
		}
		ui.Row().Key("scr-controls").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 10, 24), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			for _, iv := range screenerIntervals {
				chosen := a.set.Screener.Interval == iv
				b := ui.ButtonBase().Key("scr-iv-"+iv).Style(mygostyle.Height(28), mygostyle.Padding(0, 10, 0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(iv)
				ink := t.TextMuted
				switch {
				case chosen:
					b.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
					ink = k.accent
				default:
					b.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))

					b.Style(mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
				}
				b.Children(func() {
					fixedText(ui.Span{Text: iv, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(ink), mygostyle.FontFeatures("tnum"))})
				}).OnClick(func() {
					if !chosen {
						nextIv := iv
						a.set.Screener.Interval = nextIv
						a.save()
						a.runScreener()
					}
				})
			}
			ref := ui.ButtonBase().Key("scr-refresh").Style(mygostyle.Height(28), mygostyle.Padding(0, 10, 0, 10), mygostyle.Margin(mygostyle.Pad(0, 0, 0, 6).Logical()), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line)).
				Label(lang.T("刷新")).Tooltip(lang.T("重新扫描自选列表"))
			ref.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			ref.Children(func() {
				ui.Row().Style(mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Icon(refreshIcon).Style(mygostyle.Width(13), mygostyle.Height(13), mygostyle.TextColor(t.Text))
					fixedText(ui.Span{Text: lang.T("刷新"), Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text))})
				})
			}).OnClick(func() {
				a.runScreener()
			})
			ui.Box().Style(mygostyle.Grow(1))
			ui.Text(lang.F("已扫描 %d/%d", done, len(a.scr.Rows))).
				Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
		})

		// Filter pills row.
		ui.Row().Key("scr-filters").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 24, 10, 24), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			for _, f := range screenerFilters {
				chosen := a.set.Screener.Filter == f.key
				cnt := 0
				for _, r := range a.scr.Rows {
					if matchesScreenerFilter(r, f.key) {
						cnt++
					}
				}
				lbl := lang.T(f.label)
				pill := ui.ButtonBase().Key("scr-filter-"+f.key).Style(mygostyle.Height(26), mygostyle.Padding(0, 10, 0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(13), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lbl)
				ink, cntCol := t.TextMuted, k.muted
				switch {
				case chosen:
					pill.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
					ink, cntCol = k.accent, k.accent.Alpha(0.85)
				default:
					pill.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))

					pill.Style(mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
				}
				pill.Children(func() {
					ui.Row().Style(mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
						fixedText(ui.Span{Text: lbl, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(ink))})
						if cnt > 0 || f.key == "" {
							fixedText(ui.Span{Text: fmt.Sprintf("%d", cnt), Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.FontWeight(500), mygostyle.TextColor(cntCol), mygostyle.FontFeatures("tnum"))})
						}
					})
				}).OnClick(func() {
					if a.set.Screener.Filter != f.key {
						a.set.Screener.Filter = f.key
						a.save()
					}
				})
			}
		})

		ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))

		// Clickable sortable table headers.
		ui.Row().Key("scr-header").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
			for _, col := range screenerCols {
				lbl := lang.T(col.label)
				active := a.set.Screener.SortCol == col.key
				hdr := ui.Row().Key("scr-sort-"+col.key).Style(mygostyle.Height(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lbl)
				if col.w > 0 {
					hdr.Style(mygostyle.Width(col.w), mygostyle.Shrink(0))
				} else {
					hdr.Style(mygostyle.Grow(1), mygostyle.MinWidth(140))
				}
				switch col.align {
				case mygostyle.End:
					hdr.Style(mygostyle.Justify(mygostyle.End))
				case mygostyle.Center:
					hdr.Style(mygostyle.Justify(mygostyle.Center))
				}
				fg := t.TextMuted
				hdr.Group()
				if active {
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
				hdr.Children(func() {
					ui.Text(display).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Weight(map[bool]int{true: 600, false: 500}[active])), mygostyle.TextColor(fg), mygostyle.SingleLine(true))
				}).OnClick(func() {
					a.toggleScreenerSort(col.key)
				})
			}
		})

		// Scrollable result rows.
		visible := a.screenerVisibleRows()
		ui.ScrollView().Key("scr-rows").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
			if len(visible) == 0 {
				msg := lang.T("当前筛选条件下没有匹配的品种")
				if len(a.scr.Rows) == 0 {
					msg = lang.T("自选列表为空，请先添加品种")
				}
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(48, 24), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
					ui.Text(msg).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
				})
				return
			}
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(2, 0, 8, 0)).Children(func() {
				for _, r := range visible {
					a.screenerResultRow(t, k, r)
				}
			})
		})

	})
}

func (a *application) screenerResultRow(t *ui.Theme, k palette, r screenerRow) {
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
	row := ui.Row().Key("scr-row-"+r.Symbol).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(42), mygostyle.NoShrink(true), mygostyle.Padding(0, 24), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line.Alpha(0.5)), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(0, 0, 1, 0)).Label(lang.F("切换到 %s", rowName))
	if !math.IsNaN(r.BBPos) {
		row.Tooltip(fmt.Sprintf("%s · BB %%B %.0f%%", rowName, r.BBPos*100))
	} else if r.Err != "" {
		row.Tooltip(r.Err)
	}
	switch {
	case r.Symbol == a.symbol && a.set.Screener.Interval == a.interval:
		row.Style(mygostyle.Background(k.chosen.Alpha(0.5)))
	default:
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	row.Children(func() {
		// Symbol column.
		ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(140), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			a.symIcon(r.Symbol, 20)
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Children(func() {
				ui.RichText(func() {
					ui.Text(base).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(k.text))
					ui.Text(head).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted))
				}).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				if sub != "" {
					ui.Text(sub).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.MinWidth(0))
				}
			})
		})

		if r.Loading {
			ui.Text(lang.T("加载中…")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
			return
		}
		if r.Err != "" {
			ui.Text(lang.T("扫描失败")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
			return
		}

		// Last price.
		priceTxt := "—"
		if !math.IsNaN(r.Last) {
			priceTxt = a.commaPrice(r.Symbol, r.Last)
		}
		ui.Text(priceTxt).Style(mygostyle.FontSize(13), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.Text), mygostyle.Width(96), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))

		// Change %.
		chgTxt, chgCol := "—", t.TextMuted
		if !math.IsNaN(r.ChangePct) {
			chgTxt, chgCol = pctText(r.ChangePct, 2), k.move(r.ChangePct)
		}
		ui.Text(chgTxt).Style(mygostyle.FontSize(12.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(chgCol), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))

		// RSI(14).
		rsiTxt, rsiCol, rsiW := "—", t.TextMuted, 400
		if !math.IsNaN(r.RSI) {
			rsiTxt = fmt.Sprintf("%.1f", r.RSI)
			rsiCol = t.Text
			switch {
			case r.RSI < 30:
				rsiCol, rsiW = k.up, 600
			case r.RSI > 70:
				rsiCol, rsiW = k.down, 600
			}
		}
		ui.Text(rsiTxt).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Weight(rsiW)), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(rsiCol), mygostyle.Width(66), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))

		// MACD badge.
		macdTxt, macdBg, macdInk, macdW := screenerMACDBadge(r, t, k)
		ui.Row().Style(mygostyle.Width(88), mygostyle.NoShrink(true), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
			if macdBg.A == 0 {
				ui.Text(macdTxt).Style(mygostyle.FontSize(12), mygostyle.TextColor(macdInk), mygostyle.SingleLine(true))
				return
			}
			ui.Box().Style(mygostyle.Padding(2, 8), mygostyle.Radius(4), mygostyle.Background(macdBg)).Children(func() {
				ui.Text(macdTxt).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Weight(macdW)), mygostyle.TextColor(macdInk), mygostyle.SingleLine(true))
			})
		})

		// EMA trend badge.
		emaTxt, emaBg, emaInk, emaW := screenerEMABadge(r.EMATrend, t, k)
		ui.Row().Style(mygostyle.Width(92), mygostyle.NoShrink(true), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Box().Style(mygostyle.Padding(2, 8), mygostyle.Radius(4), mygostyle.Background(emaBg)).Children(func() {
				ui.Text(emaTxt).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Weight(emaW)), mygostyle.TextColor(emaInk), mygostyle.SingleLine(true))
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
		ui.Text(rvolTxt).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Weight(rvolW)), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(rvolCol), mygostyle.Width(64), mygostyle.NoShrink(true), mygostyle.TextAlign(mygostyle.End), mygostyle.SingleLine(true))

		// Composite Rating badge.
		ratTxt, ratBg, ratBorder, ratInk, ratW := screenerRatingBadge(r.Rating, t, k)
		ui.Row().Style(mygostyle.Width(104), mygostyle.NoShrink(true), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
			badge := ui.Box().Style(mygostyle.Padding(3, 10), mygostyle.Radius(11), mygostyle.Background(ratBg))
			if ratBorder.A > 0 {
				badge.Style(mygostyle.BorderWidth(1), mygostyle.BorderColor(ratBorder))
			}
			badge.Children(func() {
				ui.Text(ratTxt).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(mygostyle.Weight(ratW)), mygostyle.TextColor(ratInk), mygostyle.SingleLine(true))
			})
		})
	})

	row.OnClick(func() {
		sym, iv := r.Symbol, a.set.Screener.Interval
		a.closeScreener()
		a.openSynced(sym, iv)
	})
}
