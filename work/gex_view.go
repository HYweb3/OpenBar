package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const (
	gexWidth        = 380
	gexPollInterval = 60 * time.Second
)

var gexIcon = svg("<path d='M1.5 13.5h13'/><path d='M2 12.5C5 12.5 5.5 3 8 3s3 9.5 6 9.5'/>")

// gexState is the GEX panel's Deribit snapshot and its polling. coin is the
// coin followed ("BTC", "ETH", "" for a market without options); report is
// the last good one, kept through failures. All fields belong to the UI
// thread; polls hand back through a.post, guarded by gen.
type gexState struct {
	coin      string
	report    gexReport
	err       string
	loading   bool
	gen       int
	stop      context.CancelFunc
	fetchFn   func(ctx context.Context, currency string) ([]market.Option, error)
	pollEvery time.Duration // 0 uses gexPollInterval; <0 fetches once (for synchronous tests)
}

// gexCoin is the coin of sym whose Deribit options the GEX shows: BTC or
// ETH priced in dollars on any exchange, spot or perpetual; "" otherwise.
func (a *application) gexCoin(sym string) string {
	base, quote := a.names(sym)
	if base != "BTC" && base != "ETH" {
		return ""
	}
	switch quote {
	case "USDT", "USDC", "FDUSD", "TUSD", "USD1", "DAI", "USD":
		return base
	}
	return ""
}

func (a *application) stopGEX() {
	a.gex.gen++
	if a.gex.stop != nil {
		a.gex.stop()
		a.gex.stop = nil
	}
	a.gex.loading = false
}

func (a *application) toggleGEX() {
	a.setPopup(&a.toolsMenu, false)
	a.set.GEX = !a.set.GEX
	a.save()
	a.syncGEX()
}

func (a *application) refreshGEX() {
	a.stopGEX()
	a.gex.coin = ""
	a.syncGEX()
}

// syncGEX follows the active chart's coin while the panel is open, and
// stops following otherwise.
func (a *application) syncGEX() {
	coin := ""
	if a.set.GEX {
		coin = a.gexCoin(a.symbol)
	}
	if coin == a.gex.coin && (a.gex.stop != nil || coin == "") {
		return
	}
	a.stopGEX()
	a.gex.coin, a.gex.err = coin, ""
	if coin == "" {
		return
	}
	if a.gex.report.currency != coin {
		a.gex.report = gexReport{}
	}
	a.gex.loading = true
	gen := a.gex.gen
	ctx, stop := context.WithCancel(context.Background())
	a.gex.stop = stop
	fetchFn, httpClient, every := a.gex.fetchFn, a.bin.HTTP, cmp.Or(a.gex.pollEvery, gexPollInterval)
	a.spawn(func() { a.pollGEX(ctx, gen, coin, fetchFn, httpClient, every) })
}

func (a *application) pollGEX(ctx context.Context, gen int, coin string,
	fetchFn func(context.Context, string) ([]market.Option, error), httpClient *http.Client, every time.Duration) {
	fetchOnce := func() {
		var (
			opts []market.Option
			err  error
		)
		if fetchFn != nil {
			opts, err = fetchFn(ctx, coin)
		} else {
			rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			opts, err = market.DeribitOptions(rctx, httpClient, coin)
			cancel()
		}
		if err == nil && len(opts) == 0 {
			err = errors.New("Deribit: no " + coin + " options")
		}
		var rep gexReport
		if err == nil {
			rep = buildGEX(coin, opts, time.Now())
		}
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if a.gex.gen != gen || a.gex.coin != coin {
				return
			}
			defer a.publishUI()
			a.gex.loading = false
			if err != nil {
				a.gex.err = shorten(errText(err), 120)
				return
			}
			a.gex.report, a.gex.err = rep, ""
		})
	}
	fetchOnce()
	if every < 0 || ctx.Err() != nil {
		return
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fetchOnce()
		}
	}
}

