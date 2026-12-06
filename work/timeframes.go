package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// intervalBar is the chart's bar size on the top bar, opening the menu of
// them all, the user's own among them: the starred first, as 常用, then by
// minutes, hours and days. Pinned (IntervalsOnBar), the starred are buttons
// on the bar, the chart's too when it is not among them, and the menu a
// chevron after them, till the bar folds them away.
func (a *application) intervalBar(c *ui.Context, t *ui.Theme, k palette) {
	iv, _ := intervalOf(a.interval)
	pinned := a.set.IntervalsOnBar && a.bar.fold < foldStarred
	if pinned {
		ui.Row(c).Shrink(0).Gap(2).Padding(0, 0, 0, 8).AlignItems(ui.Center).Children(func() {
			for _, o := range a.allIntervals() {
				if o.key == a.interval || slices.Contains(a.set.FavIntervals, o.key) {
					a.intervalChip(c, t, k, o, "iv-bar-")
				}
			}
		})
	}
	b := ui.ButtonBase(c.Key("iv-menu")).Height(28).Shrink(0).Radius(4).Cursor(ui.CursorPointer).
		Label(lang.T("切换周期")).Tooltip(lang.T("切换周期，也可以在图表上直接打数字，如 5、240、2d"))
	if pinned {
		b.Width(22).Center().Margin(0, 6, 0, 2)
	} else {
		b.Padding(0, 6, 0, 10).Margin(0, 6)
	}
	switch {
	case a.ivMenu:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	// A width of its own: restyled, a label is laid out again in the width the
	// last frame left it, which can come out a hair short, and 5分 wrapped.
	w, _ := c.MeasureText(0, ui.Span{Text: iv.name(), Size: 13, Weight: 500})
	b.Children(func() {
		ui.Row(c).FillHeight().Gap(6).AlignItems(ui.Center).Children(func() {
			if !pinned {
				ui.Text(c, iv.name()).FontSize(13).FontWeight(500).TextColor(k.accent).SingleLine().Width(float32(math.Ceil(float64(w))) + 1)
			}
			ui.Icon(c, chevronIcon).Size(10, 10).Shrink(0).Rotate(90).TextColor(t.TextMuted)
		})
	})
	if b.Clicked() {
		a.ivMenu = !a.ivMenu
		a.ivNew = ivNew{unit: ivDays}
	}
	// The list scrolls in what the window has below the bar, the row making
	// a bar size staying at the foot.
	_, wh := c.Size()
	under := b.Bounds()
	room := max(wh-under.Y-under.H-16, 160)
	ui.Popover(c, b, &a.ivMenu, func() {
		ui.Column(c).Width(212).MaxHeight(room).Children(func() {
			ui.Scroll(c.Key("iv-list")).FillWidth().Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(4).Children(func() {
					heading := func(s string) {
						ui.Text(c, lang.T(s)).FontSize(11).TextColor(t.TextMuted).Padding(8, 10, 4, 10).SingleLine()
					}
					heading("常用")
					ui.Grid(c).Columns(4).GapX(2).GapY(2).FillWidth().Padding(0, 0, 4, 0).Children(func() {
						for _, iv := range a.allIntervals() {
							if slices.Contains(a.set.FavIntervals, iv.key) {
								a.intervalChip(c, t, k, iv, "iv-chip-")
							}
						}
					})
					a.pinIntervalsRow(c, t, k)
					group := ""
					for _, iv := range a.allIntervals() {
						if iv.group != group {
							group = iv.group
							heading(group)
						}
						a.intervalRow(c, t, k, iv)
					}
				})
			})
			a.newIntervalRow(c, t, k)
		})
	})
}

// ivUnits are the units the menu's foot makes a bar size of, each as
// parseInterval reads it after the number.
var ivUnits = []struct{ suffix, label string }{{"m", "分"}, {"h", "时"}, {"d", "日"}, {"w", "周"}, {"M", "月"}}

