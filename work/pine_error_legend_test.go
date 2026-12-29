package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

const pineErrorLegendScript = `//@version=5
indicator("Array preview", overlay=true)
rows = input.int(17, "Rows", minval=16, maxval=17)
var values = array.new_float(17, 100)
if barstate.islast
    value = values.get(rows)
    box.new(bar_index-95, close*1.005, bar_index-85, close*0.995, bgcolor=color.rgb(0,255,0), border_color=color.rgb(0,255,0))
plot(close)
`

func pineErrorLegendApp(t *testing.T, src string) (*application, *indicator) {
	t.Helper()
	a, dir := customApp(t)
	a.interval = "15m"
	a.older = true
	a.spawn = func(func()) {}
	write(t, filepath.Join(dir, "preview.pine"), src)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:preview")
	if ind == nil {
		t.Fatal("preview indicator missing")
	}
	return a, ind
}

func requirePineLegendState(t *testing.T, a *application, tt *ui.Tester, ind *indicator, failed bool) {
	t.Helper()
	tt.Frame()
	tt.Frame()
	s := a.seriesFor(ind)
	if s.vm == nil {
		t.Fatal("script did not run")
	}
	if (s.vm.Err != nil) != failed {
		t.Fatalf("unexpected script error: %v", s.vm.Err)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, lang.F("运行出错：%s", "")) != failed {
		var errors []string
		for _, text := range tt.Texts() {
			if strings.Contains(text, lang.F("运行出错：%s", "")) {
				errors = append(errors, text)
			}
		}
		t.Fatalf("legend error disagrees with runtime: failed=%v errors=%v", failed, errors)
	}
	if failed {
		return
	}
	if len(s.vm.Boxes()) != 1 {
		t.Fatalf("successful script drew %d boxes", len(s.vm.Boxes()))
	}
	img := tt.Image()
	green := 0
	for y := int(a.bounds.Y); y < int(a.bounds.Y+a.plotH); y++ {
		for x := int(chartLeft(a)); x < int(chartLeft(a)+a.plotW); x++ {
			c := img.RGBAAt(x, y)
			if int(c.G) > int(c.R)+40 && int(c.G) > int(c.B)+40 {
				green++
			}
		}
	}
	if green == 0 {
		t.Fatal("successful script has no visible green box")
	}
}

func TestPineErrorLegendParameterPreview(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		t.Run(locale, func(t *testing.T) {
			before := "zh-CN"
			if !lang.Chinese() {
				before = "en"
			}
			lang.Set(locale)
			defer lang.Set(before)
			a, ind := pineErrorLegendApp(t, pineErrorLegendScript)
			tt := newTester(a, true)
			defer tt.Close()
			requirePineLegendState(t, a, tt, ind, true)
			a.openIndicator(ind.ID)
			tt.Frame()
			for _, rows := range []int{16, 17, 16} {
				r, ok := tt.Find("Array preview Rows")
				if !ok {
					t.Fatal("Rows control missing")
				}
				tt.ClickAt(testPoint(r.X+20, r.Y+r.H/2))
				tt.Frame()
				press(tt, ui.Cmd, ui.KeyA)
				tt.Type(fmt.Sprint(rows))
				tt.Frame()
				if ind.Params[0] != float64(rows) {
					t.Fatalf("Rows=%v, want %d", ind.Params[0], rows)
				}
				requirePineLegendState(t, a, tt, ind, rows == 17)
				if title := fmt.Sprintf("Array preview %d", rows); !slices.Contains(tt.Texts(), title) {
					t.Fatalf("legend title is not %q: %q", title, tt.Texts())
				}
				if !a.indDialog {
					t.Fatal("preview unexpectedly closed settings")
				}
			}
		})
	}
}

func TestPineErrorLegendLiveRecovery(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		t.Run(locale, func(t *testing.T) {
			before := "zh-CN"
			if !lang.Chinese() {
				before = "en"
			}
			lang.Set(locale)
			defer lang.Set(before)
			src := strings.Replace(pineErrorLegendScript, "value = values.get(rows)", "value = values.get(close > open ? 16 : 17)", 1)
			a, ind := pineErrorLegendApp(t, src)
			last := a.bars[len(a.bars)-1]
			last.O = last.C + 1
			a.bars[len(a.bars)-1] = last
			tt := newTester(a, true)
			defer tt.Close()
			requirePineLegendState(t, a, tt, ind, true)
			for _, failed := range []bool{false, true, false} {
				if failed {
					last.C = last.O - 1
				} else {
					last.C = last.O + 1
				}
				last.H = last.O + 2
				last.L = last.O - 2
				a.addBars([]market.Bar{last})
				a.cell.repaintData()
				requirePineLegendState(t, a, tt, ind, failed)
			}
		})
	}
}

