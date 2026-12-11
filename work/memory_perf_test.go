package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"runtime"
	"strconv"
	"testing"

	"candle/deriv"
	"candle/market"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Report live Go memory after construction, separately from allocation traffic.
func benchResident(b *testing.B, load func() any) {
	var bytes, objects int64
	for range b.N {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		keep := load()
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(keep)
		bytes += int64(after.HeapAlloc) - int64(before.HeapAlloc)
		objects += int64(after.HeapObjects) - int64(before.HeapObjects)
	}
	b.ReportMetric(float64(bytes)/float64(b.N), "live-B/op")
	b.ReportMetric(float64(objects)/float64(b.N), "live-objs/op")
}

func BenchmarkResidentHeatmap(b *testing.B)         { benchHeatmap(b, 8, 1) }
func BenchmarkResidentHeatmapOverview(b *testing.B) { benchHeatmap(b, 120, 1) }

func BenchmarkResidentHeatmapFractionalOverview(b *testing.B) { benchHeatmap(b, 120, .85) }

func benchHeatmap(b *testing.B, minutes int, rowHeight float32) {
	benchResident(b, func() any {
		f := new(bookFeed)
		book := &market.Book{Bids: make(map[float64]float64), Asks: make(map[float64]float64)}
		for i := range depthCap {
			mid := float64(10000 + i%40)
			clear(book.Bids)
			clear(book.Asks)
			for j := range 25 {
				book.Bids[mid-float64(j+1)] = float64((i+j)%17 + 1)
				book.Asks[mid+float64(j+1)] = float64((i+j)%19 + 1)
			}
			f.addDepth([]depthCol{depthColumn(book, mid, 1, int64(i+120)*1000)})
		}
		a := testApp()
		a.interval = "1m"
		a.bars = make([]market.Bar, minutes)
		spacing := 480 / float32(minutes)
		for i := range a.bars {
			a.bars[i].T = (int64(i) + 2) * 60000
		}
		a.books[a.symbol], f.step = f, 1
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(480), s.Height(160)).Draw(func(p *ui.Painter, r ui.Rect) {
				paintHeatmap(a, canvas{p: p, r: r, from: 0, to: minutes - 1, sp: spacing, x: func(i int) float32 { return (float32(i) + 0.5) * spacing }, y: func(v float64) float32 { return float32(10100-v) * rowHeight }}, nil, nil, nil)
			})
		}, 480, 160)
		tt.Frame()
		if len(f.heat.tiles) == 0 {
			b.Fatal("no visible tiles")
		}
		_ = tt.Image()
		return f
	})
}

func perfFootprint(n int) *footprint {
	fp := newFootprint(0, 1)
	for i := range n {
		for j := range 25 {
			fp.count(market.Trade{ID: int64(i*25 + j + 1), Price: float64(100 + j), Qty: float64(j+1) * 0.137, Buy: j%2 == 0}, int64(i)*60000)
		}
	}
	return fp
}
func BenchmarkResidentOrderBook(b *testing.B) {
	benchResident(b, func() any {
		f := new(bookFeed)
		for i := range obiKeep {
			f.add([]obiPoint{{t: int64(i+1) * 1000, v: float64(i%197) / 197}})
		}
		return f
	})
}

func BenchmarkResidentFootprint(b *testing.B) {
	benchResident(b, func() any { return perfFootprint(4320) })
}
func BenchmarkFootprintLevels(b *testing.B) {
	bar := perfFootprint(1).bars[0]
	scratch, _ := bar.levels(2)
	for b.Loop() {
		levels, poc := bar.levelsInto(2, scratch)
		if len(levels) != 13 || levels[poc].Ask+levels[poc].Bid == 0 {
			b.Fatal("lost rows")
		}
	}
}
func BenchmarkResidentIcons(b *testing.B) {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for i := range img.Pix {
		img.Pix[i] = byte(i / 4)
	}
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	benchResident(b, func() any {
		a := testApp()
		a.spawn = func(f func()) { f() }
		a.icons.urls = map[string]string{}
		a.icons.fetch = func(context.Context, string) ([]byte, error) { return buf.Bytes(), nil }
		for i := range 300 {
			key := strconv.Itoa(i)
			a.icons.urls[key] = "https://example.invalid/" + key
			a.icon(key)
			if a.icon(key) == nil {
				b.Fatal(key)
			}
		}
		return a.icons
	})
}
func BenchmarkLiqMapDraw(b *testing.B)   { benchLiqMap(b, false) }
func BenchmarkLiqMapRaster(b *testing.B) { benchLiqMap(b, true) }

