package main

import (
	"context"
	"image"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// intervalFeed answers from bars by size, as Binance does, keeping the interval
// each request asked for.
type intervalFeed struct {
	market.Feed
	ivs  []string
	bars map[string][]market.Bar
}

func (f *intervalFeed) Klines(_ context.Context, _, iv string, _ int64, limit int) ([]market.Bar, error) {
	f.ivs = append(f.ivs, iv)
	all := f.bars[iv]
	return all[max(len(all)-limit, 0):], nil
}

func (f *intervalFeed) Stream(_ context.Context, _, iv string, _ func(market.Bar, bool, int64)) error {
	f.ivs = append(f.ivs, iv)
	return nil
}

// A 分时 chart is a bar size of the menu's own: chosen there, shown on the
// top bar as chosen, and kept by the settings as a chart's bar size.
func TestIntradayIsAPeriod(t *testing.T) {
	iv, ok := intervalOf(intradayKey)
	if !ok || iv.name() != "分时" || iv.ms != 60_000 {
		t.Fatalf("分时 reads as %+v, %v", iv, ok)
	}
	if iv.custom() {
		t.Fatal("分时 reads as one of the user's own, to be deleted")
	}
	if !slices.ContainsFunc(intervalsWith(nil), func(o interval) bool { return o.key == intradayKey }) {
		t.Fatal("分时 is not in the menu")
	}

	a := testApp()
	tt := newTester(a, true)
	pickInterval(t, tt, "分时")
	if a.interval != intradayKey {
		t.Fatalf("chosen: the chart shows %q", a.interval)
	}
	if _, ok := tt.Find(lang.F("顶栏周期 %s", "分时")); !ok {
		t.Fatal("分时 chosen, not on the top bar")
	}
	// The settings keep it: a chart reopened on it reopens on it.
	cs := chartSettings{Symbol: "BTCUSDT", Interval: intradayKey}
	cs.fix()
	if cs.Interval != intradayKey {
		t.Fatalf("the settings gave up 分时 for %q", cs.Interval)
	}
}

// The chart asks the feed for minutes under 分时, whose name no exchange
// knows, and for its own bar size otherwise, unwrapped: what the chart reads
// besides bars, a perpetual's funding, is still the feed's.
func TestIntradayAsksForMinutes(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UnixMilli()
	f := &intervalFeed{bars: map[string][]market.Bar{
		"1m": run(now-5*60_000, 5, 60_000),
		"5m": run(now-25*60_000, 5, 300_000),
	}}
	w := intradayFeedOf(f, intradayKey)
	if got, err := w.Klines(ctx, "BTCUSDT", intradayKey, 0, 1000); err != nil || len(got) != 5 {
		t.Fatalf("minutes: %d bars, %v", len(got), err)
	}
	_ = w.Stream(ctx, "BTCUSDT", intradayKey, func(market.Bar, bool, int64) {})
	if !slices.Equal(f.ivs, []string{"1m", "1m"}) {
		t.Fatalf("the feed was asked for %v", f.ivs)
	}
	if got := intradayFeedOf(f, "1m"); got != market.Feed(f) {
		t.Fatalf("1分 wrapped: %T", got)
	}

	a := testApp()
	a.interval = "1m"
	if _, ok := a.barFeed("BTCUSDT").(intradayFeed); ok {
		t.Fatal("1分 wrapped its feed")
	}
	a.interval = intradayKey
	if _, ok := a.barFeed("BTCUSDT").(intradayFeed); !ok {
		t.Fatal("分时 did not wrap its feed")
	}
}

// The 均价 is what the session's turnover has paid so far: the bars' typical
// prices weighted by what they traded, from the session's first bar, a bar
// that traded nothing holding the one before, and a session trading nothing
// at all the plain average of its prices.
func TestIntradayAverage(t *testing.T) {
	day := func(ms int64) int64 { return ms / 86_400_000 * 86_400_000 }
	bar := func(t int64, c, v float64) market.Bar {
		return market.Bar{T: t, O: c, H: c, L: c, C: c, V: v}
	}
	d := int64(86_400_000)
	bars := []market.Bar{
		bar(d+60_000, 10, 1), bar(d+120_000, 20, 3), // the first day
		bar(2*d+60_000, 5, 0), bar(2*d+120_000, 7, 2), bar(2*d+180_000, 9, 0), // the next
	}
	avg := intradayAvgs(bars, day)
	want := []float64{10, 17.5, 5, 7, 7}
	if len(avg) != len(want) {
		t.Fatalf("%d averages for %d bars", len(avg), len(bars))
	}
	for i, w := range want {
		if math.Abs(avg[i]-w) > 1e-9 {
			t.Fatalf("bar %d: 均价 %v, want %v (all %v)", i, avg[i], w, avg)
		}
	}
}

// sessionBars are n one-minute bars ending at end, wandering within a
// session and stepping between two as a market does; a session is a UTC day,
// as the feeds count one.
func sessionBars(end time.Time, n int) []market.Bar {
	last := end.UnixMilli() - end.UnixMilli()%60_000
	out := make([]market.Bar, n)
	price := 100.0
	midnight := func(ms int64) int64 {
		return ms - ms%86_400_000
	}
	for i := range out {
		at := last - int64(n-1-i)*60_000
		if i > 0 && midnight(at) != midnight(out[i-1].T) {
			price *= 1.01
		}
		price *= 1 + math.Sin(float64(i)*0.7)*0.002
		o := price
		c := o * (1 + math.Sin(float64(i)*1.3)*0.001)
		out[i] = market.Bar{T: at, O: o, C: c, H: max(o, c) * 1.0005, L: min(o, c) * 0.9995, V: 10 + float64(i%60)}
		price = c
	}
	return out
}

// intradayApp is a chart showing bars as 分时 does, drawn once; the bars are
// those of a fixed session, so that the test reads the same every run.
func intradayApp(t *testing.T, bars []market.Bar) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.open("BTCUSDT", intradayKey)
	a.loading, a.atStart, a.bars = false, true, bars
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame() // the session fitted, drawn as it fits
	return a, tt
}

