package lang

func init() {
	for zh, english := range map[string]string{
		"已保存的交易账户":  "Saved trading accounts",
		"默认账户":      "Default account",
		"新增 API 账户": "New API account",
		"设为默认交易账户":  "Use as default trading account",
		"账户名称":      "Account name",
		"已配置多个账户，请选择一个默认账户用于图表真实交易": "Choose a default account for chart trading when multiple accounts are saved",
		"先保存账户，再设为默认交易账户":           "Save this account before making it the default",
		"默认交易账户已保存，图表真实交易将使用此账户":    "Default saved. Chart trading will use this account",
		"交易账户：%s":           "Trading account: %s",
		"当前持仓":              "Current position",
		"账户余额 %s · 当前权益 %s": "Account balance %s · Current equity %s",
		"暂无当前持仓":            "No current position",
		"%s · %s · 持仓数量 %s": "%s · %s · Position amount %s",
		"开仓价 %s · 当前价 %s":   "Entry %s · Current price %s",
		"持仓未实现盈亏 %s":        "Position unrealized PnL %s",
	} {
		en[zh] = english
	}
}
