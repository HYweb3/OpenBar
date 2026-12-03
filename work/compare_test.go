package main

import (
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestProjectCompare(t *testing.T) {
	// 1. Aligned timestamps: exact % return and projected prices.
	base := []market.Bar{
		{T: 1000, C: 100},
		{T: 2000, C: 105},
		{T: 3000, C: 110},
		{T: 4000, C: 90},
		{T: 5000, C: 120},
	}
	comp := []market.Bar{
		{T: 1000, C: 50},
		{T: 2000, C: 55}, // anchor at from=1 -> refComp=55, refBase=105
		{T: 3000, C: 66}, // +20% -> proj = 105 * 1.2 = 126
		{T: 4000, C: 44}, // -20% -> proj = 105 * 0.8 = 84
		{T: 5000, C: 82.5},
	}
	proj, pct, refIdx, ok := projectCompare(base, comp, 1, 3)
	if !ok || refIdx != 1 {
		t.Fatalf("aligned: ok=%v refIdx=%d, want true, 1", ok, refIdx)
	}
	if len(proj) != len(base) || len(pct) != len(base) {
		t.Fatalf("lengths: proj=%d pct=%d, want %d", len(proj), len(pct), len(base))
	}
	wantPct := []float64{(50.0/55.0 - 1) * 100, 0, 20, -20, 50}
	wantProj := []float64{105 * (50.0 / 55.0), 105, 126, 84, 157.5}
	for i := range base {
		if math.Abs(pct[i]-wantPct[i]) > 1e-9 || math.Abs(proj[i]-wantProj[i]) > 1e-9 {
			t.Errorf("aligned bar %d: got pct=%.6f proj=%.6f, want pct=%.6f proj=%.6f", i, pct[i], proj[i], wantPct[i], wantProj[i])
		}
	}

	// 2. Offset timestamps (cross-asset cadence with carry-forward).
	offsetBase := []market.Bar{
		{T: 1000, C: 200},
		{T: 2000, C: 210},
		{T: 3000, C: 220},
		{T: 4000, C: 215},
	}
	offsetComp := []market.Bar{
		{T: 500, C: 10},  // matches T=1000 and T=2000 (carry-forward)
		{T: 2500, C: 12}, // matches T=3000 (+20%)
		{T: 3999, C: 9},  // matches T=4000 (-10%)
	}
	proj, pct, refIdx, ok = projectCompare(offsetBase, offsetComp, 0, 3)
	if !ok || refIdx != 0 {
		t.Fatalf("offset: ok=%v refIdx=%d, want true, 0", ok, refIdx)
	}
	wantOffsetPct := []float64{0, 0, 20, -10}
	wantOffsetProj := []float64{200, 200, 240, 180}
	for i := range offsetBase {
		if math.Abs(pct[i]-wantOffsetPct[i]) > 1e-9 || math.Abs(proj[i]-wantOffsetProj[i]) > 1e-9 {
			t.Errorf("offset bar %d: got pct=%.6f proj=%.6f, want pct=%.6f proj=%.6f", i, pct[i], proj[i], wantOffsetPct[i], wantOffsetProj[i])
		}
	}

	// 3. Mid-view listing start: leading bars before comp[0].T must be NaN,
	// anchor refIdx must be the first visible overlapping bar.
	lateComp := []market.Bar{
		{T: 3000, C: 40},
		{T: 4000, C: 50}, // +25%
		{T: 5000, C: 30}, // -25%
	}
	proj, pct, refIdx, ok = projectCompare(base, lateComp, 0, 4)
	if !ok || refIdx != 2 {
		t.Fatalf("late start: ok=%v refIdx=%d, want true, 2", ok, refIdx)
	}
	for _, i := range []int{0, 1} {
		if !math.IsNaN(proj[i]) || !math.IsNaN(pct[i]) {
			t.Errorf("late start bar %d: want NaN, got proj=%v pct=%v", i, proj[i], pct[i])
		}
	}
	if math.Abs(pct[2]-0) > 1e-9 || math.Abs(proj[2]-110) > 1e-9 {
		t.Errorf("late start anchor bar 2: got pct=%v proj=%v, want 0, 110", pct[2], proj[2])
	}
	if math.Abs(pct[3]-25) > 1e-9 || math.Abs(proj[3]-137.5) > 1e-9 {
		t.Errorf("late start bar 3: got pct=%v proj=%v, want 25, 137.5", pct[3], proj[3])
	}
	if math.Abs(pct[4]-(-25)) > 1e-9 || math.Abs(proj[4]-82.5) > 1e-9 {
		t.Errorf("late start bar 4: got pct=%v proj=%v, want -25, 82.5", pct[4], proj[4])
	}

	// 4. Empty / zero / out-of-range edge cases.
	if p, q, idx, ok := projectCompare(nil, comp, 0, 0); ok || idx != -1 || p != nil || q != nil {
		t.Fatalf("empty base: got ok=%v idx=%d", ok, idx)
	}
	if p, q, idx, ok := projectCompare(base, nil, 0, 4); ok || idx != -1 || len(p) != len(base) || !math.IsNaN(p[0]) || !math.IsNaN(q[0]) {
		t.Fatalf("empty comp: got ok=%v idx=%d len=%d", ok, idx, len(p))
	}
	if _, _, idx, ok := projectCompare(base, []market.Bar{{T: 9000, C: 10}}, 0, 4); ok || idx != -1 {
		t.Fatalf("future-only comp: got ok=%v idx=%d, want false, -1", ok, idx)
	}
	if _, _, idx, ok := projectCompare([]market.Bar{{T: 1000, C: 0}, {T: 2000, C: 0}}, comp, 0, 1); ok || idx != -1 {
		t.Fatalf("zero base closes: got ok=%v idx=%d, want false, -1", ok, idx)
	}
	if _, _, idx, ok := projectCompare(base, []market.Bar{{T: 1000, C: 0}}, 0, 4); ok || idx != -1 {
		t.Fatalf("zero comp closes: got ok=%v idx=%d, want false, -1", ok, idx)
	}

	// 5. compareRange widens range to cover projected highs/lows and skips hidden series.
	a := testApp()
	a.compares = []*compareSeries{
		{Symbol: "ETHUSDT", Color: hexColor(ui.Hex(compareColors[0])), Bars: comp},
		{Symbol: "SOLUSDT", Color: hexColor(ui.Hex(compareColors[1])), Hidden: true, Bars: []market.Bar{{T: 1000, C: 1}, {T: 3000, C: 100}}},
	}
	lo, hi := a.compareRange(base, 1, 3, 90, 110, false)
	if math.Abs(lo-84) > 1e-9 || math.Abs(hi-126) > 1e-9 {
		t.Fatalf("compareRange: got [%.2f, %.2f], want [84, 126]", lo, hi)
	}
	loLog, hiLog := a.compareRange(base, 1, 3, 90, 110, true)
	if math.Abs(loLog-84) > 1e-9 || math.Abs(hiLog-126) > 1e-9 {
		t.Fatalf("compareRange log: got [%.2f, %.2f], want [84, 126]", loLog, hiLog)
	}
}

// compareTransport serves synthetic Binance klines JSON for comparison symbols
// and fails fast on any other request so tests stay completely offline.
type compareTransport struct {
	bars map[string][]market.Bar
}

func (ct compareTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL
	if strings.Contains(u.Path, "/api/v3/klines") && u.Query().Get("interval") == "1h" {
		sym := u.Query().Get("symbol")
		bs, ok := ct.bars[sym]
		if !ok {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: http.Header{}, Request: r}, nil
		}
		rows := make([][]any, len(bs))
		for i, b := range bs {
			rows[i] = []any{
				b.T,
				strconv.FormatFloat(b.O, 'f', 4, 64),
				strconv.FormatFloat(b.H, 'f', 4, 64),
				strconv.FormatFloat(b.L, 'f', 4, 64),
				strconv.FormatFloat(b.C, 'f', 4, 64),
				strconv.FormatFloat(b.V, 'f', 2, 64),
			}
		}
		data, _ := json.Marshal(rows)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data))), Header: http.Header{}, Request: r}, nil
	}
	return nil, fmt.Errorf("offline test blocked request %s", u.String())
}

