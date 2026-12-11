package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

type searchFilter struct{ query, kind, exchange string }

// filter is what the search for q shows: the category and exchange picked
// last, kept in the settings as TradingView keeps them.
func (a *application) filter(q string) searchFilter {
	return searchFilter{q, a.set.SearchKind, a.set.SearchExchange}
}

// bqSectionsOf is biquote's kinds as the sections the search files them in.
func bqSectionsOf(kinds map[string]string) map[string]string {
	out := make(map[string]string, len(kinds))
	for id, kind := range kinds {
		if sec := bqKindSection(kind); sec != "" {
			out[id] = sec
		}
	}
	return out
}

// bqSections are biquote's own kinds, as the venue names them, in the order
// the filters show them.
var bqSections = []watchSection{
	{"bq_forex", "Biquote 外汇"},
	{"bq_stock", "Biquote 股票"},
	{"bq_crypto", "Biquote 加密"},
	{"bq_commodity", "Biquote 商品"},
	{"bq_index", "Biquote 指数"},
}

// bqKindSection is the section biquote's kind goes in, "" for a kind we do
// not know.
func bqKindSection(kind string) string {
	switch kind {
	case "Forex":
		return "bq_forex"
	case "Stock":
		return "bq_stock"
	case "Crypto":
		return "bq_crypto"
	case "Commodity":
		return "bq_commodity"
	case "Index":
		return "bq_index"
	}
	return ""
}

// sectionLabel is the name a section shows under, a data source's own kind
// among them and one of ours where the search parts one out.
func sectionLabel(key string) string {
	switch key {
	case "bq":
		return "Biquote"
	}
	for _, list := range [][]watchSection{sections, bqSections} {
		if i := slices.IndexFunc(list, func(s watchSection) bool { return s.key == key }); i >= 0 {
			return list[i].label
		}
	}
	return key
}

var searchVenues = []struct {
	option
	kinds string
}{
	{option{"Binance", "Binance"}, "crypto perp"},
	{option{"Bybit", "Bybit"}, "crypto perp"},
	{option{"MEXC", "MEXC"}, "crypto perp"},
	{option{"Bitget", "Bitget"}, "crypto perp"},
	{option{"Hyperliquid", "Hyperliquid"}, "perp"},
	{option{"CME", "CME"}, "futures"},
	{option{"SHFE", "上期所"}, "futures"},
	{option{"DCE", "大商所"}, "futures"},
	{option{"CZCE", "郑商所"}, "futures"},
	{option{"CFFEX", "中金所"}, "futures"},
	{option{"GFEX", "广期所"}, "futures"},
	{option{"INE", "上期能源"}, "futures"},
	{option{"US", "美股"}, "us"},
	{option{"CBOE", "Cboe"}, "us"},
	{option{"SSE", "上交所"}, "cn"},
	{option{"SZSE", "深交所"}, "cn"},
	{option{"HKEX", "港交所"}, "hk"},
	{option{"KRX", "韩国交易所"}, "kr"},
	{option{"TSE", "东京证券交易所"}, "jp"},
	{option{"Biquote", "Biquote"}, "bq"},
}

func symbolExchange(sym string) string {
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	if ex, ok := market.ExchangeOf(sym); ok {
		return ex.Name
	}
	ex, _, _ := strings.Cut(sym, ":")
	return ex
}

// browseHits is the app's version, adding the data-source markets it has read.
func (a *application) browseHits(pairs []market.Ticker, watch []string) []market.Ticker {
	return browseHits(pairs, watch, a.bqList)
}

// catOfSection is the asset class a search section belongs to: the watchlist's
// own, the perpetuals among the coins, and the venues' own kinds.
func catOfSection(key string) string {
	switch key {
	case "crypto", "perp", "bq_crypto":
		return "crypto"
	case "us", "cn", "hk", "kr", "bq_stock":
		return "stock"
	case "bq_index", "index":
		return "index"
	case "fx", "bq_forex":
		return "forex"
	case "futures":
		return "futures"
	case "bq_commodity":
		return "commodity"
	}
	return ""
}

