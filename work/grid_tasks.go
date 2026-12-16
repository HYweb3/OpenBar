package main

import (
	"reflect"
	"strconv"
	"strings"

	"candle/lang"
)

// gridTaskConfig is one independently editable oscillation-grid task. The
// credentials are never copied here: Config.AccountID only names a saved API
// profile, exactly as in the original single-grid settings.
type gridTaskConfig struct {
	ID     string       `json:"id"`
	Name   string       `json:"name,omitempty"`
	Config gridSettings `json:"config"`
}

const gridMainTaskID = "main"

// gridEnsureTasks materialises the task list from the persisted settings. An
// older settings file has only Grid; it becomes the first task and keeps its
// behaviour, client ids and journal key unchanged.
func (a *application) gridEnsureTasks() {
	if a.gridTaskConfigs == nil {
		a.gridTaskConfigs = map[string]gridSettings{}
	}
	if a.gridTasks == nil {
		a.gridTasks = map[string]*gridRuntime{}
	}
	if len(a.set.GridTasks) == 0 && len(a.gridTaskConfigs) == 0 {
		a.set.GridTasks = []gridTaskConfig{{ID: gridMainTaskID, Name: lang.T("主网格"), Config: a.set.Grid}}
	}
	for i := range a.set.GridTasks {
		t := &a.set.GridTasks[i]
		if strings.TrimSpace(t.ID) == "" {
			t.ID = gridMainTaskID
		}
		if strings.TrimSpace(t.Name) == "" {
			t.Name = lang.T("网格任务")
		}
		cfg := t.Config
		if t.ID == gridMainTaskID {
			// On first materialisation the legacy mirror is the only source for
			// the main task. Later task switches must not overwrite it with
			// whichever task the settings panel currently mirrors.
			if _, exists := a.gridTaskConfigs[t.ID]; !exists {
				cfg = a.set.Grid
			}
		}
		a.gridTaskConfigs[t.ID] = cfg
		// A caller may have prepared the legacy single-grid runtime directly
		// before the task list was materialised (tests, and callers migrating
		// from the single-grid engine). Adopt it as the main task instead of
		// discarding its state.
		if t.ID == gridMainTaskID && a.grid.TaskID == "" && a.grid.Cfg.Symbol != "" && a.grid.Orders != nil {
			existing := a.gridTasks[t.ID]
			if existing == nil || (existing.Cfg.Symbol == "" && !existing.On && len(existing.Orders) == 0) {
				a.grid.TaskID, a.grid.TaskName = t.ID, t.Name
				if existing != nil {
					*existing = a.grid
					a.gridBound = existing
				} else {
					cp := a.grid
					a.gridTasks[t.ID] = &cp
					a.gridBound = &cp
				}
			}
		}
		if _, ok := a.gridTasks[t.ID]; !ok {
			a.gridTasks[t.ID] = &gridRuntime{Cfg: gridDefaults(cfg), TaskID: t.ID, TaskName: t.Name}
		}
		if !containsString(a.gridTaskOrder, t.ID) {
			a.gridTaskOrder = append(a.gridTaskOrder, t.ID)
		}
	}
	if a.activeGridTask == "" {
		if len(a.gridTaskOrder) > 0 {
			a.activeGridTask = a.gridTaskOrder[0]
		} else {
			a.activeGridTask = gridMainTaskID
		}
	}
	if rt := a.gridTasks[a.activeGridTask]; rt != nil && a.gridBound == nil {
		a.grid = *rt
		a.gridBound = rt
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// gridSyncTasks writes the active draft back to its task and rebuilds the
// persisted task list. It is called before every grid-related save, so a task
// never loses an edit when the operator switches to another one.
// gridIsActive reports whether the currently bound runtime is the task the
// settings panel mirrors. Background polls bind other tasks; those must never
// write their On/Suppressed flags into the active task's draft.
func (a *application) gridIsActive() bool {
	return a.grid.TaskID == "" || a.grid.TaskID == a.activeGridTask
}

func (a *application) gridSetTaskSuppressed(suppressed bool) {
	if id := a.grid.TaskID; id != "" {
		cfg := a.gridTaskConfigs[id]
		cfg.Suppressed = suppressed
		if suppressed {
			cfg.On = false
		}
		a.gridTaskConfigs[id] = cfg
	}
	if a.gridIsActive() {
		a.set.Grid.Suppressed = suppressed
		if suppressed {
			a.set.Grid.On = false
		}
	}
}

func (a *application) gridSyncTasks() {
	// Persist the live runtime back into its task entry before saving. UI
	// handlers mutate the value copy in a.grid, so without this write-back a
	// stop or settings edit on a task would be overwritten by the next poll
	// restoring the stale runtime from the task map.
	if id := a.grid.TaskID; id != "" {
		if rt := a.gridTasks[id]; rt != nil {
			*rt = a.grid
			if a.gridBound == rt || a.gridIsActive() {
				a.gridBound = rt
			}
		}
	}
	a.gridEnsureTasks()
	a.gridTaskConfigs[a.activeGridTask] = a.set.Grid
	if rt := a.gridTasks[a.activeGridTask]; rt != nil {
		rt.TaskName = a.gridTaskName(a.activeGridTask)
		if rt.TaskID == gridMainTaskID || rt.Cfg == (gridSettings{}) {
			rt.Cfg = gridDefaults(a.set.Grid)
		}
	}
	list := make([]gridTaskConfig, 0, len(a.gridTaskOrder))
	for _, id := range a.gridTaskOrder {
		cfg, ok := a.gridTaskConfigs[id]
		if !ok {
			continue
		}
		list = append(list, gridTaskConfig{ID: id, Name: a.gridTaskName(id), Config: cfg})
	}
	a.set.GridTasks = list
}

func (a *application) gridTaskName(id string) string {
	for i := range a.set.GridTasks {
		if a.set.GridTasks[i].ID == id && strings.TrimSpace(a.set.GridTasks[i].Name) != "" {
			return a.set.GridTasks[i].Name
		}
	}
	if id == gridMainTaskID {
		return lang.T("主网格")
	}
	return lang.T("网格任务")
}

// gridBind makes `a.grid` point at one task's runtime for the duration of a
// synchronous operation. All legacy grid code keeps using a.grid; the deferred
// write-back stores its mutations in that task instead of losing them when the
// next task is polled.
func (a *application) gridBind(rt *gridRuntime) func() {
	if rt == nil {
		return func() {}
	}
	// Binding the runtime that lives inside a.grid itself needs no copy: a.grid
	// already is that task's storage, and snapshotting/restoring it here used
	// to overwrite the mutations the poll had just made with the stale pre-poll
	// copy.
	if rt == &a.grid {
		prevBound := a.gridBound
		a.gridBound = rt
		return func() {
			if a.gridBound == rt {
				a.gridBound = prevBound
			}
		}
	}
	prev, prevBound := a.grid, a.gridBound
	a.grid, a.gridBound = *rt, rt
	return func() {
		*rt = a.grid
		// If this runtime is the task the settings panel mirrors, keep a.grid
		// pointing at its updated copy. Restoring the pre-callback snapshot
		// here would make an async fill/hedge result invisible until the next
		// poll (and permanently invisible in tests).
		if rt.TaskID != "" && rt.TaskID == a.activeGridTask {
			a.grid, a.gridBound = *rt, rt
			return
		}
		a.grid, a.gridBound = prev, prevBound
	}
}

// gridAsyncRT is the task an asynchronous callback belongs to. It is captured
// when the write is submitted, then re-bound when the venue's answer arrives.
// A direct replacement of a.grid (tests, or a task selection in progress)
// detaches the captured runtime: in that case the callback must act on the
// application's current grid value instead of overwriting a stale task copy.
func (a *application) gridAsyncRT() *gridRuntime {
	rt := a.gridBound
	if rt == nil || reflect.ValueOf(rt.Orders).Pointer() != reflect.ValueOf(a.grid.Orders).Pointer() {
		return nil
	}
	return rt
}

func (a *application) gridPost(rt *gridRuntime, fn func()) {
	a.post(func() {
		if rt == nil {
			fn()
			return
		}
		done := a.gridBind(rt)
		defer done()
		fn()
	})
}

func (a *application) gridAutoDone(rt *gridRuntime, fn func(error, string)) func(error, string) {
	return func(err error, message string) {
		if rt == nil {
			fn(err, message)
			return
		}
		done := a.gridBind(rt)
		defer done()
		fn(err, message)
	}
}

// gridClientIDOwner maps an obg* client id back to the task that owns it. Task
// ids are matched as a prefix after "obg"; the longest matching task wins so
// one task id being a prefix of another cannot misroute orders. Anything that
// matches no non-main task belongs to the legacy main task. bestLen starts at
// 0 (not len("main")) so short numeric task ids like "1" can win; the X
// separator after a numeric id also stops "1" from prefix-matching "10X...".
func (a *application) gridClientIDOwner(cid string) string {
	if !strings.HasPrefix(cid, "obg") {
		return ""
	}
	rest := cid[len("obg"):]
	best := gridMainTaskID
	bestLen := 0
	for _, id := range a.gridTaskOrder {
		if id == "" || id == gridMainTaskID {
			continue
		}
		if strings.HasPrefix(rest, id) && len(id) > bestLen {
			best, bestLen = id, len(id)
		}
	}
	return best
}

// gridClientIDInTask reports whether cid is owned by taskID. self is also
// considered so a task whose runtime was prepared directly still matches its
// own ids before the task list is fully materialised.
func (a *application) gridClientIDInTask(cid, taskID string) bool {
	if !strings.HasPrefix(cid, "obg") {
		return false
	}
	self := taskID
	if self == "" {
		self = gridMainTaskID
	}
	rest := cid[len("obg"):]
	best, bestLen := gridMainTaskID, 0
	if self != gridMainTaskID && strings.HasPrefix(rest, self) {
		best, bestLen = self, len(self)
	}
	for _, id := range a.gridTaskOrder {
		if id == "" || id == gridMainTaskID {
			continue
		}
		if strings.HasPrefix(rest, id) && len(id) > bestLen {
			best, bestLen = id, len(id)
		}
	}
	return best == self
}

// gridNewClientID keeps client ids unique across tasks on the same exchange
// account. The legacy main task keeps the original obg<slot><seq> form, so
// existing orders, journals and startup sweeps are untouched after an upgrade.
func (a *application) gridNewClientID(slot string, seq int) string {
	id := a.grid.TaskID
	if id != "" && id != gridMainTaskID {
		// obg<taskID>X<slot>X<seq>: one separator isolates the task scope, one
		// isolates the counter from a price-bearing slot. taskID still sits
		// immediately after obg so gridClientIDOwner's prefix match is intact.
		return gridClientID(id+gridIDSep+slot, seq)
	}
	return gridClientID(slot, seq)
}

// gridJournalKey groups a task's rows separately in the shared order journal.
func (a *application) gridJournalKey() string {
	id := a.grid.TaskID
	if id != "" && id != gridMainTaskID {
		return gridJournalKey + "-" + id
	}
	return gridJournalKey
}

func (a *application) gridSelectTask(id string) {
	a.gridEnsureTasks()
	if rt := a.gridTasks[a.activeGridTask]; rt != nil {
		*rt = a.grid
	}
	cfg, ok := a.gridTaskConfigs[id]
	if !ok {
		return
	}
	a.gridSyncTasks()
	a.activeGridTask = id
	a.set.Grid = cfg
	if rt := a.gridTasks[id]; rt != nil {
		a.grid, a.gridBound = *rt, rt
	} else {
		a.gridBound = nil
	}
	a.gridSubTab = 0
	a.publishUI()
}

// gridNewTaskID allocates a short, monotonically increasing numeric id. The
// Nth task created gets id "N", which keeps client ids compact (more room for
// slot and seq under the venue's 32-char limit). The counter is persisted and
// never reused, so deleting a task cannot fold its old journal rows into a
// later task. Legacy g<base36> ids already in settings are left untouched.
func (a *application) gridNewTaskID() string {
	for {
		a.set.GridTaskSeq++
		id := strconv.Itoa(a.set.GridTaskSeq)
		if _, exists := a.gridTasks[id]; !exists && !containsString(a.gridTaskOrder, id) {
			return id
		}
	}
}

// gridCreateTask adds a stopped task. Copying the active settings is the usual
// path: the operator renames it and changes only what differs from the source.
func (a *application) gridCreateTask(copyCurrent bool) string {
	a.gridEnsureTasks()
	a.gridSyncTasks()
	id := a.gridNewTaskID()
	cfg := gridDefaults(gridSettings{})
	if copyCurrent {
		cfg = gridDefaults(a.set.Grid)
	}
	cfg.On, cfg.Suppressed = false, false
	name := lang.F("网格任务 %d", len(a.gridTaskOrder)+1)
	a.gridTaskConfigs[id] = cfg
	a.gridTasks[id] = &gridRuntime{Cfg: gridDefaults(cfg), TaskID: id, TaskName: name, Orders: map[string]*gridOrder{}}
	a.gridTaskOrder = append(a.gridTaskOrder, id)
	a.set.GridTasks = append(a.set.GridTasks, gridTaskConfig{ID: id, Name: name, Config: cfg})
	a.gridSelectTask(id)
	a.save()
	return id
}

// gridDeleteTask refuses to remove a task that still trades or still owes a
// protection leg; stopping first keeps the venue and the journal consistent.
func (a *application) gridDeleteTask(id string) string {
	a.gridEnsureTasks()
	if id == gridMainTaskID && len(a.gridTaskOrder) <= 1 {
		return lang.T("至少保留一个网格任务")
	}
	rt := a.gridTasks[id]
	if rt != nil && (rt.On || len(rt.Orders) > 0) {
		return lang.T("请先停止该任务，并等待保护单成交或撤销后再删除")
	}
	delete(a.gridTasks, id)
	delete(a.gridTaskConfigs, id)
	order := a.gridTaskOrder[:0]
	for _, v := range a.gridTaskOrder {
		if v != id {
			order = append(order, v)
		}
	}
	a.gridTaskOrder = order
	kept := a.set.GridTasks[:0]
	for _, t := range a.set.GridTasks {
		if t.ID != id {
			kept = append(kept, t)
		}
	}
	a.set.GridTasks = kept
	if a.activeGridTask == id && len(a.gridTaskOrder) > 0 {
		a.gridSelectTask(a.gridTaskOrder[0])
	}
	a.gridSyncTasks()
	a.save()
	return ""
}

func (a *application) gridStartTask(id string) string {
	a.gridSelectTask(id)
	return a.gridStart()
}

func (a *application) gridManualStopTask(id string) {
	a.gridSelectTask(id)
	a.gridManualStop()
}

// armGridAfterRestore arms every task the operator left running. A persisted
// manual stop outranks the old On flag, exactly as in the single-grid engine.
func (a *application) armGridAfterRestore() {
	a.gridEnsureTasks()
	// At startup the settings panel mirrors the main task; take that mirror
	// once so a legacy settings file and a manually stopped main task are both
	// honoured before the other tasks are armed.
	if a.activeGridTask == gridMainTaskID {
		a.gridTaskConfigs[gridMainTaskID] = a.set.Grid
	}
	for _, id := range append([]string(nil), a.gridTaskOrder...) {
		cfg := a.gridTaskConfigs[id]
		if !cfg.On || cfg.Suppressed {
			cfg.On = false
			a.gridTaskConfigs[id] = cfg
			if a.activeGridTask == id {
				a.set.Grid = cfg
			}
			continue
		}
		if reason := a.gridStartTask(id); reason != "" {
			if rt := a.gridTasks[id]; rt != nil {
				rt.On = false
				rt.Error = reason
				rt.Status = lang.T("启动失败")
			}
			cfg.On = false
			a.gridTaskConfigs[id] = cfg
			if a.activeGridTask == id {
				a.set.Grid = cfg
			}
		}
	}
	if len(a.gridTaskOrder) > 0 {
		a.gridSelectTask(a.gridTaskOrder[0])
	}
	a.gridSyncTasks()
}
