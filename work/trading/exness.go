package trading

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"candle/exness"
	"candle/lang"
)

// Exness through its Trader API 1.0.2: a CFD account whose positions each
// have their own ID (hedging), sized in lots. Writes are acknowledged with
// HTTP 202 and an operation ID, then finish asynchronously: each write here
// waits a moment for the operation's status and reports a rejection by its
// public error code. SL/TP of a position is one sltp order, made or changed
// in place.

var exnessSymbol = regexp.MustCompile(`^[A-Za-z0-9._#-]{1,32}$`)

// exnessPoll and exnessWait are how often, and how long, a write's
// operation status is asked for before it is left pending.
var exnessPoll, exnessWait = 250 * time.Millisecond, 3 * time.Second

func (c *Client) exness() *exness.Client {
	return &exness.Client{HTTP: c.http, Now: c.now, Creds: exnessCreds(c.cfg)}
}

func exnessCreds(cfg Config) exness.Credentials {
	return exness.Credentials{Gateway: cfg.Gateway, AccountID: cfg.AccountID, APIKey: cfg.APIKey, Secret: cfg.Secret}
}

// ExnessCredentials are cfg's Exness credentials, for the market data.
func ExnessCredentials(cfg Config) exness.Credentials { return exnessCreds(cfg) }

type exnessOrder struct {
	OrderID         string  `json:"order_id"`
	PositionID      string  `json:"position_id"`
	OrderType       string  `json:"order_type"`
	State           string  `json:"state"`
	Direction       string  `json:"direction"`
	Instrument      string  `json:"instrument"`
	Price           string  `json:"price"`
	StopLossPrice   *string `json:"stop_loss_price"`
	TakeProfitPrice *string `json:"take_profit_price"`
	Volume          string  `json:"volume"`
	CreateTime      string  `json:"create_time"`
	UpdateTime      string  `json:"update_time"`
}

type exnessPosition struct {
	PositionID string `json:"position_id"`
	Direction  string `json:"direction"`
	Instrument string `json:"instrument"`
	Volume     string `json:"volume"`
	OpenPrice  string `json:"open_price"`
	State      string `json:"state"`
}

type exnessSnapshot struct {
	Orders       []exnessOrder    `json:"orders"`
	Positions    []exnessPosition `json:"positions"`
	AccountState struct {
		Balance    string `json:"balance"`
		Equity     string `json:"equity"`
		UsedMargin string `json:"used_margin"`
	} `json:"account_state"`
}

// exnessReads is what was last read of an account, kept across Clients: each
// poll makes its own, and the live bar's and the strategies' run at once.
type exnessReads struct {
	mu     sync.Mutex   // held over a request, so that reads at once share its answer
	writes atomic.Int64 // grows with each write, which outdates the snapshot

	snapshot       exnessSnapshot
	snapshotErr    error
	snapshotAt     time.Time
	snapshotWrites int64

	account   exnessAccount
	accountAt time.Time
}

var exnessAccounts sync.Map // *exnessReads by credentials

func (c *Client) exnessReads() *exnessReads {
	r, _ := exnessAccounts.LoadOrStore(exnessCreds(c.cfg), &exnessReads{})
	return r.(*exnessReads)
}

// exnessSnapshotLife is how long a snapshot answers for: the balances, the
// positions and the orders of one poll are one request, the next poll's
// another.
const exnessSnapshotLife = time.Second

// exnessSnapshot is the account as a poll reads it, up to exnessSnapshotLife
// old but never from before a write.
func (c *Client) exnessSnapshot(ctx context.Context) (exnessSnapshot, error) {
	r := c.exnessReads()
	r.mu.Lock()
	defer r.mu.Unlock()
	writes := r.writes.Load()
	if r.snapshotWrites == writes && c.now().Sub(r.snapshotAt) < exnessSnapshotLife {
		return r.snapshot, r.snapshotErr
	}
	s, err := readExnessSnapshot(ctx, c.exness())
	// Exness's refusal answers the whole poll too; a request cut short does not.
	if apiErr := (*exness.Error)(nil); err == nil || errors.As(err, &apiErr) {
		r.snapshot, r.snapshotErr, r.snapshotAt, r.snapshotWrites = s, err, c.now(), writes
	}
	return s, err
}

func readExnessSnapshot(ctx context.Context, api *exness.Client) (exnessSnapshot, error) {
	var s exnessSnapshot
	body, err := api.Do(ctx, "GET", api.Account("/v1/trading", "/snapshot"), nil, "")
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return s, errors.New(lang.T("Exness 返回的交易快照无法解析"))
	}
	return s, nil
}

type exnessAccount struct {
	Settings struct {
		Currency string `json:"currency"`
		Leverage string `json:"leverage"`
	} `json:"settings"`
}

