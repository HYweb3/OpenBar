package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// everyInput has an input of each kind, titles that repeat, and inputs that
// are not to be set.
const everyInput = `//@version=6
strategy("Every Input", overlay = true, initial_capital = 5000, commission_type = strategy.commission.percent, commission_value = 0.04)
len = input.int(9, "Length", minval = 2, maxval = 200, group = "Fast")
len2 = input.int(21, "Length", minval = 2, maxval = 200, group = "Slow")
shift = input.float(-0.5, "+Shift", minval = -5, maxval = 5)
short = input.bool(true, "Allow Short")
mode = input.string("=EMA", "Mode", options = ["=EMA", "-SMA", "'Raw"])
src = input.source(hl2, "Source")
from = input.time(timestamp(2020, 1, 2, 3, 4), "Start")
tf = input.timeframe("240", "Higher TF")
col = input.color(#2962ff80, "Line Color")
mult = input.int(10, "Multiplier", options = [10, 20])
session = input.session("0930-1600", "Session")
a = mode == "-SMA" ? ta.sma(src, len) : ta.ema(src, len)
b = ta.ema(close, len2)
if ta.crossover(a, b + shift) and time > from
    strategy.entry("L", strategy.long)
if ta.crossunder(a, b + shift)
    if short
        strategy.entry("S", strategy.short)
    else
        strategy.close("L")
plot(a, "A", color = col)
`

// strategyApp has the strategy src on the chart, over 600 hourly bars.
func strategyApp(t *testing.T, src string) (*application, *indicator) {
	t.Helper()
	a, dir := customApp(t)
	a.bars = readmeBars(600, 3_600_000)
	write(t, filepath.Join(dir, "S.pine"), src)
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, false)
	ind := findInd(a, "pine:S")
	if ind == nil {
		t.Fatal("the strategy is not on the chart")
	}
	return a, ind
}

// exportedWorkbook is the workbook the report's export button saves.
func exportedWorkbook(t *testing.T, a *application) []byte {
	t.Helper()
	var saved []byte
	a.saveXLSX = func(name string, data []byte) (string, error) { saved = data; return name, nil }
	a.stratOpen = true
	tt := newTester(a, true)
	click(t, tt, lang.T("导出 Excel"))
	a.stratOpen = false
	if saved == nil {
		t.Fatal("nothing was saved")
	}
	return saved
}

// The workbook's last sheet says what the backtest ran on, and each input
// as the settings show it.
func TestStrategyExcelListsInputs(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	ind.Params[0], ind.Params[4] = 12, 1
	a.stratRange.Preset = "30d"
	sheet := readXLSXSheet(t, exportedWorkbook(t, a), 5)

	day := func(i int) string { return time.UnixMilli(a.bars[i].T).Format("2006-01-02") }
	want := []struct {
		name  string
		value xlsxTestCell
	}{
		{"回测背景", xlsxTestCell{}},
		{"策略", xlsxTestCell{text: "Every Input"}},
		{"品种", xlsxTestCell{text: "BTC/USDT"}},
		{"周期", xlsxTestCell{text: "1小时"}},
		{"日期范围", xlsxTestCell{text: day(0) + " ~ " + day(599)}},
		{"初始资金", xlsxTestCell{"5000", true}},
		{"手续费", xlsxTestCell{text: "0.04%"}},
		{"", xlsxTestCell{}},
		{"参数", xlsxTestCell{text: "数值"}},
		{"Length (Fast)", xlsxTestCell{"12", true}},
		{"Length (Slow)", xlsxTestCell{"21", true}},
		{"+Shift", xlsxTestCell{"-0.5", true}},
		{"Allow Short", xlsxTestCell{text: "true"}},
		{"Mode", xlsxTestCell{text: "-SMA"}},
		{"Source", xlsxTestCell{text: "(高+低)/2"}},
		{"Start", xlsxTestCell{text: "2020-01-02 03:04 UTC"}},
		{"Higher TF", xlsxTestCell{text: "4h"}},
		{"Line Color", xlsxTestCell{text: "#2962ff80"}},
		{"Multiplier", xlsxTestCell{"10", true}},
		{"Session", xlsxTestCell{text: "0930-1600"}},
	}
	for i, w := range want {
		if name, value := sheet[fmt.Sprint("A", i+1)].text, sheet[fmt.Sprint("B", i+1)]; name != w.name || value != w.value {
			t.Errorf("row %d = %q %v, want %q %v", i+1, name, value, w.name, w.value)
		}
	}
	if extra, ok := sheet[fmt.Sprint("A", len(want)+1)]; ok {
		t.Errorf("a row too many: %v", extra)
	}
}

