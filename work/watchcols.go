package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// watchColumn is one of the watchlist's columns of numbers: its key, which
// it sorts by too, its name, its width until dragged, and whether it starts
// hidden.
type watchColumn struct {
	key, label string
	w          float32
	hidden     bool
}

var watchColumns = [...]watchColumn{
	{"last", "最新价", priceColW, false},
	{"chg", "涨跌", amountColW, false},
	{"pct", "涨跌%", pctColW, false},
	{"ext", "盘前/后", extColW, false},
	{"vol", "成交额", volColW, true},
	{"cap", "市值", volColW, true},
}

// A column's edge drags it between colMinW and colMaxW wide; a market's
// name keeps symMinW at least, the columns that leave it less going.
const volColW, extColW, colMinW, colMaxW, symMinW = 72, 62, 48, 200, 62

// watchColPref is a column as set from the watchlist's header: hidden or
// not, and its width as dragged, 0 for its own.
type watchColPref struct {
	Key    string
	Hidden bool    `json:",omitempty"`
	W      float64 `json:",omitempty"`
}

// watchColPrefs are the settings' columns, one for each of watchColumns in
// its order, those the settings lack as they start.
func (a *application) watchColPrefs() [len(watchColumns)]watchColPref {
	var out [len(watchColumns)]watchColPref
	for i, col := range watchColumns {
		out[i] = watchColPref{Key: col.key, Hidden: col.hidden}
		if j := slices.IndexFunc(a.set.WatchCols, func(p watchColPref) bool { return p.Key == col.key }); j >= 0 {
			out[i].Hidden = a.set.WatchCols[j].Hidden
			if w := a.set.WatchCols[j].W; w > 0 {
				out[i].W = min(max(w, colMinW), colMaxW)
			}
		}
	}
	return out
}

// setWatchCol changes column key's settings with set, and saves them.
func (a *application) setWatchCol(key string, set func(*watchColPref)) {
	prefs := a.watchColPrefs()
	if i := slices.IndexFunc(prefs[:], func(p watchColPref) bool { return p.Key == key }); i >= 0 {
		set(&prefs[i])
		a.set.WatchCols = prefs[:]
		a.save()
	}
}

// shownCol is a column of numbers as a row lays it out.
type shownCol struct {
	key, label string
	w          float32
}

// watchCols are the columns of the watchlist's rows rowW wide: those shown,
// as wide as dragged, the pre-market and after-hours move (Ext) while a US
// stock is watched; where the market's name would have less than symMinW,
// the move in price goes, as it always did, then turnover, then Ext, and last
// the market cap, which shows only as asked for.
func (a *application) watchCols(rowW float32) []shownCol {
	var cols []shownCol
	us := slices.ContainsFunc(a.watchedSymbols(), market.IsUSStock)
	for i, p := range a.watchColPrefs() {
		if p.Hidden || p.Key == "ext" && !us {
			continue
		}
		w := watchColumns[i].w
		if p.W > 0 {
			w = float32(p.W)
		}
		cols = append(cols, shownCol{p.Key, watchColumns[i].label, w})
	}
	for _, drop := range []string{"chg", "vol", "ext", "cap"} {
		left := rowW - 12 - watchRemovePad
		for _, col := range cols {
			left -= col.w + 6
		}
		if left >= symMinW {
			break
		}
		cols = slices.DeleteFunc(cols, func(col shownCol) bool { return col.key == drop })
	}
	return cols
}

// watchColsMenu switches the watchlist's columns of numbers on and off, the
// market's always showing, and puts them back as they started.
func (a *application) watchColsMenu(m *ui.Menu) {
	for i, p := range a.watchColPrefs() {
		m.Item(lang.T(watchColumns[i].label)).ID("col-" + p.Key).Checked(!p.Hidden).OnClick(func() {
			a.setWatchCol(p.Key, func(p *watchColPref) { p.Hidden = !p.Hidden })
		})
	}
	m.Separator()
	m.Item(lang.T("恢复默认的列和列宽")).ID("cols-reset").Disabled(a.set.WatchCols == nil).OnClick(func() {
		a.set.WatchCols = nil
		a.save()
	})
}

var columnsIcon = svg("<rect x='2' y='3' width='12' height='10' rx='1.5'/><path d='M6.5 3v10M10 3v10'/>")

// colGrip is the edge left of column col in the watchlist's header, dragged
// to make it wider or narrower; a double click gives it its own width.
func (a *application) colGrip(k palette, col shownCol) {
	label := lang.F("拖动调整「%s」列宽", lang.T(col.label))
	grip := ui.Box().Key("col-grip-"+col.key).Style(s.Width(6), s.Height(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorResizeColumn)).Label(label)
	grip.Draw(func(p *ui.Painter, r ui.Rect) {
		if p.Hovered() || p.Pressed() {
			p.Fill(ui.Rect{X: r.X + (r.W-2)/2, Y: r.Y + (r.H-16)/2, W: 2, H: 16}, k.accent.Alpha(.6), 1)
		}
	})
	onHandleDrag(grip, func(dx, _ float32) {
		prefs := a.watchColPrefs()
		for i := range prefs {
			if prefs[i].Key == col.key {
				w := prefs[i].W
				if w == 0 {
					w = float64(watchColumns[i].w)
				}
				prefs[i].W = min(max(w-float64(alongText(dx)), colMinW), colMaxW)
			}
		}
		a.set.WatchCols = prefs[:]
		a.publishUI()
	}, a.save, func() { a.setWatchCol(col.key, func(p *watchColPref) { p.W = 0 }) })
}
