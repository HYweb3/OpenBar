package main

import (
	"crypto/sha256"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/pine"
)

func renderFixture() *application {
	a := testApp()
	a.bars = fakeBars(3000, 3600000)
	a.set.Drawings = make(map[string][]drawing)
	for i, name := range []string{"ma", "rsi", "vpvr"} {
		k, _ := kindOf(name)
		a.indicators = append(a.indicators, newIndicator(k, int64(i+1), a.indicators))
	}
	for i, sym := range []string{"ETHUSDT", "SOLUSDT"} {
		bars := fakeBars(3000, 3600000)
		for j := range bars {
			bars[j].C *= 0.2 + float64(i)
		}
		a.compares = append(a.compares, &compareSeries{Symbol: sym, Bars: bars})
		a.set.Drawings[a.symbol] = append(a.set.Drawings[a.symbol], drawing{Kind: "avwap", ID: int64(100 + i), Pts: []point{{T: a.bars[200*i].T}}, BandMult: 2})
	}
	a.set.OrderBook = true
	a.ob.Symbol, a.ob.Book = a.symbol, sampleOrderBook(a.symbol)
	return a
}

// keyChange names the fields of the base's key that differ: none when the
// base painted again without being asked to.
func keyChange(a, b chartBaseKey) []string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	var out []string
	for i := range va.NumField() {
		if fmt.Sprintf("%+v", va.Field(i)) != fmt.Sprintf("%+v", vb.Field(i)) {
			out = append(out, va.Type().Field(i).Name)
		}
	}
	return out
}

func TestChartCanvasCrosshair(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("%gx", scale), func(t *testing.T) {
			render := func(cache bool) [][32]byte {
				testChartCanvas = cache
				defer func() { testChartCanvas = false }()
				a := renderFixture()
				tt := newTester(a, false)
				defer tt.Close()
				tt.SetScale(scale)
				tt.Frame()
				r := a.chartEl.Bounds()
				x, y := r.X+r.W/2, r.Y+r.H/3
				move := func(i int) { tt.MoveTo(ui.Point{X: x + float32(i)*3, Y: y + float32(i)}); tt.Frame() }
				move(0)
				tt.Frame()
				state := a.renderState()
				// The crosshair's labels first show their glyphs: on CI's
				// Windows that once makes MyGo paint the cached base again,
				// with its key, the countdown and the pane scales unchanged.
				for i := 1; i <= 4; i++ {
					move(i)
				}
				move(0)
				initial, key := state.paints, state.key
				if cache && (!state.active || initial == 0) {
					t.Fatal("static layer never painted")
				}
				var frames [][32]byte
				capture := func() { frames = append(frames, sha256.Sum256(tt.Image().Pix)) }
				for i := 1; i <= 4; i++ {
					move(i)
					capture()
				}
				if cache && initial != state.paints {
					t.Fatalf("%d static redraws during pointer moves; key fields changed: %v", state.paints-initial, keyChange(key, state.key))
				}
				for _, change := range []func(){
					func() { a.bars[len(a.bars)-1].C *= 1.001; a.cell.repaintData() },
					func() { a.view.offset -= 6; a.chartEl.Repaint() },
					func() { a.compares[0].Hidden = true; a.publishUI(); a.chartEl.Repaint() },
					func() { tt.Scroll(ui.Point{X: r.X + a.plotW + 12, Y: r.Y + a.plotH + 15}, 0, notch) },
				} {
					before := state.paints
					change()
					tt.Frame()
					capture()
					if cache && state.paints <= before {
						t.Fatal("static base stayed stale after chart change")
					}
				}
				for _, step := range []struct {
					background s.Color
					dragging   bool
					retained   bool
				}{
					{s.Hex("#32527a"), false, true},
					{s.Hex("#712d26"), true, false},
					{s.Hex("#32527a80"), false, false},
					{s.Hex("#32527a"), false, true},
				} {
					a.set.Chart.Background = hexColor(step.background)
					a.drag = dragNone
					if step.dragging {
						a.drag = dragChart
					}
					a.chartEl.Repaint()
					tt.Frame()
					capture()
					if cache && state.active != step.retained {
						t.Errorf("retained = %t with background %v and dragging = %t, want %t", state.active, step.background, step.dragging, step.retained)
					}
				}
				// The theme's own background, light then dark: the base
				// takes the new one, with none of the old left.
				a.set.Chart.Background = hexColor{}
				for _, dark := range []bool{false, true} {
					tt.SetDark(dark)
					tt.Frame()
					move(2) // the direct chart lays its high mark by the legend only as it paints again
					capture()
					// A new theme builds the chart anew, and with it its state.
					if state = a.renderState(); cache && !state.active {
						t.Errorf("theme background (dark = %t) not retained", dark)
					}
				}
				if frames[len(frames)-2] == frames[len(frames)-1] {
					t.Error("switching the theme left the chart unchanged")
				}
				return frames
			}
			direct, cached := render(false), render(true)
			for i := range direct {
				if direct[i] != cached[i] {
					t.Fatalf("frame %d differs between direct and retained rendering", i)
				}
			}
			if direct[0] == direct[3] {
				t.Fatal("crosshair stayed still")
			}
		})
	}
}