// exnessAccount is the account's settings, read up to age ago.
func (c *Client) exnessAccount(ctx context.Context, age time.Duration) (exnessAccount, error) {
	r := c.exnessReads()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.accountAt.IsZero() && c.now().Sub(r.accountAt) < age {
		return r.account, nil
	}
	api := c.exness()
	var a exnessAccount
	body, err := api.Do(ctx, "GET", api.Account("/v1/configuration", "/account"), nil, "")
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return a, errors.New(lang.T("Exness 返回的账户信息无法解析"))
	}
	r.account, r.accountAt = a, c.now()
	return a, nil
}

// exnessBalances is the account in its currency: equity, free and used
// margin on its row, and the balance of realized results on a second.
func (c *Client) exnessBalances(ctx context.Context) ([]Balance, error) {
	acct, err := c.exnessAccount(ctx, 24*time.Hour) // for its currency, which never changes
	if err != nil {
		return nil, err
	}
	s, err := c.exnessSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	st := s.AccountState
	cur := acct.Settings.Currency
	free, ok := subtractDecimal(st.Equity, st.UsedMargin)
	if !ok {
		free = st.Equity
	}
	return []Balance{
		{Asset: cur, Total: st.Equity, Free: free, Locked: st.UsedMargin},
		{Asset: cur + " balance", Total: st.Balance, Free: st.Balance, Locked: "0"},
	}, nil
}

func exnessSide(direction string) string {
	if direction == "sell" {
		return "short"
	}
	return "long"
}

func (c *Client) exnessPositions(ctx context.Context, symbol string) ([]Position, error) {
	s, err := c.exnessSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return exnessOpenPositions(s, symbol), nil
}

func exnessOpenPositions(s exnessSnapshot, symbol string) []Position {
	out := []Position{}
	for _, p := range s.Positions {
		if p.State == "closed" || symbol != "" && p.Instrument != symbol {
			continue
		}
		side := exnessSide(p.Direction)
		out = append(out, Position{ID: p.PositionID, Symbol: p.Instrument, Side: side, Amount: p.Volume, EntryPrice: p.OpenPrice, MarginMode: "cross", PositionSide: side})
	}
	return out
}

// exnessOrders are the open pending and sltp orders, or the closed ones of
// the last week; an sltp order takes its market and side from its position.
func (c *Client) exnessOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	if history {
		return c.exnessHistory(ctx, symbol)
	}
	s, err := c.exnessSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]exnessPosition{}
	for _, p := range s.Positions {
		byID[p.PositionID] = p
	}
	out := []Order{}
	for _, o := range s.Orders {
		if o.OrderType == "sltp" {
			p := byID[o.PositionID]
			o.Instrument, o.Volume = p.Instrument, p.Volume
			o.Direction = map[string]string{"buy": "sell", "sell": "buy"}[p.Direction]
		}
		if symbol != "" && o.Instrument != symbol {
			continue
		}
		out = append(out, exnessOrderOf(o, byID))
	}
	return out, nil
}

