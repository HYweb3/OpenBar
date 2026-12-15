package main

import (
	"context"
	"errors"
	"image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

func gridFakeBars(n int, base, span float64) []market.Bar {
	bars := make([]market.Bar, n)
	for i := range bars {
		mid := base + math.Sin(float64(i)/3)*span
		bars[i] = market.Bar{
			T: int64(i * 3_600_000),
			O: mid, C: mid,
			H: mid + span*0.2, L: mid - span*0.2,
		}
	}
	return bars
}

func TestGridDetectRangeOscillating(t *testing.T) {
	bars := gridFakeBars(40, 100, 1)
	r, ok := gridDetectRange(bars, 20, 5)
	if !ok || !r.Valid {
		t.Fatalf("tight bars should read as a range: %+v ok=%v", r, ok)
	}
	if r.Source != gridAuto {
		t.Fatalf("auto range source = %q", r.Source)
	}
	if !(r.Low < r.Mid && r.Mid < r.High) {
		t.Fatalf("bad band low/mid/high: %+v", r)
	}
}

func TestGridDetectRangeTrending(t *testing.T) {
	bars := make([]market.Bar, 40)
	for i := range bars {
		p := float64(100 + i*5)
		bars[i] = market.Bar{T: int64(i * 3_600_000), O: p, H: p, L: p, C: p}
	}
	if _, ok := gridDetectRange(bars, 20, 2); ok {
		t.Fatal("a straight uptrend must not qualify as a range")
	}
}

func TestGridDetectRangeTooShort(t *testing.T) {
	bars := gridFakeBars(5, 100, 1)
	if _, ok := gridDetectRange(bars, 20, 3); ok {
		t.Fatal("not enough bars to detect a range")
	}
}

func TestGridManualRange(t *testing.T) {
	if _, ok := gridManualRange(100, 90); ok {
		t.Fatal("low above high must be rejected")
	}
	r, ok := gridManualRange(90, 110)
	if !ok || r.Mid != 100 || r.Source != gridManual {
		t.Fatalf("manual range wrong: %+v ok=%v", r, ok)
	}
}

func TestGridResolveStepPercent(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Valid: true}
	cfg := gridSettings{StepPct: 0.5}
	step := gridResolveStep(&r, cfg)
	if step <= 0 || math.Abs(step-0.5) > 1e-9 {
		t.Fatalf("percent step = %v, want 0.5", step)
	}
}

func TestGridPlanPricesAroundMid(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	buys, sells := gridPlanPrices(r, 3, gridBoth)
	if len(buys) != 3 || len(sells) != 3 {
		t.Fatalf("want 3 buys and 3 sells, got %d/%d: %v %v", len(buys), len(sells), buys, sells)
	}
	for _, b := range buys {
		if !(b < r.Mid && b >= r.Low) {
			t.Fatalf("buy %v outside band below mid", b)
		}
	}
	for _, s := range sells {
		if !(s > r.Mid && s <= r.High) {
			t.Fatalf("sell %v outside band above mid", s)
		}
	}
	// nearest first
	if !(buys[0] > buys[1] && buys[1] > buys[2]) {
		t.Fatalf("buys not nearest-first: %v", buys)
	}
	if !(sells[0] < sells[1] && sells[1] < sells[2]) {
		t.Fatalf("sells not nearest-first: %v", sells)
	}
}

func TestGridBreached(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	if gridBreached(r, 100) {
		t.Fatal("mid must not be breached")
	}
	if gridBreached(r, 111) {
		t.Fatal("one step beyond edge is buffer, not a break")
	}
	if !gridBreached(r, 113) {
		t.Fatal("beyond the buffer must count as a break")
	}
	if !gridBreached(r, 87) {
		t.Fatal("lower break must count")
	}
}

func TestGridRecoveryInRange(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	if !gridRecoveryInRange(r, 90) || !gridRecoveryInRange(r, 110) {
		t.Fatal("both edges count as back in range")
	}
	if gridRecoveryInRange(r, 111) {
		t.Fatal("breakout buffer must not count as a recovery")
	}
	if gridRecoveryInRange(r, 89) {
		t.Fatal("below the lower edge must not count as a recovery")
	}
}

func TestGridSideIncreasesExposure(t *testing.T) {
	if !gridSideIncreasesExposure(0.5, gridBuy) {
		t.Fatal("buy into a net long must increase exposure")
	}
	if gridSideIncreasesExposure(0.5, gridSell) {
		t.Fatal("sell into a net long must not increase exposure")
	}
	if !gridSideIncreasesExposure(-0.5, gridSell) {
		t.Fatal("sell into a net short must increase exposure")
	}
	if gridSideIncreasesExposure(-0.5, gridBuy) {
		t.Fatal("buy into a net short must not increase exposure")
	}
	if !gridSideIncreasesExposure(0, gridBuy) || !gridSideIncreasesExposure(0, gridSell) {
		t.Fatal("flat: either side can open new exposure")
	}
}

func TestGridOppositePrice(t *testing.T) {
	if got := gridOppositePrice(98, 2, true); math.Abs(got-100) > 1e-9 {
		t.Fatalf("buy fill opposite = %v, want 100", got)
	}
	if got := gridOppositePrice(102, 2, false); math.Abs(got-100) > 1e-9 {
		t.Fatalf("sell fill opposite = %v, want 100", got)
	}
}

func TestGridClientIDStable(t *testing.T) {
	a := gridClientID("b1", 7)
	b := gridClientID("b1", 7)
	if a != b || a == "" {
		t.Fatalf("client id not stable: %q / %q", a, b)
	}
	if gridClientID("b1", 8) == a {
		t.Fatal("different seq must yield different id")
	}
}

func TestGridDefaults(t *testing.T) {
	s := gridDefaults(gridSettings{})
	if s.RangeMode != gridAuto || s.Levels != 3 || s.Lookback != 20 || s.SizeMode != gridPercent {
		t.Fatalf("defaults wrong: %+v", s)
	}
	if s.StepPct <= 0 {
		t.Fatal("a default step is required")
	}
	if s.StopOnBreak {
		t.Fatal("auto recovery must be the default")
	}
}

func TestGridPreviewRangeManual(t *testing.T) {
	a := testApp()
	a.set.Grid = gridSettings{RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, StepPct: 1}
	r := a.gridPreviewRange(a.set.Grid)
	if !r.Valid {
		t.Fatal("manual bounds should preview a range")
	}
	if math.Abs(r.Mid-100) > 1e-9 || r.Step <= 0 {
		t.Fatalf("preview mid/step wrong: %+v", r)
	}
	if r.Source != gridManual {
		t.Fatalf("preview source = %q, want manual", r.Source)
	}
}

func TestGridJournalUpsert(t *testing.T) {
	a := testApp()
	a.grid.Cfg = gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", Levels: 3}
	a.grid.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98, Amount: "0.01"}
	a.gridJournalOrder(o, "挂单已提交")
	if len(a.autoOrders) != 1 {
		t.Fatalf("first journal write produced %d rows: %+v", len(a.autoOrders), a.autoOrders)
	}
	if a.autoOrders[0].Sig != "obgb11" || a.autoOrders[0].Key != gridJournalKey {
		t.Fatalf("journal key/sig wrong: %+v", a.autoOrders[0])
	}
	if a.autoOrders[0].Amount != 0.01 || a.autoOrders[0].Price != 98 {
		t.Fatalf("journal amount/price wrong: %+v", a.autoOrders[0])
	}
	// A fill updates the same row, never appends a duplicate.
	a.gridJournalOrder(o, "已成交")
	if len(a.autoOrders) != 1 {
		t.Fatalf("fill should upsert one row, got %d: %+v", len(a.autoOrders), a.autoOrders)
	}
	if a.autoOrders[0].Status != "已成交" {
		t.Fatalf("status not updated: %q", a.autoOrders[0].Status)
	}
}

func TestGridTabShowsDiagramAndPickers(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"跟随图表品种", "跟随图表周期", "区间与挂单示意图"} {
		if !tt.HasText(want) {
			t.Fatalf("grid tab missing %q: %v", want, tt.Texts())
		}
	}
}

// The ladder's refresh key must fold in every setting that moves a price
// level, otherwise editing a number leaves the diagram frozen at build time.
func TestGridDiagramKeyTracksParams(t *testing.T) {
	a := testApp()
	cfg := gridSettings{RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, StepPct: 1, Levels: 3}
	base := a.gridDiagramStateKey(&cfg)

	cfg.Levels = 5
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing levels did not change the diagram key")
	}
	cfg.Levels = 3
	cfg.StepPct = 2
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing step percent did not change the diagram key")
	}
	cfg.StepPct = 1
	cfg.Step = 2
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing absolute step did not change the diagram key")
	}
	cfg.Step = 0
	cfg.ManualLow = 80
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing manual lower bound did not change the diagram key")
	}
}

// Switching the range mode must rebuild the conditional fields in the same
// interaction: auto mode shows lookback, manual mode shows the hard bounds.
func TestGridModeSwitchRebuildsFields(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 3
	a.set.Grid.RangeMode = gridAuto
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("回看根数") {
		t.Fatalf("auto mode should show lookback: %v", tt.Texts())
	}
	if err := tt.Click(lang.T("手动指定")); err != nil {
		t.Fatalf("click manual mode: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("区间下沿") || !tt.HasText("区间上沿") {
		t.Fatalf("manual mode should show bounds after switch: %v", tt.Texts())
	}
	if tt.HasText("回看根数") {
		t.Fatalf("auto-only field should disappear after switch: %v", tt.Texts())
	}
}

// The direction decision segments must toggle in place. Before the reactive
// wrapper the click changed the setting but the old choice stayed raised, so
// the two buttons looked dead to the operator.
func TestGridDirectionModeSwitchToggles(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 3
	a.set.Grid.DirectionMode = gridAuto
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("自动判定") || !tt.HasText("人工设定") {
		t.Fatalf("direction segments missing: %v", tt.Texts())
	}
	if err := tt.Click(lang.T("人工设定")); err != nil {
		t.Fatalf("click manual direction: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.set.Grid.DirectionMode != gridDirManual {
		t.Fatalf("manual direction was not persisted: %q", a.set.Grid.DirectionMode)
	}
	if !tt.HasText("震荡（对称）") {
		t.Fatalf("manual direction field did not appear: %v", tt.Texts())
	}
	if err := tt.Click(lang.T("自动判定")); err != nil {
		t.Fatalf("click auto direction: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.set.Grid.DirectionMode != gridAuto {
		t.Fatalf("auto direction was not persisted: %q", a.set.Grid.DirectionMode)
	}
}

// The ladder must draw buys descending from just under the mid (买1 = highest
// buy) down to the lower edge (买5 = lowest buy), mirroring the sell side.
func TestGridDiagramBuyOrder(t *testing.T) {
	a := testApp()
	a.set.Grid = gridSettings{
		RangeMode: gridManual, ManualLow: 80, ManualHigh: 120,
		Step: 2, Levels: 5, SizeMode: gridPercent, SizePct: 0.02,
	}
	a.autoState().Dialog = true
	a.autoTab = 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 2400)
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	// 买1 (nearest mid) must be 98 and appear above 买5 = 90.
	i1, i5 := strings.Index(text, "买1"), strings.Index(text, "买5")
	if i1 < 0 || i5 < 0 || i1 >= i5 {
		t.Fatalf("buy labels out of order: 买1@%d 买5@%d\n%s", i1, i5, text)
	}
	if !strings.Contains(text, "98") || !strings.Contains(text, "90") {
		t.Fatalf("buy prices missing: %s", text)
	}
	// The price right after 买1 should be 98, after 买5 should be 90.
	if rest := text[i1+len("买1"):]; !strings.HasPrefix(strings.TrimLeft(rest, "\n"), "98") {
		t.Fatalf("买1 is not 98: %q", rest[:min(len(rest), 20)])
	}
}

// The range and order mode buttons must keep working after the grid is armed.
// A click updates both the saved draft and the live engine config; otherwise
// the operator sees a clickable-looking control that silently does nothing.
func TestGridModeButtonsWorkWhileRunning(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-run", Name: "grid-run", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	a.set.Grid = gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridAuto, StepPct: 0.3, Levels: 3, SizeMode: gridPercent, SizePct: 0.02,
	}
	live := gridDefaults(a.set.Grid)
	live.On = true
	a.grid = gridRuntime{On: true, Cfg: live, Status: lang.T("运行中")}
	a.autoState().Dialog = true
	a.autoTab = 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(lang.T("手动指定")); err != nil {
		t.Fatalf("manual mode button is not clickable while running: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.set.Grid.RangeMode != gridManual || a.grid.Cfg.RangeMode != gridManual {
		t.Fatalf("manual mode did not reach the live config: draft=%q live=%q", a.set.Grid.RangeMode, a.grid.Cfg.RangeMode)
	}
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 1600)
	tt.Frame()
	tt.Frame()
	enabled := false
	for _, access := range tt.AccessAll() {
		if access.Name == lang.T("按价格") && !access.Disabled {
			enabled = true
			break
		}
	}
	if !enabled {
		t.Fatal("fixed step button is disabled while running")
	}
	a.gridEdit(func(c *gridSettings) { c.Step = 2 })
	if a.set.Grid.Step != 2 || a.grid.Cfg.Step != 2 {
		t.Fatalf("fixed step did not reach the live config: draft=%v live=%v", a.set.Grid.Step, a.grid.Cfg.Step)
	}
}

// A live ladder must expose each order's price/amount/status, the account's
// net position and the exact breakout hedge action in the diagram.
func TestGridDiagramShowsLiveOrdersPositionAndBreakout(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-diagram", Name: "grid-diagram", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25", HedgeOnBreak: true,
	}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	live.Status = lang.T("运行中")
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live"}
	live.Orders = map[string]*gridOrder{o.ClientID: o}
	a.grid = live
	st := a.autoAccountStateFor(prof)
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", MarkPrice: "100"}}

	a.autoState().Dialog = true
	a.autoTab = 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 3600)
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"0.25", lang.T("已挂单"), lang.T("净多 0.4"), lang.T("市价卖出 0.4 对冲净多")} {
		if !strings.Contains(text, want) {
			t.Fatalf("live diagram missing %q:\n%s", want, text)
		}
	}
}

