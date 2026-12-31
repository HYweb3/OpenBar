package main

import (
	"fmt"
	"slices"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A chartWindow is a window of charts: the main one, whose charts are the
// tab shown, or one opened from it to put on another display. The
// application embeds the one being built, drawn or handled, as it does the
// cell, so that a.cells and a.active are that window's whichever it is.
//
// Between events that is the front window, the one last used, whose charts
// the dialogs and the keys act on. What runs behind the user's back (post,
// the feeds) runs on the main window. Real and paper orders and the
// strategies' alerts follow the main window's active chart alone: another
// window coming to the front never changes what is traded.
type chartWindow struct {
	key string // its place on the screen is kept under it; "" for the main window
	os  osWindow

	// The layout's charts, cells holding them all, those it hides too (as
	// TradingView keeps them, for a layout with more), and the one the
	// toolbar acts on.
	cells     []*cell
	active    int
	maxed     int    // the chart maximized, -1 for none
	splitHeld string // the line between charts being dragged

	bar          barFit  // how much the top bar folds to fit
	area         ui.Rect // the charts' area in the window, as the last frame had it
	onCharts     bool    // the pointer is over the charts, no dialog on top of them
	chartContext *ui.Context
	legendLayout *ui.Signal[int]
	menu         *menuKeys // the popover showing, nil for none

	// link has the window follow the main one's market, and it this one's.
	link bool
	// away keeps set.Layout, set.Sync and the splits, which are the
	// embedded window's, while another is; and the name and the watchlist of
	// the tab the window was, for when it is one again.
	away tabSettings
}

// osWindow is what a chartWindow needs of the system's window.
type osWindow interface {
	Focus()
	Destroy()
	SetTitle(string)
}

// osWindowOptions are a window to open: its content, and what to do as it
// comes to the front and once it is closed. mayClose says whether the user
// may close it now.
type osWindowOptions struct {
	key, title    string
	width, height int
	view          func()
	focused       func()
	mayClose      func() bool
	closed        func()
}

// windowSettings are what the settings keep of a window but the main one.
type windowSettings struct {
	Key  string
	Link bool `json:",omitempty"`
	tabSettings
}

// uiReader publishes a projection of the model to window's elements; a nil
// window is a panel's, which shows the front window's.
type uiReader struct {
	window  *chartWindow
	publish func()
}

// trades reports whether the chart at hand is the one orders and the
// strategies' alerts go by: the main window's active one.
func (a *application) trades() bool {
	return a.chartWindow == a.mainWindow() && a.cell == a.activeCell()
}

func (a *application) mainWindow() *chartWindow { return a.windows[0] }

// enter makes w the embedded window, its active chart the cell.
func (a *application) enter(w *chartWindow) {
	if w == a.chartWindow {
		return
	}
	old := a.chartWindow
	old.away.Layout, old.away.Sync = a.set.Layout, a.set.Sync
	old.away.Splits = a.set.Splits[a.layoutID()]
	a.chartWindow = w
	a.set.Layout, a.set.Sync = w.away.Layout, w.away.Sync
	if id := a.layoutID(); id != "s" { // one chart has nothing to split
		a.setSplitsOf(id, w.away.Splits)
	}
	a.cell = a.activeCell()
}

// in runs fn with w as the window. After it the window is the one before,
// or the front one if fn closed that.
func (a *application) in(w *chartWindow, fn func()) {
	if w == a.chartWindow {
		fn()
		return
	}
	was, cell := a.chartWindow, a.cell
	onActive := cell == a.activeCell()
	a.nested++
	a.enter(w)
	defer func() {
		a.nested--
		// activate leaves the window it brings to the front, while nested, for
		// the outermost return to enter.
		if !slices.Contains(a.windows, was) || a.nested == 0 && a.front != was {
			was, onActive = a.front, true
		}
		a.enter(was)
		if !onActive {
			a.cell = cell
		}
	}()
	fn()
}

// windowOf is the window showing c, nil for a chart of a tab not shown.
func (a *application) windowOf(c *cell) *chartWindow {
	if len(a.windows) < 2 {
		return nil
	}
	for _, w := range a.windows {
		if slices.Contains(w.cells, c) {
			return w
		}
	}
	return nil
}

// windowCells are the charts of every window's layout, those it hides too.
func (a *application) windowCells() []*cell {
	if len(a.windows) < 2 {
		return a.cells
	}
	var all []*cell
	for _, w := range a.windows {
		all = append(all, w.cells...)
	}
	return all
}

// inEachWindow runs fn on each window's active chart.
func (a *application) inEachWindow(fn func()) {
	for _, w := range slices.Clone(a.windows) {
		if slices.Contains(a.windows, w) {
			a.in(w, func() { a.on(a.activeCell(), fn) })
		}
	}
}

// activate brings w to the front, as it takes the focus or a press. Not
// while a dialog is open: it edits a chart of the window it is in.
func (a *application) activate(w *chartWindow) {
	if w == a.front || a.modalOpen() || a.typing() || !slices.Contains(a.windows, w) {
		return
	}
	a.in(a.front, func() { a.on(a.activeCell(), func() { a.creating, a.drag = nil, dragNone }) })
	a.front = w
	if a.nested == 0 {
		a.enter(w)
	}
	a.publishUI()
}

// newWindowKey is the first key no window has: a window opened again comes
// up where the last with its key was.
func (a *application) newWindowKey() string {
	for i := 1; ; i++ {
		key := fmt.Sprintf("chart-%d", i)
		if !slices.ContainsFunc(a.windows, func(w *chartWindow) bool { return w.key == key }) {
			return key
		}
	}
}

func windowFrom(ws windowSettings, cells []*cell) *chartWindow {
	return &chartWindow{key: ws.Key, link: ws.Link, cells: cells, maxed: -1,
		active: min(max(ws.Active, 0), len(cells)-1),
		away:   tabSettings{Layout: ws.Layout, Sync: ws.Sync, Splits: ws.Splits, Name: ws.Name, Deck: ws.Deck}}
}

// savedWindow is what the settings keep of w.
func (a *application) savedWindow(w *chartWindow) (ws windowSettings) {
	a.in(w, func() {
		ws = windowSettings{Key: w.key, Link: w.link, tabSettings: tabSettings{Layout: a.set.Layout,
			Active: a.active, Sync: a.set.Sync, Splits: slices.Clone(a.set.Splits[a.layoutID()]), Name: w.away.Name, Deck: w.away.Deck}}
		for _, c := range a.cells {
			ws.Charts = append(ws.Charts, c.saved())
		}
	})
	return ws
}

// openChartInWindow opens a copy of c, the chart right-clicked, in a window
// of its own.
func (a *application) openChartInWindow(c *cell) {
	cs := cloneChart(c.saved())
	w := windowFrom(windowSettings{Key: a.newWindowKey()}, []*cell{newCell(cs, a.set.Chart)})
	a.windows = append(a.windows, w)
	a.in(w, func() { a.open(cs.Symbol, cs.Interval) })
	a.showWindow(w)
	a.save()
}

// openTabInWindow moves tab i to a window of its own, its charts keeping
// their bars and feeds. The last tab stays, a copy of it going instead.
func (a *application) openTabInWindow(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.captureTab()
	ts := a.tabs[i].tabSettings
	ws := windowSettings{Key: a.newWindowKey(), tabSettings: ts}
	var w *chartWindow
	if len(a.tabs) == 1 {
		var cells []*cell
		for _, cs := range ts.Charts {
			cells = append(cells, newCell(cloneChart(cs), a.set.Chart))
		}
		w = windowFrom(ws, cells)
		a.windows = append(a.windows, w)
		a.in(w, func() {
			for _, c := range a.cells[:a.shownCells()] {
				a.on(c, func() { a.open(c.symbol, c.interval) })
			}
		})
	} else {
		w = windowFrom(ws, a.tabs[i].cells)
		a.dropTab(i)
		a.windows = append(a.windows, w)
	}
	a.showWindow(w)
	a.save()
	a.watchQuotes()
}

// dockWindow makes w's charts a tab of the main window, w closing.
func (a *application) dockWindow(w *chartWindow) {
	ws := a.savedWindow(w)
	a.forgetWindow(w)
	a.in(a.mainWindow(), func() {
		a.captureTab()
		a.tabs = append(a.tabs, &tab{tabSettings: ws.tabSettings, cells: w.cells})
		a.set.Tabs = append(slices.Clone(a.set.Tabs), ws.tabSettings)
		a.showCaptured(len(a.tabs) - 1)
	})
	if os := a.mainWindow().os; os != nil {
		os.Focus()
	}
}

// windowClosed drops w and its charts, as closing a tab does.
func (a *application) windowClosed(w *chartWindow) {
	if a.quitting || !slices.Contains(a.windows, w) { // kept for the next start, or docked
		return
	}
	for _, c := range w.cells {
		a.on(c, a.park)
	}
	a.forgetWindow(w)
	a.save()
	a.watchQuotes()
}

// forgetWindow takes w off the windows and closes it, its charts as they are.
func (a *application) forgetWindow(w *chartWindow) {
	a.windows = slices.DeleteFunc(a.windows, func(o *chartWindow) bool { return o == w })
	if a.front == w {
		a.front = a.mainWindow()
	}
	if a.chartWindow == w {
		a.enter(a.front)
	}
	if w.os != nil {
		w.os.Destroy()
		w.os = nil
	}
}

// closeWindows leaves the main window alone, for settings that replace all.
func (a *application) closeWindows() {
	for _, w := range slices.Clone(a.windows[1:]) {
		for _, c := range w.cells {
			a.on(c, a.park)
		}
		a.forgetWindow(w)
	}
	a.set.Windows = nil
}

// showWindow opens w on the screen.
func (a *application) showWindow(w *chartWindow) {
	if a.openOS == nil {
		return
	}
	w.os = a.openOS(osWindowOptions{
		key: w.key, title: a.windowTitle(w), width: 960, height: 640,
		view:     func() { a.renderWindow(w) },
		focused:  func() { a.activate(w) },
		mayClose: func() bool { return a.quitting || a.front != w || !a.modalOpen() },
		closed:   func() { a.windowClosed(w) },
	})
}

func (a *application) windowTitle(w *chartWindow) string {
	c := w.cells[w.active]
	base, _ := a.names(c.symbol)
	iv, _ := intervalOf(c.interval)
	return base + " · " + iv.name() + " — OpenBar"
}

// linkWindows has the windows linked with the one whose market changed
// show it too.
func (a *application) linkWindows() {
	from, sym := a.chartWindow, a.activeCell().symbol
	if a.linking || sym == "" || from != a.mainWindow() && !from.link {
		return
	}
	a.linking = true
	defer func() { a.linking = false }()
	for _, w := range slices.Clone(a.windows) {
		if w == from || w != a.mainWindow() && !w.link {
			continue
		}
		a.in(w, func() {
			if act := a.activeCell(); act.symbol != sym {
				a.openSynced(sym, act.interval)
			}
		})
	}
}

// renderWindow is a window but the main one: a bar with the market, the bar
// sizes and the indicators, and the charts.
func (a *application) renderWindow(w *chartWindow) {
	a.in(w, func() {
		c := ui.Current()
		a.chartContext, a.legendLayout = c, ui.NewSignal(0)
		sk := a.skin(c)
		ui.Watch(modelValue(a, func() string { return a.windowTitle(w) }).Get, func(title, _ string) {
			if w.os != nil {
				w.os.SetTitle(title)
			}
		})
		shown := modelValue(a, func() [2]string { cl := a.activeCell(); return [2]string{cl.symbol, cl.interval} })
		layout := modelValue(a, func() tabSelection { return tabSelection{zoom: a.maxed, layout: a.set.Layout} })
		narrow := func() bool { return c.Size().Get().Width < 760 }
		root := ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(func() mygostyle.Color { return sk.palette.Get().bg }))
		root.OnPressInside(func() { a.activate(w) })
		root.Children(func() {
			sk.region(func(t *ui.Theme, k palette) {
				type bar struct {
					shown  [2]string
					narrow bool
					title  ui.TitleBar
				}
				ui.DynamicOn(func() bar { return bar{shown.Get(), narrow(), c.TitleBar().Get()} }, func(b bar) {
					a.in(w, func() {
						a.bar.fold = foldMore
						if b.narrow {
							a.bar.fold = foldStarred
						}
						a.windowBar(t, k, b.title)
					})
				})
			})
			sk.region(func(t *ui.Theme, k palette) {
				ui.DynamicOn(layout.Get, func(tabSelection) { a.in(w, func() { a.chartArea(t, k) }) })
			})
			a.dialogs(sk)
			a.shortcuts()
			a.modalShade()
		})
	})
}

