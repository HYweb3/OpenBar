package trading

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Hyperliquid adapter. Public queries use POST /info (no auth). Private
// writes use signed L1 actions at POST /exchange, using the wallet address in
// APIKey and the private key in Secret.

type hlUniverse struct {
	Asset    int    `json:"-"`
	Name     string `json:"name"`
	Decimals int    `json:"szDecimals"`
}

func (c *Client) hlInfo(ctx context.Context, req map[string]any) (any, error) {
	b, e := json.Marshal(req)
	if e != nil {
		return nil, e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.host+"/info", bytes.NewReader(b))
	if e != nil {
		return nil, errors.New("Could not construct Hyperliquid request")
	}
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		return nil, &UnknownOutcome{ClientID: str(req, "type")}
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(raw) > 8*1024*1024 {
		return nil, errors.New("Invalid Hyperliquid response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Exchange: Hyperliquid, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(raw))}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var out any
	if d.Decode(&out) != nil {
		return nil, errors.New("Invalid Hyperliquid response JSON")
	}
	return out, nil
}

func (c *Client) hlMeta(ctx context.Context) ([]hlUniverse, error) {
	v, e := c.hlInfo(ctx, map[string]any{"type": "meta"})
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Hyperliquid metadata")
	}
	rs, e := queryRows(m["universe"])
	if e != nil {
		return nil, e
	}
	out := make([]hlUniverse, 0, len(rs))
	for i, r := range rs {
		out = append(out, hlUniverse{Asset: i, Name: str(r, "name"), Decimals: int(leverageValue(str(r, "szDecimals")))})
	}
	return out, nil
}

func hlCoin(symbol string) string { return strings.TrimSuffix(strings.ToUpper(symbol), "USDT") }

// hlAccount is the address whose balances, orders and fills the venue keeps.
// An API wallet only signs; the exchange attributes its actions to the master
// account. Querying the wallet's own address answers empty, which made a
// funded account look worthless. userRole names that master.
func (c *Client) hlAccountUser(ctx context.Context) (string, error) {
	if c.hlAccount != "" {
		return c.hlAccount, nil
	}
	c.hlAccount = c.cfg.APIKey // the safe default if userRole is unavailable
	v, e := c.hlInfo(ctx, map[string]any{"type": "userRole", "user": c.cfg.APIKey})
	if e != nil {
		return c.hlAccount, nil
	}
	m, ok := v.(map[string]any)
	if !ok || strings.EqualFold(str(m, "role"), "user") {
		return c.hlAccount, nil
	}
	if strings.EqualFold(str(m, "role"), "agent") {
		if master := str(obj(m["data"]), "user"); master != "" {
			c.hlAccount = master
		}
	}
	return c.hlAccount, nil
}

// hlUnified is whether the account pools spot collateral for perps. Unified
// and portfolio-margin accounts keep all balances in the spot state, and
// their clearinghouseState's withdrawable is 0 even with funds available.
func (c *Client) hlUnified(ctx context.Context, user string) bool {
	v, e := c.hlInfo(ctx, map[string]any{"type": "userAbstraction", "user": user})
	if e != nil {
		return false
	}
	s, _ := v.(string)
	return s == "unifiedAccount" || s == "portfolioMargin" || s == "dexAbstraction"
}

// Hyperliquid has no native market order. We emulate one with an IOC limit
// order. Prefer the top of the L2 book (best ask for buys, best bid for sells)
// with a small aggressive buffer; the old mid ±1% fallback remains only when
// the book endpoint is unavailable.
const (
	hlMarketBuffer   = 0.001 // 0.1% beyond the touching quote
	hlMarketSlippage = 0.01  // 1% cap for the mid-price fallback
)

// hlBookPrice reads the first level of Hyperliquid's l2Book snapshot. levels[0]
// is bids and levels[1] is asks; both are sorted best-first by the venue.
func (c *Client) hlBookPrice(ctx context.Context, symbol string, buy bool) (string, error) {
	v, e := c.hlInfo(ctx, map[string]any{"type": "l2Book", "coin": hlCoin(symbol)})
	if e != nil {
		return "", e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", errors.New("Invalid Hyperliquid order book response")
	}
	levels, ok := m["levels"].([]any)
	if !ok || len(levels) < 2 {
		return "", errors.New("Invalid Hyperliquid order book levels")
	}
	idx := 1 // asks
	if !buy {
		idx = 0 // bids
	}
	rows, ok := levels[idx].([]any)
	if !ok || len(rows) == 0 {
		return "", errors.New("Hyperliquid order book side is empty")
	}
	px := str(obj(rows[0]), "px")
	f, e := strconv.ParseFloat(px, 64)
	if e != nil || f <= 0 {
		return "", errors.New("Invalid Hyperliquid order book price")
	}
	if buy {
		f *= 1 + hlMarketBuffer
	} else {
		f *= 1 - hlMarketBuffer
	}
	return strconv.FormatFloat(f, 'f', 6, 64), nil
}

func (c *Client) hlMid(ctx context.Context, symbol string) (string, error) {
	v, e := c.hlInfo(ctx, map[string]any{"type": "allMids"})
	if e != nil {
		return "", e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", errors.New("Invalid Hyperliquid mid-price response")
	}
	px := str(m, hlCoin(symbol))
	if !positive(px) {
		return "", errors.New("Hyperliquid mid price is unavailable for " + hlCoin(symbol))
	}
	return px, nil
}

func hlAsset(coins []hlUniverse, symbol string) (int, bool) {
	coin := hlCoin(symbol)
	for _, c := range coins {
		if c.Name == coin {
			return c.Asset, true
		}
	}
	return 0, false
}

func (c *Client) hlExchange(ctx context.Context, action any, nonce int64, clientID string) (map[string]any, error) {
	priv, e := hlPrivateKey(c.cfg.Secret)
	if e != nil {
		return nil, e
	}
	signature, e := hlSignAction(priv, action, nonce, !c.cfg.Demo)
	if e != nil {
		return nil, e
	}
	body := map[string]any{"action": action, "nonce": nonce, "signature": signature}
	b, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.host+"/exchange", bytes.NewReader(b))
	if e != nil {
		return nil, errors.New("Could not construct Hyperliquid exchange request")
	}
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		return nil, &UnknownOutcome{ClientID: clientID}
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if e != nil || len(raw) > 4*1024*1024 {
		return nil, &UnknownOutcome{ClientID: clientID}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var out map[string]any
	if d.Decode(&out) != nil {
		return nil, &UnknownOutcome{ClientID: clientID}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.EqualFold(str(out, "status"), "err") {
		return nil, &APIError{Exchange: Hyperliquid, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(firstText(out, "message", "response"))}
	}
	// The envelope can be "ok" while an individual order is rejected. Surface
	// that as an explicit APIError so callers never report a rejected order as
	// placed. This is the same check for place, cancel and protective orders.
	if e := hlOrderStatus(out); e != nil {
		return nil, &APIError{Exchange: Hyperliquid, Code: "order_rejected", Message: c.redact(e.Error())}
	}
	return out, nil
}

// hlCloid maps OpenBar's client ID (e.g. "ob" + 24 hex, 26 chars) onto
// Hyperliquid's 16-byte cloid (0x + 32 hex). It must be deterministic so a
// later cancel derives the same cloid as the original order. A raw pass-through
// only worked for IDs that were already exactly 16 bytes, which OpenBar never
// generates, so every cancel fell back to an empty order ID and failed.
func hlCloid(id string) *string {
	if id == "" {
		return nil
	}
	lower := strings.ToLower(id)
	if strings.HasPrefix(lower, "0x") && len(lower) == 34 {
		if _, e := hex.DecodeString(lower[2:]); e == nil {
			return &lower
		}
	}
	if b, e := hex.DecodeString(strings.TrimPrefix(lower, "ob")); e == nil && len(b) == 16 {
		v := "0x" + hex.EncodeToString(b)
		return &v
	}
	// Deterministic 16-byte digest of the client ID.
	h := keccak256([]byte(id))
	v := "0x" + hex.EncodeToString(h[:16])
	return &v
}

// hlOrderStatus inspects the per-action result that Hyperliquid nests at
// response.data.statuses[]. The envelope "status" is "ok" even when an
// individual order was rejected, so without this check every rejection was
// silently reported as a successful order. A status row may be an object
// (resting/filled/error) or a plain string ("success", "waiting", or an
// error message), depending on the action type.
func hlOrderStatus(o map[string]any) error {
	data := obj(obj(o["response"])["data"])
	st, ok := data["statuses"].([]any)
	if !ok || len(st) == 0 {
		return nil // some actions carry no per-order statuses
	}
	for _, raw := range st {
		if msg, ok := raw.(string); ok {
			low := strings.ToLower(msg)
			// waitingForTrigger is the venue's success state for a TP/SL
			// order that is armed but has not fired yet.
			if low == "success" || low == "waiting" || low == "ok" || low == "waitingfortrigger" || low == "triggered" {
				continue
			}
			return errors.New(msg)
		}
		if m, ok := raw.(map[string]any); ok {
			if msg := str(m, "error"); msg != "" {
				return errors.New(msg)
			}
		}
	}
	return nil
}

func (c *Client) hlBalances(ctx context.Context) ([]Balance, error) {
	user, e := c.hlAccountUser(ctx)
	if e != nil {
		return nil, e
	}
	if c.hlUnified(ctx, user) {
		// The spot state holds every currency, with the amount locked as
		// margin in "hold". tokenToAvailableAfterMaintenance is the venue's
		// own spendable figure; fall back to total - hold.
		v, e := c.hlInfo(ctx, map[string]any{"type": "spotClearinghouseState", "user": user})
		if e != nil {
			return nil, e
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("Invalid Hyperliquid spot account response")
		}
		rows, e := queryRows(m["balances"])
		if e != nil {
			return nil, e
		}
		var out []Balance
		for _, r := range rows {
			coin := strings.ToUpper(str(r, "coin"))
			total := str(r, "total")
			hold := str(r, "hold")
			if coin == "" || !number(total) {
				continue
			}
			free := ""
			if avails, ok := m["tokenToAvailableAfterMaintenance"].([]any); ok {
				for _, row := range avails {
					if pair, ok := row.([]any); ok && len(pair) == 2 {
						token, available := str(map[string]any{"v": pair[0]}, "v"), str(map[string]any{"v": pair[1]}, "v")
						if token == str(r, "token") && number(available) {
							free = available
							break
						}
					}
				}
			}
			if free == "" {
				free = total
				if d, ok := subtractDecimal(total, hold); ok && positive(d) {
					free = d
				}
			}
			out = append(out, Balance{Asset: coin, Free: free, Locked: hold, Total: total})
		}
		return out, nil
	}
	v, e := c.hlInfo(ctx, map[string]any{"type": "clearinghouseState", "user": user})
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Hyperliquid account response")
	}
	free := firstText(m, "withdrawable")
	total := str(obj(m["marginSummary"]), "accountValue")
	if !number(free) || !number(total) {
		return nil, errors.New("Invalid Hyperliquid balance amount")
	}
	return []Balance{{Asset: "USDC", Free: free, Total: total, Locked: add(total, "-"+free)}}, nil
}

func hlOrderFromInfo(r map[string]any, history bool) Order {
	o := Order{
		ID:           str(r, "oid"),
		ClientID:     str(r, "cloid"),
		Symbol:       str(r, "coin") + "USDT",
		Side:         strings.ToLower(str(r, "side")),
		Type:         strings.ToLower(str(r, "orderType")),
		Amount:       str(r, "sz"),
		Price:        firstText(r, "limitPx", "px"),
		Filled:       str(r, "filledSz"),
		Status:       str(r, "status"),
		Time:         str(r, "timestamp"),
		ReduceOnly:   str(r, "reduceOnly") == "true",
		TriggerPrice: str(r, "triggerPx"),
	}
	// openOrders uses "b"/"s"; userFills uses "B"/"A".
	switch strings.ToLower(o.Side) {
	case "b":
		o.Side = "buy"
	case "s", "a":
		o.Side = "sell"
	}
	if o.Time == "" {
		o.Time = str(r, "time")
	}
	if o.Type == "" {
		if history {
			o.Type = "market"
		} else {
			// openOrders rows carry only coin/limitPx/sz/origSz/side/oid;
			// there is no orderType, status or filledSz on the wire. Every
			// resting order is a limit, even though the default looked like
			// a market order in the table.
			o.Type = "limit"
		}
	}
	if !history {
		if o.Status == "" {
			o.Status = "open"
		}
		if o.Filled == "" {
			o.Filled = "0"
			if orig := str(r, "origSz"); number(orig) && number(o.Amount) {
				if filled, ok := subtractDecimal(orig, o.Amount); ok && positive(filled) {
					o.Filled = filled
				}
			}
		}
	}
	if history {
		o.Status = "filled"
		o.AvgPrice = str(r, "px")
		o.Filled = o.Amount
	}
	return o
}

func (c *Client) hlOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	typ := "openOrders"
	if history {
		typ = "userFills"
	}
	user, e := c.hlAccountUser(ctx)
	if e != nil {
		return nil, e
	}
	v, e := c.hlInfo(ctx, map[string]any{"type": typ, "user": user})
	if e != nil {
		return nil, e
	}
	rs, err := queryRows(v)
	if err != nil {
		return nil, err
	}
	var out []Order
	for _, r := range rs {
		coin := str(r, "coin")
		if symbol != "" && hlCoin(symbol) != coin {
			continue
		}
		out = append(out, hlOrderFromInfo(r, history))
	}
	return out, nil
}

