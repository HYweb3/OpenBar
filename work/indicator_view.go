package main

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// The indicators on screen, after TradingView's: 指标 in the top bar lists
// the kinds to add; each indicator has a row in the legend of its pane,
// reading out the bar under the crosshair, with buttons, on hover, to set
// it up, hide it and delete it.

var (
	fxIcon   = svg("<path d='M3 13.5c1.6 0 2.1-.9 2.4-2.6l1.2-6.8C6.9 2.4 7.5 2 9 2'/><path d='M4 6.5h4.4M10 8.5l3.5 5M13.5 8.5l-3.5 5'/>")
	plusIcon = svg("<path d='M8 3v10M3 8h10'/>")
)

// fixedText is spans on one line at the width they take now: MyGo lays a
// frame out with the widths of the last one, and text grown since would wrap.
func fixedText(c *ui.Context, spans ...ui.Span) ui.Element {
	w, _ := c.MeasureText(0, spans...)
	return ui.RichText(c, spans...).SingleLine().Shrink(0).Width(float32(math.Ceil(float64(w))) + 1)
}

func (a *application) indicatorByID(id int64) *indicator {
	for i := range a.indicators {
		if a.indicators[i].ID == id {
			return &a.indicators[i]
		}
	}
	return nil
}

func (a *application) addIndicator(k *indKind) {
	var id int64
	for _, ind := range a.indicators {
		id = max(id, ind.ID)
	}
	a.indicators = append(slices.Clone(a.indicators), newIndicator(k, id+1, a.indicators))
	a.save()
}

func (a *application) deleteIndicator(id int64) {
	a.indicators = slices.DeleteFunc(slices.Clone(a.indicators), func(ind indicator) bool { return ind.ID == id })
	delete(a.series, id)
	delete(a.paneViews, id)
	if a.indEdit == id {
		a.indDialog, a.indEditing, a.indEdit = false, false, 0
	}
	if a.stratID == id {
		a.stratID = 0
	}
	a.save()
}

// indicatorsButton opens the list of indicators to add.
func (a *application) indicatorsButton(c *ui.Context, t *ui.Theme, k palette) {
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row(c.Key("indicators")).Height(28).Padding(0, pad).Margin(0, 4, 0, 6).Gap(6).AlignItems(ui.Center).Radius(4).
		Cursor(ui.CursorPointer).Label(lang.T("指标")).Tooltip(lang.T("添加指标"))
	switch {
	case a.indList:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Icon(c, fxIcon).Size(18, 18).TextColor(t.Text)
		if a.bar.fold < foldWords {
			fixedText(c, ui.Span{Text: lang.T("指标"), Size: 13.5, Weight: 500, Color: t.Text})
		}
	})
	if b.Clicked() {
		a.indList, a.indFocus, a.indQuery = true, true, ""
	}
}

// legends are, over the candles, the market, bar i read out and a row for
// each indicator drawn over them, and at the top of each indicator's pane
// its row.
func (a *application) legends(c *ui.Context, t *ui.Theme, k palette, i int) {
	title, values := a.legendSpans(k, i)
	legend := a.fitLegend(ui.Column(c.Key("legend")).Absolute().Top(8).Left(10).Gap(2).PassThrough())
	if a.replay.picking {
		legend.IgnoreInput(true)
	}
	if b := legend.Bounds(); b.W > 0 { // in the chart, for the marks of the highs and lows to keep clear of
		a.legendBox = ui.Rect{X: b.X - a.bounds.X, Y: b.Y - a.bounds.Y, W: b.W, H: b.H}
	}
	legend.Children(func() {
		if len(title) > 0 {
			ui.Row(c).Gap(6).Margin(0, 0, 2, 4).AlignItems(ui.Center).PassThrough().Children(func() {
				if a.set.Chart.Logo {
					a.symIcon(c, a.symbol, 20).PassThrough()
				}
				fixedText(c, title...).PassThrough()
			})
		}
		if len(values) > 0 {
			fixedText(c, values...).Margin(0, 0, 2, 4).PassThrough()
		}
		for _, cs := range a.compares {
			a.compareLegendRow(c, t, k, cs, i)
		}
		over := 0
		for j := range a.indicators {
			if kind, ok := kindOf(a.indicators[j].Kind); ok && !kind.pane {
				over++
				if !a.indCollapsed {
					a.legendRow(c, t, k, &a.indicators[j], kind, i, false)
					a.switches(c, t, k, &a.indicators[j], kind)
				}
			}
		}
		if over > 0 {
			a.legendFold(c, t, k, over)
		}
	})
	_, panes := a.layout(a.boxH - timeH)
	dragging := false
	for _, pn := range panes {
		ind := &a.indicators[pn.idx]
		kind, _ := kindOf(ind.Kind)
		paneLegend := a.fitLegend(ui.Column(c.Key(fmt.Sprintf("legend-%d", ind.ID))).Absolute().Top(pn.y + 4).Left(10).PassThrough())
		if a.replay.picking {
			paneLegend.IgnoreInput(true)
		}
		paneLegend.Children(func() {
			dragging = a.legendRow(c, t, k, ind, kind, i, len(panes) > 1) || dragging
			a.switches(c, t, k, ind, kind)
		})
	}
	if len(panes) > 1 {
		a.paneDrops(c, k, panes, dragging)
	}
}

// paneDrag is an indicator's pane dragged by its legend row, to go above
// or below another pane.
type paneDrag struct{ id int64 }

// paneDrops are where a pane dragged by its legend row can go: onto another
// pane, whose edge it comes in by shows, it takes that pane's place. They
// stay when no pane is dragged, letting the pointer through, as the drop
// comes in the frame after the drag ends.
func (a *application) paneDrops(c *ui.Context, k palette, panes []paneBox, dragging bool) {
	for _, pn := range panes {
		id := a.indicators[pn.idx].ID
		kind, _ := kindOf(a.indicators[pn.idx].Kind)
		drop := ui.Box(c.Key(fmt.Sprintf("pane-drop-%d", id))).Absolute().Top(pn.y).Height(pn.h).Left(0).Right(axisW).
			Label(lang.F("放到 %s 的位置", kind.short))
		if !dragging {
			drop.PassThrough()
		}
		if over, ok := ui.DragOver[paneDrag](drop); ok && over.id != id {
			// A bar on the side the pane comes in by: going down, it lands below.
			if a.paneIndex(over.id) < pn.idx {
				drop.BorderWidth(0, 0, 2, 0)
			} else {
				drop.BorderWidth(2, 0, 0, 0)
			}
			drop.BorderColor(k.accent).Background(k.accent.Alpha(0.06))
		}
		if got, ok := ui.Drop[paneDrag](drop); ok {
			a.afterBuild(func() { a.movePane(got.id, id) })
		}
	}
}

