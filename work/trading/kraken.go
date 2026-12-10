package trading

// Kraken Pro spot adapter. Private requests are POST form calls signed with
// HMAC-SHA512 over nonce + path + SHA256(body), using the base64-decoded API
// secret. Kraken's futures API has a different credential and position model,
// so perpetual accounts are rejected in Config.Validate.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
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

type krakenAmount struct {
	Value string `json:"value"`
}

func (c *Client) krakenRequest(ctx context.Context, path string, q url.Values) (any, error) {
	q = cloneValues(q)
	nonce := strconv.FormatInt(c.now().UnixNano(), 10)
	q.Set("nonce", nonce)
	body := q.Encode()
	secret, e := base64.StdEncoding.DecodeString(strings.TrimSpace(c.cfg.Secret))
	if e != nil {
		return nil, errors.New("Kraken API secret must be base64")
	}
	// Kraken signs SHA256(nonce + POST body); the URI path is only prepended
	// at the HMAC-SHA512 stage. Including path in the SHA256 preimage (as was
	// done here) produces a signature Kraken rejects for every private call.
	sha := sha256.Sum256([]byte(nonce + body))
	h := hmac.New(sha512.New, secret)
	_, _ = h.Write(append([]byte(path), sha[:]...))
	form, e := url.ParseQuery(body)
	if e != nil {
		return nil, e
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.host+path, strings.NewReader(form.Encode()))
	if e != nil {
		return nil, errors.New("Could not construct Kraken request")
	}
	r.Header.Set("API-Key", c.cfg.APIKey)
	r.Header.Set("API-Sign", base64.StdEncoding.EncodeToString(h.Sum(nil)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := c.http.Do(r)
	if e != nil {
		return nil, fmt.Errorf("Kraken request failed: %v", e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(b) > 8*1024*1024 {
		return nil, errors.New("Invalid Kraken response")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out map[string]any
	if d.Decode(&out) != nil {
		return nil, errors.New("Invalid Kraken response JSON")
	}
	if errs, _ := out["error"].([]any); len(errs) > 0 {
		msg := ""
		for _, v := range errs {
			if s, ok := v.(string); ok {
				msg += s + "; "
			}
		}
		if resp.StatusCode >= 500 || strings.Contains(msg, "EGeneral:Invalid arguments") {
			return nil, &UnknownOutcome{ClientID: q.Get("cl_ord_id")}
		}
		return nil, &APIError{Exchange: Kraken, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(msg)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Exchange: Kraken, Code: strconv.Itoa(resp.StatusCode), Message: c.redact(string(b))}
	}
	return out["result"], nil
}

func krakenFree(v any) string {
	if m, ok := v.(map[string]any); ok {
		return firstText(m, "value", "free")
	}
	if s, ok := v.(string); ok {
		return s
	}
	if n, ok := v.(json.Number); ok {
		return string(n)
	}
	return ""
}

func (c *Client) krakenBalances(ctx context.Context) ([]Balance, error) {
	v, e := c.krakenRequest(ctx, "/0/private/Balance", values())
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken balance response")
	}
	out := make([]Balance, 0, len(m))
	for asset, raw := range m {
		free := krakenFree(raw)
		if !number(free) {
			continue
		}
		out = append(out, Balance{Asset: asset, Free: free, Locked: "0", Total: free})
	}
	return out, nil
}

func krakenOrder(r map[string]any) Order {
	status := str(r, "status")
	if status == "" {
		status = str(r, "state")
	}
	o := Order{
		ID: str(r, "id"), ClientID: str(r, "cl_ord_id"), Symbol: str(r, "pair"),
		Side: strings.ToLower(str(r, "side")), Type: strings.ToLower(str(r, "ordertype")),
		Amount: str(r, "vol"), Price: str(r, "price"), Filled: str(r, "vol_exec"),
		AvgPrice: str(r, "avgprice"), Status: status, Time: str(r, "opentm"),
	}
	if o.Symbol == "" {
		o.Symbol = str(r, "symbol")
	}
	if o.Amount == "" {
		o.Amount = str(obj(r["amount"]), "value")
	}
	if o.Price == "" {
		o.Price = str(obj(r["price"]), "value")
	}
	return o
}

func (c *Client) krakenOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	path := "/0/private/OpenOrders"
	if history {
		path = "/0/private/ClosedOrders"
	}
	v, e := c.krakenRequest(ctx, path, values())
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Kraken order response")
	}
	key := "open"
	if history {
		key = "closed"
	}
	orders, e := queryRows(m[key])
	if e != nil {
		// Kraken returns open/closed orders as an object keyed by order ID.
		byID, ok := m[key].(map[string]any)
		if !ok {
			return nil, e
		}
		orders = make([]map[string]any, 0, len(byID))
		for id, raw := range byID {
			row, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if str(row, "id") == "" {
				row["id"] = id
			}
			orders = append(orders, row)
		}
	}
	var out []Order
	for _, r := range orders {
		if symbol != "" && str(r, "pair") != symbol && str(r, "symbol") != symbol {
			continue
		}
		o := krakenOrder(r)
		if o.ID == "" {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

func (c *Client) krakenPlace(ctx context.Context, r OrderRequest) (Order, error) {
	q := values("pair", r.Symbol, "type", r.Side, "ordertype", r.Type, "volume", r.Amount, "cl_ord_id", r.ClientID)
	if r.Type == "limit" {
		q.Set("price", r.Price)
	}
	if r.QuantityUnit == "quote" {
		return Order{}, errors.New("Kraken does not support quote-denominated market buys in this adapter")
	}
	v, e := c.krakenRequest(ctx, "/0/private/AddOrder", q)
	if e != nil {
		return Order{}, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	ids, _ := m["txid"].([]any)
	id := ""
	if len(ids) > 0 {
		id, _ = ids[0].(string)
	}
	if id == "" {
		return Order{}, &UnknownOutcome{ClientID: r.ClientID}
	}
	return completeOrder(Order{ID: id, ClientID: r.ClientID}, r), nil
}

func (c *Client) krakenCancel(ctx context.Context, o Order) error {
	if o.ID == "" {
		return errors.New("Kraken cancel requires an order ID")
	}
	_, e := c.krakenRequest(ctx, "/0/private/CancelOrder", values("txid", o.ID))
	return e
}

func (c *Client) krakenPositions(ctx context.Context, symbol string) ([]Position, error) {
	return []Position{}, nil
}

func (c *Client) krakenLeverages(ctx context.Context, symbol string) ([]LeverageSetting, error) {
	return nil, nil
}

func (c *Client) krakenProtect(ctx context.Context, p Position, stopLoss, takeProfit, id string) (Order, error) {
	return Order{}, errors.New("Kraken exchange-hosted stop loss and take profit are not available in this adapter")
}

var _ = time.Now
