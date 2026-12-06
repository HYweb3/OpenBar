package pine

import (
	"errors"
	"strings"
	"testing"
)

var testEnv = Env{IntervalMs: 3_600_000, Period: "60", DayOf: func(t int64) int64 { return t / 86_400_000 }}

// A table is made once with var and filled on the last bar, by its
// functions and its methods: cells, their setters, merges, clearing; na or
// deleted ones take writes as nothing.
func TestTables(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("t", overlay = true)
var table tb = table.new(position.bottom_left, 3, 2, bgcolor = color.navy, frame_color = color.white, frame_width = 2, border_color = color.gray, border_width = 1)
var table gone = table.new(position.top_left, 1, 1)
table none = table(na)
if barstate.islast
    tb.cell(0, 0, "Close", text_color = color.white, text_halign = text.align_left, text_size = size.small)
    table.cell(table_id = tb, column = 1, row = 0, text = str.tostring(close), bgcolor = color.green)
    tb.cell(2, 0, "x")
    tb.cell(9, 9, "outside")
    tb.merge_cells(0, 1, 2, 1)
    table.cell_set_text(tb, 0, 1, "merged")
    tb.cell_set_bgcolor(0, 1, color.red)
    tb.cell_set_tooltip(0, 1, "ignored")
    tb.clear(2, 0)
    tb.set_position(position.middle_right)
    table.set_border_width(tb, 3)
    gone.delete()
    gone.cell(0, 0, "after delete")
    none.cell(0, 0, "on na")
plot(array.size(table.all))
`, closes(1, 2, 3))
	if len(s.Warnings) != 0 || !s.HasTables {
		t.Fatalf("warnings %v", s.Warnings)
	}
	checkPlot(t, m, 0, 2, 2, 1)
	tbs := m.Tables()
	if len(tbs) != 1 {
		t.Fatalf("tables %+v", tbs)
	}
	tb := tbs[0]
	if tb.Position != PosMiddleRight || tb.Cols != 3 || tb.Rows != 2 || tb.BorderWidth != 3 || tb.FrameWidth != 2 {
		t.Fatalf("table %+v", tb)
	}
	c00, c10, c20, c01 := tb.Cell(0, 0), tb.Cell(1, 0), tb.Cell(2, 0), tb.Cell(0, 1)
	if c00.Text != "Close" || c00.HAlign != AlignLeft || c00.TextSize != 2 || c10.Text != "3" || c20.Set ||
		c01.Text != "merged" || c01.Bg != float64(colors["red"]) {
		t.Fatalf("cells %+v %+v %+v %+v", c00, c10, c20, c01)
	}
	if len(tb.Merges) != 1 || tb.Merges[0] != (TableMerge{0, 1, 2, 1}) {
		t.Fatalf("merges %+v", tb.Merges)
	}
}

// The newest bar running again starts from the table as it was before it:
// a cell written on the first run and not on the next is gone.
func TestTableRerunsNewestBar(t *testing.T) {
	s, err := Compile(`//@version=6
indicator("t", overlay = true)
var table tb = table.new(position.top_right, 1, 1)
if close > 100
    tb.cell(0, 0, "big")
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	bars := closes(1, 2, 200)
	m := s.Run(nil, bars, nil, 0, testEnv)
	if c := m.Tables()[0].Cell(0, 0); c.Text != "big" {
		t.Fatalf("first run: %+v", c)
	}
	bars[2].C = 50
	m = s.Run(m, bars, nil, 2, testEnv)
	if c := m.Tables()[0].Cell(0, 0); c.Set {
		t.Fatalf("the newest bar ran again on the cell its first run wrote: %+v", c)
	}
}

// table.new with no cells, or too many, stops the script.
func TestTableSizeLimit(t *testing.T) {
	for _, dims := range []string{"0, 2", "200, 100", "na, 1"} {
		s, err := Compile("//@version=6\nindicator(\"t\")\nvar t = table.new(position.top_right, " + dims + ")\nplot(close)\n")
		if err != nil {
			t.Fatal(err)
		}
		m := s.Run(nil, closes(1, 2), nil, 0, testEnv)
		var re *RunError
		if !errors.As(m.Err, &re) || !strings.Contains(re.Msg, "table.new") || re.Bar != 0 {
			t.Fatalf("%s: %v", dims, m.Err)
		}
	}
}

// runtime.error stops the script on the bar its branch runs on, with its
// message; log.* keep their entries, formatted, the newest bar's once
// however often it runs.
func TestRuntimeErrorAndLogs(t *testing.T) {
	s, err := Compile(`//@version=6
indicator("t")
log.info("bar {0} close {1}", bar_index, close)
if close < 0
    runtime.error("never")
if bar_index == 2
    log.warning("two")
    log.error("plain")
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	bars := closes(1, 2, 3)
	m := s.Run(nil, bars, nil, 0, testEnv)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	m = s.Run(m, bars, nil, 2, testEnv)
	want := []LogEntry{{0, "info", "bar 0 close 1"}, {1, "info", "bar 1 close 2"}, {2, "info", "bar 2 close 3"}, {2, "warning", "two"}, {2, "error", "plain"}}
	if len(m.Logs) != len(want) {
		t.Fatalf("logs %+v", m.Logs)
	}
	for i := range want {
		if m.Logs[i] != want[i] {
			t.Fatalf("log %d: %+v, want %+v", i, m.Logs[i], want[i])
		}
	}

	s, err = Compile(`//@version=6
indicator("t")
if bar_index == 1
    runtime.error("stopped at " + str.tostring(close))
plot(close)
`)
	if err != nil {
		t.Fatal(err)
	}
	m = s.Run(nil, bars, nil, 0, testEnv)
	if re, ok := m.Err.(*RunError); !ok || re.Bar != 1 || re.Msg != "stopped at 2" {
		t.Fatalf("err %v", m.Err)
	}
}

// A run keeps the newest maxLogs entries.
func TestLogsKeepTheNewest(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("t")
for i = 0 to 299
    log.info("{0}", bar_index * 1000 + i)
plot(close)
`, closes(1, 2, 3))
	if len(m.Logs) != maxLogs || m.Logs[0].Msg != "1100" || m.Logs[maxLogs-1].Msg != "2299" {
		t.Fatalf("%d logs, %+v … %+v", len(m.Logs), m.Logs[0], m.Logs[len(m.Logs)-1])
	}
}

// runtime.* and log.* other than OpenBar's, or without their text, do not
// compile.
func TestRuntimeAndLogCompileErrors(t *testing.T) {
	for src, want := range map[string]string{
		`runtime.error(1)`: "runtime.error",
		`runtime.foo("x")`: "runtime.foo",
		`log.debug("x")`:   "log.debug",
		`log.info(close)`:  "log.info",
	} {
		_, err := Compile("//@version=6\nindicator(\"t\")\n" + src + "\nplot(close)\n")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}