func (a *application) paneIndex(id int64) int {
	return slices.IndexFunc(a.indicators, func(ind indicator) bool { return ind.ID == id })
}

// movePane puts indicator id's pane where onto's is, the panes between
// making room: going down it lands below onto, going up above it.
func (a *application) movePane(id, onto int64) {
	from, to := a.paneIndex(id), a.paneIndex(onto)
	if from < 0 || to < 0 || from == to {
		return
	}
	ind := a.indicators[from]
	// Taken out first, onto is one to the left going down: to is just past it.
	a.indicators = slices.Insert(slices.Delete(slices.Clone(a.indicators), from, from+1), to, ind)
	a.save()
}

var switchIcon = svg("<rect x='1.5' y='4.5' width='13' height='7' rx='3.5'/><circle cx='11' cy='8' r='1.6'/>")

// switches, under ind's row in its legend once pinned there from the row,
// are its switches (a script's input.bool) under their groups: a click
// turns one on or off and the indicator works itself out again, its
// settings not opened.
func (a *application) switches(c *ui.Context, t *ui.Theme, k palette, ind *indicator, kind *indKind) {
	if !ind.Toggles || len(kind.switches()) == 0 {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("switches-%d", ind.ID))).AlignSelf(ui.Start).Margin(0, 0, 4, 8).Padding(4, 10).Gap(2).Radius(6).
		Background(a.set.Chart.Background.or(k.bg).Alpha(0.92)).Border(1, k.line).Children(func() {
		group := ""
		for _, p := range kind.switches() {
			pd := kind.params[p]
			if pd.group != group {
				group = pd.group
				if group != "" {
					ui.Text(c, group).FontSize(11).TextColor(t.TextMuted).SingleLine().Margin(4, 0, 0, 0)
				}
			}
			on := ind.Params[p] != 0
			name := lang.T(pd.name)
			ui.Checkbox(c.Key(fmt.Sprintf("switch-%d-%d", ind.ID, p)), &on, name).Label(lang.F("开关 %s %s", kind.short, name))
			if v := map[bool]float64{true: 1, false: 0}[on]; v != ind.Params[p] {
				ind.Params[p] = v
				a.save()
			}
		}
	})
}

// legendRow is ind's row in a legend: its name, parameters and values at
// bar i in its lines' colors and, on hover, its buttons. Hidden, it is
// grey and keeps the button to show it. With drag, it drags its pane above
// or below another, and reports whether it is.
func (a *application) legendRow(c *ui.Context, t *ui.Theme, k palette, ind *indicator, kind *indKind, i int, drag bool) bool {
	id := ind.ID
	row := ui.Row(c.Key(fmt.Sprintf("ind-%d", id))).Height(22).Padding(0, 4).Gap(2).AlignItems(ui.Center).Radius(4).
		Label(strings.TrimSpace(kind.short + " " + ind.paramText()))
	if drag {
		row.Drag(paneDrag{id}).Cursor(ui.CursorGrab).Tooltip(lang.T("拖动可上下调整副图顺序"))
	}
	hovered := row.Hovered()
	if hovered {
		row.Background(a.set.Chart.Background.or(k.bg)).Border(1, k.line)
	}
	row.Children(func() {
		name := t.Text
		if ind.Hidden {
			name = t.TextMuted.Alpha(0.6)
		}
		// The buttons go between the name (and strategy pill) and the values, as
		// TradingView's: neither the name nor the clickable backtest pill moves
		// away when the pointer hovers the row.
		fixedText(c, ui.Span{Text: kind.short, Size: 12, Weight: 500, Color: name}, span(" "+ind.paramText(), 12, t.TextMuted, 0)).Margin(0, 4, 0, 0)
		var s *series
		if !ind.Hidden && kind.broken == "" && kind.key != "vpvr" {
			s = a.seriesFor(ind)
			if kind.script != nil && kind.script.IsStrategy && s != nil && s.vm != nil && s.vm.Strategy != nil {
				a.strategyLegendPill(c, t, k, id, kind, s.vm.Strategy)
			}
		}
		failed := s != nil && s.vm != nil && s.vm.Err != nil
		switch {
		case kind.broken != "":
			fixedText(c, span(shorten(kind.broken, 48), 12, k.down, 0)).Margin(0, 4, 0, 0)
		case failed:
			why := lang.F("运行出错：%s", s.vm.Err.Error())
			fixedText(c, span(shorten(why, 48), 12, k.down, 0)).Margin(0, 4, 0, 0).Tooltip(why)
		case kind.live != nil && !ind.Hidden:
			if hint, _ := a.liveHint(kind); hint != "" {
				fixedText(c, span(hint, 12, t.TextMuted, 0)).Margin(0, 4, 0, 0)
			}
		}
		if hovered || ind.Hidden {
			label, icon := "隐藏指标", eyeIcon
			if ind.Hidden {
				label, icon = "显示指标", eyeOffIcon
			}
			if legendButton(c, t, k, fmt.Sprintf("ind-eye-%d", id), label, icon).Clicked() {
				ind.Hidden = !ind.Hidden
				a.save()
			}
		}
		if hovered {
			if legendButton(c, t, k, fmt.Sprintf("ind-gear-%d", id), "指标设置", gearIcon).Clicked() {
				if kind.broken != "" {
					a.openEditor(kind.key, "")
				} else {
					a.openIndicator(id)
				}
			}
			if len(kind.switches()) > 0 {
				label := "开关：在图例下展开"
				if ind.Toggles {
					label = "开关：收起"
				}
				if legendButton(c, t, k, fmt.Sprintf("ind-switches-%d", id), label, switchIcon).Clicked() {
					ind.Toggles = !ind.Toggles
					a.save()
				}
			}
			if a.canAlertIndicator(kind) && legendButton(c, t, k, fmt.Sprintf("ind-alert-%d", id), "添加指标警报", bellIcon).Clicked() {
				a.afterBuild(func() { a.openIndicatorAlert(id) })
			}
			if legendButton(c, t, k, fmt.Sprintf("ind-del-%d", id), "删除指标", clearIcon).Clicked() {
				a.afterBuild(func() { a.deleteIndicator(id) })
			}
		}
		if ind.Hidden || kind.broken != "" || failed {
			return
		}
		if kind.key == "vpvr" {
			var spans []ui.Span
			_, _, _, showVA := vpvrParams(ind)
			pocCol, vaCol := ind.color(kind, 1), ind.color(kind, 2)
			var prof vpvrProfile
			if from, to, ok := a.visibleSpan(); ok {
				prof = a.vpvrProfile(ind, from, to)
			}
			if len(prof.Bins) > 0 {
				spans = append(spans, span("POC "+a.valueText(kind, prof.POC), 12, pocCol, 0))
				if showVA {
					spans = append(spans,
						span("  VAH "+a.valueText(kind, prof.VAH), 12, vaCol, 0),
						span("  VAL "+a.valueText(kind, prof.VAL), 12, vaCol, 0),
					)
				}
			} else {
				spans = append(spans, span("POC —", 12, pocCol, 0))
				if showVA {
					spans = append(spans,
						span("  VAH —", 12, vaCol, 0),
						span("  VAL —", 12, vaCol, 0),
					)
				}
			}
			fixedText(c, spans...).Margin(0, 4)
			return
		}
		var spans []ui.Span
		// Skip na plots so SuperTrend's inactive 上升/下降趋势 (and the like)
		// do not show as "—" beside the name; keep plot titles when the kind
		// has more than one visible series.
		named := 0
		for j := range kind.plots {
			if !plotNotIn(ind, kind, s, j, pine.DisplayStatusLine) {
				named++
			}
		}
		for j, pl := range kind.plots {
			if plotNotIn(ind, kind, s, j, pine.DisplayStatusLine) {
				continue
			}
			off := ind.shift()
			if kind.script != nil {
				off = plotShift(s, j)
			}
			v := s.at(j, i-off)
			if math.IsNaN(v) {
				continue
			}
			text, col := a.valueText(kind, v), ind.color(kind, j)
			switch {
			case kind.script != nil:
				col = t.TextMuted
				if c, ok := plotColor(ind, kind, s, j, i-off); ok {
					col = c.Alpha(1)
				}
			case pl.style != plotLine:
				col = a.plotBarColor(ind, kind, j, s.out[j], i).Alpha(1)
			}
			if named > 1 {
				text = lang.T(pl.name) + " " + text
			}
			if len(spans) > 0 {
				text = "  " + text
			}
			spans = append(spans, span(text, 12, col, 0))
		}
		if ll, ok := kind.live.(liveLegend); ok {
			spans = append(spans, ll.legend(a, k)...)
		}
		if len(spans) > 0 {
			fixedText(c, spans...).Margin(0, 4)
		}
	})
	return row.Dragging()
}

