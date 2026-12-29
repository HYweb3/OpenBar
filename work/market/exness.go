package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"candle/exness"
	"candle/lang"
)

// Exness reads an Exness trading account's market data through its Trader
// API 1.0.2: the account's instruments, their candles and their live ticks,
// named "EXNESS:XAUUSD" for the account's "XAUUSD". The credentials are the
// Exness trading account's, kept with the other exchange accounts; API is
// nil while there is none. Bars and prices are the bid, as the candles'
// default price type is.
type Exness struct {
	API *exness.Client
}

const (
	exnessPrefix = "EXNESS:"
	exnessPage   = 1000 // the most candles one request takes
)

// IsExness is whether OpenBar's name for a market is one of Exness's.
func IsExness(id string) bool { return strings.HasPrefix(id, exnessPrefix) }

// ExnessName is OpenBar's name for the account's instrument code.
func ExnessName(code string) string { return exnessPrefix + code }

func exnessCode(id string) (string, error) {
	code, ok := strings.CutPrefix(id, exnessPrefix)
	if !ok || code == "" || strings.ContainsAny(code, "/?#& ") {
		return "", fmt.Errorf("exness: %q is not an Exness market", id)
	}
	return code, nil
}

func (e Exness) api() (*exness.Client, error) {
	if e.API == nil || !e.API.Creds.Ready() {
		return nil, errors.New(lang.T("还没有配置 Exness：请在「交易所 API」里添加 Exness 账户（Gateway 地址、账户 ID、API Key 和签名私钥）"))
	}
	return e.API, nil
}

// exnessFrames are the candle timeframes the API has, by OpenBar's bar size;
// the other sizes are made of these.
var exnessFrames = map[string]string{
	"1s": "S1", "5s": "S5", "15s": "S15", "1m": "M1", "3m": "M3", "5m": "M5", "10m": "M10", "15m": "M15", "30m": "M30",
	"1h": "H1", "2h": "H2", "4h": "H4", "1d": "D1", "1w": "W1", "1M": "MN",
}

var exnessLengths = []string{"1s", "5s", "15s", "1m", "3m", "5m", "10m", "15m", "30m", "1h", "2h", "4h", "1d", "1w", "1M"}

// Klines returns up to limit bars opening at or before end (the newest when
// end is 0), oldest first, made of the API's own timeframes where it has
// none of interval.
func (e Exness) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := groupingOf(interval, exnessLengths, time.UTC); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, e, symbol, end, limit, exnessPage)
	}
	api, err := e.api()
	if err != nil {
		return nil, err
	}
	code, err := exnessCode(symbol)
	if err != nil {
		return nil, err
	}
	from := time.Now()
	if end > 0 {
		from = time.UnixMilli(end)
	}
	q := url.Values{
		"instrument": {code},
		"timeframe":  {exnessFrames[interval]},
		"from":       {from.UTC().Format("2006-01-02T15:04:05+00:00")},
		"count":      {strconv.Itoa(-min(max(limit, 1), exnessPage))},
	}
	body, err := api.Do(ctx, "GET", api.Account("/v1/market-data", "/candles?"+q.Encode()), nil, "")
	if err != nil {
		return nil, err
	}
	bars, err := parseExnessCandles(body)
	if err != nil {
		return nil, err
	}
	if end > 0 {
		for len(bars) > 0 && bars[len(bars)-1].T > end {
			bars = bars[:len(bars)-1]
		}
	}
	return bars[max(len(bars)-limit, 0):], nil
}

// exnessOHLC is a candle's prices, of one side.
type exnessOHLC struct {
	Open  float64 `json:"open"`
	High  float64 `json:"high"`
	Low   float64 `json:"low"`
	Close float64 `json:"close"`
}

