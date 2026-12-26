package main

import (
	"cmp"
	"context"
	"os"
	"slices"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The MetaTrader 5 terminal's market data is read through mt5_bridge.py
// (tools/mt5_bridge), which runs on the same computer and answers on
// localhost. The bridge is at market.MT5DefaultBase unless OPENBAR_MT5_URL
// says otherwise. Nothing of the terminal's account is kept here: the bridge
// has the terminal's quotes and candles only.

const mt5Guide = "https://github.com/margbug01/OpenBar/tree/main/tools/mt5_bridge"

// mt5Feed is the feed of the MT5: markets.
func (a *application) mt5Feed() market.MT5 {
	return market.MT5{Base: cmp.Or(os.Getenv("OPENBAR_MT5_URL"), market.MT5DefaultBase)}
}

// wantsMT5 is whether the user has an MT5 terminal to search: MT5 is the
// exchange picked in the search, or one of its markets is followed. Few
// have one, so nobody else's OpenBar looks for the bridge.
func (a *application) wantsMT5() bool {
	return a.set.SearchExchange == "MT5" || slices.ContainsFunc(a.quotedSymbols(), market.IsMT5)
}

// loadMT5 reads the terminal's symbols, for the search. It asks each time
// the search opens, as the terminal may be on another account by then.
func (a *application) loadMT5() {
	if a.mt5Loading || !a.wantsMT5() {
		return
	}
	feed := a.mt5Feed()
	a.mt5Loading, a.mt5Err = true, ""
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		list, err := market.MT5List(ctx, feed)
		cancel()
		a.post(func() {
			defer a.publishUI()
			a.mt5Loading = false
			if err != nil {
				a.mt5Err = shorten(errText(err), 160)
				return
			}
			if slices.Equal(list, a.mt5List) {
				return
			}
			byID := make(map[string]int, len(list))
			for i, in := range list {
				byID[in.ID] = i
			}
			a.mt5List, a.mt5ByID = list, byID
			a.searchGen++
		})
	})
}

// mt5Note says, with MT5 picked in the search, that its symbols are on their
// way or why they did not come.
func (a *application) mt5Note(t *ui.Theme) {
	ui.Column().Style(mygostyle.Padding(4, 28, 12, 28), mygostyle.Gap(8)).Children(func() {
		if a.mt5Err == "" {
			ui.Text(lang.T("正在连接 MT5…")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			return
		}
		ui.Text(a.mt5Err).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
		ui.Row().Style(mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Button(lang.T("重试")).OnClick(func() {
				a.loadMT5()
				a.publishUI()
			})
			ui.Link(lang.T("设置教程"), mt5Guide)
		})
	})
}