// The paper account's position, its TP and SL and an order waiting paint the
// same retained as drawn directly: still, while the TP is dragged, which
// draws directly, and once it is let go at its new price.
func TestChartCanvasPaperTrades(t *testing.T) {
	render := func(cache bool) [][32]byte {
		testChartCanvas = cache
		defer func() { testChartCanvas = false }()
		a := renderFixture()
		a.set.Drawings[a.symbol] = nil // with drawings the chart keeps paper trades out of the layer
		last := a.bars[len(a.bars)-1].C
		acct := &a.set.Paper.Acct
		*acct = newPaperAccount(1e7, 1)
		acct.open(a.symbol, 1, 0.5, last, a.bars[len(a.bars)-40].T)
		pos := &acct.Positions[0]
		pos.SL, pos.TP = last*0.995, last*1.005
		acct.place(a.symbol, orderLimit, 1, 0.1, last*0.997, last, a.bars[len(a.bars)-20].T)
		a.set.Paper.On = true

		tt := newTester(a, false)
		defer tt.Close()
		tt.SetScale(2)
		r := a.chartEl.Bounds()
		tt.MoveTo(ui.Point{X: r.X + r.W/3, Y: r.Y + r.H/2})
		tt.Frame()
		tt.Frame()
		var frames [][32]byte
		step := func(retained bool) {
			t.Helper()
			a.chartEl.Repaint()
			tt.Frame()
			frames = append(frames, sha256.Sum256(tt.Image().Pix))
			if state := a.renderState(); cache && state.active != retained {
				t.Errorf("frame %d: retained = %t, want %t", len(frames)-1, state.active, retained)
			}
		}
		step(true)
		a.drag, a.grab = dragPaper, paperGrab{id: pos.ID, part: partTP, price: last * 1.008}
		step(false)
		a.drag, a.grab = dragNone, paperGrab{}
		acct.setStop(pos.ID, false, last*1.008, last)
		a.publishUI()
		step(true)
		shot(t, tt, fmt.Sprintf("paper-retained-%t", cache))
		if frames[0] == frames[2] {
			t.Error("moving the TP left the chart unchanged")
		}
		return frames
	}
	direct, cached := render(false), render(true)
	for i := range direct {
		if direct[i] != cached[i] {
			t.Fatalf("frame %d differs between direct and retained rendering", i)
		}
	}
}

func TestChartCanvasSyncedCells(t *testing.T) {
	render := func(cache bool) [32]byte {
		testChartCanvas = cache
		defer func() { testChartCanvas = false }()
		a := layoutApp("4")
		a.set.Sync.Crosshair = true
		k, _ := kindOf("vpvr")
		for _, c := range a.cells {
			c.indicators = append(c.indicators, newIndicator(k, 1, nil))
		}
		tt := newTester(a, true)
		defer tt.Close()
		tt.SetScale(2)
		r := a.cells[0].chartEl.Bounds()
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.MoveTo(at)
		tt.Frame()
		tt.Frame()
		var initial [4]uint64
		for i, c := range a.cells {
			initial[i] = c.renderState().paints
		}
		at.X += 17
		tt.MoveTo(at)
		tt.Frame()
		if cache {
			for i, c := range a.cells {
				if initial[i] == 0 || c.renderState().paints != initial[i] {
					t.Fatalf("chart %d painted %d → %d times", i, initial[i], c.renderState().paints)
				}
			}
		}
		return sha256.Sum256(tt.Image().Pix)
	}
	if direct, cached := render(false), render(true); direct != cached {
		t.Fatal("synchronized crosshairs differ across the four charts")
	}
}

