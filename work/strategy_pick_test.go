package main

import (
	"fmt"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

const reversingScript = `//@version=6
strategy("Cross", overlay = true)
n = input.int(5, "Fast")
if ta.crossover(ta.sma(close, n), ta.sma(close, 20))
    strategy.entry("L", strategy.long)
if ta.crossunder(ta.sma(close, n), ta.sma(close, 20))
    strategy.entry("S", strategy.short)
plot(ta.sma(close, n))
`

// A range chosen in the report is the settings' figures' and the chart's
// too, while the run auto trading follows stays whole; 全部 ends it.
func TestStrategyRangeIsTheChartsToo(t *testing.T) {
	a, ind := strategyApp(t, reversingScript)
	tt := newTester(a, true)
	defer tt.Close()
	a.openStrategyTester(0)
	tt.Frame()
	day := func(bar int) string { return time.UnixMilli(a.bars[bar].T).Format(strategyDateLayout) }
	a.chooseStrategyRange("custom", day(200), day(400))
	tt.Frame()
	click(t, tt, "关闭")

	shown := func() *pine.StrategyResult { return a.strategyShown(ind, a.seriesFor(ind).vm.Strategy) }
	whole := len(a.seriesFor(ind).vm.Strategy.Trades)
	res := shown()
	if n := len(res.Trades); n == 0 || n >= whole || !slices.Equal(res.Trades, a.activeStrategyResult().res.Trades) {
		t.Fatalf("the chart shows %d trades of %d, the report %d", n, whole, len(a.activeStrategyResult().res.Trades))
	}
	if pill := lang.F("回测 %s (%d笔)", pctText(res.NetProfitPct, 1), res.TotalTrades); !tt.HasText(pill) {
		t.Errorf("the legend does not say %q: %q", pill, tt.Texts())
	}
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	figures := func(when string) {
		t.Helper()
		tt.Frame()
		res := shown()
		for _, s := range []string{formatSignedUSD(res.NetProfit), fmt.Sprint(res.TotalTrades), lang.F("回测区间 %s 至 %s", day(200), day(400))} {
			if !tt.HasExactText(s) {
				t.Errorf("%s: no %q in %q", when, s, tt.Texts())
			}
		}
	}
	figures("at first")
	shot(t, tt, "strategy-settings-range")
	ind.Params[0] = 9
	a.cell.repaintData()
	figures("an input changed")
	if slices.Equal(shown().Trades, res.Trades) {
		t.Fatal("the chart did not follow the input")
	}
	click(t, tt, "取消")
	if !slices.Equal(shown().Trades, res.Trades) {
		t.Fatal("取消 did not put the chart's trades back")
	}

	a.openStrategyTester(0)
	tt.Frame()
	click(t, tt, "全部")
	if n := len(shown().Trades); n != whole || len(a.activeStrategyResult().res.Trades) != whole {
		t.Fatalf("全部 shows %d trades, the report %d, want %d", n, len(a.activeStrategyResult().res.Trades), whole)
	}
}

// A trade clicked in the report is ringed on the chart and its row marked,
// till it is clicked again, Escape, or the report is closed.
func TestReportTradeIsRinged(t *testing.T) {
	a, ind := strategyApp(t, reversingScript)
	tt := newTester(a, true)
	defer tt.Close()
	pick := func() pine.StrategyTrade {
		t.Helper()
		a.openStrategyTester(0)
		tt.Frame()
		click(t, tt, "跳转到第 1 笔交易")
		if a.stratOpen {
			t.Fatal("the report covers the trade picked")
		}
		return a.activeStrategyResult().res.Trades[0]
	}
	ink := func(tr pine.StrategyTrade) int {
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		tt.Frame()
		bar := firstBarAt(a.bars, tr.EntryTime)
		x, y := chartLeft(a)+a.view.x(bar, a.plotW, len(a.bars)), chartTop(a)+a.shown.y(tr.Entry, a.axis)
		col := paletteFor(true).up
		if tr.PnL < 0 {
			col = paletteFor(true).down
		}
		// The top of the ring alone: the trade's line leaves sideways.
		return countPixels(tt.Image(), ui.Rect{X: x - 3, Y: y - 10, W: 6, H: 4}, func(p color.RGBA) bool { return near8(p, col, 40) })
	}
	tr := pick()
	ringed := ink(tr)
	shot(t, tt, "strategy-trade-picked")
	if ringed < 8 {
		t.Fatalf("the trade picked has %d pixels of a ring", ringed)
	}
	a.bars = append(readmeBars(700, 3_600_000)[:100:100], a.bars...) // older bars renumber the trades
	for i := range 100 {
		a.bars[i].T = a.bars[100].T - int64(100-i)*3_600_000
	}
	a.series = map[int64]*series{}
	if !slices.ContainsFunc(a.activeStrategyResult().res.Trades, func(tr pine.StrategyTrade) bool { return a.strategyTradePicked(ind, tr) }) {
		t.Fatal("older bars lost the trade picked")
	}
	tt.Key(0, ui.KeyEscape)
	if n := ink(tr); a.stratPick != nil || n >= ringed {
		t.Fatalf("Escape left %d of the ring's %d pixels", n, ringed)
	}

	pick()
	a.openStrategyTester(0)
	tt.Frame()
	shot(t, tt, "strategy-trade-row")
	click(t, tt, "跳转到第 1 笔交易")
	if a.stratPick != nil || !a.stratOpen {
		t.Fatal("clicking the trade again did not clear it in place")
	}
	click(t, tt, "跳转到第 1 笔交易")
	a.openStrategyTester(0)
	tt.Frame()
	click(t, tt, "关闭")
	if a.stratPick != nil {
		t.Fatal("closing the report left the trade picked")
	}
	pick()
	ind.Params[0] = 9
	if slices.ContainsFunc(a.activeStrategyResult().res.Trades, func(tr pine.StrategyTrade) bool { return a.strategyTradePicked(ind, tr) }) {
		t.Fatal("another input's trades hold the one picked")
	}
}
