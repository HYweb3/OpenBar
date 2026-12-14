package main

import (
	"slices"
	"sort"
	"strings"

	"candle/trading"
)

// exchangeTabRank is the saved accounts' default order: the same order as the
// exchange tabs at the top of the API dialog. Coinbase International shares
// the Coinbase tab and Kraken Futures shares the Kraken tab.
func exchangeTabRank(ex trading.Exchange) int {
	switch {
	case ex == trading.Binance:
		return 0
	case ex == trading.Hyperliquid:
		return 1
	case ex == trading.OKX:
		return 2
	case ex == trading.Bitget:
		return 3
	case ex == trading.Bybit:
		return 4
	case ex == trading.Gate:
		return 5
	case isCoinbaseGroup(ex):
		return 6
	case isKrakenGroup(ex):
		return 7
	}
	return 99
}

// sortedTradeProfiles is the order saved accounts are shown in. Without a
// drag order they are grouped by the top exchange tabs, keeping the order
// they were saved in inside one exchange. Once the user drags, that explicit
// order wins; accounts added later (not in the saved order) follow by their
// exchange tab position.
func (a *application) sortedTradeProfiles() []trading.Config {
	profiles := append([]trading.Config(nil), a.trading.Profiles...)
	order := a.set.TradeProfileOrder
	if len(order) == 0 {
		sort.SliceStable(profiles, func(i, j int) bool {
			return exchangeTabRank(profiles[i].Exchange) < exchangeTabRank(profiles[j].Exchange)
		})
		return profiles
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	sort.SliceStable(profiles, func(i, j int) bool {
		ri, oki := rank[trading.ProfileID(profiles[i])]
		rj, okj := rank[trading.ProfileID(profiles[j])]
		switch {
		case oki && okj:
			return ri < rj
		case oki:
			return true
		case okj:
			return false
		default:
			return exchangeTabRank(profiles[i].Exchange) < exchangeTabRank(profiles[j].Exchange)
		}
	})
	return profiles
}

// profileOrderKey is the repaint key for the account list: a drag must
// rebuild the rows in their new order even though no account's fields change.
func (a *application) profileOrderKey() string {
	var b strings.Builder
	for _, p := range a.sortedTradeProfiles() {
		b.WriteString(trading.ProfileID(p))
		b.WriteByte('|')
	}
	return b.String()
}

// profileDrag is a saved account pulled onto another in the API account list.
type profileDrag struct{ id string }

// moveTradeProfile reorders saved accounts by dragging one onto another and
// keeps the order in settings so it survives a restart.
func (a *application) moveTradeProfile(from, to string) {
	if from == to || a.trading.Busy {
		return
	}
	ids := make([]string, 0, len(a.trading.Profiles))
	for _, p := range a.sortedTradeProfiles() {
		ids = append(ids, trading.ProfileID(p))
	}
	fi, ti := slices.Index(ids, from), slices.Index(ids, to)
	if fi < 0 || ti < 0 || fi == ti {
		return
	}
	ids = slices.Insert(slices.Delete(slices.Clone(ids), fi, fi+1), ti, from)
	a.set.TradeProfileOrder = ids
	a.save()
}
