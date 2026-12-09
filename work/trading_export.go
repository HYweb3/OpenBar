package main

import (
	"fmt"
	"sort"
	"time"

	"candle/lang"
	"candle/trading"
)

// exportRealTradingExcel writes the live account's record: raw exchange
// orders, paired closed trades with realized PnL and a performance summary.
func (a *application) exportRealTradingExcel() {
	s := &a.realTrade
	orders := sortRealOrdersForExport(s.History)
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

	summary := xlsxSheet{Name: lang.T("绩效摘要"), NumColumns: num(1), Rows: [][]string{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("初始资金"), xlsxFloat(st.Initial)},
		{lang.T("当前权益"), xlsxFloat(st.Equity)},
		{lang.T("已实现盈亏"), xlsxFloat(st.RealizedPnL)},
		{lang.T("未实现盈亏"), xlsxFloat(st.Unrealized)},
		{lang.T("净盈亏"), xlsxFloat(st.NetPnL)},
		{lang.T("净收益率 %"), xlsxFloat(st.NetPct)},
		{lang.T("交易笔数"), fmt.Sprintf("%d", st.TotalTrades)},
		{lang.T("盈利笔数"), fmt.Sprintf("%d", st.Wins)},
		{lang.T("亏损笔数"), fmt.Sprintf("%d", st.Losses)},
		{lang.T("胜率 %"), xlsxFloat(st.WinRate)},
		{lang.T("盈亏比"), xlsxFloat(st.ProfitFactor)},
		{lang.T("最大回撤 %"), xlsxFloat(st.MaxDrawdown)},
		{lang.T("计价币种"), quote},
	}}

	orderRows := [][]string{{lang.T("订单 ID"), lang.T("时间"), lang.T("品种"), lang.T("方向"), lang.T("类型"), lang.T("委托数量"), lang.T("成交数量"), lang.T("价格"), lang.T("均价"), lang.T("状态"), lang.T("持仓方向"), lang.T("止盈"), lang.T("止损")}}
	for _, o := range orders {
		orderRows = append(orderRows, []string{
			o.ID, trading.OrderTimeText(o.Time), o.Symbol, o.Side, o.Type,
			o.Amount, o.Filled, o.Price, o.AvgPrice, o.Status,
			o.PositionSide, o.TakeProfit, o.StopLoss,
		})
	}
	orderSheet := xlsxSheet{Name: lang.T("订单记录"), Rows: orderRows}

	closedRows := [][]string{{lang.T("订单 ID"), lang.T("品种"), lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("平仓价"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("平仓时间")}}
	for _, c := range st.Closed {
		closedRows = append(closedRows, []string{
			c.OrderID, c.Symbol, c.Side, xlsxFloat(c.Qty),
			xlsxFloat(c.OpenPrice), xlsxFloat(c.ClosePrice), xlsxFloat(c.PnL),
			xlsxFloat(c.ReturnPct), trading.OrderTimeText(fmt.Sprintf("%d", c.CloseTime)),
		})
	}
	closed := xlsxSheet{Name: lang.T("成交盈亏"), NumColumns: num(3, 4, 5, 6, 7), Rows: closedRows}

	posRows := [][]string{{lang.T("品种"), lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("标记价"), lang.T("未实现盈亏"), lang.T("杠杆"), lang.T("持仓模式")}}
	for _, p := range positions {
		posRows = append(posRows, []string{
			p.Symbol, p.Side, p.Amount, p.EntryPrice, p.MarkPrice,
			p.UnrealizedPnL, p.Leverage, p.MarginMode,
		})
	}
	posSheet := xlsxSheet{Name: lang.T("当前持仓"), Rows: posRows}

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
	summary := xlsxSheet{Name: lang.T("绩效摘要"), NumColumns: num(1), Rows: [][]string{
		{lang.T("指标"), lang.T("数值")},
		{lang.T("品种"), symbol},
		{lang.T("初始资金"), xlsxFloat(st.Initial)},
		{lang.T("当前权益"), xlsxFloat(st.Equity)},
		{lang.T("现金"), xlsxFloat(st.Cash)},
		{lang.T("已实现盈亏"), xlsxFloat(st.RealizedPnL)},
		{lang.T("未实现盈亏"), xlsxFloat(st.Unrealized)},
		{lang.T("净盈亏"), xlsxFloat(st.NetPnL)},
		{lang.T("净收益率 %"), xlsxFloat(st.NetPct)},
		{lang.T("交易笔数"), fmt.Sprintf("%d", st.TotalTrades)},
		{lang.T("盈利笔数"), fmt.Sprintf("%d", st.Wins)},
		{lang.T("亏损笔数"), fmt.Sprintf("%d", st.Losses)},
		{lang.T("胜率 %"), xlsxFloat(st.WinRate)},
		{lang.T("盈亏比"), xlsxFloat(st.ProfitFactor)},
		{lang.T("最大回撤 %"), xlsxFloat(st.MaxDrawdown)},
	}}

	tradeRows := [][]string{{lang.T("序号"), lang.T("方向"), lang.T("数量"), lang.T("开仓时间"), lang.T("平仓时间"), lang.T("开仓价"), lang.T("平仓价"), lang.T("手续费"), lang.T("盈亏"), lang.T("收益率 %"), lang.T("平仓原因")}}
	for _, tr := range sim.Trades {
		side := lang.T("多")
		if tr.Side < 0 {
			side = lang.T("空")
		}
		tradeRows = append(tradeRows, []string{
			fmt.Sprintf("%d", tr.ID), side, xlsxFloat(tr.Qty),
			xlsxTime(tr.EntryTime), xlsxTime(tr.ExitTime),
			xlsxFloat(tr.Entry), xlsxFloat(tr.Exit), xlsxFloat(tr.Fee),
			xlsxFloat(tr.PnL), xlsxFloat(tr.ReturnPct), fmt.Sprintf("%d", tr.Why),
		})
	}
	trades := xlsxSheet{Name: lang.T("成交明细"), NumColumns: num(2, 5, 6, 7, 8, 9), Rows: tradeRows}

	orderRows := [][]string{{lang.T("订单 ID"), lang.T("类型"), lang.T("方向"), lang.T("数量"), lang.T("价格"), lang.T("下单时间")}}
	for _, o := range sim.Orders {
		orderRows = append(orderRows, []string{
			fmt.Sprintf("%d", o.ID), fmt.Sprintf("%d", o.Kind),
			fmt.Sprintf("%d", o.Side), xlsxFloat(o.Qty), xlsxFloat(o.Price), xlsxTime(o.Placed),
		})
	}
	orders := xlsxSheet{Name: lang.T("当前挂单"), NumColumns: num(3, 4), Rows: orderRows}

	side := lang.T("空仓")
	if sim.Pos.Side > 0 {
		side = lang.T("多")
	} else if sim.Pos.Side < 0 {
		side = lang.T("空")
	}
	pos := xlsxSheet{Name: lang.T("当前持仓"), Rows: [][]string{
		{lang.T("方向"), lang.T("数量"), lang.T("开仓价"), lang.T("手续费"), lang.T("开仓时间"), lang.T("止损"), lang.T("止盈")},
		{side, xlsxFloat(sim.Pos.Qty), xlsxFloat(sim.Pos.Entry), xlsxFloat(sim.Pos.Fee), xlsxTime(sim.Pos.Time), xlsxFloat(sim.Pos.SL), xlsxFloat(sim.Pos.TP)},
	}}

	curve := xlsxSheet{Name: lang.T("权益曲线"), NumColumns: num(0, 1), Rows: [][]string{{lang.T("序号"), lang.T("权益")}}}
	for i, v := range sim.Curve {
		curve.Rows = append(curve.Rows, []string{fmt.Sprintf("%d", i), xlsxFloat(v)})
	}

	return []xlsxSheet{summary, trades, orders, pos, curve}
}

// sortRealOrdersForExport returns the account's order history newest first,
// leaving the caller's slice untouched. Unparseable timestamps go last.
func sortRealOrdersForExport(orders []trading.Order) []trading.Order {
	out := append([]trading.Order(nil), orders...)
	sort.SliceStable(out, func(i, j int) bool {
		ti, ei := time.Parse(time.RFC3339, out[i].Time)
		tj, ej := time.Parse(time.RFC3339, out[j].Time)
		if ei != nil || ej != nil {
			return ei == nil && ej != nil
		}
		return ti.After(tj)
	})
	return out
}