// gexMoney is dollars as millions: "12.3", "-0.42", "" for none, "0"
// for less than $5,000.
func gexMoney(v float64) string {
	m := v / 1e6
	switch a := math.Abs(m); {
	case v == 0:
		return ""
	case a < 0.005:
		return "0"
	case a >= 100:
		return fmt.Sprintf("%.0f", m)
	case a >= 1:
		return fmt.Sprintf("%.1f", m)
	}
	return fmt.Sprintf("%.2f", m)
}

// gexAge says how old the data is.
func gexAge(at, now time.Time) string {
	if m := int(now.Sub(at) / time.Minute); m >= 1 {
		return lang.F("数据 %d 分钟前", m)
	}
	return lang.T("刚刚更新")
}

func gexLevelName(l gexLevel) string {
	switch l.kind {
	case gexCallRes:
		return lang.T("看涨阻力")
	case gexPutSup:
		return lang.T("看跌支撑")
	case gexMagnet:
		return lang.T("磁吸")
	}
	return fmt.Sprintf("GEX %d", l.rank)
}

// gexInk is the color of a GEX: the rising color for positive, the falling
// for negative.
func gexInk(v float64, k palette) s.Color {
	if v < 0 {
		return k.down
	}
	return k.up
}

// gexPanel is the docked GEX side panel: the gamma regime, and each strike's
// net GEX by expiry group around the price.
func (a *application) gexPanel(t *ui.Theme, k palette) {
	if coin := a.gexCoin(a.symbol); coin != a.gex.coin {
		a.syncGEX()
	}
	type panelState struct {
		sym, err string
		at       time.Time
		loading  bool
	}
	state := modelValue(a, func() panelState { return panelState{a.symbol, a.gex.err, a.gex.report.at, a.gex.loading} })
	ui.DynamicOn(state.Get, func(panelState) {
		coin := a.gexCoin(a.symbol)
		panel(ui.Column().Key("gex-panel"), k).Style(s.Width(gexWidth), s.Height(s.Fill), s.NoShrink(true)).
			Label(lang.T("期权 Gamma（GEX）")).Children(func() {
			r := a.gex.report
			a.gexHeader(t, k, coin, r)
			if coin == "" {
				ui.Column().Key("gex-unsupported").Style(s.Grow(1), s.Width(s.Fill), s.Padding(24, 18), s.Gap(10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(gexIcon).Style(s.Width(28), s.Height(28), s.TextColor(t.TextMuted.Alpha(0.55)))
					ui.Text(lang.T("GEX 只支持 BTC、ETH（数据来自 Deribit 期权）")).
						Style(s.FontSize(12.5), s.TextColor(t.TextMuted), s.TextAlign(s.Center))
				})
				return
			}
			if r.currency != coin {
				ui.Column().Key("gex-waiting").Style(s.Grow(1), s.Width(s.Fill), s.Padding(24, 18), s.Gap(10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					if a.gex.err == "" {
						ui.Text(lang.T("正在加载 Deribit 期权…")).Style(s.FontSize(12.5), s.TextColor(t.TextMuted), s.SingleLine(true))
						return
					}
					ui.Text(lang.T("期权数据加载失败")).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(t.Text), s.SingleLine(true))
					ui.Text(a.gex.err).Style(s.FontSize(11.5), s.TextColor(t.TextMuted), s.MaxWidth(300), s.TextAlign(s.Center))
					ui.Button(lang.T("重试")).Key("gex-retry").OnClick(func() {
						a.refreshGEX()
					})
				})
				return
			}
			a.gexRegime(t, k, r)
			a.gexTable(t, k, r)
			if a.gex.err != "" {
				ui.Row().Key("gex-stale").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(5, 10), s.Gap(6), s.Align(s.Center), s.Background(k.field), s.BorderColor(k.line), s.BorderWidth(1, 0, 0, 0)).Children(func() {
					ui.Text(gexAge(r.at, time.Now())+" · "+a.gex.err).Style(s.FontSize(10.5), s.TextColor(k.down), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Button(lang.T("重试")).Key("gex-stale-retry").OnClick(func() {
						a.refreshGEX()
					})
				})
			}
			ui.Column().Key("gex-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 10), s.BorderColor(k.line), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text(lang.T("假设做市商买入看涨、卖出看跌：看涨记正，看跌记负。单位：百万美元 / 价格变动 1%。")).
					Style(s.FontSize(10), s.TextColor(t.TextMuted))
			})
		})
	})
}

