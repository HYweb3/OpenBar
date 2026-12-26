package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"candle/lang"
)

// MT5 reads every market of a MetaTrader 5 terminal through mt5_bridge.py
// (tools/mt5_bridge), a small server that runs on the same computer as the
// terminal and answers on localhost: the terminal's symbols, their candles
// in the terminal's own timeframes, and their live bars and quotes. A
// market is named "MT5:EURUSD" for the terminal's "EURUSD", whatever suffix
// its broker gives it ("EURUSD.a", "XAUUSDm", "#AAPL"). Bars and prices are
// the bid, as MT5's charts show them; a market with no bid (an exchange's
// stock) is its last price. Volume is MT5's tick volume.
type MT5 struct {
	Base string // the bridge's address; "" is MT5DefaultBase
}

const (
	// MT5DefaultBase is where mt5_bridge.py listens unless told otherwise.
	MT5DefaultBase = "http://127.0.0.1:8765"
	mt5Prefix      = "MT5:"
	mt5Page        = 5000 // the most candles one request takes
)

// IsMT5 is whether OpenBar's name for a market is one of the terminal's.
func IsMT5(id string) bool { return strings.HasPrefix(id, mt5Prefix) }

// MT5Name is OpenBar's name for the terminal's symbol.
func MT5Name(code string) string { return mt5Prefix + code }

func mt5Code(id string) (string, error) {
	code, ok := strings.CutPrefix(id, mt5Prefix)
	if !ok || code == "" {
		return "", fmt.Errorf("mt5: %q is not an MT5 market", id)
	}
	return code, nil
}

// The bridge is on this computer: no proxy, whatever the system's is.
var (
	mt5Transport = &http.Transport{Proxy: nil}
	mt5HTTP      = &http.Client{Transport: mt5Transport, Timeout: 30 * time.Second}
	mt5Sockets   = &http.Client{Transport: mt5Transport} // no Timeout: a stream lives long
)

func (m MT5) base() string { return strings.TrimRight(cmp.Or(m.Base, MT5DefaultBase), "/") }

func (m MT5) offline() error {
	return errors.New(lang.F("连不上 MT5 桥接程序（%s）：先打开 MT5 并登录，再运行 mt5_bridge.py", m.base()))
}

// call is a GET of the bridge; an answer of the bridge's own (a bad symbol,
// the terminal not logged in) keeps what it said.
func (m MT5) call(ctx context.Context, path string, q url.Values) ([]byte, error) {
	u := m.base() + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, err := get(ctx, mt5HTTP, u)
	if err != nil {
		var se *StatusError
		if errors.As(err, &se) || ctx.Err() != nil {
			return nil, mt5Answer(err)
		}
		return nil, m.offline()
	}
	return body, nil
}

// mt5Answer is the bridge's error text, {"error": "..."}, in place of the
// whole response.
func mt5Answer(err error) error {
	var se *StatusError
	if !errors.As(err, &se) {
		return err
	}
	_, body, ok := strings.Cut(se.Text, ": ")
	var e struct {
		Error string `json:"error"`
	}
	if ok && json.Unmarshal([]byte(body), &e) == nil && e.Error != "" {
		return fmt.Errorf("mt5: %s", e.Error)
	}
	return err
}

// mt5Frames are MT5's own timeframes, by OpenBar's bar size; the other sizes
// are made of these.
var mt5Frames = map[string]string{
	"1m": "M1", "2m": "M2", "3m": "M3", "4m": "M4", "5m": "M5", "6m": "M6", "10m": "M10", "12m": "M12", "15m": "M15", "20m": "M20", "30m": "M30",
	"1h": "H1", "2h": "H2", "3h": "H3", "4h": "H4", "6h": "H6", "8h": "H8", "12h": "H12",
	"1d": "D1", "1w": "W1", "1M": "MN1",
}

// mt5Bases are the timeframes the other sizes are made of. Hours are made of
// single ones: the terminal's 2 hours and up open by the broker's day, which
// is not UTC's.
var mt5Bases = []string{"1m", "2m", "3m", "4m", "5m", "6m", "10m", "12m", "15m", "20m", "30m", "1h", "1d", "1w", "1M"}

// mt5Grouping is how bars of interval are made, false for one the terminal
// has. A broker's day opens at its own midnight, hours from UTC's, and its
// week on a Sunday: half a day on, a day and a half for a week, each is on
// the date it is of.
func mt5Grouping(interval string) (grouping, bool, error) {
	if mt5Frames[interval] != "" {
		return grouping{}, false, nil
	}
	g, _, err := groupingOf(interval, mt5Bases, time.UTC)
	switch g.iv.Unit {
	case 'd', 'M':
		g.shift = 12 * 3_600_000
	case 'w':
		g.shift = 36 * 3_600_000
	}
	return g, true, err
}

// Klines returns up to limit bars opening at or before end (the newest when
// end is 0), oldest first, made of the terminal's own timeframes where it
// has none of interval.
func (m MT5) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	if g, ok, err := mt5Grouping(interval); err != nil || ok {
		if err != nil {
			return nil, err
		}
		return g.klines(ctx, m, symbol, end, limit, mt5Page)
	}
	code, err := mt5Code(symbol)
	if err != nil {
		return nil, err
	}
	q := url.Values{
		"symbol": {code},
		"tf":     {mt5Frames[interval]},
		"count":  {strconv.Itoa(min(max(limit, 1), mt5Page))},
	}
	if end > 0 {
		q.Set("to", strconv.FormatInt(end, 10))
	}
	body, err := m.call(ctx, "/candles", q)
	if err != nil {
		return nil, err
	}
	bars, err := parseMT5Candles(body)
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

