package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"candle/lang"
	"candle/trading"
)

// The grid dialog exposes a task manager beside the settings and status tabs:
// the operator can add a task from the UI and jump to its own journal.
func TestGridTaskManagerUIAddsTask(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab, a.gridSubTab = 3, 2
	a.gridEnsureTasks()
	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"任务管理", "新建任务", "新建空白任务"} {
		if !tt.HasText(want) {
			t.Fatalf("task manager missing %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click(lang.T("新建任务")); err != nil {
		t.Fatalf("click new task: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(a.gridTaskOrder) != 2 {
		t.Fatalf("new task was not added: %v", a.gridTaskOrder)
	}
	a.gridSubTab = 3
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("任务记录") || !tt.HasText("全部任务") {
		t.Fatalf("task journal tab missing controls: %v", tt.Texts())
	}
}

// Client ids and journal keys are scoped per task, so two tasks on the same
// venue account can never overwrite each other's fills or sweep each other's
// protection legs. The legacy main task keeps the original wire format.
func TestGridTasksScopeClientIDsAndJournal(t *testing.T) {
	a := testApp()
	a.grid.TaskID = "gALPHA"
	if got := a.gridNewClientID("b1", 7); got != "obggALPHAXb1X000007" {
		t.Fatalf("task client id = %q", got)
	}
	if got := a.gridJournalKey(); got != gridJournalKey+"-gALPHA" {
		t.Fatalf("task journal key = %q", got)
	}
	a.grid.TaskID = gridMainTaskID
	if got := a.gridNewClientID("b1", 7); got != "obgb1X000007" {
		t.Fatalf("main client id changed: %q", got)
	}
	if got := a.gridJournalKey(); got != gridJournalKey {
		t.Fatalf("legacy journal key changed: %q", got)
	}
}

func TestGridTasksCreateSelectDelete(t *testing.T) {
	a := testApp()
	a.gridEnsureTasks()
	first := a.gridNewTaskID()
	if first == gridMainTaskID {
		t.Fatal("new task reused the legacy id")
	}
	a.set.Grid.Amount = "0.5"
	id := a.gridCreateTask(true)
	if a.activeGridTask != id || a.set.Grid.Amount != "0.5" {
		t.Fatalf("new task did not become active with copied settings: active=%q amount=%q", a.activeGridTask, a.set.Grid.Amount)
	}
	if len(a.gridTaskOrder) != 2 || len(a.set.GridTasks) != 2 {
		t.Fatalf("task not persisted: order=%v settings=%d", a.gridTaskOrder, len(a.set.GridTasks))
	}
	// An unstarted copy can be removed; the legacy task must always remain.
	if reason := a.gridDeleteTask(id); reason != "" {
		t.Fatalf("delete stopped task: %s", reason)
	}
	if len(a.gridTaskOrder) != 1 || a.activeGridTask != gridMainTaskID {
		t.Fatalf("delete left bad state: %v active=%q", a.gridTaskOrder, a.activeGridTask)
	}
	if reason := a.gridDeleteTask(gridMainTaskID); reason == "" {
		t.Fatal("last task was deleted")
	}
}

// One poll advances every task, and the two ladders submit through the same
// serialized write slot with distinct client ids.
func TestGridPollAdvancesEveryTask(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	cfg := a.grid.Cfg
	p2 := trading.Config{ID: "grid-task-second", Name: "grid-task-second", Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key2", Secret: "secret2"}
	a.trading.Profiles = append(a.trading.Profiles, p2)
	cfg2 := cfg
	cfg2.AccountID = p2.ID
	st2 := a.autoAccountStateFor(p2)
	st2.Updated = time.Now()
	st2.Balances = []trading.Balance{{Asset: "USDT", Total: "1000", Free: "1000"}}
	second := gridRuntime{
		TaskID: "gBETA", Cfg: cfg2, On: true, Reconciled: true,
		Identity: realIdentity{Config: p2, Symbol: "BTCUSDT", Chart: "BTCUSDT.P"},
		Orders:   map[string]*gridOrder{},
		Range:    a.grid.Range, feed: &backgroundFeed{},
		Status: lang.T("正在加载区间数据"),
	}
	a.grid.TaskID = gridMainTaskID
	a.gridTasks = map[string]*gridRuntime{gridMainTaskID: &a.grid, "gBETA": &second}
	a.gridTaskConfigs = map[string]gridSettings{gridMainTaskID: cfg, "gBETA": cfg2}
	a.gridTaskOrder = []string{gridMainTaskID, "gBETA"}
	a.activeGridTask = gridMainTaskID
	a.gridBound = &a.grid
	st.Updated = time.Now()
	a.pollGrid()
	if len(api.places) != 2 {
		t.Fatalf("poll placed %d orders, want one per task", len(api.places))
	}
	if api.places[0].ClientID == api.places[1].ClientID {
		t.Fatalf("two tasks reused one client id: %s", api.places[0].ClientID)
	}
	if !strings.HasPrefix(api.places[1].ClientID, "obggBETA") {
		t.Fatalf("second task id not scoped: %s", api.places[1].ClientID)
	}
}

// Stopping a background task must not clear the active task's persisted On
// flag: the settings panel mirrors only the selected task.
func TestGridStopBackgroundTaskKeepsActiveOnFlag(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	cfg := a.grid.Cfg
	cfg.On = true
	a.set.Grid = cfg
	a.gridTaskConfigs = map[string]gridSettings{gridMainTaskID: cfg, "gBETA": cfg}
	second := gridRuntime{TaskID: "gBETA", Cfg: cfg, On: true, Orders: map[string]*gridOrder{}}
	done := a.gridBind(&second)
	a.gridStop("测试停止")
	done()
	if !a.set.Grid.On {
		t.Fatal("background stop cleared the active task's On flag")
	}
	if !a.gridTaskConfigs[gridMainTaskID].On {
		t.Fatal("background stop cleared the active task config")
	}
	if a.gridTaskConfigs["gBETA"].On {
		t.Fatal("background task was not stopped")
	}
}

// The startup sweep must never cancel a sibling task's live order. Only ids
// carrying this task's prefix are unmanaged leftovers it may own.
func TestGridStartupSweepIgnoresSiblingTask(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	a.grid.TaskID = "gALPHA"
	a.grid.Reconciled = true
	st.Orders = []trading.Order{
		{ID: "sibling", ClientID: "obggBETAb11", Symbol: "BTCUSDT", Side: "buy", Amount: "0.25", Price: "98"},
		{ID: "own", ClientID: "obggALPHAb12", Symbol: "BTCUSDT", Side: "buy", Amount: "0.25", Price: "96"},
	}
	a.gridCleanStartupOrders(st, a.grid.Identity)
	if api.cancels != 1 {
		t.Fatalf("sweep cancels = %d, want only this task's leftover", api.cancels)
	}
	if a.grid.Orders["obggBETAb11"] != nil {
		t.Fatal("sibling task order was adopted by this task")
	}
}

// A task left running with a persisted manual stop must stay stopped, while a
// second task that was running is armed independently.
func TestGridTasksRestoreSuppressedTaskIndependently(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	p := trading.Config{ID: "grid-tasks-restore", Name: "grid-tasks-restore", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "k", Secret: "s"}
	a.trading.Profiles = []trading.Config{p}
	a.spawn = func(func()) {}
	cfg := gridSettings{Symbol: "BTCUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25", AutoStart: true}
	cfg.On, cfg.Suppressed = true, true
	a.set.Grid = cfg
	second := gridSettings{Symbol: "ETHUSDT.P", Interval: "1h", AccountID: p.ID, RangeMode: gridManual, ManualLow: 90, ManualHigh: 110, Step: 2, Levels: 2, SizeMode: gridFixed, Amount: "0.25"}
	second.On = true
	a.set.GridTasks = []gridTaskConfig{
		{ID: gridMainTaskID, Name: "stopped", Config: cfg},
		{ID: "gRUN", Name: "running", Config: second},
	}
	a.gridTasks, a.gridTaskConfigs, a.gridTaskOrder, a.activeGridTask = nil, nil, nil, ""
	a.armGridAfterRestore()
	if a.gridTaskConfigs[gridMainTaskID].On {
		t.Fatal("manually stopped task was re-armed at startup")
	}
	if rt := a.gridTasks["gRUN"]; rt == nil || !rt.On {
		t.Fatalf("second running task was not armed: %+v", rt)
	}
	if a.set.GridTasks[0].Config.On {
		t.Fatal("suppression was not persisted")
	}
	if a.set.GridTasks[1].Config.On != true {
		t.Fatal("second task's On flag was lost")
	}
}

// Starting a non-main task must preserve its task identity: otherwise its
// client ids and journal key silently fall back to the main task and collide.
func TestGridTaskStartPreservesTaskIdentity(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	a.spawn = func(func()) {}
	a.gridEnsureTasks()
	id := a.gridCreateTask(true)
	if id == gridMainTaskID {
		t.Fatal("new task id unexpectedly main")
	}
	if reason := a.gridStartTask(id); reason != "" {
		t.Fatalf("start task: %s", reason)
	}
	rt := a.gridTasks[id]
	if rt == nil || !rt.On {
		t.Fatalf("task runtime not running: %+v", rt)
	}
	if rt.TaskID != id || a.grid.TaskID != id {
		t.Fatalf("task identity lost after start: runtime=%q grid=%q want %q", rt.TaskID, a.grid.TaskID, id)
	}
	if got := a.gridNewClientID("b1", 3); !strings.HasPrefix(got, "obg"+id) {
		t.Fatalf("client id not scoped to started task: %q", got)
	}
	if got := a.gridJournalKey(); got != gridJournalKey+"-"+id {
		t.Fatalf("journal key not scoped to started task: %q", got)
	}
}

// The main task's startup sweep owns legacy obg* ids but must leave a sibling
// task's orders untouched; the sibling sweep likewise owns only its prefix.
func TestGridMainStartupSweepSkipsSiblingTask(t *testing.T) {
	a, _, st, api := gridAuditFixture()
	a.gridEnsureTasks()
	a.grid.TaskID = gridMainTaskID
	a.gridTaskOrder = append(a.gridTaskOrder, "gBETA")
	a.gridTasks["gBETA"] = &gridRuntime{TaskID: "gBETA", Orders: map[string]*gridOrder{}}
	st.Orders = []trading.Order{
		{ID: "sib", ClientID: "obggBETAb11", Symbol: "BTCUSDT", Side: "buy", Amount: "0.25", Price: "98"},
		{ID: "legacy", ClientID: "obgb12", Symbol: "BTCUSDT", Side: "buy", Amount: "0.25", Price: "96"},
	}
	a.gridCleanStartupOrders(st, a.grid.Identity)
	if api.cancels != 1 {
		t.Fatalf("main sweep cancels = %d, want only the legacy main leftover", api.cancels)
	}
	if a.grid.Orders["obggBETAb11"] != nil {
		t.Fatal("main sweep adopted a sibling task's order")
	}
}

// Stopping through the UI mutates the value copy in a.grid; the task map must
// receive that state or the next poll restores the stale running runtime.
func TestGridStopPersistsRuntimeIntoTaskMap(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	a.gridEnsureTasks()
	if a.grid.TaskID != gridMainTaskID {
		t.Fatalf("adopted main task id = %q", a.grid.TaskID)
	}
	a.gridManualStop()
	if a.grid.On {
		t.Fatal("grid still on after manual stop")
	}
	if rt := a.gridTasks[gridMainTaskID]; rt == nil || rt.On {
		t.Fatalf("task runtime was not updated by stop: %+v", rt)
	}
	a.gridTaskOrder = []string{gridMainTaskID}
	a.gridTasks[gridMainTaskID] = &a.grid
	a.pollGrid()
	if a.grid.On || a.gridTasks[gridMainTaskID].On {
		t.Fatal("stop was overwritten by the next poll")
	}
}

// Editing a non-main task must update its runtime, not just the persisted
// draft; otherwise the next poll keeps the old settings.
func TestGridEditUpdatesNonMainTaskRuntime(t *testing.T) {
	a, _, _, _ := gridAuditFixture()
	a.gridEnsureTasks()
	id := a.gridCreateTask(true)
	a.gridEdit(func(c *gridSettings) { c.Amount = "0.75" })
	if rt := a.gridTasks[id]; rt == nil || rt.Cfg.Amount != "0.75" {
		t.Fatalf("runtime amount = %v, want 0.75 (rt=%+v)", func() string {
			if rt != nil {
				return rt.Cfg.Amount
			}
			return ""
		}(), rt)
	}
	if a.gridTaskConfigs[id].Amount != "0.75" || a.set.Grid.Amount != "0.75" {
		t.Fatalf("persisted amount lost: map=%q draft=%q", a.gridTaskConfigs[id].Amount, a.set.Grid.Amount)
	}
}

// The task journal defaults to exchange-confirmed fills only and can switch
// to the full audit trail (submitted/cancelled rows included).
func TestGridTaskJournalDefaultsToFillsOnly(t *testing.T) {
	a := testApp()
	a.autoOrdersLoaded = true
	a.set.GridTasks = []gridTaskConfig{{ID: "gJ", Name: "journal-task", Config: a.set.Grid}}
	a.gridTasks, a.gridTaskOrder, a.gridTaskConfigs, a.activeGridTask = nil, nil, nil, ""
	a.grid, a.gridBound = gridRuntime{}, nil
	a.gridEnsureTasks()
	a.gridSelectTask("gJ")
	key := a.gridJournalKey()
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: "obggJb11", Time: "2026-12-15T10:00:00Z", Action: "买入", Price: 100, Amount: 1, Status: lang.T("已成交"), HasFill: true, FillPrice: 100},
		{Key: key, Sig: "obggJb12", Time: "2026-12-15T09:00:00Z", Action: "卖出", Price: 102, Amount: 1, Status: lang.T("已撤销")},
		{Key: gridJournalKey, Sig: "obgb13", Time: "2026-12-15T08:00:00Z", Action: "买入", Price: 99, Amount: 1, Status: lang.T("已成交"), HasFill: true, FillPrice: 99},
	}
	rows := a.gridTaskJournalRows()
	if len(rows) != 1 || rows[0].Sig != "obggJb11" {
		t.Fatalf("default journal rows = %+v, want only the task's confirmed fill", rows)
	}
	a.gridJournalShowAll = true
	rows = a.gridTaskJournalRows()
	if len(rows) != 2 {
		t.Fatalf("show-all journal rows = %d, want fill + cancelled", len(rows))
	}
	// A different task's rows never leak into this task's journal.
	if rows[0].Key != key || rows[1].Key != key {
		t.Fatalf("foreign task rows leaked: %+v", rows)
	}
}

// A task whose orders were all cancelled or rejected has no confirmed fills,
// but opening its journal must not land on a blank page. The full audit trail
// is shown automatically in that case.
func TestGridTaskJournalOpensFullAuditWhenNoFills(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab, a.gridSubTab = 3, 2
	a.autoOrdersLoaded = true
	a.set.GridTasks = []gridTaskConfig{{ID: "gNoFill", Name: "no-fill", Config: a.set.Grid}}
	a.gridTasks, a.gridTaskOrder, a.gridTaskConfigs, a.activeGridTask = nil, nil, nil, ""
	a.grid, a.gridBound = gridRuntime{}, nil
	a.gridEnsureTasks()
	a.gridSelectTask("gNoFill")
	key := a.gridJournalKey()
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: "obggNoFill1", Time: "2026-12-16T09:00:00Z", Action: "卖出", Price: 3692, Amount: 0.01, Status: lang.T("挂单已提交，等待成交")},
		{Key: key, Sig: "obggNoFill2", Time: "2026-12-16T08:59:00Z", Action: "卖出", Price: 3680, Amount: 0.01, Status: lang.T("已撤销")},
	}
	a.gridJournalShowAll = false
	a.gridOpenTaskJournal("gNoFill")
	if !a.gridJournalShowAll {
		t.Fatal("journal with no fills did not open the full audit trail")
	}
	if a.gridSubTab != 3 {
		t.Fatalf("journal sub-tab = %d, want 3", a.gridSubTab)
	}
	rows := a.gridTaskJournalRows()
	if len(rows) != 2 {
		t.Fatalf("journal rows = %+v, want both audit rows", rows)
	}
	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(lang.T("已撤销")) {
		t.Fatalf("cancelled audit row not rendered: %v", tt.Texts())
	}
}

