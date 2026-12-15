package main

import (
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
	if got := a.gridNewClientID("b1", 7); got != "obggALPHAb17" {
		t.Fatalf("task client id = %q", got)
	}
	if got := a.gridJournalKey(); got != gridJournalKey+"-gALPHA" {
		t.Fatalf("task journal key = %q", got)
	}
	a.grid.TaskID = gridMainTaskID
	if got := a.gridNewClientID("b1", 7); got != "obgb17" {
		t.Fatalf("legacy client id changed: %q", got)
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