func TestRenderDeriveCache(t *testing.T) {
	a := renderFixture()
	d := &a.set.Drawings[a.symbol][0]
	ind := &a.indicators[len(a.indicators)-1]
	cs := a.compares[0]
	last := len(a.bars) - 1
	script, err := pine.Compile("//@version=5\nindicator(\"test\")\nif barstate.islast\n    line.new(bar_index-1, close[1], bar_index, close)")
	if err != nil {
		t.Fatal(err)
	}
	var series series
	kind := &indKind{key: "test", script: script}
	update := func() { series.update(kind, nil, "", a.bars, a.gen, pine.Env{}, "", a) }
	update()
	read := func() {
		a.anchored(a.bars, d)
		a.project(cs, a.bars, 0, last, false)
		a.vpvrProfile(ind, 0, last)
		series.drawingObjects()
	}
	if allocs := testing.AllocsPerRun(100, read); allocs != 0 {
		t.Fatalf("warm chart derives allocated %g times per read", allocs)
	}
	objects := series.drawingObjects()
	if len(objects.lines) == 0 {
		t.Fatal("Pine script did not create its line")
	}
	a.bars[last].C *= 1.01
	a.bars[last].H = a.bars[last].C + 1
	a.bars[last].V += 10
	cs.Bars[last].C += 5
	d.Pts[0].T = a.bars[500].T
	ind.Params[0] = 32
	update()
	idx, points := a.anchored(a.bars, d)
	wantIdx, wantPoints := computeAnchoredVWAP(a.bars, d.Pts[0].T)
	if idx != wantIdx || !slices.Equal(points, wantPoints) {
		t.Fatal("stale anchored VWAP")
	}
	prices, changes, ok := a.project(cs, a.bars, 2, last, true)
	wantPrices, wantChanges, _, valid := projectCompare(a.bars, cs.Bars, 2, last, true)
	if !ok || !valid || !slices.Equal(prices[2:], wantPrices[2:]) || !slices.Equal(changes[2:], wantChanges[2:]) {
		t.Fatal("stale compare projection")
	}
	profile := a.vpvrProfile(ind, 2, last)
	rows, va, _, _ := vpvrParams(ind)
	if want := computeVPVR(a.bars[2:], rows, va); !slices.Equal(profile.Bins, want.Bins) {
		t.Fatal("stale volume profile")
	}
	if next := series.drawingObjects(); next == objects || !slices.Equal(next.lines, series.vm.Lines()) {
		t.Fatal("stale Pine drawings")
	}
}

func TestRenderGradientQuads(t *testing.T) {
	// Path masks also receive MyGo's platform text gamma correction. Check
	// geometric pixel coverage directly instead of using those masks as an oracle.
	for _, base := range []float32{3, 60} {
		for _, scale := range []float32{1, 2} {
			points := [][2]float32{{2, 10}, {12, 50}, {31, 14}, {59, 20}}
			g := ui.LinearGradient{From: s.RGBA(30, 100, 220, .28), To: s.RGBA(30, 100, 220, .04), Angle: 180}
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(64), s.Height(64)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, s.RGB(255, 255, 255), 0)
					drawGradientQuads(p, points, base, g)
				})
			}, 64, 64)
			defer tt.Close()
			tt.SetScale(scale)
			tt.Frame()
			img := tt.Image()
			top, bottom := math.Min(float64(base), 10), math.Max(float64(base), 50)
			for y := 0; y < img.Rect.Dy(); y++ {
				for x := 0; x < img.Rect.Dx(); x++ {
					coverage := gradientPixelCoverage(points, float64(base), x, y, float64(scale))
					fraction := math.Min(math.Max(((float64(y)+.5)/float64(scale)-top)/(bottom-top), 0), 1)
					alpha := (float64(g.From.A)*(1-fraction) + float64(g.To.A)*fraction) / 255 * coverage
					got := img.RGBAAt(x, y)
					for channel, ink := range []uint8{30, 100, 220} {
						want := int(math.Round(255*(1-alpha) + float64(ink)*alpha))
						actual := []uint8{got.R, got.G, got.B}[channel]
						if delta := int(actual) - want; delta < -1 || delta > 1 {
							t.Fatalf("scale %g, base %g, pixel (%d,%d) channel %d = %d, want %d", scale, base, x, y, channel, actual, want)
						}
					}
					if got.A != 255 {
						t.Fatalf("gradient over white has alpha %d", got.A)
					}
				}
			}
		}
	}
}

