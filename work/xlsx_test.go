package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"candle/pine"
)

// xlsxTestCell is a cell read back from a workbook: its text, and whether
// Excel holds it as a number.
type xlsxTestCell struct {
	text string
	num  bool
}

// readXLSXSheet reads sheet n (from 1) of a workbook, its cells by reference.
func readXLSXSheet(t *testing.T, data []byte, n int) map[string]xlsxTestCell {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := zr.Open(fmt.Sprintf("xl/worksheets/sheet%d.xml", n))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var ws struct {
		Cells []struct {
			Ref  string `xml:"r,attr"`
			Type string `xml:"t,attr"`
			V    string `xml:"v"`
			T    string `xml:"is>t"`
		} `xml:"sheetData>row>c"`
	}
	if err := xml.NewDecoder(f).Decode(&ws); err != nil {
		t.Fatal(err)
	}
	cells := map[string]xlsxTestCell{}
	for _, c := range ws.Cells {
		if c.Type == "inlineStr" {
			cells[c.Ref] = xlsxTestCell{text: c.T}
		} else {
			cells[c.Ref] = xlsxTestCell{text: c.V, num: true}
		}
	}
	return cells
}

func TestBuildXLSX(t *testing.T) {
	sh := []xlsxSheet{
		{Name: "绩效摘要", Rows: [][]any{{"指标", "数值"}, {"净利润", 12.5}, {"盈亏比", math.NaN()}}},
		{Name: "交易记录/1", Rows: [][]any{{"序号", "盈亏"}, {1, -3.25}}},
	}
	data, err := buildXLSX(sh)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a valid zip/xlsx: %v", err)
	}
	want := map[string]bool{
		"[Content_Types].xml": false, "_rels/.rels": false, "xl/workbook.xml": false,
		"xl/_rels/workbook.xml.rels": false, "xl/styles.xml": false,
		"xl/worksheets/sheet1.xml": false, "xl/worksheets/sheet2.xml": false,
	}
	for _, f := range zr.File {
		if _, ok := want[f.Name]; ok {
			want[f.Name] = true
		}
	}
	for name, ok := range want {
		if !ok {
			t.Errorf("xlsx missing %s", name)
		}
	}
	// Sheet names are sanitized for Excel's forbidden characters.
	var wb []byte
	for _, f := range zr.File {
		if f.Name == "xl/workbook.xml" {
			r, _ := f.Open()
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r)
			wb = buf.Bytes()
			r.Close()
		}
	}
	if !bytes.Contains(wb, []byte(`name="绩效摘要"`)) || !bytes.Contains(wb, []byte(`name="交易记录-1"`)) {
		t.Fatalf("workbook sheet names wrong: %s", wb)
	}
	// A cell's type follows its value; NaN leaves the cell blank.
	s1, s2 := readXLSXSheet(t, data, 1), readXLSXSheet(t, data, 2)
	if s1["A2"] != (xlsxTestCell{text: "净利润"}) || s1["B2"] != (xlsxTestCell{"12.5", true}) {
		t.Fatalf("sheet1 cells wrong: %v", s1)
	}
	if c, ok := s1["B3"]; ok {
		t.Fatalf("NaN written as %v, want a blank cell", c)
	}
	if s2["A2"] != (xlsxTestCell{"1", true}) || s2["B2"] != (xlsxTestCell{"-3.25", true}) {
		t.Fatalf("sheet2 cells wrong: %v", s2)
	}
	f, _ := zr.Open("xl/worksheets/sheet1.xml")
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(f)
	f.Close()
	if !strings.Contains(buf.String(), `s="1"`) {
		t.Fatalf("header cell missing bold style: %s", buf)
	}
	if _, err := buildXLSX(nil); err == nil {
		t.Fatal("empty sheets must fail")
	}
}

func TestStrategyReportSheets(t *testing.T) {
	res := &pine.StrategyResult{
		InitialCapital: 1000, Equity: 1020, NetProfit: 20, NetProfitPct: 2,
		TotalTrades: 1, WinningTrades: 1,
		Trades:      []pine.StrategyTrade{{ID: 1, Side: 1, Qty: 0.1, EntryTime: 1700000000000, ExitTime: 1700003600000, Entry: 100, Exit: 120, PnL: 2}},
		Signals:     []pine.StrategySignal{{Bar: 3, Time: 1700000000000, Kind: "entry", ID: "Long", Side: 1, Price: 100, Qty: 0.1, SL: 95, TP: 130}},
		EquityCurve: []float64{1000, 1010, 1020},
	}
	e := strategyEntry{kind: &indKind{name: "MA"}}
	sheets := strategyReportSheets(e, res, 3, time.UTC)
	if len(sheets) != 4 {
		t.Fatalf("sheets = %d, want 4", len(sheets))
	}
	if sheets[0].Name != "绩效摘要" || sheets[1].Name != "交易记录" || sheets[2].Name != "信号" || sheets[3].Name != "权益曲线" {
		t.Fatalf("sheet names = %v", []string{sheets[0].Name, sheets[1].Name, sheets[2].Name, sheets[3].Name})
	}
	if len(sheets[3].Rows) != 4 {
		t.Fatalf("equity rows = %d, want header + 3", len(sheets[3].Rows))
	}
	data, err := buildXLSX(sheets)
	if err != nil {
		t.Fatal(err)
	}
	// Numbers are numbers Excel can sum, words and times are text.
	trades := readXLSXSheet(t, data, 2)
	for ref, want := range map[string]xlsxTestCell{
		"A2": {"1", true}, "B2": {text: "多"}, "C2": {"0.1", true},
		"E2": {text: "2023-11-14 23:13:20"}, "F2": {"100", true},
	} {
		if trades[ref] != want {
			t.Errorf("trades %s = %v, want %v", ref, trades[ref], want)
		}
	}
	signals := readXLSXSheet(t, data, 3)
	for ref, want := range map[string]xlsxTestCell{
		"A2": {"3", true}, "E2": {text: "多"}, "G2": {"0.1", true}, "H2": {"95", true}, "I2": {"130", true},
	} {
		if signals[ref] != want {
			t.Errorf("signals %s = %v, want %v", ref, signals[ref], want)
		}
	}
}

// The backtest dialog's export button saves a real .xlsx workbook.
func TestStrategyBacktestExportExcelButton(t *testing.T) {
	a := testApp()
	a.bars = readmeBars(120, 3_600_000)
	a.addIndicator(kindOfMust(t, "strat_ma_cross"))
	a.stratID, a.stratOpen = a.indicators[0].ID, true
	var savedName string
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) {
		savedName, saved = name, data
		return "/tmp/" + name, nil
	}
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("导出 Excel") {
		t.Fatalf("export button missing: %v", tt.Texts())
	}
	shot(t, tt, "backtest-excel-button")
	click(t, tt, "导出 Excel")
	tt.Frame()
	if !strings.HasPrefix(savedName, "backtest-") || !strings.HasSuffix(savedName, ".xlsx") {
		t.Fatalf("bad workbook name %q", savedName)
	}
	zr, err := zip.NewReader(bytes.NewReader(saved), int64(len(saved)))
	if err != nil {
		t.Fatalf("saved file is not xlsx: %v", err)
	}
	found := false
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet2.xml" {
			found = true
		}
	}
	if !found {
		t.Fatal("workbook missing trades sheet")
	}
}