func (a *application) windowBar(t *ui.Theme, k palette, title ui.TitleBar) {
	w := a.chartWindow
	left := float32(6)
	if title.Left > 0 {
		left = title.Left + 10
	}
	ui.Row().Key("window-bar").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(max(title.Height, tabBarHeight)), mygostyle.NoShrink(true), mygostyle.Padding(0, title.Right+6, 0, left), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.bg), mygostyle.BorderWidth(0, 0, 1, 0), mygostyle.BorderColor(k.line)).Children(func() {
		a.headline(t, k)
		divider(k)
		a.intervalBar(t, k)
		divider(k)
		a.indicatorsButton(t, k)
		ui.Box().Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill)).DragWindow()
		linked := modelValue(a, func() bool { return w.link })
		link := windowButton(t, "window-link", lang.T("联动品种"), lang.T("和主窗口一起切换品种"), linkIcon)
		link.Style(mygostyle.Dynamic(func() mygostyle.Attr {
			if linked.Get() {
				return mygostyle.Background(k.chosen)
			}
			return mygostyle.Hover(mygostyle.Background(k.hover))
		}))
		link.OnClick(func() {
			w.link = !w.link
			if w.link { // the main window's market from now on
				a.in(a.mainWindow(), a.linkWindows)
			}
			a.save()
		})
		dock := windowButton(t, "window-dock", lang.T("放回主窗口"), lang.T("放回主窗口，成为一个标签"), dockIcon)
		dock.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		dock.OnClick(func() { a.post(func() { a.dockWindow(w) }) })
	})
}

