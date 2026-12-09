package main

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"candle/pine"
)

func TestBuildXLSX(t *testing.T) {
	sh := []xlsxSheet{
		{Name: "绩效摘要", Rows: [][]string{{"指标", "数值"}, {"净利润", "12.5"}}, NumColumns: map[int]bool{1: true}},
		{Name: "交易记录/1", Rows: [][]string{{"序号", "盈亏"}, {"1", "-3.25"}}, NumColumns: map[int]bool{0: true, 1: true}},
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
	// Numeric cells are written as numbers, headers get the bold style.
	var s1 []byte
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			r, _ := f.Open()
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(r)
			s1 = buf.Bytes()
			r.Close()
		}
	}
	text := string(s1)
	if !strings.Contains(text, `t="inlineStr"`) || !strings.Contains(text, `<v>12.5</v>`) {
		t.Fatalf("sheet1 cells wrong: %s", text)
	}
	if !strings.Contains(text, `s="1"`) {
		t.Fatalf("header cell missing bold style: %s", text)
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
		Signals:     []pine.StrategySignal{{Bar: 3, Time: 1700000000000, Kind: "entry", ID: "Long", Side: 1, Price: 100}},
		EquityCurve: []float64{1000, 1010, 1020},
	}
	e := strategyEntry{kind: &indKind{name: "MA"}}
	sheets := strategyReportSheets(e, res, 3)
	if len(sheets) != 4 {
		t.Fatalf("sheets = %d, want 4", len(sheets))
	}
	if sheets[0].Name != "绩效摘要" || sheets[1].Name != "交易记录" || sheets[2].Name != "信号" || sheets[3].Name != "权益曲线" {
		t.Fatalf("sheet names = %v", []string{sheets[0].Name, sheets[1].Name, sheets[2].Name, sheets[3].Name})
	}
	if len(sheets[1].Rows) != 2 || !strings.Contains(strings.Join(sheets[1].Rows[1], "|"), "多") {
		t.Fatalf("trades rows wrong: %v", sheets[1].Rows)
	}
	if len(sheets[3].Rows) != 4 {
		t.Fatalf("equity rows = %d, want header + 3", len(sheets[3].Rows))
	}
	// The whole report must still build into a valid workbook.
	if _, err := buildXLSX(sheets); err != nil {
		t.Fatal(err)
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
