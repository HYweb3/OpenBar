package main

import (
	"fmt"
	"time"

	"candle/lang"
	"candle/pine"
)

// strategyReport is a strategy's result with what it was worked out from:
// the inputs, and the first and last bars, 0 without any.
type strategyReport struct {
	strategyEntry
	params      []float64
	first, last int64
}

// activeStrategyResult resolves the strategy shown in the report dialog and
// the result for its selected date range, as the dialog shows it.
func (a *application) activeStrategyResult() strategyReport {
	entries := a.strategyEntries()
	if len(entries) == 0 {
		return strategyReport{}
	}
	active := entries[0]
	for _, e := range entries {
		if e.ind.ID == a.stratID {
			active = e
			break
		}
	}
	a.stratID = active.ind.ID
	s := a.series[active.ind.ID]
	out := strategyReport{active, s.params, s.first, s.last.T}
	bars, _ := a.displayBars()
	if from, to, ok := a.strategyRangeBounds(bars); ok {
		if ranged := a.strategyRangedResult(active, from, to); ranged != nil {
			r := &a.stratRange
			out.res, out.params, out.first, out.last = ranged, r.params, r.first, r.last
		}
	}
	if out.res == nil {
		out.res = &pine.StrategyResult{InitialCapital: active.kind.script.Strategy.InitialCapital, Equity: active.kind.script.Strategy.InitialCapital, Cash: active.kind.script.Strategy.InitialCapital}
	}
	return out
}

// exportStrategyExcel writes the current backtest report to a multi-sheet
// .xlsx: summary, round-trip trades, raw signals, the equity curve and the
// inputs it ran with.
func (a *application) exportStrategyExcel() {
	report := a.activeStrategyResult()
	if report.kind == nil {
		a.notify(lang.T("当前图表还没有回测策略"), "")
		return
	}
	bars, _ := a.displayBars()
	base, _ := a.names(a.symbol)
	iv, _ := intervalOf(a.interval)
	name := fmt.Sprintf("backtest-%s-%s-%s.xlsx", base, iv.name(), time.Now().Format("20060102-150405"))
	sheets := strategyReportSheets(report.strategyEntry, report.res, len(bars), a.set.Chart.loc())
	data, err := buildXLSX(append(sheets, a.strategyInputsSheet(report)))
	if err != nil {
		a.notify(lang.F("Excel 没导出上：%s", err), "")
		return
	}
	switch path, err := a.saveXLSX(name, data); {
	case err != nil:
		a.notify(lang.F("Excel 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 Excel：%s", path), "")
	}
}

// strategyInputsSheet is what the backtest ran on, then its inputs under a
// header loadStrategyInputs knows, for the sheet saved as a CSV to load too.
func (a *application) strategyInputsSheet(r strategyReport) xlsxSheet {
	day := func(ms int64) string { return time.UnixMilli(ms).In(a.set.Chart.loc()).Format(strategyDateLayout) }
	dates := ""
	if r.last > 0 {
		dates = day(r.first) + " ~ " + day(r.last)
	}
	base, _ := a.names(a.symbol)
	iv, _ := intervalOf(a.interval)
	cfg := r.kind.script.Strategy
	rows := [][]any{
		{lang.T("回测背景")},
		{lang.T("策略|表头"), lang.T(r.kind.name)},
		{lang.T("品种"), base + a.after(a.symbol)},
		{lang.T("周期|K 线"), iv.name()},
		{lang.T("日期范围"), dates},
		{lang.T("初始资金"), cfg.InitialCapital},
		{lang.T("手续费|回测"), strategyCommissionText(cfg)},
		{},
		{lang.T("参数|表头"), lang.T("数值|表头")},
	}
	for _, in := range strategyInputs(r.kind, r.params, a.series[r.ind.ID].vm) {
		rows = append(rows, []any{in.name, in.value})
	}
	return xlsxSheet{Name: lang.T("参数|工作表"), Rows: rows}
}

// strategyReportSheets builds the workbook's sheets from a backtest result,
// with its times in loc.
func strategyReportSheets(e strategyEntry, res *pine.StrategyResult, barCount int, loc *time.Location) []xlsxSheet {
	summary := xlsxSheet{Name: lang.T("绩效摘要"), Rows: [][]any{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("策略"), lang.T(e.kind.name)},
		{lang.T("初始资金"), res.InitialCapital},
		{lang.T("最终权益"), res.Equity},
		{lang.T("净利润"), res.NetProfit},
		{lang.T("净利润 %"), res.NetProfitPct},
		{lang.T("毛利润"), res.GrossProfit},
		{lang.T("毛损"), res.GrossLoss},
		{lang.T("交易次数"), res.TotalTrades},
		{lang.T("盈利次数"), res.WinningTrades},
		{lang.T("亏损次数"), res.LosingTrades},
		{lang.T("胜率 %"), res.WinRate},
		{lang.T("盈亏比"), res.ProfitFactor},
		{lang.T("最大回撤"), res.MaxDrawdown},
		{lang.T("最大回撤 %"), res.MaxDrawdownPct},
		{lang.T("夏普比率"), res.SharpeRatio},
		{lang.T("平均交易"), res.AvgTrade},
		{lang.T("平均盈利"), res.AvgWin},
		{lang.T("平均亏损"), res.AvgLoss},
		{lang.T("K 线数量"), barCount},
	}}

	trades := xlsxSheet{Name: lang.T("交易记录"), Rows: [][]any{
		{lang.T("序号"), lang.T("方向"), lang.T("数量"), lang.T("开仓时间"), lang.T("平仓时间"), lang.T("开仓价"), lang.T("平仓价"), lang.T("手续费"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("累计权益"), lang.T("开仓信号"), lang.T("平仓信号")},
	}}
	for _, tr := range res.Trades {
		side := lang.T("多")
		if tr.Side < 0 {
			side = lang.T("空")
		}
		trades.Rows = append(trades.Rows, []any{
			tr.ID, side, tr.Qty,
			xlsxTime(tr.EntryTime, loc), xlsxTime(tr.ExitTime, loc),
			tr.Entry, tr.Exit, tr.Fee,
			tr.PnL, tr.ReturnPct, tr.CumEquity,
			tr.EntryID, tr.ExitID,
		})
	}

	signals := xlsxSheet{Name: lang.T("信号"), Rows: [][]any{
		{lang.T("K 线序号"), lang.T("时间"), lang.T("类型"), "ID", lang.T("方向"), lang.T("价格"), lang.T("数量"), lang.T("止损"), lang.T("止盈"), lang.T("备注")},
	}}
	for _, s := range res.Signals {
		side := "" // a full close has no side
		if s.Side > 0 {
			side = lang.T("多")
		} else if s.Side < 0 {
			side = lang.T("空")
		}
		signals.Rows = append(signals.Rows, []any{
			s.Bar, xlsxTime(s.Time, loc), s.Kind, s.ID,
			side, s.Price, s.Qty, s.SL, s.TP, s.Comment,
		})
	}

	equity := xlsxSheet{Name: lang.T("权益曲线"), Rows: [][]any{
		{lang.T("K 线序号"), lang.T("权益")},
	}}
	for i, v := range res.EquityCurve {
		equity.Rows = append(equity.Rows, []any{res.FirstBar + i, v})
	}

	return []xlsxSheet{summary, trades, signals, equity}
}