// oneSession is 600 minutes of a session that closed at 23:00 on a Tuesday.
func oneSession() []market.Bar {
	return sessionBars(time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), 600)
}

// ink is whether the few pixels around x, y hold a pixel of c, a line's own
// spread across a pixel or two.
func ink(img *image.RGBA, x, y float32, c s.Color) bool {
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			got := img.RGBAAt(int(x)+dx, int(y)+dy)
			diff := abs(int(got.R)-int(c.R)) + abs(int(got.G)-int(c.G)) + abs(int(got.B)-int(c.B))
			if diff < 100 {
				return true
			}
		}
	}
	return false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// 分时 draws a session as one line with its 均价 over it, not as candles: the
// same bars on 1分 are candles, their bodies filled under the close.
func TestIntradayDrawsALineAndItsAverage(t *testing.T) {
	bars := oneSession()
	a, tt := intradayApp(t, bars)
	n := len(bars)
	avg := intradayAvgs(bars, a.intradayDayOf())[n-1]
	if x, y := at(a, n-1, avg); !ink(tt.Image(), x, y, a.pal.amber) {
		t.Fatal("no 均价 line at the last bar's average")
	}
	b := bars[n-3]
	xc, yc := at(a, n-3, b.C)
	if !ink(tt.Image(), xc, yc, a.pal.accent) {
		t.Fatal("no price line at the third bar's close")
	}
	_, yo := at(a, n-3, b.O)
	body, xr := (yc+yo)/2, xc+a.view.spacing*0.3
	if ink(tt.Image(), xr, body, a.pal.up) || ink(tt.Image(), xr, body, a.pal.down) {
		t.Fatal("分时 drew candles")
	}
	shot(t, tt, "intraday-period")

	// The same bars on 1分 are candles, the body between the open and the
	// close filled right of the line.
	a.interval, a.bars, a.ivFit = "1m", bars, 0
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	_, yc2 := at(a, n-3, bars[n-3].C)
	_, yo2 := at(a, n-3, bars[n-3].O)
	if !ink(tt.Image(), xc+a.view.spacing*0.3, (yc2+yo2)/2, a.pal.up) &&
		!ink(tt.Image(), xc+a.view.spacing*0.3, (yc2+yo2)/2, a.pal.down) {
		t.Fatal("1分 drew no candle where 分时 drew its line")
	}
}

