package main

import (
	"candle/trading"
)

// The live order-size rule book lives in the trading package so the UI and
// the live validation share one implementation. These are thin aliases used
// by the real-trading view.

type realLotSpec = trading.LotSpec

func realOrderSpec(ex trading.Exchange, symbol string) (realLotSpec, bool) {
	return trading.OrderSpec(ex, symbol)
}

func realContractValue(symbol string) (float64, bool) {
	return trading.FaceValue(symbol)
}

func realFloorToStep(v, step float64) float64 {
	return trading.FloorToStep(v, step)
}

func realFormatQty(q, step float64) string {
	return trading.FormatQty(q, step)
}