const ivDays = 2 // ivUnits' days, chosen as the menu opens

// ivNew is the bar size being made at the menu's foot: the number typed,
// the unit chosen of ivUnits, and what was wrong with them.
type ivNew struct {
	n    string
	unit int
	err  string
}

// newIntervalRow, at the menu's foot, makes a bar size of a number and a
// unit, 2 日 or 15 日, and shows it.
func (a *application) newIntervalRow(c *ui.Context, t *ui.Theme, k palette) {
	f := &a.ivNew
	labels := make([]string, len(ivUnits))
	for i, u := range ivUnits {
		labels[i] = lang.T(u.label)
	}
	ui.Column(c.Key("iv-new")).FillWidth().Shrink(0).Padding(8).Gap(6).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
		ui.Text(c, lang.T("添加自定义周期")).FontSize(11).TextColor(t.TextMuted).Padding(0, 2).SingleLine()
		ui.Segmented(c.Key("iv-new-unit"), &f.unit, labels...).FillWidth().Label(lang.T("周期单位"))
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			in := ui.TextInput(c.Key("iv-new-n"), &f.n).Grow(1).MinWidth(0).Height(28).FontSize(13).FontFeatures("tnum").
				Background(k.field).Placeholder(lang.T("如 2")).Label(lang.T("周期数量"))
			if ui.Button(c.Key("iv-new-add"), lang.T("添加")).Label(lang.T("添加周期")).Clicked() || in.Submitted() {
				a.newInterval()
			}
		})
		if f.err != "" {
			ui.Text(c, f.err).FontSize(11.5).TextColor(k.downInk).Padding(0, 2)
		}
	})
}

// newInterval keeps the bar size made at the menu's foot among the user's
// own, unless the menu has it already, and shows it.
func (a *application) newInterval() {
	f := &a.ivNew
	n := strings.TrimSpace(f.n)
	iv, ok := parseInterval(n + ivUnits[f.unit].suffix)
	if n == "" || !ok {
		f.err = lang.T("没有这个周期：最多 1440 分、24 小时、365 日、52 周、12 个月")
		return
	}
	a.addInterval(iv.key)
	a.ivMenu = false
	if iv.key != a.interval {
		a.openSynced(a.symbol, iv.key)
	}
}

// pinIntervalsRow, under 常用, pins them to the top bar or takes them off.
func (a *application) pinIntervalsRow(c *ui.Context, t *ui.Theme, k palette) {
	on := a.set.IntervalsOnBar
	row := ui.Row(c.Key("iv-pin")).FillWidth().Height(30).Padding(0, 10).Gap(8).AlignItems(ui.Center).Radius(4).
		Cursor(ui.CursorPointer).Label(lang.T("常用周期固定在顶栏"))
	if row.Hovered() {
		row.Background(k.hover)
	}
	row.Children(func() {
		ui.Text(c, lang.T("常用周期固定在顶栏")).FontSize(13).TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
		ui.Box(c).Size(14, 14).Shrink(0).Children(func() {
			if on {
				ui.Icon(c, checkIcon).Size(14, 14).TextColor(k.accent)
			}
		})
	})
	if row.Clicked() {
		a.set.IntervalsOnBar = !on
		a.bar.need = [len(a.bar.need)]float32{} // the widths were of the bar with them, or without
		a.save()
	}
}

// intervalChip is a bar size as a button, among 常用 atop the menu or, with
// key "iv-bar-", on the top bar: a click shows it.
func (a *application) intervalChip(c *ui.Context, t *ui.Theme, k palette, iv interval, key string) {
	chosen := iv.key == a.interval
	b := ui.ButtonBase(c.Key(key + iv.key)).Height(28).PaddingX(6).Center().Radius(4).Cursor(ui.CursorPointer).Label(iv.name())
	col := t.Text
	switch {
	case chosen:
		b.Background(k.chosen)
		col = k.accent
	case b.Hovered():
		b.Background(k.hover)
	}
	w, _ := c.MeasureText(0, ui.Span{Text: iv.name(), Size: 13}) // as intervalBar's, not to wrap
	b.Children(func() {
		ui.Text(c, iv.name()).FontSize(13).TextColor(col).SingleLine().Width(float32(math.Ceil(float64(w))) + 1)
	})
	if b.Clicked() {
		a.ivMenu = false
		if !chosen {
			a.openSynced(a.symbol, iv.key)
		}
	}
}