// legendFold, under the rows of the indicators over the candles, folds
// them away to leave the candles room, as TradingView's ^ does, and opens
// them again; folded, it says how many there are.
func (a *application) legendFold(c *ui.Context, t *ui.Theme, k palette, n int) {
	label, angle := "收起指标", float32(-90)
	if a.indCollapsed {
		label, angle = "展开指标", 90
	}
	b := ui.ButtonBase(c.Key("ind-fold")).AlignSelf(ui.Start).Height(20).PaddingX(5).Gap(4).Margin(0, 0, 0, 4).Center().Radius(4).
		Background(a.set.Chart.Background.or(k.bg).Alpha(0.85)).Border(1, k.line).Cursor(ui.CursorPointer).Label(lang.T(label)).Tooltip(lang.T(label))
	if b.Hovered() {
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Icon(c, chevronIcon).Size(11, 11).TextColor(t.TextMuted).Rotate(angle)
		if a.indCollapsed {
			ui.Text(c, strconv.Itoa(n)).FontSize(11).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
		}
	})
	if b.Clicked() {
		a.indCollapsed = !a.indCollapsed
		a.save()
	}
}

func legendButton(c *ui.Context, t *ui.Theme, k palette, key, label string, icon *ui.SVG) ui.Element {
	label = lang.T(label)
	b := ui.ButtonBase(c.Key(key)).Size(22, 22).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
	if b.Hovered() {
		b.Background(k.hover)
	}
	return b.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(t.TextMuted) })
}

// movingPanel is the panel of the dialogBase being built, which its
// dialogHeader drags; nil outside one.
var movingPanel *ui.Element

// dialogBase is ui.DialogBase whose panel its dialogHeader drags about,
// kept within the window. The panel keeps where it was dragged while open
// and comes back centered when opened again.
func dialogBase(c *ui.Context, open *bool, fn func(backdrop, panel ui.Element)) ui.Element {
	return ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		prev := movingPanel
		movingPanel = &panel
		fn(backdrop, panel)
		movingPanel = prev
		off := ui.Local(panel, "drag", func() ui.Point { return ui.Point{} })
		if r := panel.LayoutBounds(); r.W > 0 {
			ww, wh := c.Size()
			off.X = clampTo(off.X, -r.X, ww-r.X-r.W)
			off.Y = clampTo(off.Y, -r.Y, wh-r.Y-r.H)
		}
		panel.Translate(off.X, off.Y)
	})
}

// clampTo is v held between lo and hi; 0, where a dialog rests centered,
// when they cross, as for a dialog wider than the window.
func clampTo(v, lo, hi float32) float32 {
	if lo > hi {
		return 0
	}
	return max(lo, min(v, hi))
}

// dialogHeader is a dialog's title and its close button, named closeLabel,
// both in Chinese and said in the language shown. Dragging it moves the
// dialogBase it is in.
func dialogHeader(c *ui.Context, t *ui.Theme, k palette, title, closeLabel string, close func()) {
	h := ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 14, 0, 24).AlignItems(ui.Center)
	if p := movingPanel; p != nil {
		h.Cursor(ui.CursorMove)
		if dx, dy, ok := h.Dragged(); ok {
			off := ui.Local(*p, "drag", func() ui.Point { return ui.Point{} })
			off.X, off.Y = off.X+dx, off.Y+dy
		}
	}
	h.Children(func() {
		ui.Text(c, lang.T(title)).FontSize(18).FontWeight(600).Grow(1)
		x := ui.ButtonBase(c.Key(closeLabel)).Size(30, 30).Center().Radius(6).Cursor(ui.CursorPointer).Label(lang.T(closeLabel))
		if x.Hovered() {
			x.Background(k.hover)
		}
		if x.Children(func() { ui.Icon(c, clearIcon).Size(14, 14).TextColor(t.TextMuted) }).Clicked() {
			close()
		}
	})
}

