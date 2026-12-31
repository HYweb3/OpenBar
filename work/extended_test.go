package main

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// usDayBars are 15-minute bars of a US stock over days, 4:00 to 20:00 New
// York time, as Yahoo has them with the extended hours: none of those hours'
// bars has volume.
func usDayBars(days int) []market.Bar {
	ny, _ := time.LoadLocation("America/New_York")
	var out []market.Bar
	for d := range days {
		day := time.Date(2026, 12, 1+d, 4, 0, 0, 0, ny)
		for i := range 64 {
			t := day.Add(time.Duration(i) * 15 * time.Minute).UnixMilli()
			p := 100 + 2*math.Sin(float64(len(out))/7)
			b := market.Bar{T: t, O: p, H: p + 0.4, L: p - 0.4, C: p + 0.1}
			if market.USSession(t) == market.SessionRegular {
				b.V = 1000
			}
			out = append(out, b)
		}
	}
	return out
}

// A US stock's chart chooses its hours as a future's does: ETH reloads the
// bars with the pre-market and the after-hours, shaded orange and blue.
func TestStockSessionButtons(t *testing.T) {
	a := yahooApp("US:AAPL", "15m", 900_000)
	a.spawn = func(func()) {}
	tt := newTester(a, true)
	if !tt.HasText("ETH") || !tt.HasText("RTH") {
		t.Fatal("no ETH and RTH buttons on a US stock's chart")
	}
	gen := a.gen
	click(t, tt, "ETH")
	if !a.set.StocksETH || a.gen == gen || !a.loading {
		t.Fatalf("ETH chosen: setting %v, reloaded %v", a.set.StocksETH, a.gen != gen)
	}
	if y, ok := a.barFeed("US:AAPL").(market.Yahoo); !ok || !y.ETH || y.RTH {
		t.Fatalf("the bars come from %+v", a.barFeed("US:AAPL"))
	}
	if !strings.HasSuffix(a.feedKey("US:AAPL", "15m"), " eth") || strings.HasSuffix(a.feedKey("CME:NQ", "15m"), " eth") {
		t.Fatal("feeds with and without the extended hours are not told apart")
	}

	a.loading, a.bars = false, usDayBars(2)
	a.view.offset = a.home()
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / 1320
	at := func(i int) [3]int {
		x, y := int(barX(a, i)*scale), int((chartTop(a)+2)*scale)
		r, g, b, _ := img.At(x, y).RGBA()
		return [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
	}
	day := 64
	pre, reg, post := at(day+4), at(day+30), at(day+56) // 5:00, 11:30, 18:00
	if pre == reg || post == reg || pre == post {
		t.Fatalf("pre-market %v, regular %v, after-hours %v: not shaded apart", pre, reg, post)
	}
	if pre[0]-pre[2] <= reg[0]-reg[2] || post[2]-post[0] <= reg[2]-reg[0] {
		t.Fatalf("pre-market %v not warmer, after-hours %v not bluer than regular %v", pre, post, reg)
	}
	shot(t, tt, "stock-eth")

	click(t, tt, "RTH")
	if a.set.StocksETH {
		t.Fatal("RTH not chosen back")
	}
	if y := a.barFeed("US:AAPL").(market.Yahoo); y.ETH {
		t.Fatal("RTH's bars still come with the extended hours")
	}
}

// With RTH the after-hours price is a dashed line labeled on the price axis,
// and the market's detail tells it and its move; with ETH the candles show
// it, so no line.
func TestExtendedPrice(t *testing.T) {
	a := yahooApp("US:AAPL", "15m", 900_000)
	a.spawn = func(func()) {}
	a.set.Chart.WatchDetail = true
	last := a.bars[len(a.bars)-1].C
	a.ext["US:AAPL"] = extState{q: market.ExtQuote{Session: market.SessionPre, Price: last * 1.002, Base: last, At: time.Now().UnixMilli()}, asked: time.Now()}
	tt := newTester(a, true)
	if !tt.HasText("盘前") || !tt.HasText("+0.20%") {
		t.Fatalf("no pre-market line in the detail: %v", tt.Texts())
	}
	if !axisHas(tt, a, preColor) {
		t.Fatal("no pre-market price on the price axis")
	}
	shot(t, tt, "stock-ext-rth")

	a.set.StocksETH = true
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	if axisHas(tt, a, preColor) {
		t.Fatal("a pre-market line over candles that show the pre-market")
	}
	if !tt.HasText("盘前") {
		t.Fatal("the detail lost the pre-market price")
	}

	// During the regular hours there is none.
	a.ext["US:AAPL"] = extState{asked: time.Now()}
	a.set.StocksETH = false
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	if tt.HasText("盘前") || tt.HasText("盘后") || axisHas(tt, a, preColor) {
		t.Fatal("an extended-hours price during the regular session")
	}
}

// axisHas is whether the price axis right of the chart has a label of col.
func axisHas(tt *ui.Tester, a *application, col s.Color) bool {
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / 1320
	x := int((chartLeft(a) + a.plotW + axisW/2) * scale)
	r := image.Rect(x-4, int(chartTop(a)*scale), x+4, int((chartTop(a)+a.plotH)*scale))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if colorNear(img.At(x, y), col) {
				return true
			}
		}
	}
	return false
}

// In the regular session a US stock's detail says the market is open, not that
// its prices are live (#258); the top bar still tells of the feed. Outside the
// session, while reconnecting and for a market that never closes, the detail
// says how the prices come, as before.
func TestDetailSaysMarketOpen(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	noon := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC) // in New York
	for _, c := range []struct {
		name, sym string
		at        time.Time
		stream    int
		want      string
		lives     int // the top bar's Live, and the detail's
	}{
		{"open", "US:SPY", noon, live, "Market open", 1},
		{"night", "US:SPY", noon.Add(12 * time.Hour), live, "Live", 2},
		{"Christmas", "US:SPY", noon.AddDate(0, 0, -4), live, "Live", 2},
		{"reconnecting", "US:SPY", noon, reconnecting, "Reconnecting", 0},
		{"crypto", "BTCUSDT", noon, live, "Live", 2},
	} {
		a := yahooApp(c.sym, "15m", 900_000)
		a.spawn = func(func()) {}
		a.set.Chart.WatchDetail = true
		a.stream = c.stream
		a.clock = time.Until(c.at).Milliseconds()
		tt := newTester(a, true)
		lives := 0
		for _, s := range tt.Texts() {
			if s == "Live" {
				lives++
			}
		}
		if !tt.HasText(c.want) || lives != c.lives || c.want != "Market open" && tt.HasText("Market open") {
			t.Errorf("%s: %d Live, want %d and %q in %v", c.name, lives, c.lives, c.want, tt.Texts())
		}
		if c.name == "open" {
			shot(t, tt, "detail-market-open")
		}
	}
}
