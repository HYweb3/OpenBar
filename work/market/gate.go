package market

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Gate's v4 API serves its spot pairs and its USDT perpetuals, each on its
// own host. From mainland China it takes a proxy (the system's).
const (
	gatePrefix = "GATE:"
	gateHost   = "api.gateio.ws"
	gateREST   = "https://" + gateHost + "/api/v4"
	gateWS     = "wss://api.gateio.ws/ws/v4/"
	gateFutWS  = "wss://fx-ws.gateio.ws/v4/ws/usdt"
)

// Gate reads Gate's spot pairs, Perp false, or its USDT perpetuals, Perp
// true, by OpenBar's names for them: "GATE:BTC_USDT", "GATE:BTC_USDT.P".
type Gate struct {
	HTTP *http.Client
	Perp bool
	// ws overrides the websocket host in tests.
	ws string
}

// gateFutStreamUpdates decodes a futures.candlesticks update into bars. Live
// updates carry the quote volume in "a" (and the contract count in "v"), not
// the "sum" field of the REST candlestick rows; "sum" is accepted as a
// fallback. An unreadable payload yields no bars.
func gateFutStreamUpdates(result []byte) ([]Bar, []bool, error) {
	var rows []struct {
		T   int64  `json:"t"`
		O   string `json:"o"`
		H   string `json:"h"`
		L   string `json:"l"`
		C   string `json:"c"`
		A   string `json:"a"` // quote volume
		Sum string `json:"sum"`
		W   bool   `json:"w"`
	}
	if json.Unmarshal(result, &rows) != nil {
		return nil, nil, nil
	}
	bars := make([]Bar, 0, len(rows))
	closed := make([]bool, 0, len(rows))
	for _, r := range rows {
		bar, err := gateFutBar(r.T, r.O, r.H, r.L, r.C, cmp.Or(r.A, r.Sum))
		if err != nil {
			return nil, nil, err
		}
		bars = append(bars, bar)
		closed = append(closed, r.W)
	}
	return bars, closed, nil
}

// id is OpenBar's name for Gate's symbol.
func (g Gate) id(symbol string) string {
	if g.Perp {
		return gatePrefix + symbol + ".P"
	}
	return gatePrefix + symbol
}

// gateLengths are the bar lengths Gate has, as OpenBar names them; the rest
// (3m, 2h, 6h, 12h) are made of them by grouping.
var gateLengths = []string{"1m", "5m", "15m", "30m", "1h", "4h", "8h", "1d", "1w", "1M"}

// gateReach is how many bars of a length Gate goes back, a few short of its
// 10000: it answers 400 to a page that begins before them, and the clock
// moves on while one is asked for.
const gateReach = 9990

// gateIntervalNames are Gate's names for OpenBar's bar lengths: the spot's
// week is "7d" and its month "30d".
var gateIntervalNames = map[string]string{
	"1m": "1m", "5m": "5m", "15m": "15m", "30m": "30m",
	"1h": "1h", "4h": "4h", "8h": "8h", "1d": "1d", "1w": "7d", "1M": "30d",
}

func (g Gate) interval(key string) (string, error) {
	if g.Perp && key == "1w" { // the perpetuals' "7d" opens on Thursdays
		return "1w", nil
	}
	if s, ok := gateIntervalNames[key]; ok {
		return s, nil
	}
	return "", fmt.Errorf("gate: no bars of %q", key)
}

// grouping is how bars of interval are made of Gate's, false for its own.
// The perpetuals' months are made of days: their "30d" is thirty days.
func (g Gate) grouping(interval string) (grouping, bool, error) {
	if g.Perp && interval == "1M" {
		return grouping{iv: Interval{1, 'M'}, base: "1d", n: 31, loc: time.UTC}, true, nil
	}
	return groupingOf(interval, gateLengths, time.UTC)
}

