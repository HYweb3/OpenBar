package main

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

// strategyInput is one input of a strategy as a table of names and values
// has it, in a worksheet or a CSV file.
type strategyInput struct {
	name  string // no two of a strategy's the same
	value any    // as the settings show it: a float64, a bool or text
	at    int    // its place among the kind's inputs, as indKind.param has it, -1 for one not to be set
}

// strategyInputs are k's inputs at params in the script's order, with those
// not to be set and the times, whose values vm has.
func strategyInputs(k *indKind, params []float64, vm *pine.Machine) []strategyInput {
	var fixed []pine.FixedInput
	if vm != nil {
		fixed = vm.FixedInputs()
	}
	var out []strategyInput
	var groups []string
	add := func(j, at int, title, group string, value any) {
		title = cmp.Or(strings.TrimSpace(lang.T(title)), lang.F("参数 %d", j+1)) // as the settings read an untitled one out
		out, groups = append(out, strategyInput{title, value, at}), append(groups, lang.T(group))
	}
	times := 0
	for j := 0; j <= len(k.params); j++ {
		for ; len(fixed) > 0 && fixed[0].At == j; fixed = fixed[1:] {
			at := -1
			if fixed[0].Kind == "time" {
				at = len(k.params) + times
				times++
			}
			add(j, at, fixed[0].Title, fixed[0].Group, fixed[0].Fixed)
		}
		if j < len(k.params) {
			pd := k.params[j]
			if pd.kind == paramFixed {
				add(j, -1, pd.name, pd.group, k.script.Inputs[j].Fixed)
			} else {
				add(j, j, pd.name, pd.group, pd.shown(params[j]))
			}
		}
	}
	nameApart(out, groups)
	return out
}

// nameApart tells inputs of one title apart: by their groups, then by a
// number each. None keeps the bare title, which could mean any of them.
func nameApart(inputs []strategyInput, groups []string) {
	count := func() map[string]int {
		n := map[string]int{}
		for _, in := range inputs {
			n[in.name]++
		}
		return n
	}
	same := count()
	for i := range inputs {
		if in := &inputs[i]; same[in.name] > 1 && groups[i] != "" {
			in.name += " (" + groups[i] + ")"
		}
	}
	same = count()
	for i := range inputs {
		if in := &inputs[i]; same[in.name] > 1 {
			title := in.name
			for n := 1; same[in.name] > 0; n++ {
				in.name = fmt.Sprintf("%s #%d", title, n)
			}
			same[in.name]++
		}
	}
}

// shown is the parameter's value v as the settings show it.
func (pd paramDef) shown(v float64) any {
	switch pd.kind {
	case paramBool:
		return v != 0
	case paramChoice:
		return lang.T(labelOf(pd.opts, strconv.Itoa(int(v))))
	case paramColor:
		if r, g, b, a, ok := pine.Unpack(v); ok {
			if a == 255 {
				return fmt.Sprintf("#%02x%02x%02x", r, g, b)
			}
			return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
		}
		return "na"
	}
	if math.IsNaN(v) {
		return "na"
	}
	return v
}

// read is the value s names, as shown writes it, or why it is none the
// parameter takes; whole is that it takes integers only.
func (pd paramDef) read(s string, whole bool) (v float64, why string) {
	if pd.kind == paramChoice { // as it is written: an option's spaces are its own
		i := slices.IndexFunc(pd.opts, func(o option) bool { return lang.T(o.label) == s })
		if i < 0 {
			return 0, lang.T("不在选项里")
		}
		return float64(i), ""
	}
	s = strings.TrimSpace(s)
	switch {
	case s == "na" && pd.shown(pd.def) == "na":
		return pd.def, ""
	case pd.kind == paramBool:
		switch strings.ToLower(s) { // a spreadsheet writes them in capitals
		case "true":
			return 1, ""
		case "false":
			return 0, ""
		}
		return 0, lang.T("要写 true 或 false")
	case pd.kind == paramColor:
		var h hexColor
		if s == "" || h.UnmarshalText([]byte(s)) != nil {
			return 0, lang.T("不是颜色，要写成 #rrggbb")
		}
		return pine.Pack(h.R, h.G, h.B, h.A), ""
	}
	v, err := strconv.ParseFloat(s, 64)
	switch {
	case err != nil || math.IsNaN(v):
		return 0, lang.T("不是数字")
	case pd.kind == paramNumChoice && pd.fit(v) != v:
		return 0, lang.T("不在选项里")
	case pd.kind == paramNumChoice:
		return v, ""
	case whole && v != math.Trunc(v):
		return 0, lang.T("要是整数")
	case v < pd.lo || v > pd.hi:
		return 0, lang.F("超出范围 %s ~ %s", strconv.FormatFloat(pd.lo, 'f', -1, 64), strconv.FormatFloat(pd.hi, 'f', -1, 64))
	}
	return v, ""
}

