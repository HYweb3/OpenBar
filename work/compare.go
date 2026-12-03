package main

import (
	"context"
	"math"
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Multi-symbol compare and overlay: plots one or more symbols on top of the
// main chart, normalized to the first visible bar so percentage performance
// can be compared directly across any of OpenBar's asset classes.

var compareColors = []string{"#ff9800", "#ab47bc", "#00bcd4", "#ec407a", "#66bb6a", "#ffca28"}

// compareSpec is a comparison symbol as settings.json keeps it on a chart.
type compareSpec struct {
	Symbol string
	Color  hexColor
	Hidden bool `json:",omitempty"`
}

// compareSeries is a comparison symbol live on a cell, with its fetched bars
// and in-flight request state.
type compareSeries struct {
	Symbol   string
	Color    hexColor
	Hidden   bool
	Bars     []market.Bar
	Loading  bool
	Err      string
	Interval string
	stop     context.CancelFunc
}

func (cs *compareSeries) color() ui.Color {
	return cs.Color.or(ui.Hex(compareColors[0]))
}

// fixCompares drops invalid, self-referential, or duplicate entries and gives
// any entry missing a color one from compareColors.
func fixCompares(list []compareSpec, mainSym string) []compareSpec {
	if len(list) == 0 {
		return nil
	}
	var out []compareSpec
	seen := map[string]bool{mainSym: true}
	for _, sp := range list {
		if sp.Symbol == "" || seen[sp.Symbol] {
			continue
		}
		seen[sp.Symbol] = true
		if !sp.Color.set() {
			sp.Color = hexColor(ui.Hex(compareColors[len(out)%len(compareColors)]))
		}
		out = append(out, sp)
	}
	return out
}

// projectCompare aligns comp's closes onto base over the visible window
// [from..to] (plus one bar past each edge for smooth line clipping) and
// normalizes them from the first visible bar refIdx where both base and comp
// have positive closes.
//
// projected[i] holds refBase * (compClose/refComp) and pctVals[i] holds
// (compClose/refComp - 1) * 100; bars before comp starts or outside the window
// are math.NaN().
func projectCompare(base []market.Bar, comp []market.Bar, from, to int) (projected []float64, pctVals []float64, refIdx int, ok bool) {
	n := len(base)
	if n == 0 {
		return nil, nil, -1, false
	}
	projected = make([]float64, n)
	pctVals = make([]float64, n)
	nan := math.NaN()
	for i := range n {
		projected[i] = nan
		pctVals[i] = nan
	}
	if len(comp) == 0 || from > to || from >= n || to < 0 {
		return projected, pctVals, -1, false
	}
	from = max(from, 0)
	to = min(to, n-1)
	if from > to {
		return projected, pctVals, -1, false
	}

	lo := max(from-1, 0)
	hi := min(to+1, n-1)
	matched := make([]float64, hi-lo+1)
	j := sort.Search(len(comp), func(k int) bool { return comp[k].T > base[lo].T }) - 1
	for i := lo; i <= hi; i++ {
		t := base[i].T
		if j >= 0 && comp[j].T > t {
			j = sort.Search(len(comp), func(k int) bool { return comp[k].T > t }) - 1
		}
		for j+1 < len(comp) && comp[j+1].T <= t {
			j++
		}
		if j >= 0 && comp[j].C > 0 {
			matched[i-lo] = comp[j].C
		} else {
			matched[i-lo] = nan
		}
	}

	refIdx = -1
	for i := from; i <= to; i++ {
		if base[i].C > 0 && !math.IsNaN(matched[i-lo]) && matched[i-lo] > 0 {
			refIdx = i
			break
		}
	}
	if refIdx < 0 {
		return projected, pctVals, -1, false
	}

	refBase := base[refIdx].C
	refComp := matched[refIdx-lo]
	for i := lo; i <= hi; i++ {
		cc := matched[i-lo]
		if math.IsNaN(cc) || cc <= 0 {
			continue
		}
		ratio := cc / refComp
		pctVals[i] = (ratio - 1) * 100
		projected[i] = refBase * ratio
	}
	return projected, pctVals, refIdx, true
}

func (a *application) hasCompare(sym string) bool {
	return slices.ContainsFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
}

func (a *application) nextCompareColor() hexColor {
	used := map[hexColor]bool{}
	for _, cs := range a.compares {
		used[cs.Color] = true
	}
	for _, hex := range compareColors {
		c := hexColor(ui.Hex(hex))
		if !used[c] {
			return c
		}
	}
	return hexColor(ui.Hex(compareColors[len(a.compares)%len(compareColors)]))
}

// openCompareSearch opens the symbol search dialog in compare mode.
func (a *application) openCompareSearch() {
	if a.symSearch {
		a.symSearchCompare = true
		return
	}
	a.clearSearch()
	a.query, a.symSearch, a.symSearchCompare = "", true, true
	a.qb.seed = ""
}

// addCompare overlays sym onto the active cell, switching linear scale to
// percent so percentage returns can be compared directly.
func (a *application) addCompare(sym string) {
	if sym == "" || sym == a.symbol || a.hasCompare(sym) {
		return
	}
	cs := &compareSeries{
		Symbol: sym,
		Color:  a.nextCompareColor(),
	}
	a.compares = append(a.compares, cs)
	if a.set.Chart.Scale == "" {
		a.set.Chart.Scale = "percent"
	}
	a.fetchCompare(cs)
	a.save()
}

// removeCompare stops any in-flight fetch for sym and removes it from the cell.
func (a *application) removeCompare(sym string) {
	i := slices.IndexFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if i < 0 {
		return
	}
	if cs := a.compares[i]; cs.stop != nil {
		cs.stop()
		cs.stop = nil
	}
	a.compares = slices.Delete(slices.Clone(a.compares), i, i+1)
	a.save()
}

// toggleCompare hides or shows sym on the cell.
func (a *application) toggleCompare(sym string) {
	i := slices.IndexFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if i < 0 {
		return
	}
	a.compares[i].Hidden = !a.compares[i].Hidden
	a.save()
}

// stopCompares cancels every active comparison fetch on the current cell.
func (a *application) stopCompares() {
	for _, cs := range a.compares {
		if cs.stop != nil {
			cs.stop()
			cs.stop = nil
		}
	}
}

// loadCompares fetches bars for any comparison symbol on the current cell that
// has not yet loaded for the cell's interval.
func (a *application) loadCompares() {
	for _, cs := range a.compares {
		if cs.Interval != a.interval {
			cs.Bars = nil
		}
		if len(cs.Bars) == 0 || cs.Interval != a.interval {
			a.fetchCompare(cs)
		}
	}
}

func (a *application) fetchCompare(cs *compareSeries) {
	if cs.stop != nil {
		cs.stop()
		cs.stop = nil
	}
	ctx, stop := context.WithCancel(context.Background())
	cs.stop = stop
	cs.Loading = true
	cs.Err = ""
	cs.Interval = a.interval
	c, sym, iv, feed := a.cell, cs.Symbol, a.interval, a.barFeed(cs.Symbol)
	_, known := a.infos[sym]
	if !known {
		a.spawn(func() { a.lookup(ctx, []string{sym}) })
	}
	a.spawn(func() {
		bars, err := feed.Klines(ctx, sym, iv, 0, 1000)
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if ctx.Err() != nil || !slices.Contains(c.compares, cs) || c.interval != iv {
				return
			}
			cs.Loading = false
			if err != nil {
				cs.Err = shorten(errText(err), 120)
				return
			}
			cs.Bars = slices.Clone(bars)
			cs.Err = ""
		})
	})
}

