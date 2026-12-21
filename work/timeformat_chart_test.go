package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const formatTimeChartScript = `//@version=6
indicator("Measured move dates", overlay=true)
dateFormat = input.bool(true, "Day first")
f_dateText(int t) =>
    dFmt = dateFormat ? "dd.MM.yyyy" : "MM/dd/yyyy"
    tFmt = timeframe.isintraday ? " HH:mm" : ""
    " • " + str.format_time(t, dFmt + tFmt, syminfo.timezone)
if barstate.islast
    label.new(bar_index - 10, close, f_dateText(time), style=label.style_label_right, color=color.rgb(0,255,0), textcolor=color.black)
    moves = array.from(30.0, 10.0, 20.0)
    pLo = array.percentile_linear_interpolation(moves, 25)
    pHi = array.percentile_linear_interpolation(moves, 75)
    box.new(bar_index - 20, close + pHi, bar_index - 10, close + pLo)
`

func TestCustomFormatTimeChart(t *testing.T) {
	for _, interval := range []string{"1h", "1d"} {
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("%s/%gx", interval, scale), func(t *testing.T) {
				a, dir := customApp(t)
				a.interval = interval
				write(t, filepath.Join(dir, "dates.pine"), formatTimeChartScript)
				files, _ := readScripts(dir, nil)
				a.takeScripts(files, false)
				ind := findInd(a, "pine:dates")
				if ind == nil {
					k, _ := kindOf("pine:dates")
					t.Fatalf("date indicator did not load: %+v", k)
				}
				tt := newTester(a, true)
				defer tt.Close()
				tt.SetScale(scale)
				for _, dayFirst := range []bool{true, false, true} {
					if dayFirst {
						ind.Params[0] = 1
					} else {
						ind.Params[0] = 0
					}
					a.cell.repaintData()
					tt.Frame()
					s := a.seriesFor(ind)
					if s.vm == nil || s.vm.Err != nil {
						t.Fatalf("date indicator did not run: %+v", s.vm)
					}
					layout := "02.01.2006"
					if !dayFirst {
						layout = "01/02/2006"
					}
					if interval == "1h" {
						layout += " 15:04"
					}
					env, _ := a.pineEnv()
					want := " • " + time.UnixMilli(a.bars[len(a.bars)-1].T).In(env.Loc).Format(layout)
					labels := s.vm.Labels()
					if len(labels) != 1 || labels[0].Text != want {
						t.Fatalf("date labels = %+v, want %q", labels, want)
					}
					boxes := s.vm.Boxes()
					lastClose := a.bars[len(a.bars)-1].C
					if len(boxes) != 1 || boxes[0].Top != lastClose+27.5 || boxes[0].Bottom != lastClose+12.5 {
						t.Fatalf("percentile projection box = %+v", boxes)
					}
					if strings.Contains(strings.Join(tt.Texts(), "\n"), "str.format_time") {
						t.Fatal("chart still shows the format_time error")
					}
					img := tt.Image()
					green := 0
					for y := int(a.bounds.Y); y < int(a.bounds.Y+a.plotH); y++ {
						for x := int(chartLeft(a)); x < int(chartLeft(a)+a.plotW); x++ {
							c := img.RGBAAt(int(float32(x)*scale), int(float32(y)*scale))
							if c.G > 240 && c.R < 20 && c.B < 20 {
								green++
							}
						}
					}
					if green == 0 {
						t.Fatal("formatted date label was not drawn on the chart")
					}
				}
			})
		}
	}
}
