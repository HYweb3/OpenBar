package trading

import (
	"context"
	"errors"
	"strings"
)

func (c *Client) binanceBalances(ctx context.Context) ([]Balance, error) {
	path := "/api/v3/account"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v2/balance"
	}
	v, e := c.request(ctx, "GET", path, nil, nil, "")
	if e != nil {
		return nil, e
	}
	rs, e := queryRows(v)
	if c.cfg.Market == Spot {
		rs, e = objectRows(v, "balances")
	}
	if e != nil {
		return nil, e
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		b := Balance{Asset: str(r, "asset"), Free: str(r, "free"), Locked: str(r, "locked")}
		if b.Asset == "" {
			return nil, errors.New("Exchange balance is missing its asset")
		}
		if c.cfg.Market == Perpetual {
			b.Free = str(r, "availableBalance")
			b.Total = str(r, "balance")
			if !number(b.Free) || !number(b.Total) {
				return nil, errors.New("Invalid exchange balance amount")
			}
			b.Locked = add(b.Total, "-"+b.Free)
		} else {
			if !number(b.Free) || !number(b.Locked) {
				return nil, errors.New("Invalid exchange balance amount")
			}
			b.Total = add(b.Free, b.Locked)
		}
		out = append(out, b)
	}
	return out, nil
}

func binanceOrder(r map[string]any, algo bool) Order {
	o := Order{ID: str(r, "orderId"), ClientID: str(r, "clientOrderId"), Symbol: str(r, "symbol"), Side: strings.ToLower(str(r, "side")), Type: strings.ToLower(str(r, "type")), Amount: str(r, "origQty"), Price: str(r, "price"), Filled: str(r, "executedQty"), Status: strings.ToLower(str(r, "status")), Time: firstText(r, "time", "updateTime", "createTime"), Algo: algo}
	o.PositionSide = normalizedPositionSide(str(r, "positionSide"))
	o.ReduceOnly = str(r, "reduceOnly") == "true" || str(r, "closePosition") == "true"
	if algo {
		o.ID = str(r, "algoId")
		o.ClientID = str(r, "clientAlgoId")
		o.Type = strings.ToLower(str(r, "orderType"))
		o.Amount = str(r, "quantity")
		o.Status = strings.ToLower(str(r, "algoStatus"))
		o.TriggerPrice = str(r, "triggerPrice")
		setExitTrigger(&o)
	}
	return o
}
func (c *Client) binanceOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	base := "/api/v3/"
	if c.cfg.Market == Perpetual {
		base = "/fapi/v1/"
	}
	name := "openOrders"
	if history {
		name = "allOrders"
	}
	v, e := c.request(ctx, "GET", base+name, values("symbol", symbol, "limit", historyLimit(history)), nil, "")
	if e != nil {
		return nil, e
	}
	var out []Order
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "orderId") == "" || str(r, "symbol") == "" {
			return nil, errors.New("Invalid exchange order row")
		}
		out = append(out, binanceOrder(r, false))
	}
	if c.cfg.Market == Perpetual {
		name = "openAlgoOrders"
		if history {
			name = "allAlgoOrders"
		}
		v, e = c.request(ctx, "GET", base+name, values("symbol", symbol, "limit", historyLimit(history)), nil, "")
		if e != nil {
			return out, e
		}
		rs, e = queryRows(v)
		if e != nil {
			return out, e
		}
		for _, r := range rs {
			if str(r, "algoId") == "" || str(r, "symbol") == "" {
				return out, errors.New("Invalid exchange algo order row")
			}
			out = append(out, binanceOrder(r, true))
		}
	}
	return out, nil
}
func historyLimit(history bool) string {
	if history {
		return "100"
	}
	return ""
}

func (c *Client) binancePositions(ctx context.Context, symbol string) ([]Position, error) {
	v, e := c.request(ctx, "GET", "/fapi/v2/positionRisk", values("symbol", symbol), nil, "")
	if e != nil {
		return nil, e
	}
	var out []Position
	rs, e := queryRows(v)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		if str(r, "symbol") == "" || !number(str(r, "positionAmt")) {
			return nil, errors.New("Invalid exchange position row")
		}
		a := str(r, "positionAmt")
		if !nonzero(a) {
			continue
		}
		side := "long"
		if strings.HasPrefix(a, "-") {
			side = "short"
		}
		ps := strings.ToLower(str(r, "positionSide"))
		if ps == "both" {
			ps = "net"
		}
		if ps != "long" && ps != "short" && ps != "net" {
			return nil, errors.New("Unsupported Binance position mode")
		}
		out = append(out, Position{Symbol: str(r, "symbol"), Side: side, Amount: abs(a), EntryPrice: str(r, "entryPrice"), MarkPrice: str(r, "markPrice"), UnrealizedPnL: str(r, "unRealizedProfit"), MarginMode: str(r, "marginType"), PositionSide: ps, Leverage: firstText(r, "leverage")})
	}
	return out, nil
}