func TestPineErrorLegendReadoutWidthAndOwner(t *testing.T) {
	src := strings.Replace(pineErrorLegendScript, "value = values.get(rows)", "value = values.get(close > open ? 16 : 17)", 1)
	a, ind := pineErrorLegendApp(t, src)
	owner := a.cell
	kind := kindOfMust(t, ind.Kind)
	last := owner.bars[len(owner.bars)-1]
	last.O = last.C + 1
	owner.bars[len(owner.bars)-1] = last
	withoutValues := *ind
	withoutValues.ID += 1000
	withoutValues.NoStatusValues = true
	tt := ui.NewTesterWith(func() {
		owner.dataRevision = ui.NewSignal(uint64(0))
		owner.hoveredBar = ui.NewSignal(len(owner.bars) - 1)
		theme := ui.Current().Theme()
		ui.Column().Style(mygostyle.Align(mygostyle.Start)).Children(func() {
			ui.Column().Label("Legend without values").Style(mygostyle.AlignSelf(mygostyle.Start)).Children(func() {
				a.legendRow(theme, paletteFor(true), &withoutValues, kind, len(owner.bars)-1, false, nil)
			})
			ui.Column().Label("Legend with values").Style(mygostyle.AlignSelf(mygostyle.Start)).Children(func() {
				a.legendRow(theme, paletteFor(true), ind, kind, len(owner.bars)-1, false, nil)
			})
		})
	}, 600, 100, ui.TesterOptions{Dark: true})
	defer tt.Close()
	a.cell = testApp().cell
	var readoutWidth float32
	check := func(failed, recovered bool) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		value := a.valueTextPrec(kind, last.C, ind.precision(kind))
		readout, shown := tt.Find(value)
		if shown == failed {
			t.Fatalf("readout %q shown=%v, failed=%v", value, shown, failed)
		}
		with := findBounds(t, tt, "Legend with values")
		without := findBounds(t, tt, "Legend without values")
		if failed {
			if with.W != without.W {
				t.Fatalf("failed readout still reserves space: with=%g, without=%g", with.W, without.W)
			}
			return
		}
		if recovered {
			text := ui.ShapeRichText([]ui.Span{span(value, 12, ui.DarkTheme().TextMuted, 0)}, mygostyle.Of(mygostyle.Font(ui.DarkTheme().Font)), 0)
			want := float32(math.Ceil(float64(text.Width))) + 1
			if readout.W != want {
				t.Fatalf("recovered readout width=%g, want %g for %q", readout.W, want, value)
			}
			readoutWidth = readout.W
		} else if readout.W != readoutWidth {
			t.Fatalf("ordinary update changed readout width: got=%g, want=%g", readout.W, readoutWidth)
		}
		if with.W <= without.W+readout.W {
			t.Fatalf("legend does not reserve readout space: with=%g, without=%g, readout=%g", with.W, without.W, readout.W)
		}
	}
	check(true, false)
	wasFailed := true
	for i, failed := range []bool{false, false, true, true, false} {
		last.C = last.O + float64(i+1)
		if failed {
			last.C = last.O - 1
		}
		owner.bars[len(owner.bars)-1] = last
		made := tt.Stats().Made
		owner.dataRevision.Update(func(v uint64) uint64 { return v + 1 })
		check(failed, wasFailed && !failed)
		if wasFailed == failed && tt.Stats().Made != made {
			t.Fatalf("market update with failed=%v recreated legend elements", failed)
		}
		wasFailed = failed
	}
	made := tt.Stats().Made
	owner.hoveredBar.Set(len(owner.bars) - 2)
	tt.Frame()
	tt.Frame()
	if tt.Stats().Made != made {
		t.Fatal("hover update recreated legend elements")
	}
}