// If a user manually switches back to fills-only while the task has only
// audit rows, the empty state must explain what is hidden instead of claiming
// the task has no records at all.
func TestGridTaskJournalEmptyFilterHintCountsAuditRows(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab, a.gridSubTab = 3, 3
	a.autoOrdersLoaded = true
	a.set.GridTasks = []gridTaskConfig{{ID: "gHint", Name: "hint", Config: a.set.Grid}}
	a.gridTasks, a.gridTaskOrder, a.gridTaskConfigs, a.activeGridTask = nil, nil, nil, ""
	a.grid, a.gridBound = gridRuntime{}, nil
	a.gridEnsureTasks()
	a.gridSelectTask("gHint")
	a.gridSubTab = 3
	key := a.gridJournalKey()
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: "obggHint1", Time: "2026-12-16T09:00:00Z", Action: "卖出", Price: 3692, Amount: 0.01, Status: lang.T("挂单已提交，等待成交")},
		{Key: key, Sig: "obggHint2", Time: "2026-12-16T08:59:00Z", Action: "卖出", Price: 3680, Amount: 0.01, Status: lang.T("已撤销")},
	}
	a.gridJournalShowAll = false
	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	tt.Frame()
	want := lang.F("当前筛选下没有已成交记录；该任务有 %d 条提交/撤单审计记录，点「显示全部」查看。", 2)
	if !tt.HasText(want) {
		t.Fatalf("empty-state hint missing %q: %v", want, tt.Texts())
	}
}

