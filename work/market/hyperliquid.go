package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Hyperliquid reads Hyperliquid's perpetuals. Its public data all comes from
// POST /info, whose body names the dataset in "type"; candles are a nested
// candleSnapshot request. Its stream is wss://api.hyperliquid.xyz/ws: a
// subscription is {"method":"subscribe","subscription":{...}} and each push
// is {"channel":...,"data":...}. A perpetual's coin is the bare asset, e.g.
// "BTC"; OpenBar names the market "HYPERLIQUID:BTCUSDT.P" as it does Bitget's.
const (
	hyperliquidPrefix = "HYPERLIQUID:"
	hyperliquidREST   = "https://api.hyperliquid.xyz"
	hyperliquidWS     = "wss://api.hyperliquid.xyz/ws"
)

// Hyperliquid is a perpetual or spot feed. REST and WS are the hosts; empty
// means the public venues, and the tests point them at a local server. The
// spot feed names pairs USDC-quoted, e.g. HYPERLIQUID:PURRUSDC, and sends
// "PURR/USDC" to the venue.
type Hyperliquid struct {
	HTTP     *http.Client
	REST, WS string
	Spot     bool
}

func (h Hyperliquid) rest() string {
	if h.REST != "" {
		return h.REST
	}
	return hyperliquidREST
}

func (h Hyperliquid) ws() string {
	if h.WS != "" {
		return h.WS
	}
	return hyperliquidWS
}

// id is OpenBar's name for a Hyperliquid coin. Spot pairs are USDC-quoted
// and have no .P suffix; perpetuals keep the existing TradingView-style name.
func (h Hyperliquid) id(coin string) string {
	if h.Spot {
		return hyperliquidPrefix + strings.ReplaceAll(strings.ToUpper(coin), "/", "")
	}
	return hyperliquidPrefix + coin + "USDT.P"
}

// code is Hyperliquid's coin for an OpenBar market id. It accepts the bare
// coin too, so a name read from an older settings file still works.
func (h Hyperliquid) code(id string) string {
	c := strings.TrimSuffix(strings.TrimPrefix(id, hyperliquidPrefix), ".P")
	c = strings.ToUpper(c)
	if h.Spot {
		if strings.Contains(c, "/") {
			return c
		}
		if strings.HasSuffix(c, "USDC") && len(c) > len("USDC") {
			return strings.TrimSuffix(c, "USDC") + "/USDC"
		}
		return c
	}
	return strings.TrimSuffix(c, "USDT")
}

// call posts an /info request and reads its JSON answer into result.
func (h Hyperliquid) call(ctx context.Context, req, result any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	client := h.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, h.rest()+"/info", bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return &StatusError{Code: res.StatusCode, Text: fmt.Sprintf("%s: %.300s", res.Status, raw), RetryAfter: retryAfter(res.Header)}
	}
	return json.Unmarshal(raw, result)
}

// hyperliquidLengths are the bar sizes /info serves natively. 6h is grouped
// from 2h, like an exchange without that exact size.
func hyperliquidLengths() []string {
	return []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "12h", "1d", "1w", "1M"}
}

// hyperliquidCandle is one row of a candleSnapshot answer and of a candle
// push. Prices and volume are strings; t is the open time in milliseconds.
type hyperliquidCandle struct {
	// The wire also carries "T", the bar's close time. encoding/json folds
	// "T" onto any field tagged "t", so give it its own field or it would
	// overwrite the open time.
	Open  int64  `json:"t"`
	Close int64  `json:"T"`
	O     string `json:"o"`
	H     string `json:"h"`
	L     string `json:"l"`
	C     string `json:"c"`
	V     string `json:"v"`
}

func (c hyperliquidCandle) bar() (Bar, error) {
	return ohlcv(c.Open, [5]string{c.O, c.H, c.L, c.C, c.V})
}