func (c *Client) binancePlace(ctx context.Context, r OrderRequest) (Order, error) {
	if c.cfg.Market == Perpetual && r.MarginMode != "" {
		v, e := c.request(ctx, "GET", "/fapi/v1/symbolConfig", values("symbol", r.Symbol), nil, "")
		if e != nil {
			return Order{}, e
		}
		rs, e := queryRows(v)
		if e != nil {
			return Order{}, e
		}
		matched := false
		for _, row := range rs {
			if str(row, "symbol") == r.Symbol {
				matched = true
				mode := strings.ToLower(str(row, "marginType"))
				if mode == "crossed" {
					mode = "cross"
				}
				if mode != r.MarginMode {
					return Order{}, errors.New("Requested margin mode differs from Binance symbol settings; change it at the exchange and refresh")
				}
			}
		}
		if !matched {
			return Order{}, errors.New("Binance symbol configuration was not returned")
		}
	}
	path := "/api/v3/order"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v1/order"
	}
	q := values("symbol", r.Symbol, "side", strings.ToUpper(r.Side), "type", strings.ToUpper(r.Type), "newClientOrderId", r.ClientID, "newOrderRespType", "RESULT")
	qty := "quantity"
	if r.QuantityUnit == "quote" {
		qty = "quoteOrderQty"
	}
	q.Set(qty, r.Amount)
	if r.Type == "limit" {
		q.Set("price", r.Price)
		q.Set("timeInForce", "GTC")
	}
	if c.cfg.Market == Perpetual {
		ps := r.PositionSide
		if ps == "" || ps == "net" {
			ps = "both"
		}
		q.Set("positionSide", strings.ToUpper(ps))
		if r.ReduceOnly {
			if ps == "both" {
				q.Set("reduceOnly", "true")
			} else if ps == "long" && r.Side != "sell" || ps == "short" && r.Side != "buy" {
				return Order{}, errors.New("A closing hedge order must oppose the held side")
			}
		}
	}
	v, e := c.request(ctx, "POST", path, q, nil, r.ClientID)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "orderId", "clientOrderId", r.ClientID, false)
	if e != nil {
		return Order{}, e
	}
	o := binanceOrder(ack, false)
	if o.ClientID == "" {
		o.ClientID = r.ClientID
	}
	if o.Symbol == "" {
		o.Symbol = r.Symbol
	}
	return completeOrder(o, r), nil
}
func (c *Client) binanceCancel(ctx context.Context, o Order) error {
	path := "/api/v3/order"
	if c.cfg.Market == Perpetual {
		path = "/fapi/v1/order"
	}
	q := values("symbol", o.Symbol)
	if o.Algo {
		if c.cfg.Market != Perpetual {
			return errors.New("Unsupported spot algo cancellation")
		}
		path = "/fapi/v1/algoOrder"
		if o.ID != "" {
			q.Set("algoId", o.ID)
		} else {
			q.Set("clientAlgoId", o.ClientID)
		}
	} else if o.ID != "" {
		q.Set("orderId", o.ID)
	} else {
		q.Set("origClientOrderId", o.ClientID)
	}
	v, e := c.request(ctx, "DELETE", path, q, nil, o.ClientID)
	if e != nil {
		return e
	}
	key := "orderId"
	if o.Algo {
		key = "algoId"
	}
	clientKey := "origClientOrderId"
	if o.Algo {
		clientKey = "clientAlgoId"
	}
	if !cancelIdentityMatches(obj(v), key, clientKey, o) {
		return &UnknownOutcome{ClientID: o.ClientID}
	}
	return nil
}
func (c *Client) binanceProtect(ctx context.Context, p Position, price, kind, id string) (Order, error) {
	typ := "STOP_MARKET"
	if kind == "take_profit" {
		typ = "TAKE_PROFIT_MARKET"
	}
	ps := p.PositionSide
	if ps == "net" {
		ps = "both"
	}
	q := values("symbol", p.Symbol, "algoType", "CONDITIONAL", "type", typ, "side", strings.ToUpper(closeSide(p)), "positionSide", strings.ToUpper(ps), "triggerPrice", price, "workingType", "MARK_PRICE", "quantity", p.Amount, "clientAlgoId", id)
	if ps == "both" {
		q.Set("reduceOnly", "true")
	}
	v, e := c.request(ctx, "POST", "/fapi/v1/algoOrder", q, nil, id)
	if e != nil {
		return Order{}, e
	}
	ack, e := c.acknowledged(v, "algoId", "clientAlgoId", id, false)
	if e != nil {
		return Order{}, e
	}
	o := binanceOrder(ack, true)
	o.Symbol = p.Symbol
	o.ClientID = id
	o.Side = closeSide(p)
	o.TriggerPrice = price
	o.Type = kind
	o.Amount = p.Amount
	o.PositionSide, o.ReduceOnly = p.PositionSide, true
	setExitTrigger(&o)
	return o, nil
}