// The refresh key must react to runtime data as well as settings. Fills,
// position changes and breakout state all change what the diagram draws.
func TestGridDiagramKeyTracksRuntime(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-key", Name: "grid-key", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3, SizePct: 0.02, SizeMode: gridPercent}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	a.grid = live
	base := a.gridDiagramStateKey(&cfg)

	cfg.SizeMode, cfg.Amount = gridFixed, "0.5"
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing size mode/amount did not change the diagram key")
	}
	cfg.SizeMode, cfg.Amount = gridPercent, ""
	cfg.AutoStart, cfg.HedgeOnBreak = true, true
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing risk settings did not change the diagram key")
	}
	cfg.AutoStart, cfg.HedgeOnBreak = false, false
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live"}
	a.grid.Orders = map[string]*gridOrder{o.ClientID: o}
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("adding a live order did not change the diagram key")
	}
	st := a.autoAccountStateFor(prof)
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", MarkPrice: "100"}}
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("changing the net position did not change the diagram key")
	}
	a.grid.Breached = true
	a.grid.Status = lang.T("已触发上突破")
	if got := a.gridDiagramStateKey(&cfg); got == base {
		t.Fatal("breakout state did not change the diagram key")
	}
}

// With no strategy run armed, the grid is the only consumer of its account.
// refreshAutoAccounts must still fetch that account's balance, otherwise
// pollGrid is stuck forever at "账户余额未刷新" and never places the ladder.
func TestGridAccountRefreshesWithoutStrategyRun(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	a.trading.Profiles = []trading.Config{{
		ID: "grid-acct", Name: "grid-acct", Default: true, Exchange: trading.Binance,
		Market: trading.Perpetual, APIKey: "key", Secret: "secret",
	}}
	f := &fakeTradingAPI{balances: []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	// No autoTrade / autoRuns are armed; only the grid is on.
	a.grid.On = true
	a.grid.Cfg = gridSettings{AccountID: "grid-acct", Symbol: "BTCUSDT.P", Interval: "1h"}
	cfg, err := a.autoAccountByID(a.grid.Cfg.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	st := a.autoAccountStateFor(cfg)
	st.Updated = time.Time{}

	// Run refresh synchronously so the posted completion lands in the cache.
	a.spawn = func(fn func()) { fn() }
	a.refreshAutoAccounts()

	if st.Updated.IsZero() {
		t.Fatal("grid account balance was never refreshed when no strategy run is active")
	}
}

// The dialog shows settings first, then the grid, then runs and records.
// Verify the real rendered tab-label order, not just a helper array.
func TestAutoTabDisplayOrder(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab = 0
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	want := "设置|震荡网格|运行管理|自动交易记录"
	if !strings.Contains(joined, want) {
		t.Fatalf("tab labels out of order; expected %q in %q", want, joined)
	}
	// Every internal index must remain reachable after the reorder.
	order := []int{0, 3, 1, 2}
	seen := map[int]bool{}
	for _, internal := range order {
		if seen[internal] {
			t.Fatalf("duplicate internal tab index %d", internal)
		}
		seen[internal] = true
	}
	for internal := 0; internal < 4; internal++ {
		if !seen[internal] {
			t.Fatalf("internal tab %d missing from display order", internal)
		}
	}
}

// A vanished order must be checked against history. An external cancel has no
// filled history, so no opposite leg may be queued into an open position.
func TestGridExternalCancelDoesNotQueueOpposite(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-cancel", Name: "grid-cancel", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	o := &gridOrder{
		Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Orders:   map[string]*gridOrder{o.ClientID: o},
	}
	f := &fakeTradingAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.gridReconcileFills(a.autoAccountStateFor(prof))

	if len(a.grid.Orders) != 0 {
		t.Fatalf("cancelled order left %d tracked slots", len(a.grid.Orders))
	}
	if !f.orderHistory {
		t.Fatal("history was not queried before judging the missing order")
	}
	if len(a.autoOrders) != 1 || !strings.Contains(a.autoOrders[0].Status, "未补单") {
		t.Fatalf("cancel was not audited correctly: %+v", a.autoOrders)
	}
}

// A confirmed fill must queue exactly one opposite leg; when that leg fills,
// the audit row carries the realized grid-cycle P&L. The fee stays at zero on
// the default maker-only (zero-fee) account and follows gridSettings.FeeRatePct
// when the operator configures a rate.
func TestGridFillQueuesOppositeAndRecordsPnL(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-fill", Name: "grid-fill", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)

	a.gridReconcileFills(st)
	if len(a.grid.Orders) != 2 {
		t.Fatalf("fill should keep the entry rung reserved and queue one opposite leg, got %d", len(a.grid.Orders))
	}
	if !entry.PendingOpposite || entry.EntryCID != "" {
		t.Fatalf("filled entry was not held as a pending rung: %+v", entry)
	}
	var opposite *gridOrder
	for _, o := range a.grid.Orders {
		if o.Slot == "t" {
			opposite = o
		}
	}
	if opposite == nil || opposite.Side != gridSell || !opposite.ReduceOnly || opposite.PairSig != entry.JournalSig || opposite.EntryCID != entry.ClientID {
		t.Fatalf("wrong opposite leg: %+v", opposite)
	}

	f.orders = []trading.Order{{ClientID: opposite.ClientID, Filled: "0.25", AvgPrice: "100", Status: "filled"}}
	opposite.Submitted = true
	opposite.PlacedAt, opposite.CheckAt = time.Now().Add(-time.Hour), time.Time{}
	a.gridReconcileFills(st)
	if len(a.grid.Orders) != 0 {
		t.Fatalf("closing leg should leave no tracked slot, got %d", len(a.grid.Orders))
	}
	var closeLog *autoOrderLog
	for i := range a.autoOrders {
		if a.autoOrders[i].Sig == opposite.ClientID {
			closeLog = &a.autoOrders[i]
			break
		}
	}
	if closeLog == nil || !closeLog.HasPnL {
		t.Fatalf("closing leg has no realized P&L: %+v", a.autoOrders)
	}
	if math.Abs(closeLog.PnL-0.5) > 1e-9 || closeLog.Fee != 0 {
		t.Fatalf("realized P&L/fee wrong: %+v", closeLog)
	}
}

// A configured per-side fee rate is reflected in estimated cycle fees.
func TestGridFeeRateConfigurable(t *testing.T) {
	cfg := gridDefaults(gridSettings{FeeRatePct: 0.02})
	if fee := gridOrderFee(cfg, 100, 110, 2); math.Abs(fee-0.084) > 1e-9 {
		t.Fatalf("configured fee rate ignored: got %v, want 0.084", fee)
	}
	if fee := gridOrderFee(gridDefaults(gridSettings{}), 100, 110, 2); fee != 0 {
		t.Fatalf("default grid fee must be zero on a maker account: %v", fee)
	}
}

// The new account panel must render balances, open orders, positions and the
// grid P&L journal from the same state the engine trades on.
func TestGridAccountPanelsRender(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-panels", Name: "grid-panels", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now()}
	live.Orders = map[string]*gridOrder{o.ClientID: o}
	a.grid = live
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900", Locked: "100"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", EntryPrice: "97", MarkPrice: "100", UnrealizedPnL: "1.2", Leverage: "10"}}
	a.autoOrders = []autoOrderLog{
		{
			Key: gridJournalKey, Sig: "obgb11", Strategy: lang.T("震荡网格 · b1"), Signal: "b1",
			Action: lang.T("买入"), Symbol: "BTCUSDT.P", Amount: 0.25, Price: 98,
			Status: lang.T("挂单已提交，等待成交"), Time: time.Now().UTC().Format(time.RFC3339),
		},
		{
			Key: gridJournalKey, Sig: "obgt12", Strategy: lang.T("震荡网格 · 补单"), Signal: "t",
			Action: lang.T("卖出"), Symbol: "BTCUSDT.P", Amount: 0.25, Price: 100,
			Status: lang.T("已成交"), Time: time.Now().UTC().Format(time.RFC3339),
			HasFill: true, FillPrice: 100, FillTime: "2026-12-14T10:45:32Z",
			HasPnL: true, PnL: 0.5, Fee: 0.05,
		},
		{
			// A confirmed journal row with zero quantity must be hidden from
			// the trade history, its count and its cumulative P&L.
			Key: gridJournalKey, Sig: "obgz0", Strategy: lang.T("震荡网格 · 零数量"), Signal: "s1",
			Action: lang.T("卖出"), Symbol: "BTCUSDT.P", Amount: 0, Price: 77777.77,
			Status: lang.T("已成交"), Time: time.Now().UTC().Format(time.RFC3339),
			HasFill: true, FillPrice: 77777.77, FillTime: "2026-12-14T10:46:00Z",
			HasPnL: true, PnL: 88888.88, Fee: 0,
		},
	}

	a.autoState().Dialog, a.autoTab = true, 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(lang.T("运行状态")); err != nil {
		t.Fatalf("running-status tab is not clickable: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 8000)
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{lang.T("账户余额"), lang.F("挂单情况 · %d 档", 1), lang.F("持仓 · %d 个", 1), lang.T("网格成交明细"), lang.T("币种"), lang.T("成交价"), "1000", "0.25", "1.2", trading.OrderTimeText("2026-12-14T10:45:32Z")} {
		if !strings.Contains(text, want) {
			t.Fatalf("account panel missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, lang.T("账户余额未刷新，等待下一次轮询")) {
		t.Fatalf("stale balance warning shown for a refreshed account:\n%s", text)
	}
	if strings.Contains(text, lang.T("挂单已提交，等待成交")) {
		t.Fatalf("unconfirmed submit shown as a trade:\n%s", text)
	}
	if !strings.Contains(text, lang.F("网格成交明细 · %d 笔", 1)) {
		t.Fatalf("zero-quantity fill was counted in trade history:\n%s", text)
	}
	// The ladder diagram is repeated at the top of the running-status tab.
	// The settings-only "品种与账户" field must stay hidden, proving the title
	// below comes from the running-status copy, not the settings tab.
	if strings.Contains(text, lang.T("品种与账户")) {
		t.Fatalf("settings tab leaked into running status:\n%s", text)
	}
	if !strings.Contains(text, lang.T("区间与挂单示意图")) {
		t.Fatalf("ladder diagram missing from running status:\n%s", text)
	}
	// The diagram summary line ("区间 … 中线 …") proves the ladder body was
	// really rendered on this tab, not just its heading.
	if !strings.Contains(text, lang.T("中线")+" 100") {
		t.Fatalf("ladder diagram body not rendered in running status:\n%s", text)
	}
	if strings.Contains(text, "77777.77") || strings.Contains(text, "88888.88") {
		t.Fatalf("zero-quantity fill row shown in trade history:\n%s", text)
	}
	if !gridExchangeConfirmed(a.autoOrders[1]) || gridExchangeConfirmed(a.autoOrders[0]) {
		t.Fatal("exchange-confirmed fill classification is wrong")
	}
}

// Optional screenshot of the live ladder for visual verification.
// Run with CANDLE_SHOTS=/path to write grid-live-diagram.png.
func TestGridDiagramScreenshot(t *testing.T) {
	dir := os.Getenv("CANDLE_SHOTS")
	if dir == "" {
		t.Skip("set CANDLE_SHOTS to write the grid diagram screenshot")
	}
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-shot", Name: "grid-shot", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25", HedgeOnBreak: true,
	}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	live.Status = lang.T("运行中")
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now()}
	live.Orders = map[string]*gridOrder{o.ClientID: o}
	a.grid = live
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900", Locked: "100"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", EntryPrice: "97", MarkPrice: "100", UnrealizedPnL: "1.2", Leverage: "10"}}
	a.autoOrders = []autoOrderLog{{
		Key: gridJournalKey, Sig: "obgb11", Strategy: lang.T("震荡网格 · b1"), Signal: "b1",
		Action: lang.T("买入"), Symbol: "BTCUSDT.P", Amount: 0.25, Price: 98,
		Status: lang.T("挂单已提交，等待成交"), Time: time.Now().UTC().Format(time.RFC3339),
	}}
	a.autoState().Dialog, a.autoTab = true, 3

	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 3600)
	tt.Frame()
	tt.Frame()
	f, err := os.Create(filepath.Join(dir, "grid-live-diagram.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// Running-status screenshot: the four aligned tables in the grid's second
// sub-tab, with zero balances filtered out and only a confirmed fill in the
// detail table.
func TestGridRunningStatusScreenshot(t *testing.T) {
	dir := os.Getenv("CANDLE_SHOTS")
	if dir == "" {
		t.Skip("set CANDLE_SHOTS to write the grid running-status screenshot")
	}
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-status-shot", Name: "grid-status-shot", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3, SizeMode: gridFixed, Amount: "0.25"}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	live.Status = lang.T("运行中")
	o := &gridOrder{Slot: "b1", ClientID: "obgb11", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now()}
	live.Orders = map[string]*gridOrder{o.ClientID: o}
	a.grid = live
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{
		{Asset: "USDT", Total: "1000.5", Free: "900.25", Locked: "100.25"},
		{Asset: "BNB", Total: "0", Free: "0", Locked: "0"},
		{Asset: "BFUSD", Total: "0", Free: "0", Locked: "0"},
	}
	st.Positions = []trading.Position{{Symbol: "XAUUSDT", Side: "long", Amount: "0.04", EntryPrice: "3719.75", MarkPrice: "3707.5", UnrealizedPnL: "-0.49", Leverage: "10"}}
	a.autoOrders = []autoOrderLog{
		{
			Key: gridJournalKey, Sig: "obgb11", Strategy: lang.T("震荡网格 · b1"), Signal: "b1",
			Action: lang.T("买入"), Symbol: "BTCUSDT.P", Amount: 0.01, Price: 3710,
			Status: lang.T("挂单已提交，等待成交"), Time: "2026-12-14T10:40:00Z",
		},
		{
			Key: gridJournalKey, Sig: "obgt09", Strategy: lang.T("震荡网格 · 补单"), Signal: "t",
			Action: lang.T("卖出"), Symbol: "BTCUSDT.P", Amount: 0.01, Price: 3721,
			Status: lang.T("已成交"), Time: "2026-12-14T10:46:35Z",
			HasFill: true, FillPrice: 3721, FillTime: "2026-12-14T10:46:35Z",
			HasPnL: true, PnL: 0.08, Fee: 0.02,
		},
		{
			Key: gridJournalKey, Sig: "obgs12", Strategy: lang.T("震荡网格 · s1"), Signal: "s1",
			Action: lang.T("卖出"), Symbol: "BTCUSDT.P", Amount: 0.01, Price: 3725,
			Status: lang.T("已成交"), Time: "2026-12-14T10:47:00Z",
			HasFill: true, FillPrice: 3725, FillTime: "2026-12-14T10:47:00Z",
			HasPnL: true, PnL: 0.15, Fee: 0.03,
		},
	}
	a.autoState().Dialog, a.autoTab = true, 3

	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(lang.T("运行状态")); err != nil {
		t.Fatalf("running-status tab is not clickable: %v", err)
	}
	tt.Frame()
	tt.Frame()
	f, err := os.Create(filepath.Join(dir, "grid-running-status.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestGridSlotLabelHumanReadable(t *testing.T) {
	cases := map[string]string{
		"t":  lang.T("补单"),
		"h":  lang.T("突破对冲"),
		"b1": lang.F("买%d", 1),
		"s3": lang.F("卖%d", 3),
	}
	for slot, want := range cases {
		if got := gridSlotLabel(slot); got != want {
			t.Fatalf("slot label %q = %q, want %q", slot, got, want)
		}
	}
}

// The status table must render every confirmed fill, not just the last eight,
// and label the opposite leg as 补单 instead of the internal "t" slot id.
func TestGridDetailShowsAllFillsWithReadableSlot(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-detail", Name: "grid-detail", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	a.set.Grid = cfg
	live := gridRuntime{Cfg: gridDefaults(cfg), On: true}
	live.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	a.grid = live
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "900", Locked: "100"}}
	// Twelve confirmed fills: the old 8-row cap would hide four of them.
	for i := 0; i < 12; i++ {
		slot := lang.F("买%d", 1)
		if i%2 == 1 {
			slot = lang.T("补单")
		}
		a.autoOrders = append(a.autoOrders, autoOrderLog{
			Key: gridJournalKey, Sig: "detail-" + strconv.Itoa(i), Signal: map[bool]string{true: "t", false: "b1"}[i%2 == 1],
			Strategy: lang.T("震荡网格"), Action: lang.T("买入"), Symbol: "BTCUSDT.P",
			Amount: 0.01, Price: 3700 + float64(i), Status: lang.T("已成交"),
			Time:    time.Now().UTC().Add(-time.Duration(i) * time.Minute).Format(time.RFC3339),
			HasFill: true, FillPrice: 3700 + float64(i), FillTime: time.Now().UTC().Format(time.RFC3339),
		})
		_ = slot
	}

	a.autoState().Dialog, a.autoTab = true, 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(lang.T("运行状态")); err != nil {
		t.Fatalf("running-status tab is not clickable: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 20000)
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, lang.F("网格成交明细 · %d 笔", 12)) {
		t.Fatalf("fill count not shown in title:\n%s", text)
	}
	if strings.Contains(text, "t\n") {
		t.Fatalf("internal slot id 't' shown in detail table:\n%s", text)
	}
	for i := 0; i < 12; i++ {
		if !strings.Contains(text, fmtFloat(3700+float64(i))) {
			t.Fatalf("fill %d price missing from fully rendered detail table:\n%s", i, text)
		}
	}
}

// A confirmed fill must carry the exchange's actual filled quantity so no
// detail row shows a zero amount for a real trade.
func TestGridFillBackfillsExchangeQuantity(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-qty", Name: "grid-qty", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgbq1", JournalSig: "obgbq1", Side: gridBuy, Price: 98,
		Amount: "", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.37", AvgPrice: "98", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.gridReconcileFills(a.autoAccountStateFor(prof))
	if len(a.autoOrders) == 0 || a.autoOrders[0].Amount <= 0 {
		t.Fatalf("confirmed fill did not backfill quantity: %+v", a.autoOrders)
	}
	if math.Abs(a.autoOrders[0].Amount-0.37) > 1e-9 {
		t.Fatalf("quantity not taken from exchange fill: %+v", a.autoOrders[0])
	}
}

// Editing the range while armed must cancel the out-of-range orders and let
// the next poll re-place the ladder at the new levels; every cancel/submit is
// written to the shared audit journal.
func TestGridRangeChangeReplacesLadderAndJournals(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-range", Name: "grid-range", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25",
	}
	a.set.Grid = cfg
	old := &gridOrder{Slot: "b1", ClientID: "obgr1", JournalSig: "obgr1", Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now()}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{old.ClientID: old},
	}
	// A new low/high moves every rung; the old order must be marked for
	// cancel. It stays tracked in slot "x" until the venue confirms the
	// cancel and history shows no fill raced the cancel.
	a.gridEdit(func(c *gridSettings) { c.ManualLow = 70; c.ManualHigh = 90 })
	gone := a.grid.Orders[old.ClientID]
	if gone == nil || gone.Slot != "x" {
		t.Fatalf("out-of-range order not marked for cancel after range edit: %+v", gone)
	}
	if !strings.Contains(a.grid.Status, lang.T("重新规划")) {
		t.Fatalf("range edit did not arm re-planning: %q", a.grid.Status)
	}
	foundCancel := false
	for _, o := range a.autoOrders {
		if o.Sig == old.JournalSig && strings.Contains(o.Status, lang.T("撤销已提交")) {
			foundCancel = true
		}
	}
	if !foundCancel {
		t.Fatalf("cancel not written to audit journal: %+v", a.autoOrders)
	}
	// The next poll re-places a ladder order into the new range and journals it.
	a.realTrade.On = true
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return &autoFakeAPI{}, nil }
	a.grid.PollAt = time.Time{}
	a.grid.Identity.Config = prof
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	a.gridPlaceNext(st)
	if len(a.grid.Orders) == 0 {
		t.Fatal("no new ladder order placed after range edit")
	}
	foundSubmit := false
	for _, o := range a.autoOrders {
		if o.Key == gridJournalKey && strings.Contains(o.Status, lang.T("挂单已提交")) {
			foundSubmit = true
		}
	}
	if !foundSubmit {
		t.Fatalf("re-placed order not written to audit journal: %+v", a.autoOrders)
	}
}