// Klines returns up to limit bars opening at or before end, oldest first.
// Hyperliquid keeps the last few thousand bars of each size; one request
// since a window wide enough for limit is all that is needed.
func (h Hyperliquid) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := groupingOf(interval, hyperliquidLengths(), time.UTC); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, h, symbol, end, limit, 1000)
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return nil, fmt.Errorf("no bars of %q", interval)
	}
	step := iv.Ms()
	stop := time.Now().UnixMilli() + step
	if end > 0 {
		// +1 keeps the bar opening exactly at end: the server drops rows
		// whose open is after endTime.
		stop = end + 1
	}
	start := stop - int64(limit+2)*step
	if start < 0 {
		start = 0
	}
	req := map[string]any{"type": "candleSnapshot", "req": map[string]any{
		"coin":      h.code(symbol),
		"interval":  interval,
		"startTime": start,
		"endTime":   stop,
	}}
	var rows []hyperliquidCandle
	if err := h.call(ctx, req, &rows); err != nil {
		return nil, fmt.Errorf("hyperliquid klines: %w", err)
	}
	bars := make([]Bar, 0, len(rows))
	for _, row := range rows {
		b, err := row.bar()
		if err != nil {
			return nil, fmt.Errorf("hyperliquid kline %d: %w", row.Open, err)
		}
		if end > 0 && b.T > end {
			continue
		}
		bars = append(bars, b)
	}
	if len(bars) > limit {
		bars = bars[len(bars)-limit:]
	}
	return bars, nil
}

// hyperliquidInstrument is one asset from /info's meta. Delisted coins stay
// in the answer but must not be offered in the search.
type hyperliquidInstrument struct {
	Name     string `json:"name"`
	Decimals int    `json:"szDecimals"`
	Delisted bool   `json:"isDelisted"`
}

// hyperliquidAssetCtx is the current day's context for one asset, in the
// same order as meta's universe. Its prices are strings and may be empty.
type hyperliquidAssetCtx struct {
	Funding   string `json:"funding"`
	PrevDayPx string `json:"prevDayPx"`
	MarkPx    string `json:"markPx"`
	MidPx     string `json:"midPx"`
	QuoteVol  string `json:"dayNtlVlm"`
}

// metaAndAssetCtxs reads the universe and its contexts together. The two
// arrays are index-aligned, as Hyperliquid documents.
func (h Hyperliquid) metaAndAssetCtxs(ctx context.Context) ([]hyperliquidInstrument, []hyperliquidAssetCtx, error) {
	var pair []json.RawMessage
	if err := h.call(ctx, map[string]any{"type": "metaAndAssetCtxs"}, &pair); err != nil {
		return nil, nil, err
	}
	if len(pair) != 2 {
		return nil, nil, fmt.Errorf("hyperliquid meta: %d parts", len(pair))
	}
	var m struct {
		Universe []hyperliquidInstrument `json:"universe"`
	}
	if err := json.Unmarshal(pair[0], &m); err != nil {
		return nil, nil, err
	}
	var ctxs []hyperliquidAssetCtx
	if err := json.Unmarshal(pair[1], &ctxs); err != nil {
		return nil, nil, err
	}
	return m.Universe, ctxs, nil
}

// Hyperliquid spot metadata. Pairs are named "BASE/USDC"; the pair's tokens
// array names the base and quote token by their index in tokens. Spot asset
// ids for the exchange endpoint are 10000 + pair.index.
type hyperliquidSpotToken struct {
	Name       string `json:"name"`
	SzDecimals int    `json:"szDecimals"`
	Index      int    `json:"index"`
}

type hyperliquidSpotPair struct {
	Name        string `json:"name"`
	Index       int    `json:"index"`
	Tokens      []int  `json:"tokens"`
	IsCanonical bool   `json:"isCanonical"`
}

