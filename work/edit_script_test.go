package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The user's own script opens in the editor from its row over the chart and
// from the object tree; a built-in kind has no such button (#262).
func TestEditScriptFromTheChart(t *testing.T) {
	const long = "Volumatic Variable Index Dynamic Average"
	setup := func(t *testing.T) *application {
		a, dir := customApp(t)
		ma, _ := kindOf("ma")
		a.addIndicator(ma)
		write(t, filepath.Join(dir, "own.pine"), "//@version=5\nindicator(\""+long+"\", overlay=true)\non = input.bool(true, \"On\")\nplot(on ? close : na)\n")
		files, _ := readScripts(dir, nil)
		a.takeScripts(files, false)
		return a
	}
	t.Run("legend", func(t *testing.T) {
		a := setup(t)
		tt := newTester(a, true)
		defer tt.Close()
		hoverRow(t, tt, "MA "+a.indicators[0].paramText())
		if _, ok := tt.Find("编辑代码"); ok {
			t.Error("a built-in kind can be edited")
		}
		hoverRow(t, tt, long)
		click(t, tt, "编辑代码")
		if a.ed == nil || a.ed.key != "pine:own" {
			t.Fatalf("the editor has %+v", a.ed)
		}
	})
	t.Run("object tree", func(t *testing.T) {
		a := setup(t)
		tt := newTester(a, true)
		defer tt.Close()
		a.openTree()
		tt.Frame()
		tt.Frame()
		click(t, tt, "编辑代码") // the only one, the MA having none
		if a.treeOpen || a.ed == nil || a.ed.key != "pine:own" {
			t.Fatalf("tree open %v, the editor has %+v", a.treeOpen, a.ed)
		}
	})
	t.Run("phone", func(t *testing.T) {
		a := setup(t)
		a.mobile, a.set.DrawTools = true, false
		tt := ui.NewTester(func() { a.render() }, 393, 759)
		defer tt.Close()
		tt.Frame()
		tt.Frame()
		r := findBounds(t, tt, long)
		tap(tt, ui.Point{X: r.X + 14, Y: r.Y + r.H/2})
		if b := findBounds(t, tt, "删除指标"); b.X+b.W > 393 {
			t.Errorf("the last button ends at %v, off the screen", b.X+b.W)
		}
		b := findBounds(t, tt, "编辑代码")
		tap(tt, ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		if a.ed == nil || a.ed.key != "pine:own" {
			t.Fatalf("the editor has %+v", a.ed)
		}
	})
}