// The journal view hides cancelled rows by default, exposes a 显示全部 /
// 显示已成交 toggle, and keeps the complete status available on hover.
func TestGridTaskJournalUIToggleAndStatusTooltip(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab, a.gridSubTab = 3, 3
	a.autoOrdersLoaded = true
	a.set.GridTasks = []gridTaskConfig{{ID: "gJ", Name: "journal-task", Config: a.set.Grid}}
	a.gridTasks, a.gridTaskOrder, a.gridTaskConfigs, a.activeGridTask = nil, nil, nil, ""
	a.grid, a.gridBound = gridRuntime{}, nil
	a.gridEnsureTasks()
	a.gridSelectTask("gJ")
	a.gridSubTab = 3
	key := a.gridJournalKey()
	fullStatus := lang.T("已成交") + " · " + lang.F("盈亏 %s", "1.23")
	a.autoOrders = []autoOrderLog{
		{Key: key, Sig: "obggJb11", Time: "2026-12-15T10:00:00Z", Action: "买入", Price: 100, Amount: 1, Status: lang.T("已成交"), HasFill: true, FillPrice: 100, HasPnL: true, PnL: 1.23},
		{Key: key, Sig: "obggJb12", Time: "2026-12-15T09:00:00Z", Action: "卖出", Price: 102, Amount: 1, Status: lang.T("已撤销")},
	}
	tt := newTester(a, true)
	tt.Resize(1320, 900)
	tt.Frame()
	tt.Frame()
	if tt.HasText(lang.T("已撤销")) {
		t.Fatalf("journal showed cancelled row by default: %v", tt.Texts())
	}
	if !tt.HasText(lang.T("显示全部")) {
		t.Fatalf("missing 显示全部 filter button: %v", tt.Texts())
	}
	r, ok := tt.Find(fullStatus)
	if !ok {
		t.Fatalf("status cell %q not rendered: %v", fullStatus, tt.Texts())
	}
	count := func() int {
		n := 0
		for _, text := range tt.Texts() {
			if text == fullStatus {
				n++
			}
		}
		return n
	}
	before := count()
	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if after := count(); after < before+1 {
		t.Fatalf("status tooltip did not reveal full status: before=%d after=%d", before, after)
	}
	if err := tt.Click(lang.T("显示全部")); err != nil {
		t.Fatalf("click 显示全部: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(lang.T("已撤销")) || !tt.HasText(lang.T("显示已成交")) {
		t.Fatalf("show-all toggle did not reveal cancelled rows or switch label: %v", tt.Texts())
	}
}

// Stopping a task right after placing an order must not drop the order from the
// runtime when the last account snapshot predates that order: the venue order
// could still be live while the local cleanup believed the cancel succeeded.
func TestGridStaleSnapshotKeepsStoppingOrder(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-stop-stale", Name: "grid-stop-stale", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	o := &gridOrder{
		Slot: "x", ClientID: "obgb21", JournalSig: "obgb21",
		Side: gridBuy, Price: 50, Amount: "0.5", Status: "live", Submitted: true,
		PlacedAt: time.Now(), CancelAt: time.Now(),
	}
	a.grid = gridRuntime{
		On: false, Cleanup: true, Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "SOLUSDT", Chart: "SOLUSDT.P"},
		Orders:   map[string]*gridOrder{o.ClientID: o},
	}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	st := a.autoAccountStateFor(prof)
	st.Updated = o.PlacedAt.Add(-time.Minute)
	st.Orders = nil
	a.gridRetryCancelLeftovers(st)
	if a.grid.Orders[o.ClientID] == nil {
		t.Fatal("stale snapshot dropped an order placed after it; stopping order could stay live on venue")
	}
	// A snapshot taken after the order existed may safely conclude it is gone,
	// but only after the venue history confirms whether it filled or was
	// cancelled. The slot stays occupied while that check runs.
	st.Updated = time.Now().Add(time.Second)
	st.Querying = false
	a.gridRetryCancelLeftovers(st)
	if a.grid.Orders[o.ClientID] != nil {
		t.Fatal("fresh snapshot did not clear an order absent from the venue")
	}
}