// mt5Bar is a candle as the bridge sends it: t is the open in Unix
// milliseconds, UTC.
type mt5Bar struct {
	T int64   `json:"t"`
	O float64 `json:"o"`
	H float64 `json:"h"`
	L float64 `json:"l"`
	C float64 `json:"c"`
	V float64 `json:"v"`
}

func (b mt5Bar) bar() Bar { return Bar{T: b.T, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V} }

func parseMT5Candles(body []byte) ([]Bar, error) {
	var got struct {
		Candles []mt5Bar `json:"candles"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, fmt.Errorf("mt5 candles: %w", err)
	}
	bars := make([]Bar, 0, len(got.Candles))
	for _, c := range got.Candles {
		if c.T <= 0 || len(bars) > 0 && bars[len(bars)-1].T >= c.T {
			continue
		}
		bars = append(bars, c.bar())
	}
	return bars, nil
}

// socket is a WebSocket of the bridge, path on its address.
func (m MT5) socket(ctx context.Context, path string, q url.Values) (*websocket.Conn, error) {
	u := m.base() + path + "?" + q.Encode()
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + u[len("https://"):]
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + u[len("http://"):]
	}
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: mt5Sockets})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, m.offline()
	}
	conn.SetReadLimit(1 << 20)
	return conn, nil
}

// Stream follows symbol's bars of interval: the terminal's own bar forming
// and the one it just closed, so bars, volumes and time grid are the
// terminal's, not made again from ticks.
func (m MT5) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	if g, ok, err := mt5Grouping(interval); err != nil || ok {
		if err != nil {
			return err
		}
		return g.stream(ctx, m, symbol, fn)
	}
	code, err := mt5Code(symbol)
	if err != nil {
		return err
	}
	conn, err := m.socket(ctx, "/ws/bars", url.Values{"symbol": {code}, "tf": {mt5Frames[interval]}})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	for {
		var msg struct {
			mt5Bar
			Closed bool   `json:"closed"`
			At     int64  `json:"at"`
			Error  string `json:"error"`
		}
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return nil
			}
			return err
		}
		if msg.Error != "" {
			return fmt.Errorf("mt5: %s", msg.Error)
		}
		if msg.T <= 0 || msg.C <= 0 || math.IsNaN(msg.C) {
			continue
		}
		fn(msg.bar(), msg.Closed, cmp.Or(msg.At, time.Now().UnixMilli()))
	}
}

// mt5Quote is a message of the quotes stream.
type mt5Quote struct {
	Symbol string  `json:"s"`
	Price  float64 `json:"p"` // the bid, or the last price where there is no bid
	Open   float64 `json:"o"` // the day's open, 0 unknown
	At     int64   `json:"t"`
	Error  string  `json:"error"`
}

// Watch calls fn with each market's price as the bridge sees it change.
func (m MT5) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	codes := make([]string, 0, len(symbols))
	for _, s := range symbols {
		code, err := mt5Code(s)
		if err != nil {
			return err
		}
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		return nil
	}
	conn, err := m.socket(ctx, "/ws/quotes", url.Values{"symbols": {strings.Join(codes, ",")}})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	for {
		var q mt5Quote
		if err := wsjson.Read(ctx, conn, &q); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return nil
			}
			return err
		}
		if q.Error != "" {
			return fmt.Errorf("mt5: %s", q.Error)
		}
		if q.Symbol == "" || q.Price <= 0 || math.IsNaN(q.Price) {
			continue
		}
		fn(Ticker{Symbol: MT5Name(q.Symbol), Open: q.Open, Last: q.Price})
	}
}

// mt5Info is a symbol as the bridge lists it.
type mt5Info struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Path        string  `json:"path"` // where the broker files it: "Forex\Majors\EURUSD"
	Digits      int     `json:"digits"`
	TickSize    float64 `json:"tick_size"`
	Quote       string  `json:"quote"` // the currency its profit is in
}

func (i mt5Info) tick() float64 {
	if i.TickSize > 0 {
		return i.TickSize
	}
	return math.Pow(10, -float64(i.Digits))
}

// Symbols looks the terminal's symbols up: what they read as and the step of
// their prices.
func (m MT5) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		code, err := mt5Code(n)
		if err != nil {
			return nil, err
		}
		body, err := m.call(ctx, "/symbol", url.Values{"name": {code}})
		if err != nil {
			return nil, err
		}
		var in mt5Info
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, fmt.Errorf("mt5 symbol: %w", err)
		}
		out = append(out, Symbol{Name: MT5Name(code), Base: code, Quote: in.Quote, Tick: in.tick(), Desc: in.Description})
	}
	return out, nil
}

// MT5List is every symbol the terminal's server has, for the search: the
// ones in its Market Watch and the rest. Its Alias is the broker's own
// folder for it ("Forex\Majors"), so a search for "crypto" or "indices"
// finds what the broker files there. A terminal not logged in has none.
func MT5List(ctx context.Context, m MT5) ([]Instrument, error) {
	body, err := m.call(ctx, "/symbols", nil)
	if err != nil {
		return nil, err
	}
	var got struct {
		Symbols []mt5Info `json:"symbols"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return nil, fmt.Errorf("mt5 symbols: %w", err)
	}
	if len(got.Symbols) == 0 {
		return nil, errors.New(lang.T("MT5 里没有品种：请先登录账户"))
	}
	out := make([]Instrument, 0, len(got.Symbols))
	for _, s := range got.Symbols {
		if s.Name == "" {
			continue
		}
		out = append(out, Instrument{ID: MT5Name(s.Name), Code: s.Name, Name: s.Description, Alias: strings.ReplaceAll(s.Path, `\`, " "), Venue: "MT5", Tick: s.tick()})
	}
	return out, nil
}
