package main

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The bar of favorite drawing tools, after TradingView's: the tools starred
// in the column on the left, on a bar that floats over the chart where it
// is dragged by its grip, so that they are at hand where the drawing is.

var (
	starIcon     = svg("<path d='M8 1.8l1.9 3.9 4.2.6-3 3 .7 4.2L8 11.5l-3.8 2 .7-4.2-3-3 4.2-.6z'/>")
	starFillIcon = svg("<path d='M8 1.8l1.9 3.9 4.2.6-3 3 .7 4.2L8 11.5l-3.8 2 .7-4.2-3-3 4.2-.6z' fill='currentColor'/>")
	gripIcon     = svg("<circle cx='6' cy='4' r='.9' fill='currentColor'/><circle cx='10' cy='4' r='.9' fill='currentColor'/><circle cx='6' cy='8' r='.9' fill='currentColor'/><circle cx='10' cy='8' r='.9' fill='currentColor'/><circle cx='6' cy='12' r='.9' fill='currentColor'/><circle cx='10' cy='12' r='.9' fill='currentColor'/>")
)

const (
	favButton = 38 // a tool's button on the bar
	favTradeW = 54 // the 交易 button after the last drawing tool
	favGrip   = 20
)

func (a *application) isFav(kind string) bool { return slices.Contains(a.set.FavTools, kind) }

// toggleFav stars a tool, or takes its star away. The bar keeps the order
// of the column.
func (a *application) toggleFav(kind string) {
	if a.isFav(kind) {
		a.set.FavTools = slices.DeleteFunc(slices.Clone(a.set.FavTools), func(k string) bool { return k == kind })
	} else {
		var out []string
		for _, tl := range drawTools {
			if tl.kind == kind || a.isFav(tl.kind) {
				out = append(out, tl.kind)
			}
		}
		a.set.FavTools = out
		a.set.FavBar = true
	}
	a.save()
}

// favSize is the bar's width and height.
func (a *application) favSize() (float32, float32) {
	return 8 + favGrip + 2 + float32(len(a.set.FavTools))*(favButton+2) + (favTradeW + 2) + 4, favButton + 8
}

// favRoom is how far across and down the charts the bar's top left can go:
// off the price axis and the time axis on the right and at the bottom.
func (a *application) favRoom() (float32, float32) {
	w, h := a.favSize()
	return max(a.area.W-axisW-w, 0), max(a.area.H-timeH-h, 0)
}

// favAt is the bar's top left in the chart. When the docked Order Book panel
// narrows the chart and the bar is kept near its top-right default, step it
// visually below the chart legend without mutating FavX/FavY so it returns to
// the top-right corner once the panel closes.
func (a *application) favAt() (float32, float32) {
	rw, rh := a.favRoom()
	x, y := float32(a.set.FavX)*rw, float32(a.set.FavY)*rh
	if !a.set.OrderBook && !a.set.GEX || a.set.FavY > 0.05 || a.area.W <= 0 || len(a.cells) == 0 {
		return x, y
	}
	w, h := a.favSize()
	n := a.shownCells()
	cells := a.cells[:n]
	if a.maxed >= 0 && a.maxed < n {
		cells = a.cells[a.maxed : a.maxed+1]
	}
	for _, cl := range cells {
		lb := cl.legendBox
		if lb.W <= 0 || lb.H <= 0 || cl.bounds.W <= 0 {
			continue
		}
		lx := lb.X + cl.bounds.X - a.area.X
		ly := lb.Y + cl.bounds.Y - a.area.Y
		if ly > 40 {
			continue
		}
		if x < lx+lb.W+8 && x+w > lx-4 && y < ly+lb.H+6 && y+h > ly {
			y = min(max(y, ly+lb.H+6), rh)
		}
	}
	return x, y
}

// moveFav moves the bar by dx, dy, keeping it on the chart.
func (a *application) moveFav(dx, dy float32) {
	rw, rh := a.favRoom()
	x, y := a.favAt()
	dropAt(&a.set.FavX, &a.set.FavY, x, y, dx, dy, rw, rh)
}

// dropAt moves a dragged bar's top left x, y by dx, dy, keeping it in the
// room rw × rh it may travel, and keeps it in fx, fy as fractions of that
// room: the bar holds its place as the window resizes.
func dropAt(fx, fy *float64, x, y, dx, dy, rw, rh float32) {
	x, y = min(max(x+dx, 0), rw), min(max(y+dy, 0), rh)
	if rw > 0 {
		*fx = float64(x / rw)
	}
	if rh > 0 {
		*fy = float64(y / rh)
	}
}