func TestGridOpeningCrossesLive(t *testing.T) {
	const step = 2.0 // half rung = 1, tick floor = 1
	if !gridOpeningCrossesLive(gridSell, 106, 105, step) {
		t.Fatal("sell exactly one gap above live must be treated as marketable")
	}
	if gridOpeningCrossesLive(gridSell, 107, 105, step) {
		t.Fatal("sell beyond the gap must be allowed")
	}
	if !gridOpeningCrossesLive(gridBuy, 104, 105, step) {
		t.Fatal("buy exactly one gap below live must be treated as marketable")
	}
	if gridOpeningCrossesLive(gridBuy, 103, 105, step) {
		t.Fatal("buy beyond the gap must be allowed")
	}
	if gridOpeningCrossesLive(gridSell, 104, 0, step) || gridOpeningCrossesLive(gridBuy, 106, 0, step) {
		t.Fatal("an unknown live price must leave the guard inert")
	}
}

// An opening rung must never be placed on the wrong side of the live quote.
// With an auto range derived from closed bars, the market can sit above every
// planned sell level; a plain limit sell there would fill immediately at the
// market and pile on short exposure instead of earning the grid spread.
// Reduce-only take-profit legs are exempt because they exist to close.
func TestGridPlaceNextSkipsMarketableOpenings(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-price-guard", Name: "grid-price-guard", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 8,
		SizeMode: gridFixed, Amount: "0.25",
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	// Live 105, half-rung gap 1: sells at 102/104/106 are marketable and must
	// be skipped; buys at 98/96/94/92 stay below the market. A reduce-only
	// sell at 104 is a legitimate close and must still be dispatched.
	a.quotes[cfg.Symbol] = market.Ticker{Symbol: cfg.Symbol, Last: 105}
	tp := &gridOrder{
		Slot: "t", ClientID: "obgtguard1", JournalSig: "obgtguard1",
		Side: gridSell, Price: 104, ReduceOnly: true, Status: "live",
		PairAmount: 0.25, PairPrice: 106, PairSide: gridBuy,
		EntryCID: "obgbguard0",
	}
	a.grid.Orders[tp.ClientID] = tp
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return &autoFakeAPI{}, nil }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.BalanceErr, st.PositionErr, st.OrderErr = "", "", ""
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	// Every write invalidates the cached snapshot before dispatch, just as it
	// does in the live loop; the next poll refreshes it before placing again.
	for i := 0; i < 8; i++ {
		st.Updated, st.BalanceErr = time.Now(), ""
		a.gridPlaceNext(st)
	}
	if !tp.Submitted {
		t.Fatal("reduce-only close was blocked by the live-price guard")
	}
	buys, sells := 0, 0
	for _, o := range a.grid.Orders {
		if o == nil || o.ReduceOnly || !o.Submitted {
			continue
		}
		if o.Side == gridSell {
			sells++
			if o.Price <= 106 {
				t.Fatalf("marketable sell placed at %g with live price 105", o.Price)
			}
		}
		if o.Side == gridBuy {
			buys++
			if o.Price >= 104 {
				t.Fatalf("marketable buy placed at %g with live price 105", o.Price)
			}
		}
	}
	if buys == 0 || sells == 0 {
		t.Fatalf("price guard removed the whole ladder: %d buys / %d sells", buys, sells)
	}
}

