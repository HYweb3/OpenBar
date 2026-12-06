package pine

import (
	"math"
	"slices"

	"candle/lang"
)

// Tables are grids of cells placed at one of the chart's nine places
// (position.*), not at bars or prices. A variable holding one holds its
// id, na once deleted. A script keeps its newest maxTables; one asking for
// more than maxTableCells cells stops it.

const objTable = "table"

// Where a table sits on its pane.
const (
	PosTopLeft = iota
	PosTopCenter
	PosTopRight
	PosMiddleLeft
	PosMiddleCenter
	PosMiddleRight
	PosBottomLeft
	PosBottomCenter
	PosBottomRight
)

const maxTables, maxTableCells = 40, 10_000

// Table is one as it stands.
type Table struct {
	Position                int
	Cols, Rows              int
	Bg, Frame, Border       float64 // packed colors, NaN for none
	FrameWidth, BorderWidth float64
	Cells                   []TableCell // row by row
	Merges                  []TableMerge
	Overlay                 bool // as Label's
}

// TableCell is one cell of a table. One never set takes no room.
type TableCell struct {
	Set            bool
	Text           string
	Width, Height  float64 // percent of the pane, 0 to fit the text
	TextColor, Bg  float64
	HAlign, VAlign int
	TextSize       int // as Label's Size
}

// TableMerge is cells merged into one, the first cell's, from column and
// row Col0, Row0 to Col1, Row1.
type TableMerge struct{ Col0, Row0, Col1, Row1 int }

// Cell is the cell at col, row, nil outside the table.
func (t *Table) Cell(col, row int) *TableCell {
	if col < 0 || row < 0 || col >= t.Cols || row >= t.Rows {
		return nil
	}
	return &t.Cells[row*t.Cols+col]
}

// span is the cells from c0, r0 to c1, r1 that are in t, in order; ok is
// false for none.
func (t *Table) span(c0, r0, c1, r1 float64) (TableMerge, bool) {
	if math.IsNaN(c0 + r0) {
		return TableMerge{}, false
	}
	if math.IsNaN(c1) {
		c1 = c0
	}
	if math.IsNaN(r1) {
		r1 = r0
	}
	g := TableMerge{int(min(c0, c1)), int(min(r0, r1)), int(max(c0, c1)), int(max(r0, r1))}
	g.Col0, g.Row0 = max(g.Col0, 0), max(g.Row0, 0)
	g.Col1, g.Row1 = min(g.Col1, t.Cols-1), min(g.Row1, t.Rows-1)
	return g, g.Col0 <= g.Col1 && g.Row0 <= g.Row1
}

func (g TableMerge) overlaps(h TableMerge) bool {
	return g.Col0 <= h.Col1 && h.Col0 <= g.Col1 && g.Row0 <= h.Row1 && h.Row0 <= g.Row1
}

// Tables are those the script left, the oldest first.
func (m *Machine) Tables() []Table { return m.obj.tables.list() }

// cloneTables is k with each table's cells its own, as they change in place.
func cloneTables(k kept[Table]) kept[Table] {
	out := k.clone()
	for id, t := range out.byID {
		t.Cells, t.Merges = slices.Clone(t.Cells), slices.Clone(t.Merges)
		out.byID[id] = t
	}
	return out
}

