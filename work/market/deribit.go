package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// deribitREST is Deribit's public API; the tests point it at a fake.
var deribitREST = "https://www.deribit.com"

// Option is one Deribit option's open interest and mark volatility. OI is in
// coins (one contract is one BTC or ETH), IV a fraction (0.5 for 50%),
// Underlying the price of the future it settles on, and Index the coin's
// spot index price at the time of the snapshot.
type Option struct {
	Strike     float64
	Expiry     time.Time
	Call       bool
	OI, IV     float64
	Underlying float64
	Index      float64
}

// DeribitOptions is every listed option on currency ("BTC", "ETH") as
// Deribit's book summary has it, in one request. Instruments whose name or
// numbers do not parse are left out.
func DeribitOptions(ctx context.Context, httpClient *http.Client, currency string) ([]Option, error) {
	q := url.Values{"currency": {currency}, "kind": {"option"}}
	body, err := get(ctx, httpClient, deribitREST+"/api/v2/public/get_book_summary_by_currency?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("deribit %s options: %w", currency, err)
	}
	var r struct {
		Result []struct {
			Name       string   `json:"instrument_name"`
			OI         *float64 `json:"open_interest"`
			IV         *float64 `json:"mark_iv"`
			Underlying *float64 `json:"underlying_price"`
			Index      *float64 `json:"estimated_delivery_price"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("deribit %s options: %w", currency, err)
	}
	if r.Error != nil {
		return nil, fmt.Errorf("deribit %s options: %s", currency, r.Error.Message)
	}
	out := make([]Option, 0, len(r.Result))
	for _, it := range r.Result {
		o, ok := parseDeribitName(it.Name)
		if !ok || it.OI == nil || it.IV == nil || it.Underlying == nil || *it.IV <= 0 || *it.Underlying <= 0 || *it.OI < 0 {
			continue
		}
		o.OI, o.IV, o.Underlying = *it.OI, *it.IV/100, *it.Underlying
		if it.Index != nil {
			o.Index = *it.Index
		}
		out = append(out, o)
	}
	return out, nil
}

// parseDeribitName reads "BTC-10DEC26-90000-C": the expiry, at 08:00 UTC,
// the strike and the side.
func parseDeribitName(name string) (Option, bool) {
	parts := strings.Split(name, "-")
	if len(parts) != 4 {
		return Option{}, false
	}
	day, err := time.Parse("2Jan06", parts[1])
	if err != nil {
		return Option{}, false
	}
	strike, err := strconv.ParseFloat(strings.ReplaceAll(parts[2], "d", "."), 64)
	if err != nil || strike <= 0 {
		return Option{}, false
	}
	var call bool
	switch parts[3] {
	case "C":
		call = true
	case "P":
	default:
		return Option{}, false
	}
	return Option{Strike: strike, Expiry: day.Add(8 * time.Hour), Call: call}, true
}