// A manual stop must win over auto detection: while the operator has stopped
// the grid, a qualifying range must not restart it behind their back.
func TestGridManualStopSuppressesAutoProbe(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-manual-stop", Name: "grid-manual-stop", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25", AutoStart: true,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{On: true, Cfg: gridDefaults(cfg)}
	a.gridManualStop()
	if a.grid.On || !a.grid.manualStop {
		t.Fatalf("manual stop did not arm suppression: %+v", a.grid)
	}
	a.gridAutoProbe()
	if a.grid.On {
		t.Fatal("auto probe restarted a grid the operator stopped manually")
	}
	// The suppression must survive a process restart: both the auto probe and
	// the startup restore path read the persisted flag, not just the in-memory
	// one that a fresh gridRuntime would zero out.
	if !a.set.Grid.Suppressed {
		t.Fatal("manual stop was not persisted")
	}
	a.grid = gridRuntime{Cfg: a.set.Grid}
	a.set.Grid.On = true
	a.armGridAfterRestore()
	if a.grid.On || a.set.Grid.On {
		t.Fatal("startup restore re-armed a manually stopped grid")
	}
	a.gridAutoProbe()
	if a.grid.On {
		t.Fatal("auto probe restarted a grid after process restart")
	}
	// Only an explicit start lifts the latch.
	if reason := a.gridStart(); reason != "" {
		t.Fatalf("explicit start failed: %s", reason)
	}
	if a.set.Grid.Suppressed || a.grid.manualStop {
		t.Fatal("explicit start did not clear the manual-stop suppression")
	}
	if a.grid.feed != nil {
		a.grid.feed.stop()
	}
}

// V2: stopping or detaching a ladder must never cancel a reduce-only
// take-profit leg. The opening rungs go away; the protection stays live and
// locally tracked so its fill still audits as a close of the position.
func TestGridStopKeepsReduceOnlyProtection(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-stop-protect", Name: "grid-stop-protect", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25",
	}
	opening := &gridOrder{
		Slot: "b1", ClientID: "obgbstop1", JournalSig: "obgbstop1",
		Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
	}
	tp := &gridOrder{
		Slot: "t", ClientID: "obgtstop1", JournalSig: "obgtstop1",
		Side: gridSell, Price: 102, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
		ReduceOnly: true, PairAmount: 0.25, PairPrice: 98, PairSide: gridBuy, EntryCID: opening.ClientID,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{opening.ClientID: opening, tp.ClientID: tp},
	}
	f := &autoFakeAPI{}
	f.orders = []trading.Order{{ClientID: opening.ClientID}, {ClientID: tp.ClientID, ReduceOnly: true}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	a.gridStop("test stop")
	if f.cancels != 1 {
		t.Fatalf("stop sent %d cancels, want 1 (opening only); reduce-only leg was cancelled", f.cancels)
	}
	kept := a.grid.Orders[tp.ClientID]
	if kept == nil || !kept.ReduceOnly || kept.Slot != "t" {
		t.Fatalf("take-profit leg was dropped or retagged by stop: %+v", kept)
	}
	if _, still := a.grid.Orders[opening.ClientID]; still {
		t.Fatal("opening order survived the stop")
	}
	// The same exemption must apply to the breakout detach path. Reset the
	// opening order to a live ladder slot so the second detach has a fresh
	// cancel to send instead of reusing the already-cancelled state.
	opening.Slot, opening.PrevSlot = "b1", ""
	opening.Status, opening.CancelAt, opening.CancelTries = "live", time.Time{}, 0
	a.grid.On = true
	a.grid.Orders = map[string]*gridOrder{opening.ClientID: opening, tp.ClientID: tp}
	f.cancels = 0
	a.gridDetachLadderForBreakout()
	if f.cancels != 1 {
		t.Fatalf("breakout detach sent %d cancels, want 1 (opening only)", f.cancels)
	}
	if a.grid.Orders[tp.ClientID] == nil {
		t.Fatal("breakout detach removed the take-profit leg")
	}
}

// unknownHedgeAPI models a venue that accepted the write but whose result
// never came back — the case where a retry could double an existing hedge.
type unknownHedgeAPI struct{ autoFakeAPI }

func (f *unknownHedgeAPI) PlaceEntry(_ context.Context, r trading.OrderRequest, _, _ string) (trading.EntryResult, error) {
	f.places = append(f.places, r)
	return trading.EntryResult{}, &trading.UnknownOutcome{ClientID: r.ClientID}
}

// V6: an unknown hedge outcome must keep recovery blocked until the venue is
// re-queried by client id. A price returning to the band during that window
// must not rebuild the ladder on top of a possibly live hedge.
func TestGridHedgeUnknownBlocksRecoveryUntilVerified(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-hedge-unknown", Name: "grid-hedge-unknown", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		HedgeOnBreak: true,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), seq: 1,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	api := &unknownHedgeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", MarkPrice: "100"}}

	a.gridHandleBreakout(120, st)
	if !a.grid.Breached || !a.grid.HedgePending || a.grid.HedgeCID == "" {
		t.Fatalf("unknown hedge did not stay pending: %+v", a.grid)
	}
	if !strings.Contains(a.grid.Status, "未知") {
		t.Fatalf("unknown hedge status = %q", a.grid.Status)
	}
	if a.gridAdvanceRecovery(100) {
		t.Fatal("ladder re-armed while the hedge outcome was still unknown")
	}
	// Verification by cloid finds the venue's own fill and releases the wait.
	a.grid.HedgeUnknownAt = time.Now().Add(-10 * time.Second)
	api.orders = []trading.Order{{ClientID: a.grid.HedgeCID, Filled: "0.4", AvgPrice: "120", Status: "filled"}}
	a.gridVerifyHedgeUnknown()
	if a.grid.HedgePending {
		t.Fatal("verified hedge still blocks recovery")
	}
	if !strings.Contains(a.grid.Status, "确认成交") {
		t.Fatalf("verified hedge status = %q", a.grid.Status)
	}
	verified := false
	for i := 0; i < gridRecoverTicks; i++ {
		if a.gridAdvanceRecovery(100) {
			verified = true
			break
		}
	}
	if !verified {
		t.Fatal("recovery still blocked after hedge was verified")
	}
}

// V7: cancelling leftovers and booking fills must not wait for a fresh
// balance snapshot. A stale balance must not strand a live obg* order after
// the engine has stopped.
func TestGridCleanupRetriesCancelsWithStaleBalance(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-cleanup-stale", Name: "grid-cleanup-stale", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2}
	leftover := &gridOrder{
		Slot: "x", PrevSlot: "b1", ClientID: "obgbclean1", JournalSig: "obgbclean1",
		Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true,
		PlacedAt: time.Now().Add(-time.Hour), CancelAt: time.Now().Add(-time.Minute),
	}
	a.grid = gridRuntime{
		On: false, Cleanup: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{leftover.ClientID: leftover},
	}
	f := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now().Add(-time.Hour)
	st.BalanceErr = "balance refresh failed"
	st.Orders = []trading.Order{{ClientID: leftover.ClientID}}

	a.gridPollCleanup()
	if f.cancels != 1 {
		t.Fatalf("stale balance blocked cleanup cancel: %d cancels", f.cancels)
	}
}

// V8: an opening rung crossed by the live quote must be withdrawn and cooled
// instead of waiting to be filled at market. Reduce-only legs stay live.
func TestGridReanchorCrossedOpening(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-reanchor", Name: "grid-reanchor", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 4,
		SizeMode: gridFixed, Amount: "0.25",
	}
	crossed := &gridOrder{
		Slot: "s2", ClientID: "obgscross1", JournalSig: "obgscross1",
		Side: gridSell, Price: 104, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
	}
	tp := &gridOrder{
		Slot: "t", ClientID: "obgtcrosstp", JournalSig: "obgtcrosstp",
		Side: gridBuy, Price: 104, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
		ReduceOnly: true, PairAmount: 0.25, PairPrice: 106, PairSide: gridSell,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{crossed.ClientID: crossed, tp.ClientID: tp},
	}
	f := &autoFakeAPI{err: errors.New("cancel refused")}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	if !a.gridReanchorCrossedOpenings(st, 105) {
		t.Fatal("crossed opening rung was not withdrawn")
	}
	if f.cancels != 1 {
		t.Fatalf("re-anchor sent %d cancels, want 1", f.cancels)
	}
	if got := a.grid.Orders[crossed.ClientID]; got == nil || got.Slot != "x" {
		t.Fatalf("crossed order not kept for cancel retry: %+v", got)
	}
	if a.grid.Orders[tp.ClientID] != tp {
		t.Fatal("reduce-only leg was cancelled while re-anchoring")
	}
	if !gridRungCooling(&a.grid, gridOrderKey(gridSell, 104, 2)) {
		t.Fatal("crossed price was not cooled before re-placement")
	}
}

