package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// What the user keeps by name, after TradingView's templates and layouts:
// a template is a chart's indicators, put on any chart from 指标; a
// workspace the layout as it is, each chart's market, bars and indicators,
// the splits and what the charts sync, put back from the layout menu.

type indTemplate struct {
	Name       string
	Indicators []indicator
}

type workspace struct {
	Name   string
	Layout string `json:",omitempty"`
	Charts []chartSettings
	Active int
	Sync   syncSettings
	Splits [][]float64 `json:",omitempty"` // the layout's, as dragged
	// Auto is the strategy bound to this template: its indicator, parameters,
	// signal alerts and run bindings. Old layouts have none and keep the
	// settings they had. Runs are always restored stopped.
	Auto *autoTradeSettings `json:",omitempty"`
}

// cloneChart is cs sharing nothing with it.
func cloneChart(cs chartSettings) chartSettings {
	cs.Indicators = slices.Clone(cs.Indicators)
	for j := range cs.Indicators {
		cs.Indicators[j] = cloneIndicator(cs.Indicators[j])
	}
	cs.Compares = slices.Clone(cs.Compares)
	if cs.Offset != nil {
		o := *cs.Offset
		cs.Offset = &o
	}
	return cs
}

// cloneAutoSettings copies a strategy's saved settings with its run bindings,
// sharing no edit record with the template's source.
func cloneAutoSettings(src autoTradeSettings) autoTradeSettings {
	out := src
	out.Runs = slices.Clone(src.Runs)
	for i := range out.Runs {
		if e := out.Runs[i].Edit; e != nil {
			copy := *e
			out.Runs[i].Edit = &copy
		}
	}
	return out
}

// applyWorkspaceStrategy brings the template's strategy back with its charts.
// A template never touches a strategy that is already trading: replacing the
// global settings would rebind an armed run mid-flight and could send an order
// against the wrong chart or account. With nothing running, the template's
// settings and run bindings are restored stopped, so opening it cannot place
// an order by itself; the global auto-start opt-in is left as the user set it.
func (a *application) applyWorkspaceStrategy(w workspace) {
	if w.Auto == nil {
		return
	}
	if len(a.runningAutoRuns()) != 0 {
		reason := lang.T("有自动策略正在运行，已保留当前策略；模板中的策略未恢复，请先停止策略再打开模板")
		a.autoAlert = reason
		a.notify(reason, "")
		return
	}
	saved := cloneAutoSettings(*w.Auto)
	saved.AutoStart = a.set.AutoTrade.AutoStart
	for i := range saved.Runs {
		saved.Runs[i].On = false
	}
	a.set.AutoTrade = saved
	a.restoreAutoRuns()
}

// fixKept fits what a damaged file holds: no name, a name kept twice (the
// last wins, as saving again under it does), charts too few for the
// layout or more than there can be.
func fixKept(s *settings) {
	s.Templates = keepNamed(s.Templates, func(t *indTemplate) string { return t.Name })
	for i := range s.Templates {
		s.Templates[i].Indicators = fixIndicators(s.Templates[i].Indicators)
	}
	s.Workspaces = keepNamed(s.Workspaces, func(w *workspace) string { return w.Name })
	s.Workspaces = slices.DeleteFunc(s.Workspaces, func(w workspace) bool { return len(w.Charts) == 0 })
	for i := range s.Workspaces {
		w := &s.Workspaces[i]
		w.Charts = w.Charts[:min(len(w.Charts), maxCells)]
		for j := range w.Charts {
			w.Charts[j].fix()
		}
		if _, n := layoutOf(w.Layout); n == 1 {
			w.Layout = "" // one chart, or a name this version does not know
		}
		_, n := layoutOf(w.Layout)
		for len(w.Charts) < n {
			w.Charts = append(w.Charts, cloneChart(w.Charts[0]))
		}
		w.Active = min(max(w.Active, 0), n-1)
	}
	if !slices.ContainsFunc(s.Workspaces, func(w workspace) bool { return w.Name == s.Workspace }) {
		s.Workspace = ""
	}
}