// Scrolled back into the days before, 分时 still draws: the line runs past
// the plot's right edge by a bar, as the candles do, and its 均价 with it.
func TestIntradayScrolledBack(t *testing.T) {
	bars := sessionBars(time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC), 600)
	a, tt := intradayApp(t, bars)
	n := len(bars)
	a.view.offset = -120 // the day's own bars, the newest gone off the right
	a.cell.repaintData()
	for range 3 {
		tt.Frame()
	}
	from, to := a.view.span(a.plotW, n)
	if to >= n-1 {
		t.Fatalf("not scrolled back: the right edge is at bar %d of %d", to, n)
	}
	i := (from + to) / 2
	avg := intradayAvgs(bars, a.intradayDayOf())
	if x, y := at(a, i, avg[i]); !ink(tt.Image(), x, y, a.pal.amber) {
		t.Fatalf("no 均价 line at bar %d", i)
	}
}

// Chosen, 分时 fits the session it is in: the day laid over the plot as the
// minutes it trades, so that 20 minutes traded begin at the plot's left edge
// and leave the rest of the day's width empty, as the dialog's day does; the
// prices spread as far above the close before it as below, so that a gap
// reads as one; two sessions in sight are read as they are.
func TestIntradayFitsTheSession(t *testing.T) {
	// A session of 20 minutes just after midnight, the one before it under
	// the bars too.
	bars := sessionBars(time.Date(2026, 12, 1, 0, 20, 0, 0, time.UTC), 100)
	a, tt := intradayApp(t, bars)
	n := len(bars)
	day := a.intradayDayOf()
	i0 := slices.IndexFunc(bars, func(b market.Bar) bool { return b.T >= day(bars[n-1].T) })
	if i0 < 2 || i0 >= n {
		t.Fatalf("the session begins at %d of %d", i0, n)
	}
	slots := float32(intradaySlots(a.symbol, bars[i0].T))
	traded := float32(n - i0)
	if got := a.view.spacing * slots; math.Abs(float64(got-a.plotW)) > 1 {
		t.Fatalf("a day takes %v of the plot's %v", got, a.plotW)
	}
	if x := a.view.x(i0, a.plotW, n); math.Abs(float64(x-a.view.spacing/2)) > 0.51 {
		t.Fatalf("the session begins at %v, not the plot's left edge", x)
	}
	if got := a.view.spacing * traded; got >= a.plotW/2 {
		t.Fatalf("%v minutes traded take %v of the plot's %v", traded, got, a.plotW)
	}
	ref := bars[i0-1].C
	if mid := (a.shown.lo + a.shown.hi) / 2; math.Abs(mid-ref) > ref*1e-9 {
		t.Fatalf("the prices are spread around %v, not the close before, %v", mid, ref)
	}

	// Both sessions in sight: the bars' own prices, not one close.
	a.view.spacing = minSpacing
	a.view.offset = a.home()
	a.cell.repaintData()
	tt.Frame()
	tt.Frame()
	from, to := a.view.span(a.plotW, n)
	if from >= i0 {
		t.Fatalf("only the session is in sight, from %d", from)
	}
	lo, hi := priceRange(bars[from : to+1])
	if math.Abs(a.shown.lo-lo) > 1e-9 || math.Abs(a.shown.hi-hi) > 1e-9 {
		t.Fatalf("days together: %v to %v, the bars' own %v to %v", a.shown.lo, a.shown.hi, lo, hi)
	}
}