// Klines returns up to limit (at most 1000) bars opening at or before end,
// as Binance.Klines.
func (g Gate) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if grp, ok, err := g.grouping(interval); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return grp.klines(ctx, g, symbol, end, limit, 1000)
	}
	iv, err := g.interval(interval)
	if err != nil {
		return nil, err
	}
	length, _ := ParseInterval(interval)
	now := time.Now().UnixMilli()
	last := now
	if end > 0 {
		last = min(end, now)
	}
	limit = min(limit, 1000, int((last-now)/length.Ms())+gateReach)
	if limit <= 0 {
		return nil, nil
	}
	q := url.Values{"interval": {iv}, "limit": {strconv.Itoa(limit)}}
	if end > 0 {
		q.Set("to", strconv.FormatInt(end/1000, 10))
	}
	if g.Perp {
		q.Set("contract", Code(symbol))
		body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/candlesticks?"+q.Encode())
		if err != nil {
			return nil, fmt.Errorf("gate klines: %w", err)
		}
		bars, err := parseGateFutKlines(body)
		if err != nil {
			return nil, fmt.Errorf("gate klines: %w", err)
		}
		// Gate's futures answer with "to" can hold one bar more than limit.
		if len(bars) > limit {
			bars = bars[len(bars)-limit:]
		}
		return bars, nil
	}
	q.Set("currency_pair", Code(symbol))
	body, err := get(ctx, g.HTTP, gateREST+"/spot/candlesticks?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("gate klines: %w", err)
	}
	bars, err := parseGateSpotKlines(body)
	if err != nil {
		return nil, fmt.Errorf("gate klines: %w", err)
	}
	return bars, nil
}

// Each spot row is [time, quote volume, close, high, low, open, base volume,
// closed], time in seconds.
func parseGateSpotKlines(body []byte) ([]Bar, error) {
	var rows [][]string
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	bars := make([]Bar, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			return nil, fmt.Errorf("kline row has %d fields", len(r))
		}
		sec, err := strconv.ParseInt(r[0], 10, 64)
		if err != nil {
			return nil, err
		}
		bar, err := ohlcv(sec*1000, [5]string{r[5], r[3], r[4], r[2], r[6]})
		if err != nil {
			return nil, fmt.Errorf("kline %d: %w", sec, err)
		}
		bars = append(bars, bar)
	}
	return bars, nil
}

