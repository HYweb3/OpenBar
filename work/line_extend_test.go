package main

import (
	"fmt"
	"image/color"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// lineShows fails t unless a line in c crosses the plot at each of xs, plot
// DIPs, within a few DIPs of the height yAt gives there. slack is how far
// along the line to look, past a gap between dashes.
func lineShows(t *testing.T, a *application, tt *ui.Tester, c color.RGBA, slack int, yAt func(x float32) float32, xs ...float32) {
	t.Helper()
	img := tt.Image()
	for _, x := range xs {
		wx, wy := win(a, x, yAt(x))
		if findColor(img, int(wx)-slack, int(wy)-4, int(wx)+slack+1, int(wy)+5, c) < 0 {
			t.Errorf("no line at x = %v of a plot %v wide", x, a.plotW)
		}
	}
}

// through is the height at x of the line through two points of the plot.
func through(x0, y0, x1, y1 float32) func(float32) float32 {
	return func(x float32) float32 {
		return float32(float64(y0) + float64(y1-y0)*float64(x-x0)/float64(x1-x0))
	}
}

// A script's line that extends reaches the pane's edge however far off
// screen its points are, and however long it is itself (issue #186).
func TestScriptLineExtendsFromFarAway(t *testing.T) {
	magenta := color.RGBA{255, 0, 255, 255}
	for _, c := range []struct {
		name     string
		from, to int     // bars of the line's points
		slope    float64 // of its price by bar, as a share of the close
		extend   string
		style    string
		old      bool // the chart scrolled back to its first bars
	}{
		{"right", 5, 15, 0, "right", "solid", false},
		{"right, 4000 on is mid-plot", 513, 523, 0, "right", "solid", false},
		{"right dashed", 5, 15, 0, "right", "dashed", false},
		{"right sloped", 5, 15, 0.0005, "right", "solid", false},
		{"right sloped dashed", 5, 15, 0.0005, "right", "dashed", false},
		{"right, itself longer than 4000", 5, 200, 0, "right", "solid", false},
		{"both", 5, 15, 0.0005, "both", "solid", false},
		{"left", 270, 280, 0, "left", "solid", true},
		{"left sloped dashed", 270, 280, 0.0005, "left", "dashed", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, dir := customApp(t)
			n := len(a.bars)
			a.view.spacing = maxSpacing
			at := n - 1
			if c.old {
				at = 20
				a.view.offset = float32(at - (n - 1))
			}
			p := a.bars[at-5].C
			price := func(bar int) float64 { return p * (1 + c.slope*float64(bar-(at-5))) }
			write(t, filepath.Join(dir, "Far Line.pine"), fmt.Sprintf(`//@version=5
indicator("Far Line", overlay=true)
if barstate.islast
    line.new(%d, %f, %d, %f, extend=extend.%s, style=line.style_%s, color=color.rgb(255, 0, 255), width=3)
`, c.from, price(c.from), c.to, price(c.to), c.extend, c.style))
			files, _ := readScripts(dir, nil)
			a.takeScripts(files, false)
			tt := newTester(a, true)
			defer tt.Close()
			m := a.mapper()
			x0, x1 := m.v.x(c.from, m.w, n), m.v.x(c.to, m.w, n)
			if d := max(m.w-x0, x1); d < 4200 {
				t.Fatalf("the line extends over only %v DIPs", d)
			}
			slack := 0
			if c.style != "solid" {
				slack = 8
			}
			lineShows(t, a, tt, magenta, slack, through(x0, m.y(price(c.from)), x1, m.y(price(c.to))), 10, m.w/2, m.w-10)
		})
	}
}

// So does a drawing that extends, which is there to click as far as it shows.
func TestDrawingExtendsFromFarAway(t *testing.T) {
	magenta := color.RGBA{255, 0, 255, 255}
	for _, c := range []struct {
		name     string
		kind     string
		from, to int
		slope    float64
		extL     bool
		extR     bool
		style    int
		old      bool
	}{
		{"trend right", "trend", 5, 15, 0, false, true, lineSolid, false},
		{"trend right sloped dashed", "trend", 5, 15, 0.0005, false, true, lineDashed, false},
		{"trend right, itself longer than 4000", "trend", 5, 200, 0, false, true, lineSolid, false},
		{"trend left", "trend", 270, 280, 0.0005, true, false, lineSolid, true},
		{"ray", "ray", 5, 15, 0.0005, false, false, lineSolid, false},
		{"channel", "channel", 5, 15, 0.0005, false, true, lineSolid, false},
		{"fib channel", "fib_channel", 5, 15, 0.0005, false, true, lineSolid, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp()
			n := len(a.bars)
			a.view.spacing = maxSpacing
			at := n - 1
			if c.old {
				at = 20
				a.view.offset = float32(at - (n - 1))
			}
			p := a.bars[at-5].C
			anchor := func(bar int) point {
				return point{T: a.bars[bar].T, P: p * (1 + c.slope*float64(bar-(at-5)))}
			}
			d := drawing{ID: 1, Kind: c.kind, Width: 3, Color: hx("#ff00ff"), Style: c.style, ExtL: c.extL, ExtR: c.extR,
				Pts: []point{anchor(c.from), anchor(c.to)}}
			if c.kind == "channel" || c.kind == "fib_channel" {
				third := anchor(c.from)
				third.P -= p * 0.005
				d.Pts, d.Levels = append(d.Pts, third), []fibLevel{{V: 0}, {V: 1}}
			}
			a.set.Drawings = map[string][]drawing{a.symbol: {d}}
			tt := newTester(a, true)
			defer tt.Close()
			m := a.mapper()
			x0, y0 := m.xy(d.Pts[0])
			x1, y1 := m.xy(d.Pts[1])
			if d := max(m.w-x0, x1); d < 4200 {
				t.Fatalf("the line extends over only %v DIPs", d)
			}
			slack := 0
			if c.style != lineSolid {
				slack = 8
			}
			yAt := through(x0, y0, x1, y1)
			lineShows(t, a, tt, magenta, slack, yAt, 10, m.w/2, m.w-10)
			for _, x := range []float32{10, m.w / 2, m.w - 10} {
				if got, _ := a.hitDrawing(m, x, yAt(x)); got == nil {
					t.Errorf("nothing to click at x = %v of a plot %v wide", x, m.w)
				}
			}
			if got, _ := a.hitDrawing(m, m.w/2, yAt(m.w/2)-40); got != nil {
				t.Error("it is there to click 40 DIPs over the line")
			}
		})
	}
}
