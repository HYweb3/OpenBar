package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"candle/lang"
	"candle/market"
)

func deskOf(a *application) *[]string {
	var desk []string
	a.notifyDesktop = func(title, body string) { desk = append(desk, body) }
	return &desk
}

func and(ps ...alertPart) (as alertAnds) {
	copy(as[:], ps)
	return as
}

// A crossing with another condition fires only as the price crosses while
// the other holds: not when it comes to hold later.
func TestAlertCrossingWithCondition(t *testing.T) {
	a := savedApp(t)
	desk := deskOf(a)
	a.addAlert(priceAlert{Symbol: "ETHUSDT", Price: 100, Cond: "up", And: and(alertPart{Price: 105, Cond: "above"})})
	for _, p := range []float64{99, 101, 106} { // crosses below 105, then above it without crossing
		a.checkAlerts("ETHUSDT", p)
	}
	if len(*desk) != 0 {
		t.Fatalf("fired with one of two: %q", *desk)
	}
	a.checkAlerts("ETHUSDT", 99)
	a.checkAlerts("ETHUSDT", 107)
	if want := "警报触发：ETHUSDT 上穿 100.0000 且 最新价 高于 105.0000"; len(*desk) != 1 || (*desk)[0] != want {
		t.Fatalf("told %q, want %q", *desk, want)
	}
}

// Lasting conditions fire once as all of them hold, not on each price, nor
// after a restart; again only after one stopped holding.
func TestAlertConditionsHoldTogether(t *testing.T) {
	a := savedApp(t)
	desk := deskOf(a)
	a.addAlert(priceAlert{Symbol: "ETHUSDT", Price: 100, Cond: "above", And: and(alertPart{Price: 110, Cond: "below"})})
	hear := func(want int, prices ...float64) {
		t.Helper()
		for _, p := range prices {
			a.checkAlerts("ETHUSDT", p)
		}
		if len(*desk) != want {
			t.Fatalf("after %v told %d times, want %d", prices, len(*desk), want)
		}
	}
	hear(0, 99, 111)
	hear(1, 105, 106, 104)

	kept := loadSettings(a.file).Alerts
	if len(kept) != 1 || kept[0] != a.set.Alerts[0] {
		t.Fatalf("kept %+v\nof   %+v", kept, a.set.Alerts)
	}
	a.set.Alerts, a.alertPrev = kept, map[string]float64{} // restarted
	hear(1, 105, 107)

	a.set.Alerts[0].TriggeredAt -= alertCooldown.Milliseconds()
	hear(1, 108)
	hear(2, 111, 109)
}

// A price and an indicator's plot are judged together on the chart's bars.
func TestAlertPriceAndIndicator(t *testing.T) {
	a := savedApp(t)
	desk := deskOf(a)
	last := a.bars[len(a.bars)-1].C
	a.addAlert(priceAlert{Symbol: a.symbol, Interval: a.interval, Price: last * 1.1, Cond: "up", Once: true,
		And: and(alertPart{Price: 70, Cond: "above", IndKind: "rsi", IndParams: "14", IndLabel: "RSI · RSI"})})
	a.checkAlerts(a.symbol, last)
	a.checkAlerts(a.symbol, last*1.2)
	if len(*desk) != 0 {
		t.Fatal("the price alone fired it")
	}
	bar := a.bars[len(a.bars)-1]
	bar.C, bar.H = last*1.2, last*1.2
	a.checkIndicatorAlerts(a.symbol, a.interval, append(a.bars[:len(a.bars)-1:len(a.bars)-1], bar), false)
	if len(*desk) != 1 || !strings.HasSuffix((*desk)[0], "且 RSI · RSI 高于 70.00") {
		t.Fatalf("told %q", *desk)
	}
	if al := a.set.Alerts[0]; al.Active || a.indAlertSeries[al.ID] != nil {
		t.Fatalf("still watching: %+v", al)
	}
}