func gradientPixelCoverage(points [][2]float32, base float64, x, y int, scale float64) float64 {
	const samples = 256
	var coverage float64
	for sample := range samples {
		xx := (float64(x) + (float64(sample)+.5)/samples) / scale
		for i := 1; i < len(points); i++ {
			a, b := points[i-1], points[i]
			if xx < float64(a[0]) || xx >= float64(b[0]) {
				continue
			}
			edge := float64(a[1]) + (xx-float64(a[0]))*float64(b[1]-a[1])/float64(b[0]-a[0])
			lo, hi := math.Min(edge, base), math.Max(edge, base)
			coverage += math.Max(0, math.Min(float64(y+1)/scale, hi)-math.Max(float64(y)/scale, lo)) * scale / samples
			break
		}
	}
	return coverage
}

func BenchmarkRenderHeavyCrosshair(b *testing.B) {
	testChartCanvas = true
	defer func() { testChartCanvas = false }()
	a := renderFixture()
	tt := newTester(a, false)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	r := a.chartEl.Bounds()
	x, y := r.X+r.W/2, r.Y+r.H/3
	if a.plotW <= 0 || a.shown.hi <= a.shown.lo {
		b.Fatal("chart never painted")
	}
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Frame()
	tt.Frame()
	state := a.renderState()
	initial := state.paints
	i := 0
	for b.Loop() {
		tt.MoveTo(ui.Point{X: x + float32(i%24), Y: y + float32(i%7)})
		tt.Frame()
		i++
	}
	b.ReportMetric(float64(state.paints-initial)/float64(b.N), "base-paints/op")
	if !state.active || initial == 0 || state.paints-initial >= uint64(b.N) {
		b.Fatalf("static base active=%v, initial paints=%d, final paints=%d", state.active, initial, state.paints)
	}
	if a.hoveredBar.Peek() < 0 {
		b.Fatal("pointer missed chart")
	}
}

// Frame records the MyGo scene. Image readback and software rasterization are outside the timing.
func BenchmarkRenderLayer(b *testing.B) {
	for _, name := range []string{"area", "baseline", "depth", "area/quads", "baseline/quads"} {
		b.Run(name, func(b *testing.B) {
			typ, _, quads := strings.Cut(name, "/")
			testChartCanvas = quads
			defer func() { testChartCanvas = false }()
			a := testApp()
			a.set.Chart.Type = typ
			ob := sampleOrderBook(a.symbol)
			metrics := computeBookMetrics(ob)
			k := paletteFor(false)
			w, h := float32(1320), float32(820)
			if typ == "depth" {
				w, h = 280, 140
			}
			var box ui.Element
			frames := 0
			tt := ui.NewTester(func() {
				box = ui.Box().Style(s.Width(w), s.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
					frames++
					if typ == "depth" {
						drawDepthCurve(p, r, ob, metrics, k)
						return
					}
					a.drawChart(p, r, k, 0, 0, false, nil)
				})
			}, w, h)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			start := frames
			for b.Loop() {
				box.Repaint()
				tt.Frame()
			}
			if frames-start != b.N {
				b.Fatalf("painted %d of %d frames", frames-start, b.N)
			}
		})
	}
}