// intervalRow is a bar size in the menu: a click shows it, its star puts
// it among 常用 or takes it off, the menu staying open; one of the user's
// own has an × that deletes it. The last starred stays: 常用 keeps one.
func (a *application) intervalRow(c *ui.Context, t *ui.Theme, k palette, iv interval) {
	chosen := iv.key == a.interval
	starred := slices.Contains(a.set.FavIntervals, iv.key)
	row := ui.Row(c.Key("iv-row-"+iv.key)).FillWidth().Height(30).Padding(0, 4, 0, 10).Gap(8).AlignItems(ui.Center).Radius(4).
		Cursor(ui.CursorPointer).Label(iv.name())
	col := t.Text
	switch {
	case chosen:
		row.Background(k.chosen)
		col = k.accent
	case row.Hovered():
		row.Background(k.hover)
	}
	var star, drop ui.Element
	row.Children(func() {
		ui.Text(c, iv.name()).FontSize(13).TextColor(col).Grow(1).MinWidth(0).SingleLine()
		label := lang.F("把%s加到常用", iv.name())
		icon, ink := starIcon, t.TextMuted.Alpha(0.6)
		if starred {
			label, icon, ink = lang.F("把%s从常用移除", iv.name()), starFillIcon, k.amber
		}
		star = ui.ButtonBase(c.Key("iv-star-"+iv.key)).Size(24, 24).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
		if star.Hovered() {
			star.Background(k.hover)
			if !starred {
				ink = k.amber
			}
		}
		star.Children(func() { ui.Icon(c, icon).Size(14, 14).TextColor(ink) })
		if !iv.custom() {
			return
		}
		label = lang.F("删除自定义周期%s", iv.name())
		drop = ui.ButtonBase(c.Key("iv-drop-"+iv.key)).Size(24, 24).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
		if drop.Hovered() {
			drop.Background(k.hover)
		}
		drop.Children(func() { ui.Icon(c, clearIcon).Size(12, 12).TextColor(t.TextMuted) })
	})
	switch {
	case drop.Clicked():
		a.dropInterval(iv.key)
	case star.Clicked():
		a.starInterval(iv.key, !starred)
	case row.Clicked():
		a.ivMenu = false
		if !chosen {
			a.openSynced(a.symbol, iv.key)
		}
	}
}

// starInterval puts key among 常用, or takes it off, and saves.
func (a *application) starInterval(key string, on bool) {
	favs := slices.DeleteFunc(slices.Clone(a.set.FavIntervals), func(s string) bool { return s == key })
	if on {
		favs = append(favs, key)
	}
	if len(favs) == 0 {
		return
	}
	a.set.FavIntervals = favIntervals(favs, a.set.CustomIntervals)
	a.save()
}

// allIntervals are the menu's bar sizes, the user's own among them.
func (a *application) allIntervals() []interval { return intervalsWith(a.set.CustomIntervals) }

// addInterval keeps key, a bar size typed over the chart or made at the
// menu's foot that the menu lacks, among the user's own, and saves.
func (a *application) addInterval(key string) {
	if iv, ok := intervalOf(key); ok && iv.custom() && !slices.Contains(a.set.CustomIntervals, key) {
		a.set.CustomIntervals = append(a.set.CustomIntervals, key)
		a.save()
	}
}