func (a *application) gexHeader(t *ui.Theme, k palette, coin string, r gexReport) {
	ui.Row().Key("gex-header").Style(s.Width(s.Fill), s.Height(36), s.NoShrink(true), s.Padding(s.Pad(0, 8, 0, 12).Logical()), s.Gap(6), s.Align(s.Center), s.BorderColor(k.line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(lang.T("期权 Gamma（GEX）")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(t.Text), s.NoShrink(true), s.SingleLine(true))
		sub := ""
		if coin != "" {
			sub = coin + " · Deribit"
			if r.currency == coin {
				sub += " · " + gexAge(r.at, time.Now())
			}
		}
		ui.Text(sub).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if coin != "" {
			ref := ui.ButtonBase().Key("gex-refresh").Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T("刷新期权数据")).Tooltip(lang.T("刷新期权数据"))
			ref.Style(s.Hover(s.Background(k.hover)))
			ref.Children(func() {
				ui.Icon(refreshIcon).Style(s.Width(13), s.Height(13), s.TextColor(t.TextMuted))
			})
			ref.OnClick(func() {
				a.refreshGEX()
			})
		}
		cls := ui.ButtonBase().Key("gex-close").Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer)).Label(lang.T("关闭期权 Gamma")).Tooltip(lang.T("关闭期权 Gamma"))
		cls.Style(s.Hover(s.Background(k.hover)))
		cls.Children(func() {
			ui.Icon(clearIcon).Style(s.Width(12), s.Height(12), s.TextColor(t.TextMuted))
		})
		cls.OnClick(func() {
			a.toggleGEX()
		})
	})
}

// gexRegime is the dealers' gamma at the price, whether it damps or
// amplifies moves, and where it flips.
func (a *application) gexRegime(t *ui.Theme, k palette, r gexReport) {
	state, ink := lang.T("正 Gamma · 波动被压制"), k.up
	if r.atPrice < 0 {
		state, ink = lang.T("负 Gamma · 波动被放大"), k.down
	}
	pct := func(p float64) string { return pctText((p/r.spot-1)*100, 1) }
	flip := lang.T("±30% 内没有")
	if r.flip > 0 {
		flip = fmt.Sprintf("%s  %s", a.commaPrice(a.symbol, r.flip), pct(r.flip))
	}
	ui.Column().Key("gex-regime").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 10), s.Gap(5), s.BorderColor(k.line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Key("gex-state").Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 8), s.Align(s.Center), s.Radius(4), s.Background(ink.Alpha(0.16))).Children(func() {
			ui.Text(state).Style(s.FontSize(12), s.FontWeight(700), s.TextColor(ink), s.SingleLine(true))
		})
		line := func(key, name, value string, col s.Color) {
			ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(name).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.Grow(1), s.SingleLine(true))
				ui.Text(value).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(col), s.SingleLine(true))
			})
		}
		line("gex-spot", lang.T("指数价"), a.commaPrice(a.symbol, r.spot), t.Text)
		line("gex-at-price", lang.T("现价处 Gamma（百万美元 / 1%）"), gexMoney(r.atPrice), ink)
		line("gex-flip", lang.T("零 Gamma 价"), flip, t.Text)
		for _, l := range r.levels {
			line(fmt.Sprintf("gex-level-%d-%d", l.kind, l.rank), gexLevelName(l),
				fmt.Sprintf("%s  %s", a.commaPrice(a.symbol, l.price), pct(l.price)), gexInk(l.gex, k))
		}
	})
}