// The dates are of the bars the result came from: the days chosen, or the
// whole chart when no bar is in them and the report falls back to it.
func TestStrategyExcelDatesAreTheResults(t *testing.T) {
	a, _ := strategyApp(t, everyInput)
	day := func(i int) string { return time.UnixMilli(a.bars[i].T).Format("2006-01-02") }
	a.stratRange.Preset, a.stratRange.From, a.stratRange.To = "custom", day(200), day(400)
	if got, want := readXLSXSheet(t, exportedWorkbook(t, a), 5)["B5"].text, day(200)+" ~ "+day(400); got != want {
		t.Errorf("chosen days: %q, want %q", got, want)
	}
	a.stratRange.From, a.stratRange.To = "2001-01-01", "2001-02-01"
	if got, want := readXLSXSheet(t, exportedWorkbook(t, a), 5)["B5"].text, day(0)+" ~ "+day(599); got != want {
		t.Errorf("days without bars: %q, want %q", got, want)
	}
}

// openInputs opens the settings of ind.
func openInputs(a *application, ind *indicator) *ui.Tester {
	tt := newTester(a, true)
	a.openIndicator(ind.ID)
	tt.Frame()
	tt.Frame()
	return tt
}

// importCSV loads file with the settings' button.
func importCSV(t *testing.T, a *application, tt *ui.Tester, file string) {
	t.Helper()
	a.openCSV = func() ([]byte, error) { return []byte(file), nil }
	click(t, tt, lang.T("导入 CSV"))
}

const everyInputCSV = "\ufeff" + `parameter,value
Length (Fast),12
Length (Slow),21
'+Shift,-1.25
Allow Short,false
Mode,'-SMA
Source,收盘价
Start,2020-01-02 03:04 UTC
Higher TF,1D
Line Color,#ff000080
Multiplier,20
Session,0930-1600
`

// What the export writes the import reads back, with nothing a spreadsheet
// would run as a formula, and negative numbers still numbers.
func TestStrategyInputsRoundTrip(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	defaults := slices.Clone(ind.Params)
	copy(ind.Params, []float64{12, 21, -1.25, 0, 1, 0, 0, 0xff000080, 20})
	k, _ := kindOf(ind.Kind)
	for i, o := range k.params[6].opts {
		if o.label == "1D" {
			ind.Params[6] = float64(i)
		}
	}
	set := slices.Clone(ind.Params)
	var name, file string
	a.saveCSV = func(n string, data []byte) (string, error) { name, file = n, string(data); return "/tmp/" + n, nil }
	tt := openInputs(a, ind)
	click(t, tt, "导出 CSV")
	if name != "Every Input_inputs.csv" || file != everyInputCSV {
		t.Fatalf("saved %q:\n%s", name, file)
	}
	if !tt.HasText("已导出 CSV：/tmp/Every Input_inputs.csv") {
		t.Errorf("the dialog does not say where it went: %q", tt.Texts())
	}

	copy(ind.Params, defaults)
	importCSV(t, a, tt, file)
	if !slices.Equal(ind.Params, set) {
		t.Errorf("read back %v, want %v", ind.Params, set)
	}
	if !tt.HasExactText("已加载 9 个参数") {
		t.Errorf("the dialog does not say what it loaded: %q", tt.Texts())
	}
	click(t, tt, "样式")
	if tt.HasExactText("已加载 9 个参数") {
		t.Error("the style page says what the inputs loaded")
	}
	click(t, tt, "输入")

	// A text that is an escape itself comes back too.
	ind.Params[4] = 2
	click(t, tt, "导出 CSV")
	if !strings.Contains(file, "Mode,''Raw\n") {
		t.Fatalf("the option 'Raw is written as\n%s", file)
	}
	ind.Params[4] = 0
	importCSV(t, a, tt, file)
	if ind.Params[4] != 2 {
		t.Errorf("the option 'Raw came back as %v", ind.Params[4])
	}
}

// A file that fits in part sets what fits and says what it left out.
func TestStrategyInputsImportSkips(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	want := slices.Clone(ind.Params)
	want[1], want[3] = 34, 0
	tt := openInputs(a, ind)
	// As Excel saves it: a BOM, CRLF and booleans in capitals.
	importCSV(t, a, tt, strings.ReplaceAll("\ufeff"+`parameter,value
Old Name,3
Length,50
Length (Fast),9.5
Length (Slow),34
Length (Slow),35
'+Shift,99
Allow Short,FALSE
Mode,'=RSI
Line Color,red
Multiplier,15
Session,0800-1200
Start,2020-01-02 03:04 UTC
`, "\n", "\r\n"))
	if !slices.Equal(ind.Params, want) {
		t.Errorf("inputs %v, want %v", ind.Params, want)
	}
	said := strings.Join(tt.Texts(), "\n")
	for _, s := range []string{"已加载 2 个参数，跳过 9 个：", "Old Name — 没有这个参数", "Length — 没有这个参数", "Length (Fast) — 要是整数",
		"Length (Slow) — 重复，用了前面那个", "+Shift — 超出范围 -5 ~ 5", "Mode — 不在选项里", "Line Color — 不是颜色", "Multiplier — 不在选项里", "Session — OpenBar 里不能改"} {
		if !strings.Contains(said, s) {
			t.Errorf("the dialog does not say %q: %q", s, tt.Texts())
		}
	}

	importCSV(t, a, tt, "\xb2\xce\xca\xfd,1\n")
	if !tt.HasText("文件不是 UTF-8 编码") || !slices.Equal(ind.Params, want) {
		t.Errorf("a GBK file: %v, %q", ind.Params, tt.Texts())
	}
}