func (c *Client) hlPositions(ctx context.Context, symbol string) ([]Position, error) {
	user, e := c.hlAccountUser(ctx)
	if e != nil {
		return nil, e
	}
	v, e := c.hlInfo(ctx, map[string]any{"type": "clearinghouseState", "user": user})
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Hyperliquid account response")
	}
	rs, e := queryRows(m["assetPositions"])
	if e != nil {
		return nil, e
	}
	// clearinghouseState has an entry price but no mark price; allMids
	// supplies the current one that protection orders are measured from.
	mids, err := c.hlInfo(ctx, map[string]any{"type": "allMids"})
	if err != nil {
		mids = map[string]any{}
	}
	midMap, _ := mids.(map[string]any)
	var out []Position
	for _, r := range rs {
		p := obj(r["position"])
		coin := str(p, "coin")
		if coin == "" || symbol != "" && hlCoin(symbol) != coin {
			continue
		}
		size := str(p, "szi")
		if !number(size) || !nonzero(size) {
			continue
		}
		side := "long"
		if strings.HasPrefix(size, "-") {
			side = "short"
		}
		lev := obj(p["leverage"])
		mark := firstText(p, "markPx")
		if mark == "" {
			mark = str(midMap, coin)
		}
		out = append(out, Position{
			Symbol: coin + "USDT", Side: side, Amount: abs(size),
			EntryPrice: str(p, "entryPx"), MarkPrice: mark,
			UnrealizedPnL: str(p, "unrealizedPnl"), MarginMode: strings.ToLower(str(lev, "type")),
			PositionSide: "net", Leverage: str(lev, "value"),
			LiquidationPrice: firstText(p, "liquidatedPx", "liquidationPx", "liquidationPrice"),
		})
	}
	return out, nil
}