// gexTable lists the strikes within ±15% of the price, highest first, with
// their net GEX by expiry group and in all; the strike nearest the price is
// framed.
func (a *application) gexTable(t *ui.Theme, k palette, r gexReport) {
	var rows []gexStrike
	for _, st := range r.strikes {
		if math.Abs(st.strike/r.spot-1) <= gexNear && (st.call != 0 || st.put != 0) {
			rows = append(rows, st)
		}
	}
	slices.Reverse(rows)
	near, maxCell, maxNet := -1, 0.0, 0.0
	for i, st := range rows {
		if near < 0 || math.Abs(st.strike-r.spot) < math.Abs(rows[near].strike-r.spot) {
			near = i
		}
		for _, v := range st.by {
			maxCell = max(maxCell, math.Abs(v))
		}
		maxNet = max(maxNet, math.Abs(st.net))
	}
	const strikeW, cellW, totalW = float32(62), float32(41), float32(48)
	cols := func(first string, cells func(i int) (string, float64), total string, totalV float64) {
		cell := func(text string, v, top float64, w float32) {
			b := ui.Box().Style(s.Width(w), s.Height(s.Fill), s.NoShrink(true), s.Padding(0, 3), s.Justify(s.Center))
			if v != 0 && top > 0 {
				b.Style(s.Background(gexInk(v, k).Alpha(float32(0.05 + 0.4*math.Abs(v)/top))))
			}
			b.Children(func() {
				ui.Text(text).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(gexInk(v, k)), s.TextAlign(s.End), s.Width(s.Fill), s.SingleLine(true))
			})
		}
		ui.Text(first).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(t.Text), s.Width(strikeW), s.NoShrink(true), s.SingleLine(true))
		for i := range gexBuckets {
			text, v := cells(i)
			cell(text, v, maxCell, cellW)
		}
		cell(total, totalV, maxNet, totalW)
	}
	ui.Row().Key("gex-cols").Style(s.Width(s.Fill), s.Height(22), s.NoShrink(true), s.Padding(0, 8), s.Gap(1), s.Align(s.Center), s.BorderColor(k.line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(lang.T("行权价")).Style(s.FontSize(10), s.TextColor(t.TextMuted), s.Width(strikeW), s.NoShrink(true), s.SingleLine(true))
		for _, name := range gexBucketNames {
			ui.Text(name).Style(s.FontSize(10), s.TextColor(t.TextMuted), s.Width(cellW), s.NoShrink(true), s.TextAlign(s.End), s.SingleLine(true))
		}
		ui.Text(lang.T("合计")).Style(s.FontSize(10), s.TextColor(t.TextMuted), s.Width(totalW), s.NoShrink(true), s.TextAlign(s.End), s.SingleLine(true))
	})
	ui.ScrollView().Key("gex-rows").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0)).Children(func() {
			for i, st := range rows {
				row := ui.Row().Key(fmt.Sprintf("gex-row-%g", st.strike)).Style(s.Width(s.Fill), s.Height(20), s.NoShrink(true), s.Padding(0, 8), s.Gap(1), s.Align(s.Center)).Label(lang.F("行权价 %s", a.commaPrice(a.symbol, st.strike)))
				if i == near {
					row.Style(s.BorderWidth(1, 1, 1, 1), s.BorderColor(k.accent), s.Radius(3))
				}
				row.Children(func() {
					cols(commas(formatPrice(st.strike, 0)), func(i int) (string, float64) { return gexMoney(st.by[i]), st.by[i] },
						gexMoney(st.net), st.net)
				})
			}
		})
	})
}

// drawGEXBands shades each strike's price band on the main chart, faintly,
// by the sign and size of its net GEX, under the bars.
func (a *application) drawGEXBands(p *ui.Painter, plot ui.Rect, y func(float64) float32, k palette) {
	r, ok := a.gexOnChart()
	if !ok {
		return
	}
	top := 0.0
	for _, st := range r.strikes {
		if math.Abs(st.strike/r.spot-1) <= 0.3 {
			top = max(top, math.Abs(st.net))
		}
	}
	if top <= 0 {
		return
	}
	for i, st := range r.strikes {
		alpha := float32(0.10 * math.Abs(st.net) / top)
		if alpha < 0.01 {
			continue
		}
		below, above := st.strike*0.005, st.strike*0.005
		if i > 0 {
			below = (st.strike - r.strikes[i-1].strike) * 0.4
		}
		if i+1 < len(r.strikes) {
			above = (r.strikes[i+1].strike - st.strike) * 0.4
		}
		y0, y1 := y(st.strike+above), y(st.strike-below)
		if y1 < plot.Y || y0 > plot.Y+plot.H {
			continue
		}
		p.Fill(ui.Rect{X: plot.X, Y: y0, W: plot.W, H: max(y1-y0, 1)}, gexInk(st.net, k).Alpha(alpha), 0)
	}
}

