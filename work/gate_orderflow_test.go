package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"candle/deriv"
	"candle/market"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestGateIndicatorAvailability(t *testing.T) {
	a := testApp()
	for _, symbol := range []string{"GATE:BTC_USDT", "GATE:BTC_USDT.P"} {
		a.symbol = symbol
		derivatives := symbol == "GATE:BTC_USDT.P"
		for _, kind := range indKinds {
			status, ok := kind.live.(liveStatus)
			if kind.category != "订单流" || !ok {
				continue
			}
			info, enabled := status.status(a)
			_, readsOI := kind.live.(derivReader)
			_, readsLiq := kind.live.(liqReader)
			want := derivatives || !readsOI && !readsLiq && kind.key != "liqmap"
			if enabled != want {
				t.Errorf("%s %s enabled = %v (%s), want %v", symbol, kind.key, enabled, info, want)
			}
		}
		_, hasTrades := a.tradesOf(symbol)
		_, hasOI := a.derivsOf(symbol)
		_, hasLiq := a.liqsOf(symbol)
		if !hasTrades || hasOI != derivatives || hasLiq != derivatives {
			t.Errorf("%s: trades=%v OI=%v liquidations=%v", symbol, hasTrades, hasOI, hasLiq)
		}
	}
	newTester(a, true)
}