// A script's alertcondition holds along with a price.
func TestAlertScriptAndPrice(t *testing.T) {
	a, _ := customApp(t)
	desk := deskOf(a)
	c := a.bars[len(a.bars)-1].C
	key, err := a.saveScript("", `//@version=6
indicator("Gate")
plot(close)
alertcondition(close > `+fmt.Sprint(c*1.1)+`, "Open", "gate open")`)
	if err != nil {
		t.Fatal(err)
	}
	a.addAlert(priceAlert{Symbol: a.symbol, Interval: a.interval, Price: c * 1.3, Cond: "below",
		And: and(alertPart{Cond: "cond", IndKind: key, IndLabel: "Gate · Open"})})
	at := func(p float64) []market.Bar {
		b := a.bars[len(a.bars)-1]
		b.C, b.H = p, max(b.H, p)
		return append(a.bars[:len(a.bars)-1:len(a.bars)-1], b)
	}
	a.checkIndicatorAlerts(a.symbol, a.interval, at(c), false)
	a.checkIndicatorAlerts(a.symbol, a.interval, at(c*1.4), false)
	if len(*desk) != 0 {
		t.Fatalf("told %q", *desk)
	}
	a.checkIndicatorAlerts(a.symbol, a.interval, at(c*1.2), false)
	if len(*desk) != 1 || !strings.HasSuffix((*desk)[0], "gate open") {
		t.Fatalf("told %q", *desk)
	}
}

// An alert of one condition is saved as before there could be more.
func TestAlertOneConditionSavedAsBefore(t *testing.T) {
	const old = `{"id":4,"symbol":"ETHUSDT","price":100,"cond":"up","once":true,"active":true}`
	var al priceAlert
	if err := json.Unmarshal([]byte(old), &al); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(al); string(b) != old || !al.valid() {
		t.Fatalf("saved %s", b)
	}
	if al.Cond = "above"; al.valid() {
		t.Fatal("a lasting condition alone, which never fires, is taken")
	}
}

// The dialog adds conditions, says when they fire, makes the alert, shows
// every condition in the list, and changes or takes them away.
func TestAlertConditionsDialog(t *testing.T) {
	for _, l := range []string{"zh-CN", "en"} {
		t.Run(l, func(t *testing.T) {
			lang.Set(l)
			t.Cleanup(func() { lang.Set("") })
			a := savedApp(t)
			tt := newTester(a, true)
			a.openAlerts(0)
			tt.Frame()
			click(t, tt, lang.T("添加条件"))
			if !tt.HasText(lang.T("穿越发生的那一刻，其余条件也都满足才触发。")) {
				t.Fatal("no word of when a crossing fires")
			}
			click(t, tt, lang.T("穿过"))
			click(t, tt, lang.T("高于"))
			level, ok := tt.Find(lang.F("条件 %d 的数值", 2))
			if !ok {
				t.Fatal("no field for the added condition's level")
			}
			clickAtWith(tt, 0, level.X-30, level.Y+level.H/2) // its 低于
			tt.Frame()
			tt.Frame()
			if a.af.cond != "above" || a.af.ands[0].cond != "below" {
				t.Fatalf("picked %q and %q", a.af.cond, a.af.ands[0].cond)
			}
			if !tt.HasText(lang.T("全部条件同时满足时触发，现在就满足会马上触发。")) {
				t.Fatal("no word of when lasting conditions fire")
			}
			a.af.price, a.af.ands[0].price = "80000", "x"
			click(t, tt, lang.T("创建警报"))
			if len(a.set.Alerts) != 0 || !tt.HasText(lang.T("价格要是大于 0 的数字")) {
				t.Fatalf("took x for a price: %+v", a.set.Alerts)
			}
			a.af.ands[0].price = "90,000"
			click(t, tt, lang.T("创建警报"))
			if len(a.set.Alerts) != 1 || a.set.Alerts[0].Cond != "above" || a.set.Alerts[0].Interval != "" ||
				a.set.Alerts[0].And != and(alertPart{Price: 90000, Cond: "below"}) {
				t.Fatalf("made %+v", a.set.Alerts)
			}
			shot(t, tt, "alert-conditions-"+l)
			for _, s := range tt.Texts() {
				if l == "en" && han(s) {
					t.Errorf("Chinese: %q", s)
				}
			}
			if !strings.Contains(strings.Join(tt.Texts(), "\n"), "90,000.00") {
				t.Fatal("the list lacks the second condition")
			}

			click(t, tt, lang.T("编辑这个警报"))
			if len(a.af.ands) != 1 || a.af.ands[0].price != "90000.00" {
				t.Fatalf("editing %+v", a.af.ands)
			}
			click(t, tt, lang.T("删除条件"))
			click(t, tt, lang.T("保存警报"))
			if al := a.set.Alerts[0]; al.multi() || al.Cond != "up" || !al.valid() {
				t.Fatalf("with one condition left: %+v", al)
			}
		})
	}
}
