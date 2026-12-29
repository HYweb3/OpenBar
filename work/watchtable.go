package main

import (
	"slices"

	"candle/lang"
	"candle/market"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// watchTable fits the same numeric columns to a sidebar row or a cell of the bottom grid.
func (a *application) watchTable(t *ui.Theme, k palette, width func() float32, band bool) {
	prefs := modelValue(a, a.watchColPrefs)
	us := modelValue(a, func() bool { return slices.ContainsFunc(a.watchedSymbols(), market.IsUSStock) })
	type layout struct {
		cols   int
		widths [len(watchColumns)]float32
	}
	columns := ui.NewMemo(func() layout {
		prefs.Get()
		us.Get()
		w := width()
		l := layout{cols: 1}
		if band {
			l.cols = max(1, int(w/watchCellW))
			w = (w - 8 - 16*float32(l.cols-1)) / float32(l.cols)
		}
		for _, col := range a.watchCols(w) {
			for i, spec := range watchColumns {
				if spec.key == col.key {
					l.widths[i] = col.w
				}
			}
		}
		return l
	})
	if !band {
		head := ui.Row().Key("columns-自选").Style(s.Width(s.Fill), s.Height(26), s.NoShrink(true), s.Padding(s.Pad(0, watchRemovePad, 0, 16).Logical()), s.Align(s.Center)).ContextMenu(a.menu(a.watchColsMenu))
		sort := modelValue(a, func() sortBy { return a.set.WatchSort })
		head.Children(func() {
			a.watchSortButton(t, "sym", "自选", nil, sort)
			for i, spec := range watchColumns {
				w := func() float32 { return columns.Get().widths[i] }
				ui.Show(func() bool { return w() > 0 }, func() {
					a.colGrip(k, shownCol{spec.key, spec.label, spec.w})
					a.watchSortButton(t, spec.key, spec.label, w, sort)
				})
			}
		})
	}
	ui.DynamicOn(columns.Get, func(l layout) {
		var nums []shownCol
		for i, spec := range watchColumns {
			if w := l.widths[i]; w > 0 {
				nums = append(nums, shownCol{spec.key, spec.label, w})
			}
		}
		a.watchlistRows(t, k, l.cols, nums)
	})
}

func (a *application) watchSortButton(t *ui.Theme, key, label string, width func() float32, sort *ui.Signal[sortBy]) {
	label = lang.T(label)
	b := ui.Row().Key("sort-"+key).Style(s.Height(s.Fill), s.Gap(3), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(lang.F("按%s排序", label))
	if width == nil {
		b.Style(s.Grow(1), s.MinWidth(0))
	} else {
		b.Style(s.Width(width), s.NoShrink(true), s.Justify(s.End))
	}
	if key == "vol" || key == "cap" {
		b.Tooltip(lang.T("折算成美元"))
	}
	hover := ui.NewSignal(false)
	b.OnHover(hover.Set).OnClick(func() {
		a.set.WatchSort = a.set.WatchSort.next(key)
		a.save()
	})
	on := func() bool { return sort.Get().Col == key }
	b.Children(func() {
		arrow := func() {
			ui.Show(on, func() {
				ui.Icon(chevronIcon).Style(s.Width(9), s.Height(9), s.NoShrink(true), s.TextColor(t.Text), s.Rotate(func() float32 {
					if sort.Get().Desc {
						return 90
					}
					return -90
				}))
			})
		}
		if width != nil {
			arrow()
		}
		ui.Show(func() bool { return width != nil || on() || hover.Get() }, func() {
			ui.Text(label).Style(s.FontSize(11.5), s.TextColor(func() s.Color {
				if on() || hover.Get() {
					return t.Text
				}
				return t.TextMuted.Alpha(.7)
			}), s.SingleLine(true), s.MinWidth(0))
		})
		if width == nil {
			arrow()
		}
	})
}