func (c *Client) hlPlace(ctx context.Context, r OrderRequest) (Order, error) {
	coins, e := c.hlMeta(ctx)
	if e != nil {
		return Order{}, e
	}
	asset, ok := hlAsset(coins, r.Symbol)
	if !ok {
		return Order{}, fmt.Errorf("Hyperliquid does not list %s", hlCoin(r.Symbol))
	}
	price := r.Price
	tif := "Gtc"
	if r.Type == "market" {
		p, e := c.hlBookPrice(ctx, r.Symbol, r.Side == "buy")
		if e != nil {
			// The public book endpoint can be briefly unavailable. Fall back to
			// the previously verified mid-price behavior rather than dropping
			// an exit signal.
			mid, midErr := c.hlMid(ctx, r.Symbol)
			if midErr != nil {
				return Order{}, e
			}
			m, err := strconv.ParseFloat(mid, 64)
			if err != nil || m <= 0 {
				return Order{}, errors.New("Invalid Hyperliquid mid price")
			}
			if r.Side == "buy" {
				m *= 1 + hlMarketSlippage
			} else {
				m *= 1 - hlMarketSlippage
			}
			p = strconv.FormatFloat(m, 'f', 6, 64)
		}
		price = p
		tif = "Ioc"
	}
	wirePrice, e := hlWirePrice(price)
	if e != nil {
		return Order{}, e
	}
	price = wirePrice
	size, e := hlWireFloat(r.Amount)
	if e != nil {
		return Order{}, e
	}
	cloid := hlCloid(r.ClientID)
	action := hlOrderAction{
		Type:     "order",
		Grouping: "na",
		Orders: []hlOrderWire{{
			Asset: asset, IsBuy: r.Side == "buy", Price: price, Size: size,
			ReduceOnly: r.ReduceOnly, OrderType: hlOrderType{Limit: &hlOrderTypeLimit{Tif: tif}}, Cloid: cloid,
		}},
	}
	if _, e = c.hlExchange(ctx, action, c.now().UnixMilli(), r.ClientID); e != nil {
		return Order{}, e
	}
	o := Order{ClientID: r.ClientID}
	return completeOrder(o, r), nil
}

