package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Gate's lists say what its codes do not: its spot currencies, which codes
// are tokenized stocks ("AAPLG" is Apple's share, "MUG" Micron's) and
// leveraged tokens ("ETH5S" is 5× short on ETH), and its perpetuals, which
// of them are on a stock, an index, a metal, a commodity or a currency.
// Their codes are in neither Binance's nor CoinMarketCap's icon lists, so
// OpenBar draws them from what they track.

// GateCoin is a Gate code that stands for another coin or for a stock.
type GateCoin struct {
	Underlying string `json:"underlying"`          // a coin's code ("ETH") or a stock's ticker ("AAPL")
	Leveraged  string `json:"leveraged,omitempty"` // "3L", "5S": the leverage and side; "" for a tokenized stock
}

// GateInfo is what Gate's spot currencies and perpetuals say for the icons:
// the codes that stand for another coin or a stock, and the perpetuals'
// kinds by base coin.
type GateInfo struct {
	Coins map[string]GateCoin `json:"coins"`
	// Perps is Gate's contract_type by base coin: "stocks" for a perpetual
	// on a tokenized stock, "indices", "metals", "commodities" or "forex";
	// a coin's has none and is left out.
	Perps map[string]string `json:"perps,omitempty"`
}

// Info reads Gate's tokenized stocks, leveraged tokens and perpetual kinds.
func (g Gate) Info(ctx context.Context) (GateInfo, error) {
	var out GateInfo
	body, err := get(ctx, g.HTTP, gateREST+"/spot/currencies")
	if err != nil {
		return out, fmt.Errorf("gate coins: %w", err)
	}
	if out.Coins, err = parseGateCoins(body); err != nil {
		return out, err
	}
	body, err = get(ctx, g.HTTP, gateREST+"/futures/usdt/contracts")
	if err != nil {
		return out, fmt.Errorf("gate perps: %w", err)
	}
	if out.Perps, err = parseGatePerps(body); err != nil {
		return out, err
	}
	return out, nil
}

func parseGateCoins(body []byte) (map[string]GateCoin, error) {
	var rows []struct {
		Currency  string   `json:"currency"`
		Name      string   `json:"name"`
		Category  []string `json:"category"`
		Tokenized struct {
			Underlying string `json:"underlying"`
		} `json:"tokenized_security_info"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("gate coins: %w", err)
	}
	out := map[string]GateCoin{}
	for _, r := range rows {
		code := strings.ToUpper(strings.TrimSpace(r.Currency))
		if code == "" {
			continue
		}
		if under, lev := gateLeveraged(r.Name, code); lev != "" {
			out[code] = GateCoin{Underlying: under, Leveraged: lev}
			continue
		}
		under := strings.ToUpper(strings.TrimSpace(r.Tokenized.Underlying))
		if under != "" && slices.Contains(r.Category, "stocks") {
			out[code] = GateCoin{Underlying: under}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("gate coins: none")
	}
	return out, nil
}

// parseGatePerps keeps each perpetual's kind by base coin: Gate's
// contract_type, left out for a coin's and for one being delisted.
func parseGatePerps(body []byte) (map[string]string, error) {
	var rows []gateContract
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("gate perps: %w", err)
	}
	out := map[string]string{}
	for _, c := range rows {
		base, _ := gateSplitContract(c.Name)
		base = strings.ToUpper(strings.TrimSpace(base))
		if c.InDelisting || base == "" || c.ContractType == "" {
			continue
		}
		out[base] = c.ContractType
	}
	if len(out) == 0 {
		return nil, errors.New("gate perps: none")
	}
	return out, nil
}

var (
	// gateLeveragedName reads "SOXL5xLong" and "JPN2253xShort": the digits
	// right before the x are the leverage.
	gateLeveragedName = regexp.MustCompile(`^(.+)(\d+)x(Long|Short)$`)
	// gateLeveragedCode reads the codes whose names are not in English, as
	// "PENGU3S" ("三倍空PENGU").
	gateLeveragedCode = regexp.MustCompile(`^(.+)(\d+)([LS])$`)
)

// gateLeveraged is the coin or stock a leveraged token tracks and its
// leverage ("3L", "5S"), read from its name, or from its code where the
// name is not in English.
func gateLeveraged(name, code string) (under, tag string) {
	if m := gateLeveragedName.FindStringSubmatch(name); m != nil {
		side := "L"
		if m[3] == "Short" {
			side = "S"
		}
		return strings.ToUpper(m[1]), m[2] + side
	}
	if m := gateLeveragedCode.FindStringSubmatch(code); m != nil {
		return strings.ToUpper(m[1]), m[2] + m[3]
	}
	return "", ""
}