func browseHits(pairs []market.Ticker, watch []string, extra ...[]market.Instrument) []market.Ticker {
	byID := make(map[string]market.Ticker, len(pairs))
	for _, pair := range pairs {
		byID[pair.Symbol] = pair
	}
	seen := make(map[string]bool, len(pairs)+len(watch))
	var hits []market.Ticker
	add := func(h market.Ticker) {
		if !seen[h.Symbol] {
			seen[h.Symbol] = true
			hits = append(hits, h)
		}
	}
	for _, sym := range watch {
		h := byID[sym]
		h.Symbol = sym
		add(h)
	}
	for _, in := range localMarkets {
		add(market.Ticker{Symbol: in.ID})
	}
	for _, list := range extra {
		for _, in := range list {
			add(market.Ticker{Symbol: in.ID})
		}
	}
	for _, in := range market.PopularOnly() {
		add(market.Ticker{Symbol: in.ID})
	}
	usd := dollars(pairs)
	slices.SortStableFunc(pairs, func(a, b market.Ticker) int { return cmp.Compare(usd(b), usd(a)) })
	for _, pair := range pairs {
		add(pair)
	}
	return hits
}

func (a *application) searchGroups(f searchFilter) []hitGroup {
	groups := a.foundFor(f.query).groups
	if f.kind == "" && f.exchange == "" {
		return groups
	}
	var filtered []hitGroup
	for _, g := range groups {
		if f.kind != "" && g.sec.key != f.kind {
			continue
		}
		if f.exchange != "" {
			var hits []market.Ticker
			for _, h := range g.hits {
				if symbolExchange(h.Symbol) == f.exchange {
					hits = append(hits, h)
				}
			}
			g.hits = hits
		}
		if len(g.hits) > 0 {
			filtered = append(filtered, g)
		}
	}
	return filtered
}

// symbolFilters is the symbol search's categories, as TradingView's: grey
// pills, the one picked dark. Picking one keeps the type the same weight, so
// none of them moves.
func (a *application) symbolFilters(c *ui.Context, t *ui.Theme, k palette, field ui.Element) {
	ui.Row(c.Key("market-filters")).FillWidth().Shrink(0).Wrap().Padding(2, 28, 12, 28).Gap(6).Children(func() {
		category := func(key, label string) {
			on := a.set.SearchKind == key
			b := ui.ButtonBase(c.Key("category-" + key)).Height(34).PaddingX(15).Center().Radius(17).Cursor(ui.CursorPointer).
				Label(lang.T(label)).AccessSelected(on)
			bg, ink := k.sel, t.Text
			switch {
			case on:
				bg, ink = t.Text, k.bg
			case b.Hovered():
				bg = k.line
			}
			b.Background(bg).Children(func() { ui.Text(c, lang.T(label)).FontSize(14).TextColor(ink).SingleLine() })
			if b.Clicked() {
				if a.set.SearchKind != key {
					a.set.SearchKind, a.set.SearchExchange = key, ""
					a.save()
				}
				field.Focus()
			}
		}
		category("", "全部")
		for _, sec := range sections {
			category(sec.key, sec.label)
		}
	})
}

// exchangeMenu is the symbol search's 交易所 ⌄ beside the field: the exchanges
// of the category picked, in a menu, the one picked showing on the button.
// Nothing when the category has one exchange or none.
func (a *application) exchangeMenu(c *ui.Context, t *ui.Theme, k palette, field ui.Element) {
	var venues []option
	for _, ex := range searchVenues {
		if a.set.SearchKind == "" || slices.Contains(strings.Fields(ex.kinds), a.set.SearchKind) {
			venues = append(venues, ex.option)
		}
	}
	if len(venues) < 2 {
		a.exMenu = false
		return
	}
	shown := lang.T("全部")
	for _, v := range venues {
		if v.key == a.set.SearchExchange {
			shown = lang.T(v.label)
		}
	}
	b := ui.ButtonBase(c.Key("exchange-menu")).Height(34).Padding(0, 12, 0, 14).Shrink(0).Radius(17).Border(1, k.line).
		Cursor(ui.CursorPointer).Label(lang.T("选择交易所"))
	if a.exMenu || b.Hovered() {
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Row(c).FillHeight().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, lang.T("交易所")).FontSize(14).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, shown).FontSize(14).TextColor(t.Text).SingleLine()
			ui.Icon(c, chevronIcon).Size(10, 10).Shrink(0).Rotate(90).TextColor(t.TextMuted)
		})
	})
	if b.Clicked() {
		a.exMenu = !a.exMenu
	}
	// The menu scrolls in what the window has below the button: above it,
	// in the dialog's top, it would not fit.
	_, wh := c.Size()
	under := b.Bounds()
	room := max(wh-under.Y-under.H-16, 160)
	ui.Popover(c, b, &a.exMenu, func() {
		ui.Scroll(c.Key("exchange-list")).Width(200).MaxHeight(room).Children(func() {
			item := func(key, label string) {
				on := a.set.SearchExchange == key
				// Not the bare name, which the rows show too.
				name := lang.T(label)
				if key != "" {
					name = lang.F("交易所：%s", lang.T(label))
				}
				r := ui.ButtonBase(c.Key("exchange-" + key)).FillWidth().Height(32).PaddingX(10).Radius(6).Cursor(ui.CursorPointer).
					Label(name).AccessSelected(on)
				if r.Hovered() {
					r.Background(k.hover)
				}
				r.Children(func() {
					ui.Row(c).FillWidth().FillHeight().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T(label)).FontSize(13).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
						if on {
							ui.Icon(c, checkIcon).Size(14, 14).Shrink(0).TextColor(k.accent)
						}
					})
				})
				if r.Clicked() {
					if !on {
						a.set.SearchExchange = key
						a.save()
					}
					a.exMenu = false
					field.Focus()
				}
			}
			ui.Column(c).FillWidth().Padding(4).Children(func() {
				item("", "全部交易所")
				for _, v := range venues {
					item(v.key, v.label)
				}
			})
		})
	})
}