// drawGEXLevels draws the key levels as dashed lines, each named with its
// distance from the price at the plot's right edge, the labels making way
// for each other leftwards.
func (a *application) drawGEXLevels(p *ui.Painter, plot ui.Rect, y func(float64) float32, mid func(float32) float32, px float32, k palette) {
	r, ok := a.gexOnChart()
	if !ok {
		return
	}
	var placed []ui.Rect
	var above, below []gexLevel // out of sight: marked at the edge they lie past
	for _, l := range r.levels {
		yy := mid(y(l.price))
		switch {
		case yy < plot.Y:
			above = append(above, l)
			continue
		case yy > plot.Y+plot.H:
			below = append(below, l)
			continue
		}
		col := gexLevelInk(l, k)
		w := px
		if l.kind != gexRank {
			w = 1
		} else {
			col = col.Alpha(0.75)
		}
		dash(p, plot.X, yy, plot.X+plot.W, yy, w, col.Alpha(0.8), "")
		sp := span(fmt.Sprintf("%s %s", gexLevelName(l), pctText((l.price/r.spot-1)*100, 1)), 10.5, col, 600)

		tw, th := paintTextSize(p, 0, sp)
		box := ui.Rect{X: plot.X + plot.W - 8 - tw - 8, Y: yy - th - 3, W: tw + 8, H: th + 2}
		for moved := true; moved; {
			moved = false
			for _, o := range placed {
				if meets(box, o) {
					box.X = o.X - box.W - 4
					moved = true
				}
			}
		}
		if box.X < plot.X {
			continue
		}
		placed = append(placed, box)
		p.Fill(box, k.bg.Alpha(0.75), 3)
		label(p, box.X+4, box.Y+box.H/2, sp, alignStart)
	}
	// The nearest first, stacked in from the edge.
	slices.SortFunc(above, func(x, y gexLevel) int { return cmp.Compare(x.price, y.price) })
	slices.SortFunc(below, func(x, y gexLevel) int { return cmp.Compare(y.price, x.price) })
	edge := func(levels []gexLevel, arrow string, top bool) {
		at := plot.Y + 4
		if !top {
			at = plot.Y + plot.H - 4
		}
		for _, l := range levels {
			sp := span(fmt.Sprintf("%s %s %s %s", arrow, gexLevelName(l), a.commaPrice(a.symbol, l.price), pctText((l.price/r.spot-1)*100, 1)), 10.5, gexLevelInk(l, k), 600)
			tw, th := paintTextSize(p, 0, sp)
			box := ui.Rect{X: plot.X + plot.W - 8 - tw - 8, Y: at, W: tw + 8, H: th + 2}
			if !top {
				box.Y = at - box.H
			}
			if box.Y < plot.Y || box.Y+box.H > plot.Y+plot.H || box.X < plot.X {
				return
			}
			p.Fill(box, k.bg.Alpha(0.75), 3)
			label(p, box.X+4, box.Y+box.H/2, sp, alignStart)
			if top {
				at += box.H + 2
			} else {
				at -= box.H + 2
			}
		}
	}
	edge(above, "↑", true)
	edge(below, "↓", false)
}

// gexLevelInk is a level's color: its GEX's, the magnet the accent.
func gexLevelInk(l gexLevel, k palette) s.Color {
	if l.kind == gexMagnet {
		return k.accent
	}
	return gexInk(l.gex, k)
}

// gexOnChart is the report to draw on the chart being drawn: the panel's,
// where the chart shows its coin.
func (a *application) gexOnChart() (gexReport, bool) {
	r := a.gex.report
	return r, a.set.GEX && r.currency != "" && r.spot > 0 && r.currency == a.gexCoin(a.symbol)
}