// 分时's fit, and zooming in it, leave the chart's own zoom alone: any other
// bars or market after it are at the zoom from before, also where the app was
// closed on 分时; the default where there was none.
func TestIntradayLeavesTheZoom(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	tt.Frame()
	fit := func(a *application, tt *ui.Tester, sym string) {
		t.Helper()
		a.openSynced(sym, intradayKey)
		a.loading, a.atStart, a.bars = false, true, oneSession()
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		if a.view.spacing >= 1 {
			t.Fatalf("分时 at %v, not fitted", a.view.spacing)
		}
	}
	check := func(a *application, when string, want float32) {
		t.Helper()
		if a.view.spacing != want || a.cell.saved().Spacing != want {
			t.Errorf("%s: at %v, saved %v, want %v", when, a.view.spacing, a.cell.saved().Spacing, want)
		}
	}

	a.view.spacing = 20
	fit(a, tt, "BTCUSDT")
	a.openSynced("BTCUSDT", "1h")
	check(a, "another bar size", 20)

	fit(a, tt, "BTCUSDT")
	fitted := a.view.spacing
	x, y := win(a, 500, 200)
	tt.Wheel(testPoint(x, y), 0, -240, false, 0)
	tt.Advance(time.Second)
	tt.Frame()
	if a.view.spacing == fitted {
		t.Fatal("the wheel did not zoom 分时")
	}
	fit(a, tt, "ETHUSDT") // one 分时 after another
	a.openSynced("SOLUSDT", "4h")
	check(a, "another market, 分时 zoomed", 20)

	fit(a, tt, "BTCUSDT")
	a.shutdown()
	set := loadSettings(a.file)
	if c := set.Charts[0]; c.Interval != intradayKey || c.Spacing != 20 {
		t.Errorf("closed on 分时, the file has %s at %v", c.Interval, c.Spacing)
	}
	next := testAppFrom(set)
	nt := newTester(next, true)
	fit(next, nt, "BTCUSDT")
	next.openSynced("BTCUSDT", "1h")
	check(next, "started again on 分时", 20)

	b, bt := intradayApp(t, oneSession())
	fit(b, bt, "BTCUSDT")
	b.openSynced("BTCUSDT", "1h")
	if b.view.spacing != defaultView().spacing || b.cell.saved().Spacing != 0 {
		t.Errorf("never zoomed: at %v, saved %v", b.view.spacing, b.cell.saved().Spacing)
	}
}

// A day six minutes in is six minutes wide, not the plot's whole width: the
// fit is the day's own, so the line sits where its minutes do on the axis.
// Stretched across the plot, a new day read as a day that had traded
// nothing else — the dialog's own day, laid the same way, did not.
func TestIntradayANewDayKeepsItsWidth(t *testing.T) {
	bars := sessionBars(time.Date(2026, 12, 1, 0, 6, 0, 0, time.UTC), 206)
	a, tt := intradayApp(t, bars)
	n := len(bars)
	i0 := slices.IndexFunc(bars, func(b market.Bar) bool { return b.T >= a.intradayDayOf()(bars[n-1].T) })
	traded := n - i0
	if traded != 7 {
		t.Fatalf("%d minutes traded, not the 7 after midnight", traded)
	}
	if got := a.view.spacing * float32(traded); got > a.plotW/10 {
		t.Fatalf("seven minutes take %v of the plot's %v", got, a.plotW)
	}
	if x := a.view.x(n-1, a.plotW, n); x > a.plotW/10 {
		t.Fatalf("the newest minute is at %v of the plot's %v", x, a.plotW)
	}
	avg := intradayAvgs(bars, a.intradayDayOf())[n-1]
	if x, y := at(a, n-1, avg); !ink(tt.Image(), x, y, a.pal.amber) {
		t.Fatal("no 均价 line under the minutes traded")
	}
	shot(t, tt, "intraday-newday")
}

// 分时's day is the day its candle is made of, as the dialog reads one: a
// pair's and the terminal's days are UTC days — 08:00 of a Beijing clock —
// and a listed market's is its session's. The chart's own day lines may
// begin a day at the chart's midnight; the minutes of a day do not.
func TestIntradayDayIsTheDaysCandle(t *testing.T) {
	a := testApp()
	a.open("BTCUSDT", intradayKey)
	day := a.intradayDayOf()
	at := time.Date(2026, 12, 10, 16, 20, 0, 0, time.UTC).UnixMilli() // 00:20 of the 11th in Beijing
	if got, want := day(at), time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC).UnixMilli(); got != want {
		t.Fatalf("the day of %v began %v, not %v",
			time.UnixMilli(at).UTC(), time.UnixMilli(got).UTC(), time.UnixMilli(want).UTC())
	}

	// A share's day begins with its session: 09:30 in Shanghai.
	a.open("SSE:600519", intradayKey)
	day = a.intradayDayOf()
	at = time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC).UnixMilli() // 11:00 in Shanghai
	want := time.Date(2026, 12, 10, 1, 30, 0, 0, time.UTC).UnixMilli()
	if got := day(at); got != want {
		t.Fatalf("the day of %v began %v, not the session's %v",
			time.UnixMilli(at).UTC(), time.UnixMilli(got).UTC(), time.UnixMilli(want).UTC())
	}

}