// Inputs alike in title and group are told apart by number.
func TestStrategyInputsOfOneTitle(t *testing.T) {
	a, ind := strategyApp(t, `//@version=6
strategy("Twins", overlay = true)
a = input.int(1, "Length")
b = input.int(2, "Length")
plot(ta.sma(close, a) + ta.sma(close, b))
`)
	tt := openInputs(a, ind)
	importCSV(t, a, tt, "parameter,value\nLength #2,20\nLength,30\n")
	if want := []float64{1, 20}; !slices.Equal(ind.Params, want) {
		t.Errorf("inputs %v, want %v", ind.Params, want)
	}
	var file string // all ASCII: no BOM in the way of a script reading it
	a.saveCSV = func(n string, data []byte) (string, error) { file = string(data); return n, nil }
	click(t, tt, "导出 CSV")
	if want := "parameter,value\nLength #1,1\nLength #2,20\n"; file != want {
		t.Errorf("saved %q, want %q", file, want)
	}
}

// The report's sheet saved as a CSV loads: what is above its header is not
// taken for inputs, though one has the name of a row there.
func TestStrategyInputsFromTheReport(t *testing.T) {
	a, ind := strategyApp(t, `//@version=6
strategy("Report", overlay = true, initial_capital = 5000)
c = input.int(100, "初始资金")
plot(close + c)
`)
	ind.Params[0] = 250
	sheet := readXLSXSheet(t, exportedWorkbook(t, a), 5)
	var file strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&file, "%s,%s\n", sheet[fmt.Sprint("A", i)].text, sheet[fmt.Sprint("B", i)].text)
	}
	ind.Params[0] = 100
	tt := openInputs(a, ind)
	importCSV(t, a, tt, file.String())
	if ind.Params[0] != 250 || !tt.HasExactText("已加载 1 个参数") {
		t.Errorf("input %v, %q", ind.Params[0], tt.Texts())
	}
}

// Loaded inputs are a preview, as those set by hand: 取消 puts back what was
// there, 确认 keeps them.
func TestStrategyInputsImportCancels(t *testing.T) {
	for _, keep := range []bool{false, true} {
		a, ind := strategyApp(t, everyInput)
		id, want := ind.ID, slices.Clone(ind.Params)
		tt := openInputs(a, ind)
		importCSV(t, a, tt, everyInputCSV)
		if slices.Equal(ind.Params, want) {
			t.Fatal("nothing was loaded")
		}
		if keep {
			want = slices.Clone(ind.Params)
			click(t, tt, "确认")
		} else {
			click(t, tt, "取消")
		}
		if got := a.indicatorByID(id).Params; !slices.Equal(got, want) {
			t.Errorf("keep %v: inputs %v, want %v", keep, got, want)
		}
	}
}

// The settings show the backtest's figures, which follow the inputs, set by
// hand or loaded; an indicator that is no strategy has none.
func TestStrategySettingsShowLiveFigures(t *testing.T) {
	a, ind := strategyApp(t, everyInput)
	tt := openInputs(a, ind)
	last := ""
	follows := func(when string) {
		t.Helper()
		tt.Frame()
		res := a.seriesFor(ind).vm.Strategy
		profit := formatSignedUSD(res.NetProfit)
		if profit == last || res.TotalTrades == 0 {
			t.Fatalf("%s: the inputs changed nothing: %s, %d trades", when, profit, res.TotalTrades)
		}
		last = profit
		for _, s := range []string{"净利润", profit, "最大回撤", fmt.Sprintf("-%.2f%%", res.MaxDrawdownPct), "胜率", fmt.Sprintf("%.1f%%", res.WinRate),
			"盈亏比", fmt.Sprintf("%.2f", res.ProfitFactor), "交易次数", fmt.Sprint(res.TotalTrades)} {
			if !tt.HasExactText(s) {
				t.Errorf("%s: no %q in %q", when, s, tt.Texts())
			}
		}
	}
	follows("at first")
	click(t, tt, "Every Input Allow Short")
	follows("a box unchecked")
	importCSV(t, a, tt, "parameter,value\nLength (Fast),30\n")
	follows("a file loaded")
	click(t, tt, "取消")

	a = withIndicators("ma")
	tt = openInputs(a, &a.indicators[0])
	for _, s := range []string{"导入 CSV", "导出 CSV", "净利润"} {
		if tt.HasExactText(s) {
			t.Errorf("a moving average's settings show %q", s)
		}
	}
}
