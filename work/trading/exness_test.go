package trading

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"candle/exness"
	"candle/exness/exnesstest"
	"candle/secret"
)

const exnessSnapshotJSON = `{
 "orders": [
  {"order_id":"1001","order_type":"limit","state":"placed","direction":"buy","instrument":"XAUUSD","price":"2300.00","volume":"0.10","create_time":"2026-12-14T11:46:30+00:00"},
  {"order_id":"1002","order_type":"sltp","state":"placed","position_id":"2001","stop_loss_price":"2290.00","take_profit_price":null,"create_time":"2026-12-14T11:46:30+00:00"}
 ],
 "positions": [
  {"position_id":"2001","direction":"buy","instrument":"XAUUSD","initial_volume":"0.30","volume":"0.30","open_price":"2310.50","state":"open","create_time":"2026-12-14T11:46:30+00:00"},
  {"position_id":"2002","direction":"sell","instrument":"EURUSD","volume":"1.00","open_price":"1.08000","state":"open","create_time":"2026-12-14T11:46:30+00:00"}
 ],
 "account_state": {"balance":"10000.00","equity":"10125.40","used_margin":"700.00"}
}`

func exnessClient(t *testing.T) (*exnesstest.Server, *Client) {
	t.Helper()
	srv := exnesstest.New(t)
	creds := srv.Creds()
	c, err := NewClient(Config{Exchange: Exness, Market: Perpetual, Gateway: creds.Gateway, AccountID: creds.AccountID, APIKey: creds.APIKey, Secret: creds.Secret}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	srv.Routes["GET /v1/trading/accounts/123456/snapshot"] = func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(exnessSnapshotJSON))
	}
	srv.Routes["GET /v1/configuration/accounts/123456/account"] = exnesstest.JSON(200, map[string]any{"account_id": "123456",
		"settings": map[string]any{"currency": "USD", "leverage": "1:500", "account_status": "active", "trade_mode": "enabled", "execution_mode": "market"}})
	return srv, c
}

// ack answers a write with HTTP 202 and the operation it became; status
// tells how that operation ends.
func ack(srv *exnesstest.Server, route, op string, status map[string]any) {
	srv.Routes[route] = exnesstest.JSON(202, map[string]any{"operation_id": op, "status": "accepted"})
	srv.Routes["GET /v1/trading/accounts/123456/operations/"+op] = exnesstest.JSON(200, status)
}

// The account reads as its equity, free and used margin and balance; the
// positions with their own IDs; the pending and sltp orders, an sltp order
// taking its market and closing side from its position.
func TestExnessAccountReads(t *testing.T) {
	_, c := exnessClient(t)
	ctx := context.Background()
	bal, err := c.Balances(ctx)
	if err != nil || len(bal) != 2 || bal[0] != (Balance{Asset: "USD", Total: "10125.40", Free: "9425.40", Locked: "700.00"}) || bal[1].Total != "10000.00" {
		t.Fatalf("balances %+v, %v", bal, err)
	}
	ps, err := c.Positions(ctx, "XAUUSD")
	if err != nil || len(ps) != 1 || ps[0] != (Position{ID: "2001", Symbol: "XAUUSD", Side: "long", Amount: "0.30", EntryPrice: "2310.50", MarginMode: "cross", PositionSide: "long"}) {
		t.Fatalf("positions %+v, %v", ps, err)
	}
	orders, err := c.Orders(ctx, "XAUUSD", false)
	if err != nil || len(orders) != 2 {
		t.Fatalf("orders %+v, %v", orders, err)
	}
	if o := orders[0]; o.ID != "1001" || o.Type != "limit" || o.Price != "2300.00" || o.Amount != "0.10" || o.Algo {
		t.Fatalf("limit order %+v", o)
	}
	if o := orders[1]; o.ID != "1002" || o.Type != "tpsl" || !o.Algo || o.Side != "sell" || o.StopLoss != "2290.00" || o.TakeProfit != "" || o.Symbol != "XAUUSD" || o.PositionSide != "long" {
		t.Fatalf("sltp order %+v", o)
	}
	if mode, _ := c.PositionMode(ctx); mode != "hedge" {
		t.Fatalf("position mode %q", mode)
	}
	if lev, err := c.AccountLeverages(ctx, "XAUUSD"); err != nil || len(lev) != 1 || lev[0].Value != 500 {
		t.Fatalf("leverage %+v, %v", lev, err)
	}
}

