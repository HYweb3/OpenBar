package main

import (
	"image"
	"testing"

	"candle/lang"

	"github.com/egoist/mygo/ui"
)

func assertHexagonSettingsIcon(t *testing.T, tt *ui.Tester, r ui.Rect, size float32) {
	t.Helper()
	img := tt.Image()
	bg := img.RGBAAt(int(r.X)+2, int(r.Y)+2)
	ink := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		diff := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return diff(c.R, bg.R)+diff(c.G, bg.G)+diff(c.B, bg.B) > 90
	}
	for _, p := range []struct {
		name string
		x, y float32
		ink  bool
	}{
		{"hexagon top", 8, 2, true},
		{"hexagon bottom", 8, 14, true},
		{"hexagon left vertex", 1, 8, true},
		{"hexagon right vertex", 15, 8, true},
		{"circle top", 8, 5.5, true},
		{"circle bottom", 8, 10.5, true},
		{"circle left", 5.5, 8, true},
		{"circle right", 10.5, 8, true},
		{"central hole", 8, 8, false},
		{"outside upper left", 2, 2, false},
		{"outside upper right", 14, 2, false},
		{"outside lower left", 2, 14, false},
		{"outside lower right", 14, 14, false},
	} {
		x := r.X + r.W/2 + (p.x-8)*size/16
		y := r.Y + r.H/2 + (p.y-8)*size/16
		got := ink(int(x), int(y))
		if p.ink {
			for yy := int(y - 0.5); yy <= int(y+0.5); yy++ {
				for xx := int(x - 0.5); xx <= int(x+0.5); xx++ {
					got = got || ink(xx, yy)
				}
			}
		}
		if got != p.ink {
			t.Errorf("%s (size=%v): rendered ink = %v, want %v", p.name, size, got, p.ink)
		}
	}
}

func TestSettingsIconHexagonAndClick(t *testing.T) {
	for _, theme := range []struct {
		name string
		dark bool
	}{{"dark", true}, {"light", false}} {
		t.Run(theme.name+"/chart", func(t *testing.T) {
			a := testApp()
			tt := newTester(a, theme.dark)
			t.Cleanup(tt.Close)
			r, ok := tt.Find(lang.T("图表设置"))
			if !ok {
				t.Fatal("chart settings button is missing")
			}
			shot(t, tt, "settings-icon-"+theme.name)
			shotOf(t, tt, "settings-icon-"+theme.name+"-button", image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)))
			assertHexagonSettingsIcon(t, tt, r, 19)
			click(t, tt, lang.T("图表设置"))
			if !a.dialog || !a.editing || !tt.HasText(lang.T("恢复默认")) {
				t.Error("clicking the chart settings icon did not show the settings dialog")
			}
		})

		t.Run(theme.name+"/indicator-legend", func(t *testing.T) {
			a := withIndicators("ma")
			tt := newTester(a, theme.dark)
			t.Cleanup(tt.Close)
			hoverRow(t, tt, "MA 5")
			r, ok := tt.Find(lang.T("指标设置"))
			if !ok {
				t.Fatal("indicator legend settings button is missing")
			}
			assertHexagonSettingsIcon(t, tt, r, 15)
			click(t, tt, lang.T("指标设置"))
			if !a.indDialog {
				t.Error("clicking the indicator legend settings icon did not open indicator settings")
			}
		})

		t.Run(theme.name+"/drawing-bar", func(t *testing.T) {
			a := testApp()
			if !theme.dark {
				a.set.Chart.Theme = "light"
			}
			a.set.FavBar, a.set.Magnet = false, false
			tt := newTester(a, theme.dark)
			t.Cleanup(tt.Close)
			m := a.mapper()
			a.set.Drawings = map[string][]drawing{a.symbol: {{
				ID: 1, Kind: "trend", Width: 2,
				Pts: []point{m.snap(300, 300, magnet{}), m.snap(600, 200, magnet{})},
			}}}
			a.sel = 1
			a.publishUI()
			tt.Frame()
			tt.Frame()
			r, ok := tt.Find(lang.T("画线设置"))
			if !ok {
				t.Fatal("drawing toolbar settings button is missing")
			}
			assertHexagonSettingsIcon(t, tt, r, 16)
			click(t, tt, lang.T("画线设置"))
			if !a.drawDialog {
				t.Error("clicking the drawing toolbar settings icon did not open drawing settings")
			}
		})

		t.Run(theme.name+"/object-tree", func(t *testing.T) {
			a := withIndicators("ma")
			tt := newTester(a, theme.dark)
			t.Cleanup(tt.Close)
			m := a.mapper()
			a.set.Drawings = map[string][]drawing{a.symbol: {{
				ID: 1, Kind: "hline", Width: 2,
				Pts: []point{m.snap(300, 300, magnet{})},
			}}}
			click(t, tt, lang.T("对象树"))
			if !a.treeOpen {
				t.Fatal("object tree did not open")
			}
			indRect, ok := tt.Find(lang.T("指标设置"))
			if !ok {
				t.Fatal("object tree indicator settings button is missing")
			}
			assertHexagonSettingsIcon(t, tt, indRect, 15)
			drawRect, ok := tt.Find(lang.T("画线设置"))
			if !ok {
				t.Fatal("object tree drawing settings button is missing")
			}
			assertHexagonSettingsIcon(t, tt, drawRect, 15)

			click(t, tt, lang.T("指标设置"))
			if !a.indDialog {
				t.Error("clicking object tree indicator settings icon did not open indicator settings")
			}
			click(t, tt, lang.T("取消"))

			click(t, tt, lang.T("对象树"))
			click(t, tt, lang.T("画线设置"))
			if !a.drawDialog {
				t.Error("clicking object tree drawing settings icon did not open drawing settings")
			}
		})
	}
}