// readTime is the time s names, as shown writes it or by one of gotoLayouts,
// in loc unless it says UTC.
func readTime(s string, loc *time.Location) (time.Time, bool) {
	s = strings.Join(strings.Fields(s), " ")
	for _, l := range append([]string{"2006-01-02 15:04 MST"}, gotoLayouts...) {
		// A zone's name loc does not have reads as one of no offset.
		if t, err := time.ParseInLocation(l, s, loc); err == nil && (t.Location() == loc || t.Location() == time.UTC) {
			return t, true
		}
	}
	return time.Time{}, false
}

// csvText is text as a CSV cell no spreadsheet runs as a formula: a ' goes
// before what starts like one, and before a ' of its own, so that
// csvPlain gets every text back.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r'", rune(s[0])) {
		return "'" + s
	}
	return s
}

func csvPlain(s string) string { return strings.TrimPrefix(s, "'") }

// strategyInputsCSV is inputs as a CSV file, with a BOM when it is not all
// ASCII: Excel reads it in the system's own encoding without one.
func strategyInputsCSV(inputs []strategyInput) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write([]string{"parameter", "value"})
	for _, in := range inputs {
		var value string
		switch v := in.value.(type) {
		case string:
			value = csvText(v)
		case float64:
			value = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			value = fmt.Sprint(v)
		}
		w.Write([]string{csvText(in.name), value})
	}
	w.Flush()
	if slices.ContainsFunc(buf.Bytes(), func(b byte) bool { return b >= utf8.RuneSelf }) {
		return append([]byte("\ufeff"), buf.Bytes()...)
	}
	return buf.Bytes()
}