func init() {
	tables := func(m *Machine) *kept[Table] { return &m.obj.tables }
	objMethods[objTable]["new"] = objMethod{
		params: []string{"position", "columns", "rows", "bgcolor", "frame_color", "frame_width", "border_color", "border_width", "force_overlay"},
		build: func(c *compiler, o objArgs, _ bool) cx {
			pos, cols, rows := o.num("position", PosTopRight), o.num("columns", nan), o.num("rows", nan)
			bg, frame, fw, border, bw := o.num("bgcolor", nan), o.num("frame_color", nan), o.num("frame_width", 0), o.num("border_color", nan), o.num("border_width", 0)
			ov := o.overlay(c)
			return objX(objTable, func(m *Machine) float64 {
				nc, nr := cols(m), rows(m)
				if !(nc >= 1 && nr >= 1 && nc*nr <= maxTableCells) {
					panic(&RunError{Bar: m.i, Msg: lang.F("table.new 的表格要有 1 到 %d 个格子，这里是 %v 列 %v 行", maxTableCells, nc, nr)})
				}
				t := Table{Position: int(pos(m)), Cols: int(nc), Rows: int(nr), Bg: bg(m), Frame: frame(m), FrameWidth: fw(m),
					Border: border(m), BorderWidth: bw(m), Overlay: ov(m)}
				t.Cells = make([]TableCell, t.Cols*t.Rows)
				id := m.newID()
				m.obj.tables.add(id, t, maxTables)
				return float64(id)
			})
		}}
	objMethods[objTable]["delete"] = objMethod{params: []string{"table_id"}, build: func(_ *compiler, o objArgs, _ bool) cx {
		id := o.num(o.params[0], nan)
		return voidX(func(m *Machine) { m.obj.tables.del(id(m)) })
	}}
	objMethods[objTable]["cell"] = objMethod{
		params: []string{"table_id", "column", "row", "text", "width", "height", "text_color", "text_halign", "text_valign", "text_size", "bgcolor",
			"tooltip", "text_font_family", "text_formatting"},
		build: func(_ *compiler, o objArgs, _ bool) cx {
			id, col, row, text := o.num(o.params[0], nan), o.num("column", nan), o.num("row", nan), o.text("text")
			w, h, tc, bg := o.num("width", 0), o.num("height", 0), o.num("text_color", float64(colors["black"])), o.num("bgcolor", nan)
			ha, va, ts := o.num("text_halign", AlignCenter), o.num("text_valign", AlignCenter), o.num("text_size", 3)
			return voidX(func(m *Machine) {
				tables(m).set(id(m), func(t *Table) {
					if c := t.cellAt(col(m), row(m)); c != nil {
						*c = TableCell{Set: true, Text: text(m), Width: w(m), Height: h(m), TextColor: tc(m), Bg: bg(m),
							HAlign: int(ha(m)), VAlign: int(va(m)), TextSize: int(ts(m))}
					}
				})
			})
		}}
	// The cell setters, by the parameter each takes: cell_set_text sets text.
	for param, set := range map[string]func(c *TableCell, v float64, s string){
		"text":        func(c *TableCell, _ float64, s string) { c.Text = s },
		"bgcolor":     func(c *TableCell, v float64, _ string) { c.Bg = v },
		"text_color":  func(c *TableCell, v float64, _ string) { c.TextColor = v },
		"text_size":   func(c *TableCell, v float64, _ string) { c.TextSize = int(v) },
		"text_halign": func(c *TableCell, v float64, _ string) { c.HAlign = int(v) },
		"text_valign": func(c *TableCell, v float64, _ string) { c.VAlign = int(v) },
		"width":       func(c *TableCell, v float64, _ string) { c.Width = v },
		"height":      func(c *TableCell, v float64, _ string) { c.Height = v },
	} {
		objMethods[objTable]["cell_set_"+param] = objMethod{params: []string{"table_id", "column", "row", param}, build: func(_ *compiler, o objArgs, _ bool) cx {
			id, col, row, v, s := o.num(o.params[0], nan), o.num("column", nan), o.num("row", nan), o.num(param, nan), o.text(param)
			return voidX(func(m *Machine) {
				tables(m).set(id(m), func(t *Table) {
					if c := t.cellAt(col(m), row(m)); c != nil {
						if !c.Set {
							*c = TableCell{Set: true, TextColor: float64(colors["black"]), Bg: nan, HAlign: AlignCenter, VAlign: AlignCenter, TextSize: 3}
						}
						set(c, v(m), s(m))
					}
				})
			})
		}}
	}
	// The table's setters, likewise: set_bgcolor sets bgcolor.
	for param, set := range map[string]func(t *Table, v float64){
		"position":     func(t *Table, v float64) { t.Position = int(v) },
		"bgcolor":      func(t *Table, v float64) { t.Bg = v },
		"frame_color":  func(t *Table, v float64) { t.Frame = v },
		"frame_width":  func(t *Table, v float64) { t.FrameWidth = v },
		"border_color": func(t *Table, v float64) { t.Border = v },
		"border_width": func(t *Table, v float64) { t.BorderWidth = v },
	} {
		objMethods[objTable]["set_"+param] = objMethod{params: []string{"table_id", param}, build: func(_ *compiler, o objArgs, _ bool) cx {
			id, v := o.num(o.params[0], nan), o.num(param, nan)
			return voidX(func(m *Machine) { tables(m).set(id(m), func(t *Table) { set(t, v(m)) }) })
		}}
	}
	spanned := func(name string, do func(t *Table, g TableMerge)) {
		objMethods[objTable][name] = objMethod{params: []string{"table_id", "start_column", "start_row", "end_column", "end_row"},
			build: func(_ *compiler, o objArgs, _ bool) cx {
				id := o.num(o.params[0], nan)
				c0, r0, c1, r1 := o.num("start_column", nan), o.num("start_row", nan), o.num("end_column", nan), o.num("end_row", nan)
				return voidX(func(m *Machine) {
					tables(m).set(id(m), func(t *Table) {
						if g, ok := t.span(c0(m), r0(m), c1(m), r1(m)); ok {
							do(t, g)
						}
					})
				})
			}}
	}
	spanned("clear", func(t *Table, g TableMerge) {
		for r := g.Row0; r <= g.Row1; r++ {
			for c := g.Col0; c <= g.Col1; c++ {
				*t.Cell(c, r) = TableCell{}
			}
		}
		t.Merges = slices.DeleteFunc(t.Merges, g.overlaps)
	})
	spanned("merge_cells", func(t *Table, g TableMerge) {
		if g.Col0 == g.Col1 && g.Row0 == g.Row1 || slices.ContainsFunc(t.Merges, g.overlaps) {
			return
		}
		t.Merges = append(t.Merges, g)
	})
}

// cellAt is the cell at the column and row a script gives, nil for na or
// one outside the table.
func (t *Table) cellAt(col, row float64) *TableCell {
	if math.IsNaN(col + row) {
		return nil
	}
	return t.Cell(int(col), int(row))
}