// searchKinds are the kinds whose names hold query, all for none: those
// built in, then the user's.
func searchKinds(query string) []*indKind {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []*indKind
	all := make([]*indKind, 0, len(indKinds)+len(customs))
	for i := range indKinds {
		all = append(all, &indKinds[i])
	}
	all = append(all, customList()...)
	for _, k := range all {
		if q == "" || strings.Contains(strings.ToLower(k.key+" "+k.short+" "+k.name+" "+k.alias+" "+k.category+" "+lang.T(k.name)), q) {
			out = append(out, k)
		}
	}
	return out
}

// The indicators dialog's pages besides the categories, as TradingView's:
// the starred kinds, the user's scripts and the templates, then every kind
// built in.
const (
	indPageFav  = "收藏"
	indPageMine = "我的脚本"
	indPageTpl  = "指标模板"
	indPageAll  = "全部"
)

// indPageIcons are the sidebar's marks for its pages.
var indPageIcons = map[string]*ui.SVG{
	indPageFav:  starIcon,
	indPageMine: svg("<path d='M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5M9 3l-2 10'/>"),
	indPageTpl:  svg("<path d='M8 2l6 3-6 3-6-3z'/><path d='M2 8l6 3 6-3M2 11l6 3 6-3'/>"),
	indPageAll:  svg("<rect x='2.5' y='2.5' width='4.5' height='4.5' rx='1'/><rect x='9' y='2.5' width='4.5' height='4.5' rx='1'/><rect x='2.5' y='9' width='4.5' height='4.5' rx='1'/><rect x='9' y='9' width='4.5' height='4.5' rx='1'/>"),
	"策略":        svg("<circle cx='8' cy='8' r='5.8'/><circle cx='8' cy='8' r='2.8'/>"),
	"形态":        svg("<path d='M2 12.5l3.5-6 2.5 3.5 2.5-5 3.5 7.5'/>"),
	"均线":        svg("<path d='M2 10.5c2 0 2.5-4 4.5-4s2.5 3 4.5 3 2-2.5 3-2.5'/>"),
	"通道":        svg("<path d='M2 5.5c2.5-1.5 4 .8 6-.8s4-1.6 6-.8M2 12c2.5-1.5 4 .8 6-.8s4-1.6 6-.8'/>"),
	"趋势":        svg("<path d='M2 12l4-4 2.5 2.5L14 5'/><path d='M10.5 5H14v3.5'/>"),
	"震荡":        svg("<path d='M2 8c1.2-4 2.4-4 3.2 0s2 4 3.2 0 2-4 3.2 0 1.6 3.2 2.4 1.6'/>"),
	"波动":        svg("<path d='M2 8h2.5L6 4l2.5 8L10 6.5 11.2 8H14'/>"),
	"成交量":       svg("<path d='M3.5 13V9M6.5 13V5M9.5 13V7.5M12.5 13V3.5'/>"),
	"订单流":       svg("<path d='M2.5 4h7M2.5 7h10M2.5 10h5.5M2.5 13h11'/>"),
}

// indPageOf is the page the dialog opens on: the starred kinds when there
// are some, else every kind.
func (a *application) indPageOf() string {
	if len(a.set.FavKinds) > 0 {
		return indPageFav
	}
	return indPageAll
}

// indHits are the kinds the dialog lists for page and query, in the order of
// the categories; a query searches them all, the user's among them.
func (a *application) indHits(page, query string) []*indKind {
	var from []*indKind
	switch {
	case strings.TrimSpace(query) != "":
		from = searchKinds(query)
	case page == indPageMine:
		return customList()
	case page == indPageTpl:
		return nil
	default:
		from = searchKinds("")
	}
	var out []*indKind
	for _, cat := range categories {
		for _, kind := range from {
			if kind.category != cat || strings.TrimSpace(query) == "" && !a.onPage(kind, page) {
				continue
			}
			out = append(out, kind)
		}
	}
	return out
}

func (a *application) onPage(kind *indKind, page string) bool {
	switch page {
	case indPageFav:
		return slices.Contains(a.set.FavKinds, kind.key)
	case indPageAll:
		return kind.category != "自定义" // the user's are on their own page
	}
	return kind.category == page
}

// toggleFavKind stars key, or takes its star off.
func (a *application) toggleFavKind(key string) {
	if i := slices.Index(a.set.FavKinds, key); i >= 0 {
		a.set.FavKinds = slices.Delete(a.set.FavKinds, i, i+1)
	} else {
		a.set.FavKinds = append(a.set.FavKinds, key)
	}
	a.save()
}

// The widths of the list's columns: the star, the name, the category when
// the list mixes them, where it draws and what is on the chart.
const (
	indStarW  = 20
	indNameW  = 120
	indCatW   = 56
	indPaneW  = 40
	indAddedW = 78
)