// dragGrip is the handle a bar floating over the charts is dragged by: move
// takes each step of the drag, and the drop is saved.
func (a *application) dragGrip(c *ui.Context, t *ui.Theme, k palette, key, label, tip string, w, h, icon float32, move func(dx, dy float32)) ui.Element {
	grip := ui.Box(c.Key(key)).Width(w).Height(h).Shrink(0).Center().Radius(4).Cursor(ui.CursorGrab).Label(label).Tooltip(tip)
	if grip.Hovered() || grip.Dragging() {
		grip.Background(k.hover)
	}
	grip.Children(func() { ui.Icon(c, gripIcon).Size(icon, icon).TextColor(t.TextMuted) })
	if dx, dy, ok := grip.Dragged(); ok && (dx != 0 || dy != 0) {
		move(dx, dy)
		c.Invalidate()
	}
	if _, _, ended := grip.DragEnded(); ended {
		a.save()
	}
	return grip
}

// floatingBar lays out a toolbar over the chart, sized to its controls,
// where it was dragged: fx, fy are fractions of the room it leaves in the
// chart, off the price axis and clear of the time axis, the default (0.5, 1)
// docking it bottom-centre. Spacers growing fx : 1-fx and fy : 1-fy place it,
// so it keeps its spot as its controls come and go; what they took is the
// room a drag moves it in. bar lays the bar out, putting grip, its handle
// labelled label, first.
func (a *application) floatingBar(c *ui.Context, t *ui.Theme, k palette, key string, fx, fy *float64, label string, bar func(grip func())) {
	var dx, dy float32
	grip := func() {
		a.dragGrip(c, t, k, key+"-grip", label, lang.T("按住拖动工具栏"), 14, 30, 13, func(x, y float32) { dx, dy = x, y })
	}
	var left, right, top, bottom ui.Element
	ui.Column(c.Key(key + "-lane")).Absolute().Left(0).Top(0).Right(axisW).Bottom(timeH + 12).PassThrough().Children(func() {
		top = ui.Box(c.Key(key + "-top")).Grow(float32(*fy)).PassThrough()
		ui.Row(c.Key(key + "-row")).PassThrough().Children(func() {
			left = ui.Box(c.Key(key + "-left")).Grow(float32(*fx)).PassThrough()
			bar(grip)
			right = ui.Box(c.Key(key + "-right")).Grow(float32(1 - *fx)).PassThrough()
		})
		bottom = ui.Box(c.Key(key + "-bottom")).Grow(float32(1 - *fy)).PassThrough()
	})
	if dx != 0 || dy != 0 {
		l, r, tp, b := left.Bounds(), right.Bounds(), top.Bounds(), bottom.Bounds()
		dropAt(fx, fy, l.W, tp.H, dx, dy, l.W+r.W, tp.H+b.H)
	}
}

// favOn is whether the bar shows, wherever it sits: switched on, with tools,
// the drawings not hidden.
func (a *application) favOn() bool {
	return a.set.FavBar && len(a.set.FavTools) > 0 && !a.set.HideDrawings
}

// favShown is whether the bar floats over the charts: on, not kept in the
// top bar, over the active chart's bars.
func (a *application) favShown() bool {
	return a.favOn() && !a.set.FavTop && a.area.W > axisW && len(a.activeCell().bars) > 0
}

// favRect is the bar in the window, as the last frame laid the charts out;
// empty while it does not show.
func (a *application) favRect() ui.Rect {
	if !a.favShown() {
		return ui.Rect{}
	}
	x, y := a.favAt()
	w, h := a.favSize()
	return ui.Rect{X: a.area.X + x, Y: a.area.Y + y, W: w, H: h}
}

// favBar floats over the charts while it is shown and has tools, one bar
// for them all.
func (a *application) favBar(c *ui.Context, t *ui.Theme, k palette) {
	if !a.favShown() {
		return
	}
	x, y := a.favAt()
	bar := ui.Row(c.Key("fav-bar")).Absolute().Left(x).Top(y).Height(favButton+8).Padding(0, 4).Gap(2).AlignItems(ui.Center).
		Radius(7).Background(k.field).Border(1, k.line).Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.22)).Label(lang.T("常用工具栏"))
	bar.Children(func() {
		a.dragGrip(c, t, k, "fav-grip", lang.T("拖动常用工具栏"), lang.T("按住拖动，右键可固定到顶栏"), favGrip, favButton, 17, a.moveFav).
			ContextMenu(a.favPlaceMenu)
		a.favButtons(c, t, k, favButton, 21, favTradeW)
	})
}