func (h Hyperliquid) spotMetaAndCtxs(ctx context.Context) ([]hyperliquidSpotPair, []hyperliquidAssetCtx, []hyperliquidSpotToken, error) {
	var meta struct {
		Tokens []hyperliquidSpotToken `json:"tokens"`
	}
	if err := h.call(ctx, map[string]any{"type": "spotMeta"}, &meta); err != nil {
		return nil, nil, nil, err
	}
	var pair []json.RawMessage
	if err := h.call(ctx, map[string]any{"type": "spotMetaAndAssetCtxs"}, &pair); err != nil {
		return nil, nil, nil, err
	}
	if len(pair) != 2 {
		return nil, nil, nil, fmt.Errorf("hyperliquid spot meta: %d parts", len(pair))
	}
	var universe struct {
		Universe []hyperliquidSpotPair `json:"universe"`
	}
	if err := json.Unmarshal(pair[0], &universe); err != nil {
		return nil, nil, nil, err
	}
	var ctxs []hyperliquidAssetCtx
	if err := json.Unmarshal(pair[1], &ctxs); err != nil {
		return nil, nil, nil, err
	}
	return universe.Universe, ctxs, meta.Tokens, nil
}

// hyperliquidSpotQuote returns the quote token of a spot pair, USDC for the
// canonical pairs OpenBar offers.
func hyperliquidSpotQuote(p hyperliquidSpotPair, tokens []hyperliquidSpotToken) string {
	if len(p.Tokens) > 1 {
		for _, t := range tokens {
			if t.Index == p.Tokens[1] && t.Name != "" {
				return t.Name
			}
		}
	}
	if i := strings.LastIndex(p.Name, "/"); i >= 0 {
		return p.Name[i+1:]
	}
	return "USDC"
}

// hyperliquidTick is the price step Hyperliquid uses: one unit in the
// fourth decimal place below the price's own magnitude (BTC 1, ETH 0.1,
// SOL 0.001, DOGE 0.000001). SzDecimals is the quantity step, not this.
func hyperliquidTick(px float64) float64 {
	if math.IsNaN(px) || math.IsInf(px, 0) || px <= 0 {
		return 0
	}
	return math.Pow10(int(math.Floor(math.Log10(px))) - 4)
}

// Symbols lists the live perpetuals. With names, it looks each one up and
// fails the whole batch if a name is unknown, as the other feeds do.
func (h Hyperliquid) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	if h.Spot {
		return h.spotSymbols(ctx, names...)
	}
	universe, ctxs, err := h.metaAndAssetCtxs(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid symbols: %w", err)
	}
	syms := make([]Symbol, 0, len(universe))
	for i, a := range universe {
		if a.Delisted || strings.HasPrefix(a.Name, "@") || strings.Contains(a.Name, ":") {
			continue
		}
		px := 0.0
		if i < len(ctxs) {
			px, _ = strconv.ParseFloat(firstOf(ctxs[i].MidPx, ctxs[i].MarkPx, ctxs[i].PrevDayPx), 64)
		}
		syms = append(syms, Symbol{
			Name:  h.id(a.Name),
			Base:  a.Name,
			Quote: "USDT",
			Tick:  hyperliquidTick(px),
		})
	}
	if len(names) == 0 {
		return syms, nil
	}
	var out []Symbol
	for _, n := range names {
		coin := h.code(n)
		i := slices.IndexFunc(syms, func(s Symbol) bool { return s.Name == h.id(coin) || s.Name == n })
		if i < 0 {
			return nil, fmt.Errorf("hyperliquid: no %s", n)
		}
		out = append(out, syms[i])
	}
	return out, nil
}