type cancelCaptureAPI struct {
	autoFakeAPI
	last trading.Order
}

func (f *cancelCaptureAPI) Cancel(_ context.Context, o trading.Order) error {
	f.last = o
	return nil
}

// Cancelling an order missing from the last snapshot must rely on ClientID,
// never send the client id in the numeric orderId slot (Binance -1102).
func TestGridCancelUnknownSnapshotUsesClientID(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-cancel-cid", Name: "grid-cancel-cid", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	api := &cancelCaptureAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	a.spawn = func(fn func()) { fn() }
	a.post = func(fn func()) { fn() }
	a.grid = gridRuntime{
		On: true, Reconciled: true,
		Identity: realIdentity{Config: prof, Symbol: "SOLUSDT", Chart: "SOLUSDT.P"},
		Orders:   map[string]*gridOrder{},
	}
	o := &gridOrder{Slot: "b1", ClientID: "obgb21", JournalSig: "obgb21", Side: gridBuy, Price: 50, Amount: "0.5", Status: "live", Submitted: true, PlacedAt: time.Now()}
	a.grid.Orders[o.ClientID] = o
	a.gridCancelOrder(o, a.grid.Identity)
	if api.last.ClientID != "obgb21" {
		t.Fatalf("cancel lost client id: %+v", api.last)
	}
	if api.last.ID != "" {
		t.Fatalf("cancel sent client id as numeric order id: %+v", api.last)
	}
	if api.last.Symbol != "SOLUSDT" {
		t.Fatalf("cancel symbol = %q", api.last.Symbol)
	}
}