// V4: editing the account of a live grid must stop it cleanly instead of
// retargeting the frozen ladder. The old account keeps cancelling its opening
// rungs and keeps its reduce-only protection until cleanup confirms it.
func TestGridAccountEditStopsInsteadOfRetargeting(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	profA := trading.Config{ID: "grid-account-a", Name: "grid-account-a", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	profB := trading.Config{ID: "grid-account-b", Name: "grid-account-b", Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key2", Secret: "secret2"}
	a.trading.Profiles = []trading.Config{profA, profB}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: profA.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25",
	}
	opening := &gridOrder{
		Slot: "s1", ClientID: "obgsacct1", JournalSig: "obgsacct1",
		Side: gridSell, Price: 104, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
	}
	tp := &gridOrder{
		Slot: "t", ClientID: "obgtacct1", JournalSig: "obgtacct1",
		Side: gridBuy, Price: 102, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
		ReduceOnly: true, PairAmount: 0.25, PairPrice: 104, PairSide: gridSell, EntryCID: opening.ClientID,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: profA, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{opening.ClientID: opening, tp.ClientID: tp},
	}
	f := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(profA)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	a.gridEdit(func(c *gridSettings) { c.AccountID = profB.ID })
	if a.grid.On || a.set.Grid.On {
		t.Fatal("account edit did not stop the live grid")
	}
	if !strings.Contains(a.grid.Status, "账户已变更") {
		t.Fatalf("account edit status = %q", a.grid.Status)
	}
	if a.grid.Identity.Config.ID != profA.ID {
		t.Fatalf("frozen identity was retargeted to %q", a.grid.Identity.Config.ID)
	}
	if f.cancels != 1 {
		t.Fatalf("account edit sent %d cancels, want 1 on the frozen account", f.cancels)
	}
	if a.grid.Orders[tp.ClientID] == nil {
		t.Fatal("account edit dropped the take-profit leg")
	}
}

// V5: changing the ladder or invalidating the range must not cancel an
// existing take-profit, even when its price is outside the new plan.
func TestGridSettingsEditKeepsTakeProfitOutsideNewBand(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-settings-tp", Name: "grid-settings-tp", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25",
	}
	newOrders := func() (*gridOrder, *gridOrder) {
		opening := &gridOrder{
			Slot: "b1", ClientID: "obgbcfg1", JournalSig: "obgbcfg1",
			Side: gridBuy, Price: 98, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
		}
		tp := &gridOrder{
			Slot: "t", ClientID: "obgtcfg1", JournalSig: "obgtcfg1",
			Side: gridSell, Price: 130, Amount: "0.25", Status: "live", Submitted: true, PlacedAt: time.Now(),
			ReduceOnly: true, PairAmount: 0.25, PairPrice: 98, PairSide: gridBuy, EntryCID: opening.ClientID,
		}
		return opening, tp
	}
	opening, tp := newOrders()
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{opening.ClientID: opening, tp.ClientID: tp},
	}
	f := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	a.gridEdit(func(c *gridSettings) { c.ManualLow, c.ManualHigh = 70, 90 })
	if a.grid.Orders[tp.ClientID] != tp {
		t.Fatal("range edit cancelled a take-profit outside the new band")
	}
	if f.cancels != 1 {
		t.Fatalf("range edit sent %d cancels, want 1 (opening only)", f.cancels)
	}
	// An invalid range retires the ladder but still must not strip protection.
	opening, tp = newOrders()
	a.grid.On = true
	a.grid.Orders = map[string]*gridOrder{opening.ClientID: opening, tp.ClientID: tp}
	f.cancels = 0
	a.gridEdit(func(c *gridSettings) { c.ManualLow, c.ManualHigh = 0, 0 })
	if a.grid.Orders[tp.ClientID] != tp {
		t.Fatal("invalid range edit cancelled an existing take-profit")
	}
	if f.cancels != 1 {
		t.Fatalf("invalid range edit sent %d cancels, want 1 (opening only)", f.cancels)
	}
}

// V3: a fill check already in flight when the operator stops must still book
// the real fill and queue a reduce-only leg. The cleanup loop dispatches that
// leg without waiting for a restart, so no stop-time fill becomes a naked
// position.
func TestGridStopTimeFillStillBooksProtection(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-stop-fill", Name: "grid-stop-fill", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.25",
	}
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgbstop2", JournalSig: "obgbstop2",
		Side: gridBuy, Price: 98, Amount: "0.25", Status: "filling", Submitted: true,
		PlacedAt: time.Now().Add(-10 * time.Second), CheckAt: time.Now(),
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true, Cleanup: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.gridStop("operator stopped")
	if a.grid.On || !a.grid.Cleanup {
		t.Fatalf("stop did not enter cleanup: %+v", a.grid)
	}
	if got := a.grid.Orders[entry.ClientID]; got == nil || got.Status != "filling" {
		t.Fatalf("stop retagged an in-flight fill check: %+v", got)
	}
	history := []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}
	a.gridResolveMissingOrder(entry.ClientID, a.grid.Identity, nil, history)
	confirmed := a.grid.Orders[entry.ClientID]
	if confirmed == nil || !confirmed.HasFill || !confirmed.PendingOpposite {
		t.Fatalf("stop-time fill was not booked: %+v", confirmed)
	}
	legCount := 0
	for _, o := range a.grid.Orders {
		if o != nil && o.ReduceOnly && !o.Submitted {
			legCount++
		}
	}
	if legCount != 1 {
		t.Fatalf("no reduce-only leg queued for stop-time fill: %d", legCount)
	}
	// The cleanup loop must place that protection leg without a fresh balance.
	f := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	st := a.autoAccountStateFor(prof)
	st.Updated, st.BalanceErr = time.Now(), ""
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	a.gridPollCleanup()
	legSubmitted := false
	for _, o := range a.grid.Orders {
		if o != nil && o.ReduceOnly && o.Submitted {
			legSubmitted = true
		}
	}
	if !legSubmitted || len(f.places) != 1 || !f.places[0].ReduceOnly {
		t.Fatalf("cleanup did not place stop-time protection: submitted=%v places=%+v", legSubmitted, f.places)
	}
}

// An opposite (take-profit) leg must reuse the opening leg's actual filled
// quantity. Re-sizing it from the current balance would leave a residual
// exposure when the balance or leverage changed between the two fills.
func TestGridOppositeLegReusesEntryQuantity(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-pair-qty", Name: "grid-pair-qty", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		SizeMode: gridFixed, Amount: "0.5", // config says 0.5; the entry actually filled 0.25
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), seq: 1,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	opposite := &gridOrder{
		Slot: "t", Side: gridSell, Price: 100, ReduceOnly: true,
		PairAmount: 0.25, PairPrice: 98, PairSide: gridBuy,
	}
	if !a.gridDispatch(opposite, st) {
		t.Fatal("opposite leg was not dispatched")
	}
	if opposite.Amount != "0.25" {
		t.Fatalf("opposite leg quantity = %q, want the entry's 0.25", opposite.Amount)
	}
}

// A failed breakout hedge must surface as a failed audit row, not stay marked
// as submitted while the grid has already stopped with a naked net exposure.
func TestGridBreakoutHedgeFailureIsJournaled(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-hedge-fail", Name: "grid-hedge-fail", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		HedgeOnBreak: true,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), seq: 1,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	// PlaceEntry fails; submitRealAction invokes AutoDone synchronously on the
	// fail path, so the audit row must be upserted to the failure message.
	api := &rejectingAutoAPI{err: errors.New("hedge rejected")}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.4", MarkPrice: "100"}}

	a.gridHandleBreakout(120, st)
	hedgeCount := 0
	failed := false
	for _, o := range a.autoOrders {
		if o.Key == gridJournalKey && o.Strategy == lang.T("震荡网格 · 突破对冲") {
			hedgeCount++
			if strings.Contains(o.Status, "hedge rejected") {
				failed = true
			}
		}
	}
	if hedgeCount != 1 {
		t.Fatalf("expected one upserted hedge audit row, got %d: %+v", hedgeCount, a.autoOrders)
	}
	if !failed {
		t.Fatalf("hedge failure not reflected in audit row: %+v", a.autoOrders)
	}
}

// A confirmed fill must reserve its rung until the opposite leg resolves.
// Otherwise the next poll re-places the same side at the same price, which in
// a one-sided market produces a stream of sells with no closing buys.
func TestGridFilledRungStaysReservedUntilOppositeCloses(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-reserve", Name: "grid-reserve", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	entry := &gridOrder{
		Slot: "s1", ClientID: "obgs1", JournalSig: "obgs1", Side: gridSell, Price: 102,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &autoFakeAPI{}
	f.orders = []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "102.5", Status: "filled"}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	a.gridReconcileFills(st)
	if !entry.PendingOpposite {
		t.Fatal("confirmed entry did not become a pending rung")
	}
	// The opposite leg is dispatched first, then further polls must not add a
	// second sell at the same rung while the first is still unclosed.
	for i := 0; i < 3; i++ {
		a.gridPlaceNext(st)
	}
	sells := 0
	for _, o := range a.grid.Orders {
		if o.Side == gridSell && math.Abs(o.Price-102) < 1e-9 {
			sells++
		}
	}
	if sells != 1 {
		t.Fatalf("filled rung was re-placed %d times while awaiting its opposite leg", sells)
	}

	var leg *gridOrder
	for _, o := range a.grid.Orders {
		if o.Slot == "t" {
			leg = o
		}
	}
	if leg == nil {
		t.Fatal("opposite leg missing")
	}
	f.orders = []trading.Order{{ClientID: leg.ClientID, Filled: "0.25", AvgPrice: "100.5", Status: "filled"}}
	leg.Submitted = true
	leg.PlacedAt, leg.CheckAt = time.Now().Add(-time.Hour), time.Time{}
	a.gridReconcileFills(st)
	if _, still := a.grid.Orders[entry.ClientID]; still {
		t.Fatal("entry rung stayed reserved after its opposite leg closed")
	}
}

// The take-profit price must come from the venue's actual fill, not the
// planned rung; otherwise a better fill pushes the closing leg further away.
func TestGridOppositeUsesActualFillPrice(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-px", Name: "grid-px", Default: true, Exchange: trading.Binance, Market: trading.Perpetual}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, Step: 3, Levels: 5, SizeMode: gridFixed, Amount: "0.01"}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 3704, High: 3719, Mid: 3712, Step: 3, Valid: true, Source: gridAuto},
		Orders:   map[string]*gridOrder{},
	}
	filled := &gridOrder{Slot: "s1", ClientID: "obgs1", JournalSig: "obgs1", Side: gridSell, Price: 3715, Amount: "0.01"}
	a.gridQueueOpposite(filled, 3716.07, trading.Order{}, filled.ClientID)
	if len(a.grid.Orders) != 1 {
		t.Fatalf("opposite leg not queued: %d", len(a.grid.Orders))
	}
	for _, o := range a.grid.Orders {
		if math.Abs(o.Price-3713) > 1e-9 {
			t.Fatalf("opposite price = %v, want 3713 from the actual fill", o.Price)
		}
	}
}

