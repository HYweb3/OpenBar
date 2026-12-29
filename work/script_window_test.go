package main

import (
	"net/http"
	"path/filepath"
	"testing"

	"candle/lang"
	"candle/market"
)

const vidyaScript = `//@version=5
indicator("VIDYA", overlay=true)
length = input.int(5000, "Length")
mom = ta.change(close)
up = math.sum(math.max(mom, 0), length)
dn = math.sum(-math.min(mom, 0), length)
k = math.abs((up - dn) / (up + dn)) * 2 / (length + 1)
var float v = na
v := na(v[1]) ? ta.sma(close, length) : k * close + (1 - k) * v[1]
plot(v)
`

// A script's window longer than what is on the chart loads the older bars it
// takes, for every bar on screen and no further; a market without as many, a
// window past the most loaded and a download that fails say so (#261).
func TestScriptWindowLoadsItsBars(t *testing.T) {
	all := readmeBars(12_000, 3_600_000)
	for _, c := range []struct {
		name   string
		has    int // the market's bars, 0 while its pages fail
		length float64
		asked  int
		zoom   float32
		bars   int
		note   string
	}{
		{"enough", 12_000, 5000, 5, 0, 6000, ""},
		{"zoomed out", 12_000, 5000, 6, 0.6, 7000, ""},
		{"short market", 3500, 5000, 3, 0, 3500, lang.F("需要 %d 根 K 线，数据源只有 %d 根", 5001, 3500)},
		{"past the most", 12_000, 50_000, 0, 0, 1000, lang.F("需要 %d 根 K 线，最多加载 %d 根", 50_001, maxScriptBars)},
		{"the same page", -1, 5000, 1, 0, 1000, lang.F("需要 %d 根 K 线，数据源只有 %d 根", 5001, 1000)},
		{"no answer", 0, 5000, 0, 0, 1000, lang.F("需要 %d 根 K 线，历史没下载下来", 5001)},
	} {
		t.Run(c.name, func(t *testing.T) {
			pause := olderPause
			olderPause = 0
			defer func() { olderPause = pause }()
			a, dir := customApp(t)
			page := &pineHistoryPageTransport{bars: all[len(all)-max(c.has, 0):]}
			var source http.RoundTripper = page
			asked := func() int { return len(page.asked) }
			switch c.has {
			case 0:
				source = &refusing{}
			case -1:
				same := &pineHistoryTransport{page: pineHistoryPageTransport{bars: all[len(all)-1000:]}, noNew: true}
				source, asked = same, func() int { return len(same.asks) }
			}
			a.bin = market.Binance{HTTP: &http.Client{Transport: source}}
			a.bars, a.atStart = all[len(all)-1000:], false
			if c.zoom > 0 {
				a.view.spacing = c.zoom
			}
			write(t, filepath.Join(dir, "vidya.pine"), vidyaScript)
			files, _ := readScripts(dir, nil)
			a.takeScripts(files, false)
			ind := findInd(a, "pine:vidya")
			ind.Params[0] = c.length
			var queue []func()
			a.spawn = func(fn func()) { queue = append(queue, fn) }
			tt := pineHistoryTester(a)
			defer tt.Close()
			a.refreshIndicator()
			tt.Frame()
			if len(queue) > 0 && !tt.HasExactText(lang.F("正在下载历史 K 线…%d / %d", 1000, 5001)) {
				t.Errorf("no loading state in %q", tt.Texts())
			}
			for n := 0; len(queue) > 0; n++ {
				if n > 100 {
					t.Fatalf("asks without an end, %d bars", len(a.bars))
				}
				fn := queue[0]
				queue = queue[1:]
				fn()
				tt.Frame()
				tt.Frame()
			}
			from, to, _ := a.visibleSpan()
			s := a.seriesFor(ind)
			drawn := s.at(0, from) == s.at(0, from) && s.at(0, to) == s.at(0, to)
			if len(a.bars) != c.bars || drawn != (c.note == "") {
				t.Errorf("%d bars, want %d; drawn over the screen's %d to %d: %v", len(a.bars), c.bars, from, to, drawn)
			}
			if n := asked(); n != c.asked {
				t.Errorf("%d pages, want %d", n, c.asked)
			}
			if c.note != "" && !tt.HasExactText(c.note) {
				t.Errorf("no %q in %q", c.note, tt.Texts())
			}
		})
	}
}