// Open interest that came in during a bar is entered at that bar's price, as
// that bar's takers' side.
func TestGateLiquidationMapAlignment(t *testing.T) {
	const at = 1_790_000_100 // a multiple of 5 minutes
	client := &http.Client{Transport: tradingViewTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"quanto_multiplier":"1"}`
		switch path.Base(r.URL.Path) {
		case "candlesticks":
			body = fmt.Sprintf(`[{"t":%d,"o":"100","h":"100.1","l":"99.9","c":"100","sum":"1000"},{"t":%d,"o":"100","h":"100.1","l":"99.9","c":"100","sum":"1000"},{"t":%d,"o":"100","h":"100.1","l":"99.9","c":"100","sum":"1000"}]`, at, at+300, at+600)
		case "contract_stats":
			body = fmt.Sprintf(`[{"time":%d,"open_interest":"100","long_taker_size":1,"short_taker_size":1},{"time":%d,"open_interest":"300","long_taker_size":10,"short_taker_size":0},{"time":%d,"open_interest":"300","long_taker_size":0,"short_taker_size":10}]`, at, at+300, at+600)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	m, err := loadLiqMap(context.Background(), market.Gate{HTTP: client, Perp: true}, "GATE:ALIGN_USDT.P", liqMapWindows[0])
	if err != nil || len(m.Times) == 0 {
		t.Fatalf("map %+v, %v", m, err)
	}
	var long, short float32
	for i := range m.Long {
		long, short = long+m.Long[i], short+m.Short[i]
	}
	if long <= 0 || short != 0 {
		t.Fatalf("the buyers' bar left longs %v and shorts %v, want longs only", long, short)
	}
}

func TestGateLiquidationProfileToggle(t *testing.T) {
	a := testApp()
	a.symbol = "GATE:BTC_USDT.P"
	a.indicators = []indicator{{Kind: "liqmap", Params: []float64{1, 0}}}
	m := deriv.Map{Times: []int64{1}, Range: deriv.Range{Min: 10, Max: 12}, Bins: 2, Scale: 10, Long: []float32{8, 0}, Short: []float32{0, 10}}
	a.lmap = &liqMapState{sym: a.symbol, gen: a.gen, win: 1, m: compactLiqMap(m)}
	render := func(show float64) []byte {
		a.indicators[0].Params[1] = show
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(100), s.Height(30)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, s.Hex("#252525"), 0)
				a.drawLiqProfile(p, r, func(v float64) float32 { return float32(12-v) * 10 }, palette{down: s.Hex("#fb5252"), up: s.Hex("#38b192")})
			})
		}, 100, 30)
		tt.Frame()
		return tt.Image().Pix
	}
	if bytes.Equal(render(0), render(1)) {
		t.Fatal("liquidation distribution option did not change the chart")
	}
}

func TestGateSmallPricePrecision(t *testing.T) {
	a := testApp()
	const symbol = "GATE:PEPE_USDT.P"
	a.infos[symbol] = market.Symbol{Name: symbol, Tick: 0.0000000001}
	a.symbol = symbol
	const price = 0.0000039
	if d := a.chartDecimals(price); d != 10 {
		t.Errorf("Gate price-axis precision = %d, want 10", d)
	}
	if got := a.commaPrice(symbol, price); got != "0.0000039000" {
		t.Errorf("Gate price label = %s", got)
	}
}

func TestLiquidationBrightness(t *testing.T) {
	a := testApp()
	a.indicators = []indicator{{Kind: "liqmap", Params: []float64{1}}}
	if brightness := a.liqMapBrightness(); brightness != 1 {
		t.Fatalf("saved indicator uses brightness %g, want the original 1", brightness)
	}
	m := deriv.Map{Times: []int64{1}, Range: deriv.Range{Min: 10, Max: 12}, Bins: 2, Scale: 10, Long: []float32{8, 0}, Short: []float32{0, 10}}
	state := liqMapState{m: compactLiqMap(m)}
	state.rebuildTexture(1)
	_, _, _, original := state.ramp[16].C.RGBA()
	a.indicators[0].Params = []float64{1, 0, 175}
	state.rebuildTexture(a.liqMapBrightness())
	_, _, _, adjusted := state.ramp[16].C.RGBA()
	if adjusted <= original || state.brightness != 1.75 {
		t.Fatalf("brightness %g produced alpha %d, original %d", state.brightness, adjusted, original)
	}
}

func TestGateLiquidationMapLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	g := market.Gate{HTTP: &http.Client{Timeout: 10 * time.Second}, Perp: true}
	for _, sym := range []string{"GATE:BTC_USDT.P", "GATE:SOL_USDT.P", "GATE:DOGE_USDT.P", "GATE:PEPE_USDT.P", "GATE:SUI_USDT.P", "GATE:WIF_USDT.P", "GATE:XRP_USDT.P"} {
		windows := liqMapWindows[1:2]
		if sym == "GATE:BTC_USDT.P" {
			windows = liqMapWindows
		}
		for _, window := range windows {
			t.Run(sym+"/"+window.name, func(t *testing.T) {
				m, err := loadLiqMap(ctx, g, sym, window)
				if err != nil || len(m.Times) < window.bars || m.Scale <= 0 {
					t.Fatalf("Gate heatmap %s: %d columns, scale %g, %v", window.name, len(m.Times), m.Scale, err)
				}
			})
		}
	}
}

// gateTape is a tape that answers as Gate does: by id for the newest 1500
// trades only, and by time for them all.
type gateTape struct {
	fakeTape
	drop  int // the stream's first connection ends after this many trades
	conns int
}

func (f *gateTape) reach(rows []market.Trade) []market.Trade {
	return slices.DeleteFunc(rows, func(t market.Trade) bool { return t.ID <= int64(len(f.trades)-1500) })
}

func (f *gateTape) TradesBefore(ctx context.Context, sym string, before int64) ([]market.Trade, error) {
	rows, err := f.fakeTape.TradesBefore(ctx, sym, before)
	if rows = f.reach(rows); len(rows) == 0 {
		return nil, market.ErrTradeHistoryUnavailable
	}
	return rows, err
}

func (f *gateTape) TradesFrom(ctx context.Context, sym string, from int64) ([]market.Trade, error) {
	rows, err := f.fakeTape.TradesFrom(ctx, sym, from)
	return f.reach(rows), err
}

func (f *gateTape) TradesByTime(_ context.Context, _ string, from, to int64, skip int) ([]market.Trade, bool, error) {
	var rows []market.Trade
	for _, t := range f.trades {
		if t.T >= from && t.T < to {
			rows = append(rows, t)
		}
	}
	rows = rows[:max(0, len(rows)-skip)]
	page := slices.Clone(rows[max(0, len(rows)-fpPageSize):])
	return page, len(page) == fpPageSize, nil
}

func (f *gateTape) StreamTrades(ctx context.Context, sym string, fn func(market.Trade)) error {
	f.conns++
	if f.conns == 1 && f.drop > 0 {
		for _, t := range f.trades[:f.drop] {
			fn(t)
		}
		return context.DeadlineExceeded
	}
	return f.fakeTape.StreamTrades(ctx, sym, fn)
}

// Past the reach of Gate's ids the trades come by time, a page at a time, each
// counted once, a second with more than a page of them too.
func TestGateTradesFillByTime(t *testing.T) {
	tape := &gateTape{}
	tape.trades = tapeOfDays().trades
	busy := tape.trades[len(tape.trades)-3000].T
	for i := range tape.trades {
		if n := i - (len(tape.trades) - 5500); n >= 0 && n < 2500 {
			tape.trades[i].T = busy
		}
	}
	need := fillDay - dayMs + 3*3_600_000
	sameBars(t, fillFrom(t, tape, need), tape.trades, need)
}

// A dropped stream's hole older than Gate's ids reach fills in by time.
func TestGateStreamHoleFillsByTime(t *testing.T) {
	tape := &gateTape{drop: 1}
	tape.trades = tapeOfDays().trades
	var mu sync.Mutex
	fp := newFootprint(0, 1)
	bars := []market.Bar{{T: tape.trades[0].T}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go streamTrades(ctx, tape, "GATE:BTC_USDT.P", &pacer{}, make(chan market.Trade, 1), func(trades []market.Trade, then func(*footprint)) {
		mu.Lock()
		defer mu.Unlock()
		fp.add(trades, bars, 3_600_000)
		if then != nil {
			then(fp)
		}
	})
	n, holes := 0, 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && n < len(tape.trades); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		n, holes = 0, fp.holes
		for _, b := range fp.bars {
			n += b.N
		}
		mu.Unlock()
	}
	if n != len(tape.trades) || holes != 0 {
		t.Fatalf("%d trades in with %d holes, want all %d", n, holes, len(tape.trades))
	}
}
