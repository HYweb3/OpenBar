package main

import (
	"path/filepath"
	"testing"
)

// A script's input.enum is a dropdown of the enum's titles in its
// settings (#167); picking one works the script out with it.
func TestScriptEnumInput(t *testing.T) {
	a, dir := customApp(t)
	write(t, filepath.Join(dir, "zones.pine"), `//@version=6
indicator("Zones")
enum tz
    utc  = "UTC"
    exch = "Exchange"
    ny   = "New York"
tz zone = input.enum(tz.exch, "Zone")
var map<string, float> seen = map.new<string, float>()
seen.put(str.tostring(zone), close)
plot(zone == tz.ny ? 3 : zone == tz.utc ? 1 : 2, "Pick")
`)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:zones")
	if ind == nil || a.seriesFor(ind).vm == nil || a.seriesFor(ind).vm.Err != nil {
		t.Fatal("zones did not load")
	}
	tt := newTester(a, true)
	hoverRow(t, tt, "Zones Exchange")
	click(t, tt, "指标设置")
	shot(t, tt, "enum-input")
	click(t, tt, "Exchange")
	click(t, tt, "New York")
	click(t, tt, "确认")
	ind = findInd(a, "pine:zones")
	if ind.Params[0] != 2 {
		t.Fatalf("picked New York: input %v", ind.Params[0])
	}
	if got := a.seriesFor(ind).at(0, len(a.bars)-1); got != 3 {
		t.Fatalf("the script saw %v for New York, want 3", got)
	}
}