// keepNamed drops those with no name and, of those named alike, the earlier.
func keepNamed[T any](list []T, name func(*T) string) []T {
	out := make([]T, 0, len(list))
	for i := range list {
		n := name(&list[i])
		if strings.TrimSpace(n) == "" {
			continue
		}
		out = slices.DeleteFunc(out, func(o T) bool { return name(&o) == n })
		out = append(out, list[i])
	}
	return out
}

// putNamed is list with v in place of the one named alike, else at the end.
func putNamed[T any](list []T, v T, name func(*T) string) []T {
	list = slices.Clone(list)
	if i := slices.IndexFunc(list, func(o T) bool { return name(&o) == name(&v) }); i >= 0 {
		list[i] = v
		return list
	}
	return append(list, v)
}

func templateName(t *indTemplate) string { return t.Name }
func workspaceName(w *workspace) string  { return w.Name }

// saveTemplate keeps the active chart's indicators as name.
func (a *application) saveTemplate(name string) {
	name = strings.TrimSpace(name)
	if name == "" || len(a.indicators) == 0 {
		return
	}
	tp := indTemplate{Name: name, Indicators: cloneChart(chartSettings{Indicators: a.indicators}).Indicators}
	a.set.Templates = putNamed(a.set.Templates, tp, templateName)
	a.save()
}

// applyTemplate puts tp's indicators on the chart in place of its own, as
// TradingView's templates do; adding, after its own.
func (a *application) applyTemplate(tp indTemplate, adding bool) {
	add := cloneChart(chartSettings{Indicators: tp.Indicators}).Indicators
	if !adding {
		a.indicators = fixIndicators(add)
		clear(a.series)
		clear(a.paneViews)
		a.save()
		return
	}
	for i := range add {
		add[i].ID = 0 // numbered after the chart's own
	}
	a.indicators = fixIndicators(append(slices.Clone(a.indicators), add...))
	a.save()
}

// saveWorkspace keeps the layout as name: the charts it shows and how.
func (a *application) saveWorkspace(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	n := a.shownCells()
	a.captureAutoRuns()
	auto := cloneAutoSettings(a.set.AutoTrade)
	w := workspace{Name: name, Layout: a.set.Layout, Active: min(a.active, n-1), Sync: a.set.Sync,
		Splits: slices.Clone(a.set.Splits[a.layoutID()]), Auto: &auto}
	for _, c := range a.cells[:n] {
		cs := cloneChart(c.saved())
		cs.Spacing, cs.Offset = 0, nil // kept layouts sync, and the zoom fits this machine's screen
		w.Charts = append(w.Charts, cs)
	}
	a.set.Workspaces = putNamed(a.set.Workspaces, w, workspaceName)
	a.set.Workspace = name
	a.save()
}

