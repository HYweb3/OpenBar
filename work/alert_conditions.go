package main

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

// maxAlertAnds is how many conditions an alert may have past its first.
const maxAlertAnds = 3

// An alertPart is a condition of an alert: the price's or an indicator
// plot's place about Price, or a script's own.
type alertPart struct {
	Price     float64 `json:"price,omitempty"`
	Cond      string  `json:"cond"`
	IndKind   string  `json:"indKind,omitempty"`
	IndParams string  `json:"indParams,omitempty"`
	IndTimes  string  `json:"indTimes,omitempty"`
	IndSource string  `json:"indSource,omitempty"`
	IndItem   int     `json:"indItem,omitempty"`
	IndLabel  string  `json:"indLabel,omitempty"`
	Drawing   int64   `json:"-"` // the line an alert's first condition is on
}

// alertAnds are the conditions that must hold along with an alert's first,
// saved as a list. An array keeps priceAlert comparable; a part without a
// Cond is not there.
type alertAnds [maxAlertAnds]alertPart

func (as alertAnds) list() []alertPart {
	n := slices.IndexFunc(as[:], func(p alertPart) bool { return p.Cond == "" })
	if n < 0 {
		n = len(as)
	}
	return as[:n]
}

func (as alertAnds) MarshalJSON() ([]byte, error) { return json.Marshal(as.list()) }

func (as *alertAnds) UnmarshalJSON(b []byte) error {
	var ps []alertPart
	if err := json.Unmarshal(b, &ps); err != nil {
		return err
	}
	*as = alertAnds{}
	copy(as[:], ps)
	return nil
}

// alertStates are the conditions that last, unlike a crossing: those an
// alert of several may have besides one crossing.
var alertStates = []option{{"above", "高于"}, {"below", "低于"}}

var alertCondLabels = slices.Concat(alertConds, alertStates)

func isAlertCrossing(cond string) bool { return cond == "cross" || cond == "up" || cond == "down" }

func isAlertState(cond string) bool { return cond == "above" || cond == "below" }

// inputs is what p's indicator, of kind k, works out with.
func (p alertPart) inputs(k *indKind) []float64 {
	return k.inputs(decodeIndParams(p.IndParams), decodeIndParams(p.IndTimes))
}

// scripted is whether p is a script's alertcondition or alert().
func (p alertPart) scripted() bool { return p.Cond == "cond" || p.Cond == "call" }

func (p alertPart) valid() bool {
	if p.scripted() {
		return p.IndKind != ""
	}
	return isAlertState(p.Cond) && !math.IsNaN(p.Price) && !math.IsInf(p.Price, 0) && (p.IndKind != "" || p.Price > 0)
}

// holds is whether v is where p, above or below its level, wants it.
func (p alertPart) holds(v float64) bool {
	return p.Cond == "above" && v > p.Price || p.Cond == "below" && v < p.Price
}

// multi is whether al fires only with several conditions holding at once.
func (al *priceAlert) multi() bool { return al.And[0].Cond != "" }

// parts are al's conditions, its first and those that must hold with it.
func (al *priceAlert) parts() []alertPart {
	first := alertPart{al.Price, al.Cond, al.IndKind, al.IndParams, al.IndTimes, al.IndSource, al.IndItem, al.IndLabel, al.Drawing}
	return append([]alertPart{first}, al.And.list()...)
}

// onChart is whether al is checked on a chart's bars rather than on the
// market's price: it reads a line drawn there or an indicator, or is on a
// list.
func (al *priceAlert) onChart() bool { return al.Drawing != 0 || al.List != "" || al.onIndicators() }

// onIndicators is whether al reads an indicator.
func (al *priceAlert) onIndicators() bool {
	return al.IndKind != "" || slices.ContainsFunc(al.And[:], func(p alertPart) bool { return p.IndKind != "" })
}

// allHold decides whether al, of several conditions, fires now. A crossing
// fires it as it happens, crossed, if the others hold then. Without one, it
// fires as the last of them comes to hold, and again only after one of them
// stopped holding.
func (al *priceAlert) allHold(crossed bool, holds func(i int) bool, now time.Time) bool {
	crossing := isAlertCrossing(al.Cond)
	all := !crossing || crossed
	for i := range al.parts() {
		if i > 0 || !crossing {
			all = all && holds(i)
		}
	}
	quiet := !al.Once && al.TriggeredAt > 0 && now.Sub(time.UnixMilli(al.TriggeredAt)) < alertCooldown
	if crossing {
		return all && !quiet
	}
	if !all {
		al.Met = false
		return false
	}
	if al.Met || quiet {
		return false
	}
	al.Met = true
	return true
}