func (c *Client) hlCancel(ctx context.Context, o Order) error {
	coins, e := c.hlMeta(ctx)
	if e != nil {
		return e
	}
	asset, ok := hlAsset(coins, o.Symbol)
	if !ok {
		return errors.New("Hyperliquid symbol not listed")
	}
	var action any
	if o.ClientID != "" && hlCloid(o.ClientID) != nil {
		// Hyperliquid expects by-cloid cancels inside the `cancels` array with
		// {asset, cloid} items (ccxt reference). A separate `byCloid` key is
		// rejected as an unknown field.
		action = hlCancelAction{Type: "cancelByCloid", Cancels: []any{hlCancelByCloid{Asset: asset, Cloid: *hlCloid(o.ClientID)}}}
	} else {
		oid, e := strconv.ParseInt(o.ID, 10, 64)
		if e != nil {
			return errors.New("Hyperliquid order ID is invalid")
		}
		action = hlCancelAction{Type: "cancel", Cancels: []any{hlCancel{Asset: asset, OrderID: oid}}}
	}
	_, e = c.hlExchange(ctx, action, c.now().UnixMilli(), o.ClientID)
	return e
}

func (c *Client) hlProtect(ctx context.Context, p Position, trigger, kind, id string) (Order, error) {
	coins, e := c.hlMeta(ctx)
	if e != nil {
		return Order{}, e
	}
	asset, ok := hlAsset(coins, p.Symbol)
	if !ok {
		return Order{}, errors.New("Hyperliquid symbol not listed")
	}
	px, e := hlWirePrice(trigger)
	if e != nil {
		return Order{}, e
	}
	size, e := hlWireFloat(p.Amount)
	if e != nil {
		return Order{}, e
	}
	tpsl := "sl"
	if kind == "take_profit" {
		tpsl = "tp"
	}
	action := hlOrderAction{
		Type:     "order",
		Grouping: "positionTpsl",
		Orders: []hlOrderWire{{
			// A trigger order still carries a wire limit price. Sending "0"
			// is rejected as an invalid price; the rounded trigger price is
			// valid and is only the post-trigger bound of the market order.
			Asset: asset, IsBuy: p.Side == "short", Price: px, Size: size,
			ReduceOnly: true, Cloid: hlCloid(id),
			OrderType: hlOrderType{Trigger: &hlOrderTypeTrigger{IsMarket: true, TriggerPx: px, Tpsl: tpsl}},
		}},
	}
	if _, e = c.hlExchange(ctx, action, c.now().UnixMilli(), id); e != nil {
		return Order{}, e
	}
	o := Order{ID: "", ClientID: id, Algo: true, Type: kind, TriggerPrice: trigger, Symbol: p.Symbol, ReduceOnly: true}
	setExitTrigger(&o)
	return o, nil
}

func (c *Client) hlLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	ps, e := c.hlPositions(ctx, symbol)
	if e != nil {
		return nil, e
	}
	var out []LeverageSetting
	for _, p := range ps {
		out = appendLeverage(out, p.Symbol, p.MarginMode, "net", p.Leverage)
	}
	return out, nil
}

// keep time imported for build-tag-independent nonce helpers on older Go.
var _ = time.Now