// A market entry opens a position with its SL/TP, sent with the order's
// client ID as its idempotency key; the 202 ACK is followed to its
// operation's confirmed status. A limit and a stop order go to orders.
func TestExnessEntriesAndPendingOrders(t *testing.T) {
	srv, c := exnessClient(t)
	ack(srv, "POST /v1/trading/accounts/123456/positions", "789", map[string]any{"operation_id": "789", "status": "confirmed"})
	ack(srv, "POST /v1/trading/accounts/123456/orders", "790", map[string]any{"operation_id": "790", "status": "confirmed"})
	ctx := context.Background()
	res, err := c.PlaceEntry(ctx, OrderRequest{Symbol: "XAUUSD", Side: "buy", Type: "market", Amount: "0.10", ClientID: "obentry01"}, "2290.5", "2350")
	if err != nil || res.Pending || res.Order.Status != "confirmed" {
		t.Fatalf("entry %+v, %v", res, err)
	}
	for _, kind := range []string{"limit", "stop"} {
		if o, err := c.Place(ctx, OrderRequest{Symbol: "XAUUSD", Side: "sell", Type: kind, Amount: "0.20", Price: "2400.10"}); err != nil || o.Status != "confirmed" || o.ClientID == "" {
			t.Fatalf("%s order %+v, %v", kind, o, err)
		}
	}
	reqs := srv.Requests()
	var bodies []map[string]any
	var idems []string
	for _, r := range reqs {
		if r.Method == "POST" {
			var b map[string]any
			json.Unmarshal(r.Body, &b)
			bodies, idems = append(bodies, b), append(idems, r.Idem)
		}
	}
	if len(bodies) != 3 {
		t.Fatalf("writes %+v", reqs)
	}
	if b := bodies[0]; b["instrument"] != "XAUUSD" || b["side"] != "buy" || b["volume"] != "0.10" || b["stop_loss_price"] != "2290.5" || b["take_profit_price"] != "2350" || b["type"] != nil || idems[0] != "obentry01" {
		t.Fatalf("open position %v with key %q", b, idems[0])
	}
	if b := bodies[1]; b["type"] != "limit" || b["price"] != "2400.10" || b["volume"] != "0.20" {
		t.Fatalf("limit order %v", b)
	}
	if bodies[2]["type"] != "stop" || idems[1] == "" || idems[1] == idems[2] {
		t.Fatalf("stop order %v, keys %v", bodies[2], idems)
	}
}

