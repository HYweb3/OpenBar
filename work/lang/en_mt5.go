package lang

// Texts of the MetaTrader 5 market data.
func init() {
	for zh, enText := range map[string]string{
		"连不上 MT5 桥接程序（%s）：先打开 MT5 并登录，再运行 mt5_bridge.py": "Cannot reach the MT5 bridge (%s): open MT5 and log in, then run mt5_bridge.py",
		"MT5 里没有品种：请先登录账户":                               "MT5 has no symbols: log in to an account first",
		"正在连接 MT5…": "Connecting to MT5…",
		"设置教程":      "Setup guide",
	} {
		en[zh] = enText
	}
}
