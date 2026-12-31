package main

import (
	"fmt"
	"testing"

	"candle/market"
)

// A wick is a point wide in whole device pixels, as TradingView's: one on a
// 1x screen, two on a Retina one, where one device pixel read faint (#76).
// Every pixel of it is the candle's color, and it runs down the body's middle.
// The bars chart's lines are as wide.
func TestWickIsAPointWide(t *testing.T) {
	for _, typ := range []string{"", "bars"} {
		for _, scale := range []float32{1, 2, 3} {
			t.Run(fmt.Sprintf("%q %gx", typ, scale), func(t *testing.T) {
				a := testApp()
				a.set.Chart.Type, a.set.Chart.Volume = typ, false
				a.set.Chart.Title, a.set.Chart.Values, a.set.Chart.Change = false, false, false
				a.bars = make([]market.Bar, 120)
				for i := range a.bars {
					a.bars[i] = market.Bar{T: int64(i) * 3600000, O: 100, H: 110, L: 90, C: 101, V: 1}
				}
				tt := newTester(a, false)
				defer tt.Close()
				tt.SetScale(scale)
				tt.Frame()
				img := tt.Image()
				up := paletteFor(false).up
				r := a.chartEl.Bounds()
				x0, x1 := int(r.X*scale), int((r.X+a.plotW)*scale)
				y0, y1 := int(r.Y*scale), int((r.Y+a.plotH)*scale)
				// The widest run of the up color is a body (the bars' close
				// tick); a few pixels above its top, the run over it is the wick.
				runAt := func(y, from, to int) (int, int) {
					start, w := -1, 0
					for x := from; x < to; x++ {
						if c := img.RGBAAt(x, y); c.R == up.R && c.G == up.G && c.B == up.B && c.A == 255 {
							if start < 0 {
								start = x
							}
							w++
						} else if start >= 0 {
							break
						}
					}
					return start, w
				}
				bodyX, bodyW, bodyY := -1, 0, 0
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; {
						s, w := runAt(y, x, x1)
						if s < 0 {
							break
						}
						if w > bodyW {
							bodyX, bodyW, bodyY = s, w, y
						}
						x = s + w
					}
				}
				if bodyX < 0 {
					t.Fatal("no candle drawn")
				}
				// The last price's line runs along the bodies' tops: a body is
				// measured a little inside it.
				bodyX, bodyW = runAt(bodyY+int(3*scale), bodyX, x1)
				wickX, wickW := runAt(bodyY-int(4*scale), bodyX-int(scale), bodyX+bodyW+int(scale))
				if want := int(scale); wickW != want {
					t.Fatalf("the wick is %d device pixels wide, want %d", wickW, want)
				}
				if typ == "" && 2*wickX+wickW != 2*bodyX+bodyW {
					t.Fatalf("the wick at %d+%d is off the body at %d+%d", wickX, wickW, bodyX, bodyW)
				}
			})
		}
	}
}