// A background task's missing-order history check must resolve inside that
// task even if another task is selected before the exchange answers. Looking
// up the runtime when the goroutine ran wrote the result into the wrong task
// and left the original order stuck in "filling".
func TestGridMissingOrderCallbackStaysOnTask(t *testing.T) {
	a := testApp()
	a.realTrade.On = true
	prof := trading.Config{ID: "grid-async-bind", Name: "grid-async-bind", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "key", Secret: "secret"}
	a.trading.Profiles = []trading.Config{prof}
	api := &autoFakeAPI{}
	a.trading.makeClient = func(trading.Config, *http.Client) (tradingAPI, error) { return api, nil }
	var pending []func()
	a.spawn = func(f func()) { pending = append(pending, f) }
	a.post = func(f func()) { f() }

	orderA := &gridOrder{Slot: "b1", ClientID: "obgb11", JournalSig: "obgb11", Side: gridBuy, Price: 100, Amount: "0.2", Status: "live", Submitted: true, PlacedAt: time.Now()}
	orderB := &gridOrder{Slot: "b1", ClientID: "obggLIVEb11", JournalSig: "obggLIVEb11", Side: gridBuy, Price: 50, Amount: "0.5", Status: "live", Submitted: true, PlacedAt: time.Now()}
	taskA := &gridRuntime{On: true, Reconciled: true, TaskID: gridMainTaskID, Identity: realIdentity{Config: prof, Symbol: "ETHUSDT", Chart: "ETHUSDT.P"}, Orders: map[string]*gridOrder{orderA.ClientID: orderA}}
	taskB := &gridRuntime{On: true, Reconciled: true, TaskID: "gLIVE", Identity: realIdentity{Config: prof, Symbol: "SOLUSDT", Chart: "SOLUSDT.P"}, Orders: map[string]*gridOrder{orderB.ClientID: orderB}}
	a.set.GridTasks = []gridTaskConfig{{ID: gridMainTaskID, Name: "A"}, {ID: "gLIVE", Name: "B"}}
	a.gridTaskConfigs = map[string]gridSettings{gridMainTaskID: {}, "gLIVE": {}}
	a.gridTaskOrder = []string{gridMainTaskID, "gLIVE"}
	a.gridTasks = map[string]*gridRuntime{gridMainTaskID: taskA, "gLIVE": taskB}
	a.activeGridTask = gridMainTaskID
	a.grid, a.gridBound = *taskA, taskA

	a.grid, a.gridBound = *taskB, taskB
	a.gridConfirmMissingOrder(orderB.ClientID, orderB)
	if len(pending) != 1 {
		t.Fatalf("history check not scheduled: %d", len(pending))
	}
	// Another task becomes active before the venue answers.
	a.grid, a.gridBound = *taskA, taskA
	pending[0]()

	if _, still := taskB.Orders[orderB.ClientID]; still {
		t.Fatal("missing-order result did not resolve in its own task; background order stuck filling")
	}
	if _, ok := taskA.Orders[orderA.ClientID]; !ok {
		t.Fatal("background task result modified the active task's orders")
	}
}

