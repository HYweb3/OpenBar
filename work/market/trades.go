package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// Trade is one of Binance's aggregate trades: the fills of one taker order
// at one price. Buy is whether the taker bought (Binance's m false: the
// buyer was not the maker).
type Trade struct {
	ID, T      int64 // the aggregate trade's id, ascending; its time in Unix ms
	Price, Qty float64
	Buy        bool
}

// tradePage is how many trades one aggTrades request answers with at most.
const tradePage = 1000

// aggTrade is a trade as the REST API and the stream write it. encoding/json
// matches a key with no exact field case-insensitively, so the stream's E
// and M, which mean other things, have fields of their own: else they would
// land on e and m.
type aggTrade struct {
	Type    string `json:"e"`
	Event   int64  `json:"E"`
	ID      int64  `json:"a"`
	P       string `json:"p"`
	Q       string `json:"q"`
	T       int64  `json:"T"`
	Maker   bool   `json:"m"`
	Ignored bool   `json:"M"`
}

func (r aggTrade) trade() (Trade, error) {
	p, err := strconv.ParseFloat(r.P, 64)
	if err != nil {
		return Trade{}, fmt.Errorf("trade %d price %q", r.ID, r.P)
	}
	q, err := strconv.ParseFloat(r.Q, 64)
	if err != nil {
		return Trade{}, fmt.Errorf("trade %d qty %q", r.ID, r.Q)
	}
	return Trade{ID: r.ID, T: r.T, Price: p, Qty: q, Buy: !r.Maker}, nil
}

func parseAggTrades(body []byte) ([]Trade, error) {
	var rows []aggTrade
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make([]Trade, 0, len(rows))
	for _, r := range rows {
		t, err := r.trade()
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

var tradeEvents = sync.Pool{New: func() any { return new(aggTrade) }}

func parseAggTradeEvent(data []byte) (Trade, error) {
	r := tradeEvents.Get().(*aggTrade)
	defer func() { *r = aggTrade{}; tradeEvents.Put(r) }()
	if err := json.Unmarshal(data, r); err != nil {
		return Trade{}, err
	}
	if r.Type != "aggTrade" {
		return Trade{}, fmt.Errorf("unexpected message %.200s", data)
	}
	return r.trade()
}

// tradesBefore asks for the page of trades before beforeID, keeping those
// under it: Binance pages forward from fromId only.
func tradesBefore(ctx context.Context, from func(context.Context, int64) ([]Trade, error), beforeID int64) ([]Trade, error) {
	got, err := from(ctx, max(beforeID-tradePage, 0))
	if err != nil {
		return nil, err
	}
	n := 0
	for n < len(got) && got[n].ID < beforeID {
		n++
	}
	return got[:n], nil
}

func aggTradesQuery(symbol string, fromID int64) string {
	return url.Values{"symbol": {symbol}, "fromId": {strconv.FormatInt(fromID, 10)}, "limit": {strconv.Itoa(tradePage)}}.Encode()
}

// TradesFrom returns up to 1000 trades from fromID on, oldest first.
func (b Binance) TradesFrom(ctx context.Context, symbol string, fromID int64) ([]Trade, error) {
	body, err := get(ctx, b.HTTP, b.rest()+"/api/v3/aggTrades?"+aggTradesQuery(symbol, fromID))
	if err != nil {
		return nil, fmt.Errorf("binance trades: %w", err)
	}
	return parseAggTrades(body)
}

// TradesBefore returns the up to 1000 trades before beforeID, oldest first.
func (b Binance) TradesBefore(ctx context.Context, symbol string, beforeID int64) ([]Trade, error) {
	return tradesBefore(ctx, func(ctx context.Context, id int64) ([]Trade, error) { return b.TradesFrom(ctx, symbol, id) }, beforeID)
}

// StreamTrades calls fn with each trade as it happens, until ctx ends or the
// connection drops.
func (b Binance) StreamTrades(ctx context.Context, symbol string, fn func(Trade)) error {
	err := b.stream(ctx, "/ws/"+strings.ToLower(symbol)+"@aggTrade", func(data []byte) error {
		t, err := parseAggTradeEvent(data)
		if err == nil {
			fn(t)
		}
		return err
	})
	return fmt.Errorf("binance trades stream: %w", err)
}

// TradesFrom returns up to 1000 trades from fromID on, as Binance.TradesFrom.
func (p Perp) TradesFrom(ctx context.Context, symbol string, fromID int64) ([]Trade, error) {
	body, err := get(ctx, p.HTTP, p.rest()+"/fapi/v1/aggTrades?"+aggTradesQuery(perpSymbol(symbol), fromID))
	if err != nil {
		return nil, fmt.Errorf("binance perp trades: %w", err)
	}
	return parseAggTrades(body)
}

// TradesBefore returns the up to 1000 trades before beforeID, oldest first.
func (p Perp) TradesBefore(ctx context.Context, symbol string, beforeID int64) ([]Trade, error) {
	return tradesBefore(ctx, func(ctx context.Context, id int64) ([]Trade, error) { return p.TradesFrom(ctx, symbol, id) }, beforeID)
}

// StreamTrades follows the trades as Binance.StreamTrades does.
func (p Perp) StreamTrades(ctx context.Context, symbol string, fn func(Trade)) error {
	err := streamFrom(ctx, p.HTTP, p.ws()+"/market/ws/"+strings.ToLower(perpSymbol(symbol))+"@aggTrade", func(data []byte) error {
		t, err := parseAggTradeEvent(data)
		if err == nil {
			fn(t)
		}
		return err
	})
	return fmt.Errorf("binance perp trades stream: %w", err)
}
