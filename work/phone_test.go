package main

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

func phoneApp(w, h float32) (*application, *ui.Tester) {
	a := testApp()
	a.mobile, a.set.DrawTools = true, false
	tt := ui.NewTester(func() { a.render() }, w, h)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// The phone's shell is for a phone's screen: an iPad keeps the desktop's.
func TestPhoneShellOnlyOnAPhone(t *testing.T) {
	for _, c := range []struct {
		name  string
		w, h  float32
		phone bool
	}{
		{"iPhone", 393, 759, true},
		{"iPhone on its side", 734, 372, true},
		{"iPad mini", 744, 1089, false},
		{"iPad", 1210, 790, false},
	} {
		_, tt := phoneApp(c.w, c.h)
		_, tabs := tt.Find("自选")
		_, toolbar := tt.Find("自选列表的位置")
		if tabs != c.phone || toolbar == c.phone {
			t.Errorf("%s: phone tabs %v, desktop toolbar %v", c.name, tabs, toolbar)
		}
	}
}

// On its side a phone gives the tabs less of its height, their names beside
// the icons, and the chart the rest; upright they stay as they are.
func TestPhoneTabsOnItsSide(t *testing.T) {
	a, tt := phoneApp(393, 759)
	if r, _ := tt.Find("图表"); r.H < phoneTabH-1 {
		t.Fatalf("upright the tabs are %v high", r.H)
	}
	tt.Resize(734, 372)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "phone-side")
	if r, _ := tt.Find("图表"); r.H > phoneWideH || r.H < phoneWideH-1 {
		t.Fatalf("on its side the tabs are %v high, want %v", r.H, phoneWideH)
	}
	if err := tt.Click("自选"); err != nil || !a.phoneWatch {
		t.Fatalf("the watchlist did not show: %v", err)
	}
}

// On its side a phone's chart reaches the screen's edges, but for its price axis
// where the island is; what reads at the left, and the header, stay inside the
// safe area. Turned upright it is as it was.
func TestPhoneChartReachesTheEdges(t *testing.T) {
	a := testApp()
	a.mobile, a.set.DrawTools = true, false
	a.set.Paper.On = true
	tt := ui.NewTester(func() { a.render() }, 956, 440)
	tt.SetInsets(0, 62, 21, 62)
	for _, c := range []struct {
		name  string
		side  islandSide
		right float32
	}{{"unknown", 0, 894}, {"left", islandLeft, 956}, {"right", islandRight, 894}} {
		a.island = c.side
		a.publishUI()
		tt.Frame()
		tt.Frame()
		shot(t, tt, "phone-island-"+c.name)
		if r := a.chartEl.Bounds(); r.X != 0 || r.X+r.W != c.right || a.plotW != c.right-axisW {
			t.Errorf("island %s: the chart is at %+v, its bars %v wide, want 0 to %v", c.name, r, a.plotW, c.right)
		}
		if r := findBounds(t, tt, "切换品种"); r.X < 62 {
			t.Errorf("island %s: the header is under it, at %+v", c.name, r)
		}
		if r := a.legendBox; r.X < 62 {
			t.Errorf("island %s: the legend is under it, at %+v", c.name, r)
		}
	}
	tt.SetInsets(62, 0, 34, 0)
	tt.Resize(440, 956)
	tt.Frame()
	tt.Frame()
	if r := a.chartEl.Bounds(); r.X != 0 || r.W != 440 {
		t.Errorf("upright the chart is at %+v", r)
	}
}

