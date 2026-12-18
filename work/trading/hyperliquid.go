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
		// A cancelled/deadline-exceeded context is a timeout, not a malformed
		// venue reply. Keep the real cause so the UI and logs can tell a slow
		// account (e.g. a large userFills page) apart from a bad response.
		if ce := ctx.Err(); ce != nil {
			return nil, fmt.Errorf("Hyperliquid request %s: %w", str(req, "type"), ce)
		}
		return nil, &UnknownOutcome{ClientID: str(req, "type")}
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil {
		// Reading the body fails when the context is cancelled mid-stream,
		// which is the common case for the slow userFills query on a busy
		// account. Report the timeout faithfully instead of mislabelling it.
		if ce := ctx.Err(); ce != nil {
			return nil, fmt.Errorf("Hyperliquid request %s: %w", str(req, "type"), ce)
		}
		return nil, errors.New("Invalid Hyperliquid response")
	}
	if len(raw) > 8*1024*1024 {
		return nil, errors.New("Hyperliquid response too large")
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

// hlInfoWithRetry is for the slow, paginated account queries (open orders and
// userFills). The public rest helper already retries reads three times, but
// Hyperliquid's /info bypasses it via hlInfo. A busy account's userFills can
// return hundreds of kilobytes and take 5-12s per call; a single transient
// timeout previously blanked the whole order-history table with a misleading
// "Invalid Hyperliquid response". Retry only while the caller's context is
// still live and only on transient failures, so a genuinely cancelled or
// deadline-exceeded context is not turned into extra network churn.
func (c *Client) hlInfoWithRetry(ctx context.Context, req map[string]any) (any, error) {
	const attempts = 3
	typ := str(req, "type")
	var last error
	for attempt := 0; attempt < attempts; attempt++ {
		v, e := c.hlInfo(ctx, req)
		if e == nil {
			return v, nil
		}
		last = e
		retry := false
		var uo *UnknownOutcome
		switch {
		case errors.As(e, &uo):
			retry = true
		case errors.Is(e, context.Canceled), errors.Is(e, context.DeadlineExceeded):
			retry = true
		case e.Error() == "Invalid Hyperliquid response", e.Error() == "Invalid Hyperliquid response JSON":
			retry = true
		}
		if !retry || ctx.Err() != nil || attempt+1 == attempts {
			break
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("Hyperliquid request %s: %w", typ, ctx.Err())
		case <-timer.C:
		}
	}
	return nil, last
}

// hlDexAssetBase returns the global asset-id offset for a builder-deployed
// perp dex. Hyperliquid assigns HIP-3 dexs ids starting at 110000 in the order
// they appear in perpDexs (index 0 is the null/main dex). The local universe
// index returned by meta must be added to this base; using the bare index
// routes an order to an unrelated main-dex asset, which the venue rejects.
func (c *Client) hlDexAssetBase(ctx context.Context, dex string) (int, error) {
	if dex == "" {
		return 0, nil
	}
	if base, ok := c.hlDexOffsets[dex]; ok {
		return base, nil
	}
	v, e := c.hlInfo(ctx, map[string]any{"type": "perpDexs"})
	if e != nil {
		return 0, e
	}
	rows, ok := v.([]any)
	if !ok {
		return 0, errors.New("Invalid Hyperliquid perpDexs response")
	}
	if c.hlDexOffsets == nil {
		c.hlDexOffsets = map[string]int{}
	}
	base, found := 0, false
	// rows[0] is the main dex (null). Builder dexs start at index 1.
	for i, raw := range rows {
		if i == 0 {
			continue
		}
		r, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := str(r, "name")
		if name == "" {
			continue
		}
		c.hlDexOffsets[name] = 110000 + (i-1)*10000
		if name == dex {
			base = c.hlDexOffsets[name]
			found = true
		}
	}
	if !found {
		return 0, fmt.Errorf("Hyperliquid does not list perp dex %s", dex)
	}
	return base, nil
}

func (c *Client) hlMeta(ctx context.Context, coin string) ([]hlUniverse, error) {
	dex, _ := hlSplitCoin(coin)
	req := map[string]any{"type": "meta"}
	if dex != "" {
		// HIP-3 builder dexes have a separate universe; fetching the default
		// one could never resolve xyz:* and made every order rejected.
		req["dex"] = dex
	}
	v, e := c.hlInfo(ctx, req)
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
	base := 0
	if dex != "" {
		base, e = c.hlDexAssetBase(ctx, dex)
		if e != nil {
			return nil, e
		}
	}
	out := make([]hlUniverse, 0, len(rs))
	for i, r := range rs {
		name := str(r, "name")
		if dex != "" && !strings.Contains(name, ":") {
			name = dex + ":" + name
		}
		out = append(out, hlUniverse{Asset: base + i, Name: name, Decimals: int(leverageValue(str(r, "szDecimals")))})
	}
	return out, nil
}

// hlSplitCoin separates a builder-deployed perp dex from its asset name.
// Coin spelling is case-sensitive on Hyperliquid, so the dex keeps its
// lowercase name (xyz) while the asset keeps the venue's own casing (kPEPE).
func hlSplitCoin(coin string) (dex, name string) {
	s := strings.TrimSuffix(strings.TrimPrefix(coin, "HYPERLIQUID:"), ".P")
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

// hlCoin maps an OpenBar symbol back to the venue's wire coin. Both the
// current USDC and the legacy USDT quote are accepted, including HIP-3 coins
// such as xyz:GOLDUSDC.P -> xyz:GOLD.
func hlCoin(symbol string) string {
	dex, name := hlSplitCoin(symbol)
	for _, q := range []string{"USDC", "USDT"} {
		if strings.HasSuffix(name, q) && len(name) > len(q) {
			name = strings.TrimSuffix(name, q)
			break
		}
	}
	if dex == "" {
		return name
	}
	return dex + ":" + name
}

// hlSpotPair is one tradable Hyperliquid spot pair. The exchange endpoint
// takes 10000 + the pair's index in spotMeta.universe as its asset id; sizes
// are rounded to the base token's szDecimals.
type hlSpotPair struct {
	Name       string // wire coin, e.g. PURR/USDC
	Base       string
	Quote      string
	Asset      int
	SzDecimals int
}

type hlSpotTokenMeta struct {
	Name       string `json:"name"`
	Index      int    `json:"index"`
	SzDecimals int    `json:"szDecimals"`
}

type hlSpotPairMeta struct {
	Name   string `json:"name"`
	Index  int    `json:"index"`
	Tokens []int  `json:"tokens"`
}

// hlSpotMeta caches every tradable spot pair on the client.
func (c *Client) hlSpotMeta(ctx context.Context) (map[string]hlSpotPair, error) {
	if c.hlSpotPairs != nil {
		return c.hlSpotPairs, nil
	}
	v, e := c.hlInfo(ctx, map[string]any{"type": "spotMeta"})
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("Invalid Hyperliquid spot metadata")
	}
	tokens := map[int]hlSpotTokenMeta{}
	if raw, ok := m["tokens"].([]any); ok {
		for _, row := range raw {
			t := hlSpotTokenMeta{}
			if b, err := json.Marshal(row); err == nil {
				_ = json.Unmarshal(b, &t)
			}
			tokens[t.Index] = t
		}
	}
	pairs := map[string]hlSpotPair{}
	if raw, ok := m["universe"].([]any); ok {
		for _, row := range raw {
			p := hlSpotPairMeta{}
			if b, err := json.Marshal(row); err == nil {
				_ = json.Unmarshal(b, &p)
			}
			if !strings.Contains(p.Name, "/") {
				continue
			}
			base := strings.SplitN(p.Name, "/", 2)[0]
			quote := ""
			sz := 0
			if len(p.Tokens) > 1 {
				// Most spot pairs (HYPE, @107, ...) are named by token index in
				// universe; the tokens array carries the real symbol. Use the
				// base token's name when it is a concrete symbol so users can
				// trade HYPEUSDC even though the wire coin is "@107/USDC".
				if t, ok := tokens[p.Tokens[0]]; ok {
					sz = t.SzDecimals
					if t.Name != "" && !strings.HasPrefix(t.Name, "@") {
						base = t.Name
					}
				}
				if t, ok := tokens[p.Tokens[1]]; ok && t.Name != "" {
					quote = t.Name
				}
			}
			if quote == "" {
				quote = strings.SplitN(p.Name, "/", 2)[1]
			}
			pair := hlSpotPair{Name: p.Name, Base: base, Quote: quote, Asset: 10000 + p.Index, SzDecimals: sz}
			pairs[pair.Name] = pair
			pairs[strings.ReplaceAll(pair.Name, "/", "")] = pair
			pairs[pair.Base+pair.Quote] = pair
		}
	}
	if len(pairs) == 0 {
		return nil, errors.New("Hyperliquid spot metadata listed no pairs")
	}
	c.hlSpotPairs = pairs
	return pairs, nil
}

// hlWireCoin returns the venue's coin spelling for an OpenBar symbol.
func (c *Client) hlWireCoin(ctx context.Context, symbol string) string {
	if c.cfg.Market != Spot {
		return hlCoin(symbol)
	}
	pairs, e := c.hlSpotMeta(ctx)
	if e == nil {
		s := strings.ToUpper(strings.TrimPrefix(symbol, "HYPERLIQUID:"))
		if p, ok := pairs[s]; ok {
			return p.Name
		}
		if strings.Contains(s, "/") {
			return s
		}
		if strings.HasSuffix(s, "USDC") && len(s) > len("USDC") {
			return strings.TrimSuffix(s, "USDC") + "/USDC"
		}
	}
	return strings.ToUpper(strings.TrimPrefix(symbol, "HYPERLIQUID:"))
}

// hlSpotAsset resolves the exchange asset id and base-coin decimals.
func (c *Client) hlSpotAsset(ctx context.Context, symbol string) (hlSpotPair, error) {
	pairs, e := c.hlSpotMeta(ctx)
	if e != nil {
		return hlSpotPair{}, e
	}
	s := strings.ToUpper(strings.TrimPrefix(symbol, "HYPERLIQUID:"))
	if p, ok := pairs[s]; ok {
		return p, nil
	}
	return hlSpotPair{}, fmt.Errorf("Hyperliquid does not list spot pair %s", symbol)
}

// hlNativeSymbol maps a venue coin back to the exchange-native symbol the
// trading layer validates: PURR/USDC -> PURRUSDC, BTC -> BTCUSDT.
func hlNativeSymbol(coin string) string {
	if strings.Contains(coin, "/") {
		return strings.ReplaceAll(strings.ToUpper(coin), "/", "")
	}
	if dex, name := hlSplitCoin(coin); dex != "" {
		return dex + ":" + name + "USDC"
	}
	return coin + "USDC"
}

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
	v, e := c.hlInfo(ctx, map[string]any{"type": "l2Book", "coin": c.hlWireCoin(ctx, symbol)})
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
	coin := c.hlWireCoin(ctx, symbol)
	px := str(m, coin)
	if !positive(px) {
		return "", errors.New("Hyperliquid mid price is unavailable for " + coin)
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

// SameClientID reports whether two client ids refer to the same order across
// the OpenBar id space and the venue's wire id space. Hyperliquid hashes
// OpenBar ids (e.g. "obgb11") into a 0x cloid on the wire and echoes that hash
// back in fills/history, so a plain string comparison would never match the
// locally tracked id. Comparing both the raw ids and their deterministic wire
// forms closes that gap without changing any stored id.
func SameClientID(local, wire string) bool {
	if local == "" || wire == "" {
		return false
	}
	if local == wire {
		return true
	}
	a, b := hlCloid(local), hlCloid(wire)
	return a != nil && b != nil && *a == *b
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
			// order that is armed but has not fired yet. waitingForFill is
			// the success state for the dependent legs of a normalTpsl
			// bracket: accepted and armed, waiting for the parent entry to
			// fill. Without it, a successfully submitted atomic bracket is
			// misreported as a rejection (observed live on Hyperliquid).
			if low == "success" || low == "waiting" || low == "ok" || low == "waitingfortrigger" || low == "triggered" || low == "waitingforfill" {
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
	if c.cfg.Market == Spot || c.hlUnified(ctx, user) {
		return c.hlSpotBalances(ctx, user)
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

// hlSpotBalances reads spotClearinghouseState. Unified accounts keep their
// perp collateral here too; spot accounts read it unconditionally.
func (c *Client) hlSpotBalances(ctx context.Context, user string) ([]Balance, error) {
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
		if c.cfg.Market != Spot {
			// Perp collateral can include spot coins held by the clearinghouse;
			// the risk engine's post-maintenance amount is the usable margin.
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
		}
		if free == "" {
			// A spot BUY may only spend coins that are not held as collateral.
			// tokenToAvailableAfterMaintenance is larger for unified accounts
			// but the exchange still rejects spot orders against held coins.
			free = total
			if d, ok := subtractDecimal(total, hold); ok {
				if positive(d) {
					free = d
				} else {
					free = "0"
				}
			}
		}
		out = append(out, Balance{Asset: coin, Free: free, Locked: hold, Total: total})
	}
	return out, nil
}

func hlOrderFromInfo(r map[string]any, history bool) Order {
	o := Order{
		ID:           str(r, "oid"),
		ClientID:     str(r, "cloid"),
		Symbol:       hlNativeSymbol(str(r, "coin")),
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
	// frontendOpenOrders marks resting TP/SL with isTrigger and triggerPx.
	// Without this, a protective order read back as a plain limit (Algo=false)
	// and ReplaceProtection could not match it, leaving a second stop on the
	// venue. Ordinary limits carry triggerPx:"0.0", which is not a trigger.
	if !history && !positive(o.TriggerPrice) {
		o.TriggerPrice = ""
	}
	if !history && (str(r, "isTrigger") == "true" || positive(o.TriggerPrice)) {
		o.Algo = true
		// frontendOpenOrders spells the kind out: "Stop Market", "Take Profit
		// Limit", ...
		if strings.Contains(o.Type, "take profit") {
			o.Type = "take_profit"
		} else {
			o.Type = "stop_loss"
		}
		setExitTrigger(&o)
	}
	return o
}

func (c *Client) hlOrders(ctx context.Context, symbol string, history bool) ([]Order, error) {
	// frontendOpenOrders carries isTrigger/triggerPx/orderType for resting
	// TP/SL orders; plain openOrders omits them, so stops read back as ordinary
	// limit orders (Algo=false) and ReplaceProtection could not find them.
	typ := "frontendOpenOrders"
	if history {
		typ = "userFills"
	}
	user, e := c.hlAccountUser(ctx)
	if e != nil {
		return nil, e
	}
	req := map[string]any{"type": typ, "user": user}
	// HIP-3 perps live in a separate builder dex; open orders and fills for
	// that dex are only returned when dex is named in the query. Without it a
	// filled HIP-3 order is invisible to reconciliation, which then re-places
	// the rung. The main dex must omit dex entirely.
	if dex, _ := hlSplitCoin(symbol); dex != "" {
		req["dex"] = dex
	}
	v, e := c.hlInfoWithRetry(ctx, req)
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
		if symbol != "" {
			match := false
			if c.cfg.Market == Spot {
				native := strings.TrimPrefix(strings.ToUpper(symbol), "HYPERLIQUID:")
				match = native == hlNativeSymbol(coin) || strings.EqualFold(hlCoin(symbol), coin)
			} else {
				// Perp coins must be compared on the wire spelling: HIP-3
				// dex prefixes and lowercase assets are significant.
				match = strings.EqualFold(hlCoin(symbol), hlCoin(coin))
			}
			if !match {
				continue
			}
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
	posReq := map[string]any{"type": "clearinghouseState", "user": user}
	// HIP-3 positions live in the builder dex's separate clearinghouse; the
	// main-dex state never lists them.
	if dex, _ := hlSplitCoin(symbol); dex != "" {
		posReq["dex"] = dex
	}
	v, e := c.hlInfo(ctx, posReq)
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
	// Builder-deployed dex coins are NOT in the default allMids response:
	// query that dex explicitly and merge its mids, otherwise HIP-3 positions
	// arrive with an empty mark price and protection setup is rejected with
	// "A current mark price is required to set protection".
	mids, err := c.hlInfo(ctx, map[string]any{"type": "allMids"})
	if err != nil {
		mids = map[string]any{}
	}
	midMap, _ := mids.(map[string]any)
	if midMap == nil {
		midMap = map[string]any{}
	}
	if dex, _ := hlSplitCoin(symbol); dex != "" {
		dexMids, de := c.hlInfo(ctx, map[string]any{"type": "allMids", "dex": dex})
		if de == nil {
			if dexMap, ok := dexMids.(map[string]any); ok {
				for k, v := range dexMap {
					midMap[k] = v
				}
			}
		}
	}
	var out []Position
	for _, r := range rs {
		p := obj(r["position"])
		coin := str(p, "coin")
		if coin == "" || symbol != "" && !strings.EqualFold(hlCoin(symbol), hlCoin(coin)) {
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
			Symbol: hlNativeSymbol(coin), Side: side, Amount: abs(size),
			EntryPrice: str(p, "entryPx"), MarkPrice: mark,
			UnrealizedPnL: str(p, "unrealizedPnl"), MarginMode: strings.ToLower(str(lev, "type")),
			PositionSide: "net", Leverage: str(lev, "value"),
			LiquidationPrice: firstText(p, "liquidatedPx", "liquidationPx", "liquidationPrice"),
		})
	}
	return out, nil
}

// hlAssetFor resolves the wire asset id and base-coin size decimals for
// either market. Spot asset ids are 10000 + spotMeta index.
func (c *Client) hlAssetFor(ctx context.Context, symbol string) (int, int, error) {
	if c.cfg.Market == Spot {
		p, e := c.hlSpotAsset(ctx, symbol)
		if e != nil {
			return 0, 0, e
		}
		return p.Asset, p.SzDecimals, nil
	}
	coins, e := c.hlMeta(ctx, symbol)
	if e != nil {
		return 0, 0, e
	}
	asset, ok := hlAsset(coins, symbol)
	if !ok {
		return 0, 0, fmt.Errorf("Hyperliquid does not list %s", hlCoin(symbol))
	}
	for _, coin := range coins {
		if coin.Asset == asset {
			return asset, coin.Decimals, nil
		}
	}
	return asset, 0, nil
}

func (c *Client) hlPlace(ctx context.Context, r OrderRequest) (Order, error) {
	asset, szDecimals, e := c.hlAssetFor(ctx, r.Symbol)
	if e != nil {
		return Order{}, e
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
	if c.cfg.Market == Spot {
		price, e = hlSpotWirePrice(price, szDecimals)
	} else {
		price, e = hlWirePrice(price, szDecimals)
	}
	if e != nil {
		return Order{}, e
	}
	amount := r.Amount
	if c.cfg.Market == Spot && r.Side == "buy" && r.QuantityUnit == "quote" {
		if converted, ok := divideDecimal(amount, price, 12); ok && positive(converted) {
			amount = converted
		} else {
			return Order{}, errors.New("Invalid Hyperliquid spot quote amount")
		}
	}
	size, e := hlWireSize(amount, szDecimals)
	if e != nil {
		return Order{}, e
	}
	cloid := hlCloid(r.ClientID)
	entryLeg := hlOrderWire{
		Asset: asset, IsBuy: r.Side == "buy", Price: price, Size: size,
		ReduceOnly: r.ReduceOnly, OrderType: hlOrderType{Limit: &hlOrderTypeLimit{Tif: tif}}, Cloid: cloid,
	}
	legs := []hlOrderWire{entryLeg}
	grouping := "na"
	// A protected entry is submitted as one atomic bracket: the venue holds
	// the take-profit (and optional stop) and activates it only after the
	// entry rung fills. That removes the polling gap between fill and local
	// take-profit placement on Hyperliquid. normalTpsl fixes the exit size to
	// the entry size, which matches the fixed per-rung grid quantity. Trigger
	// prices follow the mark price, matching the rest of the protective path.
	if c.cfg.Market == Perpetual && (r.takeProfit != "" || r.stopLoss != "") {
		if r.ReduceOnly {
			return Order{}, errors.New("Attached Hyperliquid protection cannot be used on a reduce-only order")
		}
		closeBuy := !entryLeg.IsBuy
		addTrigger := func(trigger, kind, suffix string) error {
			px, e := hlWirePrice(trigger, szDecimals)
			if e != nil {
				return e
			}
			legs = append(legs, hlOrderWire{
				Asset: asset, IsBuy: closeBuy, Price: px, Size: size, ReduceOnly: true,
				OrderType: hlOrderType{Trigger: &hlOrderTypeTrigger{IsMarket: true, TriggerPx: px, Tpsl: kind}},
				Cloid:     hlCloid(r.ClientID + suffix),
			})
			return nil
		}
		if r.takeProfit != "" {
			if e = addTrigger(r.takeProfit, "tp", "-tp"); e != nil {
				return Order{}, e
			}
		}
		if r.stopLoss != "" {
			if e = addTrigger(r.stopLoss, "sl", "-sl"); e != nil {
				return Order{}, e
			}
		}
		grouping = "normalTpsl"
	}
	action := hlOrderAction{Type: "order", Grouping: grouping, Orders: legs}
	// HIP-3 dex routing is encoded in the asset id (hlDexAssetBase), not in the
	// action: the venue's order schema accepts only orders/grouping/builder.
	if _, e = c.hlExchange(ctx, action, c.now().UnixMilli(), r.ClientID); e != nil {
		return Order{}, e
	}
	o := Order{ClientID: r.ClientID}
	return completeOrder(o, r), nil
}

func (c *Client) hlCancel(ctx context.Context, o Order) error {
	asset, _, e := c.hlAssetFor(ctx, o.Symbol)
	if e != nil {
		return e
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
	if c.cfg.Market == Spot {
		return Order{}, errors.New("Hyperliquid spot has no position protection")
	}
	asset, szDecimals, e := c.hlAssetFor(ctx, p.Symbol)
	if e != nil {
		return Order{}, e
	}
	px, e := hlWirePrice(trigger, szDecimals)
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
