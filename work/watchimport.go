package main

import (
	"slices"
	"strings"
	"unicode"

	"candle/lang"
	"candle/market"
)

// tvPrefixes are TradingView's exchanges whose markets OpenBar names under
// a prefix of its own: NASDAQ:AAPL is US:AAPL.
var tvPrefixes = map[string]string{
	"NASDAQ": "US:", "NYSE": "US:", "AMEX": "US:", "NYSEARCA": "US:", "ARCA": "US:", "BATS": "US:", "CBOE": "US:", "OTC": "US:",
	"OANDA": "FX:", "FX_IDC": "FX:", "FXCM": "FX:", "FOREXCOM": "FX:", "SAXO": "FX:",
	"OSL": "XOSL:",
}

// importedSection is a section of a file of markets: its name, "" for the
// codes before any, and its codes in order.
type importedSection struct {
	name  string
	codes []string
}

// parseImportedList reads a file of markets as TradingView exports a
// watchlist: codes split by lines, commas or spaces, a ###name before those
// of a section. Each code comes once.
func parseImportedList(text string) []importedSection {
	out := []importedSection{{}}
	seen := map[string]bool{}
	for _, piece := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
		piece = strings.TrimSpace(strings.TrimPrefix(piece, "\ufeff"))
		if name, ok := strings.CutPrefix(piece, "###"); ok {
			out = append(out, importedSection{name: strings.TrimSpace(name)})
			continue
		}
		for _, code := range strings.FieldsFunc(piece, func(r rune) bool { return unicode.IsSpace(r) || r == ';' }) {
			code = strings.ToUpper(code)
			if !seen[code] {
				seen[code] = true
				out[len(out)-1].codes = append(out[len(out)-1].codes, code)
			}
		}
	}
	return slices.DeleteFunc(out, func(s importedSection) bool { return len(s.codes) == 0 })
}

// marketOf is the market OpenBar knows by code, written as OpenBar or
// TradingView writes it: BTCUSDT, BINANCE:BTCUSDT.P, AAPL, NASDAQ:AAPL,
// 600519, SSE:600519, 00700.
func (a *application) marketOf(code string) (string, bool) {
	ex, bare, hasEx := strings.Cut(code, ":")
	if !hasEx {
		ex, bare = "", code
	}
	if ex == "HKEX" && len(bare) < 5 && digits(bare, len(bare)) { // TradingView's HKEX:700
		bare = strings.Repeat("0", 5-len(bare)) + bare
		code = ex + ":" + bare
	}
	ids := []string{code}
	if p, ok := tvPrefixes[ex]; ok {
		ids = append(ids, p+bare)
	}
	for _, e := range market.Exchanges {
		if strings.EqualFold(e.Name, ex) {
			ids = append(ids, e.Prefix+bare)
		}
	}
	switch {
	case hasEx: // a number names a share of its own exchange
	case digits(bare, 6) && strings.ContainsAny(bare[:1], "569"):
		ids = append(ids, "SSE:"+bare)
	case digits(bare, 6):
		ids = append(ids, "SZSE:"+bare)
	case digits(bare, 5):
		ids = append(ids, "HKEX:"+bare)
	}
	for _, id := range ids {
		if a.knownMarket(id) {
			return id, true
		}
	}
	// By the search: a hit whose own code is this one, not one starting with it.
	// Under an exchange OpenBar has no share by this code of, one of another
	// exchange is another company; a pair, a future or an index is the same.
	for _, h := range a.foundFor(bare).hits {
		c := market.Code(h.Symbol)
		if i := strings.LastIndexByte(c, ':'); i >= 0 {
			c = c[i+1:]
		}
		if strings.EqualFold(strings.ReplaceAll(c, "/", ""), bare) && (!hasEx || !isShare(h.Symbol)) {
			return h.Symbol, true
		}
	}
	return "", false
}

// isShare is whether id is a share or a fund, on any exchange.
func isShare(id string) bool {
	in, ok := market.InstrumentOf(id)
	return ok && !in.Index && !in.FX && !in.Future
}

// knownMarket is whether id is a market OpenBar has: a crypto pair on its
// lists, or a future, a pair, an index or a stock it names; a US stock on
// Nasdaq's list once that is in.
func (a *application) knownMarket(id string) bool {
	for _, list := range [][]market.Ticker{a.all, a.perps, a.others} {
		if slices.ContainsFunc(list, func(t market.Ticker) bool { return t.Symbol == id }) {
			return true
		}
	}
	for _, list := range [][]market.Instrument{a.oandaList, a.bqList, a.exnessList, a.mt5List} {
		if slices.ContainsFunc(list, func(in market.Instrument) bool { return in.ID == id }) {
			return true
		}
	}
	if _, ok := market.InstrumentOf(id); !ok {
		return false
	}
	if strings.HasPrefix(id, "US:") && a.us.list != nil {
		_, ok := a.us.byID[id]
		return ok || popularByID[id].ID != ""
	}
	return true
}

func digits(s string, n int) bool {
	return len(s) == n && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// importWatchFile adds the markets of a file the user picks to the
// watchlist shown, and says how many it added.
func (a *application) importWatchFile() {
	if a.openTickers == nil {
		return
	}
	data, err := a.openTickers()
	if err != nil {
		a.notify(lang.F("导入失败：%s", err), "")
		return
	}
	if data != nil {
		a.importWatch(string(data))
	}
}

// importWatch adds the markets of a list to the watchlist shown, at the end
// of their sections: on a list of the user's own, each in the section the
// list names, made if missing, else the first; on the list by market, where
// its market goes.
func (a *application) importWatch(text string) {
	defer a.publishUI()
	list := parseImportedList(text)
	var added, had int
	var unknown []string
	d := a.deck()
	var groups []watchGroup
	if d != nil {
		groups = cloneGroups(d.Groups)
	}
	watch := slices.Clone(a.set.Watch)
	for _, s := range list {
		g := 0
		if d != nil {
			g = slices.IndexFunc(groups, func(x watchGroup) bool { return x.Name == s.name })
			if g < 0 && s.name != "" {
				groups = append(groups, watchGroup{Name: s.name})
				g = len(groups) - 1
			}
			if g < 0 && len(groups) == 0 {
				groups = []watchGroup{{Name: lang.T("自选")}}
			}
			g = max(g, 0)
		}
		for _, code := range s.codes {
			sym, ok := a.marketOf(code)
			switch {
			case !ok:
				unknown = append(unknown, code)
			case d == nil && slices.Contains(watch, sym), d != nil && slices.ContainsFunc(groups, func(g watchGroup) bool { return slices.Contains(g.Symbols, sym) }):
				had++
			case d == nil:
				watch = append(watch, sym)
				added++
			default:
				groups[g].Symbols = append(groups[g].Symbols, sym)
				added++
			}
		}
	}
	if added+had+len(unknown) == 0 {
		a.notify(lang.T("文件里没有品种代码"), "")
		return
	}
	if added > 0 {
		if d != nil {
			d.Groups = groups
		} else {
			a.set.Watch = watch
		}
		a.save()
		a.watchQuotes()
	}
	said := lang.F("已导入 %d 个品种", added)
	if had > 0 {
		said += lang.F("，%d 个已在列表里", had)
	}
	if len(unknown) > 0 {
		shown := unknown[:min(len(unknown), 5)]
		said += lang.F("，%d 个没认出：%s", len(unknown), strings.Join(shown, " "))
		if len(unknown) > len(shown) {
			said += " …"
		}
	}
	a.notify(said, "")
}