func benchLiqMap(b *testing.B, raster bool) {
	a := testApp()
	a.interval = "5m"
	a.indicators = []indicator{{Kind: "liqmap"}}
	const n = 144
	bars := make([]market.Bar, n)
	m := deriv.Map{Bins: liqMapBins, Range: deriv.Range{Min: 0, Max: 240}, Scale: 16, Long: make([]float32, n*liqMapBins), Short: make([]float32, n*liqMapBins)}
	for i := range bars {
		bars[i].T = int64(i) * 300000
		m.Times = append(m.Times, bars[i].T)
	}
	for i := range m.Long {
		m.Long[i] = float32(i%16 + 1)
	}
	a.lmap = &liqMapState{m: compactLiqMap(m), rev: 1}
	var el ui.Element
	frames := 0
	tt := ui.NewTester(func() {
		el = ui.Box().Style(s.Width(576), s.Height(480)).Draw(func(p *ui.Painter, r ui.Rect) {
			a.drawLiqMap(p, r, bars, func(i int) float32 { return float32(i*4 + 2) }, 4, func(v float64) float32 { return 480 - float32(v)*2 })
			frames++
		})
	}, 576, 480)
	tt.Frame()
	for range 4 {
		el.Repaint()
		tt.Frame()
	}
	before := frames
	for b.Loop() {
		el.Repaint()
		tt.Frame()
		if raster {
			_ = tt.Image()
		}
	}
	if frames-before != b.N {
		b.Fatalf("drew %d frames for %d iterations", frames-before, b.N)
	}
}

func BenchmarkFootprintDraw(b *testing.B) {
	for _, space := range []int{24, 96} {
		b.Run(strconv.Itoa(space), func(b *testing.B) {
			a := testApp()
			a.interval = "1m"
			a.fp = perfFootprint(8)
			a.fp.since = -1
			bars := make([]market.Bar, 8)
			for i := range bars {
				bars[i] = market.Bar{T: int64(i) * 60000, O: 110, C: 112, L: 100, H: 124}
			}
			var el ui.Element
			tt := ui.NewTester(func() {
				el = ui.Box().Style(s.Width(768), s.Height(400)).Draw(func(p *ui.Painter, r ui.Rect) {
					a.drawFootprint(p, r, paletteFor(true), bars, view{spacing: float32(space)}, 0, 7, func(v float64) float32 { return float32(125-v) * 16 }, 1, func(v float32) float32 { return v }, func(int, int) { b.Fatal("no footprint") })
				})
			}, 768, 400)
			tt.Frame()
			for range 4 {
				el.Repaint()
				tt.Frame()
			}
			for b.Loop() {
				el.Repaint()
				tt.Frame()
			}
		})
	}
}

// Two columns, with the last extended to the plot edge. At the second zoom
// several one-DIP bands overlap, so alpha must blend in original draw order.
func TestLiqMapCachedPixels(t *testing.T) {
	a := testApp()
	a.interval = "5m"
	a.indicators = []indicator{{Kind: "liqmap"}}
	m := deriv.Map{Times: []int64{0, 300000}, Range: deriv.Range{Min: 0, Max: 8}, Bins: 8, Scale: 16, Long: make([]float32, 16), Short: make([]float32, 16)}
	for i := range m.Long {
		m.Long[i] = float32(i + 1)
	}
	a.lmap = &liqMapState{m: compactLiqMap(m), rev: 1}
	bars := []market.Bar{{T: 0}, {T: 300000}}
	for _, dy := range []float32{3, 0.31} {
		y := func(v float64) float32 { return 28 - float32(v)*dy }
		width := float32(11.3)
		render := func(reference bool) []byte {
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(40), s.Height(32)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, s.Hex("#2b3f53"), 0)
					if !reference {
						a.drawLiqMap(p, r, bars, func(i int) float32 { return (float32(i) + 0.5) * width }, width, y)
						return
					}
					for c := range 2 {
						left := float32(c) * width
						right := width
						if c == 1 {
							right = r.W
						}
						for b := range 8 {
							v := m.Long[c*8+b] / 16
							top := y(float64(b + 1))
							p.Fill(ui.Rect{X: left, Y: top, W: right - left, H: max(y(float64(b))-top, 1)}, liqMapLow.Mix(liqMapHigh, v).Alpha(.05+.25*v), 0)
						}
					}
				})
			}, 40, 32)
			tt.Frame()
			return tt.Image().Pix
		}
		if !bytes.Equal(render(true), render(false)) {
			t.Fatalf("cached pixels differ at %g DIPs per row", dy)
		}
	}
}