func TestPhoneWatchlistPicksAMarketAndShowsItsChart(t *testing.T) {
	a, tt := phoneApp(393, 759)
	if err := tt.Click("自选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	row, ok := tt.Find("ETH")
	if !ok {
		t.Fatal("no ETH row in the watchlist")
	}
	tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if a.symbol != "ETHUSDT" || a.phoneWatch {
		t.Fatalf("symbol %s, watchlist still up %v", a.symbol, a.phoneWatch)
	}
	// The market already shown, and one the search picks, show their chart too.
	for name, pick := range map[string]func(){
		"the row of the market shown": func() {
			row, _ := tt.Find("ETH")
			tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		},
		"a search result": func() { a.choose("SOLUSDT") },
	} {
		a.showPhoneWatch(true)
		tt.Frame()
		pick()
		tt.Frame()
		if a.phoneWatch {
			t.Errorf("%s: the watchlist is still up", name)
		}
	}
}

// A finger held still puts the crosshair up, which then follows a drag that
// would have panned the chart, until a tap.
func TestPhoneLongPressMovesTheCrosshair(t *testing.T) {
	a, tt := phoneApp(393, 759)
	drag := func() {
		tt.FingerDown(ui.Point{X: 220, Y: 330})
		tt.FingerMove(ui.Point{X: 160, Y: 320})
		tt.FingerMove(ui.Point{X: 100, Y: 300})
		tt.FingerUp(ui.Point{X: 100, Y: 300})
		tt.Frame()
	}
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	tt.Frame()
	offset, read := a.cells[0].view.offset, a.cells[0].hoveredBar.Peek()
	drag()
	if !a.cells[0].tracking || a.cells[0].view.offset != offset {
		t.Fatalf("tracking %v, offset %v from %v: the drag panned", a.cells[0].tracking, a.cells[0].view.offset, offset)
	}
	if got := a.cells[0].hoveredBar.Peek(); got >= read {
		t.Fatalf("legend reads bar %d, was %d: the crosshair did not follow the finger left", got, read)
	}
	tt.ClickAt(ui.Point{X: 200, Y: 300})
	tt.Frame()
	drag()
	if a.cells[0].tracking || a.cells[0].view.offset == offset {
		t.Fatalf("after a tap: tracking %v, offset %v: a drag should pan again", a.cells[0].tracking, a.cells[0].view.offset)
	}
	// Leaving the chart puts the crosshair away.
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	a.showPhoneWatch(true)
	tt.Frame()
	if a.cells[0].tracking {
		t.Error("the crosshair stayed up behind the watchlist")
	}
}

// Every dialog a phone can open has its close button on the screen, clear of
// the status bar.
func TestPhoneDialogsFitTheScreen(t *testing.T) {
	for _, d := range []struct {
		close string
		open  func(*application)
	}{
		{"关闭搜索", func(a *application) { a.openSymSearch("") }},
		{"关闭指标列表", func(a *application) { a.indList = true; a.publishUI() }},
		{"关闭设置", func(a *application) { a.openSettings() }},
		{"关闭指标设置", func(a *application) {
			k, _ := kindOf("ma")
			a.chooseKind(k)
			a.indList = false
			a.openIndicator(a.indicators[len(a.indicators)-1].ID)
		}},
	} {
		a, tt := phoneApp(393, 852)
		tt.SetInsets(59, 0, 34, 0) // a status bar and a home indicator
		d.open(a)
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find(d.close)
		if !ok || r.X < 0 || r.X+r.W > 393 || r.Y < 59 {
			t.Errorf("%s: at %+v, found %v", d.close, r, ok)
		}
	}
}

// A window that reaches a phone's size after its first frame, as an app
// starting on one or narrowed beside another does, has none of the desktop's
// floating tools left over the chart.
func TestPhoneSizeArrivingLate(t *testing.T) {
	for _, first := range []ui.Point{{X: 0, Y: 0}, {X: 1210, Y: 790}} {
		a := testApp()
		a.mobile, a.set.DrawTools = true, false
		tt := ui.NewTester(func() { a.render() }, first.X, first.Y)
		tt.Frame()
		tt.Resize(393, 852)
		tt.Frame()
		tt.Frame()
		if r, ok := tt.Find("常用工具栏"); ok {
			t.Errorf("from %vx%v: the floating drawing tools are over the chart at %+v", first.X, first.Y, r)
		}
		if _, ok := tt.Find("自选"); !ok {
			t.Errorf("from %vx%v: no phone tabs", first.X, first.Y)
		}
	}
}

func TestPhoneMoreMenuReachesTheTools(t *testing.T) {
	for label, opened := range map[string]func(*application) bool{
		"价格警报": func(a *application) bool { return a.alertsOpen },
		"回放":   func(a *application) bool { return a.replay.picking },
		"模拟交易": func(a *application) bool { return a.set.Paper.On },
		"真实交易": func(a *application) bool { return a.trading.Open }, // with no API set up, its page
	} {
		a, tt := phoneApp(393, 759)
		if err := tt.Click("更多功能"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		tt.Frame()
		if !opened(a) {
			t.Errorf("%s: picked in the menu, nothing opened", label)
		}
	}
}

// Drawing with a finger: a tool from the row under the chart, a drag for its
// two points, however long the finger rested first, and 完成 to leave.
func TestPhoneDrawsWithAFinger(t *testing.T) {
	a, tt := phoneApp(393, 759)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	click("更多功能")
	click("画图")
	click("趋势线")
	offset := a.cells[0].view.offset
	tt.FingerDown(ui.Point{X: 80, Y: 400})
	tt.Advance(time.Second)
	tt.FingerMove(ui.Point{X: 150, Y: 360})
	tt.FingerMove(ui.Point{X: 240, Y: 300})
	tt.FingerUp(ui.Point{X: 240, Y: 300})
	tt.Frame()
	ds := a.set.Drawings["BTCUSDT"]
	if len(ds) != 1 || ds[0].Kind != "trend" || ds[0].Pts[0] == ds[0].Pts[1] {
		t.Fatalf("after a drag with the trend line: %+v", ds)
	}
	if a.cells[0].tracking || a.cells[0].view.offset != offset {
		t.Fatalf("tracking %v, offset %v from %v: the drag was not the line's", a.cells[0].tracking, a.cells[0].view.offset, offset)
	}
	// A finger 12 DIPs off the line still takes it.
	a.sel = 0
	tt.FingerDown(ui.Point{X: 160, Y: 362})
	tt.FingerUp(ui.Point{X: 160, Y: 362})
	tt.Frame()
	if a.sel != ds[0].ID {
		t.Fatalf("a tap beside the line selected %d, want %d", a.sel, ds[0].ID)
	}
	click("完成")
	if _, up := tt.Find("完成"); up || a.tool != "" || a.sel != 0 {
		t.Fatalf("after 完成: row still up %v, tool %q, selected %d", up, a.tool, a.sel)
	}
	// The long press is the crosshair's again.
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	tt.Frame()
	if !a.cells[0].tracking {
		t.Fatal("no crosshair after leaving the drawing mode")
	}
}

// The paper bar lies on the screen with its order buttons, and one trade bar
// shows at a time.
func TestPhonePaperTrades(t *testing.T) {
	a, tt := phoneApp(393, 759)
	pick := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	pick("更多功能")
	pick("模拟交易")
	for _, label := range []string{"买入", "卖出", "关闭模拟交易"} {
		if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 393 {
			t.Errorf("%s: at %+v, found %v", label, r, ok)
		}
	}
	pick("买入")
	if len(a.set.Paper.Acct.Positions) != 1 {
		t.Fatalf("after 买入: %+v", a.set.Paper.Acct.Positions)
	}
	for _, label := range []string{"平仓", "反手"} { // words on a phone, not two crosses
		if !tt.HasText(label) {
			t.Errorf("the held position's %s has no word", label)
		}
	}
	a.trading.Profiles = []trading.Config{{ID: "a", Default: true, Exchange: trading.Binance, Market: trading.Spot, APIKey: "k", Secret: "s"}}
	a.trading.Config = a.trading.Profiles[0]
	pick("更多功能")
	pick("真实交易")
	if !a.realTrade.On || a.set.Paper.On {
		t.Fatalf("live on %v, paper on %v: want the live bar alone", a.realTrade.On, a.set.Paper.On)
	}
}

// What the exchange pages and the live report offer is on the screen.
func TestPhoneTradingPagesFit(t *testing.T) {
	cfg := trading.Config{ID: "a", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "k", Secret: "s"}
	order := trading.Order{ID: "1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.015", Price: "79000.5", Status: "open"}
	for name, c := range map[string]struct {
		open  func(*application)
		shown []string
	}{
		"orders": {func(a *application) {
			a.openTrading()
			a.trading.Config, a.trading.Tab = cfg, "orders"
			a.syncTradingIdentity() // a change of account clears the results
			a.trading.OrderDone, a.trading.Orders = true, []trading.Order{order}
		}, []string{"刷新查询", "撤单"}},
		"accounts": {func(a *application) { a.openTrading() }, []string{"关闭交易面板", "新增 API 账户"}},
		"live report": {func(a *application) {
			a.trading.Profiles, a.trading.Config = []trading.Config{cfg}, cfg
			a.toggleRealTrading()
			a.realTrade.Orders, a.realTrade.ReportOpen = []trading.Order{order}, true
		}, []string{"关闭真实交易统计", "刷新账户与记录", "把真实交易记录导出为 Excel 文件"}},
	} {
		a, tt := phoneApp(393, 852)
		a.file = filepath.Join(t.TempDir(), "settings.json")
		c.open(a)
		a.publishUI()
		tt.Frame()
		tt.Frame()
		for _, label := range c.shown {
			if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 393 {
				t.Errorf("%s, %s: at %+v, found %v", name, label, r, ok)
			}
		}
	}
}

// More starred bar sizes than an upright phone is wide scroll sideways under
// the chart: a swipe brings the last one on, and a tap takes it.
func TestPhoneIntervalsScrollSideways(t *testing.T) {
	a, tt := phoneApp(393, 759)
	a.set.FavIntervals = []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "6h", "12h", "1d", "3d", "1w", "1M"}
	a.publishUI()
	tt.Frame()
	tt.Frame()
	last := lang.F("顶栏周期 %s", "月线")
	r, ok := tt.Find(last)
	if !ok || r.X+r.W <= 393 {
		t.Fatalf("the last bar size is at %+v, found %v: the row should run past the screen", r, ok)
	}
	first := findBounds(t, tt, lang.F("顶栏周期 %s", "1分"))
	if first.X < 0 {
		t.Fatalf("the first bar size is cut off at %+v", first)
	}
	y := r.Y + r.H/2
	for range 3 {
		tt.FingerDown(ui.Point{X: 360, Y: y})
		for x := float32(340); x >= 40; x -= 20 {
			tt.FingerMove(ui.Point{X: x, Y: y})
		}
		tt.FingerUp(ui.Point{X: 40, Y: y})
		tt.Advance(time.Second)
		tt.Frame()
	}
	r = findBounds(t, tt, last)
	if r.X < 0 || r.X+r.W > 393 {
		t.Fatalf("after swiping, the last bar size is at %+v, off a screen 393 wide", r)
	}
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	if a.interval != "1M" {
		t.Fatalf("tapped the last bar size, the chart shows %q", a.interval)
	}
	// A few fit, and sit in the middle as before.
	a.set.FavIntervals = []string{"15m", "1h"}
	a.publishUI()
	tt.Frame()
	tt.Frame()
	m := findBounds(t, tt, lang.F("顶栏周期 %s", "15分"))
	if m.X < 100 {
		t.Errorf("two bar sizes start at %+v, not centred", m)
	}
}

// onScreen fails for each of labels missing from a phone's screen w wide,
// past a side of it, or shorter than a finger.
func onScreen(t *testing.T, tt *ui.Tester, w float32, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > w || r.H < 36 {
			t.Errorf("%s: at %+v, found %v, on a screen %v wide", label, r, ok, w)
		}
	}
}