// Each perpetual row is {"t": seconds, "o", "h", "l", "c", "sum": quote
// volume, "v": contracts}. The base volume is the quote volume over close.
func parseGateFutKlines(body []byte) ([]Bar, error) {
	var rows []struct {
		T   int64  `json:"t"`
		O   string `json:"o"`
		H   string `json:"h"`
		L   string `json:"l"`
		C   string `json:"c"`
		Sum string `json:"sum"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	bars := make([]Bar, 0, len(rows))
	for _, r := range rows {
		bar, err := gateFutBar(r.T, r.O, r.H, r.L, r.C, r.Sum)
		if err != nil {
			return nil, fmt.Errorf("kline %d: %w", r.T, err)
		}
		bars = append(bars, bar)
	}
	return bars, nil
}

// gateFutBar makes a perpetual's bar from its OHLC and quote volume.
func gateFutBar(sec int64, o, h, l, c, quote string) (Bar, error) {
	closeV, err := strconv.ParseFloat(c, 64)
	if err != nil {
		return Bar{}, err
	}
	qv, err := strconv.ParseFloat(quote, 64)
	if err != nil {
		return Bar{}, err
	}
	base := 0.0
	if closeV > 0 {
		base = qv / closeV
	}
	return ohlcv(sec*1000, [5]string{o, h, l, c, strconv.FormatFloat(base, 'f', -1, 64)})
}

type gatePair struct {
	ID          string `json:"id"`
	Base        string `json:"base"`
	Quote       string `json:"quote"`
	TradeStatus string `json:"trade_status"`
	Precision   int    `json:"precision"`
}

type gateContract struct {
	Name             string `json:"name"`
	OrderPriceRound  string `json:"order_price_round"`
	QuantoMultiplier string `json:"quanto_multiplier"`
	InDelisting      bool   `json:"in_delisting"`
	ContractType     string `json:"contract_type"`
}

func gateSplitContract(name string) (base, quote string) {
	if i := strings.LastIndex(name, "_"); i > 0 && i+1 < len(name) {
		return name[:i], name[i+1:]
	}
	return name, ""
}

// gateQuanto is each perpetual's contract size in its base coin, as Gate's
// contracts answer it. Gate's perpetual order book gives sizes in contracts,
// so the book weighs a level by the contract's quanto_multiplier to match
// Binance's and Bybit's books, which give the base coin.
var gateQuanto = struct {
	sync.Mutex
	at map[string]gateQuantoValue
}{at: map[string]gateQuantoValue{}}

type gateQuantoValue struct {
	mult float64
	at   time.Time
}

// gateQuantoMultiplier is the base coin one contract of code holds. Gate
// changes it rarely, so it is kept for a while.
func gateQuantoMultiplier(ctx context.Context, client *http.Client, code string) (float64, error) {
	gateQuanto.Lock()
	v, ok := gateQuanto.at[code]
	gateQuanto.Unlock()
	if ok && time.Since(v.at) < 10*time.Minute {
		return v.mult, nil
	}
	body, err := get(ctx, client, gateREST+"/futures/usdt/contracts/"+url.PathEscape(code))
	if err != nil {
		return 0, err
	}
	var c gateContract
	if err := json.Unmarshal(body, &c); err != nil {
		return 0, err
	}
	mult, err := strconv.ParseFloat(c.QuantoMultiplier, 64)
	if err != nil || mult <= 0 {
		return 0, fmt.Errorf("contract %s: quanto_multiplier %q", code, c.QuantoMultiplier)
	}
	gateQuanto.Lock()
	gateQuanto.at[code] = gateQuantoValue{mult, time.Now()}
	gateQuanto.Unlock()
	return mult, nil
}

// gateTradingViewName turns TradingView's name for a Gate market into
// OpenBar's: "BTCUSDT" and "BTCUSDT.P" into "GATE:BTC_USDT" and
// "GATE:BTC_USDT.P". A name that already has Gate's underscore stays as it is.
// Longer quotes are matched first so USD1, GUSD and RLUSD do not fall into USD.
func gateTradingViewName(code string) string {
	perp := strings.HasSuffix(code, ".P")
	sym := strings.ToUpper(strings.TrimSuffix(code, ".P"))
	if !strings.Contains(sym, "_") {
		for _, q := range []string{"USDT", "USDC", "FDUSD", "USD1", "GUSD", "RLUSD", "USD", "BTC", "ETH", "BNB", "EUR", "TRY", "DAI"} {
			if strings.HasSuffix(sym, q) && len(sym) > len(q) {
				sym = strings.TrimSuffix(sym, q) + "_" + q
				break
			}
		}
	}
	if perp {
		sym += ".P"
	}
	return gatePrefix + sym
}

func (g Gate) spotSymbol(p gatePair) (Symbol, bool) {
	if p.TradeStatus != "tradable" || p.Base == "" || p.Quote == "" || p.Precision < 0 {
		return Symbol{}, false
	}
	return Symbol{Name: gatePrefix + p.ID, Base: p.Base, Quote: p.Quote, Tick: math.Pow(10, -float64(p.Precision))}, true
}

func (g Gate) perpSymbol(c gateContract) (Symbol, bool) {
	if c.InDelisting || c.Name == "" {
		return Symbol{}, false
	}
	base, quote := gateSplitContract(c.Name)
	tick, err := strconv.ParseFloat(c.OrderPriceRound, 64)
	if err != nil || tick <= 0 {
		return Symbol{}, false
	}
	sym := Symbol{Name: gatePrefix + c.Name + ".P", Base: base, Quote: quote, Tick: tick}
	// Gate marks a perpetual's kind the way Binance's underlyingType does:
	// stocks, indices, metals, commodities, forex, or "" for a coin's.
	switch c.ContractType {
	case "stocks":
		sym.Desc = "股票永续"
	case "metals", "commodities":
		sym.Desc = "商品永续"
	}
	return sym, true
}

// pickGateSymbols returns the symbols named, in that order, from all.
func pickGateSymbols(names []string, all []Symbol) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		i := slices.IndexFunc(all, func(s Symbol) bool { return s.Name == n })
		if i < 0 {
			return nil, fmt.Errorf("gate: no %s", n)
		}
		out = append(out, all[i])
	}
	return out, nil
}

// Symbols looks markets up by name: one by itself, more among them all. One
// unknown name fails the lookup.
func (g Gate) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	if g.Perp {
		if len(names) == 1 {
			body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/contracts/"+url.PathEscape(Code(names[0])))
			if err != nil {
				return nil, fmt.Errorf("gate symbols: %w", err)
			}
			var c gateContract
			if err := json.Unmarshal(body, &c); err != nil {
				return nil, fmt.Errorf("gate symbols: %w", err)
			}
			s, ok := g.perpSymbol(c)
			if !ok {
				return nil, fmt.Errorf("gate: no %s", names[0])
			}
			return []Symbol{s}, nil
		}
		body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/contracts")
		if err != nil {
			return nil, fmt.Errorf("gate symbols: %w", err)
		}
		var cs []gateContract
		if err := json.Unmarshal(body, &cs); err != nil {
			return nil, fmt.Errorf("gate symbols: %w", err)
		}
		all := make([]Symbol, 0, len(cs))
		for _, c := range cs {
			if s, ok := g.perpSymbol(c); ok {
				all = append(all, s)
			}
		}
		return pickGateSymbols(names, all)
	}
	if len(names) == 1 {
		body, err := get(ctx, g.HTTP, gateREST+"/spot/currency_pairs/"+url.PathEscape(Code(names[0])))
		if err != nil {
			return nil, fmt.Errorf("gate symbols: %w", err)
		}
		var p gatePair
		if err := json.Unmarshal(body, &p); err != nil {
			return nil, fmt.Errorf("gate symbols: %w", err)
		}
		s, ok := g.spotSymbol(p)
		if !ok {
			return nil, fmt.Errorf("gate: no %s", names[0])
		}
		return []Symbol{s}, nil
	}
	body, err := get(ctx, g.HTTP, gateREST+"/spot/currency_pairs")
	if err != nil {
		return nil, fmt.Errorf("gate symbols: %w", err)
	}
	var ps []gatePair
	if err := json.Unmarshal(body, &ps); err != nil {
		return nil, fmt.Errorf("gate symbols: %w", err)
	}
	all := make([]Symbol, 0, len(ps))
	for _, p := range ps {
		if s, ok := g.spotSymbol(p); ok {
			all = append(all, s)
		}
	}
	return pickGateSymbols(names, all)
}

// gateTicker builds a Ticker from Gate's 24h last price, change percentage
// and quote volume.
func gateTicker(id, last, changePct, quoteVolume string) (Ticker, error) {
	lastV, err := strconv.ParseFloat(last, 64)
	if err != nil {
		return Ticker{}, fmt.Errorf("ticker %s last: %w", id, err)
	}
	qv, err := strconv.ParseFloat(quoteVolume, 64)
	if err != nil {
		return Ticker{}, fmt.Errorf("ticker %s volume: %w", id, err)
	}
	open := 0.0
	if chg, err := strconv.ParseFloat(changePct, 64); err == nil && chg > -100 && lastV > 0 {
		open = lastV / (1 + chg/100)
	}
	return Ticker{Symbol: id, Open: open, Last: lastV, QuoteVolume: qv}, nil
}

// Tickers returns every market of Gate's that traded in the last day.
func (g Gate) Tickers(ctx context.Context) ([]Ticker, error) {
	if g.Perp {
		body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/tickers")
		if err != nil {
			return nil, fmt.Errorf("gate tickers: %w", err)
		}
		var rows []struct {
			Contract         string `json:"contract"`
			Last             string `json:"last"`
			ChangePercentage string `json:"change_percentage"`
			Volume24hQuote   string `json:"volume_24h_quote"`
			Volume24hSettle  string `json:"volume_24h_settle"`
		}
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, fmt.Errorf("gate tickers: %w", err)
		}
		out := make([]Ticker, 0, len(rows))
		for _, x := range rows {
			t, err := gateTicker(g.id(x.Contract), x.Last, x.ChangePercentage, cmp.Or(x.Volume24hQuote, x.Volume24hSettle))
			if err != nil {
				return nil, err
			}
			if t.QuoteVolume > 0 {
				out = append(out, t)
			}
		}
		return out, nil
	}
	body, err := get(ctx, g.HTTP, gateREST+"/spot/tickers")
	if err != nil {
		return nil, fmt.Errorf("gate tickers: %w", err)
	}
	var rows []struct {
		CurrencyPair     string `json:"currency_pair"`
		Last             string `json:"last"`
		ChangePercentage string `json:"change_percentage"`
		QuoteVolume      string `json:"quote_volume"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("gate tickers: %w", err)
	}
	out := make([]Ticker, 0, len(rows))
	for _, x := range rows {
		t, err := gateTicker(gatePrefix+x.CurrencyPair, x.Last, x.ChangePercentage, x.QuoteVolume)
		if err != nil {
			return nil, err
		}
		if t.QuoteVolume > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// Funding asks for a perpetual's mark price and funding.
func (g Gate) Funding(ctx context.Context, symbol string) (Funding, error) {
	if !g.Perp {
		return Funding{}, fmt.Errorf("gate: %s is no perpetual", symbol)
	}
	code := Code(symbol)
	body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/tickers?contract="+url.QueryEscape(code))
	if err != nil {
		return Funding{}, fmt.Errorf("gate funding: %w", err)
	}
	var rows []struct {
		MarkPrice   string `json:"mark_price"`
		IndexPrice  string `json:"index_price"`
		FundingRate string `json:"funding_rate"`
	}
	if err := json.Unmarshal(body, &rows); err != nil || len(rows) != 1 {
		return Funding{}, fmt.Errorf("gate funding: no ticker for %s", symbol)
	}
	cbody, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/contracts/"+url.PathEscape(code))
	if err != nil {
		return Funding{}, fmt.Errorf("gate funding: %w", err)
	}
	var c struct {
		NextApply int64 `json:"funding_next_apply"`
		Interval  int64 `json:"funding_interval"`
	}
	if err := json.Unmarshal(cbody, &c); err != nil {
		return Funding{}, fmt.Errorf("gate funding: %w", err)
	}
	var f Funding
	f.Mark, _ = strconv.ParseFloat(rows[0].MarkPrice, 64)
	f.Index, _ = strconv.ParseFloat(rows[0].IndexPrice, 64)
	f.Rate, _ = strconv.ParseFloat(rows[0].FundingRate, 64)
	f.Next = c.NextApply * 1000
	if c.Interval > 0 {
		f.Hours = float64(c.Interval) / 3600
	}
	return f, nil
}

// gateWSMessage is what Gate's streams send: a subscription's answer or an
// update's result.
type gateWSMessage struct {
	Channel string          `json:"channel"`
	Event   string          `json:"event"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// gateBadArgument is Gate's error for a subscription to a market it has not.
const gateBadArgument = 2

// gateFutTicker is one row of a futures.tickers update.
type gateFutTicker struct {
	Contract         string `json:"contract"`
	Last             string `json:"last"`
	ChangePercentage string `json:"change_percentage"`
	Volume24hQuote   string `json:"volume_24h_quote"`
	Volume24hSettle  string `json:"volume_24h_settle"`
}

// gateFutTickerRows decodes a futures.tickers update. Gate sends an array of
// tickers (one per subscribed contract); a bare object is accepted too.
func gateFutTickerRows(result []byte) ([]gateFutTicker, error) {
	var rows []gateFutTicker
	if err := json.Unmarshal(result, &rows); err == nil {
		return rows, nil
	}
	var one gateFutTicker
	if err := json.Unmarshal(result, &one); err != nil {
		return nil, err
	}
	return []gateFutTicker{one}, nil
}

// ping keeps a connection open: Gate closes one it has sent nothing on for a
// minute, as on a quiet pair's.
func (g Gate) ping() any {
	if g.Perp {
		return map[string]string{"channel": "futures.ping"}
	}
	return map[string]string{"channel": "spot.ping"}
}

// Stream follows the current bar as Binance.Stream does. Gate's spot and
// perpetual candlesticks come over separate websocket hosts.
func (g Gate) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if grp, ok, err := g.grouping(interval); err != nil || ok {
		if err != nil {
			return err
		}
		return grp.stream(ctx, g, symbol, fn)
	}
	iv, err := g.interval(interval)
	if err != nil {
		return err
	}
	channel, wsURL := "spot.candlesticks", gateWS
	if g.Perp {
		channel, wsURL = "futures.candlesticks", gateFutWS
	}
	if g.ws != "" {
		wsURL = g.ws
	}
	sub := map[string]any{
		"time":    time.Now().Unix(),
		"channel": channel,
		"event":   "subscribe",
		"payload": []any{iv, Code(symbol)},
	}
	err = subscribe(ctx, g.HTTP, wsURL, []any{sub}, g.ping(), func(data []byte) error {
		var m gateWSMessage
		if err := json.Unmarshal(data, &m); err != nil {
			return nil
		}
		if m.Error != nil {
			return fmt.Errorf("gate %s: %s", m.Channel, m.Error.Message)
		}
		if m.Channel != channel || m.Event != "update" {
			return nil
		}
		at := time.Now().UnixMilli()
		if g.Perp {
			bars, closed, err := gateFutStreamUpdates(m.Result)
			if err != nil {
				return err
			}
			for i, bar := range bars {
				fn(bar, closed[i], at)
			}
			return nil
		}
		var r struct {
			T string `json:"t"`
			O string `json:"o"`
			H string `json:"h"`
			L string `json:"l"`
			C string `json:"c"`
			A string `json:"a"` // base volume
			W bool   `json:"w"`
		}
		if err := json.Unmarshal(m.Result, &r); err != nil {
			return nil
		}
		sec, err := strconv.ParseInt(r.T, 10, 64)
		if err != nil {
			return nil
		}
		bar, err := ohlcv(sec*1000, [5]string{r.O, r.H, r.L, r.C, r.A})
		if err != nil {
			return err
		}
		fn(bar, r.W, at)
		return nil
	})
	return fmt.Errorf("gate stream: %w", err)
}

// Watch follows the markets' last 24 hours as Binance.Watch does.
func (g Gate) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	channel, wsURL := "spot.tickers", gateWS
	if g.Perp {
		channel, wsURL = "futures.tickers", gateFutWS
	}
	if g.ws != "" {
		wsURL = g.ws
	}
	now := time.Now().Unix()
	subs := make([]any, 0, len(symbols))
	for _, s := range symbols {
		subs = append(subs, map[string]any{
			"time":    now,
			"channel": channel,
			"event":   "subscribe",
			"payload": []any{Code(s)},
		})
	}
	err := subscribe(ctx, g.HTTP, wsURL, subs, g.ping(), func(data []byte) error {
		var m gateWSMessage
		if err := json.Unmarshal(data, &m); err != nil {
			return nil
		}
		if m.Error != nil {
			if m.Event == "subscribe" && m.Error.Code == gateBadArgument { // a pair delisted: the others go on
				return nil
			}
			return fmt.Errorf("gate %s: %s", m.Channel, m.Error.Message)
		}
		if m.Channel != channel || m.Event != "update" {
			return nil
		}
		if g.Perp {
			rows, err := gateFutTickerRows(m.Result)
			if err != nil {
				return nil
			}
			for _, r := range rows {
				t, err := gateTicker(g.id(r.Contract), r.Last, r.ChangePercentage, cmp.Or(r.Volume24hQuote, r.Volume24hSettle))
				if err == nil {
					fn(t)
				}
			}
			return nil
		}
		var r struct {
			CurrencyPair     string `json:"currency_pair"`
			Last             string `json:"last"`
			ChangePercentage string `json:"change_percentage"`
			QuoteVolume      string `json:"quote_volume"`
		}
		if err := json.Unmarshal(m.Result, &r); err != nil {
			return nil
		}
		t, err := gateTicker(gatePrefix+r.CurrencyPair, r.Last, r.ChangePercentage, r.QuoteVolume)
		if err == nil {
			fn(t)
		}
		return nil
	})
	return fmt.Errorf("gate watch: %w", err)
}

// StreamBook calls fn with the market's whole order book as it changes. Gate's
// book is read as a fresh snapshot every gateBookEvery, each handed over
// whole, rather than followed diff by diff.
func (g Gate) StreamBook(ctx context.Context, symbol string, fn func(*Book)) error {
	const gateBookEvery = 400 * time.Millisecond
	code := Code(symbol)
	for {
		bids, asks, id, err := g.bookSnapshot(ctx, code)
		if err != nil {
			return err
		}
		fn(&Book{Bids: bids, Asks: asks, ID: id})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gateBookEvery):
		}
	}
}

// bookSnapshot reads Gate's order book: prices to quantities in the base
// coin, as Binance's and Bybit's books give theirs. Gate's perpetual book
// gives sizes in contracts, so each is times the contract's multiplier.
func (g Gate) bookSnapshot(ctx context.Context, code string) (bids, asks map[float64]float64, id int64, err error) {
	if g.Perp {
		mult, err := gateQuantoMultiplier(ctx, g.HTTP, code)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("gate perp book: %w", err)
		}
		body, err := get(ctx, g.HTTP, gateREST+"/futures/usdt/order_book?contract="+url.QueryEscape(code)+"&limit=100")
		if err != nil {
			return nil, nil, 0, fmt.Errorf("gate perp book: %w", err)
		}
		var r struct {
			Current float64 `json:"current"`
			Asks    []struct {
				P string `json:"p"`
				S int64  `json:"s"`
			} `json:"asks"`
			Bids []struct {
				P string `json:"p"`
				S int64  `json:"s"`
			} `json:"bids"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, nil, 0, fmt.Errorf("gate perp book: %w", err)
		}
		bids, asks = map[float64]float64{}, map[float64]float64{}
		for _, x := range r.Bids {
			if p, e := strconv.ParseFloat(x.P, 64); e == nil && x.S > 0 {
				bids[p] = float64(x.S) * mult
			}
		}
		for _, x := range r.Asks {
			if p, e := strconv.ParseFloat(x.P, 64); e == nil && x.S > 0 {
				asks[p] = float64(x.S) * mult
			}
		}
		return bids, asks, int64(r.Current * 1000), nil
	}
	body, err := get(ctx, g.HTTP, gateREST+"/spot/order_book?currency_pair="+url.QueryEscape(code)+"&limit=100&with_id=true")
	if err != nil {
		return nil, nil, 0, fmt.Errorf("gate book: %w", err)
	}
	var r struct {
		ID   int64      `json:"id"`
		Asks [][]string `json:"asks"`
		Bids [][]string `json:"bids"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, nil, 0, fmt.Errorf("gate book: %w", err)
	}
	bids, asks = map[float64]float64{}, map[float64]float64{}
	put := func(rows [][]string, dst map[float64]float64) {
		for _, row := range rows {
			if len(row) < 2 {
				continue
			}
			p, ep := strconv.ParseFloat(row[0], 64)
			q, eq := strconv.ParseFloat(row[1], 64)
			if ep == nil && eq == nil && q > 0 {
				dst[p] = q
			}
		}
	}
	put(r.Bids, bids)
	put(r.Asks, asks)
	return bids, asks, r.ID, nil
}

// gateDepth reads Gate's L2 order book snapshot as OrderBook, for the order
// book panel and the depth panel.
func gateDepth(ctx context.Context, client *http.Client, sym string, limit int) (OrderBook, error) {
	g := Gate{HTTP: client, Perp: IsPerp(sym)}
	bids, asks, _, err := g.bookSnapshot(ctx, Code(sym))
	if err != nil {
		return OrderBook{}, err
	}
	levels := func(m map[float64]float64, desc bool) []DepthLevel {
		out := make([]DepthLevel, 0, len(m))
		for p, q := range m {
			out = append(out, DepthLevel{Price: p, Qty: q})
		}
		slices.SortFunc(out, func(a, b DepthLevel) int {
			if desc {
				return cmp.Compare(b.Price, a.Price)
			}
			return cmp.Compare(a.Price, b.Price)
		})
		if limit > 0 && len(out) > limit {
			out = out[:limit]
		}
		cum := 0.0
		for i := range out {
			cum += out[i].Qty
			out[i].Total = cum
		}
		return out
	}
	return OrderBook{
		Symbol:    sym,
		Bids:      levels(bids, true),
		Asks:      levels(asks, false),
		UpdatedAt: time.Now().UnixMilli(),
	}, nil
}
