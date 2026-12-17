package main

import (
	"math"
	"testing"
)

// TestTabWidthSetting: the author's 外观 › 标签宽度 option must actually size
// the tabs. The setting (style.TabWidth / style.tabWidth) was merged from
// upstream v0.19.1 but had no caller in the local tab renderer after conflict
// resolution; this keeps it wired while the local tab text layout stays put.
func TestTabWidthSetting(t *testing.T) {
	for _, tc := range []struct {
		set  float64
		want float32
	}{
		{0, tabWidth}, // default keeps the local wider tab
		{120, 120},    // narrow
		{280, 280},    // extra wide
	} {
		a := testApp()
		a.set.Chart.TabWidth = tc.set
		tt := newTester(a, true)
		tt.Frame()
		tt.Frame()
		tab, ok := tt.Find("显示标签 BTC")
		if !ok {
			t.Fatalf("with TabWidth=%v no BTC tab among %q", tc.set, tt.Texts())
		}
		if math.Abs(float64(tab.W-tc.want)) > 2 {
			t.Errorf("with TabWidth=%v the tab is %.1f wide, want %.1f", tc.set, tab.W, tc.want)
		}
	}
}