// loadStrategyInputs sets the inputs of ind, a k, by the rows of a CSV file
// that name one of inputs, its times in loc. It returns how many it set and
// the rows it left out, with why. What the file does not name stays.
func loadStrategyInputs(data []byte, k *indKind, inputs []strategyInput, ind *indicator, loc *time.Location) (loaded int, skipped []string, err error) {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if !utf8.Valid(data) {
		return 0, nil, errors.New(lang.T("文件不是 UTF-8 编码，请另存为「CSV UTF-8」"))
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	rows, err := r.ReadAll()
	if err != nil {
		return 0, nil, err
	}
	// The Excel report's sheet has rows of its own above the header.
	head := slices.IndexFunc(rows, func(row []string) bool {
		return len(row) > 1 && (strings.EqualFold(row[0], "parameter") && strings.EqualFold(row[1], "value") ||
			row[0] == lang.T("参数|表头") && row[1] == lang.T("数值|表头"))
	})
	seen := map[string]bool{}
	for _, row := range rows[head+1:] {
		name, value := strings.TrimSpace(csvPlain(row[0])), ""
		if len(row) > 1 {
			value = csvPlain(row[1])
		}
		if name == "" && value == "" {
			continue
		}
		i := slices.IndexFunc(inputs, func(in strategyInput) bool { return in.name == name })
		var why string
		switch {
		case i < 0:
			why = lang.T("没有这个参数")
		case seen[name]:
			why = lang.T("重复，用了前面那个")
		case inputs[i].at < 0:
			if value != inputs[i].value {
				why = lang.T("OpenBar 里不能改")
			}
		case inputs[i].at >= len(k.params):
			if value == inputs[i].value { // as it is: the script's own stays so
				break
			}
			if t, ok := readTime(value, loc); ok {
				ind.setTime(k, inputs[i].at-len(k.params), t.UnixMilli())
				loaded++
			} else {
				why = lang.T("日期要写成 2026-12-02，或带上时间 2026-12-02 09:30")
			}
		default:
			at := inputs[i].at
			var v float64
			if v, why = k.params[at].read(value, k.script.Inputs[at].Kind == "int"); why == "" {
				ind.Params[at] = v
				loaded++
			}
		}
		seen[name] = true
		if why != "" {
			skipped = append(skipped, name+" — "+why)
		}
	}
	return loaded, skipped, nil
}

// exportStrategyInputs saves ind's inputs as they are set now, and says how
// that went, "" when canceled.
func (a *application) exportStrategyInputs(kind *indKind, ind *indicator) string {
	inputs := strategyInputs(kind, ind.Params, a.seriesFor(ind).vm)
	path, err := a.saveCSV(fileName(lang.T(kind.name))+"_inputs.csv", strategyInputsCSV(inputs))
	switch {
	case err != nil:
		return lang.F("CSV 没导出上：%s", err)
	case path != "":
		return lang.F("已导出 CSV：%s", path)
	}
	return ""
}

// importStrategyInputs sets ind's inputs from a file the user picks, as
// setting them by hand does, and says how that went, "" when canceled.
func (a *application) importStrategyInputs(kind *indKind, ind *indicator) string {
	data, err := a.openCSV()
	if err == nil && data == nil {
		return ""
	}
	var loaded int
	var skipped []string
	if err == nil {
		inputs := strategyInputs(kind, ind.Params, a.seriesFor(ind).vm)
		env, _ := a.pineEnv()
		loaded, skipped, err = loadStrategyInputs(data, kind, inputs, ind, env.Loc)
	}
	if err != nil {
		return lang.F("导入失败：%s", err)
	}
	a.refreshIndicator()
	said := lang.F("已加载 %d 个参数", loaded)
	if len(skipped) > 0 {
		said += lang.F("，跳过 %d 个：", len(skipped)) + "\n" + strings.Join(skipped, "\n")
	}
	return said
}

// strategyFiguresH is how high strategyLive is.
const strategyFiguresH = 86

// strategyLive is the backtest's figures as the indicator is set now, over
// the report's range: those the report shows.
func (a *application) strategyLive(t *ui.Theme, k palette, ind *indicator) {
	owner := a.cell
	kind, _ := kindOf(ind.Kind)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(strategyFiguresH), mygostyle.NoShrink(true), mygostyle.Padding(8, 24), mygostyle.Gap(3), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Label(lang.T("实时绩效")).Children(func() {
		ui.Dynamic(func() {
			owner.dataRevision.Get()
			var err error
			var res *pine.StrategyResult
			var span string
			a.on(owner, func() {
				vm := a.seriesFor(ind).vm
				if vm == nil {
					return
				}
				if err = vm.Err; err != nil || vm.Strategy == nil {
					return
				}
				var ok bool
				res, ok = a.strategyReportResult(strategyEntry{ind: ind, kind: kind}, strategyReportRange{result: vm.Strategy})
				if ok {
					span = lang.F("回测区间 %s 至 %s", a.stratRange.From, a.stratRange.To)
				}
			})
			if err != nil {
				ui.Text(lang.F("运行出错：%s", err)).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
				return
			}
			if res == nil {
				return
			}
			ui.Text(span).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
				figures := append(strategyFigures(t, k, res), strategyFigure{title: lang.T("交易次数"), value: strconv.Itoa(res.TotalTrades), ink: t.Text})
				for _, f := range figures {
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.MinWidth(0), mygostyle.Height(50), mygostyle.Gap(1)).Children(func() {
						ui.Text(f.title).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
						ui.Text(f.value).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(f.ink), mygostyle.SingleLine(true))
						if f.note != "" {
							ui.Text(f.note).Style(mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(f.noteInk), mygostyle.SingleLine(true))
						}
					})
				}
			})
		})
	})
}