var (
	linkIcon   = svg("<path d='M6.5 9.5l3-3M7 4.5l1.2-1.2a3 3 0 0 1 4.3 4.3L11.3 8.8M9 11.5l-1.2 1.2a3 3 0 0 1-4.3-4.3l1.2-1.2'/>")
	dockIcon   = svg("<path d='M2.5 3h11v10h-11zM2.5 6h11M8 7.5v4M6.3 9.8 8 11.5l1.7-1.7'/>")
	windowIcon = svg("<path d='M7 3H3v10h10V9M9.5 2.5h4v4M13.5 2.5 8 8'/>")
)

func windowButton(t *ui.Theme, key, label, tip string, icon *ui.SVG) ui.Element {
	b := ui.ButtonBase().Key(key).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Margin(0, 2), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(tip)
	return b.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(t.TextMuted))
	})
}

// modalShade covers a window while a dialog is open in the front one, a
// press on it showing where.
func (a *application) modalShade() {
	home := a.readerWindow()
	covered := modelValue(a, func() bool { return a.modalOpen() && (home == nil || home != a.front) })
	ui.Show(covered.Get, func() {
		ui.Box().Key("modal-shade").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.ZIndex(50), mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.25))).
			Label(lang.T("先关闭另一个窗口里的对话框")).OnClick(func() {
			if a.front.os != nil {
				a.front.os.Focus()
			}
		})
	})
}

