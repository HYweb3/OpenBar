package main

import (
	"slices"
	"sort"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const (
	// strategyWarmup is how many bars before the range are loaded too, for
	// the indicators to have settled when trading starts: an EMA 200 needs
	// more than its 200.
	strategyWarmup = 500
	// maxStrategyBars ends the download for a range: a year of 5-minute bars
	// fits, a year of 1-minute bars, 526 pages, does not.
	maxStrategyBars = 120_000
	// maxOlderFails is how many pages in a row may fail before the download
	// for a range gives up, till the range is picked again.
	maxOlderFails = 3
)

// strategyFill is how the bars a chosen backtest range needs stand.
type strategyFill int

const (
	fillNone    strategyFill = iota // no range chosen, or all of it loaded
	fillLoading                     // loadOlder goes on until they are in
	fillShort                       // the market's history begins inside the range
	fillCapped                      // maxStrategyBars came first
	fillFailed                      // maxOlderFails pages in a row did not come
	fillReplay                      // a replay's bars are cut: none are added
)

// firstBarAt is the index of the first of bars opening at ms or later.
func firstBarAt(bars []market.Bar, ms int64) int {
	return sort.Search(len(bars), func(i int) bool { return bars[i].T >= ms })
}

// strategyFill is worked out anew from the chart each time it is asked, so a
// market or interval switched to under the report is filled in its turn, and
// a closed report stops asking. The report is of the front window's chart.
func (a *application) strategyFill() strategyFill {
	if !a.stratOpen || !a.stratRange.chosen || a.chartWindow != a.front || a.cell != a.activeCell() || len(a.bars) == 0 ||
		!slices.ContainsFunc(a.indicators, func(ind indicator) bool { k, ok := kindOf(ind.Kind); return ok && strategyKindUsable(k) }) {
		return fillNone
	}
	bars, _ := a.displayBars()
	from, _, ok := a.strategyRangeBounds(bars)
	if !ok || firstBarAt(a.bars, from.UnixMilli()) >= strategyWarmup {
		return fillNone
	}
	short := dayIn(a.bars[0].T, time.Local).After(from)
	switch {
	case !a.replay.active && !a.atStart && len(a.bars) < maxStrategyBars && a.olderFails < maxOlderFails:
		return fillLoading
	case !short: // only the warm-up is not all there
		return fillNone
	case a.replay.active:
		return fillReplay
	case a.atStart:
		return fillShort
	case len(a.bars) >= maxStrategyBars:
		return fillCapped
	}
	return fillFailed
}

// chooseStrategyRange sets the report's range as picked or typed, and starts
// downloading what the chart does not have of it.
func (a *application) chooseStrategyRange(preset, from, to string) {
	defer a.publishUI()
	r := &a.stratRange
	r.Preset, r.From, r.To, r.chosen = preset, from, to, preset != strategyRangeAll
	a.olderFailed, a.olderFails = time.Time{}, 0
	bars, _ := a.displayBars()
	a.strategyRangeBounds(bars)
	a.historyChanged()
	a.refreshIndicator()
}

// strategyPreset is the preset the report shows as picked: none while the
// default one reaches back past the bars loaded, for a click to fetch them.
func (a *application) strategyPreset() string {
	r := &a.stratRange
	if r.Preset == strategyRangeAll {
		return r.Preset
	}
	bars, _ := a.displayBars()
	if from, _, ok := a.strategyRangeBounds(bars); ok && !r.chosen && len(bars) > 0 && !from.After(dayIn(bars[0].T, time.Local)) {
		return ""
	}
	return r.Preset
}

// retryStrategyFill asks again, once loadOlder may, for a page the backtest's
// range needs and that did not come.
func (a *application) retryStrategyFill() {
	if a.strategyFill() != fillLoading {
		return
	}
	c, ctx, sym := a.cell, a.ctx, a.symbol
	a.spawn(func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(olderPause):
		}
		a.postStream(sym, c, func() {
			if ctx.Err() == nil {
				a.on(c, a.historyChanged)
			}
		})
	})
}

// strategyFillNote says over the report's figures that they wait for more
// bars, or why they start later than the range chosen.
func (a *application) strategyFillNote(t *ui.Theme, k palette, state strategyReportRange) {
	first := time.UnixMilli(state.first).Format(strategyDateLayout)
	var text string
	ink := k.accent
	switch state.fill {
	case fillLoading:
		text, ink = lang.F("正在下载历史 K 线…已到 %s，共 %d 根", first, state.bars), t.TextMuted
	case fillShort:
		text = lang.F("数据源最早只有 %s 的 K 线，回测从这天开始", first)
	case fillCapped:
		text = lang.F("一次回测最多下载 %d 根 K 线，回测从 %s 开始；要看更久可换大一点的周期", maxStrategyBars, first)
	case fillFailed:
		text = lang.F("历史 K 线没下载下来，回测从 %s 开始；重新选一次区间再试", first)
	case fillReplay:
		text = lang.F("回放中不下载历史 K 线，回测从 %s 开始", first)
	default:
		return
	}
	ui.Text(text).Key("strat-fill").Style(mygostyle.FontSize(11.5), mygostyle.TextColor(ink), mygostyle.FontFeatures("tnum"), mygostyle.Padding(0, 24, 8, 24), mygostyle.NoShrink(true))
}
