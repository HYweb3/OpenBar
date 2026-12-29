package market

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Gate's legacy JSON uses numbers, and its decimal-size API uses strings.
type gateNumber float64

func (n *gateNumber) UnmarshalJSON(data []byte) error {
	if len(data) >= 2 && data[0] == '"' {
		data = data[1 : len(data)-1]
	}
	x, err := strconv.ParseFloat(string(data), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		return fmt.Errorf("invalid Gate number %q", data)
	}
	*n = gateNumber(x)
	return nil
}

func (g Gate) OpenInterest(ctx context.Context, symbol string) (OpenInterest, error) {
	body, err := g.derivRequest(ctx, "/tickers?contract="+url.QueryEscape(Code(symbol)))
	if err != nil {
		return OpenInterest{}, err
	}
	var rows []struct {
		T          int64      `json:"cur_time"`
		Size       gateNumber `json:"total_size"`
		Mark       gateNumber `json:"mark_price"`
		Multiplier gateNumber `json:"quanto_multiplier"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return OpenInterest{}, err
	}
	if len(rows) != 1 || rows[0].Size <= 0 {
		return OpenInterest{}, fmt.Errorf("gate open interest unavailable for %s", symbol)
	}
	r := rows[0]
	mult := float64(r.Multiplier)
	if mult <= 0 {
		mult, err = gateQuantoMultiplier(ctx, g.HTTP, Code(symbol))
		if err != nil {
			return OpenInterest{}, err
		}
	}
	oi := float64(r.Size) * mult
	if r.T <= 0 {
		r.T = time.Now().UnixMilli()
	}
	return OpenInterest{T: r.T, OI: oi, Value: oi * float64(r.Mark)}, nil
}

// OpenInterestHist is Perp.OpenInterestHist. Gate names a period by its open
// and gives the open interest of its last minute, so each is stamped with its
// end, as Binance's are; the taker share is that of the period ending there.
func (g Gate) OpenInterestHist(ctx context.Context, symbol, period string, end int64, limit int) ([]OpenInterest, error) {
	iv, ok := ParseInterval(period)
	if !ok {
		return nil, fmt.Errorf("gate open interest: no period %q", period)
	}
	code := Code(symbol)
	mult, err := gateQuantoMultiplier(ctx, g.HTTP, code)
	if err != nil {
		return nil, err
	}
	limit = min(max(limit, 1), 500)
	// Two more: Gate often answers one short, and the newest may be of the
	// period still open.
	q := url.Values{"contract": {code}, "interval": {period}, "limit": {strconv.Itoa(limit + 2)}}
	now := time.Now().UnixMilli()
	if end <= 0 || end > now {
		end = now
	} else {
		q.Set("to", strconv.FormatInt((end-iv.Ms())/1000, 10))
	}
	body, err := g.derivRequest(ctx, "/contract_stats?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var rows []struct {
		T     int64      `json:"time"`
		Size  gateNumber `json:"open_interest"`
		Value gateNumber `json:"open_interest_usd"`
		Buy   gateNumber `json:"long_taker_size"`
		Sell  gateNumber `json:"short_taker_size"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make([]OpenInterest, 0, len(rows))
	for _, r := range rows {
		t := r.T*1000 + iv.Ms()
		if r.T <= 0 || r.Size <= 0 || t > end {
			continue
		}
		oi := OpenInterest{T: t, OI: float64(r.Size) * mult, Value: float64(r.Value)}
		if r.Buy >= 0 && r.Sell >= 0 && r.Buy+r.Sell > 0 {
			share := float64(r.Buy / (r.Buy + r.Sell))
			oi.TakerBuyShare = &share
		}
		out = append(out, oi)
	}
	slices.SortFunc(out, func(a, b OpenInterest) int { return int(a.T - b.T) })
	return out[max(0, len(out)-limit):], nil
}

func (g Gate) FundingHours(ctx context.Context, symbol string) (float64, error) {
	f, err := g.Funding(ctx, symbol)
	return f.Hours, err
}

// StreamForceOrders polls Gate's public liquidation order history.
func (g Gate) StreamForceOrders(ctx context.Context, symbol string, fn func(ForceOrder)) error {
	code := Code(symbol)
	mult, err := gateQuantoMultiplier(ctx, g.HTTP, code)
	if err != nil {
		return err
	}
	previous := map[string]bool{}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		q := url.Values{"contract": {code}, "limit": {"1000"}}
		q.Set("from", strconv.FormatInt(time.Now().Unix()-60, 10))
		body, err := g.derivRequest(ctx, "/liq_orders?"+q.Encode())
		if err != nil {
			return err
		}
		rows, err := gateForceOrders(body, symbol, mult)
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(rows))
		for _, o := range rows {
			if !previous[o.ID] {
				fn(o)
			}
			seen[o.ID] = true
		}
		previous = seen
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func gateForceOrders(body []byte, symbol string, mult float64) ([]ForceOrder, error) {
	var rows []struct {
		T        int64      `json:"time"`
		Contract string     `json:"contract"`
		Size     gateNumber `json:"order_size"`
		Price    gateNumber `json:"fill_price"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make([]ForceOrder, 0, len(rows))
	seen := map[string]int{}
	for _, r := range rows {
		if r.T <= 0 || r.Contract != Code(symbol) || r.Price <= 0 || r.Size == 0 {
			continue
		}
		key := fmt.Sprintf("%s-%d-%g-%g", symbol, r.T, r.Price, r.Size)
		seen[key]++
		out = append(out, ForceOrder{ID: fmt.Sprintf("%s-%d", key, seen[key]), Symbol: symbol, T: r.T * 1000, Sell: r.Size < 0, Price: float64(r.Price), Qty: math.Abs(float64(r.Size)) * mult})
	}
	return out, nil
}

func (g Gate) derivRequest(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gateREST+"/futures/usdt"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Gate-Size-Decimal", "1")
	return send(g.HTTP, req)
}