func TestPhoneAlertFormFitsAndCreates(t *testing.T) {
	a, tt := phoneApp(393, 1400) // tall, the whole page in sight
	a.openAlerts(0)
	tt.Frame()
	tt.Frame()
	onScreen(t, tt, 393, "关闭警报", "过期时间", "系统通知", "创建警报")
	if !tt.HasText("切到后台或锁屏后不会提醒") || !tt.HasText("系统通知") || tt.HasText("桌面通知") {
		t.Error("a phone's form should say its app only watches while open, and post the system's notification")
	}
	a.addAlertAnd()
	a.publishUI()
	tt.Frame()
	if err := tt.Click("Webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	onScreen(t, tt, 393, "条件 2 的监控对象", "条件 2 的数值", "删除条件", "Webhook 地址", "创建警报")
	a.removeAlertAnd(0)
	a.publishUI()
	tt.Frame()
	if err := tt.Click("Webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("创建警报"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.set.Alerts) != 1 {
		t.Fatalf("alerts %v", a.set.Alerts)
	}
	onScreen(t, tt, 393, "编辑这个警报", "暂停这个警报", "删除警报")
}

// An alert over a whole list fits too, and a tap on it shows the list, which
// a phone keeps behind its tab.
func TestPhoneListAlertFitsAndShowsItsList(t *testing.T) {
	a, tt := phoneApp(393, 1400)
	a.openAlerts(0)
	tt.Frame()
	tt.Frame()
	onScreen(t, tt, 393, "警报范围")
	a.pickAlertScope(listByMarket)
	a.af.price = "5"
	tt.Frame()
	tt.Frame()
	onScreen(t, tt, 393, "警报范围", "监控对象", "创建警报")
	shot(t, tt, "phone-list-alert")
	click(t, tt, "创建警报")
	tt.Frame()
	if len(a.set.Alerts) != 1 || a.set.Alerts[0].List != listByMarket {
		t.Fatalf("alerts %+v, the form says %q", a.set.Alerts, a.af.err)
	}
	click(t, tt, lang.F("在图表上显示%s", alertListName(listByMarket)))
	if a.alertsOpen || !a.phoneWatch {
		t.Errorf("dialog open %v, watchlist up %v", a.alertsOpen, a.phoneWatch)
	}
}

// A phone has no pointer for the desktop's ⊕: it shows by the crosshair a
// long press puts up.
func TestPhoneLongPressAddsAnAlertAtThePrice(t *testing.T) {
	a, tt := phoneApp(393, 759)
	const add = "在这个价格添加警报"
	if _, ok := tt.Find(add); ok {
		t.Fatal("the ⊕ shows with no crosshair up")
	}
	tt.FingerDown(ui.Point{X: 220, Y: 250})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 250})
	tt.Frame()
	onScreen(t, tt, 393, add)
	button, _ := tt.Find(add)
	chart := a.cells[0].chartEl.Bounds()
	want := a.cells[0].shown.at(button.Y+button.H/2-chart.Y, a.cells[0].axis)
	if err := tt.Click(add); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, ok := alertNumber(a.af.price); !a.alertsOpen || !ok || math.Abs(got-want) > 1 {
		t.Fatalf("open %v, the form's price %q, the crosshair's %.2f", a.alertsOpen, a.af.price, want)
	}
	if a.cells[0].tracking {
		t.Error("the crosshair stayed up behind the form")
	}
}