// synthCompareBars generates deterministic bars aligned with base timestamps
// with a controlled drift and wave so compare lines clearly diverge on screen.
func synthCompareBars(base []market.Bar, startPrice, driftPerBar, amp, freq float64) []market.Bar {
	out := make([]market.Bar, len(base))
	for i, b := range base {
		rel := float64(i - max(len(base)-120, 0))
		mult := math.Max(0.2, 1+rel*driftPerBar+amp*math.Sin(rel*freq))
		c := startPrice * mult
		out[i] = market.Bar{T: b.T, O: c * 0.998, H: c * 1.005, L: c * 0.995, C: c, V: 500}
	}
	return out
}

// countPlotColor counts pixels matching want on the chart plot while excluding
// the top-left legend overlay (whose BTC icon and legend dots are colored too).
func countPlotColor(img *image.RGBA, a *application, want ui.Color) int {
	x0 := int(chartLeft(a)) + 2
	x1 := int(chartLeft(a)+a.plotW) - 2
	y0 := int(chartTop(a)) + 2
	y1 := int(chartTop(a)+a.plotH) - 2
	legRight := int(chartLeft(a)+a.legendBox.X+a.legendBox.W) + 6
	legBot := int(chartTop(a)+a.legendBox.Y+a.legendBox.H) + 6
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x <= legRight && y <= legBot {
				continue
			}
			if near8(img.RGBAAt(x, y), want, 55) {
				n++
			}
		}
	}
	return n
}

