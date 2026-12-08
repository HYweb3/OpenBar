package lang

// The exchange dialog's tables, form and confirmation.
func init() {
	for zh, english := range map[string]string{
		"不勾选时只能查询，不能下单、撤单或平仓": "Unchecked, you can only look: no orders, cancels or closes",
		"先勾选下方的「本次会话启用交易」":    "Check Enable trading for this session below first",
		"默认":    "Default",
		"全仓":    "Cross",
		"逐仓":    "Isolated",
		"环境":    "Environment",
		"类型":    "Type",
		"数量单位":  "Amount in",
		"保证金模式": "Margin mode",
		"持仓方向":  "Position side",
		"资产":    "Asset",
		"可用":    "Available",
		"冻结":    "Locked",
		"总额":    "Total",
		"已成交":   "Filled",
		"触发价":   "Trigger",
		"保证金":   "Margin",
		"标记价":   "Mark price",
		"未实现盈亏": "Unrealized P&L",
		"交易账户":  "Account",
	} {
		en[zh] = english
	}
}
