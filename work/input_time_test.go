package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"candle/market"
	"candle/pine"
)

// inputTimeScript is issue #292's.
const inputTimeScript = `//@version=6
indicator("Test input.time", overlay=true)

startTime = input.time(timestamp("2025-01-01 00:00"), title="Start Time", confirm=true)
endTime   = input.time(timestamp("2026-01-01 00:00"), title="End Time", confirm=true)

var int t1 = na
var float p1 = na
var int t2 = na
var float p2 = na
var line trendLine = na

if na(t1) and time >= startTime
    t1 := time
    p1 := close

if not na(t1) and na(t2) and time >= endTime
    t2 := time
    p2 := close

if barstate.islast and not na(t1)
    int finalT = na(t2) ? time : t2
    float finalP = na(p2) ? close : p2
    line.delete(trendLine)
    trendLine := line.new(t1, p1, finalT, finalP, xloc=xloc.bar_time, color=color.orange, width=2)
`

// barsAround are 600 hourly bars, the 300th opening at mid.
func barsAround(mid time.Time) []market.Bar {
	bars := fakeBars(600, 3_600_000)
	shift := mid.UnixMilli() - bars[300].T
	for i := range bars {
		bars[i].T += shift
	}
	return bars
}

// scriptApp has the script src on the chart, over bars around the new year
// 2025.
func scriptApp(t *testing.T, src string) (*application, *indicator) {
	t.Helper()
	a, dir := customApp(t)
	a.bars = barsAround(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	write(t, filepath.Join(dir, "T.pine"), src)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:T")
	if ind == nil {
		t.Fatal("the script is not on the chart")
	}
	return a, ind
}

// nextDay picks the day after the one the date input labeled label has.
func nextDay(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	click(t, tt, label)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
}

// lineStart is when the script's line starts.
func lineStart(t *testing.T, a *application, ind *indicator) string {
	t.Helper()
	lines := a.seriesFor(ind).vm.Lines()
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	return time.UnixMilli(a.bars[lines[0].X1].T).UTC().Format(timeLayout)
}

// restarted is a's settings, read back from what it saves.
func restarted(t *testing.T, a *application) settings {
	t.Helper()
	data, err := json.Marshal(a.current())
	if err != nil {
		t.Fatal(err)
	}
	return parseSettings(data)
}

// The settings show each input.time; another day there moves what the script
// draws, stays after a restart, and 恢复默认 takes the script's own back.
func TestInputTimeIsSet(t *testing.T) {
	a, ind := scriptApp(t, inputTimeScript)
	if got := lineStart(t, a, ind); got != "2025-01-01 00:00" {
		t.Fatalf("by default the line starts %s", got)
	}
	tt := openInputs(a, ind)
	for _, s := range []string{"Start Time", "End Time"} {
		if !tt.HasExactText(s) {
			t.Fatalf("the settings do not show %q: %q", s, tt.Texts())
		}
	}
	nextDay(t, tt, "Test input.time Start Time")
	if got := lineStart(t, a, ind); got != "2025-01-02 00:00" {
		t.Fatalf("set to the 2nd, the line starts %s", got)
	}
	click(t, tt, "确认")

	id := ind.ID
	b := testAppFrom(restarted(t, a))
	b.bars = a.bars
	ind = b.indicatorByID(id)
	if got := lineStart(t, b, ind); got != "2025-01-02 00:00" {
		t.Fatalf("after a restart the line starts %s", got)
	}
	click(t, openInputs(b, ind), "恢复默认")
	if got := lineStart(t, b, ind); got != "2025-01-01 00:00" {
		t.Errorf("reset, the line starts %s", got)
	}
}

// 取消 puts the date back.
func TestInputTimeCancels(t *testing.T) {
	a, ind := scriptApp(t, inputTimeScript)
	tt := openInputs(a, ind)
	nextDay(t, tt, "Test input.time Start Time")
	click(t, tt, "取消")
	if got := lineStart(t, a, ind); got != "2025-01-01 00:00" {
		t.Errorf("canceled, the line starts %s", got)
	}
}

// Values saved before input.time could be set stay on their own inputs, a
// date set or not, though the input.time comes before them.
func TestInputTimeKeepsSavedParams(t *testing.T) {
	a, ind := scriptApp(t, `//@version=6
indicator("Mixed")
len = input.int(9, "Length")
from = input.time(timestamp("2025-01-01"), "From")
mult = input.float(2.5, "Mult")
plot(len)
plot(mult)
plot(from)
`)
	var saved indicator
	if err := json.Unmarshal([]byte(`{"ID":7,"Kind":"pine:T","Params":[21,3.5]}`), &saved); err != nil {
		t.Fatal(err)
	}
	a.indicators = fixIndicators([]indicator{saved})
	ind = &a.indicators[0]
	check := func(when, from string) {
		t.Helper()
		s := a.seriesFor(ind)
		at := time.UnixMilli(int64(s.at(2, 599))).UTC().Format(timeLayout)
		if !slices.Equal(ind.Params, []float64{21, 3.5}) || s.at(0, 599) != 21 || s.at(1, 599) != 3.5 || at != from {
			t.Errorf("%s: params %v, plots %v %v %s", when, ind.Params, s.at(0, 599), s.at(1, 599), at)
		}
	}
	check("as saved", "2025-01-01 00:00")
	if data, _ := json.Marshal(ind); strings.Contains(string(data), "Times") {
		t.Errorf("an untouched date is saved: %s", data)
	}
	tt := openInputs(a, ind)
	texts := strings.Join(tt.Texts(), "|")
	if l, f, m := strings.Index(texts, "Length"), strings.Index(texts, "From"), strings.Index(texts, "Mult"); l < 0 || f < l || m < f {
		t.Errorf("not in the script's order: %s", texts)
	}
	nextDay(t, tt, "Mixed From")
	check("with a date set", "2025-01-02 00:00")
}

// A date is read and set in the exchange's zone, which the settings name,
// and one not set follows the exchange of the symbol.
func TestInputTimeZone(t *testing.T) {
	a, ind := scriptApp(t, `//@version=6
indicator("Zone")
from = input.time(timestamp(2025, 1, 1, 9, 30), "From")
plot(from)
plot(request.security(syminfo.tickerid, "D", from))
`)
	at := func() [2]string {
		s := a.seriesFor(ind)
		var out [2]string
		for j := range out {
			out[j] = time.UnixMilli(int64(s.at(j, 599))).UTC().Format(timeLayout)
		}
		return out
	}
	if got := at(); got != [2]string{"2025-01-01 09:30", "2025-01-01 09:30"} {
		t.Fatalf("in UTC: %v", got)
	}
	a.symbol = "US:AAPL"
	if got := at(); got != [2]string{"2025-01-01 14:30", "2025-01-01 14:30"} {
		t.Fatalf("in New York: %v", got)
	}
	tt := openInputs(a, ind)
	if !tt.HasExactText("UTC-5") {
		t.Errorf("the settings do not name the zone: %q", tt.Texts())
	}
	nextDay(t, tt, "Zone From")
	if got := at(); got != [2]string{"2025-01-02 14:30", "2025-01-02 14:30"} {
		t.Errorf("set to the 2nd: %v", got)
	}
	tt.SetRegion(i18n.Region{Locale: "en-GB", FirstWeekday: time.Monday, HourCycle: 24})
	click(t, tt, "09")
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if got := at(); got != [2]string{"2025-01-02 15:30", "2025-01-02 15:30"} {
		t.Errorf("an hour later: %v", got)
	}
}

// A CSV file sets a date, in the exchange's zone, and one that is none
// leaves it.
func TestInputTimeCSV(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	var file string
	a.saveCSV = func(n string, data []byte) (string, error) { file = string(data); return n, nil }
	tt := openInputs(a, ind)
	importCSV(t, a, tt, "parameter,value\nStart,2020-01-02 03:04 UTC\n")
	if ind.Times != nil {
		t.Errorf("the date as it was is set: %v", ind.Times)
	}
	importCSV(t, a, tt, "parameter,value\nStart,2021-02-03 04:05\n")
	click(t, tt, "导出 CSV")
	if !tt.HasText("已导出 CSV") || !strings.Contains(file, "\nStart,2021-02-03 04:05 UTC\n") {
		t.Errorf("saved %q", file)
	}
	for _, bad := range []string{"soon", "", "2021-02-03 04:05 EST"} {
		importCSV(t, a, tt, "parameter,value\nStart,"+bad+"\n")
		if !tt.HasText("Start — 日期要写成") {
			t.Errorf("%q is not refused: %q", bad, tt.Texts())
		}
	}
	click(t, tt, "导出 CSV")
	if !strings.Contains(file, "\nStart,2021-02-03 04:05 UTC\n") {
		t.Errorf("after dates that are none: %q", file)
	}
}

// The report over chosen days trades from the date set, and a run started
// before keeps the one it started with.
func TestInputTimeInBacktestAndRuns(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	run := &autoTradeRuntime{IndID: ind.ID, Symbol: a.symbol, Interval: a.interval}
	a.freezeStrategy(run)
	day := func(i int) string { return time.UnixMilli(a.bars[i].T).UTC().Format(strategyDateLayout) }
	a.stratRange.Preset, a.stratRange.From, a.stratRange.To = "custom", day(100), day(599)
	longs := func(trades []pine.StrategyTrade, before int64) (n int) {
		for _, tr := range trades {
			if tr.Side > 0 && tr.EntryTime < before {
				n++
			}
		}
		return n
	}
	from := a.bars[400].T
	if longs(a.activeStrategyResult().res.Trades, from) == 0 {
		t.Fatal("no long before the date to compare with")
	}
	kind, _ := kindOf(ind.Kind)
	ind.setTime(kind, 0, from)
	if n := longs(a.activeStrategyResult().res.Trades, from); n != 0 {
		t.Errorf("the report has %d longs before the date set", n)
	}
	if !a.strategyChanged(run) {
		t.Error("the run does not say its strategy changed")
	}
	if len(run.Inputs) != len(ind.Params) {
		t.Errorf("the run's inputs changed: %v", run.Inputs)
	}
}

// An alert on an indicator has the date the indicator had, and keeps it on
// its own input when the script gets another.
func TestInputTimeAlert(t *testing.T) {
	const src = `//@version=6
indicator("Alert")
from = input.time(timestamp("2025-01-01"), "From")
plot(from)
`
	a, ind := scriptApp(t, src)
	kind, _ := kindOf(ind.Kind)
	set := time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC).UnixMilli()
	ind.setTime(kind, 0, set)
	a.openIndicatorAlert(ind.ID)
	a.af.price = "1"
	a.submitAlert()
	if len(a.set.Alerts) != 1 {
		t.Fatalf("no alert: %q", a.af.err)
	}
	al := restarted(t, a).Alerts[0]
	check := func(when string, kind *indKind) {
		t.Helper()
		if got := a.evalIndAlertSeries(&al, 0, kind, a.bars, true).at(0, 599); got != float64(set) {
			t.Errorf("%s: the alert has %v, want %d", when, got, set)
		}
	}
	check("as made", kind)
	s, err := pine.Compile(src + "n = input.int(3, \"N\")\nplot(n)\n")
	if err != nil {
		t.Fatal(err)
	}
	more := scriptKind(kind.key, s, "", "")
	check("with another input", &more)
	if got := a.evalIndAlertSeries(&al, 0, &more, a.bars, true).at(1, 599); got != 3 {
		t.Errorf("the input added is %v, want its default", got)
	}
}
