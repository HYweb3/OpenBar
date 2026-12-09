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
		"（年化 %+.2f%%）":     " (%+.2f%% a year)",
		"  ·  基差 %+.1f bp": "  ·  Basis %+.1f bp",
	} {
		en[zh] = enText
	}
}