// A panelWindow is a panel in a window of its own: it shows, and acts on,
// the front window's active chart.
type panelWindow struct {
	kind    string
	context *ui.Context
	os      osWindow
}

// syncPanels opens and closes the panels' windows as the settings have them.
func (a *application) syncPanels() {
	a.syncPanel("watchlist", lang.T("自选列表"), 380, 720, a.set.Chart.Watchlist == "window", func() {
		if a.set.Chart.Watchlist == "window" {
			a.set.Chart.Watchlist = ""
		}
	})
	a.syncPanel("screener", lang.T("技术扫描器"), 920, 660, a.set.Screener.Window, func() {
		a.set.Screener.Window = false
		a.closeScreener()
	})
}

func (a *application) syncPanel(kind, title string, width, height int, want bool, closed func()) {
	i := slices.IndexFunc(a.panels, func(p *panelWindow) bool { return p.kind == kind })
	if want == (i >= 0) || a.quitting {
		return
	}
	if !want {
		p := a.panels[i]
		a.panels = slices.Delete(a.panels, i, i+1)
		if p.os != nil {
			p.os.Destroy()
		}
		return
	}
	p := &panelWindow{kind: kind}
	a.panels = append(a.panels, p)
	if kind == "screener" {
		a.runScreener()
	}
	if a.openOS == nil {
		return
	}
	p.os = a.openOS(osWindowOptions{
		key: kind, title: title + " — OpenBar", width: width, height: height,
		view:     func() { a.renderPanel(p) },
		focused:  func() {},
		mayClose: func() bool { return true },
		closed: func() {
			if a.quitting || !slices.Contains(a.panels, p) {
				return
			}
			a.panels = slices.DeleteFunc(a.panels, func(o *panelWindow) bool { return o == p })
			closed()
			a.save()
		},
	})
}

// readerWindow is the window whose elements are being built, nil in a panel's.
func (a *application) readerWindow() *chartWindow {
	if len(a.panels) > 0 {
		c := ui.Current()
		if slices.ContainsFunc(a.panels, func(p *panelWindow) bool { return p.context == c }) {
			return nil
		}
	}
	return a.chartWindow
}

func (a *application) renderPanel(p *panelWindow) {
	c := ui.Current()
	p.context = c
	sk := a.skin(c)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(func() mygostyle.Color { return sk.palette.Get().bg })).Children(func() {
		sk.region(func(t *ui.Theme, k palette) {
			ui.DynamicOn(c.TitleBar().Get, func(bar ui.TitleBar) {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(max(bar.Height, tabBarHeight)), mygostyle.NoShrink(true), mygostyle.Padding(0, bar.Right, 0, max(bar.Left+10, 16)), mygostyle.Align(mygostyle.Center)).DragWindow().Children(func() {
					title := "自选列表"
					if p.kind == "screener" {
						title = "技术扫描器"
					}
					ui.Text(lang.T(title)).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
				})
			})
		})
		sk.region(func(t *ui.Theme, k palette) {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
				if p.kind == "screener" {
					a.screenerBody(t, k)
					return
				}
				a.watchBar(t, k)
				a.watchTable(t, k, func() float32 { return c.Size().Get().Width }, false)
				a.watchDetail(t, k)
			})
		})
		a.modalShade()
	})
}