func parseExnessCandles(body []byte) ([]Bar, error) {
	var got struct {
		Candles []struct {
			Time string `json:"time"`
			exnessOHLC
			Bid    *exnessOHLC `json:"bid"` // price_type=both
			Volume float64     `json:"volume"`
		} `json:"candles"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, fmt.Errorf("exness candles: %w", err)
	}
	bars := make([]Bar, 0, len(got.Candles))
	for _, c := range got.Candles {
		t, err := time.Parse(time.RFC3339Nano, c.Time)
		if err != nil {
			return nil, fmt.Errorf("exness candles: %w", err)
		}
		p := c.exnessOHLC
		if c.Bid != nil {
			p = *c.Bid
		}
		if len(bars) > 0 && bars[len(bars)-1].T >= t.UnixMilli() {
			continue
		}
		bars = append(bars, Bar{T: t.UnixMilli(), O: p.Open, H: p.High, L: p.Low, C: p.Close, V: c.Volume})
	}
	return bars, nil
}

// Stream follows symbol's bars of interval as its ticks come: the bar
// forming grows with each bid, and closes as a tick opens the next.
func (e Exness) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := groupingOf(interval, exnessLengths, time.UTC); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, e, symbol, fn)
	}
	code, err := exnessCode(symbol)
	if err != nil {
		return err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("exness: no %s bars", interval)
	}
	seed, err := e.Klines(ctx, symbol, interval, 0, 1)
	if err != nil {
		return err
	}
	var cur Bar
	open := len(seed) > 0
	if open {
		cur = seed[len(seed)-1]
	}
	return e.ticks(ctx, []string{code}, func(_ string, bid float64, at int64) {
		k := iv.bucket(at, time.UTC, false)
		switch {
		case open && k < cur.T: // older than the bar forming
			return
		case !open || k > cur.T:
			if open {
				fn(cur, true, at)
			}
			cur, open = Bar{T: k, O: bid, H: bid, L: bid, C: bid}, true
		default:
			cur.H, cur.L, cur.C = max(cur.H, bid), min(cur.L, bid), bid
		}
		cur.V++
		fn(cur, false, at)
	})
}

// exnessTick is a message of the ticks stream: a tick, or the reply to the
// subscribe, of code 200 when it is taken.
type exnessTick struct {
	Instrument   string  `json:"instrument"`
	Bid          float64 `json:"bid"`
	Ask          float64 `json:"ask"`
	Timestamp    string  `json:"timestamp"`
	Code         int     `json:"code"`
	ErrorMessage string  `json:"error_message"`
	Description  string  `json:"description"`
}

// ticks subscribes to codes' ticks on a signed WebSocket and hands each
// instrument's bid and time to fn, until ctx ends or the socket does.
func (e Exness) ticks(ctx context.Context, codes []string, fn func(code string, bid float64, at int64)) error {
	api, err := e.api()
	if err != nil {
		return err
	}
	conn, err := api.Dial(ctx, api.Account("/v1/server-events", "/ws/ticks"))
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	sub := map[string]any{"id": "openbar-ticks", "subscribe": map[string]any{"event": "ticks", "instruments": codes, "send-last-ticks-on-subscribe": true}}
	if err := wsjson.Write(ctx, conn, sub); err != nil {
		return err
	}
	for {
		var t exnessTick
		if err := wsjson.Read(ctx, conn, &t); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return nil
			}
			return err
		}
		// The gateway answers the subscribe with a control frame
		// {"code":200,"id":...} before any tick. Code 200 is success, not an
		// error: treating every non-zero code as a failure makes Watch return
		// immediately with no quotes, leaving Exness prices blank in the
		// watchlist. Only a real error (message/description, or a code that is
		// neither the 0 of a tick nor the 200 of an ack) is an error.
		if t.ErrorMessage != "" || t.Description != "" || (t.Code != 0 && t.Code != 200) {
			return &exness.Error{Code: t.Code, Name: t.ErrorMessage, Description: t.Description}
		}
		if t.Instrument == "" || t.Bid <= 0 || math.IsNaN(t.Bid) {
			continue
		}
		at := time.Now().UnixMilli()
		if ts, err := time.Parse(time.RFC3339Nano, t.Timestamp); err == nil {
			at = ts.UnixMilli()
		}
		fn(t.Instrument, t.Bid, at)
	}
}

// Symbols looks the account's instruments up: what they read as and the
// step of their prices, from each one's trading conditions.
func (e Exness) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	api, err := e.api()
	if err != nil {
		return nil, err
	}
	var out []Symbol
	for _, n := range names {
		code, err := exnessCode(n)
		if err != nil {
			return nil, err
		}
		body, err := api.Do(ctx, "GET", api.Account("/v1/configuration", "/instruments/"+url.PathEscape(code)+"/conditions"), nil, "")
		if err != nil {
			return nil, err
		}
		var c struct {
			Description   string `json:"description"`
			QuoteCurrency string `json:"quote_currency"`
			PointDigits   *int   `json:"point_digits"`
		}
		if err := json.Unmarshal(body, &c); err != nil {
			return nil, fmt.Errorf("exness conditions: %w", err)
		}
		s := Symbol{Name: ExnessName(code), Base: code, Quote: c.QuoteCurrency, Desc: c.Description}
		if c.PointDigits != nil {
			s.Tick = math.Pow(10, -float64(*c.PointDigits))
		}
		out = append(out, s)
	}
	return out, nil
}

// Watch calls fn with each market's bid as the ticks stream brings it.
func (e Exness) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	codes := make([]string, 0, len(symbols))
	for _, s := range symbols {
		code, err := exnessCode(s)
		if err != nil {
			return err
		}
		codes = append(codes, code)
	}
	return e.ticks(ctx, codes, func(code string, bid float64, _ int64) {
		fn(Ticker{Symbol: ExnessName(code), Last: bid})
	})
}

// ExnessList is the instruments the account may trade, for the search.
func ExnessList(ctx context.Context, e Exness) ([]Instrument, error) {
	api, err := e.api()
	if err != nil {
		return nil, err
	}
	body, err := api.Do(ctx, "GET", api.Account("/v1/configuration", "/instruments?tradable_only=true"), nil, "")
	if err != nil {
		return nil, err
	}
	var got struct {
		Instruments []string `json:"instruments"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, fmt.Errorf("exness instruments: %w", err)
	}
	out := make([]Instrument, 0, len(got.Instruments))
	for _, n := range got.Instruments {
		if n != "" {
			out = append(out, Instrument{ID: ExnessName(n), Code: n, Venue: "Exness"})
		}
	}
	return out, nil
}
