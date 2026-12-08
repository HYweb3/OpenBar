package main

import (
	"fmt"
	"time"

	"candle/lang"
	"candle/trading"
)

// exportRealTradingExcel writes the live account's record: raw exchange
// orders, paired closed trades with realized PnL and a performance summary.
func (a *application) exportRealTradingExcel() {
	s := &a.realTrade
	orders := sortedRealHistoryDesc(s.History)
	balance, _, pnl := a.realBalance()
	st := computeRealStats(s.Config.Exchange, s.History, balance, pnl)
	quote := a.realQuote()
	name := fmt.Sprintf("real-trades-%s-%s.xlsx", tradingProfileLabel(s.Config), time.Now().Format("20060102-150405"))
	data, err := buildXLSX(realTradeSheets(orders, st, s.Positions, quote))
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

// realTradeSheets builds the workbook for an exchange account's records.
func realTradeSheets(orders []trading.Order, st realStats, positions []trading.Position, quote string) []xlsxSheet {
	num := func(cols ...int) map[int]bool {
		m := map[int]bool{}
		for _, c := range cols {
			m[c] = true
		}
		return m
	}

	summary := xlsxSheet{Name: "绩效摘要", NumColumns: num(1), Rows: [][]string{
		{"指标", "数值"},
		{"初始资金", xlsxFloat(st.Initial)},
		{"当前权益", xlsxFloat(st.Equity)},
		{"已实现盈亏", xlsxFloat(st.RealizedPnL)},
		{"未实现盈亏", xlsxFloat(st.Unrealized)},
		{"净盈亏", xlsxFloat(st.NetPnL)},
		{"净收益率 %", xlsxFloat(st.NetPct)},
		{"交易笔数", fmt.Sprintf("%d", st.TotalTrades)},
		{"盈利笔数", fmt.Sprintf("%d", st.Wins)},
		{"亏损笔数", fmt.Sprintf("%d", st.Losses)},
		{"胜率 %", xlsxFloat(st.WinRate)},
		{"盈亏比", xlsxFloat(st.ProfitFactor)},
		{"最大回撤 %", xlsxFloat(st.MaxDrawdown)},
		{"计价币种", quote},
	}}

	orderRows := [][]string{{"订单 ID", "时间", "品种", "方向", "类型", "委托数量", "成交数量", "价格", "均价", "状态", "持仓方向", "止盈", "止损"}}
	for _, o := range orders {
		orderRows = append(orderRows, []string{
			o.ID, trading.OrderTimeText(o.Time), o.Symbol, o.Side, o.Type,
			o.Amount, o.Filled, o.Price, o.AvgPrice, o.Status,
			o.PositionSide, o.TakeProfit, o.StopLoss,
		})
	}
	orderSheet := xlsxSheet{Name: "订单记录", Rows: orderRows}

	closedRows := [][]string{{"订单 ID", "品种", "方向", "数量", "开仓价", "平仓价", "盈亏", "收益率 %", "平仓时间"}}
	for _, c := range st.Closed {
		closedRows = append(closedRows, []string{
			c.OrderID, c.Symbol, c.Side, xlsxFloat(c.Qty),
			xlsxFloat(c.OpenPrice), xlsxFloat(c.ClosePrice), xlsxFloat(c.PnL),
			xlsxFloat(c.ReturnPct), trading.OrderTimeText(fmt.Sprintf("%d", c.CloseTime)),
		})
	}
	closed := xlsxSheet{Name: "成交盈亏", NumColumns: num(3, 4, 5, 6, 7), Rows: closedRows}

	posRows := [][]string{{"品种", "方向", "数量", "开仓价", "标记价", "未实现盈亏", "杠杆", "持仓模式"}}
	for _, p := range positions {
		posRows = append(posRows, []string{
			p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice,
			p.UnrealizedPnL, p.Leverage, p.MarginMode,
		})
	}
	posSheet := xlsxSheet{Name: "当前持仓", Rows: posRows}

	return []xlsxSheet{summary, orderSheet, closed, posSheet}
}

// exportPaperTradingExcel writes the simulated (live paper or replay) account
// record: closed trades, working orders, the open position and a summary.
func (a *application) exportPaperTradingExcel(sim *paperAccount, symbol string) {
	price := 0.0
	if len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	if !a.replay.active {
		price = a.paperMark()
	}
	st := sim.stats(price)
	label := "paper"
	if a.replay.active {
		label = "replay"
	}
	name := fmt.Sprintf("%s-trades-%s.xlsx", label, time.Now().Format("20060102-150405"))
	data, err := buildXLSX(paperTradeSheets(sim, symbol, st))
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

// paperTradeSheets builds the workbook for a simulated account.
func paperTradeSheets(sim *paperAccount, symbol string, st paperStats) []xlsxSheet {
	num := func(cols ...int) map[int]bool {
		m := map[int]bool{}
		for _, c := range cols {
			m[c] = true
		}
		return m
	}
	summary := xlsxSheet{Name: "绩效摘要", NumColumns: num(1), Rows: [][]string{
		{"指标", "数值"},
		{"品种", symbol},
		{"初始资金", xlsxFloat(st.Initial)},
		{"当前权益", xlsxFloat(st.Equity)},
		{"现金", xlsxFloat(st.Cash)},
		{"已实现盈亏", xlsxFloat(st.RealizedPnL)},
		{"未实现盈亏", xlsxFloat(st.Unrealized)},
		{"净盈亏", xlsxFloat(st.NetPnL)},
		{"净收益率 %", xlsxFloat(st.NetPct)},
		{"交易笔数", fmt.Sprintf("%d", st.TotalTrades)},
		{"盈利笔数", fmt.Sprintf("%d", st.Wins)},
		{"亏损笔数", fmt.Sprintf("%d", st.Losses)},
		{"胜率 %", xlsxFloat(st.WinRate)},
		{"盈亏比", xlsxFloat(st.ProfitFactor)},
		{"最大回撤 %", xlsxFloat(st.MaxDrawdown)},
	}}

	tradeRows := [][]string{{"序号", "方向", "数量", "开仓时间", "平仓时间", "开仓价", "平仓价", "手续费", "盈亏", "收益率 %", "平仓原因"}}
	for _, tr := range sim.Trades {
		side := "多"
		if tr.Side < 0 {
			side = "空"
		}
		tradeRows = append(tradeRows, []string{
			fmt.Sprintf("%d", tr.ID), side, xlsxFloat(tr.Qty),
			xlsxTime(tr.EntryTime), xlsxTime(tr.ExitTime),
			xlsxFloat(tr.Entry), xlsxFloat(tr.Exit), xlsxFloat(tr.Fee),
			xlsxFloat(tr.PnL), xlsxFloat(tr.ReturnPct), fmt.Sprintf("%d", tr.Why),
		})
	}
	trades := xlsxSheet{Name: "成交明细", NumColumns: num(2, 5, 6, 7, 8, 9), Rows: tradeRows}

	orderRows := [][]string{{"订单 ID", "类型", "方向", "数量", "价格", "下单时间"}}
	for _, o := range sim.Orders {
		orderRows = append(orderRows, []string{
			fmt.Sprintf("%d", o.ID), fmt.Sprintf("%d", o.Kind),
			fmt.Sprintf("%d", o.Side), xlsxFloat(o.Qty), xlsxFloat(o.Price), xlsxTime(o.Placed),
		})
	}
	orders := xlsxSheet{Name: "当前挂单", NumColumns: num(3, 4), Rows: orderRows}

	side := "空仓"
	if sim.Pos.Side > 0 {
		side = "多"
	} else if sim.Pos.Side < 0 {
		side = "空"
	}
	pos := xlsxSheet{Name: "当前持仓", Rows: [][]string{
		{"方向", "数量", "开仓价", "手续费", "开仓时间", "止损", "止盈"},
		{side, xlsxFloat(sim.Pos.Qty), xlsxFloat(sim.Pos.Entry), xlsxFloat(sim.Pos.Fee), xlsxTime(sim.Pos.Time), xlsxFloat(sim.Pos.SL), xlsxFloat(sim.Pos.TP)},
	}}

	curve := xlsxSheet{Name: "权益曲线", NumColumns: num(0, 1), Rows: [][]string{{"序号", "权益"}}}
	for i, v := range sim.Curve {
		curve.Rows = append(curve.Rows, []string{fmt.Sprintf("%d", i), xlsxFloat(v)})
	}

	return []xlsxSheet{summary, trades, orders, pos, curve}
}
