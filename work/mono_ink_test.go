package main

import (
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// With 白涨黑跌 the rising candles are white and the falling black, one of
// them the background's color: a long's entry, take-profit and stop lines
// are drawn in the theme's green and red all the same, not in the candles'
// colors. The left half only: the tags at the right have colored text
// either way.
func TestPaperLinesShowInMono(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := testApp()
		a.set.DrawTools = false
		a.set.Chart.mono(dark)
		tt := newTester(a, dark)
		click(t, tt, "工具")
		click(t, tt, "模拟交易")
		click(t, tt, "买入")
		acct := &a.set.Paper.Acct
		entry := acct.only().Entry
		if acct.only().Side != 1 {
			t.Fatalf("after 买入: %+v", acct.only())
		}
		tp, sl := entry*1.004, entry*0.996
		acct.Positions[0].TP, acct.Positions[0].SL = tp, sl
		a.publishUI()
		tt.MoveTo(testPoint(1319, 819))
		tt.Frame()
		tt.Frame()
		shot(t, tt, map[bool]string{false: "mono-paper-lines-light", true: "mono-paper-lines-dark"}[dark])
		k := paletteFor(dark)
		for _, l := range []struct {
			name  string
			price float64
			want  mygostyle.Color
		}{{"entry", entry, k.up}, {"take profit", tp, k.up}, {"stop loss", sl, k.down}} {
			y := chartTop(a) + a.shown.y(l.price, a.axis)
			if px := inkIn(tt, ui.Rect{X: chartLeft(a) + 4, Y: y - 2, W: a.plotW / 2, H: 5}, l.want); px < 100 {
				t.Errorf("dark %v: the %s line at y=%.1f: %d pixels of its color", dark, l.name, y, px)
			}
		}
	}
}