// A row of the symbol search's, as TradingView's: roomy, the logo large.
const (
	pickRowH  = 80
	pickIconW = 48
)

// pickRow is one market the symbol search found: its logo, its code, what it
// is and of what kind, the exchange, and the button watching it. A click on
// the row shows it; act reports one on the button.
func (a *application) pickRow(c *ui.Context, t *ui.Theme, k palette, sym string) (open, act bool) {
	base, quote := a.names(sym)
	tag, label := exchangeTag(sym), base+a.after(sym)
	if tag != "" {
		label += "  " + tag
	}
	listed := market.IsListed(sym)
	in, _ := market.InstrumentOf(sym)
	row := ui.Row(c.Key("row-"+sym)).FillWidth().Height(pickRowH).Shrink(0).Padding(0, 22, 0, 28).Gap(16).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	selected := len(a.visibleSearchHits) > a.searchIdx && a.visibleSearchHits[a.searchIdx].Symbol == sym
	switch {
	case selected:
		row.Background(k.sel).AccessSelected(true)
		if a.searchReveal {
			row.ScrollIntoView()
			a.searchReveal = false
		}
	case row.Hovered() || sym == a.symbol || a.symSearchCompare && a.hasCompare(sym):
		row.Background(k.hover)
	}
	row.Children(func() {
		a.symIcon(c, sym, pickIconW)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Start).Children(func() {
				name := []ui.Span{{Text: base, Size: 17, Weight: 500, Color: k.text}}
				if !listed && quote != "" {
					name = append(name, ui.Span{Text: suffix(quote), Size: 15, Color: t.TextMuted})
				}
				ui.RichText(c, name...).Shrink(1).MinWidth(0).SingleLine()
				if in.Delay > 0 { // TradingView's D, high beside the name
					ui.Text(c, "D").FontSize(10).FontWeight(700).TextColor(k.amber).Shrink(0).SingleLine()
				}
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if listed {
					if d := strings.TrimSpace(a.after(sym)); d != "" {
						ui.Text(c, d).FontSize(14).TextColor(t.TextMuted).SingleLine().Shrink(1).MinWidth(0)
					}
				}
				ui.Text(c, a.kindTag(sym)).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine().Shrink(0).
					Padding(1, 6).Radius(4).Background(k.line.Alpha(0.6))
			})
		})
		ui.Text(c, venueName(sym)).FontSize(14).TextColor(t.Text).SingleLine().Shrink(0)
		act = a.watchToggle(c, t, k, sym)
	})
	return row.Clicked() && !act, act
}

// kindTag is what sym is, for its row in the symbol search: 现货, 永续,
// 期货, 指数, 外汇 or 股票.
func (a *application) kindTag(sym string) string {
	in, _ := market.InstrumentOf(sym)
	switch {
	case market.IsPerp(sym):
		return a.perpKind(sym)
	case in.Index:
		return lang.T("指数")
	case in.Future:
		return lang.T("期货")
	case in.FX:
		return lang.T("外汇")
	case market.IsListed(sym):
		return lang.T("股票")
	}
	return lang.T("现货")
}

