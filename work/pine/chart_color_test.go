package pine

import (
	"testing"

	"candle/market"
)

// chart.fg_color / chart.bg_color are the chart's theme colors. They must
// compile (table cell text_color/bgcolor use them) and follow the colors the
// host puts in Env, falling back to a readable light theme when unset.
func TestChartThemeColors(t *testing.T) {
	src := `//@version=6
indicator("Chart colors")
plot(close, color = chart.fg_color)
plot(close, color = chart.bg_color)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	bars := []market.Bar{bar(0, 1, 2, 0, 1), bar(1, 1, 2, 0, 1)}
	base := Env{IntervalMs: 3_600_000, Period: "60", DayOf: func(t int64) int64 { return t / 86_400_000 }}

	// Unset: light-theme fallback, ink (dark) for fg, paper (white) for bg.
	m := s.Run(nil, bars, nil, 0, base)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	if got := uint32(m.PlotColors[0][0]); got != colors["black"] {
		t.Fatalf("default fg = %08x, want %08x", got, colors["black"])
	}
	if got := uint32(m.PlotColors[1][0]); got != colors["white"] {
		t.Fatalf("default bg = %08x, want %08x", got, colors["white"])
	}

	// Host injects a dark theme (light ink on near-black paper).
	env := base
	env.FgColor = colors["white"]
	env.BgColor = 0x131722ff
	m = s.Run(nil, bars, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	if got := uint32(m.PlotColors[0][0]); got != colors["white"] {
		t.Fatalf("injected fg = %08x, want %08x", got, colors["white"])
	}
	if got := uint32(m.PlotColors[1][0]); got != 0x131722ff {
		t.Fatalf("injected bg = %08x, want 0x131722ff", got)
	}
}

// A table cell using chart.fg_color/bg_color compiles and carries the theme
// colors into the drawn table, which is the exact pattern that used to fail.
func TestChartThemeColorsInTable(t *testing.T) {
	src := `//@version=6
indicator("Table colors")
var tbl = table.new(position.top_right, 1, 1)
table.cell(tbl, 0, 0, "状态", text_color = chart.fg_color, bgcolor = chart.bg_color)
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	bars := []market.Bar{bar(0, 1, 2, 0, 1)}
	env := Env{IntervalMs: 3_600_000, Period: "60", DayOf: func(t int64) int64 { return t / 86_400_000 },
		FgColor: colors["white"], BgColor: 0x131722ff}
	m := s.Run(nil, bars, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	tables := m.Tables()
	if len(tables) != 1 || len(tables[0].Cells) != 1 {
		t.Fatalf("tables = %+v", tables)
	}
	c := tables[0].Cells[0]
	if uint32(c.TextColor) != colors["white"] || uint32(c.Bg) != 0x131722ff {
		t.Fatalf("cell colors fg=%08x bg=%08x", uint32(c.TextColor), uint32(c.Bg))
	}
}