// Cancel deletes the order; Close deletes the position by its ID, with the
// volume when it is a partial close; Protect changes the position's sltp
// order in place, or makes one for a position without.
func TestExnessCancelCloseProtect(t *testing.T) {
	srv, c := exnessClient(t)
	ok := map[string]any{"status": "confirmed"}
	ack(srv, "DELETE /v1/trading/accounts/123456/orders/1001", "1", ok)
	ack(srv, "DELETE /v1/trading/accounts/123456/positions/2001", "2", ok)
	ack(srv, "PATCH /v1/trading/accounts/123456/orders/1002", "3", ok)
	ack(srv, "POST /v1/trading/accounts/123456/orders", "4", ok)
	ctx := context.Background()
	if err := c.Cancel(ctx, Order{ID: "1001", Symbol: "XAUUSD"}); err != nil {
		t.Fatal(err)
	}
	o, err := c.Close(ctx, Position{ID: "2001", Symbol: "XAUUSD", Side: "long", Amount: "0.10"})
	if err != nil || o.Side != "sell" || o.Amount != "0.10" {
		t.Fatalf("close %+v, %v", o, err)
	}
	if _, err := c.Protect(ctx, Position{ID: "2001", Symbol: "XAUUSD", Side: "long"}, "2295", "2360"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Protect(ctx, Position{Symbol: "EURUSD", Side: "short"}, "1.09", ""); err != nil {
		t.Fatal(err)
	}
	var got []string
	var bodies []string
	for _, r := range srv.Requests() {
		if r.Method != "GET" {
			got = append(got, r.Method+" "+r.Path+"?"+r.Query)
			bodies = append(bodies, string(r.Body))
		}
	}
	want := []string{
		"DELETE /v1/trading/accounts/123456/orders/1001?",
		"DELETE /v1/trading/accounts/123456/positions/2001?volume=0.10",
		"PATCH /v1/trading/accounts/123456/orders/1002?",
		"POST /v1/trading/accounts/123456/orders?",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("writes\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if bodies[2] != `{"stop_loss_price":"2295","take_profit_price":"2360"}` || !strings.Contains(bodies[3], `"position_id":"2002"`) || !strings.Contains(bodies[3], `"type":"sltp"`) {
		t.Fatalf("sltp bodies %v", bodies[2:])
	}
}

// A write refused before its ACK, and one rejected after it, both come back
// as Exness's public error, saying what it means.
func TestExnessErrors(t *testing.T) {
	srv, c := exnessClient(t)
	srv.Routes["POST /v1/trading/accounts/123456/positions"] = exnesstest.JSON(429, map[string]any{"code": 3015, "error_message": "REQUEST_RATE_LIMIT"})
	ack(srv, "POST /v1/trading/accounts/123456/orders", "791", map[string]any{"operation_id": "791", "status": "rejected", "error_code": 5005, "error_message": "TRADING_RULE_INVALID_PRICE_LEVELS"})
	ctx := context.Background()
	_, err := c.Place(ctx, OrderRequest{Symbol: "XAUUSD", Side: "buy", Type: "market", Amount: "0.1"})
	var e *exness.Error
	if !errors.As(err, &e) || e.Code != 3015 || e.Status != 429 || !strings.Contains(err.Error(), "请求太频繁") {
		t.Fatalf("synchronous error %v", err)
	}
	_, err = c.Place(ctx, OrderRequest{Symbol: "XAUUSD", Side: "buy", Type: "limit", Amount: "0.1", Price: "1"})
	if !errors.As(err, &e) || e.Code != 5005 || !strings.Contains(err.Error(), "离现价太近") {
		t.Fatalf("asynchronous rejection %v", err)
	}
	bad := Config{Exchange: Exness, Market: Perpetual, Gateway: "https://gw.example", AccountID: "12a", APIKey: "k", Secret: strings.Repeat("0", 128)}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "账户 ID") {
		t.Fatalf("bad account ID: %v", err)
	}
}

// The account's Gateway and number stay in accounts.json, its API key and
// signing key in the credential store, never in the file.
func TestExnessCredentialsInVault(t *testing.T) {
	srv := exnesstest.New(t)
	creds := srv.Creds()
	file := filepath.Join(t.TempDir(), "trading", "accounts.json")
	vault := secret.NewMemory()
	cfg := Config{ID: "account-exness", Exchange: Exness, Market: Perpetual, Gateway: creds.Gateway, AccountID: creds.AccountID, APIKey: creds.APIKey, Secret: creds.Secret}
	if err := SaveConfigs(file, []Config{cfg}, vault); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), creds.Secret) || strings.Contains(string(data), creds.APIKey) || !strings.Contains(string(data), creds.Gateway) || !strings.Contains(string(data), `"AccountID": "123456"`) {
		t.Fatalf("accounts.json:\n%s", data)
	}
	got, err := LoadConfigs(file, vault)
	if err != nil || len(got) != 1 || got[0] != cfg {
		t.Fatalf("loaded %+v, %v", got, err)
	}
}