func exnessOrderOf(o exnessOrder, positions map[string]exnessPosition) Order {
	out := Order{ID: o.OrderID, Symbol: o.Instrument, Side: o.Direction, Type: o.OrderType, Amount: o.Volume, Price: o.Price, Status: o.State, Time: firstNonEmpty(o.UpdateTime, o.CreateTime)}
	if o.StopLossPrice != nil {
		out.StopLoss = *o.StopLossPrice
	}
	if o.TakeProfitPrice != nil {
		out.TakeProfit = *o.TakeProfitPrice
	}
	if o.OrderType == "sltp" {
		out.Type, out.Algo, out.ReduceOnly = "tpsl", true, true
		out.PositionSide = exnessSide(positions[o.PositionID].Direction)
	}
	if o.State == "filled" {
		out.Filled, out.AvgPrice = o.Volume, o.Price
	}
	return out
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

type exnessDeal struct {
	Type       string `json:"type"`
	OrderID    string `json:"order_id"`
	PositionID string `json:"position_id"`
	Direction  string `json:"direction"`
	Instrument string `json:"instrument"`
	Price      string `json:"price"`
	Volume     string `json:"volume"`
	Profit     struct {
		Amount string `json:"amount"`
	} `json:"profit"`
}

// exnessHistory is the last week's closed orders. What one made comes from
// the deal that closed its position: a lot is worth another amount on every
// instrument, and gains in its quote currency.
func (c *Client) exnessHistory(ctx context.Context, symbol string) ([]Order, error) {
	var orders []struct {
		Order exnessOrder `json:"order"`
	}
	if err := c.exnessHistoryPage(ctx, "/orders", symbol, &orders); err != nil {
		return nil, err
	}
	var deals []struct {
		Deal exnessDeal `json:"deal"`
	}
	if err := c.exnessHistoryPage(ctx, "/deals", symbol, &deals); err != nil {
		return nil, err
	}
	opened, closed := map[string]string{}, map[string]exnessDeal{}
	for _, it := range deals {
		switch d := it.Deal; d.Type {
		case "open":
			opened[d.PositionID] = d.Price
		case "close":
			closed[d.OrderID] = d
		}
	}
	out := []Order{}
	for _, it := range orders {
		o := exnessOrderOf(it.Order, nil)
		if d, ok := closed[o.ID]; ok {
			o.Symbol, o.Side = cmp.Or(o.Symbol, d.Instrument), cmp.Or(o.Side, d.Direction)
			o.Amount, o.Filled, o.AvgPrice = cmp.Or(o.Amount, d.Volume), d.Volume, d.Price
			o.PnL, o.EntryPrice = d.Profit.Amount, opened[d.PositionID]
		}
		out = append(out, o)
	}
	return out, nil
}

// exnessHistoryPage reads the last week's items of the history at path.
func (c *Client) exnessHistoryPage(ctx context.Context, path, symbol string, items any) error {
	api := c.exness()
	// Exness's history endpoint requires a UTC RFC 3339 "Z" suffix; "+00:00"
	// is rejected with REQUEST_INVALID_TIME_RANGE (3004).
	q := url.Values{"from": {c.now().Add(-7 * 24 * time.Hour).UTC().Format("2006-01-02T15:04:05Z")}, "limit": {"200"}}
	if symbol != "" {
		q.Set("instrument", symbol)
	}
	body, err := api.Do(ctx, "GET", api.Account("/v1/history", path+"?"+q.Encode()), nil, "")
	if err != nil {
		return err
	}
	var got struct {
		Items json.RawMessage `json:"items"`
	}
	if json.Unmarshal(body, &got) != nil || len(got.Items) > 0 && json.Unmarshal(got.Items, items) != nil {
		return errors.New(lang.T("Exness 返回的历史订单无法解析"))
	}
	return nil
}

// exnessWrite sends a write with idem as its idempotency key, then follows
// its operation until it is done, exnessWait passes or Exness throttles: a
// rejection comes back as its public error, a write that may have reached
// Exness without an answer as UnknownOutcome.
func (c *Client) exnessWrite(ctx context.Context, method, path string, body any, idem string) (string, error) {
	api := c.exness()
	api.Urgent = true
	defer c.exnessReads().writes.Add(1)
	raw, err := api.Do(ctx, method, path, body, idem)
	if err != nil {
		var apiErr *exness.Error
		if errors.As(err, &apiErr) || ctx.Err() == nil && !isNetworkError(err) {
			return "", err
		}
		return "", &UnknownOutcome{ClientID: idem}
	}
	var ack struct {
		OperationID string `json:"operation_id"`
		Status      string `json:"status"`
	}
	if json.Unmarshal(raw, &ack) != nil || ack.OperationID == "" {
		return "pending", nil // accepted, its outcome shows in the next refresh
	}
	deadline := c.now().Add(exnessWait)
	for {
		body, err := api.Do(ctx, "GET", api.Account("/v1/trading", "/operations/"+url.PathEscape(ack.OperationID)), nil, "")
		if err == nil {
			var op struct {
				Status       string `json:"status"`
				ErrorCode    int    `json:"error_code"`
				ErrorMessage string `json:"error_message"`
				Description  string `json:"description"`
			}
			if json.Unmarshal(body, &op) == nil {
				switch op.Status {
				case "confirmed":
					return "confirmed", nil
				case "rejected", "failed":
					return "", &exness.Error{Code: op.ErrorCode, Name: op.ErrorMessage, Description: op.Description}
				}
			}
		}
		apiErr := (*exness.Error)(nil)
		throttled := errors.As(err, &apiErr) && !apiErr.RetryAt.IsZero()
		if throttled || !c.now().Before(deadline) {
			return "pending", nil
		}
		select {
		case <-ctx.Done():
			return "pending", nil
		case <-time.After(exnessPoll):
		}
	}
}

func isNetworkError(err error) bool {
	var u *url.Error
	return errors.As(err, &u)
}

func (c *Client) exnessPlace(ctx context.Context, r OrderRequest) (Order, error) {
	api := c.exness()
	body := map[string]any{"instrument": r.Symbol, "side": r.Side, "volume": r.Amount}
	if r.stopLoss != "" {
		body["stop_loss_price"] = r.stopLoss
	}
	if r.takeProfit != "" {
		body["take_profit_price"] = r.takeProfit
	}
	path := api.Account("/v1/trading", "/positions")
	if r.Type != "market" {
		body["type"], body["price"] = r.Type, r.Price
		path = api.Account("/v1/trading", "/orders")
	}
	status, err := c.exnessWrite(ctx, "POST", path, body, r.ClientID)
	if err != nil {
		return Order{}, err
	}
	return Order{ClientID: r.ClientID, Symbol: r.Symbol, Side: r.Side, Type: r.Type, Amount: r.Amount, Price: r.Price, Status: status, StopLoss: r.stopLoss, TakeProfit: r.takeProfit}, nil
}

func (c *Client) exnessCancel(ctx context.Context, o Order) error {
	if o.ID == "" {
		return errors.New(lang.T("撤销 Exness 订单需要订单号"))
	}
	api := c.exness()
	_, err := c.exnessWrite(ctx, "DELETE", api.Account("/v1/trading", "/orders/"+url.PathEscape(o.ID)), nil, exness.IdempotencyKey())
	return err
}

// exnessFind is the open position p names: by its ID, else the one of its
// market and side. An order waits on it, so it is read anew, throttled or not.
func (c *Client) exnessFind(ctx context.Context, p Position) (Position, exnessSnapshot, error) {
	api := c.exness()
	api.Urgent = true
	s, err := readExnessSnapshot(ctx, api)
	if err != nil {
		return Position{}, s, err
	}
	for _, q := range exnessOpenPositions(s, "") {
		if p.ID != "" && q.ID == p.ID || p.ID == "" && q.Symbol == p.Symbol && q.Side == p.Side {
			return q, s, nil
		}
	}
	return Position{}, s, errors.New("Position is no longer open; refresh the account")
}

// exnessClose closes p, partly when its amount is less than the position's.
func (c *Client) exnessClose(ctx context.Context, p Position) (Order, error) {
	open, _, err := c.exnessFind(ctx, p)
	if err != nil {
		return Order{}, err
	}
	path := "/positions/" + url.PathEscape(open.ID)
	amount := open.Amount
	if positive(p.Amount) && compare(p.Amount, open.Amount) < 0 {
		amount = p.Amount
		path += "?" + url.Values{"volume": {p.Amount}}.Encode()
	}
	api := c.exness()
	status, err := c.exnessWrite(ctx, "DELETE", api.Account("/v1/trading", path), nil, exness.IdempotencyKey())
	if err != nil {
		return Order{}, err
	}
	return Order{Symbol: open.Symbol, Side: closeSide(open), Type: "market", Amount: amount, Status: status, ReduceOnly: true, PositionSide: open.PositionSide}, nil
}

// exnessProtect sets p's stop loss and take profit: the position's sltp
// order changed in place when it has one, else a new one.
func (c *Client) exnessProtect(ctx context.Context, p Position, stopLoss, takeProfit string) ([]Order, error) {
	if stopLoss == "" && takeProfit == "" {
		return nil, errors.New("Enter a stop loss or take profit")
	}
	for _, v := range []string{stopLoss, takeProfit} {
		if v != "" && !positive(v) {
			return nil, errors.New("Trigger prices must be positive decimals")
		}
	}
	open, s, err := c.exnessFind(ctx, p)
	if err != nil {
		return nil, err
	}
	api := c.exness()
	body := map[string]any{}
	if stopLoss != "" {
		body["stop_loss_price"] = stopLoss
	}
	if takeProfit != "" {
		body["take_profit_price"] = takeProfit
	}
	method, path := "POST", api.Account("/v1/trading", "/orders")
	id := ""
	for _, o := range s.Orders {
		if o.OrderType == "sltp" && o.PositionID == open.ID && o.State != "cancelled" && o.State != "rejected" && o.State != "filled" {
			id = o.OrderID
			method, path = "PATCH", api.Account("/v1/trading", "/orders/"+url.PathEscape(id))
		}
	}
	if method == "POST" {
		body["type"], body["position_id"] = "sltp", open.ID
	}
	status, err := c.exnessWrite(ctx, method, path, body, exness.IdempotencyKey())
	if err != nil {
		return nil, err
	}
	return []Order{{ID: id, Symbol: open.Symbol, Side: closeSide(open), Type: "tpsl", Amount: open.Amount, Status: status, StopLoss: stopLoss, TakeProfit: takeProfit, Algo: true, ReduceOnly: true, PositionSide: open.PositionSide}}, nil
}

func (c *Client) exnessLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	acct, err := c.exnessAccount(ctx, 10*time.Second) // the strategies ask with every poll
	if err != nil {
		return nil, err
	}
	lev := acct.Settings.Leverage
	if _, after, ok := strings.Cut(lev, ":"); ok { // "1:2000"
		lev = after
	}
	return appendLeverage(nil, cmp.Or(symbol, "*"), "cross", "net", lev), nil
}
