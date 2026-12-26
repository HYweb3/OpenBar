package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

var ashareSourceOptions = []option{
	{string(market.AShareAuto), "自动"},
	{string(market.AShareEastmoney), "东方财富"},
	{string(market.AShareTencent), "腾讯行情"},
	{string(market.AShareTDX), "通达信"},
}

func (a *application) tdxPrices(sym string) bool {
	return market.IsAShare(sym) && a.east.AShareSource == market.AShareTDX
}

var adjustmentOptions = []option{
	{string(market.AdjustmentForward), "前复权"},
	{string(market.AdjustmentBackward), "后复权"},
	{string(market.AdjustmentNone), "不复权"},
}

func (a *application) priceAdjustment(sym, interval string) market.PriceAdjustment {
	iv, _ := market.ParseInterval(interval)
	e := a.east
	e.Adjustment = a.set.Adjustment
	return e.EffectiveAdjustment(sym, iv)
}

func (a *application) barPricesAreQuotes(sym, interval string) bool {
	return !market.IsEastmoney(sym) || a.priceAdjustment(sym, interval) == market.AdjustmentNone
}

func (a *application) chooseAdjustment(value market.PriceAdjustment) {
	value = value.Normalized()
	if a.set.Adjustment == value {
		return
	}
	a.set.Adjustment, a.east.Adjustment = value, value
	a.save()
	for _, cl := range a.allCells() {
		if market.IsEastmoney(cl.symbol) || slices.ContainsFunc(cl.compares, func(c *compareSeries) bool { return market.IsEastmoney(c.Symbol) }) {
			a.on(cl, func() { a.open(cl.symbol, cl.interval) })
		}
	}
}

func (a *application) applyAShareSource(source market.AShareSource) {
	a.set.AShareSource = source.Normalized()
	if a.east.AShareSource == a.set.AShareSource {
		return
	}
	a.east.AShareSource = a.set.AShareSource
	for sym := range a.quotes {
		if market.IsAShare(sym) {
			delete(a.quotes, sym)
		}
	}
	a.watchQuotes()
	for _, cl := range a.allCells() {
		if market.IsAShare(cl.symbol) || slices.ContainsFunc(cl.compares, func(c *compareSeries) bool { return market.IsAShare(c.Symbol) }) {
			a.on(cl, func() { a.open(cl.symbol, cl.interval) })
		}
	}
}

func (a *application) priceControls() {
	width := float32(84)
	for _, o := range adjustmentOptions {
		width = max(width, ui.Current().ShapeText(lang.T(o.label), s.Of(s.FontSize(12)), 0).Width+36)
	}
	in, _ := market.InstrumentOf(a.symbol)
	off := a.intervalMs() < 86_400_000 || in.Index || a.tdxPrices(a.symbol)
	tip := lang.T("复权仅影响图表；报价、涨跌幅和交易价格仍使用不复权行情。切换复权后，已有画线不会自动换算。")
	if off {
		tip = lang.T("分钟、小时和指数不复权；通达信仅提供不复权数据")
	}
	ui.Row().Style(s.NoShrink(true), s.Padding(0, 6), s.Align(s.Center)).Children(func() {
		a.dropdown("复权方式", adjustmentOptions, string(a.priceAdjustment(a.symbol, a.interval)), func(v string) {
			a.chooseAdjustment(market.PriceAdjustment(v))
		}).Style(s.Width(width), s.MinWidth(0), s.Height(28), s.FontSize(12), s.NoShrink(true)).Disabled(off).Tooltip(tip)
	})
}