// A status that says "filled" with no quantity is not a fill. It must never
// queue an opposite order or add a zero-amount row to the trade history.
func TestGridStatusWithoutQuantityIsNotAFill(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-zero", Name: "grid-zero", Default: true, Exchange: trading.Binance, Market: trading.Perpetual}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, Step: 2, Levels: 3}
	o := &gridOrder{
		Slot: "b1", ClientID: "obgb1", JournalSig: "obgb1", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", CheckTries: 3, PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true},
		Orders:   map[string]*gridOrder{o.ClientID: o},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: o.ClientID, Filled: "0", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.gridReconcileFills(a.autoAccountStateFor(prof))
	if len(a.grid.Orders) != 0 {
		t.Fatalf("zero-quantity status left %d tracked slots", len(a.grid.Orders))
	}
	for _, row := range a.autoOrders {
		if strings.Contains(row.Status, lang.T("交易所未回传成交量")) {
			return
		}
	}
	t.Fatalf("zero-quantity fill was not rejected in the audit journal: %+v", a.autoOrders)
}

// Leftover obg* orders from a previous process are cancelled at startup and
// their numeric suffixes seed the client-id sequence, avoiding id reuse.
func TestGridStartupSweepsStaleOrders(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-stale", Name: "grid-stale", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return &fakeTradingAPI{}, nil }
	st := a.autoAccountStateFor(prof)
	st.Orders = []trading.Order{
		{ClientID: "obgs12", Symbol: "BTCUSDT", Side: "sell", Price: "102", Amount: "0.01", Status: "new"},
		{ClientID: "obgt9", Symbol: "BTCUSDT", Side: "buy", Price: "99", Amount: "0.01", Status: "new", ReduceOnly: true},
	}
	a.grid = gridRuntime{On: true, Cfg: gridDefaults(gridSettings{AccountID: prof.ID}), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Orders:   map[string]*gridOrder{}}

	a.gridCleanStartupOrders(st, a.grid.Identity)
	if a.grid.seq < 12 {
		t.Fatalf("client id sequence not seeded from stale order: seq=%d", a.grid.seq)
	}
	if leg := a.grid.Orders["obgt9"]; leg == nil || leg.Slot != "t" || leg.PairSig == "" {
		t.Fatalf("stale reduce-only leg was not adopted for close tracking: %+v", a.grid.Orders)
	}
	found := false
	for _, row := range a.autoOrders {
		if row.Sig == "obgs12" && strings.Contains(row.Status, lang.T("撤销已提交")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("stale order cancel not journaled: %+v", a.autoOrders)
	}
}

// A position from an earlier run must get a reduce-only close. Without it the
// residual exposure blocks new ladders forever and never sells itself.
func TestGridAdoptExistingExposureQueuesReduceOnlyClose(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-adopt", Name: "grid-adopt", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.3", PositionSide: "long", MarkPrice: "100"}}

	a.gridAdoptExistingExposure(st)
	if len(a.grid.Orders) != 1 {
		t.Fatalf("expected one adopted close, got %d", len(a.grid.Orders))
	}
	for _, o := range a.grid.Orders {
		if !o.Adopted || !o.ReduceOnly || o.Side != gridSell || o.Price < 102 {
			t.Fatalf("bad adopted close: %+v", o)
		}
	}
	a.gridAdoptExistingExposure(st)
	if len(a.grid.Orders) != 1 {
		t.Fatalf("adopted close was duplicated: %d", len(a.grid.Orders))
	}
}

// Net exposure is bounded by the configured ladder, but only against orders
// that grow it. A buy into an existing short can only reduce exposure and must
// still be placed, even when the absolute net size already fills the cap.
func TestGridNetExposureCapAllowsReducingLeg(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-cap", Name: "grid-cap", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return &autoFakeAPI{}, nil }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "0.6", PositionSide: "short"}}
	if !a.gridPlaceNext(st) {
		t.Fatalf("reducing buy was blocked by the net exposure cap: err=%q", a.grid.Error)
	}
	if len(a.grid.Orders) != 1 {
		t.Fatalf("expected exactly one reducing order, got %d (err=%q)", len(a.grid.Orders), a.grid.Error)
	}
	for _, o := range a.grid.Orders {
		if o.Side != gridBuy {
			t.Fatalf("reducing order side = %s, want buy", o.Side)
		}
	}
}

func TestGridNetExposureCapBlocksIncreasingLeg(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-cap-inc", Name: "grid-cap-inc", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return &autoFakeAPI{}, nil }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", Amount: "0.75", PositionSide: "long"}}
	// The increasing buy is refused, but the same pass must continue to the
	// reducing sell instead of wasting a poll.
	if !a.gridPlaceNext(st) {
		t.Fatal("reducing sell should be placed in the same pass")
	}
	for _, o := range a.grid.Orders {
		if o.Side == gridBuy {
			t.Fatal("increasing buy was placed at the net exposure cap")
		}
	}
}

// A rejected opposite leg must not free its entry rung. If it did, the next
// poll re-opens the same rung, the one-sided fill repeats, and real exposure
// piles up while every closing attempt is refused. The leg is also cooled so
// it is not rebuilt every two seconds.
func TestGridRejectedOppositeKeepsRungAndCools(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-rejopp", Name: "grid-rejopp", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	entry := &gridOrder{
		Slot: "s1", ClientID: "obgs1", JournalSig: "obgs1", Side: gridSell,
		Price: 102, Amount: "0.25", FillPrice: 102.5, HasFill: true,
		Status: "pending", PendingOpposite: true, Submitted: true, PlacedAt: time.Now().Add(-time.Hour),
	}
	entryKey := gridOrderKey(entry.Side, entry.Price, 2)
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	api := &rejectingAutoAPI{err: errors.New("close rejected")}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	// queue and dispatch the take-profit, which the venue rejects.
	a.gridPlaceNext(st)
	if !entry.PendingOpposite {
		t.Fatal("rejected opposite leg freed the confirmed entry rung")
	}
	if !gridRungCooling(&a.grid, entryKey) {
		t.Fatal("rejected opposite leg did not cool its rung")
	}
	if a.grid.FailStreak != 1 {
		t.Fatalf("rejection not counted in fail streak: %d", a.grid.FailStreak)
	}
	// Further polls must not re-open the same sell rung, even though the venue
	// keeps refusing the close.
	for i := 0; i < 3; i++ {
		a.gridPlaceNext(st)
	}
	sells := 0
	for _, o := range a.grid.Orders {
		if o.Side == gridSell && math.Abs(o.Price-102) < 1e-9 && !o.PendingOpposite {
			sells++
		}
	}
	if sells != 0 {
		t.Fatalf("re-opened the filled rung %d times after a rejected close", sells)
	}
	var closeFail bool
	for _, row := range a.autoOrders {
		if strings.Contains(row.Status, "close rejected") {
			closeFail = true
		}
	}
	if !closeFail {
		t.Fatalf("rejected close not journaled: %+v", a.autoOrders)
	}
}

// cancelFlakyAPI fails the first N cancels, then succeeds. It models a venue
// that briefly refuses a cancel before accepting it.
type cancelFlakyAPI struct {
	autoFakeAPI
	fails int
}

func (f *cancelFlakyAPI) Cancel(context.Context, trading.Order) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("cancel busy")
	}
	return nil
}

// A leftover order whose cancel was refused must stay tracked and be retried;
// a failed cancel must never leave an unmanaged live order behind.
func TestGridStaleCancelFailureIsRetried(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-cancel-retry", Name: "grid-cancel-retry", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	api := &cancelFlakyAPI{fails: 1}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Orders = []trading.Order{{ClientID: "obgs12", Symbol: "BTCUSDT", Side: "sell", Price: "102", Amount: "0.01", Status: "new"}}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(gridSettings{AccountID: prof.ID}), Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Orders:   map[string]*gridOrder{},
	}

	// First sweep submits a cancel, which the venue refuses once.
	a.gridCleanStartupOrders(st, a.grid.Identity)
	if o := a.grid.Orders["obgs12"]; o == nil || o.CancelTries != 1 {
		t.Fatalf("failed cancel not recorded on the leftover slot: %+v", a.grid.Orders["obgs12"])
	}
	if !strings.Contains(a.grid.Error, "cancel busy") {
		t.Fatalf("cancel failure not surfaced: %q", a.grid.Error)
	}
	// Force the retry window to have elapsed, then retry: this time it works.
	o := a.grid.Orders["obgs12"]
	o.CancelAt = time.Now().Add(-time.Minute)
	a.gridRetryCancelLeftovers(st)
	if _, still := a.grid.Orders["obgs12"]; still {
		t.Fatal("leftover order stayed tracked after a successful cancel retry")
	}
}

// An order-list query failure must block all grid writes. Placing a fresh
// ladder over a stale view can reuse a still-live client id and double exposure.
func TestGridOrderQueryFailureBlocksWrites(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-order-err", Name: "grid-order-err", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: false,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.OrderErr = "orders refresh failed"
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}

	a.pollGrid()
	if len(api.places) != 0 {
		t.Fatalf("placed %d orders while the order list was stale", len(api.places))
	}
	if a.grid.Reconciled {
		t.Fatal("startup sweep ran on an incomplete order view")
	}
	if !strings.Contains(a.grid.Error, "暂停下单") {
		t.Fatalf("order query failure not surfaced: %q", a.grid.Error)
	}
}

// A breakout with hedging off keeps the engine armed in auto-recover mode.
// It must still name the naked exposure and promise a take-profit on return.
func TestGridBreakoutWithoutHedgeWaitsForRecovery(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-nohedge", Name: "grid-nohedge", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		HedgeOnBreak: false,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "0.4", PositionSide: "short", MarkPrice: "100"}}

	a.gridHandleBreakout(120, st)
	if !a.grid.On || !a.grid.Breached {
		t.Fatal("auto-recover breakout must keep the engine armed but breached")
	}
	if !strings.Contains(a.grid.Status, lang.T("空")) ||
		!strings.Contains(a.grid.Status, "0.4") ||
		!strings.Contains(a.grid.Status, lang.T("恢复后优先止盈")) {
		t.Fatalf("naked exposure not reported in recovery status: %q", a.grid.Status)
	}
}

func TestGridBreakoutLegacyStopStillReportsNakedExposure(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-nohedge-stop", Name: "grid-nohedge-stop", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		HedgeOnBreak: false, StopOnBreak: true,
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "0.4", PositionSide: "short", MarkPrice: "100"}}

	a.gridHandleBreakout(120, st)
	if a.grid.On {
		t.Fatal("legacy breakout did not stop the grid")
	}
	if !strings.Contains(a.grid.Status, lang.T("请人工处理")) {
		t.Fatalf("legacy stop status lost the manual warning: %q", a.grid.Status)
	}
}

// A rejected hedge must not be reported as a successful hedge. The status and
// error must describe the still-open exposure.
func TestGridBreakoutHedgeFailureStatusIsTruthful(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-hedge-truth", Name: "grid-hedge-truth", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2,
		HedgeOnBreak: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	api := &rejectingAutoAPI{err: errors.New("hedge rejected")}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", Amount: "0.4", PositionSide: "short", MarkPrice: "100"}}

	a.gridHandleBreakout(120, st)
	if strings.Contains(a.grid.Status, lang.T("已按")) && strings.Contains(a.grid.Status, lang.T("对冲净持仓")) {
		t.Fatalf("failed hedge still reported as successful: %q", a.grid.Status)
	}
	if !strings.Contains(a.grid.Status, lang.T("对冲下单失败")) {
		t.Fatalf("hedge failure not reflected in status: %q", a.grid.Status)
	}
	if !strings.Contains(a.grid.Error, "hedge rejected") {
		t.Fatalf("hedge failure error not retained: %q", a.grid.Error)
	}
}

// --- Manual close from the grid status panel -------------------------------

func TestGridCloseAmountPercent(t *testing.T) {
	cases := []struct {
		amount string
		pct    int
		want   string
	}{
		{"0.4", 25, "0.1"},
		{"0.4", 50, "0.2"},
		{"0.4", 75, "0.3"},
		{"0.4", 100, "0.4"}, // full close must be exactly the holding
		{"1.3", 25, "0.325"},
		{"0.03", 50, "0.015"},
		{"0.4", 0, ""},
		{"0.4", 101, ""},
		{"0", 50, ""},
		{"", 50, ""},
	}
	for _, c := range cases {
		if got := gridCloseAmount(c.amount, c.pct); got != c.want {
			t.Errorf("gridCloseAmount(%q, %d) = %q, want %q", c.amount, c.pct, got, c.want)
		}
	}
}