// compareDisplayName is the concise symbol name shown in compare legends and pills.
func (a *application) compareDisplayName(sym string) string {
	base, quote := a.names(sym)
	name := base + suffix(quote)
	if tag := exchangeTag(sym); tag != "" {
		name += " · " + tag
	}
	if market.IsPerp(sym) {
		name += " " + a.perpKind(sym)
	}
	return name
}

// compareRange widens lo and hi to cover all visible non-hidden comparison
// series projected over bars[from..to], skipping non-positive values in log mode.
func (a *application) compareRange(bars []market.Bar, from, to int, lo, hi float64, log bool) (float64, float64) {
	for _, cs := range a.compares {
		if cs.Hidden || len(cs.Bars) == 0 {
			continue
		}
		proj, _, _, ok := projectCompare(bars, cs.Bars, from, to)
		if !ok {
			continue
		}
		for i := max(from, 0); i <= min(to, len(proj)-1); i++ {
			if v := proj[i]; !math.IsNaN(v) && (!log || v > 0) {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	return lo, hi
}

// drawCompares strokes every visible comparison line across the plot.
func (a *application) drawCompares(p *ui.Painter, bars []market.Bar, x func(int) float32, y func(float64) float32, from, to int) {
	for _, cs := range a.compares {
		if cs.Hidden || len(cs.Bars) == 0 {
			continue
		}
		proj, _, _, ok := projectCompare(bars, cs.Bars, from, to)
		if !ok {
			continue
		}
		strokeSeries(p, x, y, proj, from, to, 0, 1.8, cs.color())
	}
}

// compareTags emits right price-axis tags for each visible comparison series'
// latest visible value.
func (a *application) compareTags(bars []market.Bar, from, to int, y func(float64) float32, priceText func(float64) string, pct bool, top, bottom float32) []axisTag {
	var tags []axisTag
	for _, cs := range a.compares {
		if cs.Hidden || len(cs.Bars) == 0 {
			continue
		}
		proj, pctVals, _, ok := projectCompare(bars, cs.Bars, from, to)
		if !ok {
			continue
		}
		lastI := -1
		for i := min(to, len(proj)-1); i >= max(from, 0); i-- {
			if !math.IsNaN(proj[i]) {
				lastI = i
				break
			}
		}
		if lastI < 0 {
			continue
		}
		yy := y(proj[lastI])
		if yy < top || yy > bottom {
			continue
		}
		text := priceText(proj[lastI])
		if pct {
			text = pctText(pctVals[lastI], 2)
		}
		tags = append(tags, axisTag{y: yy, text: text, c: cs.color()})
	}
	return tags
}

// compareLegendRow renders a comparison series' row in the main chart legend,
// with its color dot, display name, hover eye/trash actions, and percentage return.
func (a *application) compareLegendRow(c *ui.Context, t *ui.Theme, k palette, cs *compareSeries, i int) {
	sym := cs.Symbol
	name := a.compareDisplayName(sym)
	row := ui.Row(c.Key("cmp-"+sym)).Height(22).Padding(0, 4).Gap(4).AlignItems(ui.Center).Radius(4).
		Label(lang.F("对比 %s", name))
	if cs.Err != "" {
		row.Tooltip(cs.Err)
	}
	hovered := row.Hovered()
	if hovered {
		row.Background(a.set.Chart.Background.or(k.bg)).Border(1, k.line)
	}
	row.Children(func() {
		col := cs.color()
		dotCol, nameCol := col, t.Text
		if cs.Hidden {
			dotCol, nameCol = col.Alpha(0.35), t.TextMuted.Alpha(0.6)
		}
		ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(dotCol)
		fixedText(c, ui.Span{Text: name, Size: 12, Weight: 500, Color: nameCol}).Margin(0, 2, 0, 0)
		if hovered || cs.Hidden {
			if cs.Hidden {
				if legendButton(c, t, k, "cmp-eye-"+sym, "显示对比", eyeOffIcon).Clicked() {
					a.afterBuild(func() { a.toggleCompare(sym) })
				}
			} else {
				if legendButton(c, t, k, "cmp-eye-"+sym, "隐藏对比", eyeIcon).Clicked() {
					a.afterBuild(func() { a.toggleCompare(sym) })
				}
			}
		}
		if hovered {
			if legendButton(c, t, k, "cmp-del-"+sym, "移除对比", trashIcon).Clicked() {
				a.afterBuild(func() { a.removeCompare(sym) })
			}
		}
		if cs.Hidden {
			return
		}
		switch {
		case cs.Loading:
			fixedText(c, span(lang.T("加载中…"), 12, t.TextMuted, 0)).Margin(0, 4)
		case cs.Err != "":
			fixedText(c, span(lang.T("对比没加载上"), 12, k.down, 0)).Margin(0, 4)
		default:
			valText, valCol := "—", t.TextMuted
			bars, _ := a.displayBars()
			if from, to, ok := a.visibleSpan(); ok && len(bars) > 0 && len(cs.Bars) > 0 {
				if _, pctVals, _, ok := projectCompare(bars, cs.Bars, from, to); ok {
					idx := min(max(i, 0), len(pctVals)-1)
					v := pctVals[idx]
					if math.IsNaN(v) {
						for j := min(to, len(pctVals)-1); j >= max(from, 0); j-- {
							if !math.IsNaN(pctVals[j]) {
								v = pctVals[j]
								break
							}
						}
					}
					if !math.IsNaN(v) {
						valText, valCol = pctText(v, 2), col
					}
				}
			}
			fixedText(c, span(valText, 12, valCol, 600)).Margin(0, 4)
		}
	})
}
