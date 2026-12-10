package trading

// Coinbase Advanced Trade adapter (spot). Authentication is an ES256 JWT
// built from the API key name (APIKey) and a PEM EC private key (Secret).
// Coinbase Advanced does not offer the exchange-hosted hedge/perpetual
// semantics OpenBar uses for futures, so perpetual accounts are rejected in
// Config.Validate rather than silently downgraded.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type coinbaseAmount struct {
	Value string `json:"value"`
}

type coinbaseAccount struct {
	UUID             string         `json:"uuid"`
	Name             string         `json:"name"`
	Currency         string         `json:"currency"`
	AvailableBalance coinbaseAmount `json:"available_balance"`
	Hold             coinbaseAmount `json:"hold"`
}

type coinbaseOrder struct {
	OrderID       string         `json:"order_id"`
	ClientOrderID string         `json:"client_order_id"`
	ProductID     string         `json:"product_id"`
	Side          string         `json:"side"`
	OrderType     string         `json:"order_type"`
	OrderAmount   coinbaseAmount `json:"order_amount"`
	OrderPrice    coinbaseAmount `json:"order_price"`
	FilledValue   coinbaseAmount `json:"filled_value"`
	TotalFees     coinbaseAmount `json:"total_fees"`
	Status        string         `json:"status"`
	CreatedAt     string         `json:"created_time"`
	AverageFill   coinbaseAmount `json:"average_filled_price"`
}

func cbB64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func coinbaseJWT(cfg Config, method, host, path string, now time.Time) (string, error) {
	der, _ := pemDecodeBlock([]byte(cfg.Secret))
	if der == nil {
		return "", errors.New("Coinbase private key must be a PEM EC key")
	}
	key, e := parseECKey(der)
	if e != nil {
		return "", e
	}
	header := map[string]string{"alg": "ES256", "kid": cfg.APIKey, "typ": "JWT"}
	// Coinbase's uri claim is "<METHOD> <host+path>" with no scheme and no
	// query string. Both the "https://" prefix and a trailing "?..." make the
	// token fail verification on every Advanced Trade request.
	uri := method + " " + strings.TrimPrefix(host, "https://") + path
	// This adapter authenticates with an API key name + PEM EC (P-256) key,
	// i.e. Coinbase's Cloud/Advanced key, whose JWT uses iss=coinbase-cloud
	// and aud=retail_rest_api_proxy. The cdp/cdp_service pair belongs to the
	// separate EdDSA CDP keys and is rejected for this credential type.
	nowUnix := now.Unix()
	payload := map[string]any{
		"sub": cfg.APIKey, "iss": "coinbase-cloud", "nbf": now.Add(-30 * time.Second).Unix(),
		"exp": now.Add(2 * time.Minute).Unix(), "iat": nowUnix,
		"aud": "retail_rest_api_proxy", "uri": uri,
	}
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(payload)
	unsigned := cbB64(h) + "." + cbB64(p)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, e := ecdsa.Sign(rand.Reader, key, digest[:])
	if e != nil {
		return "", e
	}
	sig := make([]byte, 64)
	copy(sig[:32], r.FillBytes(make([]byte, 32)))
	copy(sig[32:], s.FillBytes(make([]byte, 32)))
	return unsigned + "." + cbB64(sig), nil
}