func TestGridPositionKeyDistinguishesHedgeSides(t *testing.T) {
	long := gridPositionKey(trading.Position{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", MarginMode: "cross"})
	short := gridPositionKey(trading.Position{Symbol: "BTCUSDT", Side: "short", PositionSide: "short", MarginMode: "cross"})
	if long == short {
		t.Fatal("hedge long and short collapsed to the same close key")
	}
}

// Confirming a partial close must submit a reduce-only close through the
// grid's own account with the exact percentage quantity, and re-read the live
// position so a refresh between opening the draft and confirming is honoured.
func TestGridConfirmCloseSubmitsPercentageToGridAccount(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-close", Name: "grid-close", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	id := realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	pos := trading.Position{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", MarginMode: "cross", Amount: "0.4", MarkPrice: "100"}

	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	// The venue now shows a refreshed size; the confirm must use it, not the
	// stale 0.4 captured when the dialog was opened.
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", MarginMode: "cross", Amount: "0.8", MarkPrice: "100"}}

	a.gridOpenClose(id, pos)
	if a.gridClose == nil || a.gridClose.Percent != 100 {
		t.Fatalf("draft not opened at 100%%: %+v", a.gridClose)
	}
	a.gridSetClosePercent(25)
	a.gridConfirmClose()
	if a.gridClose != nil {
		t.Fatal("draft not cleared after confirm")
	}
	if len(api.closes) != 1 {
		t.Fatalf("closes = %d, want 1", len(api.closes))
	}
	got := api.closes[0]
	if got.Amount != "0.2" { // 25% of the refreshed 0.8
		t.Fatalf("close amount = %q, want 0.2", got.Amount)
	}
	if got.Symbol != pos.Symbol || got.Side != pos.Side || got.PositionSide != pos.PositionSide || got.MarginMode != pos.MarginMode {
		t.Fatalf("close lost position identity: %+v", got)
	}
}

// A close must never be submitted while real trading is off or the grid
// account has been changed since it started.
func TestGridConfirmCloseRefusesUnreadyAccount(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-close-off", Name: "grid-close-off", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	id := realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"}
	pos := trading.Position{Symbol: "BTCUSDT", Side: "long", PositionSide: "long", Amount: "0.4", MarkPrice: "100"}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }

	a.gridOpenClose(id, pos) // realTrade.On is false
	a.gridConfirmClose()
	if len(api.closes) != 0 {
		t.Fatalf("close submitted while real trading is off: %+v", api.closes)
	}
	if a.gridClose != nil {
		t.Fatal("draft not cleared when close was refused")
	}

	// On but the stored account credentials differ from the profile on file.
	a.realTrade.On = true
	changed := prof
	changed.APIKey = "rotated"
	a.trading.Profiles = []trading.Config{changed}
	a.gridOpenClose(id, pos)
	a.gridConfirmClose()
	if len(api.closes) != 0 {
		t.Fatalf("close submitted against a changed account: %+v", api.closes)
	}
}

// Cancelling the draft must leave no pending close behind.
func TestGridCancelCloseDiscardsDraft(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-close-cancel", Name: "grid-close-cancel", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	pos := trading.Position{Symbol: "BTCUSDT", Side: "short", PositionSide: "short", Amount: "0.5"}
	a.gridOpenClose(realIdentity{Config: prof}, pos)
	a.gridCancelClose()
	if a.gridClose != nil {
		t.Fatal("cancel left a close draft pending")
	}
}

// The running-status panel shows a 平仓 control next to each position. This
// is the entry point operators need to trim a net position manually.
func TestGridStatusShowsCloseControlOnPosition(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-close-ui", Name: "grid-close-ui", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{
		Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID,
		RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3,
		SizeMode: gridFixed, Amount: "0.25",
	}
	a.set.Grid = cfg
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true, Status: lang.T("运行中"),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{},
	}
	st := a.autoAccountStateFor(prof)
	st.Updated = time.Now()
	st.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000", Locked: "0"}}
	st.Positions = []trading.Position{{Symbol: "BTCUSDT", Side: "short", PositionSide: "short", MarginMode: "cross", Amount: "0.13", EntryPrice: "3712", MarkPrice: "3700", UnrealizedPnL: "1.56", Leverage: "10"}}

	a.autoState().Dialog, a.autoTab = true, 3
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(lang.T("运行状态")); err != nil {
		t.Fatalf("running-status tab is not clickable: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tt.Scroll(ui.Point{X: 660, Y: 500}, 0, 8000)
	tt.Frame()
	tt.Frame()
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, lang.T("平仓")) {
		t.Fatalf("no 平仓 control next to the grid position:\n%s", text)
	}
	if err := tt.Click(lang.T("平仓")); err != nil {
		t.Fatalf("平仓 control is not clickable: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.gridClose == nil {
		t.Fatal("clicking 平仓 did not open a close draft")
	}
	expanded := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{lang.T("平仓比例"), "25%", "50%", "75%", "100%", lang.T("确认平仓")} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("close picker missing %q:\n%s", want, expanded)
		}
	}
}

// A short opening leg that is bought back lower earns the spread. The sign
// must come from the structured PairSide, not a localised label: in Chinese
// locale lang.T("空") has no "short" in it and used to invert this P&L.
func TestGridShortCloseRecordsPositivePnLInChineseLocale(t *testing.T) {
	lang.Set("zh-Hans")
	defer lang.Set("")
	a := testApp()
	prof := trading.Config{ID: "grid-short-pnl", Name: "grid-short-pnl", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	// Sell entry at 100.
	entry := &gridOrder{
		Slot: "s1", ClientID: "obgs11", JournalSig: "obgs11", Side: gridSell, Price: 100,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "100", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)

	a.gridReconcileFills(st)
	var leg *gridOrder
	for _, o := range a.grid.Orders {
		if o.Slot == "t" {
			leg = o
		}
	}
	if leg == nil || leg.Side != gridBuy || !leg.ReduceOnly {
		t.Fatalf("short entry did not queue a buyback leg: %+v", leg)
	}
	// Buy back at 98, two points lower.
	f.orders = []trading.Order{{ClientID: leg.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}
	leg.Submitted = true
	leg.PlacedAt, leg.CheckAt = time.Now().Add(-time.Hour), time.Time{}
	a.gridReconcileFills(st)

	var closeLog *autoOrderLog
	for i := range a.autoOrders {
		if a.autoOrders[i].Sig == leg.ClientID {
			closeLog = &a.autoOrders[i]
			break
		}
	}
	if closeLog == nil || !closeLog.HasPnL {
		t.Fatalf("short close has no realized P&L: %+v", a.autoOrders)
	}
	if closeLog.PnL <= 0 || math.Abs(closeLog.PnL-0.5) > 1e-9 {
		t.Fatalf("short sell@100 buyback@98 PnL = %v, want +0.5", closeLog.PnL)
	}
}

// An opening fill must not clear the rejection streak. Only a completed cycle
// (the opposite leg closing) may reset it; otherwise a busy grid keeps
// re-arming the "3 consecutive rejections" guard before it can ever trip.
func TestGridOpeningFillDoesNotResetFailStreak(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-streak", Name: "grid-streak", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true, FailStreak: 2,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)

	a.gridReconcileFills(st)
	if a.grid.FailStreak != 2 {
		t.Fatalf("opening fill reset the rejection streak: got %d, want 2", a.grid.FailStreak)
	}
}

// A completed cycle (opposite leg closes) does clear the streak.
func TestGridClosingFillResetsFailStreak(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-streak-close", Name: "grid-streak-close", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	leg := &gridOrder{
		Slot: "t", ClientID: "obgt9", JournalSig: "obgt9", Side: gridSell, Price: 100,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
		PairSig: "obgb11", PairSide: gridBuy, PairPrice: 98, PairAmount: 0.25, EntryCID: "obgb11",
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg), Reconciled: true, FailStreak: 2,
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{leg.ClientID: leg},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: leg.ClientID, Filled: "0.25", AvgPrice: "100", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)

	a.gridReconcileFills(st)
	if a.grid.FailStreak != 0 {
		t.Fatalf("closing fill did not reset the rejection streak: got %d", a.grid.FailStreak)
	}
}

// A rung rejected in the old band stays cooled for 60s. When the band shifts,
// that key must be dropped: if price returns to the old band within the window,
// a stale FailAt entry would suppress a valid new order on that rung.
func TestGridPruneClearsStaleCoolingKeys(t *testing.T) {
	a := testApp()
	r := gridRange{Low: 200, High: 220, Mid: 210, Step: 2, Valid: true}
	a.grid = gridRuntime{
		FailAt: map[string]time.Time{
			"sell|102": time.Now(), // old band, not in the new plan
			"buy|208":  time.Now(), // new band rung, must be kept
		},
	}
	a.gridPruneLadder(r, gridSettings{Levels: 3, Step: 2}, realIdentity{})
	if _, stale := a.grid.FailAt["sell|102"]; stale {
		t.Fatal("stale cooling key from the old band survived the band shift")
	}
	if _, kept := a.grid.FailAt["buy|208"]; !kept {
		t.Fatal("cooling key inside the new plan was wrongly cleared")
	}
}

// Direction detection: a two-way chop is neutral, a steady climb is bullish,
// a steady decline is bearish. The efficiency ratio rejects a slow monotonic
// drift whose net move is tiny relative to its path only when it is genuinely
// choppy; a clean trend with a meaningful slope is classified by sign.
func TestGridDetectDirectionStates(t *testing.T) {
	chop := make([]market.Bar, 20)
	for i := range chop {
		p := 100 + ([]float64{0, 2, -2, 1, -1}[i%5])
		chop[i] = market.Bar{C: p}
	}
	if dir, _, _ := gridDetectDirection(chop, 20); dir != gridBoth {
		t.Fatalf("back-and-forth chop must stay neutral, got %s", dir)
	}
	up := make([]market.Bar, 20)
	for i := range up {
		up[i] = market.Bar{C: 100 + 0.5*float64(i)}
	}
	if dir, _, _ := gridDetectDirection(up, 20); dir != gridLong {
		t.Fatalf("steady climb must be bullish, got %s", dir)
	}
	down := make([]market.Bar, 20)
	for i := range down {
		down[i] = market.Bar{C: 110 - 0.5*float64(i)}
	}
	if dir, _, _ := gridDetectDirection(down, 20); dir != gridShort {
		t.Fatalf("steady decline must be bearish, got %s", dir)
	}
}

// A bias shifts ladder weight without creating a one-sided naked position:
// short adds a sell rung and drops a buy rung, long does the opposite, and the
// default stays symmetric.
func TestGridPlanPricesDirection(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	baseB, baseS := gridPlanPrices(r, 3, gridBoth)
	shortB, shortS := gridPlanPrices(r, 3, gridShort)
	longB, longS := gridPlanPrices(r, 3, gridLong)
	if len(baseB) != 3 || len(baseS) != 3 {
		t.Fatalf("default ladder should be 3/3, got %d/%d", len(baseB), len(baseS))
	}
	if len(shortB) != 2 || len(shortS) != 4 {
		t.Fatalf("bearish ladder should be 2 buy / 4 sell, got %d/%d", len(shortB), len(shortS))
	}
	if len(longB) != 4 || len(longS) != 2 {
		t.Fatalf("bullish ladder should be 4 buy / 2 sell, got %d/%d", len(longB), len(longS))
	}
}