// indicatorsDialog lists the kinds to add, as TradingView's: a sidebar of
// pages, the starred, the user's scripts, the templates and the categories,
// and the list of the page picked or of what the search finds. A click adds
// one, the dialog staying open to add more.
func (a *application) indicatorsDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.indList {
		a.indSeen, a.indIdx, a.indReveal, a.indPage = "", 0, false, ""
		return
	}
	if a.indPage == "" {
		a.indPage = a.indPageOf()
	}
	ww, wh := c.Size()
	dialogBase(c.Key("indicators-dialog"), &a.indList, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		ring, shade := ui.RGBA(0, 0, 0, 0.06), ui.RGBA(0, 0, 0, 0.2)
		if t.Dark {
			ring, shade = ui.RGBA(255, 255, 255, 0.07), ui.RGBA(0, 0, 0, 0.55)
		}
		panel.Width(min(860, ww-48)).Height(min(680, wh-48)).Radius(18).Background(k.bg).Border(1, ring).
			Shadow(0, 16, 48, 0, shade).Label(lang.T("添加指标"))
		searching := strings.TrimSpace(a.indQuery) != ""
		hits := a.indHits(a.indPage, a.indQuery)
		if seen := a.indPage + "\x00" + a.indQuery; a.indSeen != seen {
			// Enter adds the first hit the market can have.
			a.indSeen, a.indIdx, a.indReveal = seen, 0, true
			for i, kind := range hits {
				if _, ok := a.liveHint(kind); ok {
					a.indIdx = i
					break
				}
			}
		}
		a.indIdx = min(a.indIdx, max(0, len(hits)-1))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			ui.Row(c).FillWidth().Shrink(0).Padding(22, 20, 0, 28).AlignItems(ui.Center).Children(func() {
				ui.Text(c, lang.T("指标")).FontSize(22).FontWeight(700).Grow(1).SingleLine()
				x := ui.ButtonBase(c.Key("关闭指标列表")).Size(34, 34).Center().Radius(8).Cursor(ui.CursorPointer).Label(lang.T("关闭指标列表"))
				if x.Hovered() {
					x.Background(k.hover)
				}
				if x.Children(func() { ui.Icon(c, clearIcon).Size(16, 16).TextColor(t.TextMuted) }).Clicked() {
					a.indList = false
				}
			})
			ui.Row(c).FillWidth().Shrink(0).Padding(16, 28, 10, 28).Children(func() {
				box := ui.Row(c.Key("ind-search")).FillWidth().Height(46).Padding(0, 14).Gap(12).AlignItems(ui.Center).Radius(10).Border(1, k.line)
				box.Children(func() {
					ui.Icon(c, searchIcon).Size(18, 18).TextColor(t.TextMuted).Shrink(0)
					in := ui.TextInput(c.Key("ind-query"), &a.indQuery).Grow(1).MinWidth(0).Background(ui.Transparent).Border(0, ui.Transparent).
						Padding(0).FontSize(16).Placeholder(lang.T("搜索指标，如 MA、MACD、布林")).Label(lang.T("搜索指标")).
						OnTextKey(func(key ui.TextKey) bool {
							if key.Mods == 0 && stepSearchIndex(&a.indIdx, len(hits), key.Key) {
								a.indReveal = true
								return true
							}
							return false
						})
					if a.indFocus {
						in.Focus()
						a.indFocus = false
					}
					if in.Focused() {
						box.Border(1, t.TextMuted)
					}
					if in.Submitted() && len(hits) > 0 {
						a.chooseKind(hits[a.indIdx])
					}
				})
			})
			ui.Row(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
				ui.Scroll(c.Key("ind-nav")).Width(220).FillHeight().Shrink(0).Children(func() {
					ui.Column(c).FillWidth().Padding(4, 8, 16, 20).Children(func() {
						a.indNavGroup(c, t, "个人")
						for _, p := range []string{indPageFav, indPageMine, indPageTpl} {
							a.indNavItem(c, t, k, p, searching)
						}
						a.indNavGroup(c, t, "内置")
						a.indNavItem(c, t, k, indPageAll, searching)
						for _, cat := range categories[1:] { // 自定义 is 我的脚本
							a.indNavItem(c, t, k, cat, searching)
						}
					})
				})
				ui.Column(c).Grow(1).MinWidth(0).FillHeight().Padding(0, 20, 0, 8).Children(func() {
					a.indPane(c, t, k, hits, searching)
				})
			})
		})
	})
}

func (a *application) indNavGroup(c *ui.Context, t *ui.Theme, label string) {
	ui.Text(c, lang.T(label)).FontSize(12).TextColor(t.TextMuted).Padding(12, 12, 4, 12).SingleLine()
}

// indNavItem is a page in the sidebar; picking one leaves the search.
func (a *application) indNavItem(c *ui.Context, t *ui.Theme, k palette, page string, searching bool) {
	on := a.indPage == page && !searching
	b := ui.ButtonBase(c.Key("ind-page-" + page)).FillWidth().Height(36).Shrink(0).PaddingX(12).Radius(8).
		Cursor(ui.CursorPointer).Label(lang.T(page)).AccessSelected(on)
	switch {
	case on:
		b.Background(k.sel)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Row(c).FillWidth().FillHeight().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, indPageIcons[page]).Size(18, 18).Shrink(0).TextColor(t.Text)
			name := ui.Text(c, lang.T(page)).FontSize(14).SingleLine()
			if on {
				name.FontWeight(600)
			}
		})
	})
	if b.Clicked() {
		a.indPage, a.indQuery, a.indFocus = page, "", true
	}
}

// indPane is the list of the page picked, or of what the search finds.
func (a *application) indPane(c *ui.Context, t *ui.Theme, k palette, hits []*indKind, searching bool) {
	note := func(s string) { ui.Text(c, s).FontSize(14).TextColor(t.TextMuted).Padding(32, 12).FillWidth() }
	switch {
	case searching:
		ui.Row(c).FillWidth().Height(40).Shrink(0).PaddingX(12).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, lang.T("搜索结果")).FontSize(15).FontWeight(600).SingleLine()
			ui.Text(c, strconv.Itoa(len(hits))).FontSize(13).TextColor(t.TextMuted).SingleLine()
		})
		if len(hits) == 0 {
			note(lang.F("没有找到「%s」", strings.TrimSpace(a.indQuery)))
			return
		}
	case a.indPage == indPageTpl:
		ui.Scroll(c.Key("ind-tpl")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(0, 0, 16, 0).Children(func() { a.templates(c, t, k) })
		})
		return
	case a.indPage == indPageMine:
		a.customButtons(c, t, k)
		if len(hits) == 0 {
			note(lang.T("还没有自己的指标：新建一个，或者从 TradingView 复制 Pine 脚本后点「从剪贴板导入」。"))
			return
		}
	case a.indPage == indPageFav && len(hits) == 0:
		note(lang.T("点指标前面的 ☆ 收藏，常用的就都在这里。"))
		return
	}
	mixed := searching || a.indPage == indPageFav // the categories mixed: a column says which
	ui.Row(c).FillWidth().Height(30).Shrink(0).PaddingX(12).Gap(12).AlignItems(ui.Center).Children(func() {
		head := func(s string, w float32) ui.Element {
			e := ui.Text(c, lang.T(s)).FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(0)
			if w > 0 {
				e.Width(w)
			}
			return e
		}
		ui.Box(c).Width(indStarW).Shrink(0)
		head("名称", indNameW)
		head("说明", 0).Grow(1).MinWidth(0)
		if mixed {
			head("分类", indCatW)
		}
		head("位置", indPaneW)
		ui.Box(c).Width(indAddedW).Shrink(0)
	})
	ui.Scroll(c.Key("ind-kinds")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 0, 16, 0).Children(func() {
			cat := ""
			for i, kind := range hits {
				if a.indPage == indPageAll && !searching && kind.category != cat {
					cat = kind.category
					ui.Text(c, lang.T(cat)).FontSize(12).TextColor(t.TextMuted).Padding(14, 12, 6, 12).SingleLine()
				}
				a.kindRow(c, t, k, kind, i == a.indIdx, mixed)
			}
		})
	})
}

