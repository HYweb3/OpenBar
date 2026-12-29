package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// ErrTradeHistoryUnavailable marks the end of the public trade history.
var ErrTradeHistoryUnavailable = errors.New("more trade history is unavailable")

func (g Gate) TradesBefore(ctx context.Context, symbol string, beforeID int64) ([]Trade, error) {
	rows, err := g.tradePage(ctx, symbol, beforeID, true)
	if err == nil && len(rows) == 0 {
		return nil, ErrTradeHistoryUnavailable
	}
	return rows, err
}

func (g Gate) TradesFrom(ctx context.Context, symbol string, fromID int64) ([]Trade, error) {
	if g.Perp {
		// Gate futures paginates backwards. Read the ID window immediately ahead.
		rows, err := g.tradePage(ctx, symbol, fromID+tradePage, true)
		return slices.DeleteFunc(rows, func(t Trade) bool { return t.ID < fromID }), err
	}
	return g.tradePage(ctx, symbol, fromID-1, false)
}

func (g Gate) DayTrades(context.Context, string, int64, func(Trade)) error {
	return ErrNoArchive
}

func (g Gate) tradePage(ctx context.Context, symbol string, cursor int64, before bool) ([]Trade, error) {
	code := Code(symbol)
	q := url.Values{"limit": {strconv.Itoa(tradePage)}}
	if !g.Perp {
		q.Set("reverse", strconv.FormatBool(before))
	}
	if cursor > 0 {
		q.Set("last_id", strconv.FormatInt(cursor, 10))
	} else if before {
		return nil, nil
	}
	rows, _, err := g.requestTrades(ctx, code, q)
	if before && cursor > 0 {
		rows = slices.DeleteFunc(rows, func(t Trade) bool { return t.ID >= cursor })
	}
	return rows, err
}

// TradesByTime returns the newest 1000 of the trades in [from, to), Unix ms,
// oldest first, the newest skip of them passed over, and whether there may be
// more. Gate has a spot pair's last 30 days and a perpetual's last 180, and
// answers 400 to a time before them.
func (g Gate) TradesByTime(ctx context.Context, symbol string, from, to int64, skip int) ([]Trade, bool, error) {
	q := url.Values{
		"limit": {strconv.Itoa(tradePage)},
		"from":  {strconv.FormatInt(from/1000, 10)},
		"to":    {strconv.FormatInt((to+999)/1000, 10)},
	}
	if g.Perp {
		q.Set("offset", strconv.Itoa(skip))
	} else {
		q.Set("page", strconv.Itoa(skip/tradePage+1))
	}
	rows, n, err := g.requestTrades(ctx, Code(symbol), q)
	if se := (*StatusError)(nil); errors.As(err, &se) && se.Code == http.StatusBadRequest {
		return nil, false, ErrTradeHistoryUnavailable
	}
	return slices.DeleteFunc(rows, func(t Trade) bool { return t.T < from || t.T >= to }), n == tradePage, err
}