// indicatorsHold is allHold for an alert reading indicators, its prices the
// newest bar's close, with the message of the first of its scripts.
func (a *application) indicatorsHold(al *priceAlert, bars []market.Bar, closed bool, now time.Time) (bool, string) {
	last, parts, msg := len(bars)-1, al.parts(), ""
	cur := a.alertValue(al, 0, bars, closed)
	prev, seen := a.indAlertPrev[al.ID]
	a.indAlertPrev[al.ID] = cur
	crossed := al.crossed(prev, cur)
	if al.Drawing != 0 {
		crossed = a.crossedLine(*al, prev, cur)
	}
	fires := al.allHold(seen && crossed, func(i int) bool {
		p := parts[i]
		if !p.scripted() {
			return p.holds(a.alertValue(al, i, bars, closed))
		}
		kind, ok := kindOf(p.IndKind)
		if !ok || kind.broken != "" {
			return false
		}
		on, said := a.evalIndAlertSeries(al, i, kind, bars, closed).scriptAlert(kind, p, last, closed)
		if msg == "" {
			msg = said
		}
		return on
	}, now)
	return fires, msg
}

// alertValue is what condition i of al compares with its level at the
// newest of bars: the close, or its indicator's plot; NaN for a script's
// own condition.
func (a *application) alertValue(al *priceAlert, i int, bars []market.Bar, closed bool) float64 {
	p, last := al.parts()[i], len(bars)-1
	if p.IndKind == "" {
		return bars[last].C
	}
	kind, ok := kindOf(p.IndKind)
	if !ok || kind.broken != "" || p.scripted() {
		return math.NaN()
	}
	return a.evalIndAlertSeries(al, i, kind, bars, closed).at(p.IndItem, last)
}

// scriptAlert is whether the script's alertcondition or alert() that p
// watches is on at bar last, and its message.
func (s *series) scriptAlert(kind *indKind, p alertPart, last int, closed bool) (bool, string) {
	if s.vm == nil {
		return false, ""
	}
	if p.Cond == "call" {
		if len(s.vm.AlertCalls) == 0 {
			return false, ""
		}
		ac := s.vm.AlertCalls[len(s.vm.AlertCalls)-1]
		return ac.Bar == last && (!ac.CloseOnly || closed), ac.Message
	}
	if p.IndItem < 0 || p.IndItem >= len(s.vm.AlertVals) || last >= len(s.vm.AlertVals[p.IndItem]) || !pine.Truth(s.vm.AlertVals[p.IndItem][last]) {
		return false, ""
	}
	if kind.script != nil && p.IndItem < len(kind.script.Alerts) {
		return true, kind.script.Alerts[p.IndItem].Message
	}
	return true, ""
}

// alertPartText is a condition on sym: 上穿 85,000.00, RSI · RSI 低于 30.
func (a *application) alertPartText(sym string, p alertPart) string {
	if p.scripted() {
		return p.IndLabel
	}
	what, level := a.alertPartWords(sym, p)
	return strings.TrimSpace(p.IndLabel + " " + what + " " + level)
}

// alertPartWords are p's comparison and its level.
func (a *application) alertPartWords(sym string, p alertPart) (what, level string) {
	what = lang.T(labelOf(alertCondLabels, p.Cond))
	switch kind, ok := kindOf(p.IndKind); {
	case p.Drawing != 0:
		return what, a.lineText(sym, p.Drawing, p.Price)
	case p.Cond == "liq":
		return what, "$" + formatVolume(p.Price)
	case p.IndKind == "":
		return what, a.commaPrice(sym, p.Price)
	case ok:
		return what, a.valueText(kind, p.Price)
	}
	return what, plainNumber(p.Price)
}

// alertCondsText is al's conditions, but for its market.
func (a *application) alertCondsText(al priceAlert) string {
	parts := al.parts()
	text := a.alertPartText(al.Symbol, parts[0])
	for _, p := range parts[1:] {
		if p.IndKind == "" {
			p.IndLabel = lang.T("最新价")
		}
		text = lang.F("%s 且 %s", text, a.alertPartText(al.Symbol, p))
	}
	return text
}

// An alertAndForm is one more condition in the alerts dialog's form, as
// typed: on target, or on what kept, a saved one, watches for "keep".
type alertAndForm struct {
	target, cond, price string
	kept                alertPart
}

// andForms are al's further conditions, for the form to change.
func (a *application) andForms(al priceAlert) (out []alertAndForm) {
	for _, p := range al.And.list() {
		f := alertAndForm{target: "keep", cond: p.Cond, kept: p}
		switch {
		case p.scripted():
		case p.IndKind == "":
			f.target, f.price = "price", a.priceText(al.Symbol, p.Price)
		default:
			f.price = plainNumber(p.Price)
		}
		out = append(out, f)
	}
	return out
}