func TestCompareOverlayUI(t *testing.T) {
	a := savedApp(t)
	a.set.DrawTools = false
	a.all = append(slices.Clone(a.all),
		market.Ticker{Symbol: "ETHUSDT", Open: 3200, Last: 3420, QuoteVolume: 9e8},
		market.Ticker{Symbol: "SOLUSDT", Open: 180, Last: 168, QuoteVolume: 4e8},
	)
	a.searchGen++
	// Keep non-compare background tasks completely offline and instant.
	a.usList = []market.Instrument{}
	a.icons.urls = map[string]string{}
	a.icons.asked = true
	a.quotes["ETHUSDT"] = market.Ticker{Symbol: "ETHUSDT", Open: 3200, Last: 3420, QuoteVolume: 9e8}
	a.quotes["SOLUSDT"] = market.Ticker{Symbol: "SOLUSDT", Open: 180, Last: 168, QuoteVolume: 4e8}

	ethBars := synthCompareBars(a.bars, 3200, 0.0014, 0.032, 0.14)
	solBars := synthCompareBars(a.bars, 180, -0.0009, 0.045, 0.19)
	pepeBars := synthCompareBars(a.bars, 0.00001, 0.0004, 0.02, 0.1)
	client := &http.Client{Transport: compareTransport{bars: map[string][]market.Bar{
		"ETHUSDT":  ethBars,
		"SOLUSDT":  solBars,
		"PEPEUSDT": pepeBars,
	}}}
	a.bin.HTTP, a.yahoo.HTTP, a.east.HTTP = client, client, client
	a.spawn = func(f func()) { f() }

	tt := newTester(a, true)

	// 1. Click top-bar "对比" button -> Compare dialog opens.
	click(t, tt, "对比")
	if !a.symSearch || !a.symSearchCompare || !tt.HasText("对比品种") {
		t.Fatalf("after clicking 对比: symSearch=%v compare=%v texts=%v", a.symSearch, a.symSearchCompare, tt.Texts())
	}

	// 2. Search "ETH" and pick ETHUSDT (Enter picks first result in Compare mode).
	tt.Type("ETH")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("ETH/USDT") {
		t.Fatalf("compare search for ETH lacks ETH/USDT: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if a.symSearch || a.symSearchCompare {
		t.Fatalf("compare dialog stayed open after picking ETH: symSearch=%v compare=%v", a.symSearch, a.symSearchCompare)
	}
	if a.symbol != "BTCUSDT" {
		t.Fatalf("picking compare changed main symbol to %q, want BTCUSDT", a.symbol)
	}
	if a.set.Chart.Scale != "percent" {
		t.Fatalf("scale = %q after first compare, want percent", a.set.Chart.Scale)
	}
	if len(a.compares) != 1 || a.compares[0].Symbol != "ETHUSDT" || len(a.compares[0].Bars) != len(ethBars) {
		t.Fatalf("compares after adding ETH: %+v", a.compares)
	}

	// 3. Verify orange #ff9800 line renders on canvas and legend shows ETH/USDT with exact signed % return.
	orange := ui.Hex("#ff9800")
	orangePx := countPlotColor(tt.Image(), a, orange)
	if orangePx < 100 {
		t.Fatalf("expected orange ETH compare line on plot, found only %d pixels", orangePx)
	}
	from, to, ok := a.visibleSpan()
	if !ok {
		t.Fatal("visibleSpan failed")
	}
	_, ethPct, _, ok := projectCompare(a.bars, ethBars, from, to)
	if !ok {
		t.Fatal("projectCompare ETH failed")
	}
	wantEthPct := pctText(ethPct[to], 2)
	if !tt.HasText("ETH/USDT") || !tt.HasText(wantEthPct) {
		t.Fatalf("legend lacks ETH/USDT or %q; texts=%v", wantEthPct, tt.Texts())
	}
	if _, ok := tt.Find("对比 ETH/USDT"); !ok {
		t.Fatal("missing compare legend row 对比 ETH/USDT")
	}

	// 4. Add SOLUSDT via chart right-click context menu "对比品种…",
	// and also verify clicking a search result row (PEPE/USDT) directly.
	tt.RightClickAt(chartLeft(a)+320, chartTop(a)+260)
	if !slices.Contains(tt.Menu(), "对比品种…") {
		t.Fatalf("chart context menu lacks 对比品种…: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("对比品种…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !a.symSearch || !a.symSearchCompare {
		t.Fatalf("context menu 对比品种… did not open compare dialog")
	}
	if _, ok := tt.Find("移除对比 ETH/USDT"); !ok {
		t.Fatal("compare dialog lacks active pill remove button for ETH/USDT")
	}
	tt.Type("SOL")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if len(a.compares) != 2 || a.compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("compares after adding SOL: %+v", a.compares)
	}
	purple := ui.Hex("#ab47bc")
	if purplePx := countPlotColor(tt.Image(), a, purple); purplePx < 100 {
		t.Fatalf("expected purple SOL compare line on plot, found only %d pixels", purplePx)
	}

	// Move pointer off chart and capture clean dark-mode BTC vs ETH + SOL screenshot.
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "compare-btc-eth-sol-dark")

	// Also verify clicking a result row directly in Compare search adds it, then remove via pill ×.
	click(t, tt, "对比")
	shot(t, tt, "compare-dialog-dark")
	tt.Type("PEPE")
	tt.Frame()
	tt.Frame()
	click(t, tt, "PEPE/USDT")
	if a.symbol != "BTCUSDT" || len(a.compares) != 3 || a.compares[2].Symbol != "PEPEUSDT" {
		t.Fatalf("clicking PEPE/USDT in compare search: main=%s compares=%+v", a.symbol, a.compares)
	}
	click(t, tt, "对比")
	click(t, tt, "移除对比 PEPE/USDT")
	if len(a.compares) != 2 {
		t.Fatalf("removing PEPE via pill × left %d compares", len(a.compares))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	// 5. Verify settings.json persistence and reload into a new application.
	saved := loadSettings(a.file)
	if len(saved.Charts) == 0 || len(saved.Charts[0].Compares) != 2 {
		t.Fatalf("persisted compares = %+v, want 2 entries", saved.Charts)
	}
	if saved.Charts[0].Compares[0].Symbol != "ETHUSDT" || saved.Charts[0].Compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("persisted symbols = %+v", saved.Charts[0].Compares)
	}
	reloaded := newApplication(saved, a.file, a.bin, func(f func()) { f() })
	if len(reloaded.compares) != 2 || reloaded.compares[0].Symbol != "ETHUSDT" || reloaded.compares[1].Symbol != "SOLUSDT" {
		t.Fatalf("reloaded compares = %+v", reloaded.compares)
	}

	// 6. Hover ETH compare legend row, toggle eye to hide -> orange pixels disappear.
	hoverRow(t, tt, "对比 ETH/USDT")
	click(t, tt, "隐藏对比")
	if !a.compares[0].Hidden {
		t.Fatal("eye toggle did not hide ETH compare")
	}
	tt.Move(1319, 819)
	tt.Frame()
	tt.Frame()
	if hiddenPx := countPlotColor(tt.Image(), a, orange); hiddenPx != 0 {
		t.Fatalf("hidden ETH compare still drew %d orange pixels on plot", hiddenPx)
	}
	if !loadSettings(a.file).Charts[0].Compares[0].Hidden {
		t.Fatal("hidden compare state did not persist to settings.json")
	}

	// Show again via "显示对比".
	click(t, tt, "显示对比")
	if a.compares[0].Hidden {
		t.Fatal("显示对比 did not unhide ETH compare")
	}
	if restoredPx := countPlotColor(tt.Image(), a, orange); restoredPx < 100 {
		t.Fatalf("restored ETH compare drew only %d orange pixels", restoredPx)
	}

	// 7. English mode: chart, compare legend, context menu, and compare dialog have zero Chinese.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	tt.Frame()
	tt.Frame()
	checkEnglish := func(where string, texts []string) {
		t.Helper()
		for _, s := range texts {
			if han(s) {
				t.Errorf("%s contains Chinese in English mode: %q", where, s)
			}
		}
	}
	checkEnglish("compare chart", tt.Texts())
	tt.RightClickAt(chartLeft(a)+320, chartTop(a)+260)
	checkEnglish("compare chart menu", tt.Menu())
	tt.CloseMenu()
	click(t, tt, "Compare")
	if !tt.HasText("Compare symbol") {
		t.Fatalf("English compare dialog lacks 'Compare symbol': %v", tt.Texts())
	}
	checkEnglish("compare dialog", tt.Texts())
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	lang.Set("")
	tt.Frame()
	tt.Frame()

	// 8. Remove ETH via hover trash button on legend row -> deleted & persisted.
	hoverRow(t, tt, "对比 ETH/USDT")
	click(t, tt, "移除对比")
	if len(a.compares) != 1 || a.compares[0].Symbol != "SOLUSDT" {
		t.Fatalf("after removing ETH: compares = %+v", a.compares)
	}
	if got := loadSettings(a.file).Charts[0].Compares; len(got) != 1 || got[0].Symbol != "SOLUSDT" {
		t.Fatalf("persisted compares after remove = %+v", got)
	}
}