func TestPhoneIndicatorAlertEntries(t *testing.T) {
	for _, entry := range []string{"添加指标警报", "添加警报"} { // the legend's bell, the settings' button
		a, tt := phoneApp(393, 759)
		k, _ := kindOf("rsi")
		a.chooseKind(k)
		if entry == "添加警报" {
			a.openIndicator(a.indicators[len(a.indicators)-1].ID)
		}
		a.publishUI()
		tt.Frame()
		tt.Frame()
		if entry == "添加警报" {
			onScreen(t, tt, 393, entry, "取消", "确认")
		} else { // a tap on the legend's row holds its buttons out
			row, _ := tt.Find("RSI 14")
			p := ui.Point{X: row.X + 10, Y: row.Y + row.H/2}
			tt.FingerDown(p)
			tt.FingerUp(p)
			tt.Frame()
			onScreen(t, tt, 393, entry, "指标设置", "删除指标")
		}
		if err := tt.Click(entry); err != nil {
			t.Errorf("%s: %v", entry, err)
			continue
		}
		tt.Frame()
		if !a.alertsOpen || !strings.HasPrefix(a.af.target, "plot:") {
			t.Errorf("%s: open %v, watching %q", entry, a.alertsOpen, a.af.target)
		}
	}
}

func TestPhoneWatchlistShowsAnAlertFiring(t *testing.T) {
	a, tt := phoneApp(393, 759)
	a.showPhoneWatch(true)
	a.addAlert(priceAlert{Symbol: "ETHUSDT", Price: 10, Cond: "cross", Once: true})
	a.notices = nil
	a.checkAlerts("ETHUSDT", 9)
	a.checkAlerts("ETHUSDT", 11)
	tt.Frame()
	if !tt.HasText("警报触发") {
		t.Error("the alert fired with nothing on the screen to say so")
	}
}