// spotSymbols lists Hyperliquid's tradable spot pairs. HIP-1 tokens whose
// name is just "@n" have no quote pair; only "BASE/USDC" rows are chartable.
func (h Hyperliquid) spotSymbols(ctx context.Context, names ...string) ([]Symbol, error) {
	universe, ctxs, tokens, err := h.spotMetaAndCtxs(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid spot symbols: %w", err)
	}
	syms := make([]Symbol, 0, len(universe))
	for i, a := range universe {
		if !strings.Contains(a.Name, "/") || strings.HasPrefix(a.Name, "@") {
			continue
		}
		base, quote := strings.SplitN(a.Name, "/", 2)[0], hyperliquidSpotQuote(a, tokens)
		px := 0.0
		if i < len(ctxs) {
			px, _ = strconv.ParseFloat(firstOf(ctxs[i].MidPx, ctxs[i].MarkPx, ctxs[i].PrevDayPx), 64)
		}
		syms = append(syms, Symbol{Name: h.id(a.Name), Base: base, Quote: quote, Tick: hyperliquidTick(px)})
	}
	if len(names) == 0 {
		return syms, nil
	}
	var out []Symbol
	for _, n := range names {
		coin := h.code(n)
		i := slices.IndexFunc(syms, func(s Symbol) bool { return s.Name == h.id(coin) || s.Name == n })
		if i < 0 {
			return nil, fmt.Errorf("hyperliquid spot: no %s", n)
		}
		out = append(out, syms[i])
	}
	return out, nil
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Tickers returns the perpetuals traded in the last day, with their day's
// open, last price and USDT quote volume from the asset contexts.
func (h Hyperliquid) Tickers(ctx context.Context) ([]Ticker, error) {
	if h.Spot {
		return h.spotTickers(ctx)
	}
	universe, ctxs, err := h.metaAndAssetCtxs(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid tickers: %w", err)
	}
	out := make([]Ticker, 0, len(universe))
	for i, a := range universe {
		if a.Delisted || strings.HasPrefix(a.Name, "@") || strings.Contains(a.Name, ":") || i >= len(ctxs) {
			continue
		}
		c := ctxs[i]
		last := firstOf(c.MidPx, c.MarkPx, c.PrevDayPx)
		if last == "" || c.PrevDayPx == "" || c.QuoteVol == "" {
			continue
		}
		t, err := ticker(h.id(a.Name), c.PrevDayPx, last, c.QuoteVol)
		if err != nil {
			return nil, err
		}
		if t.QuoteVolume > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// spotTickers reports the spot pairs traded in the last day.
func (h Hyperliquid) spotTickers(ctx context.Context) ([]Ticker, error) {
	universe, ctxs, _, err := h.spotMetaAndCtxs(ctx)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid spot tickers: %w", err)
	}
	out := make([]Ticker, 0, len(universe))
	for i, a := range universe {
		if !strings.Contains(a.Name, "/") || strings.HasPrefix(a.Name, "@") || i >= len(ctxs) {
			continue
		}
		c := ctxs[i]
		last := firstOf(c.MidPx, c.MarkPx, c.PrevDayPx)
		if last == "" || c.PrevDayPx == "" || c.QuoteVol == "" {
			continue
		}
		t, err := ticker(h.id(a.Name), c.PrevDayPx, last, c.QuoteVol)
		if err != nil {
			return nil, err
		}
		if t.QuoteVolume > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// Funding reads the current rate and mark price from the asset contexts and
// the time of the last settlement from fundingHistory, one hour before the
// next one. Spot pairs have no funding.
func (h Hyperliquid) Funding(ctx context.Context, symbol string) (Funding, error) {
	if h.Spot {
		return Funding{}, fmt.Errorf("hyperliquid spot %s has no funding", symbol)
	}
	universe, ctxs, err := h.metaAndAssetCtxs(ctx)
	if err != nil {
		return Funding{}, fmt.Errorf("hyperliquid funding: %w", err)
	}
	coin := h.code(symbol)
	i := slices.IndexFunc(universe, func(a hyperliquidInstrument) bool { return a.Name == coin })
	if i < 0 || i >= len(ctxs) {
		return Funding{}, fmt.Errorf("hyperliquid funding: no %s", symbol)
	}
	var f Funding
	if f.Mark, err = strconv.ParseFloat(firstOf(ctxs[i].MarkPx, ctxs[i].MidPx), 64); err != nil {
		return Funding{}, fmt.Errorf("hyperliquid mark price %q", ctxs[i].MarkPx)
	}
	if f.Rate, err = strconv.ParseFloat(ctxs[i].Funding, 64); err != nil {
		return Funding{}, fmt.Errorf("hyperliquid funding rate %q", ctxs[i].Funding)
	}
	var hist []struct {
		Time int64 `json:"time"`
	}
	req := map[string]any{"type": "fundingHistory", "coin": coin, "startTime": time.Now().Add(-3 * time.Hour).UnixMilli()}
	if err := h.call(ctx, req, &hist); err == nil && len(hist) > 0 {
		f.Next = hist[len(hist)-1].Time + time.Hour.Milliseconds()
		f.Hours = 1
	}
	return f, nil
}

// hyperliquidFrame is an inbound stream message. The subscribe ack has its
// own channel and carries no market data; the candle and allMids channels
// carry the data in "data".
type hyperliquidFrame struct {
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
}

func hyperliquidSubscribe(subscription any) any {
	return map[string]any{"method": "subscribe", "subscription": subscription}
}

// Stream follows a candle. A push is the bar so far, with no closed flag.
func (h Hyperliquid) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := groupingOf(interval, hyperliquidLengths(), time.UTC); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, h, symbol, fn)
	}
	coin := h.code(symbol)
	sub := hyperliquidSubscribe(map[string]string{"type": "candle", "coin": coin, "interval": interval})
	err := subscribe(ctx, h.HTTP, h.ws(), []any{sub}, nil, func(data []byte) error {
		var m hyperliquidFrame
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Channel != "candle" {
			return nil
		}
		var c hyperliquidCandle
		if err := json.Unmarshal(m.Data, &c); err != nil {
			return err
		}
		bar, err := c.bar()
		if err != nil {
			return err
		}
		fn(bar, false, c.Open)
		return nil
	})
	return fmt.Errorf("hyperliquid stream: %w", err)
}

// Watch follows the last prices of symbols. Hyperliquid's allMids channel
// covers every coin in one subscription; the day's open and volume are read
// once from /info, since the stream carries only the mid.
func (h Hyperliquid) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	seed := make(map[string]hyperliquidAssetCtx)
	if h.Spot {
		universe, ctxs, _, err := h.spotMetaAndCtxs(ctx)
		if err != nil {
			return fmt.Errorf("hyperliquid spot watch: %w", err)
		}
		for i, a := range universe {
			if i < len(ctxs) {
				seed[a.Name] = ctxs[i]
			}
		}
	} else {
		universe, ctxs, err := h.metaAndAssetCtxs(ctx)
		if err != nil {
			return fmt.Errorf("hyperliquid watch: %w", err)
		}
		for i, a := range universe {
			if i < len(ctxs) {
				seed[a.Name] = ctxs[i]
			}
		}
	}
	want := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		want[h.code(s)] = true
	}
	for coin := range seed {
		if !want[coin] {
			delete(seed, coin)
		}
	}
	err := subscribe(ctx, h.HTTP, h.ws(), []any{hyperliquidSubscribe(map[string]string{"type": "allMids"})}, nil, func(data []byte) error {
		var m hyperliquidFrame
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Channel != "allMids" {
			return nil
		}
		var pushed struct {
			Mids map[string]string `json:"mids"`
		}
		if err := json.Unmarshal(m.Data, &pushed); err != nil {
			return err
		}
		for coin, last := range pushed.Mids {
			if !want[coin] || last == "" {
				continue
			}
			c := seed[coin]
			open := firstOf(c.PrevDayPx, c.MidPx, c.MarkPx, last)
			volume := c.QuoteVol
			if volume == "" {
				volume = "0"
			}
			if t, err := ticker(h.id(coin), open, last, volume); err == nil {
				fn(t)
			}
		}
		return nil
	})
	return fmt.Errorf("hyperliquid watch: %w", err)
}

var (
	_ Crypto = Hyperliquid{}
	_ Funder = Hyperliquid{}
)
