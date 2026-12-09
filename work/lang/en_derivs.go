package lang

// The words of the perpetuals' derivatives data: open interest, funding,
// liquidations.
func init() {
	for zh, enText := range map[string]string{
		"订单流":          "Order flow",
		"持仓量":          "Open interest",
		"持仓量变化":        "Open interest change",
		"变化":           "Change",
		"单位":           "Unit",
		"币":            "Coin",
		"仅币安 U 本位永续可用": "Binance USDⓈ-M perpetuals only",
		"新多":           "New longs",
		"空头回补":         "Short covering",
		"新空":           "New shorts",
		"多头平仓":         "Long unwind",
		"持平":           "Flat",
		"收集中":          "Collecting",
		"持仓量未取得：%s":    "No open interest: %s",
		"（%g 小时一次，折 8h %+.4f%%，年化 %+.2f%%）": " (every %g h, %+.4f%% per 8h, %+.2f%% a year)",
		"（年化 %+.2f%%）": " (%+.2f%% a year)",
		"爆仓":           "Liquidations",
		"空头爆仓":         "Short liquidations",
		"多头爆仓":         "Long liquidations",
		"气泡门槛 USDT":    "Bubble from USDT",
		"安静":           "Quiet",
		"活跃":           "Active",
		"连环":           "Cascade",
		"自 %s 起 · 币安每秒至多推一笔，非全量": "Since %s · Binance sends one a second at most, not all",
		"大额爆仓 ≥": "Large liquidation ≥",
		"大额爆仓":   "Large liquidation",
		"单笔爆仓金额不小于阈值（币安每秒只推一笔）": "One liquidation at least the threshold (Binance sends one a second)",
		"金额要是大于 0 的数字":          "The amount must be a number above 0",
		"爆仓价位热力图（估算）":           "Liquidation levels (estimated)",
		"窗口":                    "Window",
		"估算模型":                  "Estimated model",
		"计算中…":                  "Working out…",
		"未取得：%s":                "Not loaded: %s",
		"上方空头":                  "Shorts above",
		"下方多头":                  "Longs below",
		"  ·  基差 %+.1f bp":      "  ·  Basis %+.1f bp",
	} {
		en[zh] = enText
	}
}
