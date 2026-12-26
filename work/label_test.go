package main

import (
	"strconv"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A time on the chart looks as the system shapes it whatever was drawn before
// it. macOS raises the colon between digits, which MyGo misses once it trusts
// a font enough to put its short strings together itself.
func TestTimeLabelAfterOtherLabels(t *testing.T) {
	const size = 11.3 // no other test's, so that its font starts afresh
	black := s.RGB(0, 0, 0)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(200), s.Height(100)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, s.RGB(255, 255, 255), 0)
			for i := range 40 {
				label(p, 100, 20, span(strconv.Itoa(1000+i), size, black, 0), alignStart)
			}
			sp := span("13:19", size, black, 0)
			_, h := paintTextSize(p, 0, sp)
			label(p, 10, 20, sp, alignStart)
			p.RichText(10, 70-h/2, 0, sp)
		})
	}, 200, 100)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	img := tt.Image()
	ink := 0
	for y := range 60 {
		for x := range 160 {
			got, want := img.RGBAAt(x, 10+y), img.RGBAAt(x, 110+y)
			if got != want {
				t.Fatalf("pixel %d, %d of the time is %v, want %v", x, y, got, want)
			}
			if want.R < 128 {
				ink++
			}
		}
	}
	if ink == 0 {
		t.Fatal("no time drawn")
	}
}