// A candle's border and a doji's cross are a point wide in whole device pixels,
// matching the wick: on a 3x iPhone a one-pixel outline read a third as thick
// as its wick in the monochrome theme.
func TestCandleBorderMatchesWickWidth(t *testing.T) {
	for _, scale := range []float32{1, 2, 3} {
		t.Run(fmt.Sprintf("%gx", scale), func(t *testing.T) {
			a := testApp()
			a.set.Chart.mono(false)
			a.set.Chart.Volume = false
			a.set.Chart.LastPrice = "none"
			a.set.Chart.Title, a.set.Chart.Values, a.set.Chart.Change = false, false, false
			a.bars = make([]market.Bar, 40)
			for i := range a.bars {
				a.bars[i] = market.Bar{T: int64(i) * 3600000, O: 100, H: 112, L: 95, C: 108, V: 1}
			}
			// Put a doji near the right so we verify its horizontal bar thickness too.
			a.bars[35] = market.Bar{T: 35 * 3600000, O: 104, H: 111, L: 97, C: 104, V: 1}
			tt := newTester(a, false)
			defer tt.Close()
			tt.SetScale(scale)
			tt.Frame()
			if scale == 3 {
				shot(t, tt, "mono-border-3x")
			}
			img := tt.Image()
			edge := paletteFor(false).text
			isEdge := func(x, y int) bool {
				c := img.RGBAAt(x, y)
				return c.R == edge.R && c.G == edge.G && c.B == edge.B && c.A == 255
			}
			isWhite := func(x, y int) bool {
				c := img.RGBAAt(x, y)
				return c.R == 255 && c.G == 255 && c.B == 255 && c.A == 255
			}
			r := a.chartEl.Bounds()
			x0, x1 := int(r.X*scale), int((r.X+a.plotW)*scale)
			yMid := int((r.Y + a.plotH*0.5) * scale)
			// Find a white candle body crossing yMid: edge left border, white interior, edge right border.
			want := int(scale)
			found := false
			for x := x0; x < x1; {
				if !isEdge(x, yMid) {
					x++
					continue
				}
				left := 0
				for x+left < x1 && isEdge(x+left, yMid) {
					left++
				}
				midStart := x + left
				white := 0
				for midStart+white < x1 && isWhite(midStart+white, yMid) {
					white++
				}
				rightStart := midStart + white
				right := 0
				for rightStart+right < x1 && isEdge(rightStart+right, yMid) {
					right++
				}
				if white >= want && right > 0 {
					found = true
					if left != want || right != want {
						t.Fatalf("white candle border width left=%d right=%d device pixels, want %d", left, right, want)
					}
					// Measure the top and bottom borders along an interior column off the center wick.
					ix := midStart
					yTop := yMid
					for yTop > int(r.Y*scale) && isWhite(ix, yTop) {
						yTop--
					}
					top := 0
					for yTop-top >= int(r.Y*scale) && isEdge(ix, yTop-top) {
						top++
					}
					yBot := yMid
					for yBot < int((r.Y+a.plotH)*scale) && isWhite(ix, yBot) {
						yBot++
					}
					bot := 0
					for yBot+bot < int((r.Y+a.plotH)*scale) && isEdge(ix, yBot+bot) {
						bot++
					}
					if top != want || bot != want {
						t.Fatalf("white candle border height top=%d bottom=%d device pixels, want %d", top, bot, want)
					}
					break
				}
				x = rightStart + max(right, 1)
			}
			if !found {
				t.Fatal("no white candle body found at plot midline")
			}
			// Verify the doji horizontal cross at bars[35] is also want device pixels tall.
			dojiX := int((r.X + a.view.x(35, a.plotW, len(a.bars))) * scale)
			dojiY := int((r.Y + a.shown.y(104, a.axis)) * scale)
			// Offset horizontally away from the center wick so we measure only the cross bar.
			armX := dojiX + want + 1
			armH := 0
			for y := dojiY - 2*want; y <= dojiY+2*want; y++ {
				if isEdge(armX, y) {
					armH++
				}
			}
			if armH != want {
				t.Fatalf("doji horizontal bar height = %d device pixels, want %d", armH, want)
			}
		})
	}
}

// Zoomed out till its border would fill it, a white candle keeps a white
// inside: black, it would read as one that fell.
func TestSmallWhiteCandlesStayHollow(t *testing.T) {
	for _, spacing := range []float32{2, 2.5, 3, 3.5} {
		a := testApp()
		a.set.Chart.mono(false)
		a.set.Chart.Volume, a.set.Chart.LastPrice = false, "none"
		a.bars = make([]market.Bar, 400)
		for i := range a.bars {
			a.bars[i] = market.Bar{T: int64(i) * 3600000, O: 100, H: 110, L: 98, C: 108, V: 1}
		}
		a.view.spacing = spacing
		tt := newTester(a, false)
		tt.SetScale(3)
		tt.Frame()
		img, r := tt.Image(), a.chartEl.Bounds()
		y := int((r.Y + a.shown.y(104, a.axis)) * 3)
		edge, run := paletteFor(false).text, 0
		for x := int((r.X + 100) * 3); x < int((r.X+a.plotW-100)*3); x++ {
			if c := img.RGBAAt(x, y); c.R != edge.R || c.G != edge.G || c.B != edge.B {
				run = 0
				continue
			}
			if run++; run > 3 {
				t.Errorf("spacing %v: a white candle is filled with its border", spacing)
				break
			}
		}
		tt.Close()
	}
}