func (a *application) kindRow(c *ui.Context, t *ui.Theme, k palette, kind *indKind, selected, mixed bool) {
	count := 0
	for _, ind := range a.indicators {
		if ind.Kind == kind.key {
			count++
		}
	}
	hint, ok := a.liveHint(kind) // ok false greys it out: the market cannot have it
	row := ui.Row(c.Key("kind-" + kind.key)).FillWidth().Height(40).Shrink(0).PaddingX(12).Gap(12).AlignItems(ui.Center).
		Radius(8).Cursor(ui.CursorPointer).Label(lang.F("添加 %s", kind.short))
	if !ok {
		row.Cursor(ui.CursorDefault).Tooltip(hint)
	}
	hovered := row.Hovered()
	switch {
	case selected:
		row.Background(k.sel).AccessSelected(true)
		if a.indReveal {
			row.ScrollIntoView()
			a.indReveal = false
		}
	case hovered:
		row.Background(k.hover)
	}
	starred, acted := false, false
	row.Children(func() {
		fav := slices.Contains(a.set.FavKinds, kind.key)
		if fav || hovered {
			label, icon, ink := lang.F("收藏 %s", kind.short), starIcon, t.TextMuted
			if fav {
				label, icon, ink = lang.F("取消收藏 %s", kind.short), starFillIcon, k.amber
			}
			st := ui.ButtonBase(c.Key("fav-"+kind.key)).Size(indStarW, indStarW).Shrink(0).Center().Cursor(ui.CursorPointer).Label(label).Tooltip(label)
			if st.Hovered() && !fav {
				ink = t.Text
			}
			if st.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(ink) }).Clicked() {
				starred = true
				a.afterBuild(func() { a.toggleFavKind(kind.key) })
			}
		} else {
			ui.Box(c).Width(indStarW).Shrink(0)
		}
		name := ui.Text(c, kind.short).FontSize(14).FontWeight(500).Width(indNameW).Shrink(0).SingleLine()
		desc := lang.T(kind.name)
		descInk := t.TextMuted
		switch {
		case kind.broken != "":
			desc, descInk = kind.broken, k.down
		case !ok:
			name.TextColor(t.TextMuted.Alpha(0.6))
			desc, descInk = desc+" · "+hint, t.TextMuted.Alpha(0.6)
		}
		ui.Text(c, desc).FontSize(14).TextColor(descInk).Grow(1).MinWidth(0).SingleLine()
		if mixed {
			ui.Text(c, lang.T(cmp.Or(map[string]string{"自定义": indPageMine}[kind.category], kind.category))).FontSize(13).TextColor(t.TextMuted).Width(indCatW).Shrink(0).SingleLine()
		}
		ui.Text(c, map[bool]string{false: lang.T("主图"), true: lang.T("副图")}[kind.pane]).FontSize(13).TextColor(t.TextMuted).Width(indPaneW).Shrink(0).SingleLine()
		ui.Row(c).Width(indAddedW).Shrink(0).Gap(4).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			if count > 0 {
				fixedText(c, span(lang.F("已添加 %d", count), 12, k.accent, 0))
				// Takes the one added last off the chart, the list left open.
				if legendButton(c, t, k, "kind-del-"+kind.key, lang.F("删除 %s", kind.short), clearIcon).Clicked() {
					acted = true
					var id int64
					for _, ind := range a.indicators {
						if ind.Kind == kind.key {
							id = ind.ID
						}
					}
					a.afterBuild(func() { a.deleteIndicator(id) })
				}
			}
			if kind.custom != "" {
				if legendButton(c, t, k, "edit-"+kind.key, lang.F("编辑 %s", kind.short), editIcon).Clicked() {
					acted = true
					a.later = append(a.later, func() { a.openEditor(kind.key, "") })
				}
			}
		})
	})
	if row.Clicked() && !starred && !acted {
		a.chooseKind(kind)
	}
}

func (a *application) chooseKind(kind *indKind) {
	if _, ok := a.liveHint(kind); !ok {
		return
	}
	a.afterBuild(func() {
		if kind.broken != "" {
			a.openEditor(kind.key, "")
		} else {
			a.addIndicator(kind)
		}
	})
}

func (a *application) openIndicator(id int64) {
	if ind := a.indicatorByID(id); ind != nil {
		a.indEdit, a.indBefore, a.indDialog, a.indEditing = id, cloneIndicator(*ind), true, true
	}
}

// closeIndicator keeps the indicator as set, or puts it back as it was.
func (a *application) closeIndicator(keep bool) {
	if ind := a.indicatorByID(a.indEdit); ind != nil && !keep {
		*ind = cloneIndicator(a.indBefore)
	}
	a.indDialog, a.indEditing, a.indEdit = false, false, 0
	a.save()
}

// indicatorDialog sets an indicator up: its parameters, and its lines'
// colors and widths. As the chart settings, what changes shows at once.
func (a *application) indicatorDialog(c *ui.Context, t *ui.Theme, k palette) {
	if a.indEditing && !a.indDialog { // closed by Escape or a click beside it
		a.closeIndicator(false)
	}
	if !a.indDialog {
		return
	}
	ind := a.indicatorByID(a.indEdit)
	if ind == nil {
		a.indDialog, a.indEditing = false, false
		return
	}
	kind, _ := kindOf(ind.Kind)
	id := strconv.FormatInt(ind.ID, 10)
	_, wh := c.Size()
	dialogBase(c.Key("indicator-dialog"), &a.indDialog, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		const headerH, footerH = 56, 64
		height := min(640, wh-48)
		panel.Width(540).MaxHeight(height).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.F("%s 设置", kind.short))
		ui.Column(c).FillWidth().Children(func() {
			dialogHeader(c, t, k, kind.short+" · "+lang.T(kind.name), "关闭指标设置", func() { a.closeIndicator(false) })
			ui.Scroll(c.Key("ind-settings-" + id)).Grow(1).FillWidth().MinHeight(0).MaxHeight(max(0, height-headerH-footerH-2)).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 28, 16, 24).Children(func() {
					group := "\x00" // the one headed last, none yet
					for _, line := range paramLines(kind.params) {
						if g := kind.params[line[0]].group; g != group {
							section(c, t, cmp.Or(g, "参数"))
							group = g
						}
						a.paramRow(c, kind, ind, id, line)
					}
					if kind.source {
						row(c, "源", func() {
							a.dropdown(c, kind.short+" 源", sources, ind.Source, func(v string) { ind.Source = v }).Width(170).MinWidth(170).Label(lang.F("%s 源", kind.short))
						})
					}
					if kind.offset {
						row(c, "偏移", func() {
							ui.NumberInput(c.Key("ind-offset-"+id), &ind.Offset, -maxOffset, maxOffset, 1).Width(170).Shrink(0).Label(lang.F("%s 偏移", kind.short))
							ui.Text(c, lang.T("根K线")).FontSize(13).TextColor(t.TextMuted)
						})
					}
					a.indicatorStyleSection(c, t, k, kind, ind, id)
				})
			})
			ui.Row(c).FillWidth().Height(footerH).Shrink(0).Padding(0, 20).Gap(10).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				if ui.Button(c, lang.T("恢复默认")).Clicked() {
					fresh := indicator{ID: ind.ID, Kind: ind.Kind, Hidden: ind.Hidden, Height: ind.Height}
					fresh.fix()
					*ind = fresh
				}
				if a.canAlertIndicator(kind) && ui.Button(c, lang.T("添加警报")).Clicked() {
					indID := ind.ID
					a.later = append(a.later, func() { a.closeIndicator(true); a.openIndicatorAlert(indID) })
				}
				if kind.custom != "" && ui.Button(c, lang.T("编辑代码")).Clicked() {
					key := kind.key
					a.later = append(a.later, func() { a.closeIndicator(true); a.openEditor(key, "") })
				}
				ui.Box(c).Grow(1)
				if ui.Button(c, lang.T("取消")).Clicked() {
					a.closeIndicator(false)
				}
				if ui.PrimaryButton(c, lang.T("确认")).Clicked() {
					a.closeIndicator(true)
				}
			})
		})
	})
}

