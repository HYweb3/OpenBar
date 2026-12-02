package main

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// intervalBar is the chart's bar size on the top bar, one button the same
// in every width, opening the menu of them all: the starred first, as
// 常用, then by minutes, hours and days.
func (a *application) intervalBar(c *ui.Context, t *ui.Theme, k palette) {
	iv, _ := intervalOf(a.interval)
	b := ui.ButtonBase(c.Key("iv-menu")).Height(28).Shrink(0).Padding(0, 6, 0, 10).Margin(0, 6).Radius(4).Cursor(ui.CursorPointer).
		Label(lang.T("切换周期")).Tooltip(lang.T("切换周期，也可以在图表上直接打数字，如 5、240"))
	switch {
	case a.ivMenu:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	// A width of its own: restyled, a label is laid out again in the width the
	// last frame left it, which can come out a hair short, and 5分 wrapped.
	w, _ := c.MeasureText(0, ui.Span{Text: lang.T(iv.label), Size: 13, Weight: 500})
	b.Children(func() {
		ui.Row(c).FillHeight().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, lang.T(iv.label)).FontSize(13).FontWeight(500).TextColor(k.accent).SingleLine().Width(float32(math.Ceil(float64(w))) + 1)
			ui.Icon(c, chevronIcon).Size(10, 10).Shrink(0).Rotate(90).TextColor(t.TextMuted)
		})
	})
	if b.Clicked() {
		a.ivMenu = !a.ivMenu
	}
	ui.Popover(c, b, &a.ivMenu, func() {
		ui.Column(c).Width(212).Padding(4).Children(func() {
			heading := func(s string) {
				ui.Text(c, lang.T(s)).FontSize(11).TextColor(t.TextMuted).Padding(8, 10, 4, 10).SingleLine()
			}
			heading("常用")
			ui.Grid(c).Columns(4).GapX(2).GapY(2).FillWidth().Padding(0, 0, 4, 0).Children(func() {
				for _, iv := range intervals {
					if slices.Contains(a.set.FavIntervals, iv.key) {
						a.intervalChip(c, t, k, iv)
					}
				}
			})
			group := ""
			for _, iv := range intervals {
				if iv.group != group {
					group = iv.group
					heading(group)
				}
				a.intervalRow(c, t, k, iv)
			}
		})
	})
}

// intervalChip is a starred bar size among 常用, atop the menu: a click
// shows it.
func (a *application) intervalChip(c *ui.Context, t *ui.Theme, k palette, iv interval) {
	chosen := iv.key == a.interval
	b := ui.ButtonBase(c.Key("iv-chip-" + iv.key)).Height(28).Center().Radius(4).Cursor(ui.CursorPointer).Label(lang.T(iv.label))
	col := t.Text
	switch {
	case chosen:
		b.Background(k.chosen)
		col = k.accent
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() { ui.Text(c, lang.T(iv.label)).FontSize(13).TextColor(col).SingleLine() })
	if b.Clicked() {
		a.ivMenu = false
		if !chosen {
			a.openSynced(a.symbol, iv.key)
		}
	}
}

// intervalRow is a bar size in the menu: a click shows it, its star puts
// it among 常用 or takes it off, the menu staying open. The last starred
// stays: 常用 keeps one.
func (a *application) intervalRow(c *ui.Context, t *ui.Theme, k palette, iv interval) {
	chosen := iv.key == a.interval
	starred := slices.Contains(a.set.FavIntervals, iv.key)
	row := ui.Row(c.Key("iv-row-"+iv.key)).FillWidth().Height(30).Padding(0, 4, 0, 10).Gap(8).AlignItems(ui.Center).Radius(4).
		Cursor(ui.CursorPointer).Label(lang.T(iv.label))
	col := t.Text
	switch {
	case chosen:
		row.Background(k.chosen)
		col = k.accent
	case row.Hovered():
		row.Background(k.hover)
	}
	var star ui.Element
	row.Children(func() {
		ui.Text(c, lang.T(iv.label)).FontSize(13).TextColor(col).Grow(1).MinWidth(0).SingleLine()
		label := lang.F("把%s加到常用", lang.T(iv.label))
		icon, ink := starIcon, t.TextMuted.Alpha(0.6)
		if starred {
			label, icon, ink = lang.F("把%s从常用移除", lang.T(iv.label)), starFillIcon, k.amber
		}
		star = ui.ButtonBase(c.Key("iv-star-"+iv.key)).Size(24, 24).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).Label(label).Tooltip(label)
		if star.Hovered() {
			star.Background(k.hover)
			if !starred {
				ink = k.amber
			}
		}
		star.Children(func() { ui.Icon(c, icon).Size(14, 14).TextColor(ink) })
	})
	switch {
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
	a.set.FavIntervals = favIntervals(favs)
	a.save()
}

// ivQuick is TradingView's 切换周期: a digit typed over the chart opens it
// with the digit in it, and what is typed (5, 240, 4h, 1M) shows the bar
// size it reads as; Enter switches to it.
type ivQuick struct {
	open, shown bool
	text        string
	// seed is the digit that opened it, typed in it at seeded: the key's
	// own text, should it come after, doubles it.
	seed   string
	seeded time.Time
}

func (a *application) openIntervalQuick(digit string) {
	a.ivq = ivQuick{open: true, text: digit, seed: digit, seeded: time.Now()}
}

// intervalQuick is the box ivQuick opens over the charts. Three digits or
// more that are no bar size (600 on the way to 600795) are a stock's code:
// the symbol search takes them over.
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
	if codeQuery(text) && !slices.Contains([]string{"120", "240", "720"}, text) {
		q.open = false
		a.later = append(a.later, func() { a.openSymSearch(text) })
		return
	}
	first := !q.shown
	q.shown = true
	iv, ok := parseInterval(text)
	ui.DialogBase(c.Key("iv-quick"), &q.open, func(backdrop, panel ui.Element) {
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
						ui.Text(c, lang.T(iv.label)).FontSize(13).FontWeight(600).TextColor(k.accent).SingleLine()
					})
					ui.Text(c, lang.T("回车切换")).FontSize(12).TextColor(t.TextMuted).SingleLine()
				case text != "":
					ui.Text(c, lang.T("没有这个周期")).FontSize(12).TextColor(t.TextMuted).SingleLine()
				}
			})
			if in.Submitted() && ok {
				q.open = false
				if iv.key != a.interval {
					a.openSynced(a.symbol, iv.key)
				}
			}
		})
	})
}