// favTopBar is the bar kept in the top bar, after the drawings' undo and
// redo, while FavTop says so.
func (a *application) favTopBar(c *ui.Context, t *ui.Theme, k palette) {
	if !a.favOn() || !a.set.FavTop {
		return
	}
	divider(c, k)
	ui.Row(c.Key("fav-top")).Shrink(0).Gap(2).Margin(0, 6).AlignItems(ui.Center).Label(lang.T("常用工具栏")).Children(func() {
		a.favButtons(c, t, k, 28, 17, 46)
	})
}

// favPlaceMenu moves the bar between the charts and the top bar.
func (a *application) favPlaceMenu(m *ui.Menu) {
	label := "固定到顶栏"
	if a.set.FavTop {
		label = "改为浮在图表上"
	}
	if m.Item(lang.T(label)).Chosen() {
		a.later = append(a.later, func() {
			a.set.FavTop = !a.set.FavTop
			a.save()
		})
	}
}

// favButtons are the bar's tools, size wide and high, and the trading
// shortcut after them, tradeW wide.
func (a *application) favButtons(c *ui.Context, t *ui.Theme, k palette, size, icon, tradeW float32) {
	for _, kind := range a.set.FavTools {
		tl, ok := toolOf(kind)
		if !ok {
			continue
		}
		b := ui.ButtonBase(c.Key("fav-"+kind)).Size(size, size).Shrink(0).Center().Radius(5).Cursor(ui.CursorPointer).
			Label(lang.F("常用 %s", lang.T(tl.label))).Tooltip(lang.T(tl.label))
		col := t.Text
		switch {
		case a.tool == kind:
			b.Background(k.chosen)
			col = k.accent
		case b.Hovered():
			b.Background(k.hover)
		}
		b.Children(func() { ui.Icon(c, tl.icon).Size(icon, icon).TextColor(col) })
		b.ContextMenu(func(m *ui.Menu) {
			if m.Item(lang.T("从常用工具栏移除")).Chosen() {
				a.later = append(a.later, func() { a.toggleFav(kind) })
			}
			a.favPlaceMenu(m)
		})
		if b.Clicked() {
			a.pickTool(kind)
		}
	}
	// The trading shortcut sits after the last drawing tool (the
	// 空头盈亏比 button in the default layout), on the same bar.
	trade := ui.ButtonBase(c.Key("fav-real-trade")).Width(tradeW).Height(size).Shrink(0).Center().Radius(5).
		Cursor(ui.CursorPointer).Label(lang.T("交易")).Tooltip(lang.T("显示真实交易工具栏"))
	ink := t.Text
	switch {
	case a.realTrade.On:
		trade.Background(k.chosen)
		ink = k.accent
	case trade.Hovered():
		trade.Background(k.hover)
	}
	trade.Children(func() {
		ui.Icon(c, liveTradeIcon).Size(icon-4, icon-4).TextColor(ink)
		ui.Text(c, lang.T("交易")).FontSize(10).FontWeight(600).TextColor(ink).SingleLine()
	})
	trade.ContextMenu(a.favPlaceMenu)
	if trade.Clicked() {
		a.showRealTradingToolbar()
	}
}

// toolWithStar is a tool's button in the column, with, while the pointer
// is on it, a star that puts it on the bar of favorites or takes it off.
func (a *application) toolWithStar(c *ui.Context, t *ui.Theme, k palette, tl drawTool) {
	ui.Box(c.Key("tool-wrap-"+tl.kind)).Size(toolBtn, toolBtn).Shrink(0).Children(func() {
		b := toolButton(c, t, k, "tool-"+tl.kind, tl.label, tl.icon, a.tool == tl.kind)
		fav := a.isFav(tl.kind)
		label, icon, col := lang.T("加入常用工具栏"), starIcon, t.TextMuted
		if fav {
			label, icon, col = lang.T("从常用工具栏移除"), starFillIcon, ui.Hex("#f0b90b")
		}
		b.ContextMenu(func(m *ui.Menu) {
			if m.Item(label).Chosen() {
				a.later = append(a.later, func() { a.toggleFav(tl.kind) })
			}
		})
		star := ui.ButtonBase(c.Key("star-"+tl.kind)).Absolute().Top(-3).Right(-5).Size(16, 16).Center().Radius(8).
			Cursor(ui.CursorPointer).Label(label + " " + tl.label).Tooltip(label)
		star.Children(func() { ui.Icon(c, icon).Size(11, 11).TextColor(col) })
		if !b.Hovered() && !star.Hovered() && !star.Focused() {
			star.Invisible()
		}
		if star.Clicked() {
			a.later = append(a.later, func() { a.toggleFav(tl.kind) })
		}
		if b.Clicked() {
			a.pickTool(tl.kind)
		}
	})
}