// lineHolders are the plot's columns holding a pixel of c: a day line is a
// pixel wide and the price line crosses it, so not a whole column of it is
// left for the eye to count.
func lineHolders(img *image.RGBA, a *application, c s.Color) (xs []int) {
	left, top := int(chartLeft(a)), topChrome
	for x := left; x < left+int(a.plotW); x++ {
		for y := top; y < top+int(a.plotH); y++ {
			if p := img.RGBAAt(x, y); p.R == c.R && p.G == c.G && p.B == c.B && p.A == 255 {
				xs = append(xs, x)
				break
			}
		}
	}
	return xs
}

// The day lines of a 分时 chart go where its session does, and the terminal's
// where its candles do: the chart's own midnight, a setting for the bars of a
// market trading round the clock, would cut the session and every candle
// under it in two.
func TestIntradayDayLinesAreTheSessions(t *testing.T) {
	a := testApp()
	a.set.Chart.Zone, a.set.Chart.BreakZone = "Asia/Shanghai", ""
	col := s.Hex("#ff00ff")
	a.set.Chart.Breaks, a.set.Chart.BreakStyle, a.set.Chart.BreakColor = true, "solid", hexColor(col)
	// A session from midnight UTC, 16:20 into it: the chart's midnight —
	// 16:00 UTC, Beijing's — falls inside it, where a line would read as a
	// day of its own.
	a.open("BTCUSDT", intradayKey)
	a.loading, a.atStart, a.bars = false, true, sessionBars(time.Date(2026, 12, 1, 16, 20, 0, 0, time.UTC), 980)
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if xs := lineHolders(tt.Image(), a, col); len(xs) != 0 {
		t.Fatalf("a day line at %v: the chart is one session long", xs)
	}
}

// Gives the day a candle is made of, as the dialog reads its minutes: the
// instrument's own session, or for a market trading round the clock the days
// its feed counts.
// A pair and the terminal's: a day's minutes. at is a bar's own time, a
// day's first telling a day that began at its open from one its night did.
func TestIntradaySlots(t *testing.T) {
	if got := intradaySlots("BTCUSDT", 0); got != 1440 {
		t.Fatalf("a pair's day is %d minutes", got)
	}
	// A share's session: 09:30 to 11:30, 13:00 to 15:00.
	if got := intradaySlots("SSE:600519", 0); got != 240 {
		t.Fatalf("a share's day is %d minutes", got)
	}
}

// The close before the session is the line the prices are spread around, as
// the dialog draws it at 0.00%: dashed, across the plot.
func TestIntradayLastCloseLine(t *testing.T) {
	// Twenty minutes into the day, the day before's last bar under the plot.
	bars := sessionBars(time.Date(2026, 12, 1, 0, 20, 0, 0, time.UTC), 100)
	a, tt := intradayApp(t, bars)
	n := len(bars)
	if a.ivRef <= 0 {
		t.Fatal("no close before the session to spread the prices around")
	}
	_, y := at(a, n-1, a.ivRef)
	for x := float32(20); x < a.plotW-20; x += 3 {
		if ink(tt.Image(), a.bounds.X+x, y, a.pal.muted) {
			return // a dash, under the pointer's own row and not
		}
	}
	t.Fatalf("no line at the close before, %v", a.ivRef)
}

// Drawn from any scroll position: the line runs a bar past the plot's right
// edge, as the candles do, and 均价 runs with it. A session ending before
// that bar left the average one short of where the line went, and the draw
// took the window down — a crash on the wheel, not on the chart.
func TestIntradayDrawsAtEveryScrollPosition(t *testing.T) {
	// The two and a half hours before 00:30, so that a session ends and the
	// next begins with bars on both sides of the plot.
	bars := sessionBars(time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC), 150)
	a, tt := intradayApp(t, bars)
	n := len(bars)
	for _, sp := range []float32{minSpacing, 0.7, 4} {
		a.view.spacing = max(sp, minSpacing)
		for off := float32(0); off >= -float32(n-1); off-- {
			a.view.offset = off
			tt.Frame() // the 均价 ran off its end once: this is where it showed
		}
	}
}

// Auto trading on 分时 waits for a minute to close: the minute still trading
// is not taken for a closed bar.
func TestIntradayClosedBarIsTheLastWholeMinute(t *testing.T) {
	bars := sessionBars(time.Now(), 30)
	a, _ := intradayApp(t, bars)
	closed, _, ok := a.closedBarTimes()
	if want := bars[len(bars)-2].T; !ok || closed != want {
		t.Fatalf("closed bar %d (%v), want %d: the minute still trading", closed, ok, want)
	}
}
