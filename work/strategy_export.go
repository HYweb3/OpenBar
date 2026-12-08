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

	summary := xlsxSheet{Name: "绩效摘要", NumColumns: num(1), Rows: [][]string{
		{"指标", "数值"},
		{"策略", e.kind.name},
		{"初始资金", xlsxFloat(res.InitialCapital)},
		{"最终权益", xlsxFloat(res.Equity)},
		{"净利润", xlsxFloat(res.NetProfit)},
		{"净利润 %", xlsxFloat(res.NetProfitPct)},
		{"毛利率", xlsxFloat(res.GrossProfit)},
		{"毛损", xlsxFloat(res.GrossLoss)},
		{"交易次数", fmt.Sprintf("%d", res.TotalTrades)},
		{"盈利次数", fmt.Sprintf("%d", res.WinningTrades)},
		{"亏损次数", fmt.Sprintf("%d", res.LosingTrades)},
		{"胜率 %", xlsxFloat(res.WinRate)},
		{"盈亏比", xlsxFloat(res.ProfitFactor)},
		{"最大回撤", xlsxFloat(res.MaxDrawdown)},
		{"最大回撤 %", xlsxFloat(res.MaxDrawdownPct)},
		{"夏普比率", xlsxFloat(res.SharpeRatio)},
		{"平均交易", xlsxFloat(res.AvgTrade)},
		{"平均盈利", xlsxFloat(res.AvgWin)},
		{"平均亏损", xlsxFloat(res.AvgLoss)},
		{"K 线数量", fmt.Sprintf("%d", barCount)},
	}}

	trades := xlsxSheet{Name: "交易记录", NumColumns: num(1, 4, 5, 6, 7, 8, 9, 10), Rows: [][]string{
		{"序号", "方向", "数量", "开仓时间", "平仓时间", "开仓价", "平仓价", "手续费", "盈亏", "收益率 %", "累计权益", "开仓信号", "平仓信号"},
	}}
	for _, tr := range res.Trades {
		side := "多"
		if tr.Side < 0 {
			side = "空"
		}
		trades.Rows = append(trades.Rows, []string{
			fmt.Sprintf("%d", tr.ID), side, xlsxFloat(tr.Qty),
			xlsxTime(tr.EntryTime), xlsxTime(tr.ExitTime),
			xlsxFloat(tr.Entry), xlsxFloat(tr.Exit), xlsxFloat(tr.Fee),
			xlsxFloat(tr.PnL), xlsxFloat(tr.ReturnPct), xlsxFloat(tr.CumEquity),
			tr.EntryID, tr.ExitID,
		})
	}

	signals := xlsxSheet{Name: "信号", NumColumns: num(0, 2, 4, 5, 6), Rows: [][]string{
		{"K 线序号", "时间", "类型", "ID", "方向", "价格", "数量", "止损", "止盈", "备注"},
	}}
	for _, s := range res.Signals {
		signals.Rows = append(signals.Rows, []string{
			fmt.Sprintf("%d", s.Bar), xlsxTime(s.Time), s.Kind, s.ID,
			fmt.Sprintf("%d", s.Side), xlsxFloat(s.Price), xlsxFloat(s.Qty),
			xlsxFloat(s.SL), xlsxFloat(s.TP), s.Comment,
		})
	}

	equity := xlsxSheet{Name: "权益曲线", NumColumns: num(0, 1), Rows: [][]string{
		{"K 线序号", "权益"},
	}}
	for i, v := range res.EquityCurve {
		equity.Rows = append(equity.Rows, []string{fmt.Sprintf("%d", i), xlsxFloat(v)})
	}

	return []xlsxSheet{summary, trades, signals, equity}
}