// The task manager's status line is truncated by design; hovering must reveal
// the complete reason so an operator can read a long rejection without opening
// another tab.
func TestGridTaskManagerStatusTooltip(t *testing.T) {
	a := testApp()
	a.autoState().Dialog = true
	a.autoTab, a.gridSubTab = 3, 2
	a.set.GridTasks = []gridTaskConfig{{ID: "gM", Name: "tip-task", Config: a.set.Grid}}
	a.gridTasks, a.gridTaskOrder, a.gridTaskConfigs, a.activeGridTask = nil, nil, nil, ""
	a.grid, a.gridBound = gridRuntime{}, nil
	a.gridEnsureTasks()
	a.gridSelectTask("gM")
	a.gridSubTab = 2
	fullStatus := lang.T("连续 3 次下单被拒绝，震荡网格已停止：真实交易返回：Hyperliquid 订单被拒绝，请核对品种与保证金")
	a.gridTasks["gM"].Status = fullStatus
	a.grid.Status = fullStatus

	tt := newTester(a, true)
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find(fullStatus)
	if !ok {
		t.Fatalf("task status not rendered: %v", tt.Texts())
	}
	count := func() int {
		n := 0
		for _, text := range tt.Texts() {
			if text == fullStatus {
				n++
			}
		}
		return n
	}
	before := count()
	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if after := count(); after < before+1 {
		t.Fatalf("task status tooltip did not reveal full text: before=%d after=%d", before, after)
	}
}