// andTargets are what one more condition of the form's alert may watch: the
// chart's indicators only when the alert is that chart's.
func (a *application) andTargets(f *alertForm) []option {
	al, editing := a.editedAlert()
	if editing && al.Interval != "" && al.Interval != a.interval {
		return []option{{"price", lang.T("最新价")}}
	}
	return slices.DeleteFunc(a.formTargets(f), func(o option) bool { return o.key == "liq" })
}

func (a *application) addAlertAnd() {
	defer a.publishUI()
	f := &a.af
	target := "price"
	if f.list != "" {
		target = moveTarget
	}
	f.ands, f.err = append(f.ands, alertAndForm{target: target, cond: "above", price: a.targetLevel(f.symbol, target)}), ""
}

func (a *application) removeAlertAnd(i int) {
	defer a.publishUI()
	f := &a.af
	f.ands, f.err = slices.Delete(f.ands, i, i+1), ""
	if len(f.ands) == 0 {
		f.cond = crossingOf(f.cond)
	}
}

// crossingOf is cond for an alert of one condition, which only crossings
// fire.
func crossingOf(cond string) string {
	switch cond {
	case "above":
		return "up"
	case "below":
		return "down"
	}
	return cond
}

// targetPart is the condition that target, a key of alertTargets, names on
// the chart, its comparison and level yet to be said.
func (a *application) targetPart(sym, target string) (alertPart, bool) {
	if target == "price" {
		return alertPart{}, true
	}
	if target == moveTarget {
		return movePart()
	}
	tag, id, item := splitAlertTarget(target)
	ind := a.indicatorByID(id)
	if ind == nil {
		return alertPart{}, false
	}
	p := alertPart{IndKind: ind.Kind, IndParams: encodeIndParams(ind.Params), IndTimes: encodeIndParams(ind.Times), IndSource: ind.Source,
		IndItem: item, IndLabel: labelOf(a.alertTargets(sym), target)}
	if tag != "plot" {
		p.Cond = tag
	}
	return p, true
}

// splitAlertTarget reads a key of alertTargets: plot:12:0, call:12.
func splitAlertTarget(target string) (tag string, indID int64, item int) {
	tag, rest, _ := strings.Cut(target, ":")
	id, n, _ := strings.Cut(rest, ":")
	indID, _ = strconv.ParseInt(id, 10, 64)
	item, _ = strconv.Atoi(n)
	return tag, indID, item
}

// targetLevel is where target is now, for a form's level to start at.
func (a *application) targetLevel(sym, target string) string {
	if target == "price" {
		p := a.quotes[sym].Last
		if sym == a.symbol && len(a.bars) > 0 {
			p = a.bars[len(a.bars)-1].C
		}
		if p <= 0 {
			return ""
		}
		return a.priceText(sym, a.roundPrice(sym, p))
	}
	if target == moveTarget {
		return "3"
	}
	tag, id, item := splitAlertTarget(target)
	ind := a.indicatorByID(id)
	if tag != "plot" || ind == nil {
		return ""
	}
	kind, ok := kindOf(ind.Kind)
	if !ok {
		return ""
	}
	bars, _ := a.displayBars()
	v := a.seriesFor(ind).at(item, len(bars)-1)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if text := a.valueText(kind, v); parses(text) {
		return text
	}
	return plainNumber(v) // a volume's 1.2M is not a number to type
}

func parses(s string) bool { _, ok := alertNumber(s); return ok }

func plainNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// alertNumber is a level as typed.
func alertNumber(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// fillAnds puts the form's further conditions into al, and the chart's
// interval when they need one; or says what is wrong with them.
func (a *application) fillAnds(al *priceAlert) bool {
	f := &a.af
	al.And, al.Met = alertAnds{}, false
	for i, row := range f.ands {
		p := row.kept
		if row.target != "keep" {
			var ok bool
			if p, ok = a.targetPart(f.symbol, row.target); !ok {
				f.err = lang.T("指标已不在图表上")
				return false
			}
		}
		if !p.scripted() {
			v, ok := alertNumber(row.price)
			switch {
			case p.IndKind == "" && (!ok || v <= 0):
				f.err = lang.T("价格要是大于 0 的数字")
				return false
			case !ok:
				f.err = lang.T("请输入有效的数值")
				return false
			}
			p.Cond, p.Price = row.cond, v
		}
		al.And[i] = p
	}
	switch {
	case !al.onChart():
		al.Interval = ""
	case al.Interval == "":
		al.Interval = a.interval
	}
	return true
}

// alertAndRows are the form's further conditions, a button adding one, and
// when all of them together fire the alert.
func (a *application) alertAndRows(t *ui.Theme, k palette, f *alertForm) {
	for i := range f.ands {
		row, key := &f.ands[i], "alert-and-"+strconv.Itoa(i)
		targets := a.andTargets(f)
		if row.kept.Cond != "" && row.kept.IndKind != "" {
			targets = append([]option{{"keep", row.kept.IndLabel}}, targets...)
		}
		what := func() {
			formLabel(t, "并且")
			a.alertControl(a.dropdown(key, targets, row.target, func(v string) {
				row.target, row.price, f.err = v, a.targetLevel(f.symbol, v), ""
				if p, _ := a.targetPart(f.symbol, v); v != "keep" && !p.scripted() && !isAlertState(row.cond) {
					row.cond = "above"
				}
				if v == "keep" {
					row.cond = row.kept.Cond
					row.price = plainNumber(row.kept.Price)
				}
			}).Style(mygostyle.MinWidth(0), mygostyle.Shrink(1)), 210).Label(lang.F("条件 %d 的监控对象", i+2))
		}
		value := func() {
			if row.scripted() {
				ui.Text(lang.T("满足警报条件")).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.NoShrink(true))
			} else {
				a.alertSegments(t, k, key+"-cond", alertStateOptions(), row.cond, func(picked string) {
					row.cond = picked
					a.publishUI()
				})
				price := ui.NewSignal(row.price)
				in := ui.TextInput(price).OnChange(func() { row.price = price.Peek() }).OnSubmit(a.submitAlert).
					Key(key+"-price").Style(mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).
					Label(lang.F("条件 %d 的数值", i+2))
				a.alertControl(in, 120)
			}
		}
		remove := func() {
			del := legendButton(t, k, key+"-del", "删除条件", trashIcon)
			if a.phone {
				del.Style(mygostyle.Width(40), mygostyle.Height(40))
			}
			del.OnClick(func() { a.removeAlertAnd(i) })
		}
		if a.phone { // two lines: what it watches, then how
			a.alertFields(func() { what(); remove() }, value)
			continue
		}
		a.alertFields(func() {
			what()
			value()
			ui.Box().Style(mygostyle.Grow(1))
			remove()
		})
	}
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(28), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
		if len(f.ands) < maxAlertAnds {
			add := ui.Button(lang.T("添加条件")).Key("alert-and-add").Label(lang.T("添加条件"))
			if a.phone {
				add.Style(mygostyle.Height(40))
			}
			add.OnClick(a.addAlertAnd)
		}
		hint := modelValue(a, func() string { return a.alertAndHint(f) })
		ui.Text(hint).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.MinWidth(0), mygostyle.Shrink(1))
	})
}

func alertStateOptions() (out []tradeOption) {
	for _, o := range alertStates {
		out = append(out, tradeOption{o.key, lang.T(o.label)})
	}
	return out
}

func (r alertAndForm) scripted() bool {
	return strings.HasPrefix(r.target, "cond:") || strings.HasPrefix(r.target, "call:") || r.target == "keep" && r.kept.scripted()
}

// alertAndHint says when the form's conditions together fire the alert.
func (a *application) alertAndHint(f *alertForm) string {
	line := f.line() != 0
	if len(f.ands) == 0 && !line && f.list == "" {
		return lang.T("可以再加条件，全部同时满足才触发")
	}
	al, editing := a.editedAlert()
	scripted := strings.HasPrefix(f.target, "cond:") || strings.HasPrefix(f.target, "call:") || editing && al.parts()[0].scripted()
	hint := ""
	if len(f.ands) > 0 {
		hint = lang.T("穿越发生的那一刻，其余条件也都满足才触发。")
	}
	if scripted || isAlertState(f.cond) {
		hint = lang.T("全部条件同时满足时触发，现在就满足会马上触发。")
		if f.repeat {
			hint = lang.T("全部条件同时满足时触发一次；有条件不再满足、之后又全部满足，才再触发。")
		}
	}
	onIndicator := f.target != "price" && !line || editing && al.IndKind != "" ||
		slices.ContainsFunc(f.ands, func(r alertAndForm) bool { return r.target != "price" })
	if f.list != "" {
		iv, _ := intervalOf(cmp.Or(al.Interval, a.interval))
		return hint + lang.F("列表里每个品种各按自己的 %s 图检查，不用打开图表；「仅一次」是每个品种一次。", iv.name())
	}
	if iv, ok := intervalOf(a.interval); (onIndicator || line) && ok {
		if own, ok := intervalOf(al.Interval); editing && ok {
			iv = own
		}
		if onIndicator {
			return hint + lang.F("用到了指标，只在这个品种的 %s 图打开时检查。", iv.name())
		}
		hint += lang.F("按这个品种 %s 图上的画线算，没开就按它开着的别的图；都没开时不检查。", iv.name())
	}
	return hint
}