// loadWorkspace shows the charts w keeps in place of those there: the
// layout's charts stop asking for their bars and w's start.
func (a *application) loadWorkspace(w workspace) {
	for _, c := range a.cells[:a.shownCells()] {
		a.on(c, a.park)
	}
	a.cells = a.cells[:0:0]
	for _, cs := range w.Charts {
		a.cells = append(a.cells, newCell(cloneChart(cs), a.set.Chart))
	}
	a.applyWorkspaceStrategy(w)
	a.set.Layout, a.set.Sync, a.set.Workspace, a.maxed = w.Layout, w.Sync, w.Name, -1
	a.setSplitsOf(a.layoutID(), w.Splits)
	a.active = w.Active
	a.cell = a.activeCell()
	for _, c := range a.cells[:a.shownCells()] {
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
	a.save()
}

func (a *application) setSplitsOf(id string, all [][]float64) {
	splits := maps.Clone(a.set.Splits)
	if splits == nil {
		splits = map[string][][]float64{}
	}
	if all == nil {
		delete(splits, id)
	} else {
		splits[id] = slices.Clone(all)
	}
	a.set.Splits = splits
}

// defaultTemplateName is the indicators' short names, as a name to start from.
func (a *application) defaultTemplateName() string {
	var parts []string
	for _, ind := range a.indicators {
		if k, ok := kindOf(ind.Kind); ok {
			parts = append(parts, k.short)
		}
	}
	name := strings.Join(parts, " + ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40]) + "…"
	}
	return name
}

// templates, at the top of the list of indicators, are those kept: a
// click puts one on the chart; 存为模板 names the chart's to keep.
func (a *application) templates(t *ui.Theme, k palette) {
	type templateState struct {
		naming, empty bool
		count         int
	}
	state := modelValue(a, func() templateState { return templateState{a.tplNaming, len(a.indicators) == 0, len(a.set.Templates)} })
	ui.DynamicOn(state.Get, func(templateState) { a.templateRows(t, k) })
}

func (a *application) templateRows(t *ui.Theme, k palette) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(28), mygostyle.Padding(mygostyle.Pad(16, 12, 6, 0).Logical()), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("指标模板")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.Grow(1))
		if !a.tplNaming && len(a.indicators) > 0 {
			ui.Button(lang.T("存为模板")).Label(lang.T("把图上的指标存为模板")).OnClick(func() {
				a.tplNaming, a.tplName, a.tplFocus = true, a.defaultTemplateName(), true
				a.publishUI()
			})
		}
	})
	if a.tplNaming {
		taken := func(name string) bool {
			return slices.ContainsFunc(a.set.Templates, func(o indTemplate) bool { return o.Name == strings.TrimSpace(name) })
		}
		nameRow(k, "tpl-name", &a.tplName, &a.tplFocus, "模板名称", taken, func(keep bool) {
			if keep {
				a.saveTemplate(a.tplName)
			}
			a.tplNaming = false
			a.publishUI()
		})
	}
	if len(a.set.Templates) == 0 && !a.tplNaming {
		ui.Text(lang.T("把图上的一组指标存下来，换个图表一点就全套加上。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(4, 12), mygostyle.Width(mygostyle.Fill))
	}
	for i, tp := range a.set.Templates {
		row := ui.Row().Key(fmt.Sprintf("tpl-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.NoShrink(true), mygostyle.Padding(0, 12), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("套用模板 %s", tp.Name))
		row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		row.Children(func() {
			ui.Text(tp.Name).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.NoShrink(true), mygostyle.MaxWidth(200), mygostyle.SingleLine(true))
			var parts []string
			for _, ind := range tp.Indicators {
				if kind, ok := kindOf(ind.Kind); ok {
					parts = append(parts, kind.short)
				}
			}
			ui.Text(strings.Join(parts, " · ")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true))
			legendButton(t, k, fmt.Sprintf("tpl-add-%d", i), lang.F("追加模板 %s", tp.Name), plusIcon).OnClick(func() {
				a.applyTemplate(tp, true)
			})
			legendButton(t, k, fmt.Sprintf("tpl-del-%d", i), lang.F("删除模板 %s", tp.Name), trashIcon).OnClick(func() {
				name := tp.Name
				a.set.Templates = slices.DeleteFunc(slices.Clone(a.set.Templates), func(o indTemplate) bool { return o.Name == name })
				a.save()
			})
		})
		row.OnClick(func() {
			a.applyTemplate(tp, false)
		})
	}
}

// workspaces, in the layout menu, are the layouts kept: a click shows one,
// the + beside it opens a new tab with it, and 保存当前布局 names the one
// shown to keep.
func (a *application) workspaces(t *ui.Theme, k palette, m *menuKeys) {
	type workspaceState struct {
		naming  bool
		current string
		count   int
	}
	state := modelValue(a, func() workspaceState { return workspaceState{a.wsNaming, a.set.Workspace, len(a.set.Workspaces)} })
	ui.DynamicOn(state.Get, func(workspaceState) { a.workspaceRows(t, k, m) })
}

func (a *application) workspaceRows(t *ui.Theme, k palette, m *menuKeys) {
	ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(6, 0), mygostyle.Background(k.line))
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 6, 4, 6), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.Text(lang.T("保存的布局模板")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		ui.Box().Style(mygostyle.Grow(1)) // the button at the end, level with each layout's + and ×
		if !a.wsNaming {
			ui.Button(lang.T("保存布局模板")).Label(lang.T("把当前布局和每个图表的标的、周期、指标、策略一起存下来")).OnClick(func() {
				// The one opened last, to save it again as it is now; else a new one.
				name := a.set.Workspace
				if name == "" {
					name = lang.F("我的布局 %d", len(a.set.Workspaces)+1)
				}
				a.wsNaming, a.wsName, a.wsFocus = true, name, true
				a.publishUI()
			})
		}
	})
	if a.wsNaming {
		taken := func(name string) bool {
			return slices.ContainsFunc(a.set.Workspaces, func(o workspace) bool { return o.Name == strings.TrimSpace(name) })
		}
		nameRow(k, "ws-name", &a.wsName, &a.wsFocus, "布局名称", taken, func(keep bool) {
			if keep {
				a.saveWorkspace(a.wsName)
			}
			a.wsNaming = false
			a.publishUI()
		})
	}
	if len(a.set.Workspaces) == 0 && !a.wsNaming {
		ui.Text(lang.T("存下布局、每个图表的标的、周期、指标和策略，用模板打开时一次到位。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(0, 6, 4, 6), mygostyle.MaxWidth(300))
	}
	for i, w := range a.set.Workspaces {
		root, _ := layoutOf(w.Layout)
		current := w.Name == a.set.Workspace
		row := m.row(ui.Row().Key(fmt.Sprintf("ws-%d", i)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 6), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("打开布局 %s", w.Name)))
		switch {
		case current:
			row.Style(mygostyle.Background(k.chosen))
		default:
			row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		}
		row.Children(func() {
			col := t.TextMuted
			if current {
				col = k.accent
			}
			layoutIcon(root, col)
			ui.Text(w.Name).Style(mygostyle.FontSize(13), mygostyle.MinWidth(0), mygostyle.MaxWidth(220), mygostyle.SingleLine(true))
			ui.Box().Style(mygostyle.Grow(1)) // the + and the × sit at the row's end, however long the name
			// A new tab from this layout, as the strip's + asks; the row itself
			// opens it here.
			legendButton(t, k, fmt.Sprintf("ws-new-%d", i), lang.F("用布局 %s 新建", w.Name), plusIcon).OnClick(func() {
				saved := w
				a.setPopup(&a.layoutMenu, false)
				a.tabAddAs(saved)
			})
			legendButton(t, k, fmt.Sprintf("ws-del-%d", i), lang.F("删除布局 %s", w.Name), trashIcon).OnClick(func() {
				name := w.Name
				a.set.Workspaces = slices.DeleteFunc(slices.Clone(a.set.Workspaces), func(o workspace) bool { return o.Name == name })
				if a.set.Workspace == name {
					a.set.Workspace = ""
				}
				a.save()
			})
		})
		row.OnClick(func() {
			a.setPopup(&a.layoutMenu, false)
			a.loadWorkspace(w)
		})
	}
}

// nameRow is a name being typed for what is kept, with 保存 and 取消;
// Enter keeps it, Escape does not. A name taken already is saved over:
// the button says 覆盖.
func nameRow(k palette, key string, name *string, focus *bool, label string, taken func(string) bool, done func(keep bool)) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 6, 6, 6), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
		nameValue := ui.NewSignal(*name)
		in := ui.TextInput(nameValue).OnChange(func() { *name = nameValue.Peek() })
		in.Key(key).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T(label))
		if *focus {
			in.Focus()
			*focus = false
		}
		keep := func() {
			if strings.TrimSpace(*name) != "" {
				done(true)
			}
		}
		in.OnSubmit(keep)
		saveLabel := func() string {
			if taken(nameValue.Get()) {
				return lang.T("覆盖")
			}
			return lang.T("保存")
		}
		ui.Button(saveLabel).Key(key + "-save").OnClick(keep)
		ui.Button(lang.T("取消")).OnClick(func() { done(false) })
	})
}
