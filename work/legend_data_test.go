package main

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// readouts are what chart c's legend should read of bar i: its close and
// its MACD.
func readouts(a *application, c *cell, i int) (out []string) {
	a.on(c, func() {
		kind, _ := kindOf("macd")
		ind := &a.indicators[0]
		out = []string{formatPrice(c.bars[i].C, a.chartDecimals(c.bars[len(c.bars)-1].C)),
			"DIF " + a.valueTextPrec(kind, a.seriesFor(ind).at(0, i), ind.precision(kind))}
	})
	return out
}

func requireReadouts(t *testing.T, tt *ui.Tester, a *application, c *cell, i int) {
	t.Helper()
	all := strings.Join(tt.Texts(), "\n")
	for _, want := range readouts(a, c, i) {
		if !strings.Contains(all, want) {
			t.Fatalf("%s's legend does not read %q, bar %d of %d", c.symbol, want, i, len(c.bars))
		}
	}
}

// With the pointer off the charts the legends read the newest bar of the
// bars there are now: of a market switched to with fewer, and after older
// ones came in front.
func TestLegendReadsTheBarsSwitchedTo(t *testing.T) {
	a := withIndicators("macd")
	a.setLayout("2h")
	other := a.cells[1]
	a.on(other, func() { a.loading, a.bars, a.atStart = false, fakeBars(600, hourMs), true })
	tt := newTester(a, true)
	defer tt.Close()
	c := a.cells[0]
	requireReadouts(t, tt, a, c, 599)

	click(t, tt, "ETH/USDT")
	if c.symbol != "ETHUSDT" {
		t.Fatalf("the chart shows %s", c.symbol)
	}
	all := fakeBars(1300, hourMs)
	barsCome(a, all[1000:])
	tt.Frame()
	tt.Frame()
	requireReadouts(t, tt, a, c, 299)

	a.postStream(c.symbol, c, func() { a.on(c, func() { a.olderCame(all[:1000], nil) }) })
	tt.Frame()
	requireReadouts(t, tt, a, c, len(all)-1)
	requireReadouts(t, tt, a, other, 599)
}

// Bars coming leave the legend on the bar under a pointer over the chart.
func TestLegendKeepsTheBarUnderThePointer(t *testing.T) {
	a := withIndicators("macd")
	tt := newTester(a, true)
	defer tt.Close()
	c := a.cell
	n := len(c.bars)
	i := n - 20
	tt.MoveTo(testPoint(barX(a, i), chartTop(a)+200))
	tt.Frame()
	requireReadouts(t, tt, a, c, i)
	last := c.bars[n-1]
	last.C = math.Round(last.C) + 7
	last.H = max(last.H, last.C)
	a.postStream(c.symbol, nil, func() { a.receiveBars(c.share, []market.Bar{last}, false) })
	tt.Frame()
	requireReadouts(t, tt, a, c, i)
}