// A finger has no hover to preview the cut with, so a tap only marks the bar
// and the replay's bar starts there; a drag still pans, to older bars.
func TestPhoneReplayMarksABarThenStarts(t *testing.T) {
	a, tt := phoneApp(393, 759)
	a.startPicking()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	onScreen(t, tt, 393, "取消选择回放起点", "开始回放")
	cl := a.cells[0]
	offset := cl.view.offset
	tt.FingerDown(ui.Point{X: 100, Y: 300})
	tt.FingerMove(ui.Point{X: 160, Y: 300})
	tt.FingerMove(ui.Point{X: 220, Y: 300})
	tt.FingerUp(ui.Point{X: 220, Y: 300})
	tt.Frame()
	if cl.view.offset == offset || cl.replay.pickAt != 0 || cl.replay.active {
		t.Fatalf("after a drag: offset %v from %v, marked %d, replaying %v", cl.view.offset, offset, cl.replay.pickAt, cl.replay.active)
	}
	p := ui.Point{X: 160, Y: 300}
	tt.FingerDown(p)
	tt.FingerUp(p)
	tt.Frame()
	i, ok := cl.replay.pickedBar(cl.bars)
	if !ok || !cl.replay.picking || cl.replay.active {
		t.Fatalf("after a tap: marked %v, picking %v, replaying %v", ok, cl.replay.picking, cl.replay.active)
	}
	if x := cl.chartEl.Bounds().X + cl.view.x(i, cl.plotW, len(cl.bars)); x < p.X-cl.view.spacing || x > p.X+cl.view.spacing {
		t.Errorf("tapped at %v, marked the bar at %v", p.X, x)
	}
	if err := tt.Click("开始回放"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !cl.replay.active || cl.replay.cut != i {
		t.Fatalf("replaying %v, cut at %d, marked %d", cl.replay.active, cl.replay.cut, i)
	}
}

// Held still while picking, the finger takes the cut with it, as it does the
// crosshair, and the chart stays.
func TestPhoneReplayLongPressDragsTheCut(t *testing.T) {
	a, tt := phoneApp(393, 759)
	a.startPicking()
	a.publishUI()
	tt.Frame()
	cl := a.cells[0]
	tt.FingerDown(ui.Point{X: 220, Y: 300})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 300})
	tt.Frame()
	marked, offset := cl.replay.pickAt, cl.view.offset
	if _, ok := tt.Find("在这个价格添加警报"); ok {
		t.Error("the alerts' ⊕ shows while picking")
	}
	tt.FingerDown(ui.Point{X: 220, Y: 300})
	tt.FingerMove(ui.Point{X: 160, Y: 300})
	tt.FingerMove(ui.Point{X: 100, Y: 300})
	tt.FingerUp(ui.Point{X: 100, Y: 300})
	tt.Frame()
	if marked == 0 || cl.replay.pickAt >= marked || cl.view.offset != offset || cl.replay.active {
		t.Fatalf("marked %d then %d, offset %v from %v, replaying %v", marked, cl.replay.pickAt, cl.view.offset, offset, cl.replay.active)
	}
}

