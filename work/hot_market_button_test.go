package main

import (
	"testing"

	"candle/lang"
)

// The hot shortcut sits right after replay on the top bar and toggles the
// market heatmap that the author added for issue #121.
func TestHotMarketButtonTogglesMap(t *testing.T) {
	a, _ := marketMapApp(t)
	a.set.DrawTools = false
	tt := newTester(a, true)
	tt.Frame()

	if a.mkt.Open {
		t.Fatal("map open before clicking hot button")
	}
	r, ok := tt.Find("热门")
	if !ok {
		t.Fatalf("hot button not found on the top bar: %v", tt.Texts())
	}
	tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
	if !a.mkt.Open {
		t.Fatalf("clicking hot button did not open the market map: %v", tt.Texts())
	}
	if _, ok := tt.Find("热力图区域"); !ok {
		t.Errorf("market map dialog not shown after opening in %v", tt.Texts())
	}

	// The button toggles: with the map open it closes it. Close the dialog
	// first so the second click lands on the top-bar button again.
	a.closeMarketMap()
	tt.Frame()
	r2, ok := tt.Find("热门")
	if !ok {
		t.Fatalf("hot button vanished after closing map: %v", tt.Texts())
	}
	tt.ClickAt(testPoint(r2.X+r2.W/2, r2.Y+r2.H/2))
	tt.Frame()
	tt.Frame()
	if !a.mkt.Open {
		t.Fatal("clicking hot button after close did not reopen the map")
	}
}

// The shortcut's label and tooltip have English, so the English top bar is
// free of Chinese after the button was added.
func TestHotMarketButtonEnglish(t *testing.T) {
	a, _ := marketMapApp(t)
	a.set.DrawTools = false
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	tt := newTester(a, false)
	tt.Frame()
	tt.Frame()
	for _, txt := range tt.Texts() {
		if han(txt) {
			t.Errorf("English top bar showed Chinese after hot button: %q", txt)
		}
	}
	if !tt.HasText("Hot") {
		t.Errorf("hot button label missing in English: %v", tt.Texts())
	}
}