// dropInterval deletes key, one of the user's own, from the menu and from
// 常用, and saves; a chart showing it keeps it till it shows another.
func (a *application) dropInterval(key string) {
	a.set.CustomIntervals = slices.DeleteFunc(slices.Clone(a.set.CustomIntervals), func(s string) bool { return s == key })
	a.set.FavIntervals = favIntervals(slices.DeleteFunc(slices.Clone(a.set.FavIntervals), func(s string) bool { return s == key }), a.set.CustomIntervals)
	a.save()
}

// ivQuick is TradingView's 切换周期: a digit typed over the chart opens it
// with the digit in it, and what is typed (5, 240, 4h, 1M, 6) shows the
// bar size it reads as; Enter switches to it, one the menu lacks kept in
// it as the user's own.
type ivQuick struct {
	open, shown bool
	text        string
	// seed is the digit that opened it, typed in it at seeded: the key's
	// own text, should it come after, doubles it.
	seed   string
	seeded time.Time
}

// stockCode is whether digits typed over the chart are a stock's code,
// not a bar size: a 0 and more (000001, 00700), five digits or more, or
// more minutes than a day has (6007 on the way to 600795).
func stockCode(s string) bool {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return false
	}
	n, _ := strconv.Atoi(s)
	return len(s) >= 2 && s[0] == '0' || len(s) >= 5 || n > 1440
}

func (a *application) openIntervalQuick(digit string) {
	a.ivq = ivQuick{open: true, text: digit, seed: digit, seeded: time.Now()}
}

// intervalQuick is the box ivQuick opens over the charts. Digits that are
// a stock's code (stockCode) the symbol search takes over.
func (a *application) intervalQuick(c *ui.Context, t *ui.Theme, k palette) {
	q := &a.ivq
	if !q.open {
		q.shown = false
		return
	}
	if q.seed != "" {
		if q.text == q.seed+q.seed && time.Since(q.seeded) < 100*time.Millisecond {
			q.text = q.seed
		}
		if time.Since(q.seeded) >= 100*time.Millisecond {
			q.seed = ""
		} else {
			c.After(100 * time.Millisecond)
		}
	}
	text := strings.TrimSpace(q.text)
	if stockCode(text) {
		q.open = false
		a.later = append(a.later, func() { a.openSymSearch(text) })
		return
	}
	first := !q.shown
	q.shown = true
	iv, ok := parseInterval(text)
	dialogBase(c.Key("iv-quick"), &q.open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.2))
		panel.Width(260).Radius(10).Background(k.bg).Border(1, k.line).Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("切换周期"))
		ui.Column(c).FillWidth().Padding(14, 16, 16, 16).Gap(10).Children(func() {
			ui.Text(c, lang.T("切换周期")).FontSize(13).FontWeight(600).TextColor(t.Text)
			in := ui.TextInput(c.Key("iv-quick-input"), &q.text).FillWidth().Height(36).FontSize(15).Background(k.field).Label(lang.T("周期"))
			if first {
				in.Focus()
			}
			ui.Row(c).FillWidth().Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
				switch {
				case ok:
					ui.Row(c).Height(24).PaddingX(8).Radius(4).AlignItems(ui.Center).Background(k.chosen).Children(func() {
						ui.Text(c, iv.name()).FontSize(13).FontWeight(600).TextColor(k.accent).SingleLine()
					})
					hint := "回车切换"
					if !slices.ContainsFunc(a.allIntervals(), func(o interval) bool { return o.key == iv.key }) {
						hint = "回车切换，并加进周期菜单"
					}
					ui.Text(c, lang.T(hint)).FontSize(12).TextColor(t.TextMuted).SingleLine()
				case text != "":
					ui.Text(c, lang.T("没有这个周期")).FontSize(12).TextColor(t.TextMuted).SingleLine()
				}
			})
			if in.Submitted() && ok {
				q.open = false
				a.addInterval(iv.key)
				if iv.key != a.interval {
					a.openSynced(a.symbol, iv.key)
				}
			}
		})
	})
}