// Exness's history endpoint rejects "+00:00" with REQUEST_INVALID_TIME_RANGE
// (3004) and accepts only a UTC RFC 3339 "Z" timestamp.
func TestExnessHistoryUsesUTCZ(t *testing.T) {
	srv, c := exnessClient(t)
	srv.Routes["GET /v1/history/accounts/123456/orders"] = exnesstest.JSON(200, map[string]any{"items": []any{}})
	srv.Routes["GET /v1/history/accounts/123456/deals"] = exnesstest.JSON(200, map[string]any{"items": []any{}})
	orders, err := c.Orders(context.Background(), "XAUUSD", true)
	if err != nil || len(orders) != 0 {
		t.Fatalf("history orders %+v, %v", orders, err)
	}
	var query string
	for _, r := range srv.Requests() {
		if r.Method == "GET" && strings.HasPrefix(r.Path, "/v1/history/accounts/123456/orders") {
			query = r.Query
		}
	}
	if !strings.Contains(query, "from=") || !strings.Contains(query, "Z&") || strings.Contains(query, "%2B00%3A00") {
		t.Fatalf("history query %q must use a UTC Z timestamp", query)
	}
}

// The order history asks from a UTC time ending in Z, as Exness's examples
// have it, and each order that closed a position has what it made, in the
// account's currency, and the price the position opened at. A stop's order
// has neither market nor volume of its own: its deal has them.
func TestExnessHistoryHasProfits(t *testing.T) {
	srv, c := exnessClient(t)
	srv.Routes["GET /v1/history/accounts/123456/orders"] = exnesstest.JSON(200, map[string]any{"items": []any{
		map[string]any{"order": map[string]any{"order_id": "1", "order_type": "market", "state": "filled", "direction": "buy", "instrument": "USDJPY", "price": "150.000", "volume": "1", "create_time": "2026-12-20T10:00:00+00:00"}},
		map[string]any{"order": map[string]any{"order_id": "2", "order_type": "market", "state": "filled", "direction": "sell", "instrument": "USDJPY", "price": "150.300", "volume": "1", "create_time": "2026-12-20T11:00:00+00:00"}},
		map[string]any{"order": map[string]any{"order_id": "3", "order_type": "sltp", "state": "filled", "create_time": "2026-12-20T12:00:00+00:00"}},
	}})
	srv.Routes["GET /v1/history/accounts/123456/deals"] = exnesstest.JSON(200, map[string]any{"items": []any{
		map[string]any{"deal": map[string]any{"deal_id": "11", "type": "open", "order_id": "1", "position_id": "7", "direction": "buy", "instrument": "USDJPY", "price": "150.000", "volume": "1", "profit": map[string]any{"amount": "0", "currency": "USD"}}},
		map[string]any{"deal": map[string]any{"deal_id": "12", "type": "close", "order_id": "2", "position_id": "7", "direction": "sell", "instrument": "USDJPY", "price": "150.300", "volume": "1", "profit": map[string]any{"amount": "199.60", "currency": "USD"}}},
		map[string]any{"deal": map[string]any{"deal_id": "13", "type": "close", "order_id": "3", "position_id": "8", "direction": "buy", "instrument": "XAUUSD", "price": "2400", "volume": "0.10", "profit": map[string]any{"amount": "-50.00", "currency": "USD"}}},
		map[string]any{"deal": map[string]any{"deal_id": "14", "type": "balance", "profit": map[string]any{"amount": "1000", "currency": "USD"}}},
	}})
	got, err := c.Orders(context.Background(), "", true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	if o := got[0]; o.PnL != "" {
		t.Errorf("the opening order made %q", o.PnL)
	}
	if o := got[1]; o.PnL != "199.60" || o.EntryPrice != "150.000" {
		t.Errorf("the closing order %+v", o)
	}
	if o := got[2]; o.PnL != "-50.00" || o.Symbol != "XAUUSD" || o.Side != "buy" || o.Filled != "0.10" || o.AvgPrice != "2400" || o.EntryPrice != "" {
		t.Errorf("the stop's order %+v", o)
	}
	for _, r := range srv.Requests() {
		q, _ := url.ParseQuery(r.Query)
		if at, err := time.Parse("2006-01-02T15:04:05Z", q.Get("from")); err != nil || at.IsZero() {
			t.Errorf("%s from %q", r.Path, q.Get("from"))
		}
	}
}

// The live bar and the strategies poll one account at once, each with its own
// Client: a round of polls is one request, and an order outdates what it read.
// Once Cloudflare answers 429 (error 1015), polls send nothing until the time
// it asked for, while a close still goes out; then they read again (#286).
func TestExnessPollsShareReadsAndRestWhenThrottled(t *testing.T) {
	srv, bar := exnessClient(t)
	strategies, err := NewClient(bar.cfg, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	var clock atomic.Int64
	clock.Store(time.Now().UnixMilli())
	now := func() time.Time { return time.UnixMilli(clock.Load()) }
	bar.now, strategies.now = now, now
	var throttled atomic.Bool
	answer := srv.Routes["GET /v1/trading/accounts/123456/snapshot"]
	srv.Routes["GET /v1/trading/accounts/123456/snapshot"] = func(w http.ResponseWriter, r *http.Request) {
		if throttled.Load() {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
			w.Write([]byte("<html>error code: 1015</html>"))
			return
		}
		answer(w, r)
	}
	ack(srv, "DELETE /v1/trading/accounts/123456/positions/2001", "5", map[string]any{"status": "confirmed"})

	ctx := context.Background()
	// round is the requests sent by both polls, 2s after the round before.
	round := func() (sent int, failed error) {
		clock.Add(2000)
		before := len(srv.Requests())
		var wg sync.WaitGroup
		var errs [2]error
		for i, c := range []*Client{bar, strategies} {
			wg.Go(func() {
				_, be := c.Balances(ctx)
				_, pe := c.Positions(ctx, "")
				_, oe := c.Orders(ctx, "XAUUSD", false)
				errs[i] = errors.Join(be, pe, oe)
			})
		}
		wg.Wait()
		return len(srv.Requests()) - before, errors.Join(errs[:]...)
	}
	if n, err := round(); n != 2 || err != nil {
		t.Fatalf("the first round sent %d requests, want the account and its snapshot; %v", n, err)
	}
	if n, err := round(); n != 1 || err != nil {
		t.Fatalf("a round sent %d requests, want one snapshot; %v", n, err)
	}
	if _, err := bar.Close(ctx, Position{ID: "2001", Symbol: "XAUUSD", Side: "long", Amount: "0.30"}); err != nil {
		t.Fatal(err)
	}
	before := len(srv.Requests())
	if _, err := bar.Positions(ctx, ""); err != nil || len(srv.Requests()) != before+1 {
		t.Fatalf("the positions after an order came from before it; %v", err)
	}

	throttled.Store(true)
	until := now().Add(2*time.Second + 120*time.Second)
	n, err := round()
	var e *exness.Error
	if n != 1 || !errors.As(err, &e) || !e.RetryAt.Equal(until) || strings.Contains(err.Error(), "<html>") {
		t.Fatalf("throttled: %d requests, %v", n, err)
	}
	for range 30 {
		if n, err := round(); n != 0 || err == nil {
			t.Fatalf("a round during the throttle sent %d requests; %v", n, err)
		}
	}
	throttled.Store(false)
	if _, err := bar.Close(ctx, Position{ID: "2001", Symbol: "XAUUSD", Side: "long", Amount: "0.30"}); err != nil {
		t.Fatalf("a close during the throttle: %v", err)
	}
	clock.Store(until.UnixMilli())
	if n, err := round(); n != 1 || err != nil {
		t.Fatalf("after the throttle: %d requests, %v", n, err)
	}
}
