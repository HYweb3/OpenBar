package main

import (
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// A phone has no column of tools and no Escape key: drawing is a mode, its
// tools in a row under the chart where the bar sizes were, as TradingView's
// app has them.
const (
	phoneDrawH = 56
	phoneToolW = 56
	phoneReach = 10 // how much further a finger takes a drawing than a pointer does
)

func (a *application) startPhoneDraw() {
	a.phoneDraw = true
	a.showPhoneWatch(false)
}

// stopPhoneDraw leaves the mode, keeping a path as far as it was placed.
func (a *application) stopPhoneDraw() {
	a.phoneDraw = false
	a.putDown()
}

// inking is whether a finger on the chart draws, so that resting before it
// drags a line is no long press: a phone's drawing row is up, or a tablet has
// a tool picked.
func (a *application) inking() bool {
	if a.phone {
		return a.phoneDraw
	}
	return a.mobile && (a.tool != "" || a.creating != nil)
}

// reach is how much wider than a pointer's a drawing's hit area is.
func (a *application) reach() float32 {
	if a.mobile {
		return phoneReach
	}
	return 0
}

func (a *application) phoneDrawRow(t *ui.Theme, k palette) {
	type state struct {
		tool                        string
		hidden, magnet, undo, armed bool
	}
	armed := false // 清空 takes a second tap
	now := modelValue(a, func() state {
		return state{a.tool, a.set.HideDrawings, a.set.Magnet, len(a.undo) > 0, armed}
	})
	cell := func(key, label string, icon *ui.SVG, ink mygostyle.Color, chosen bool, click func()) {
		b := ui.ButtonBase().Key("draw-"+key).Style(mygostyle.Width(phoneToolW), mygostyle.Height(phoneDrawH-4), mygostyle.NoShrink(true), mygostyle.Radius(6)).Label(lang.T(label)).AccessSelected(chosen)
		if chosen {
			b.Style(mygostyle.Background(k.chosen))
			ink = k.accent
		}
		b.OnClick(click)
		b.Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Gap(3), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
				ui.Icon(icon).Style(mygostyle.Width(22), mygostyle.Height(22), mygostyle.TextColor(ink))
				ui.Text(lang.T(label)).Style(mygostyle.FontSize(10), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
			})
		})
	}
	ui.Row().Key("phone-draw").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(phoneDrawH), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
		cell("done", "完成", checkIcon, k.accent, false, a.stopPhoneDraw)
		ui.Box().Style(mygostyle.Width(1), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Background(k.line))
		ui.ScrollView().Key("phone-tools").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(mygostyle.Fill), mygostyle.Overflow(mygostyle.ScrollX)).Children(func() {
			ui.DynamicOn(now.Get, func(s state) {
				ui.Row().Style(mygostyle.Height(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Padding(0, 4), mygostyle.Gap(2)).Children(func() {
					for _, tl := range starTools {
						cell(tl.kind, tl.label, tl.icon, t.Text, s.tool == tl.kind, func() { a.pickTool(tl.kind) })
					}
					ink := t.Text
					if !s.undo {
						ink = ink.Alpha(0.35)
					}
					cell("undo", "撤销", undoIcon, ink, false, func() { a.undoDrawings(); a.publishUI() })
					cell("magnet", "磁吸", magnetIcon, t.Text, s.magnet, func() {
						a.set.Magnet = !a.set.Magnet
						a.save()
					})
					eye := eyeIcon
					if s.hidden {
						eye = eyeOffIcon
					}
					cell("hide", "隐藏画线", eye, t.Text, s.hidden, func() {
						a.set.HideDrawings = !a.set.HideDrawings
						a.putDown()
						a.save()
					})
					label, ink := "清空", t.Text
					if s.armed {
						label, ink = "再点清空", k.down
					}
					cell("clear", label, trashIcon, ink, false, func() {
						if armed {
							a.clearDrawings()
						}
						armed = !armed && len(a.set.Drawings[a.symbol]) > 0
						a.publishUI()
					})
				})
			})
		})
	})
}