func TestPhoneReplayControlsAndReportFit(t *testing.T) {
	for _, size := range []ui.Point{{X: 393, Y: 759}, {X: 734, Y: 372}} { // upright, on its side
		a, tt := phoneApp(size.X, size.Y)
		a.cutAt(500)
		a.publishUI()
		tt.Frame()
		tt.Frame()
		onScreen(t, tt, size.X, "切到此处", "退一步", "播放", "步进", "回放速度", "步进周期", "退出回放", "买入", "卖出", "全部平仓", "回放统计")
		if err := tt.Click("播放"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(1500 * time.Millisecond) // a bar a second
		if a.replay.cut != 501 {
			t.Fatalf("played to %d", a.replay.cut)
		}
		if err := tt.Click("暂停"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("退一步"); err != nil {
			t.Fatal(err)
		}
		if a.replay.cut != 500 {
			t.Fatalf("stepped back to %d", a.replay.cut)
		}
		tt.Frame()
		if err := tt.Click("买入"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("步进"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("全部平仓"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.replay.cut != 501 || len(a.replay.sim.Trades) != 1 {
			t.Fatalf("cut %d, trades %v", a.replay.cut, a.replay.sim.Trades)
		}
		if err := tt.Click("回放统计"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		onScreen(t, tt, size.X, "关闭交易统计", "重置模拟账户", "把模拟交易记录导出为 Excel 文件")
		if size.Y < 759 {
			continue // the trades are below the fold
		}
		tr := a.replay.sim.Trades[0]
		for _, text := range []string{formatSignedUSD(tr.PnL), pctText(tr.ReturnPct, 2)} {
			r, ok := tt.Find(text)
			if !ok || r.X < 0 || r.X+r.W > size.X {
				t.Errorf("the trade's %q: at %+v, found %v", text, r, ok)
			}
		}
	}
}

// How an alert tells fits the narrowest phone in the longer languages.
func TestPhoneAlertNotifyFits(t *testing.T) {
	for _, l := range []string{"zh", "en", "es", "ar"} {
		for _, w := range []float32{360, 393} {
			lang.Set(l)
			t.Cleanup(func() { lang.Set("") })
			a, tt := phoneApp(w, 1400)
			a.openAlerts(0)
			tt.Frame()
			tt.Frame()
			shot(t, tt, "phone-notify-"+l)
			for _, s := range []string{"弹出提示", "系统通知", "声音", "Webhook"} {
				r, ok := tt.Find(lang.T(s))
				if !ok || r.X < 16 || r.X+r.W > w-16 {
					t.Errorf("%s, %v wide: %s at %+v", l, w, lang.T(s), r)
				}
			}
		}
	}
}

// A menu the window draws, as Android has none of its own, is a finger's to
// tap.
func TestPhoneMenusTakeAFinger(t *testing.T) {
	_, tt := phoneApp(393, 759)
	click(t, tt, "更多功能")
	tt.Frame()
	r, ok := tt.Find("回放")
	next, ok2 := tt.Find("模拟交易")
	if !ok || !ok2 || next.Y-r.Y < 44 {
		t.Errorf("rows of the menu at %+v and %+v, less than 44 apart", r, next)
	}
}
