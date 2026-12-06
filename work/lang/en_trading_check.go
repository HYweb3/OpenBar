package lang

func init() {
	for zh, enText := range map[string]string{
		"配置校验":       "Configuration validation",
		"交易对转换":      "Symbol mapping",
		"当前订单（含保护单）": "Open orders including protection",
		"历史订单":       "Order history",
		"持仓与未实现盈亏":   "Positions and unrealized PnL",
		"账户杠杆设置":     "Account leverage settings",
		"账户仓位模式":     "Account position mode",
		"市价下单":       "Market entry",
		"限价下单与撤单":    "Limit entry and cancellation",
		"# 交易所账户查询联调报告\n\n开始：%s  \n完成：%s\n\n本轮仅执行已认证的只读查询，没有下单、撤单、平仓或修改保护单。\n\n": "# Exchange account query integration report\n\nStarted: %s  \nFinished: %s\n\nOnly authenticated read-only queries ran. No orders were placed, canceled, closed, or modified.\n\n",
		"未找到所选环境的已保存账户。\n": "No saved accounts matched the selected environment.\n",
		"真实账户": "Live account",
		"模拟账户": "Demo account",
		"## %s / %s / %s / %s\n\n| 检查 | 结果 | 说明 |\n|---|---|---|\n": "## %s / %s / %s / %s\n\n| Check | Result | Detail |\n|---|---|---|\n",
		"\n### %s返回数据\n\n```json\n%s\n```\n":                        "\n### %s response\n\n```json\n%s\n```\n",
	} {
		en[zh] = enText
	}
}