func (a *application) indicatorStyleSection(c *ui.Context, t *ui.Theme, k palette, kind *indKind, ind *indicator, id string) {
	sc := kind.script
	hasPlots := slices.ContainsFunc(kind.plots, func(pl plotDef) bool { return !pl.hidden })
	hasExtra := sc != nil && (len(sc.Hlines) > 0 || len(sc.Bgs) > 0 || len(sc.Barcolors) > 0 || len(sc.Shapes) > 0 ||
		slices.ContainsFunc(sc.Fills, func(f pine.Fill) bool { return !f.Hidden }) ||
		sc.HasBoxes || sc.HasLines || sc.HasLineFills || sc.HasPolylines || sc.HasLabels || sc.HasTables)
	if !hasPlots && !hasExtra {
		return
	}
	section(c, t, "样式")
	toggleRow := func(key, title string, on bool, set func(bool), controls func()) {
		cur := on
		ui.Row(c).FillWidth().MinHeight(40).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c.Key(key), &cur, title).Width(150).Shrink(0).Label(lang.F("显示 %s", title))
			if controls != nil {
				ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(controls)
			}
		})
		if cur != on {
			set(cur)
		}
	}
	for j, pl := range kind.plots {
		if pl.hidden {
			continue
		}
		key := "ind-" + id + "-" + strconv.Itoa(j)
		on := !ind.plotHidden(kind, j)
		set := func(v bool) { ind.setPlotHidden(len(kind.plots), j, !v) }
		title := lang.T(pl.name)
		if pl.dynamic {
			toggleRow(key+"-vis", title, on, set, func() {
				ui.Text(c, lang.T("颜色随脚本")).FontSize(12).TextColor(t.TextMuted).Width(60)
				widthButtons(c, t, k, key+"-width", ind.Widths[j], func(w float64) { ind.Widths[j] = w })
			})
			continue
		}
		if pl.style != plotLine {
			up, down := "上涨", "下跌"
			if pl.style == plotHist {
				up, down = "零轴上方", "零轴下方"
			}
			toggleRow(key+"-vis", title, on, set, func() {
				a.well(c, key+"-up", ind.color(kind, j), func(h hexColor) { ind.Colors[j] = h }).Label(lang.F("%s%s颜色", title, lang.T(up))).Tooltip(lang.T(up))
				a.well(c, key+"-down", ind.downColor(kind, j), func(h hexColor) { ind.Downs[j] = h }).Label(lang.F("%s%s颜色", title, lang.T(down))).Tooltip(lang.T(down))
			})
			continue
		}
		toggleRow(key+"-vis", title, on, set, func() {
			a.well(c, key+"-color", ind.color(kind, j), func(h hexColor) { ind.Colors[j] = h }).Label(lang.F("%s线色", title)).Tooltip(lang.T("线色"))
			widthButtons(c, t, k, key+"-width", ind.Widths[j], func(w float64) { ind.Widths[j] = w })
		})
	}
	if sc == nil {
		return
	}
	itemToggle := func(itemKey, title string) {
		on := !ind.itemHidden(itemKey)
		toggleRow("ind-"+id+"-"+itemKey, title, on, func(v bool) { ind.setItemHidden(itemKey, !v) }, nil)
	}
	for j, h := range sc.Hlines {
		itemToggle(fmt.Sprintf("hline:%d", j), cmp.Or(lang.T(h.Title), lang.F("水平线 %d", j+1)))
	}
	for j, f := range sc.Fills {
		if !f.Hidden {
			itemToggle(fmt.Sprintf("fill:%d", j), cmp.Or(lang.T(f.Title), lang.F("填充 %d", j+1)))
		}
	}
	for j, bg := range sc.Bgs {
		itemToggle(fmt.Sprintf("bg:%d", j), cmp.Or(lang.T(bg.Title), lang.F("背景 %d", j+1)))
	}
	for j, bc := range sc.Barcolors {
		itemToggle(fmt.Sprintf("barcolor:%d", j), cmp.Or(lang.T(bc.Title), lang.F("K 线颜色 %d", j+1)))
	}
	for j, sh := range sc.Shapes {
		itemToggle(fmt.Sprintf("shape:%d", j), cmp.Or(lang.T(sh.Title), lang.F("标记 %d", j+1)))
	}
	for _, layer := range []struct {
		used bool
		key  string
		name string
	}{
		{sc.HasBoxes, "boxes", "方框"},
		{sc.HasLines, "lines", "趋势线"},
		{sc.HasLineFills, "linefills", "线间填充"},
		{sc.HasPolylines, "polylines", "多段线"},
		{sc.HasLabels, "labels", "标签"},
		{sc.HasTables, "tables", "表格"},
	} {
		if layer.used {
			itemToggle(layer.key, lang.T(layer.name))
		}
	}
}