func (c *Client) coinbaseRequest(ctx context.Context, method, path string, q url.Values, body any) (any, error) {
	q = cloneValues(q)
	var raw []byte
	if body != nil {
		var e error
		raw, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
	}
	u := c.host + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	r, e := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(raw))
	if e != nil {
		return nil, errors.New("Could not construct Coinbase request")
	}
	token, e := coinbaseJWT(c.cfg, method, c.host, path, c.now())
	if e != nil {
		return nil, e
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		if method != "GET" {
			return nil, &UnknownOutcome{ClientID: ""}
		}
		return nil, fmt.Errorf("Coinbase request failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(b) > 8*1024*1024 {
		return nil, errors.New("Invalid Coinbase response")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out map[string]any
	if d.Decode(&out) != nil {
		return nil, &APIError{Exchange: Coinbase, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(b))}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || str(out, "message") != "" && out["data"] == nil {
		return nil, &APIError{Exchange: Coinbase, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(firstText(out, "message", "error"))}
	}
	return out, nil
}

func cbOrder(o coinbaseOrder) Order {
	return Order{
		ID: o.OrderID, ClientID: o.ClientOrderID, Symbol: o.ProductID,
		Side: strings.ToLower(o.Side), Type: strings.ToLower(o.OrderType),
		Amount: o.OrderAmount.Value, Price: o.OrderPrice.Value, Filled: o.FilledValue.Value,
		Status: strings.ToLower(o.Status), AvgPrice: o.AverageFill.Value, Time: o.CreatedAt,
	}
}

func (c *Client) coinbaseBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.coinbaseRequest(ctx, "GET", "/api/v3/brokerage/accounts", nil, nil)
	if e != nil {
		return nil, e
	}
	m, _ := v.(map[string]any)
	rs, e := queryRows(m["accounts"])
	if e != nil {
		return nil, e
	}
	out := make([]Balance, 0, len(rs))
	for _, r := range rs {
		free := str(obj(r["available_balance"]), "value")
		locked := str(obj(r["hold"]), "value")
		asset := str(r, "currency")
		if asset == "" || !number(free) || !number(locked) {
			return nil, errors.New("Invalid Coinbase balance row")
		}
		out = append(out, Balance{Asset: asset, Free: free, Locked: locked, Total: add(free, locked)})
	}
	return out, nil
}

func (c *Client) coinbaseOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	q := values("symbol", symbol)
	path := "/api/v3/brokerage/orders/historical/batch"
	if !history {
		path = "/api/v3/brokerage/orders/active"
	}
	v, e := c.coinbaseRequest(ctx, "GET", path, q, nil)
	if e != nil {
		return nil, e
	}
	m, _ := v.(map[string]any)
	rs, e := queryRows(m["orders"])
	if e != nil {
		return nil, e
	}
	var out []Order
	for _, r := range rs {
		if str(r, "order_id") == "" {
			continue
		}
		var o coinbaseOrder
		b, _ := json.Marshal(r)
		_ = json.Unmarshal(b, &o)
		out = append(out, cbOrder(o))
	}
	return out, nil
}

func (c *Client) coinbasePlace(ctx context.Context, r OrderRequest) (Order, error) {
	cfg := map[string]any{"product_id": r.Symbol, "side": strings.ToUpper(r.Side), "client_order_id": r.ClientID}
	if r.Type == "market" {
		if r.QuantityUnit == "quote" {
			cfg["order_configuration"] = map[string]any{"market_market_ioc": map[string]any{"quote_size": r.Amount}}
		} else {
			cfg["order_configuration"] = map[string]any{"market_market_ioc": map[string]any{"base_size": r.Amount}}
		}
	} else {
		cfg["order_configuration"] = map[string]any{"limit_limit_gtc": map[string]any{"base_size": r.Amount, "limit_price": r.Price, "post_only": false}}
	}
	body := map[string]any{"client_order_id": r.ClientID, "product_id": r.Symbol, "side": strings.ToUpper(r.Side), "order_configuration": cfg["order_configuration"]}
	v, e := c.coinbaseRequest(ctx, "POST", "/api/v3/brokerage/orders", nil, body)
	if e != nil {
		return Order{}, e
	}
	m, _ := v.(map[string]any)
	if !successBool(m["success"]) {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	return completeOrder(Order{ID: str(obj(m["order"]), "order_id"), ClientID: r.ClientID}, r), nil
}

func successBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return b == "true"
	}
	return false
}

func (c *Client) coinbaseCancel(ctx context.Context, o Order) error {
	ids := []string{}
	if o.ID != "" {
		ids = append(ids, o.ID)
	}
	body := map[string]any{"order_ids": ids}
	_, e := c.coinbaseRequest(ctx, "POST", "/api/v3/brokerage/orders/batch_cancel", nil, body)
	return e
}

func (c *Client) coinbasePositions(ctx context.Context, symbol string) ([]Position, error) {
	return []Position{}, nil
}

func (c *Client) coinbaseLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	return nil, nil
}

func (c *Client) coinbaseProtect(ctx context.Context, p Position, stopLoss, takeProfit, id string) (Order, error) {
	return Order{}, errors.New("Coinbase exchange-hosted stop loss and take profit are not available in this adapter")
}