func (g Gate) requestTrades(ctx context.Context, code string, q url.Values) ([]Trade, int, error) {
	path, mult := "/spot/trades", 1.0
	var err error
	if g.Perp {
		path = "/futures/usdt/trades"
		q.Set("contract", code)
		mult, err = gateQuantoMultiplier(ctx, g.HTTP, code)
		if err != nil {
			return nil, 0, err
		}
	} else {
		q.Set("currency_pair", code)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gateREST+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	if g.Perp {
		req.Header.Set("X-Gate-Size-Decimal", "1")
	}
	body, err := send(g.HTTP, req)
	if err != nil {
		return nil, 0, err
	}
	return decodeGateTrades(body, g.Perp, code, mult)
}

func (g Gate) StreamTrades(ctx context.Context, symbol string, fn func(Trade)) error {
	code := Code(symbol)
	ws, channel, mult := gateWS, "spot.trades", 1.0
	var err error
	if g.Perp {
		ws, channel = gateFutWS, "futures.trades"
		mult, err = gateQuantoMultiplier(ctx, g.HTTP, code)
		if err != nil {
			return err
		}
	}
	if g.ws != "" {
		ws = g.ws
	}
	sub := map[string]any{"time": time.Now().Unix(), "channel": channel, "event": "subscribe", "payload": []string{code}}
	var headers http.Header
	if g.Perp {
		headers = http.Header{"X-Gate-Size-Decimal": {"1"}}
	}
	streamed := false
	err = subscribeWithHeaders(ctx, g.HTTP, ws, []any{sub}, g.ping(), headers, func(data []byte) error {
		var m gateWSMessage
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Error != nil {
			return fmt.Errorf("gate %s: %s", m.Channel, m.Error.Message)
		}
		if m.Channel != channel || m.Event != "update" {
			return nil
		}
		rows, err := gateTrades(m.Result, g.Perp, code, mult)
		for _, trade := range rows {
			streamed = true
			fn(trade)
		}
		return err
	})
	// A stream that dropped is the caller's to reconnect: it asks for the
	// trades missed meanwhile.
	if err != nil && !streamed && !g.Perp && g.ws == "" && ctx.Err() == nil {
		return g.pollSpotTrades(ctx, symbol, fn)
	}
	return err
}

func (g Gate) pollSpotTrades(ctx context.Context, symbol string, fn func(Trade)) error {
	code := Code(symbol)
	q := url.Values{"currency_pair": {code}, "limit": {"1"}}
	raw, err := get(ctx, g.HTTP, gateREST+"/spot/trades?"+q.Encode())
	if err != nil {
		return err
	}
	rows, err := gateTrades(raw, false, code, 1)
	if err != nil || len(rows) == 0 {
		return cmp.Or(err, fmt.Errorf("gate: no recent spot trades for %s", symbol))
	}
	last := rows[0]
	fn(last)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		rows, err := g.TradesFrom(ctx, symbol, last.ID+1)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID > last.ID {
				fn(row)
				last = row
			}
		}
	}
}

type gateTrade struct {
	ID        json.Number `json:"id"`
	Created   gateNumber  `json:"create_time"`
	CreatedMS gateNumber  `json:"create_time_ms"`
	CreatedUS int64       `json:"create_time_us"`
	Contract  string      `json:"contract"`
	Pair      string      `json:"currency_pair"`
	Side      string      `json:"side"`
	Size      gateNumber  `json:"size"`
	Amount    gateNumber  `json:"amount"`
	Price     gateNumber  `json:"price"`
	Internal  bool        `json:"is_internal"`
}

func gateTrades(body []byte, perp bool, code string, mult float64) ([]Trade, error) {
	rows, _, err := decodeGateTrades(body, perp, code, mult)
	return rows, err
}

func decodeGateTrades(body []byte, perp bool, code string, mult float64) ([]Trade, int, error) {
	var rows []gateTrade
	if len(body) != 0 && body[0] == '{' {
		var row gateTrade
		if err := json.Unmarshal(body, &row); err != nil {
			return nil, 0, err
		}
		rows = []gateTrade{row}
	} else if err := json.Unmarshal(body, &rows); err != nil {
		return nil, 0, err
	}
	out := make([]Trade, 0, len(rows))
	for _, r := range rows {
		id, err := r.ID.Int64()
		if err != nil || id <= 0 || r.Price <= 0 || r.Internal || cmp.Or(r.Contract, r.Pair) != code {
			continue
		}
		stamp := float64(r.CreatedMS)
		if stamp < 100_000_000_000 {
			stamp = float64(cmp.Or(r.CreatedMS, r.Created)) * 1000
		}
		if r.CreatedUS > 0 {
			stamp = float64(r.CreatedUS / 1000)
		}
		qty, buy := float64(r.Amount), r.Side == "buy"
		if perp {
			qty, buy = math.Abs(float64(r.Size))*mult, r.Size > 0
		}
		if stamp <= 0 || qty <= 0 || !perp && r.Side != "buy" && r.Side != "sell" {
			continue
		}
		out = append(out, Trade{ID: id, T: int64(stamp), Price: float64(r.Price), Qty: qty, Buy: buy})
	}
	slices.SortFunc(out, func(a, b Trade) int { return cmp.Compare(a.ID, b.ID) })
	return slices.CompactFunc(out, func(a, b Trade) bool { return a.ID == b.ID }), len(rows), nil
}