// widthButtons are buttons for line widths 1 to 4, each drawing its width;
// set takes the one clicked.
func widthButtons(c *ui.Context, t *ui.Theme, k palette, key string, cur float64, set func(float64)) {
	for _, w := range []float64{1, 2, 3, 4} {
		b := ui.ButtonBase(c.Key(fmt.Sprintf("%s-%g", key, w))).Size(28, 28).Center().Radius(4).Cursor(ui.CursorPointer).
			Label(lang.F("线宽 %g", w)).Tooltip(lang.F("线宽 %g", w))
		switch {
		case cur == w:
			b.Background(k.chosen)
		case b.Hovered():
			b.Background(k.hover)
		}
		b.Children(func() { ui.Box(c).Width(14).Height(float32(w)).Background(t.Text) })
		if b.Clicked() && cur != w {
			set(w)
		}
	}
}

var editIcon = svg("<path d='M10.5 3 13 5.5 6 12.5H3.5V10z'/><path d='M9 4.5 11.5 7'/>")

// paramRow sets parameter j of ind as its kind has it: a number, a check
// box, a choice or a color.
// paramLines are the places of params as the settings lay them out: a line
// each, or those of one inline in a group on one, as TradingView's; the
// text inputs not set left out.
func paramLines(params []paramDef) [][]int {
	var lines [][]int
	for j, pd := range params {
		if pd.kind == paramFixed {
			continue
		}
		if n := len(lines); n > 0 && pd.inline != "" {
			if prev := params[lines[n-1][0]]; prev.inline == pd.inline && prev.group == pd.group {
				lines[n-1] = append(lines[n-1], j)
				continue
			}
		}
		lines = append(lines, []int{j})
	}
	return lines
}

// paramRow is a line of the settings' inputs: the first one's name, then
// the controls, each but the first after its own name.
func (a *application) paramRow(c *ui.Context, kind *indKind, ind *indicator, id string, line []int) {
	first := kind.params[line[0]]
	if len(line) == 1 && first.kind == paramBool {
		ui.Row(c).FillWidth().MinHeight(40).AlignItems(ui.Center).Children(func() {
			a.paramControl(c, kind, ind, id, line[0], true)
		})
		return
	}
	name := first.name
	if first.kind == paramBool { // its box carries its name
		name = ""
	}
	if len(line) == 1 {
		row(c, name, func() {
			a.paramControl(c, kind, ind, id, line[0], true)
			if first.tip != "" {
				ui.Text(c, lang.T(first.tip)).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0)
			}
		})
		return
	}
	// A line too long for the dialog wraps, each name with its control.
	ui.Row(c).FillWidth().MinHeight(40).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Row(c).Width(150).Height(40).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Text(c, lang.T(name)).FontSize(13)
		})
		ui.Row(c).Grow(1).MinWidth(0).Wrap().GapX(12).GapY(6).Padding(6, 0).AlignItems(ui.Center).Children(func() {
			for n, j := range line {
				ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
					if pd := kind.params[j]; n > 0 && pd.name != "" && pd.kind != paramBool {
						ui.Text(c, lang.T(pd.name)).FontSize(13).Shrink(0).SingleLine()
					}
					a.paramControl(c, kind, ind, id, j, false)
				})
			}
		})
	})
}

// paramControl is input j's control, full width when alone on its line.
func (a *application) paramControl(c *ui.Context, kind *indKind, ind *indicator, id string, j int, alone bool) {
	pd := kind.params[j]
	key := "ind-param-" + id + "-" + strconv.Itoa(j)
	name := lang.T(pd.name)
	label := kind.short + " " + name
	if name == "" { // untitled beside another on its line: read out by its place
		label = kind.short + " " + lang.F("参数 %d", j+1)
	}
	wide, narrow := float32(220), float32(170)
	if !alone {
		wide, narrow = 120, 90
	}
	switch pd.kind {
	case paramBool:
		on := ind.Params[j] != 0
		ui.Checkbox(c.Key(key), &on, name).Label(label)
		ind.Params[j] = map[bool]float64{true: 1, false: 0}[on]
	case paramChoice:
		a.dropdown(c, key, pd.opts, strconv.Itoa(int(ind.Params[j])), func(v string) {
			ind.Params[j], _ = strconv.ParseFloat(v, 64)
		}).Width(wide).MinWidth(narrow).Label(label)
	case paramNumChoice:
		a.dropdown(c, key, pd.opts, strconv.FormatFloat(ind.Params[j], 'f', -1, 64), func(v string) {
			ind.Params[j], _ = strconv.ParseFloat(v, 64)
		}).Width(narrow).MinWidth(narrow).Label(label)
	case paramColor:
		col, _ := toColor(ind.Params[j])
		a.well(c, key, col, func(h hexColor) {
			ind.Params[j] = pine.Pack(h.R, h.G, h.B, h.A)
		}).Label(label)
	default:
		ui.NumberInput(c.Key(key), &ind.Params[j], pd.lo, pd.hi, pd.step).Width(narrow).Shrink(0).Label(label)
	}
}

// customButtons, under the search, make a script of the user's, take one
// from the clipboard, and open the folder they are in.
func (a *application) customButtons(c *ui.Context, t *ui.Theme, k palette) {
	ui.Row(c).FillWidth().Shrink(0).Padding(2, 0, 8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c, lang.T("我的脚本")).FontSize(15).FontWeight(600).SingleLine().Shrink(0)
			ui.Text(c, "Pine Script").FontSize(13).TextColor(t.TextMuted).SingleLine()
		})
		if ui.Button(c, lang.T("从剪贴板导入")).Clicked() {
			a.later = append(a.later, a.importClipboard)
		}
		if ui.Button(c, lang.T("打开文件夹")).Clicked() {
			if dir := a.indicatorsDir(); dir != "" {
				os.MkdirAll(dir, 0o755)
				writeReadme(dir)
				openPath(dir)
			}
		}
		if ui.PrimaryButton(c, lang.T("新建")).Label(lang.T("新建指标")).Clicked() {
			a.later = append(a.later, func() { a.openEditor("", newScript()) })
		}
	})
}

var openPath = func(path string) { mygo.Shell.OpenPath(path) }

// newScript is what a new indicator starts as, in the language shown.
func newScript() string {
	if lang.English() {
		return newScriptEn
	}
	return newScriptZh
}

const newScriptEn = `//@version=6
indicator("My indicator", overlay = true)
length = input.int(20, "Length", minval = 1)
src = input.source(close, "Source")
plot(ta.sma(src, length), "MA", color = color.orange, linewidth = 2)
`

const newScriptZh = `//@version=6
indicator("我的指标", overlay = true)
length = input.int(20, "周期", minval = 1)
src = input.source(close, "源")
plot(ta.sma(src, length), "均线", color = color.orange, linewidth = 2)
`