// venueName is where sym trades, by the name the exchange filter gives it.
func venueName(sym string) string {
	ex := symbolExchange(sym)
	for _, v := range searchVenues {
		if v.key == ex {
			return lang.T(v.label)
		}
	}
	if in, ok := market.InstrumentOf(sym); ok && in.Venue != "" {
		return lang.T(in.Venue)
	}
	return ex
}

// symbolSearch is the search over the charts, as TradingView's: opened by
// a click on the market's name in the top bar, by ⌘K, or by typing a letter
// or a digit with nothing else taking the keys, the watchlist shown or not.
// A market picked shows on the chart and the search closes, the watchlist
// left as it is; the button on its row watches it or takes it off. It edits
// the watchlist's query, which it empties as it closes.
func (a *application) symbolSearch(c *ui.Context, t *ui.Theme, k palette) {
	if !a.symSearch {
		if a.symShown { // closed by Escape or a click beside it
			a.symShown, a.exMenu = false, false
			a.symSearchCompare, a.symTab = false, -1
			a.pendTab = nil // a tab left unpicked is not made
			a.clearSearch()
		}
		return
	}
	first := !a.symShown
	a.symShown = true
	compare := a.symSearchCompare
	ww, wh := c.Size()
	dialogBase(c.Key("symbol-search"), &a.symSearch, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panelLabel, closeLabel := lang.T("搜索品种"), lang.T("关闭搜索")
		if compare {
			panelLabel, closeLabel = lang.T("对比品种"), lang.T("关闭对比")
		}
		ring, shade := ui.RGBA(0, 0, 0, 0.06), ui.RGBA(0, 0, 0, 0.2)
		if t.Dark {
			ring, shade = ui.RGBA(255, 255, 255, 0.07), ui.RGBA(0, 0, 0, 0.55)
		}
		// Large as TradingView's, and no title: the field says what it is.
		panel.Width(min(860, ww-48)).Height(min(760, wh-48)).Radius(18).Background(k.bg).Border(1, ring).
			Shadow(0, 16, 48, 0, shade).Label(panelLabel)
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			var field ui.Element
			ui.Row(c.Key("pick-field")).FillWidth().Height(70).Shrink(0).Padding(22, 20, 12, 28).Gap(14).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, searchIcon).Size(22, 22).TextColor(t.TextMuted).Shrink(0)
				field = a.searchField(c, t, k, pickFont)
				if first {
					field.Focus()
				}
				if a.query != "" || a.qb.compose != "" {
					// A filled disc, as a search field's: not the dialog's close beside it.
					x := ui.ButtonBase(c.Key("clear")).Size(28, 28).Shrink(0).Center().Label(lang.T("清空搜索")).Cursor(ui.CursorPointer)
					disc := t.TextMuted.Alpha(0.45)
					if x.Hovered() {
						disc = t.TextMuted.Alpha(0.7)
					}
					if x.Children(func() {
						ui.Box(c).Size(18, 18).Radius(9).Center().Background(disc).Children(func() {
							ui.Icon(c, clearIcon).Size(8, 8).TextColor(k.bg)
						})
					}).Clicked() {
						a.clearSearch()
					}
				}
				a.exchangeMenu(c, t, k, field)
				x := ui.ButtonBase(c.Key("pick-close")).Size(32, 32).Shrink(0).Center().Radius(8).Label(closeLabel).Cursor(ui.CursorPointer)
				if x.Hovered() {
					x.Background(k.hover)
				}
				if x.Children(func() { ui.Icon(c, clearIcon).Size(14, 14).TextColor(t.TextMuted) }).Clicked() {
					a.symSearch, a.symSearchCompare, a.symTab = false, false, -1
				}
			})
			a.symbolFilters(c, t, k, field)
			if compare && len(a.compares) > 0 {
				ui.Row(c.Key("compare-pills")).FillWidth().Shrink(0).Wrap().Padding(0, 28, 10, 28).Gap(6).AlignItems(ui.Center).Children(func() {
					for _, cs := range a.compares {
						sym := cs.Symbol
						name := a.compareDisplayName(sym)
						col := cs.color()
						ui.Row(c.Key("cmp-pill-"+sym)).Height(26).Padding(0, 4, 0, 8).Gap(6).AlignItems(ui.Center).Radius(13).
							Background(k.field).Border(1, k.line).Children(func() {
							ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(col)
							ui.Text(c, name).FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
							x := ui.ButtonBase(c.Key("cmp-pill-del-"+sym)).Size(18, 18).Shrink(0).Center().Radius(9).Cursor(ui.CursorPointer).
								Label(lang.F("移除对比 %s", name)).Tooltip(lang.T("移除对比"))
							if x.Hovered() {
								x.Background(k.hover)
							}
							if x.Children(func() { ui.Icon(c, clearIcon).Size(10, 10).TextColor(t.TextMuted) }).Clicked() {
								a.afterBuild(func() { a.removeCompare(sym) })
							}
						})
					}
				})
			}
			a.results(c, t, k)
		})
	})
}

