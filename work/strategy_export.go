package main

import (
	"fmt"
	"time"

	"candle/lang"
	"candle/pine"
)

// activeStrategyResult resolves the strategy shown in the report dialog and
// the result for its selected date range. The UI and the Excel export share
// this so the exported rows match what the user sees.
func (a *application) activeStrategyResult() (strategyEntry, *pine.StrategyResult) {
	entries := a.strategyEntries()
	if len(entries) == 0 {
		return strategyEntry{}, nil
	}
	active := entries[0]
	for _, e := range entries {
		if e.ind.ID == a.stratID {
			active = e
			break
		}
	}
	a.stratID = active.ind.ID
	res := active.res
	bars, _ := a.displayBars()
	if from, to, ok := a.strategyRangeBounds(bars); ok {
		if ranged := a.strategyRangedResult(active, from, to); ranged != nil {
			res = ranged
		}
	}
	if res == nil {
		res = &pine.StrategyResult{InitialCapital: active.kind.script.Strategy.InitialCapital, Equity: active.kind.script.Strategy.InitialCapital, Cash: active.kind.script.Strategy.InitialCapital}
	}
	return active, res
}

// exportStrategyExcel writes the current backtest report to a multi-sheet
// .xlsx: summary, round-trip trades, raw signals and the equity curve.
func (a *application) exportStrategyExcel() {
	active, res := a.activeStrategyResult()
	if active.kind == nil || res == nil {
		a.notify(lang.T("当前图表还没有回测策略"), "")
		return
	}
	bars, _ := a.displayBars()
	base, _ := a.names(a.symbol)
	iv, _ := intervalOf(a.interval)
	name := fmt.Sprintf("backtest-%s-%s-%s.xlsx", base, iv.name(), time.Now().Format("20060102-150405"))
	data, err := buildXLSX(strategyReportSheets(active, res, len(bars)))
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

// strategyReportSheets builds the workbook's sheets from a backtest result.
func strategyReportSheets(e strategyEntry, res *pine.StrategyResult, barCount int) []xlsxSheet {
	num := func(cols ...int) map[int]bool {
		m := map[int]bool{}
		for _, c := range cols {
			m[c] = true
		}
		return m
	}

	summary := xlsxSheet{Name: lang.T("绩效摘要"), NumColumns: num(1), Rows: [][]string{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("策略"), lang.T(e.kind.name)},
		{lang.T("初始资金"), xlsxFloat(res.InitialCapital)},
		{lang.T("最终权益"), xlsxFloat(res.Equity)},
		{lang.T("净利润"), xlsxFloat(res.NetProfit)},
		{lang.T("净利润 %"), xlsxFloat(res.NetProfitPct)},
		{lang.T("毛利率"), xlsxFloat(res.GrossProfit)},
		{lang.T("毛损"), xlsxFloat(res.GrossLoss)},
		{lang.T("交易次数"), fmt.Sprintf("%d", res.TotalTrades)},
		{lang.T("盈利次数"), fmt.Sprintf("%d", res.WinningTrades)},
		{lang.T("亏损次数"), fmt.Sprintf("%d", res.LosingTrades)},
		{lang.T("胜率 %"), xlsxFloat(res.WinRate)},
		{lang.T("盈亏比"), xlsxFloat(res.ProfitFactor)},
		{lang.T("最大回撤"), xlsxFloat(res.MaxDrawdown)},
		{lang.T("最大回撤 %"), xlsxFloat(res.MaxDrawdownPct)},
		{lang.T("夏普比率"), xlsxFloat(res.SharpeRatio)},
		{lang.T("平均交易"), xlsxFloat(res.AvgTrade)},
		{lang.T("平均盈利"), xlsxFloat(res.AvgWin)},
		{lang.T("平均亏损"), xlsxFloat(res.AvgLoss)},
		{lang.T("K 线数量"), fmt.Sprintf("%d", barCount)},
	}}

	trades := xlsxSheet{Name: lang.T("交易记录"), NumColumns: num(1, 4, 5, 6, 7, 8, 9, 10), Rows: [][]string{
		{lang.T("序号"), lang.T("方向"), lang.T("数量"), lang.T("开仓时间"), lang.T("平仓时间"), lang.T("开仓价"), lang.T("平仓价"), lang.T("手续费"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("累计权益"), lang.T("开仓信号"), lang.T("平仓信号")},
	}}
	for _, tr := range res.Trades {
		side := lang.T("多")
		if tr.Side < 0 {
			side = lang.T("空")
		}
		trades.Rows = append(trades.Rows, []string{
			fmt.Sprintf("%d", tr.ID), side, xlsxFloat(tr.Qty),
			xlsxTime(tr.EntryTime), xlsxTime(tr.ExitTime),
			xlsxFloat(tr.Entry), xlsxFloat(tr.Exit), xlsxFloat(tr.Fee),
			xlsxFloat(tr.PnL), xlsxFloat(tr.ReturnPct), xlsxFloat(tr.CumEquity),
			tr.EntryID, tr.ExitID,
		})
	}

	signals := xlsxSheet{Name: lang.T("信号"), NumColumns: num(0, 2, 4, 5, 6), Rows: [][]string{
		{lang.T("K 线序号"), lang.T("时间"), lang.T("类型"), "ID", lang.T("方向"), lang.T("价格"), lang.T("数量"), lang.T("止损"), lang.T("止盈"), lang.T("备注")},
	}}
	for _, s := range res.Signals {
		signals.Rows = append(signals.Rows, []string{
			fmt.Sprintf("%d", s.Bar), xlsxTime(s.Time), s.Kind, s.ID,
			fmt.Sprintf("%d", s.Side), xlsxFloat(s.Price), xlsxFloat(s.Qty),
			xlsxFloat(s.SL), xlsxFloat(s.TP), s.Comment,
		})
	}

	equity := xlsxSheet{Name: lang.T("权益曲线"), NumColumns: num(0, 1), Rows: [][]string{
		{lang.T("K 线序号"), lang.T("权益")},
	}}
	for i, v := range res.EquityCurve {
		equity.Rows = append(equity.Rows, []string{fmt.Sprintf("%d", i), xlsxFloat(v)})
	}

	return []xlsxSheet{summary, trades, signals, equity}
}