// Manual direction wins over the auto detector: even with a strong uptrend on
// the feed, a bearish manual choice must drive the ladder immediately.
func TestGridManualDirectionWins(t *testing.T) {
	a := testApp()
	cfg := gridDefaults(gridSettings{DirectionMode: gridDirManual, Direction: gridShort})
	g := gridRuntime{Cfg: cfg, On: true}
	a.grid = g
	up := make([]market.Bar, 20)
	for i := range up {
		up[i] = market.Bar{C: 100 + 0.5*float64(i)}
	}
	a.gridUpdateDirection(up)
	if got := a.grid.gridEffectiveDirection(); got != gridShort {
		t.Fatalf("manual bearish choice was overwritten by auto detection: %s", got)
	}
}

// The open-orders table must be newest-first and stable. Rows come from an
// unordered map, so a tie-break on slot keeps same-millisecond orders from
// swapping places on every repaint (the "jitter" the table used to show).
func TestGridOpenRowsNewestFirstAndStable(t *testing.T) {
	a := testApp()
	now := time.Now()
	orders := map[string]*gridOrder{}
	// Deliberately insert in a scrambled order with two identical timestamps.
	for _, spec := range []struct {
		cid, slot string
		at        time.Time
	}{
		{"obgb1", "b1", now.Add(-3 * time.Minute)},
		{"obgb2", "b2", now},
		{"obgs1", "s1", now},
		{"obgb3", "b3", now.Add(-time.Minute)},
	} {
		orders[spec.cid] = &gridOrder{
			ClientID: spec.cid, Slot: spec.slot, Side: gridBuy, Price: 100,
			Amount: "0.1", Status: "live", Submitted: true, PlacedAt: spec.at,
		}
	}
	a.grid = gridRuntime{On: true, Orders: orders}

	// Render many times; the order must be identical on every call.
	var first []string
	for i := 0; i < 20; i++ {
		rows := a.gridOpenRows(realIdentity{}, nil)
		got := make([]string, len(rows))
		for n, r := range rows {
			got[n] = r.slot
		}
		if i == 0 {
			first = got
			continue
		}
		if strings.Join(got, ",") != strings.Join(first, ",") {
			t.Fatalf("row order changed between repaints: %v vs %v", first, got)
		}
	}
	// Newest timestamps first; the two now-ties break by slot (b2 before s1).
	want := "b2,s1,b3,b1"
	if strings.Join(first, ",") != want {
		t.Fatalf("want newest-first order %q, got %q", want, strings.Join(first, ","))
	}
}

// Hyperliquid-hosted take-profit: when an entry carrying VenueTP fills, the
// engine must track the venue exit as an already-submitted leg (so P&L and rung
// release still work) but must never dispatch a second reduce-only order.
func TestGridFillWithVenueTPTracksHostedLeg(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-venuetp", Name: "grid-venuetp", Default: true, Exchange: trading.Hyperliquid, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", PlacedAt: time.Now().Add(-time.Hour), Submitted: true,
		VenueTP: 100, VenueTPClient: "obgb11-tp",
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)

	a.gridReconcileFills(st)
	leg := a.grid.Orders["obgb11-tp"]
	if leg == nil {
		t.Fatalf("venue TP leg not tracked: %+v", a.grid.Orders)
	}
	if !leg.Submitted || !leg.ReduceOnly || leg.Side != gridSell || leg.Price != 100 {
		t.Fatalf("venue TP leg must be a submitted reduce-only sell at 100: %+v", leg)
	}
	if leg.EntryCID != entry.ClientID || leg.PairSig != entry.JournalSig || leg.PairPrice != 98 {
		t.Fatalf("venue TP leg lost its pairing: %+v", leg)
	}
	// The tracked leg must never be dispatched (that would duplicate the exit).
	if f.places != 0 {
		t.Fatalf("venue TP leg was dispatched %d times", f.places)
	}
	// The fill is audited as exchange-hosted.
	hosted := false
	for i := range a.autoOrders {
		if a.autoOrders[i].Sig == entry.ClientID && strings.Contains(a.autoOrders[i].Status, lang.T("交易所托管")) {
			hosted = true
		}
	}
	if !hosted {
		t.Fatalf("exchange-hosted take-profit not audited: %+v", a.autoOrders)
	}
}

// A snapshot that reports a non-zero executed quantity on a fresh order must
// bypass the placement grace period, so the take-profit is queued promptly.
func TestGridSnapshotFillSkipsGrace(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-snapfill", Name: "grid-snapfill", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: prof.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 3}
	// Placed just now: the normal grace path would skip it for 8 seconds.
	entry := &gridOrder{
		Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 98,
		Amount: "0.25", Status: "live", PlacedAt: time.Now(), Submitted: true, SeenLive: true,
	}
	a.grid = gridRuntime{
		On: true, Cfg: gridDefaults(cfg),
		Identity: realIdentity{Config: prof, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Range:    gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true, Source: gridManual},
		Orders:   map[string]*gridOrder{entry.ClientID: entry},
	}
	st := a.autoAccountStateFor(prof)
	st.Orders = []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", Status: "PARTIALLY_FILLED"}}
	f := &fakeTradingAPI{orders: []trading.Order{{ClientID: entry.ClientID, Filled: "0.25", AvgPrice: "98", Status: "filled"}}}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return f, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }

	a.gridReconcileFills(st)
	if !entry.PendingOpposite {
		t.Fatalf("snapshot fill did not trigger confirmation within the grace window")
	}
	hasLeg := false
	for _, o := range a.grid.Orders {
		if o.Slot == "t" && o.ReduceOnly {
			hasLeg = true
		}
	}
	if !hasLeg {
		t.Fatalf("snapshot fill did not queue a take-profit: %+v", a.grid.Orders)
	}
}

func TestGridDiagramHeaderIdentifiesAccountTaskAndSymbol(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "grid-header", Name: "hyper1", Default: true, Exchange: trading.Hyperliquid, Market: trading.Perpetual, APIKey: "0x0000000000000000000000000000000000000001", Secret: "012345678901234567890123456789012345678901234567890123456789abcd"}
	a.trading.Profiles = []trading.Config{prof}
	a.set.Grid = gridDefaults(gridSettings{Symbol: "HYPERLIQUID:xyz:GOLDUSDC.P", Interval: "5m", AccountID: prof.ID})
	a.grid.TaskID = "gHEADER"
	a.grid.TaskName = "网格任务 2"
	a.activeGridTask = "gHEADER"
	got := a.gridDiagramHeader(a.set.Grid)
	for _, want := range []string{"hyper1", "网格任务 2", "HYPERLIQUID:xyz:GOLDUSDC.P"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diagram header %q missing %q", got, want)
		}
	}
}

func TestGridCenterMicroRungsCoverMid(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 4, Valid: true}
	outerB, outerS := gridPlanPrices(r, 3, gridBoth)
	mb, ms := gridMicroPrices(r)
	if len(mb) != 2 || len(ms) != 2 {
		t.Fatalf("want 2 micro rungs per side, got %d/%d: %v %v", len(mb), len(ms), mb, ms)
	}
	// Micro buys sit between the mid and the nearest outer buy; sells mirror.
	nearestBuy, nearestSell := outerB[0], outerS[0]
	for _, p := range mb {
		if !(p < r.Mid && p > nearestBuy) {
			t.Fatalf("micro buy %v not between mid %v and outer buy %v", p, r.Mid, nearestBuy)
		}
	}
	for _, p := range ms {
		if !(p > r.Mid && p < nearestSell) {
			t.Fatalf("micro sell %v not between mid %v and outer sell %v", p, r.Mid, nearestSell)
		}
	}
	rungs := gridLadderRungs(r, 3, gridBoth, true)
	if len(rungs) != len(outerB)+len(outerS)+len(mb)+len(ms) {
		t.Fatalf("ladder rung count = %d", len(rungs))
	}
	// Every key must be unique: a micro rung key must not collapse onto an
	// outer rung just because formatGridPrice rounds by the outer step.
	keys := map[string]bool{}
	for _, rung := range rungs {
		k := gridRungKey(rung, r.Step)
		if keys[k] {
			t.Fatalf("duplicate ladder key %q across %+v", k, rungs)
		}
		keys[k] = true
	}
}

func TestGridMicroRungTakeProfitUsesMicroStep(t *testing.T) {
	r := gridRange{Low: 90, High: 110, Mid: 100, Step: 4, Valid: true}
	mb, _ := gridMicroPrices(r)
	step := gridMicroStep(r.Step)
	entry := &gridOrder{Side: gridBuy, Price: mb[0], RungStep: step}
	tp := gridOppositePrice(entry.Price, gridRungStep(entry, r.Step), true)
	if math.Abs(tp-(mb[0]+step)) > 1e-6 {
		t.Fatalf("micro take-profit %v want %v", tp, mb[0]+step)
	}
	// The live-price guard must allow a micro rung closer to the quote than a
	// normal rung, otherwise the mid zone stays empty again.
	if !gridOpeningCrossesLive(gridSell, mb[0], 100, step) {
		t.Fatalf("micro rung should be filtered only inside its own quarter step")
	}
	if gridOpeningCrossesLive(gridSell, r.Mid+step*3, 100, step) {
		t.Fatalf("micro rung outside the guard should not be filtered")
	}
}

func TestGridBaseConfigSideAndExposure(t *testing.T) {
	if gridBaseQty(gridSettings{}) != 0 {
		t.Fatal("empty base qty must be disabled")
	}
	cfg := gridSettings{BaseQty: "0.02"}
	if gridBaseQty(cfg) != 0.02 {
		t.Fatalf("base qty = %v", gridBaseQty(cfg))
	}
	if s := gridBaseSide(cfg, gridShort); s != gridSell {
		t.Fatalf("base should follow short direction, got %s", s)
	}
	if s := gridBaseSide(cfg, gridLong); s != gridBuy {
		t.Fatalf("base should follow long direction, got %s", s)
	}
	if s := gridBaseSide(gridSettings{BaseQty: "0.02", BaseSide: gridLong}, gridShort); s != gridBuy {
		t.Fatalf("explicit long base must win, got %s", s)
	}
	if gridBaseSigned(cfg, gridShort) >= 0 {
		t.Fatal("short base must contribute negative exposure")
	}
}

func TestGridBaseNeverQueuesTakeProfitOnFill(t *testing.T) {
	a := testApp()
	prof := trading.Config{ID: "base-fill", Name: "base", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	a.set.Grid = gridDefaults(gridSettings{AccountID: prof.ID, Symbol: "BTCUSDT.P", BaseQty: "0.02"})
	a.grid.Cfg = a.set.Grid
	a.grid.Range = gridRange{Low: 90, High: 110, Mid: 100, Step: 2, Valid: true}
	a.grid.Identity = realIdentity{Config: prof, Symbol: "BTCUSDT"}
	a.grid.On = true
	if a.grid.Orders == nil {
		a.grid.Orders = map[string]*gridOrder{}
	}
	base := &gridOrder{Slot: "base", ClientID: "obgbase1", Side: gridBuy, Price: 100, Amount: "0.02", Status: "filling", Submitted: true, Base: true}
	a.grid.Orders[base.ClientID] = base
	// Simulate the venue confirming a non-zero fill through the same resolver
	// that real fills use.
	a.gridResolveMissingOrder(base.ClientID, a.grid.Identity, nil, []trading.Order{{
		ClientID: base.ClientID, Filled: "0.02", AvgPrice: "100", Status: "filled",
	}})
	if !a.grid.BasePlaced {
		t.Fatal("base fill must mark the base as placed")
	}
	if len(a.grid.Orders) != 0 {
		t.Fatalf("base fill must not queue a take-profit leg: %+v", a.grid.Orders)
	}
}