// navShortcuts are the keys that go through the watchlist and open the
// symbol search, as TradingView's: Space and ↓ show the next market on the
// chart, Shift+Space and ↑ the one before; ⌘1 to ⌘9 a tab; ⌘K, or a letter or 0 typed,
// opens the search with it, and a digit 1 to 9 the box switching the bar
// size (ivQuick), which hands a stock's code on to the search. None of them is taken from a dialog, from text
// being typed or from a drawing being drawn, moved or edited.
func (a *application) navShortcuts(c *ui.Context) {
	if a.modalOpen() {
		return
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyK, func() { a.openSymSearch("") })
	c.OnWindowShortcut(ui.Cmd, ui.KeyT, func() { a.afterBuild(func() { a.tabMenu = true }) })
	// ⌘/Ctrl and a digit show a tab, as in a browser: 1 to 8 that one, 9 the last.
	for key := ui.Key1; key <= ui.Key9; key++ {
		c.OnWindowShortcut(ui.Cmd, key, func() {
			i := int(key - ui.Key1)
			if key == ui.Key9 {
				i = len(a.tabs) - 1
			}
			a.afterBuild(func() { a.showTab(i) })
		})
	}
	c.OnWindowShortcut(ui.Alt, ui.KeyA, func() { a.openAlerts(0) })
	c.OnWindowShortcut(ui.Alt, ui.KeyB, func() { a.openStrategyTester(0) })
	c.OnWindowShortcut(ui.Alt, ui.KeyD, a.toggleOrderBook)
	c.OnWindowShortcut(ui.Alt, ui.KeyG, a.openGoto)
	c.OnWindowShortcut(ui.Alt, ui.KeyN, a.openNotes)
	c.OnWindowShortcut(ui.Alt, ui.KeyO, a.openTree)
	c.OnWindowShortcut(ui.Alt, ui.KeyS, a.openScreener)
	c.OnWindowShortcut(ui.Alt, ui.KeyW, a.toggleWatchCurrent)
	if a.typing() || a.sel != 0 || a.creating != nil || a.drag != dragNone {
		return
	}
	for _, s := range []struct {
		mods ui.Modifiers
		key  ui.Key
		by   int
	}{{0, ui.KeySpace, 1}, {0, ui.KeyDown, 1}, {ui.Shift, ui.KeySpace, -1}, {0, ui.KeyUp, -1}} {
		c.OnWindowShortcut(s.mods, s.key, func() { a.stepWatch(s.by) })
	}
	typed := func(mods ui.Modifiers, key ui.Key, s string) {
		c.OnWindowShortcut(mods, key, func() { a.openSymSearch(s) })
	}
	for key := ui.KeyA; key <= ui.KeyZ; key++ {
		s := string(rune('a' + int(key-ui.KeyA)))
		typed(0, key, s)
		typed(ui.Shift, key, strings.ToUpper(s))
	}
	typed(0, ui.Key0, "0")
	for key := ui.Key1; key <= ui.Key9; key++ {
		d := string(rune('0' + int(key-ui.Key0)))
		c.OnWindowShortcut(0, key, func() { a.openIntervalQuick(d) })
	}
}

// modalOpen is whether a dialog takes the keys.
func (a *application) modalOpen() bool {
	return a.dialog || a.indList || a.indDialog || a.drawDialog || a.ed != nil || a.intra != nil || a.symSearch || a.ivq.open || a.alertsOpen || a.gotoOpen || a.treeOpen || a.replay.sim.ReportOpen || a.set.Paper.Acct.ReportOpen || a.stratOpen || a.scr.Open || a.notesOpen || a.trading.Open || a.realTrade.ReportOpen || a.realTrade.Pending != nil || a.realTrade.Editing != nil
}

// typing is whether text is being typed outside a dialog: in the search,
// or a name for a list, a section, a template or a workspace.
func (a *application) typing() bool {
	return a.qb.focused || a.naming.what != "" || a.tplNaming || a.wsNaming
}
