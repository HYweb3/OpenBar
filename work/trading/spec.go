package trading

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// LotSpec describes an exchange's order-size rules for one symbol.
// Step and MinQty are in the order unit: base coins on Binance and Bitget,
// contracts on OKX. Face is the base coins per contract (1 on base-unit
// exchanges). MinNotional is the minimum quote value; on OKX the effective
// minimum is MinQty*Face*price, computed at order time.
type LotSpec struct {
	Step, MinQty, MinNotional, Face float64
	Contracts                       bool
}

// BaseSymbol reduces an exchange symbol to its base coin: BTCUSDT -> BTC,
// BTC-USDT-SWAP -> BTC.
func BaseSymbol(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	s = strings.TrimSuffix(s, "-USDT-SWAP")
	s = strings.TrimSuffix(s, "-USDT")
	s = strings.TrimSuffix(s, "USDT")
	s = strings.TrimSuffix(s, "-SWAP")
	return s
}

// lotSpecs is the verified rule book, queried from each exchange's public
// contract/instrument endpoint. Single source of truth for sizing live orders.
var lotSpecs = map[Exchange]map[string]LotSpec{
	Binance: {
		"BTC":  {Step: 0.001, MinQty: 0.001, MinNotional: 50},
		"ETH":  {Step: 0.001, MinQty: 0.001, MinNotional: 20},
		"XRP":  {Step: 0.1, MinQty: 0.1, MinNotional: 5},
		"SOL":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"BNB":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 5},
		"ADA":  {Step: 1, MinQty: 1, MinNotional: 5},
		"TRX":  {Step: 1, MinQty: 1, MinNotional: 5},
		"LTC":  {Step: 0.001, MinQty: 0.001, MinNotional: 20},
		"LINK": {Step: 0.01, MinQty: 0.01, MinNotional: 20},
		"AVAX": {Step: 1, MinQty: 1, MinNotional: 5},
	},
	OKX: {
		"BTC":  {Step: 0.01, MinQty: 0.01, Face: 0.01, Contracts: true},
		"ETH":  {Step: 0.01, MinQty: 0.01, Face: 0.1, Contracts: true},
		"XRP":  {Step: 0.01, MinQty: 0.01, Face: 100, Contracts: true},
		"SOL":  {Step: 0.01, MinQty: 0.01, Face: 1, Contracts: true},
		"BNB":  {Step: 1, MinQty: 1, Face: 0.01, Contracts: true},
		"DOGE": {Step: 0.01, MinQty: 0.01, Face: 1000, Contracts: true},
		"ADA":  {Step: 0.1, MinQty: 0.1, Face: 100, Contracts: true},
		"TRX":  {Step: 0.01, MinQty: 0.01, Face: 1000, Contracts: true},
		"LTC":  {Step: 0.1, MinQty: 0.1, Face: 1, Contracts: true},
		"AVAX": {Step: 0.1, MinQty: 0.1, Face: 1, Contracts: true},
	},
	Bitget: {
		"BTC":  {Step: 0.0001, MinQty: 0.0001, MinNotional: 5},
		"ETH":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"XRP":  {Step: 1, MinQty: 1, MinNotional: 5},
		"SOL":  {Step: 0.1, MinQty: 0.1, MinNotional: 5},
		"BNB":  {Step: 0.01, MinQty: 0.01, MinNotional: 5},
		"DOGE": {Step: 1, MinQty: 1, MinNotional: 5},
		"ADA":  {Step: 1, MinQty: 1, MinNotional: 5},
		"TRX":  {Step: 1, MinQty: 1, MinNotional: 5},
	},
}

// OrderSpec returns the verified lot rules for an exchange symbol.
func OrderSpec(ex Exchange, symbol string) (LotSpec, bool) {
	m, ok := lotSpecs[ex]
	if !ok {
		return LotSpec{}, false
	}
	sp, ok := m[BaseSymbol(symbol)]
	if !ok {
		return LotSpec{}, false
	}
	if sp.Face == 0 {
		sp.Face = 1
	}
	return sp, true
}

// FaceValue is the base amount held by one OKX perpetual contract.
func FaceValue(symbol string) (float64, bool) {
	sp, ok := OrderSpec(OKX, symbol)
	if !ok || !sp.Contracts {
		return 0, false
	}
	return sp.Face, true
}

// FloorToStep rounds down to a multiple of step, keeping an order within its
// funded budget.
func FloorToStep(v, step float64) float64 {
	if step <= 0 {
		return v
	}
	return math.Floor(v/step+1e-9) * step
}

// FormatQty renders a quantity at exactly the step's precision.
func FormatQty(q, step float64) string {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	dec := 0
	if i := strings.IndexByte(s, '.'); i >= 0 {
		dec = len(s) - i - 1
	}
	if dec > 8 {
		dec = 8
	}
	return strconv.FormatFloat(q, 'f', dec, 64)
}

// PercentAmount converts a percentage of available quote with leverage into
// an exchange-ready order quantity. It returns the order unit ("base" or
// "contracts"), the resulting notional and an error if below exchange
// minimums. This is shared by the UI and by live validation.
func PercentAmount(ex Exchange, symbol, price string, free, pct, leverage float64) (amount, unit string, notional float64, err error) {
	px, _ := strconv.ParseFloat(price, 64)
	if px <= 0 {
		return "", "", 0, ErrNoPrice
	}
	sp, ok := OrderSpec(ex, symbol)
	if !ok {
		return "", "", 0, ErrNoSpec
	}
	base := free * pct * leverage / px
	minNotional := sp.MinNotional
	unit = "base"
	if sp.Contracts {
		base /= sp.Face
		minNotional = sp.MinQty * sp.Face * px
		unit = "contracts"
	}
	qty := FloorToStep(base, sp.Step)
	amount = FormatQty(qty, sp.Step)
	q, _ := strconv.ParseFloat(amount, 64)
	if q <= 0 || q+1e-9 < sp.MinQty {
		return "", unit, 0, ErrBelowMinQty
	}
	notional = q
	if sp.Contracts {
		notional *= sp.Face
	}
	notional *= px
	if notional+1e-9 < minNotional {
		return "", unit, notional, ErrBelowNotional
	}
	return amount, unit, notional, nil
}

var (
	ErrNoPrice       = errors.New("no price available")
	ErrNoSpec        = errors.New("order-size rules unknown for this symbol")
	ErrBelowMinQty   = errors.New("quantity below exchange minimum")
	ErrBelowNotional = errors.New("notional below exchange minimum")
)
