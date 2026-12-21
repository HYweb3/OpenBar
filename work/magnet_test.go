package main

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The weak magnet takes a price within magnetRange DIPs only, the strong
// one the nearest however far, and either the indicators' values too.
func TestSnapMagnetStrengths(t *testing.T) {
	bars := []market.Bar{{T: 0, O: 100, H: 110, L: 90, C: 105}, {T: 60_000, O: 105, H: 120, L: 100, C: 115}}
	m := mapper{v: view{spacing: 20}, w: 200, h: 400, bars: bars, iv: 60_000,
		sc: prices{lo: 80, hi: 130}, ax: axis{h: 400, top: 0, bottom: 1}}
	x := m.v.x(1, m.w, 2)
	far := m.y(85) // 15 below the low: 120 DIPs
	weak, strong := magnet{strength: magnetWeak}, magnet{strength: magnetStrong}
	if got := m.snap(x, far, weak); math.Abs(got.P-85) > 1e-4 {
		t.Errorf("the weak magnet took a far pointer to %v", got.P)
	}
	if got := m.snap(x, far, strong); got.P != 100 {
		t.Errorf("the strong magnet took a far pointer to %v, want the low, 100", got.P)
	}
	ma := func(int) []float64 { return []float64{86.5} }
	weak.more, strong.more = ma, ma
	if got := m.snap(x, far, weak); got.P != 86.5 {
		t.Errorf("the weak magnet passed the indicator 12 DIPs away: %v", got.P)
	}
	if got := m.snap(x, m.y(95), strong); got.P != 100 {
		t.Errorf("the strong magnet took 95 to %v, want the low, nearer than the indicator", got.P)
	}
}

// 吸附到指标 takes the values of the indicators drawn over the candles and
// shown, not of one hidden, nor one in a pane of its own.
func TestOverlayValuesForTheMagnet(t *testing.T) {
	a, tt := drawApp(t)
	for _, key := range []string{"ma", "ma", "rsi"} {
		k, _ := kindOf(key)
		a.addIndicator(k)
	}
	a.indicators[1].Params = []float64{50}
	a.indicators[1].Hidden = true
	tt.Frame()
	i := len(a.bars) - 30
	want := a.seriesFor(&a.indicators[0]).out[0][i]
	if got := a.overlayValues(i); len(got) != 1 || got[0] != want {
		t.Fatalf("overlay values at bar %d: %v, want the shown MA's only, %v", i, got, want)
	}
	if got := a.overlayValues(0); len(got) != 0 {
		t.Fatalf("before the MA has its bars it gave %v", got)
	}
}

// The magnet's menu, from the corner of its button in the column, chooses
// the weak or the strong magnet and snapping to indicators; the button
// turns it off and on again as last chosen. Drawings take their prices so.
func TestMagnetMenu(t *testing.T) {
	a, tt := drawApp(t)
	k, _ := kindOf("ma")
	a.addIndicator(k)
	tt.Frame()
	m := a.mapper()
	ma := a.seriesFor(&a.indicators[0]).out[0]
	// A bar whose MA is clear of its open, high, low and close, in sight.
	i, n := -1, len(m.bars)
	for j := n - 60; j < n-5; j++ {
		b, y := m.bars[j], m.y(ma[j])
		if math.IsNaN(ma[j]) || y < 60 || y > m.h-60 {
			continue
		}
		clear := true
		for _, p := range []float64{b.O, b.H, b.L, b.C} {
			clear = clear && math.Abs(float64(m.y(p)-y)) > 12
		}
		if clear {
			i = j
			break
		}
	}
	if i < 0 {
		t.Fatal("no bar in sight with its MA clear of its prices")
	}
	b, x := m.bars[i], m.v.x(i, m.w, n)
	nearest := func(y float32) float64 {
		best, at := float32(math.Inf(1)), 0.0
		for _, p := range []float64{b.O, b.H, b.L, b.C} {
			if d := float32(math.Abs(float64(m.y(p) - y))); d < best {
				best, at = d, p
			}
		}
		return at
	}
	hline := func(y float32) float64 {
		t.Helper()
		clickTool(t, tt, "水平线")
		clickPlot(tt, a, x, y)
		ds := drawings(a)
		if len(ds) == 0 {
			t.Fatal("no line drawn")
		}
		return ds[len(ds)-1].Pts[0].P
	}
	farY := min(m.y(b.H), m.y(b.L), m.y(ma[i])) - 40 // above everything of the bar

	click(t, tt, "磁吸选项")
	click(t, tt, "强磁铁")
	if !a.set.Magnet || !a.set.StrongMagnet || a.magnetMenu {
		t.Fatalf("强磁铁: magnet %v, strong %v, menu open %v", a.set.Magnet, a.set.StrongMagnet, a.magnetMenu)
	}
	if got, want := hline(farY), nearest(farY); got != want {
		t.Fatalf("the strong magnet took a pointer 40 DIPs off to %v, want %v", got, want)
	}
	nearMA := m.y(ma[i]) + 3
	if got := hline(nearMA); got == ma[i] {
		t.Fatal("snapped to the MA with 吸附到指标 off")
	}

	click(t, tt, "磁吸选项")
	click(t, tt, "吸附到指标")
	if !a.set.SnapIndicators {
		t.Fatal("吸附到指标 stayed off")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := hline(nearMA); got != ma[i] {
		t.Fatalf("吸附到指标 took 3 DIPs off the MA to %v, want the MA's %v", got, ma[i])
	}

	click(t, tt, "磁吸") // off
	click(t, tt, "磁吸") // on again, strong as before
	if !a.set.Magnet || !a.set.StrongMagnet || !a.set.SnapIndicators {
		t.Fatalf("turned off and on: magnet %v, strong %v, indicators %v", a.set.Magnet, a.set.StrongMagnet, a.set.SnapIndicators)
	}

	click(t, tt, "磁吸选项")
	click(t, tt, "弱磁铁")
	if a.set.StrongMagnet {
		t.Fatal("弱磁铁 left the strong magnet on")
	}
	if got, free := hline(farY), float64(m.sc.at(farY, m.ax)); math.Abs(got-free) > 1e-6*free {
		t.Fatalf("the weak magnet took a pointer 40 DIPs off to %v, want it where it was, %v", got, free)
	}
	if got := hline(nearMA); got != ma[i] {
		t.Fatalf("the weak magnet with 吸附到指标 took 3 DIPs off the MA to %v, want %v", got, ma[i])
	}
}

// A settings file from before the strong magnet keeps its magnet, as the
// weak one; the choices are kept from one run to the next.
func TestMagnetSettingsKept(t *testing.T) {
	old := parseSettings([]byte(`{"Magnet": true}`))
	if !old.Magnet || old.StrongMagnet || old.SnapIndicators {
		t.Fatalf("an old file's magnet: %v, strong %v, indicators %v", old.Magnet, old.StrongMagnet, old.SnapIndicators)
	}
	set := defaultSettings()
	set.Magnet, set.StrongMagnet, set.SnapIndicators = false, true, true
	data, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	got := parseSettings(data)
	if got.Magnet || !got.StrongMagnet || !got.SnapIndicators {
		t.Fatalf("kept: magnet %v, strong %v, indicators %v", got.Magnet, got.StrongMagnet, got.SnapIndicators)
	}
}

// In English the magnet's menu reads in English.
func TestMagnetMenuEnglish(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	_, tt := drawApp(t)
	click(t, tt, "Magnet options")
	for _, s := range []string{"Weak magnet", "Strong magnet", "Snap to indicators"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("no %q in the menu", s)
		}
	}
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese in the magnet's menu: %q", s)
		}
	}
}
