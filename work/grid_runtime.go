package main

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

// gridStart freezes the current settings, resolves the account and starts the
// private K-line feed. It never places an order here: the first poll places
// the ladder only after its own feed has delivered enough closed bars.
func (a *application) gridStart() string {
	if a.grid.On {
		return ""
	}
	taskID, taskName := a.grid.TaskID, a.grid.TaskName
	src := a.set.Grid
	if !a.gridIsActive() {
		src = a.grid.Cfg
	}
	cfg := gridDefaults(src)
	cfg.On = true
	id, err := a.gridIdentity(cfg)
	if err != nil {
		return err.Error()
	}
	// An explicit start (manual button, or a probe that was allowed to run)
	// is the only event that lifts a persisted manual-stop suppression. Keep
	// the flag intact if the account is invalid so a failed probe cannot
	// quietly re-arm an operator-stopped grid.
	cfg.Suppressed = false
	if a.gridIsActive() {
		a.set.Grid.Suppressed = false
	} else if id := a.grid.TaskID; id != "" {
		taskCfg := a.gridTaskConfigs[id]
		taskCfg.Suppressed = false
		a.gridTaskConfigs[id] = taskCfg
	}
	if a.grid.probe != nil {
		a.grid.probe.stop()
	}
	// A stopped task may still own live protection legs or cancels whose
	// outcome is not yet confirmed. Never wipe them on restart: preserving the
	// tracked map keeps protection counted, prevents duplicate take-profits
	// and lets pending cancels finish. A different account/symbol with
	// leftover orders is refused instead of being silently retargeted.
	prev := a.grid
	var carryOrders map[string]*gridOrder
	carrySeq, carryReconciled, carryCleanup := 0, false, false
	var carryRange gridRange
	if len(prev.Orders) > 0 || prev.Cleanup {
		sameIdentity := prev.Identity.Config.ID != "" &&
			trading.ProfileID(prev.Identity.Config) == trading.ProfileID(id.Config) &&
			prev.Identity.Symbol == id.Symbol
		if !sameIdentity {
			return lang.T("当前任务仍有旧账户或品种的待清理挂单，请等待清理完成后再启动")
		}
		carryOrders = prev.Orders
		if carryOrders == nil {
			carryOrders = map[string]*gridOrder{}
		}
		carrySeq, carryReconciled, carryCleanup = prev.seq, prev.Reconciled, prev.Cleanup
		if prev.Range.Valid && prev.Range.Step > 0 {
			carryRange = prev.Range
		}
	}
	g := &gridRuntime{
		TaskID:   taskID,
		TaskName: taskName,
		Cfg:      cfg,
		Identity: id,
		On:       true,
		Orders:   map[string]*gridOrder{},
		PollAt:   time.Now(),
		Status:   lang.T("正在加载区间数据"),
	}
	if carryOrders != nil {
		g.Orders = carryOrders
		g.seq, g.Reconciled, g.Cleanup = carrySeq, carryReconciled, carryCleanup
		g.Range = carryRange
	}
	// A manual choice is effective immediately; auto mode starts from the
	// neutral grid until two closed bars confirm a bias.
	if cfg.DirectionMode == gridDirManual {
		g.Dir = cfg.Direction
	} else {
		g.Dir = gridBoth
	}
	// Starting is an explicit operator action here (manual button or auto
	// probe, which only runs while unsuppressed). Either way the suppression
	// from a prior manual stop is lifted.
	g.feed = a.newBackgroundFeed(cfg.Symbol, cfg.Interval)
	a.grid = *g
	if taskID != "" && taskID != a.activeGridTask {
		a.gridTaskConfigs[taskID] = cfg
	} else if a.gridIsActive() {
		a.set.Grid = cfg
	} else if taskID != "" {
		a.gridTaskConfigs[taskID] = cfg
	}
	if taskID == "" {
		a.gridEnsureTasks()
		if rt := a.gridAsyncRT(); rt != nil {
			*rt = *g
		} else if a.gridTasks[a.activeGridTask] != nil {
			a.gridTasks[a.activeGridTask] = g
		}
	} else {
		// Re-use the task's existing runtime pointer (or install this one) so
		// the task keeps its identity across a start/restart instead of falling
		// back to the main-task client id and journal key.
		if rt := a.gridTasks[taskID]; rt != nil {
			*rt = *g
			a.gridBound = rt
		} else {
			a.gridTasks[taskID] = g
			a.gridBound = g
		}
		a.gridEnsureTasks()
	}
	// Force an immediate balance refresh on the grid's own account. Without
	// this the first poll sees a zero/stale snapshot and the panel sticks at
	// "账户余额未刷新" until some other run happens to refresh it.
	if st := a.autoAccountStateFor(id.Config); st != nil {
		st.Updated = time.Time{}
	}
	a.refreshAutoAccounts()
	a.gridSyncTasks()
	a.save()
	return ""
}

// gridManualStop is the operator's explicit stop. Beyond tearing down the
// ladder it latches a suppression flag: while it is set, auto detection must
// not restart the grid behind the operator's back. Only a subsequent explicit
// gridStart lifts it. Automatic stops (breakout, invalid range, account change)
// call gridStop directly and deliberately stay eligible for auto re-arming.
func (a *application) gridManualStop() {
	a.grid.manualStop = true
	a.gridSetTaskSuppressed(true)
	a.gridStop(lang.T("已手动停止，自动启动已抑制；点击「启动挂单」恢复"))
}

// gridStop cancels every grid order it can identify and tears down the feed.
// Cancels go through the same serialized write slot as strategy orders.
func (a *application) gridStop(reason string) {
	g := &a.grid
	if !g.On && g.feed == nil && len(g.Orders) == 0 {
		return
	}
	cfg := g.Cfg
	if g.feed != nil {
		g.feed.stop()
	}
	if g.probe != nil {
		g.probe.stop()
		g.probe = nil
	}
	// Cancel live OPENING orders through the account's own client. Reduce-only
	// take-profit / hedge-close legs are deliberately exempt: stopping the
	// engine must never strip protection off an existing position. Orders
	// whose cancel result is still unknown stay tracked so a later poll can
	// retry them — declaring "stopped" with a live venue order behind us was
	// the R2 hole.
	// gridCancelAll keeps every protection leg, in-flight fill check and
	// pending opposite placeholder, and moves submitted opening rungs to the
	// cancel slot. Keeping the map (instead of rebuilding it) is what makes
	// the filled-entry placeholder survive so cleanup can still attach its TP.
	a.gridCancelAll()
	g.On = false
	g.Breached = false
	g.ReplanBurst = 0
	g.Cleanup = len(g.Orders) > 0
	g.HedgeSide = ""
	g.Status = reason
	g.Error = ""
	cfg.On = false
	g.Cfg = cfg
	if a.gridIsActive() {
		a.set.Grid.On = false
	} else if id := a.grid.TaskID; id != "" {
		taskCfg := a.gridTaskConfigs[id]
		taskCfg.On = false
		a.gridTaskConfigs[id] = taskCfg
	}
	a.gridSyncTasks()
	a.save()
}

// gridReconcileStoppedTask performs the one-time startup sweep for a task
// that was not On when the process restarted. Stopped tasks are not re-armed,
// but their old obg* orders (protection legs or an unconfirmed stop cancel)
// still exist on the venue; without this sweep they would stay untracked
// forever across a restart. It returns true when the task is ready to proceed
// (including tasks with no configured symbol/account, which have nothing to
// sweep).
func (a *application) gridReconcileStoppedTask() bool {
	g := &a.grid
	if g.Reconciled {
		return true
	}
	cfg := gridDefaults(g.Cfg)
	if strings.TrimSpace(cfg.Symbol) == "" || strings.TrimSpace(cfg.AccountID) == "" {
		g.Reconciled = true
		return true
	}
	id := g.Identity
	if id.Config.ID == "" {
		resolved, err := a.gridIdentity(cfg)
		if err != nil {
			g.Error = err.Error()
			return false
		}
		id = resolved
		// Only adopt the identity into a stopped runtime still matching it;
		// a running task's identity was frozen at arm time.
		if g.TaskID != "" || g.Cfg.Symbol != "" {
			g.Identity = id
		}
	}
	if !a.realTrade.On || !a.autoAccountStillValid(id.Config) {
		return false
	}
	if a.autoWriteBusy() {
		return false
	}
	st := a.autoAccountStateFor(id.Config)
	if st == nil || st.Querying || st.OrderErr != "" || st.Updated.IsZero() || time.Since(st.Updated) > autoAccountMaxAge {
		return false
	}
	if g.Orders == nil {
		g.Orders = map[string]*gridOrder{}
	}
	g.Reconciled = true
	a.gridCleanStartupOrders(st, id)
	if len(g.Orders) > 0 {
		g.Cleanup = true
	}
	return true
}

// gridPollCleanup advances the teardown of a stopped grid. It keeps retrying
// cancels whose result was never confirmed and reconciles fills that happened
// during the stop, so a rejected cancel can never leave an unmanaged live order.
// It runs before the AutoStart probe; a manual stop still suppresses re-arm.
func (a *application) gridPollCleanup() {
	g := &a.grid
	if !g.Cleanup || len(g.Orders) == 0 {
		return
	}
	if a.autoWriteBusy() {
		return
	}
	id := g.Identity
	if id.Config.ID == "" || !a.autoAccountStillValid(id.Config) {
		return
	}
	st := a.autoAccountStateFor(id.Config)
	// Cancelling an order and booking a fill are sized from the order itself,
	// not from a fresh balance snapshot. Require only a still-valid account
	// and a usable open-order list; a stale balance must not strand leftover
	// obg* orders on the venue after the engine stopped.
	if st == nil || !a.realTrade.On || st.OrderErr != "" {
		return
	}
	a.gridRetryCancelLeftovers(st)
	a.gridReconcileFills(st)
	// A fill that resolved while stopped may have queued a reduce-only leg.
	// Place it here instead of waiting for a restart, otherwise the position
	// would sit bare until somebody pressed start again.
	a.gridPlacePendingProtections(st)
	if len(g.Orders) == 0 {
		g.Cleanup = false
	}
}

// gridPlacePendingProtections dispatches queued reduce-only legs while the
// engine is stopped. It never creates a new opening rung: only legs already
// linked to a confirmed entry (or an adopted pre-existing exposure) are sent.
func (a *application) gridPlacePendingProtections(st *autoAccountState) bool {
	g := &a.grid
	if st == nil {
		return false
	}
	// First rebuild any reduce-only leg that belongs to a confirmed entry but
	// was not queued (e.g. before a stop/breakout/settings detach). This never
	// opens a new rung; it only protects an existing position.
	for _, o := range g.Orders {
		if o == nil || !o.PendingOpposite || o.VenueTP > 0 {
			continue
		}
		hasLeg := false
		for _, q := range g.Orders {
			if q != nil && q.EntryCID == o.ClientID {
				hasLeg = true
				break
			}
		}
		if hasLeg {
			continue
		}
		if gridRungCooling(g, gridOrderKey(o.Side, o.Price, gridRungStep(o, g.Range.Step))) {
			continue
		}
		a.gridQueueOpposite(o, o.FillPrice, trading.Order{}, o.ClientID)
	}
	if a.autoWriteBusy() {
		return false
	}
	sent := false
	for _, o := range g.Orders {
		if o == nil || !o.ReduceOnly || o.Submitted || o.PendingOpposite || o.Status == "filling" {
			continue
		}
		if a.gridDispatch(o, st) {
			sent = true
			break
		}
	}
	return sent
}

// gridUpdateDirection advances the three-state detector from CLOSED bars only.
// The feed hands us the forming candle as its last element; including it let a
// one-bar spike flip the ladder. Two consecutive confirming bars are required
// before the live bias changes, so the status and the plan stay stable. Manual
// mode pins the bias to the operator's choice and ignores the detector.
func (a *application) gridUpdateDirection(bars []market.Bar) {
	g := &a.grid
	cfg := gridDefaults(g.Cfg)
	if cfg.DirectionMode == gridDirManual {
		g.Dir = cfg.Direction
		g.DirConfirm = 0
		return
	}
	closed := bars
	if len(closed) > 0 {
		// Drop the last (forming) bar; tolerate feeds with only closed bars.
		closed = bars[:len(bars)-1]
	}
	if len(closed) < cfg.Lookback {
		return
	}
	dir, er, slope := gridDetectDirection(closed, cfg.Lookback)
	g.DirER, g.DirSlope = er, slope
	if dir == g.Dir {
		g.DirConfirm = 0
		return
	}
	g.DirConfirm++
	if g.DirConfirm >= 2 {
		g.Dir = dir
		g.DirConfirm = 0
	}
}

// gridEdit applies one UI edit to both the persisted draft and the running
// engine. Keeping them in step is what lets the mode buttons stay clickable
// after the grid is armed: the diagram and the live ladder follow the same
// settings instead of drifting apart.
func (a *application) gridEdit(change func(*gridSettings)) {
	if change != nil {
		change(&a.set.Grid)
	}
	if a.grid.On {
		a.gridApplyRunningSettings()
	} else {
		a.grid.Cfg = gridDefaults(a.set.Grid)
	}
	a.publishUI()
	a.gridSyncTasks()
	a.save()
}

// gridApplyRunningSettings re-freezes the active grid from the latest draft,
// re-detects its range and cancels orders that no longer belong to the ladder.
// It never places synchronously: the next poll fills the new plan through the
// normal serialized write slot. Opposite (reduce-only) legs inside the band
// are kept so a settings edit does not cancel a working take-profit cycle.
func (a *application) gridApplyRunningSettings() {
	g := &a.grid
	if !g.On {
		return
	}
	cfg := gridDefaults(a.set.Grid)
	cfg.On = true
	old := g.Cfg
	oldIdentity := g.Identity
	// A running ladder is frozen to the account it was armed with. Retargeting
	// it to a different profile in place would leave the old venue's orders
	// tracked under the new identity, with a stale sweep and a stale sequence.
	// Stop cleanly instead: gridStop cancels only opening rungs, keeps every
	// reduce-only leg and its cleanup state, and the operator restarts on the
	// new account through the normal fresh-sweep path.
	if old.AccountID != cfg.AccountID {
		a.gridStop(lang.T("账户已变更，震荡网格已停止；请核对新账户后重新启动"))
		return
	}
	if old.Symbol != cfg.Symbol {
		// Cleanup tracks orders by the frozen identity symbol. Continuing with
		// a new symbol would query the wrong open-order list and could delete a
		// still-live old-symbol order as "not found". Stop and preserve the old
		// identity until cleanup completes, matching the UI promise.
		a.gridStop(lang.T("品种已变更，震荡网格已停止；请核对新品种后重新启动"))
		return
	}
	g.Cfg = cfg
	if cfg.DirectionMode == gridDirManual {
		// An operator change to the bias takes effect on the next plan, before
		// any new bar, so "manual wins" is immediate and visible.
		g.Dir = cfg.Direction
		g.DirConfirm = 0
	}
	id, err := a.gridIdentity(cfg)
	if err != nil {
		g.Error, g.Status = err.Error(), lang.T("账户不可用")
		return
	}
	g.Identity = id
	if old.Symbol != cfg.Symbol || old.Interval != cfg.Interval {
		if g.feed != nil {
			g.feed.stop()
		}
		g.feed = a.newBackgroundFeed(cfg.Symbol, cfg.Interval)
		g.LastBarT = 0
	}

	var r gridRange
	if cfg.RangeMode == gridManual {
		r, _ = gridManualRange(cfg.ManualLow, cfg.ManualHigh)
	} else if g.feed != nil {
		r, _ = gridDetectRange(gridClosedBars(g.feed.snapshot()), cfg.Lookback, cfg.WidthPct)
	}
	if !r.Valid {
		g.Range.Valid = false
		g.Status = lang.T("未识别到震荡区间，等待行情")
		// An invalid range retires the ladder, not the protection. Keep every
		// reduce-only leg, pending opposite placeholder and in-flight fill
		// check; retry any unconfirmed opening cancel through cleanup.
		a.gridCancelAllWith(oldIdentity)
		g.Cleanup = len(g.Orders) > 0
		return
	}
	gridResolveStep(&r, cfg)
	g.Range = r

	a.gridPruneLadder(r, cfg, oldIdentity)
	g.Error = ""
	g.Status = lang.T("设置已更新，正在重新规划挂单")
	// Re-plan immediately instead of waiting for the next 2s timer tick. The
	// timer places only one rung per poll and rotates across tasks, so changing
	// 每侧档数 used to take many seconds to show up — or never, if the panel was
	// left open. Seed a bounded burst and kick the engine now; every placement
	// still goes through the serialized auto-write slot (autoWriteBusy guard).
	g.ReplanBurst = gridReplanBurstSize(cfg)
	a.gridKickReplan()
}

// gridReplanBurstSize caps how many opening rungs a settings edit may place
// back-to-back. It covers the full ladder of a normal edit while staying well
// below any exchange rate limit; the remaining rungs, if any, continue on the
// normal poll cadence.
func gridReplanBurstSize(cfg gridSettings) int {
	cfg = gridDefaults(cfg)
	n := cfg.Levels * 2 // one buy + one sell per level
	if cfg.CenterMicro {
		n += 4
	}
	if cfg.BaseQty != "" {
		n++
	}
	if n < 1 {
		n = 1
	}
	if n > 16 {
		n = 16
	}
	return n
}

// gridKickReplan drives an immediate, bound poll so the re-planned ladder is
// placed without waiting for the timer. It is a no-op when a write is already
// in flight (the in-flight AutoDone chain will continue the burst) or when the
// engine has no live work. Capturing the runtime keeps a multi-task edit from
// placing orders for the wrong task.
func (a *application) gridKickReplan() {
	if !a.grid.On || a.autoWriteBusy() {
		return
	}
	rt := a.gridAsyncRT()
	a.gridPost(rt, func() {
		if !a.grid.On || a.autoWriteBusy() {
			return
		}
		a.gridPollOne()
	})
}

// gridPruneLadder drops orders that no longer belong to the active plan. A
// confirmed entry waiting on its opposite leg is a local placeholder with no
// venue order behind it, so it is dropped without a cancel. Reduce-only legs
// are kept while they are still inside the band: cancelling those would leave
// an opening fill permanently unclosed.
func (a *application) gridPruneLadder(r gridRange, cfg gridSettings, id realIdentity) {
	g := &a.grid
	if !r.Valid || r.Step <= 0 {
		return
	}
	rungs := gridLadderRungs(r, cfg.Levels, g.gridEffectiveDirection(), cfg.CenterMicro)
	wanted := map[string]bool{}
	for _, rung := range rungs {
		wanted[gridRungKey(rung, r.Step)] = true
	}
	// A rejected rung is cooled for 60s by FailAt. When the band shifts, old
	// keys no longer in the ladder would stay in that map and, if the price
	// returns to the old band inside the window, suppress a valid new order.
	// Drop every cooled key that is not part of the current plan.
	for key := range g.FailAt {
		if !wanted[key] {
			delete(g.FailAt, key)
		}
	}
	changed := false
	for cid, o := range g.Orders {
		if o == nil || o.Slot == "h" {
			continue
		}
		if o.Slot == "x" {
			// Already being cancelled; keep it tracked until the venue
			// confirms the cancel and any fill is booked.
			continue
		}
		if o.Base {
			// A standing base position is a deliberate holding, never a
			// planned rung: a band shift must not cancel or flatten it.
			continue
		}
		if o.Adopted {
			// A close for a pre-existing position is not part of the planned
			// ladder. Keeping it outside the band is what lets a residual
			// exposure actually be flattened instead of being cancelled again.
			continue
		}
		if o.PendingOpposite {
			// A confirmed entry waits for its reduce-only leg. Keep the
			// placeholder even if the leg was not queued yet; deleting it
			// dropped the only record of a real open position.
			continue
		}
		if o.Status == "filling" {
			// A history check is in flight; let it resolve the fill/close.
			continue
		}
		if !o.Submitted {
			delete(g.Orders, cid)
			continue
		}
		if o.ReduceOnly {
			// A take-profit is tied to an actual fill, not to the current
			// plan. It must stay live even when the new band excludes its
			// price; otherwise changing the range would strip protection off
			// an open position and leave the net exposure unmanaged.
			continue
		}
		if wanted[gridOrderKey(o.Side, o.Price, gridRungStep(o, r.Step))] {
			continue
		}
		// Keep the slot tracked in "x" until the cancel is confirmed and the
		// venue history is checked for a fill. Deleting immediately freed the
		// rung while the old order could still fill, or lost a partial fill.
		if o.PrevSlot == "" {
			o.PrevSlot = o.Slot
		}
		o.Slot = "x"
		changed = true
	}
	if changed {
		a.gridKickNextCancel(id)
	}
}

// gridOrderKey identifies a ladder slot without depending on the client id,
// which changes every time an order is replaced.
func gridOrderKey(side string, price, step float64) string {
	return side + "|" + formatGridPrice(price, step)
}

// gridRungKey keys a planned rung with the precision of its own ladder tier.
func gridRungKey(rung gridRung, fallbackStep float64) string {
	step := fallbackStep
	if rung.Step > 0 {
		step = rung.Step
	}
	return gridOrderKey(rung.Side, rung.Price, step)
}

// gridCancelOrder cancels one tracked order and journals it. A missing live
// order is harmless: cancelling by client id is idempotent on every venue.
func (a *application) gridCancelOrder(o *gridOrder, id realIdentity) {
	if o == nil || o.Status == "filling" {
		return
	}
	st := a.autoAccountStateFor(id.Config)
	// When the account snapshot does not list this order yet, cancel by client
	// id only. Copying ClientID into ID made Binance receive orderId=obg... and
	// reject the cancel with -1102, so a just-placed order survived a stop.
	order := trading.Order{ClientID: o.ClientID, Symbol: id.Symbol}
	for _, live := range st.Orders {
		if strings.TrimSpace(live.ClientID) != "" && live.ClientID == o.ClientID {
			order = live
			break
		}
	}
	// Mark the request time before dispatch so a poll during the network call
	// cannot resend the same cancel.
	o.CancelAt = time.Now()
	// A cancel is only complete after the venue accepts it AND history confirms
	// no fill happened in the race. Journaling success up front used to hide
	// rejected cancels and dropping the slot immediately silently lost a fill.
	a.gridJournalOrder(o, lang.T("撤销已提交"))
	a.submitRealAction(realAction{
		Kind: "cancel", Identity: id, Order: order, Auto: true,
		AutoDone: a.gridAutoDone(a.gridAsyncRT(), func(err error, message string) {
			if err != nil {
				o.CancelAt, o.CancelTries = time.Now(), o.CancelTries+1
				a.grid.Error = message
				a.gridJournalOrder(o, message)
				a.gridKickNextCancel(id)
				return
			}
			// The venue accepted the cancel of whatever remained. A fill may
			// have happened just before the cancel reached the venue, so verify
			// history before dropping the slot instead of deleting blindly.
			if cur := a.grid.Orders[o.ClientID]; cur == o {
				if o.PrevSlot == "" {
					o.PrevSlot = o.Slot
				}
				o.Slot = "x"
				o.Status, o.CheckAt = "live", time.Time{}
				o.CancelAt = time.Now()
				a.gridConfirmMissingOrder(o.ClientID, o)
			} else {
				a.gridJournalOrder(o, lang.T("已撤销"))
			}
			a.gridKickNextCancel(id)
		}),
	})
}

// gridKickNextCancel sends the next queued opening-order cancel. Cancels are
// serialized one write at a time through the shared auto-write slot; the
// completion callback kicks the next one, so a stop/settings detach never
// spawns a batch of concurrent cancels that confuse Writing and exposure.
func (a *application) gridKickNextCancel(id realIdentity) {
	if a.autoWriteBusy() {
		return
	}
	g := &a.grid
	for _, o := range g.Orders {
		if o == nil || o.Slot != "x" || o.ReduceOnly || o.PendingOpposite || !o.Submitted {
			continue
		}
		if o.Status == "filling" || o.CancelTries >= 5 {
			continue
		}
		if !o.CancelAt.IsZero() {
			continue
		}
		a.gridCancelOrder(o, id)
		return
	}
}

// gridRetryCancelLeftovers re-sends a cancel for adopted obg* orders whose
// previous cancel failed. A leftover that keeps failing is retried on a bounded
// cadence and surfaced in the status, never left live and forgotten.
func (a *application) gridRetryCancelLeftovers(st *autoAccountState) {
	g := &a.grid
	if st == nil {
		return
	}
	live := map[string]bool{}
	for _, o := range st.Orders {
		if cid := strings.TrimSpace(o.ClientID); cid != "" {
			live[cid] = true
		}
	}
	for cid, o := range g.Orders {
		if o == nil || o.Slot != "x" || o.ReduceOnly || o.PendingOpposite {
			continue
		}
		if o.Status == "filling" {
			// A fill/history check is already in flight.
			continue
		}
		if !live[cid] {
			// Absence from the order list is only meaningful if that snapshot
			// was taken after this order existed. A snapshot from before the
			// submit (or from while the account query is still running) does
			// not prove the venue order is gone; dropping it here abandoned a
			// live order right after the user pressed stop.
			if st.Querying || st.Updated.IsZero() || (!o.PlacedAt.IsZero() && st.Updated.Before(o.PlacedAt)) {
				continue
			}
			// No longer on the venue: verify history before freeing the slot.
			// Even a startup leftover or a cancel with unknown result may have
			// filled instead of disappearing, and that fill needs a TP leg.
			o.Status, o.CheckAt = "filling", time.Time{}
			a.gridConfirmMissingOrder(cid, o)
			continue
		}
		if !o.CancelAt.IsZero() && time.Since(o.CancelAt) < 15*time.Second {
			// Just submitted with its result pending, or a recent failure is
			// still cooling down.
			continue
		}
		if o.CancelTries >= 5 {
			g.Error = lang.F("遗留挂单 %s 多次撤销失败，请到交易所手动处理", cid)
			continue
		}
		a.gridCancelOrder(o, g.Identity)
		return
	}
}

// gridCancelAll sends a cancel for every tracked live OPENING order.
// Reduce-only legs are exempt on every path (stop, breakout, settings edit,
// hedge teardown): cancelling a working take-profit leaves the position bare,
// which is exactly the exposure this engine exists to manage.
func (a *application) gridCancelAll() {
	a.gridCancelAllWith(a.grid.Identity)
}

func (a *application) gridCancelAllWith(id realIdentity) {
	g := &a.grid
	if len(g.Orders) == 0 {
		return
	}
	marked := false
	for cid, o := range g.Orders {
		if o == nil {
			continue
		}
		if o.ReduceOnly {
			// Protection leg: keep it on the venue and in the local ladder.
			// Its fill still audits as a close and no new opening is queued.
			continue
		}
		if o.Base {
			// A submitted base entry is a deliberate standing position. Never
			// cancel it on stop/breakout — it is not part of the grid ladder.
			continue
		}
		if o.Status == "filling" {
			// A history check is already in flight. Let it resolve the fill.
			continue
		}
		if o.PendingOpposite {
			// A confirmed entry has no venue order, but its position is real.
			// Keep the placeholder so cleanup can attach/rebuild its TP leg.
			continue
		}
		if !o.Submitted {
			delete(g.Orders, cid)
			continue
		}
		if o.Slot != "x" {
			if o.PrevSlot == "" {
				o.PrevSlot = o.Slot
			}
			o.Slot = "x"
		}
		marked = true
	}
	if marked {
		a.gridKickNextCancel(id)
	}
}

// gridSeqFromClientID reads the sequence suffix of an obg* id so a restarted
// engine can continue the sequence instead of reusing a client id that is
// still open (or still present in the venue's history) from an earlier run.
//
// New ids end in a fixed gridSeqWidth-digit zero-padded seq, so the parse reads
// exactly that many trailing digits and never folds the rung price embedded in
// the slot (e.g. "b3686") into the counter. Legacy ids written before the
// fixed-width format used a variable-width decimal suffix; those are still
// recognized by taking the whole trailing digit run, with an absurd-value guard
// so an already-inflated id cannot re-seed another oversized sequence.
func gridSeqFromClientID(cid string) int {
	if !strings.HasPrefix(cid, "obg") {
		return 0
	}
	// Fixed-width form: the last gridSeqWidth digits are seq, provided they are
	// all digits and there is a non-digit (or a task/slot boundary) before them.
	if len(cid) > len("obg")+gridSeqWidth {
		tail := cid[len(cid)-gridSeqWidth:]
		if allDigits(tail) {
			if n, err := strconv.Atoi(tail); err == nil && n >= 0 {
				return n
			}
		}
	}
	// Legacy variable-width form: take the whole trailing digit run. Guard the
	// value so a pre-fix inflated id (> gridSeqMax) resets instead of growing.
	i := len(cid)
	for i > len("obg") && cid[i-1] >= '0' && cid[i-1] <= '9' {
		i--
	}
	if i == len(cid) {
		return 0
	}
	n, err := strconv.Atoi(cid[i:])
	if err != nil || n < 0 || n > gridSeqMax {
		return 0
	}
	return n
}

const gridSeqMax = 1_000_000

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// gridCleanStartupOrders cancels leftover obg* orders from a previous process
// before the new ladder is built. The old engine's client ids are reused by
// default after a restart; without this sweep those orders keep trading
// untracked and can be mistaken for fills of the new ladder.
func (a *application) gridCleanStartupOrders(st *autoAccountState, id realIdentity) {
	g := &a.grid
	if st == nil {
		return
	}
	if g.Orders == nil {
		g.Orders = map[string]*gridOrder{}
	}
	// A client id stays unique only if the sequence survives a restart. Live
	// orders alone are not enough: an order that already filled has left the
	// open list but its journal row still carries the obg* id. Seeding only
	// from open orders reused that filled id and overwrote a confirmed fill.
	taskKey := a.gridJournalKey()
	for _, row := range a.autoOrders {
		if row.Key != taskKey {
			continue
		}
		if n := gridSeqFromClientID(row.Sig); n > g.seq {
			g.seq = n
		}
	}
	queued := false
	for _, live := range st.Orders {
		cid := strings.TrimSpace(live.ClientID)
		if !strings.HasPrefix(cid, "obg") {
			continue
		}
		// Two tasks may share one exchange account. Each owns only the ids
		// carrying its own prefix, so a restart sweep cannot cancel another
		// task's live ladder or protection leg. The main task owns every other
		// obg* id, including legacy ids from before multi-task support.
		if !a.gridClientIDInTask(cid, g.TaskID) {
			continue
		}
		if n := gridSeqFromClientID(cid); n > g.seq {
			g.seq = n
		}
		if _, tracked := g.Orders[cid]; tracked {
			continue
		}
		side := strings.ToLower(live.Side)
		o := &gridOrder{
			ClientID: cid, JournalSig: cid, Side: side,
			Price: realValue(live.Price), Amount: live.Amount,
			Status: "live", Submitted: true, PlacedAt: time.Now(),
			ReduceOnly: live.ReduceOnly,
		}
		if live.ReduceOnly {
			// A stale take-profit leg still closes an existing position. Keep
			// it tracked as an adopted close: its fill audits as a close, never
			// queues a new opening leg and does not invent P&L whose entry
			// price is unknown after restart.
			o.Slot = "t"
			o.Adopted = true
			o.PairSig = cid
			o.PairAmount = realValue(live.Amount)
			o.PairPrice = realValue(live.Price)
			o.PairSide = gridBuy
			if side == gridBuy {
				o.PairSide = gridSell
			}
			g.Orders[cid] = o
			continue
		}
		o.Slot = "x"
		// Track every leftover until history confirms whether it filled or
		// was canceled; sends are serialized by gridKickNextCancel.
		g.Orders[cid] = o
		queued = true
	}
	if queued {
		a.gridKickNextCancel(id)
	}
}

// pollGrid runs from the live account's 2s timer, after accounts refresh. It
// is the single place the grid state machine advances. Every write is guarded
// by the same Writing/AutoPending slot as strategy orders, so at most one grid
// order is in flight at a time.
func (a *application) pollGrid() {
	a.gridEnsureTasks()
	if len(a.gridTaskOrder) == 0 {
		a.gridPollOne()
		return
	}
	// A directly assigned a.grid (tests, or a runtime being replaced in place)
	// is not the stored task copy. Poll it as-is so the state the caller set up
	// is advanced instead of a stale snapshot from the task map.
	if rt := a.gridBound; rt != nil && reflect.ValueOf(rt.Orders).Pointer() != reflect.ValueOf(a.grid.Orders).Pointer() {
		a.gridPollOne()
		return
	}
	active := a.gridTasks[a.activeGridTask]
	defer func() {
		if active != nil {
			a.grid, a.gridBound = *active, active
		}
	}()
	order := append([]string(nil), a.gridTaskOrder...)
	n := len(order)
	start := 0
	if n > 0 {
		start = a.gridPollCursor % n
		if start < 0 {
			start = 0
		}
		// Rotate which task polls first each cycle. The write slot is shared,
		// so without rotation a task with many pending rungs could consume
		// every slot and starve sibling tasks for many polls.
		a.gridPollCursor = (start + 1) % n
	}
	for i := 0; i < n; i++ {
		id := order[(start+i)%n]
		rt := a.gridTasks[id]
		if rt == nil {
			continue
		}
		done := a.gridBind(rt)
		a.gridPollOne()
		done()
	}
}

// gridPollOne advances exactly one bound task. All legacy grid code keeps
// reading a.grid, now temporarily bound to that task's runtime.
func (a *application) gridPollOne() {
	g := &a.grid
	// Reconcile the task's audit journal against the venue's own fill history.
	// A restart rebuilds g.Orders only from orders still live on the book, so
	// an entry that already filled and left the book is never revisited by
	// gridReconcileFills and its journal row stays "submitted, awaiting fill"
	// forever — hiding a real trade from both the task record and the running
	// status fill table. This is audit-only: no order is placed or cancelled
	// and no grid/strategy setting is touched. It is throttled per task and
	// makes no API call unless there is a row worth checking.
	a.gridBackfillJournalFills()
	if !g.On {
		// A stopped grid still owns obg* orders from an earlier process or a
		// stop whose cancel was not confirmed. Reconcile once at startup, then
		// keep cleaning them up before any auto re-arm can start a new ladder.
		if !a.gridReconcileStoppedTask() {
			return
		}
		a.gridPollCleanup()
		if !gridDefaults(g.Cfg).AutoStart {
			return
		}
		a.gridAutoProbe()
		return
	}
	if a.autoWriteBusy() {
		return
	}
	if !a.realTrade.On {
		g.Error = lang.T("真实交易已关闭，震荡网格暂停")
		return
	}
	// The identity is frozen when the grid is armed. Re-resolving the current
	// profile here and overwriting g.Identity made "validate the frozen account"
	// compare the edited credentials against themselves, so an account swap
	// silently retargeted a live ladder. Keep the frozen identity and validate
	// it against what is currently on file; any change stops the run.
	id := g.Identity
	if id.Config.ID == "" {
		g.Error = lang.T("账户不可用")
		a.gridStop(g.Error)
		return
	}
	if !a.autoAccountStillValid(id.Config) {
		g.Error = lang.T("启动时的账户已变更，震荡网格已停止")
		a.gridStop(g.Error)
		return
	}
	st := a.autoAccountStateFor(id.Config)
	if !a.autoAccountReady(id.Config) {
		g.Error = lang.T("账户余额未刷新，等待下一次轮询")
		return
	}
	g.Error = ""
	// A restarted grid starts with an empty local ladder. Any obg* order left
	// on the venue belongs to a previous run and would otherwise trade on
	// forever, invisible to the new engine. Sweep it once, and seed the client
	// id sequence past it so a fresh order cannot collide with a stale id.
	// An order-list failure must hold all writes: placing a fresh ladder on an
	// incomplete view risks reusing a still-live id and double exposure.
	if st.OrderErr != "" {
		g.Error = lang.F("当前委托刷新失败，暂停下单以避免与遗留挂单冲突：%s", st.OrderErr)
		return
	}
	if !g.Reconciled {
		g.Reconciled = true
		a.gridCleanStartupOrders(st, id)
	}
	a.gridRetryCancelLeftovers(st)

	// Advance the range on a newly closed bar, or on every poll in manual mode.
	// While a breakout is being waited out, the original band is frozen: the
	// breakout bars would otherwise widen or invalidate it before price comes
	// back, and there would be nothing stable to restore.
	bars := g.feed.snapshot()
	closedT := int64(0)
	if len(bars) > 0 {
		if iv, ok := market.ParseInterval(g.Cfg.Interval); ok {
			closedT = bars[len(bars)-1].T - iv.Ms()
		}
		for _, b := range bars {
			if b.T > closedT {
				closedT = b.T
			}
		}
	}
	newBar := closedT > g.LastBarT
	if !g.Breached {
		if newBar {
			g.LastBarT = closedT
			a.gridUpdateDirection(bars)
			if g.HoldBars > 0 {
				g.HoldBars--
			}
		}
		if g.Cfg.RangeMode == gridManual {
			r, ok := gridManualRange(g.Cfg.ManualLow, g.Cfg.ManualHigh)
			if !ok {
				a.gridStop(lang.T("手动区间无效，震荡网格已停止"))
				return
			}
			g.Range = r
			gridResolveStep(&g.Range, g.Cfg)
		} else if g.HoldBars > 0 {
			// After a breakout recovery the lookback window still contains the
			// breakout candles. Keep the restored band stable until enough new
			// bars have closed, instead of flipping to "no range" one bar later.
			gridResolveStep(&g.Range, g.Cfg)
		} else if newBar || !g.Range.Valid {
			r, ok := gridDetectRange(gridClosedBars(bars), g.Cfg.Lookback, g.Cfg.WidthPct)
			if !ok {
				g.Status = lang.T("未识别到震荡区间，等待行情")
				g.Range.Valid = false
				if len(g.Orders) > 0 {
					// Detach openings like a stop/settings edit, but NEVER wipe
					// the map: doing so dropped live reduce-only protection legs
					// and pending cancels from local tracking.
					a.gridCancelAll()
					g.Cleanup = len(g.Orders) > 0
				}
				a.gridPlacePendingProtections(st)
				return
			}
			g.Range = r
			gridResolveStep(&g.Range, g.Cfg)
		}
		if !g.Range.Valid || g.Range.Step <= 0 {
			g.Status = lang.T("区间或挂单间隔无效")
			return
		}
		// A new bar can shift the band. Orders from the previous plan must not be
		// left hanging at prices the current ladder no longer uses.
		if newBar {
			a.gridPruneLadder(g.Range, g.Cfg, g.Identity)
		}
	}

	// Breakout: cancel the ladder, optionally hedge the net exposure, then
	// either stop (legacy) or wait for a confirmed return to the same band.
	price := a.autoPriceFromState(st, g.Identity.Symbol)
	if gridBreached(g.Range, price) {
		a.gridHandleBreakout(price, st)
		a.gridPlacePendingProtections(st)
		return
	}
	if g.Breached {
		// An unknown hedge result keeps recovery blocked. Re-query by cloid
		// on a slow cadence until the venue reports a fill or a rejection.
		if g.HedgePending {
			a.gridVerifyHedgeUnknown()
		}
		if !a.gridAdvanceRecovery(price) {
			a.gridPlacePendingProtections(st)
			return
		}
		// The feed kept running while the ladder was detached. Advance past the
		// bars we already saw so the restored band is not re-detected from a
		// window still dominated by the breakout.
		g.LastBarT = closedT
		g.HoldBars = gridDefaults(g.Cfg).Lookback
	}

	// A position that predates this run still needs a take-profit. Without it
	// a residual long sits at the net cap and blocks every new ladder order.
	a.gridAdoptExistingExposure(st)

	// The standing base is opened once per run, before the ladder fills out, so
	// the mid zone always carries exposure instead of sitting flat.
	if a.gridEnsureBase(st) {
		return
	}

	// Reconcile fills: an order we placed that is no longer live on the
	// exchange has either filled or been cancelled. Both free the slot; a fill
	// also queues one opposite order one step away.
	a.gridReconcileFills(st)

	// A rung placed on the previous closed bar may have been crossed by the
	// live quote. Drop it now instead of letting the venue take it at market.
	if a.gridReanchorCrossedOpenings(st, price) {
		return
	}

	// Place at most one order per poll to respect the shared write slot.
	if a.gridPlaceNext(st) {
		return
	}

	buys, sells := gridPlanPrices(g.Range, g.Cfg.Levels, g.gridEffectiveDirection())
	dirLabel := gridDirectionLabel(g.gridEffectiveDirection())
	dirSource := lang.T("自动识别")
	if gridDefaults(g.Cfg).DirectionMode == gridDirManual {
		dirSource = lang.T("手动指定")
	}
	extra := ""
	if g.Cfg.CenterMicro {
		mb, ms := gridMicroPrices(g.Range)
		extra = lang.F(" · 中轴微档 %d 买 / %d 卖", len(mb), len(ms))
	}
	if q := gridBaseQty(g.Cfg); q > 0 {
		extra += lang.F(" · 常驻底仓 %s %s", gridBaseSide(g.Cfg, g.gridEffectiveDirection()), strconv.FormatFloat(q, 'f', -1, 64))
	}
	g.Status = lang.F("方向 %s（%s） · 区间 %s–%s · 中线 %s · 间隔 %s · %d 买 / %d 卖 · %d 挂单%s",
		dirLabel, dirSource,
		formatGridPrice(g.Range.Low, g.Range.Step), formatGridPrice(g.Range.High, g.Range.Step),
		formatGridPrice(g.Range.Mid, g.Range.Step), formatGridPrice(g.Range.Step, g.Range.Step),
		len(buys), len(sells), g.liveCount(), extra)
}

// autoPriceFromState prefers a live quote, then the position mark price.
func (a *application) autoPriceFromState(st *autoAccountState, symbol string) float64 {
	if q, ok := a.quotes[a.grid.Cfg.Symbol]; ok && validPrice(q.Last) {
		return q.Last
	}
	for _, p := range st.Positions {
		if p.Symbol == symbol && validPrice(realValue(p.MarkPrice)) {
			return realValue(p.MarkPrice)
		}
	}
	return 0
}

// gridBackfillJournalFills reconciles a task's audit journal with the venue's
// own fill history. A restart rebuilds g.Orders only from orders still live on
// the venue; an entry that filled and left the open list before the restart is
// therefore never revisited by gridReconcileFills, and its journal row stays
// "挂单已提交，等待成交" with no HasFill. Both the task record's filled filter
// and the running-status fill table then hide a real trade. Here we query the
// history once per throttle window and confirm every submitted row whose client
// id appears there with a non-zero quantity. It is idempotent (already
// confirmed rows are skipped) and audit-only: it never places or cancels an
// order, never books P&L we cannot reconstruct, and never changes a setting.
func (a *application) gridBackfillJournalFills() {
	g := &a.grid
	if g.Identity.Config.ID == "" {
		return
	}
	a.gridBackfillTaskJournal(g.FillBackfillAt, func(t time.Time) { g.FillBackfillAt = t }, a.gridJournalKey(), g.Identity)
}

// gridBackfillAllTaskJournals confirms historical fills for every configured
// grid at startup. The live-trading toolbar is not persisted, so the grid poll
// (and with it gridBackfillJournalFills) may not run after a restart even
// though the journal still shows last session's submitted rows. Resolution
// uses the saved task config, so this audit-only sweep works with the toolbar
// closed and never depends on a run being armed.
func (a *application) gridBackfillAllTaskJournals() {
	a.gridEnsureTasks()
	for _, taskID := range a.gridTaskOrder {
		cfg, ok := a.gridTaskConfigs[taskID]
		if !ok {
			continue
		}
		cfg = gridDefaults(cfg)
		if strings.TrimSpace(cfg.Symbol) == "" || strings.TrimSpace(cfg.AccountID) == "" {
			continue
		}
		id, err := a.gridIdentity(cfg)
		if err != nil {
			continue
		}
		rt := a.gridTasks[taskID]
		var last time.Time
		set := func(t time.Time) {
			if rt != nil {
				rt.FillBackfillAt = t
			}
		}
		if rt != nil {
			last = rt.FillBackfillAt
		}
		key := gridJournalKey
		if rt != nil && rt.TaskID != "" && rt.TaskID != gridMainTaskID {
			key = gridJournalKey + "-" + rt.TaskID
		} else if taskID != "" && taskID != gridMainTaskID {
			key = gridJournalKey + "-" + taskID
		}
		a.gridBackfillTaskJournal(last, set, key, id)
	}
}

// gridBackfillTaskJournal performs the actual reconciliation for one journal
// key. last/set are the per-task throttle timestamp and its setter; the
// callback carries the journal key and identity explicitly so a startup sweep
// never depends on which task happens to be bound in a.grid.
func (a *application) gridBackfillTaskJournal(last time.Time, set func(time.Time), key string, id realIdentity) {
	if !last.IsZero() && time.Since(last) < gridFillBackfillEvery {
		return
	}
	if id.Config.ID == "" {
		return
	}
	a.loadAutoOrders()
	// Only rows that are still waiting for a fill need a history lookup. A
	// submitted row carries its client id in Sig and a positive order amount.
	var sigs []string
	for _, o := range a.autoOrders {
		if o.Key != key || o.HasFill || o.Amount <= 0 || o.Sig == "" {
			continue
		}
		if !strings.Contains(o.Status, lang.T("挂单已提交")) && !strings.Contains(o.Status, lang.T("下单结果未知，按原编号核对中")) {
			continue
		}
		sigs = append(sigs, o.Sig)
	}
	set(time.Now())
	if len(sigs) == 0 {
		return
	}
	client, err := a.tradingClient(id.Config)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.spawn(func() {
		defer cancel()
		history, herr := client.Orders(ctx, id.Symbol, true)
		if herr != nil || len(history) == 0 {
			return
		}
		// a.autoOrders is shared across tasks; its updates are keyed by Sig and
		// never touch exchange state, so no task rebinding is required here.
		a.post(func() { a.gridApplyJournalFillBackfill(key, id.Config.Exchange, sigs, history) })
	})
}

// gridApplyJournalFillBackfill writes exchange-confirmed fill fields onto the
// journal rows that were submitted by this task and whose client id matches a
// fill in the venue's history. Hyperliquid echoes a hashed cloid, so matching
// goes through gridSameClientID rather than a raw string compare. A repeated
// history check is safe: rows already carrying a fill are skipped, and an
// upsert by (key, sig) keeps one auditable row per order.
func (a *application) gridApplyJournalFillBackfill(key string, exchange trading.Exchange, sigs []string, history []trading.Order) {
	// Match once for each pending row. A valid fill needs a non-zero quantity;
	// a status saying "filled" with no size must stay unconfirmed.
	type hit struct {
		price, qty float64
		time       string
	}
	matched := make(map[string]hit, len(sigs))
	for _, sig := range sigs {
		for i := range history {
			o := &history[i]
			if realValue(o.Filled) <= 0 || !gridSameClientID(exchange, sig, o.ClientID) {
				continue
			}
			price := realValue(o.AvgPrice)
			if price <= 0 {
				price = realValue(o.Price)
			}
			matched[sig] = hit{price: price, qty: realValue(o.Filled), time: o.Time}
			break
		}
	}
	if len(matched) == 0 {
		return
	}
	changed := false
	for i := range a.autoOrders {
		o := &a.autoOrders[i]
		if o.Key != key || o.HasFill {
			continue
		}
		h, ok := matched[o.Sig]
		if !ok {
			continue
		}
		o.HasFill = true
		o.FillPrice = h.price
		if o.FillPrice <= 0 {
			o.FillPrice = o.Price
		}
		o.FillTime = h.time
		if h.qty > 0 {
			o.Amount = h.qty
		}
		// Keep the exchange-hosted-TP note in the status; only the fill verb
		// changes so gridExchangeConfirmed recognises the row.
		o.Status = gridBackfillFillStatus(o.Status)
		changed = true
	}
	if changed {
		a.sortAutoOrders()
		a.saveAutoOrders()
	}
}

// gridBackfillFillStatus turns a submitted row's status into a confirmed-fill
// status while preserving the "exchange hosts the take-profit" annotation and
// its price. It recognises the plain, unknown-outcome and venue-TP submit
// strings in the active language; anything else becomes a plain "已成交".
func gridBackfillFillStatus(prior string) string {
	filled := lang.T("已成交")
	if prior == lang.T("挂单已提交，等待成交") || prior == lang.T("下单结果未知，按原编号核对中") {
		return filled
	}
	// The venue-TP submit string is "…托管 <price>（<cid>），等待成交". Format
	// it with unique sentinels, then read back the span the price occupied in
	// this language so the note can be rebuilt in the filled form.
	const mark = "\x00"
	tpl := lang.F("挂单已提交，止盈由交易所托管 %s（%s），等待成交", mark, mark)
	first, last := strings.Index(tpl, mark), strings.LastIndex(tpl, mark)
	if first < 0 || last <= first {
		return filled
	}
	prefix, suffix := tpl[:first], tpl[last+len(mark):]
	if !strings.HasPrefix(prior, prefix) || !strings.HasSuffix(prior, suffix) {
		return filled
	}
	body := strings.TrimSuffix(strings.TrimPrefix(prior, prefix), suffix)
	sep := tpl[first+len(mark) : last]
	if sep != "" {
		if i := strings.Index(body, sep); i >= 0 {
			body = body[:i]
		}
	}
	if body == "" {
		return filled
	}
	return lang.F("已成交，止盈由交易所托管 %s", body)
}

// gridReconcileFills matches tracked orders against the exchange's open order
// list. A freshly dispatched order first gets a grace window; once absent, its
// history is checked before we treat it as a fill. An external cancel must not
// queue a phantom opposite leg and open an unintended position.
func (a *application) gridReconcileFills(st *autoAccountState) {
	g := &a.grid
	// Find a venue order by the locally tracked client id. Hyperliquid echoes a
	// hashed cloid, so iterate with normalized comparison instead of a map
	// lookup keyed by the raw id.
	findLive := func(cid string) (trading.Order, bool) {
		for _, o := range st.Orders {
			if gridSameClientID(g.Identity.Config.Exchange, cid, o.ClientID) {
				return o, true
			}
		}
		return trading.Order{}, false
	}
	for cid, go_ := range g.Orders {
		// "x" is an adopted leftover whose cancel is managed by the sweep
		// and retry path, never a fill candidate of the new ladder.
		if go_ == nil || go_.Slot == "h" || go_.Slot == "x" || go_.Status == "filling" || !go_.Submitted || go_.PendingOpposite {
			continue
		}
		if snap, stillLive := findLive(cid); stillLive {
			go_.SeenLive = true
			if f := realValue(snap.Filled); f > go_.SnapFilled+1e-9 {
				go_.SnapFilled = f
				// A partially filled order that is still on the open list still
				// has a live remainder on the venue. Treating it as complete
				// here queued a TP for the filled slice while the rest could
				// fill later untracked. Only confirm early when the snapshot
				// reports the whole order quantity filled; otherwise wait until
				// the order leaves the open list (fill complete or cancel).
				want := realValue(go_.Amount)
				if v := realValue(snap.Amount); v > 0 {
					want = v
				}
				if want <= 0 || f+1e-9 >= want {
					a.gridConfirmMissingOrder(cid, go_)
				}
			}
			continue
		}
		// The order vanished from the venue's open list. Once it was observed
		// live at least once the placement grace is no longer needed: the only
		// reason it disappeared is a fill or cancel, which the history check
		// resolves. Before that first sighting keep the grace, so a snapshot
		// that has not yet caught up with a fresh submit is not read as a fill.
		if !go_.SeenLive && time.Since(go_.PlacedAt) < gridFillGrace {
			continue
		}
		a.gridConfirmMissingOrder(cid, go_)
	}
}

// gridConfirmMissingOrder asks the venue whether an order that vanished from
// the open list really filled. The slot stays occupied while the query runs,
// so the same rung is never re-placed during the check.
func (a *application) gridConfirmMissingOrder(cid string, o *gridOrder) {
	if !o.CheckAt.IsZero() && time.Since(o.CheckAt) < 8*time.Second {
		return
	}
	o.CheckAt, o.Status = time.Now(), "filling"
	client, err := a.tradingClient(a.grid.Identity.Config)
	if err != nil {
		o.Status, o.CheckAt = "live", time.Time{}
		a.grid.Error = err.Error()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	symbol, id := a.grid.Identity.Symbol, a.grid.Identity
	// Capture the task runtime now, while a.grid is still bound to this task.
	// Resolving it inside the spawned goroutine read whichever task happened
	// to be selected by the time the history query returned, so a background
	// task's check wrote its result into another task and left its own order
	// stuck in "filling" forever.
	rt := a.gridAsyncRT()
	a.spawn(func() {
		defer cancel()
		history, herr := client.Orders(ctx, symbol, true)
		a.gridPost(rt, func() { a.gridResolveMissingOrder(cid, id, herr, history) })
	})
}

// gridReleaseEntry frees the rung an opposite leg was closing. A cancelled or
// rejected take-profit order must not leave the entry rung reserved forever.
func (a *application) gridReleaseEntry(cid string) {
	if cid == "" {
		return
	}
	if entry := a.grid.Orders[cid]; entry != nil && entry.PendingOpposite {
		delete(a.grid.Orders, cid)
	}
}

func (a *application) gridResolveMissingOrder(cid string, id realIdentity, err error, history []trading.Order) {
	g := &a.grid
	o := g.Orders[cid]
	// A fill check that started while the engine was live must finish even if
	// the operator stopped it in the meantime. Dropping the callback here made
	// a stop-time fill invisible: no P&L, no opposite leg, no audit entry.
	// The identity still has to match the frozen account that placed it.
	if o == nil || o.Status != "filling" || trading.ProfileID(g.Identity.Config) != trading.ProfileID(id.Config) {
		return
	}
	if err != nil {
		o.Status, o.CheckAt = "live", time.Time{}
		// A fill check whose history query failed must return to the cleanup
		// slot (whether stopped or active). Leaving it in an old ladder slot
		// meant cleanup no longer reconciled or retried it, stranding the order.
		if o.Slot == "x" || (!g.On && g.Cleanup) {
			o.Slot, o.CheckAt = "x", time.Now()
			if o.CancelAt.IsZero() {
				o.CancelAt = time.Now()
			}
		}
		g.Error = err.Error()
		return
	}
	var found *trading.Order
	for i := range history {
		if gridSameClientID(g.Identity.Config.Exchange, cid, history[i].ClientID) {
			found = &history[i]
			break
		}
	}
	if found == nil {
		delete(g.Orders, cid)
		a.gridReleaseEntry(o.EntryCID)
		if o.Slot == "x" {
			a.gridJournalOrder(o, lang.T("已撤销"))
		} else {
			a.gridJournalOrder(o, lang.T("交易所无此订单，未补单"))
		}
		return
	}
	// A status string alone is not a fill. Some venues report a filled state
	// with an empty quantity (or with the quantity on a different field); a
	// zero-quantity "fill" would queue a phantom opposite order and open an
	// unhedged position. Retry briefly, then give up visibly.
	filledQty := realValue(found.Filled)
	if filledQty <= 0 {
		statusFilled := strings.Contains(strings.ToLower(found.Status), "fill") ||
			strings.Contains(strings.ToLower(found.Status), "done")
		if statusFilled && o.CheckTries < 3 {
			o.CheckTries++
			o.Status, o.CheckAt = "live", time.Time{}
			return
		}
		delete(g.Orders, cid)
		a.gridReleaseEntry(o.EntryCID)
		fs := strings.ToLower(found.Status)
		if o.Slot == "x" || strings.Contains(fs, "cancel") || strings.Contains(fs, "expire") || strings.Contains(fs, "reject") {
			a.gridJournalOrder(o, lang.T("已撤销"))
		} else {
			a.gridJournalOrder(o, lang.T("交易所未回传成交量，未补单"))
		}
		return
	}
	fillPrice := realValue(found.AvgPrice)
	if fillPrice <= 0 {
		fillPrice = realValue(found.Price)
	}
	if fillPrice <= 0 {
		fillPrice = o.Price
	}
	// Only now — after the venue's history confirmed a non-zero fill — is this
	// row a real trade rather than a local submit/cancel event.
	o.FillPrice, o.FillTime, o.HasFill = fillPrice, found.Time, true
	o.Amount = formatGridCloseQty(filledQty)
	o.CheckTries = 0
	if o.Base {
		// The standing base is a holding, not a grid cycle. Its fill must not
		// queue a take-profit that would immediately flatten it. The venue's
		// position snapshot from the next poll confirms we actually hold it.
		o.ClosedQty = filledQty
		delete(g.Orders, cid)
		g.BasePlaced = true
		g.FailStreak = 0
		a.gridJournalOrder(o, lang.F("常驻底仓成交 %s @ %s", o.Amount, formatGridPrice(fillPrice, g.Range.Step)))
		return
	}
	if o.Adopted {
		// The real cost basis of a pre-existing position is unknown. Booking a
		// synthetic profit against the mark price would be misleading, and a
		// closing fill must never queue a fresh opening leg.
		o.ClosedQty = filledQty
		delete(g.Orders, cid)
		g.FailStreak = 0
		a.gridJournalOrder(o, lang.F("已有持仓止盈成交 %s", formatGridPrice(fillPrice, g.Range.Step)))
		return
	}
	if o.PairSig != "" {
		// A take-profit leg may be partially filled before the venue cancels
		// it. Only the newly confirmed quantity may be booked: a repeated
		// history check reports the same cumulative fill again, and booking it
		// twice would invent profit. Everything still unfilled keeps the entry
		// rung reserved and gets a fresh closing leg with a new client id —
		// the venue id that was just cancelled must never be reused.
		increment := filledQty - o.ClosedQty
		if increment < 0 {
			increment = 0
		}
		if increment > 1e-12 {
			pnl, ok := autoOrderPnL(o.PairPrice, fillPrice, increment, "long")
			if ok && o.PairSide == gridSell {
				pnl = -pnl
			}
			o.PnL, o.HasPnL = pnl, ok
			o.Fee = gridOrderFee(g.Cfg, o.PairPrice, fillPrice, increment)
			if entry := g.Orders[o.EntryCID]; entry != nil {
				entry.ClosedQty += increment
			}
			a.gridJournalOrder(o, lang.T("已成交"))
		}
		o.ClosedQty = filledQty
		remaining := o.PairAmount - filledQty
		delete(g.Orders, cid)
		if remaining > 1e-9 {
			// Partial close: re-arm the rest. The entry placeholder stays
			// PendingOpposite with a closed quantity, so the next poll will
			// still reserve its rung and rebuild the leg if this queue was
			// blocked by the live-order cap.
			a.gridQueueRemainingClose(o, fillPrice, remaining)
			return
		}
		// Only a fully closed cycle clears the rejection streak. Clearing it
		// on a partial close let a half-filled leg reset the guard while real
		// exposure was still open.
		g.FailStreak = 0
		a.gridReleaseEntry(o.EntryCID)
		return
	}
	// Keep the confirmed entry in the ladder as a local placeholder. The rung
	// stays reserved until its take-profit leg resolves, so the next poll can
	// never place a second identical opening order on top of an open position.
	if o.Slot == "x" && o.PrevSlot != "" {
		o.Slot = o.PrevSlot
	}
	o.Status, o.PendingOpposite, o.Submitted = "pending", true, true
	if o.VenueTP > 0 {
		// The venue already holds the closing leg (atomic bracket). Track it as
		// an already-submitted local "t" row so the normal fill/P&L/rung-release
		// path applies, but never dispatch it — doing so would double the exit.
		g.seq++
		leg := &gridOrder{
			Slot: "t", ClientID: o.VenueTPClient, JournalSig: o.VenueTPClient,
			Side: gridOppositeSide(o.Side), Price: o.VenueTP, Amount: formatGridCloseQty(filledQty),
			ReduceOnly: true, Status: "live", Submitted: true, PlacedAt: time.Now(),
			PairSig: sigOf(o), PairSide: o.Side, PairPrice: fillPrice, PairAmount: filledQty,
			EntryCID: o.ClientID,
		}
		g.Orders[leg.ClientID] = leg
		a.gridJournalOrder(o, lang.F("已成交，止盈由交易所托管 %s", formatGridPrice(o.VenueTP, g.Range.Step)))
		return
	}
	a.gridJournalOrder(o, lang.T("已成交"))
	a.gridQueueOpposite(o, fillPrice, *found, cid)
	if !g.On {
		// The engine is stopped but the position is real. The queued leg is
		// reduce-only and is dispatched by the cleanup loop, never as a new
		// opening rung. Surface it so the operator sees why an order appeared
		// after pressing stop.
		g.Status = lang.F("停止期间网格单已成交 %s，正在补挂止盈保护", formatGridPrice(fillPrice, g.Range.Step))
	}
}

// gridOppositeSide returns the closing side for an entry side.
func gridOppositeSide(side string) string {
	if side == gridBuy {
		return gridSell
	}
	return gridBuy
}

// sigOf returns the stable journal signature of an entry order.
func sigOf(o *gridOrder) string {
	if s := strings.TrimSpace(o.JournalSig); s != "" {
		return s
	}
	return o.ClientID
}

// gridQueueOpposite adds the take-profit leg for a filled grid order, unless
// the ladder is already at its order cap. The new order keeps the entry leg's
// identity so its eventual fill can be recorded as a realized grid cycle.
func (a *application) gridQueueOpposite(filled *gridOrder, fillPrice float64, exchange trading.Order, entryCID string) {
	g := &a.grid
	if g.Range.Step <= 0 {
		return
	}
	// Protection legs are deliberately not blocked by the order cap: an
	// opening fill must always get its reduce-only leg, even while cancelled
	// leftovers are still being cleaned out.
	for _, q := range g.Orders {
		if q != nil && q.EntryCID == entryCID && entryCID != "" {
			return
		}
	}
	wasBuy := filled.Side == gridBuy
	// A placeholder with a partial close must rebuild only the remaining
	// quantity, or a cancelled partial leg would re-close an already closed
	// slice and leave the rest unwound.
	pairAmount := realValue(filled.Amount)
	if pairAmount <= 0 {
		pairAmount = filled.PairAmount
	}
	if filled.ClosedQty > 0 {
		pairAmount -= filled.ClosedQty
	}
	if pairAmount <= 1e-9 {
		return
	}
	// Size the take-profit from the price the venue actually gave us, not from
	// the planned rung. A better fill must not make the closing leg further
	// away and therefore less likely to complete the cycle.
	px := gridOppositePrice(fillPrice, gridRungStep(filled, g.Range.Step), wasBuy)
	if px <= 0 {
		return
	}
	side := gridSell
	if !wasBuy {
		side = gridBuy
	}
	sig := strings.TrimSpace(filled.JournalSig)
	if sig == "" {
		sig = filled.ClientID
	}
	g.seq++
	o := &gridOrder{
		Slot: "t", Side: side, Price: px, ReduceOnly: true, Status: "live",
		PairSig: sig, PairSide: filled.Side, PairPrice: fillPrice,
		PairAmount: pairAmount, Amount: formatGridCloseQty(pairAmount),
		PlacedAt: time.Now(), EntryCID: entryCID, RungStep: gridRungStep(filled, g.Range.Step),
	}
	o.ClientID = a.gridNewClientID(o.Slot, g.seq)
	o.JournalSig = o.ClientID
	g.Orders[o.ClientID] = o
}

// gridMinNotionalFor returns the venue's minimum order value. Only Hyperliquid
// enforces a $10 floor that also applies to reduce-only partial closes (with
// an exemption for closing the whole position); other venues enforce their own
// lot rules at the trading layer, so no promotion is needed there.
func gridMinNotionalFor(ex trading.Exchange) float64 {
	if ex == trading.Hyperliquid {
		return gridMinCloseNotional
	}
	return 0
}

// gridTailClose is the decision for a reduce-only closing leg whose quantity
// may be a sub-minimum-notional tail. Hyperliquid rejects any order under $10
// — including a partial close — but exempts a single order that flattens the
// whole position. Fields:
//
//	qty         quantity to actually submit
//	cancelLocal drop same-direction local close legs first (then qty closes all)
//	skip        do not submit this leg at all (covered by venue TP, or dust)
//	promoted    whether the tail was promoted to a full close
type gridTailClose struct {
	qty         float64
	cancelLocal bool
	skip        bool
	promoted    bool
}

// gridDecideTailClose resolves what to do with a small closing tail.
//
// Inputs: remaining (the tail size), price (the limit price used for the
// notional check), netQty (the signed net position), venueClose (quantity held
// by exchange-hosted protective legs), localClose (quantity held by local,
// cancellable same-direction reduce-only legs).
//
// Safety: a reduce-only order can never open a reverse position, so replacing
// several local close legs with one full-size close can at worst be rejected
// by the venue — it cannot create new exposure. Exchange-hosted (VenueTP)
// legs cannot be cancelled locally, so when one already covers the position we
// drop the redundant tail instead of doubling the close.
func gridDecideTailClose(ex trading.Exchange, remaining, price, netQty, venueClose, localClose float64) gridTailClose {
	d := gridTailClose{qty: remaining}
	min := gridMinNotionalFor(ex)
	if min <= 0 || remaining <= 0 || price <= 0 || remaining*price >= min {
		return d
	}
	full := mathAbs(netQty)
	// A venue-hosted protective leg already closes the position; adding a local
	// tail would either be rejected or double the close. Drop it.
	if venueClose >= full-1e-9 {
		d.skip = true
		return d
	}
	// Hyperliquid exempts a single order that closes the whole position from
	// the $10 floor, so even a sub-$10 full position can always be flattened.
	// Promote the tail to the full net size. reduce-only guarantees no reverse
	// position can be opened if a cancelled leg filled in the race.
	if full <= remaining+1e-12 {
		// remaining already equals the whole position: a single close at this
		// size is exactly the exempted "close whole position" order.
		d.qty = full
		d.promoted = true
		return d
	}
	d.qty = full
	d.promoted = true
	d.cancelLocal = localClose > 1e-9
	return d
}

// gridQueueRemainingClose re-arms a fresh reduce-only leg for the part of an
// opening fill that a cancelled take-profit did not close. It carries a NEW
// client id (the old one is already on the venue's history) and links back to
// the same entry so the rung stays reserved until the whole position is flat.
func (a *application) gridQueueRemainingClose(closed *gridOrder, fillPrice, remaining float64) {
	g := &a.grid
	if closed == nil || remaining <= 0 || g.Range.Step <= 0 {
		return
	}
	// Do not drop a partial-close remainder because of the order cap: the
	// position is already open and must keep a closing leg.
	wasBuy := closed.PairSide == gridBuy
	px := gridOppositePrice(fillPrice, gridRungStep(closed, g.Range.Step), wasBuy)
	if px <= 0 {
		return
	}
	side := gridSell
	if !wasBuy {
		side = gridBuy
	}
	sig := strings.TrimSpace(closed.PairSig)
	if sig == "" {
		sig = closed.ClientID
	}
	g.seq++
	o := &gridOrder{
		Slot: "t", Side: side, Price: px, ReduceOnly: true, Status: "live",
		PairSig: sig, PairSide: closed.PairSide, PairPrice: closed.PairPrice,
		PairAmount: remaining, Amount: formatGridCloseQty(remaining),
		EntryCID: closed.EntryCID, PlacedAt: time.Now(), RungStep: gridRungStep(closed, g.Range.Step),
	}
	o.ClientID = a.gridNewClientID(o.Slot, g.seq)
	o.JournalSig = o.ClientID
	g.Orders[o.ClientID] = o
}

// gridReanchorCrossedOpenings cancels opening rungs that the live quote has
// crossed since they were placed. A range is derived from closed bars, so a
// fast move can leave a sell limit below (or a buy limit above) the market;
// holding it lets the venue fill it as a marketable limit and pile on
// exposure. Reduce-only legs are exempt — crossing is how they close.
func (a *application) gridReanchorCrossedOpenings(st *autoAccountState, price float64) bool {
	g := &a.grid
	if st == nil || price <= 0 || g.Range.Step <= 0 || g.Breached || g.HedgePending {
		return false
	}
	for _, o := range g.Orders {
		if o == nil || o.ReduceOnly || o.Slot == "h" || o.Slot == "x" || o.Slot == "t" || o.Slot == "a" {
			continue
		}
		if o.Base {
			continue
		}
		if !o.Submitted || o.Status != "live" || o.PendingOpposite || o.HasFill {
			continue
		}
		if !gridOpeningCrossesLive(o.Side, o.Price, price, gridRungStep(o, g.Range.Step)) {
			continue
		}
		key := gridOrderKey(o.Side, o.Price, gridRungStep(o, g.Range.Step))
		if g.FailAt == nil {
			g.FailAt = map[string]time.Time{}
		}
		// Cool the crossed price for a full cycle; otherwise the next poll
		// would immediately re-place the same marketable limit.
		g.FailAt[key] = time.Now()
		if o.PrevSlot == "" {
			o.PrevSlot = o.Slot
		}
		o.Slot = "x"
		o.CancelAt = time.Now()
		a.gridCancelOrder(o, g.Identity)
		g.Status = lang.F("价格 %s 已穿越挂单档位，已撤销并将按现价重挂", formatGridPrice(price, g.Range.Step))
		return true // one write per poll
	}
	return false
}

// gridPlaceNext places one pending opposite leg, or fills out the initial
// ladder if nothing is pending. Returns true when an order write was sent.
func (a *application) gridPlaceNext(st *autoAccountState) bool {
	g := &a.grid
	// A confirmed entry whose opposite leg could not be queued earlier (the
	// venue cap was full) must still get its closing leg once a slot frees.
	for _, o := range g.Orders {
		if o == nil || !o.PendingOpposite {
			continue
		}
		if o.VenueTP > 0 {
			// The venue hosts the closing leg; never rebuild a local one.
			continue
		}
		hasLeg := false
		for _, q := range g.Orders {
			if q != nil && q.EntryCID == o.ClientID {
				hasLeg = true
				break
			}
		}
		if !hasLeg {
			// A take-profit that the venue just rejected is cooling down on
			// this rung. Keep the entry reserved but do not rebuild the leg
			// yet: rebuilding every 2s would hammer a rejecting venue and,
			// worse, re-open the rung so a partial fill can pile on exposure.
			if gridRungCooling(g, gridOrderKey(o.Side, o.Price, gridRungStep(o, g.Range.Step))) {
				continue
			}
			a.gridQueueOpposite(o, o.FillPrice, trading.Order{}, o.ClientID)
		}
	}
	for _, o := range g.Orders {
		if o != nil && !o.Submitted {
			return a.gridDispatch(o, st)
		}
	}
	if g.liveCount() >= gridMaxLive(g.Cfg) {
		return false
	}
	// An auto range is derived from CLOSED bars, so it can lag a fast market.
	// Without this guard a sell rung already below the live price (or a buy
	// rung already above it) is a marketable limit: the venue fills it at the
	// current price instead of the planned spread, which is what produced a
	// burst of shorts all at the same market price. Only opening rungs are
	// filtered; reduce-only take-profit legs are dispatched above and must
	// still be allowed to cross when they need to close exposure.
	live := a.autoPriceFromState(st, g.Identity.Symbol)
	rungs := gridLadderRungs(g.Range, g.Cfg.Levels, g.gridEffectiveDirection(), g.Cfg.CenterMicro)
	existing := map[string]bool{}
	for _, o := range g.Orders {
		if o != nil {
			existing[gridOrderKey(o.Side, o.Price, gridRungStep(o, g.Range.Step))] = true
		}
	}
	// Micro rungs are first: they cover the mid where price dwells most. Each
	// rung keeps its own precision for the key, the live-price guard and the
	// eventual take-profit distance (stored on the order as RungStep).
	for _, rung := range rungs {
		step := gridRungStep(&gridOrder{RungStep: rung.Step}, g.Range.Step)
		key := gridRungKey(rung, g.Range.Step)
		if existing[key] || gridRungCooling(g, key) || gridOpeningCrossesLive(rung.Side, rung.Price, live, step) {
			continue
		}
		slotPrefix := "b"
		if rung.Side == gridSell {
			slotPrefix = "s"
		}
		if rung.Step > 0 {
			slotPrefix += "m"
		}
		o := &gridOrder{Slot: slotPrefix + formatGridPrice(rung.Price, step), Side: rung.Side,
			Price: rung.Price, Status: "live", RungStep: rung.Step}
		if a.gridDispatch(o, st) {
			return true
		}
		// A rejected rung must not stop this pass: the opposite side may be the
		// one that reduces exposure and is still allowed at the net cap.
	}
	return false
}

// gridRungCooling suppresses an immediate retry of a rung the venue just
// rejected. Without it a failed order is removed from the local ladder and
// re-sent on the next 2s poll, forever.
func gridRungCooling(g *gridRuntime, key string) bool {
	if g.FailAt == nil {
		return false
	}
	at := g.FailAt[key]
	return !at.IsZero() && time.Since(at) < 60*time.Second
}

// gridDispatch submits one limit order through the shared action pipeline,
// keeping the stable client id so fills can be matched back to this slot.
func (a *application) gridDispatch(o *gridOrder, st *autoAccountState) bool {
	g := &a.grid
	amount := ""
	// A take-profit leg must close exactly the quantity its opening leg
	// filled. Re-sizing it from the current balance would leave a residual
	// exposure whenever the balance or leverage changed between the two fills.
	if o.ReduceOnly && o.PairAmount > 0 {
		// PairAmount comes from a filled quantity parsed back off the wire
		// (e.g. 0.009999999999999998 for a 0.01 fill). Never forward that
		// binary-float tail: Binance rejects it with -1111 and the position
		// keeps running with no closing leg.
		amount = formatGridCloseQty(o.PairAmount)
	} else {
		var note string
		amount, note = a.gridLotSize(g.Cfg, st, g.Identity.Symbol, o.Price)
		if amount == "" || realValue(amount) <= 0 {
			g.Error = note
			if g.Error == "" {
				g.Error = lang.T("每档下单数量无效")
			}
			return false
		}
	}
	amount = strings.TrimSpace(amount)
	// Net exposure must stay bounded by the configured ladder. Without this,
	// a run where only one side fills keeps opening new positions while the
	// opposite legs sit unfilled, exactly as a one-sided trend does. Check
	// before allocating a client id or tracking the slot: a rejected order
	// must leave no local state behind.
	if !o.ReduceOnly {
		if st == nil || strings.TrimSpace(st.PositionErr) != "" {
			// Without a trustworthy position snapshot the net exposure cap is
			// unknown; refusing new opening rungs is safer than over-committing.
			g.Error = lang.T("持仓刷新失败，暂停开仓以免超过净敞口上限")
			return false
		}
		qty := realValue(amount)
		long, short := gridPositionTotals(g.Identity, st)
		net := long - short
		// Only orders that grow the current net direction consume the cap. A
		// sell into a net long (or a buy into a net short) can only reduce the
		// exposure; if the venue cancels it, the old exposure is unchanged.
		// Blocking those orders was why a residual long froze the whole
		// ladder while its sell side sat empty.
		if gridSideIncreasesExposure(net, o.Side) {
			pending := 0.0
			for _, q := range g.Orders {
				if q == nil || q.ReduceOnly || q.Slot == "h" ||
					q.PendingOpposite || q.Status == "filling" {
					continue
				}
				if !gridSideIncreasesExposure(net, q.Side) {
					continue
				}
				if pq := realValue(q.Amount); pq > 0 {
					pending += pq
				}
			}
			worst := mathAbs(net) + pending + qty
			levels := gridDefaults(g.Cfg).Levels
			if g.Cfg.CenterMicro {
				levels += 2 // two extra inner rungs per side
			}
			capQty := float64(levels) * qty
			// The standing base is a deliberate holding, not a ladder rung. It
			// consumes its own allowance and must not block normal grid orders.
			if base := gridBaseQty(g.Cfg); base > 0 {
				capQty += base
			}
			if capQty > 0 && worst > capQty+1e-9 {
				g.Error = lang.F("净持仓已达 %d 档上限（含未成交挂单），暂停同向开仓", levels)
				return false
			}
		}
	}
	g.seq++
	if strings.TrimSpace(o.ClientID) == "" {
		o.ClientID = a.gridNewClientID(o.Slot, g.seq)
		g.Orders[o.ClientID] = o
	}
	o.Amount = amount
	o.PlacedAt = time.Now()
	o.Submitted = true
	posSide := autoEntryPositionSide(st, o.Side, o.ReduceOnly)
	req := trading.OrderRequest{
		Symbol: g.Identity.Symbol, Side: o.Side, Type: "limit",
		Price: strconv.FormatFloat(o.Price, 'f', -1, 64), Amount: amount,
		PositionSide: posSide, MarginMode: autoMarginMode(st, g.Identity.Symbol),
		ReduceOnly: o.ReduceOnly, ClientID: o.ClientID,
	}
	cid := o.ClientID
	if strings.TrimSpace(o.JournalSig) == "" {
		o.JournalSig = cid
	}
	// Venues that host protection atomically on the entry (Hyperliquid
	// normalTpsl) get the take-profit price at submit time, so the closing leg
	// is armed by the exchange the instant the rung fills. The local engine
	// must then skip its own reduce-only complement for this slot.
	var actionTP string
	if !o.ReduceOnly && !o.Base && g.Range.Step > 0 && trading.AttachesEntryProtection(g.Identity.Config.Exchange) {
		wasBuy := o.Side == gridBuy
		tp := gridOppositePrice(o.Price, gridRungStep(o, g.Range.Step), wasBuy)
		if validPrice(tp) {
			o.VenueTP = tp
			o.VenueTPClient = cid + "-tp"
			actionTP = strconv.FormatFloat(tp, 'f', -1, 64)
		}
	}
	submitStatus := lang.T("挂单已提交，等待成交")
	if o.VenueTP > 0 {
		submitStatus = lang.F("挂单已提交，止盈由交易所托管 %s（%s），等待成交",
			formatGridPrice(o.VenueTP, g.Range.Step), o.VenueTPClient)
	}
	a.gridJournalOrder(o, submitStatus)
	a.submitRealAction(realAction{
		Kind: "entry", Identity: g.Identity, Request: req, Auto: true, KeepClientID: true, TP: actionTP,
		AutoDone: a.gridAutoDone(a.gridAsyncRT(), func(err error, message string) {
			if err == nil {
				// A settings edit seeds a bounded burst so the new ladder is
				// placed right away instead of one rung per 2s tick. The write
				// slot is already free here (Writing cleared before AutoDone),
				// so chain the next rung while the burst lasts. Every rung still
				// passes the net-cap / cooling / existing checks in gridPlaceNext.
				if g.ReplanBurst > 0 {
					g.ReplanBurst--
					if g.ReplanBurst > 0 {
						a.gridKickReplan()
					}
				}
				return
			}
			// A rejected rung must not keep hammering the venue: stop the burst.
			// The normal poll cadence will retry cooled rungs on its own terms.
			g.ReplanBurst = 0
			// An unknown outcome means the venue may already have accepted the
			// order: deleting the tracked slot and cooling the rung would let the
			// next poll replace the same level with a NEW client id, and both
			// could fill. Keep the original id tracked, hold the rung, and let
			// the fill-reconcile path verify it against open orders and history.
			var unknown *trading.UnknownOutcome
			if errors.As(err, &unknown) {
				o.CheckAt = time.Time{}
				g.Error = message
				a.gridJournalOrder(o, lang.T("下单结果未知，按原编号核对中"))
				return
			}
			if g.FailAt == nil {
				g.FailAt = map[string]time.Time{}
			}
			// A rejected take-profit cools down on the entry rung it was
			// closing, not on its own price. The entry stays reserved so the
			// next poll cannot re-open the same rung and pile on exposure
			// while the closing leg keeps getting refused.
			key := gridOrderKey(o.Side, o.Price, gridRungStep(o, g.Range.Step))
			if o.ReduceOnly {
				if entry := g.Orders[o.EntryCID]; entry != nil {
					key = gridOrderKey(entry.Side, entry.Price, gridRungStep(entry, g.Range.Step))
				}
			}
			g.FailAt[key] = time.Now()
			g.FailStreak++
			if cur := a.grid.Orders[cid]; cur != nil {
				delete(a.grid.Orders, cid)
			}
			if !o.ReduceOnly {
				// Only a rejected opening leg frees its rung: no fill ever
				// happened. A rejected closing leg must keep the confirmed
				// entry reserved until the venue accepts a close.
				a.gridReleaseEntry(o.EntryCID)
			}
			a.grid.Error = message
			a.gridJournalOrder(o, message)
			if g.FailStreak >= 3 {
				reason := lang.F("连续 %d 次下单被拒绝，震荡网格已停止：%s", g.FailStreak, message)
				if o.ReduceOnly {
					reason = lang.F("连续 %d 次补单被拒绝，存在未平仓敞口，震荡网格已停止，请人工核对：%s", g.FailStreak, message)
				}
				a.gridStop(reason)
			}
		}),
	})
	return true
}

// gridJournalOrder upserts one grid order into the shared auto-order journal
// so every ladder order is auditable in the records tab and survives restart.
// Sig is the stable client id, so a later fill/cancel updates the same row.
func (a *application) gridJournalOrder(o *gridOrder, status string) {
	g := &a.grid
	sig := strings.TrimSpace(o.JournalSig)
	if sig == "" {
		sig = o.ClientID
	}
	if sig == "" {
		return
	}
	action := lang.T("买入")
	if o.Side == gridSell {
		action = lang.T("卖出")
	}
	label := lang.F("震荡网格 · %s", o.Slot)
	if o.ReduceOnly {
		label = lang.F("震荡网格 · 补单")
	}
	if o.Slot == "h" {
		label = lang.T("震荡网格 · 突破对冲")
	}
	log := autoOrderLog{
		Key:       a.gridJournalKey(),
		Sig:       sig,
		Strategy:  label,
		Signal:    o.Slot,
		Action:    action,
		Symbol:    g.Cfg.Symbol,
		Interval:  g.Cfg.Interval,
		Amount:    realValue(o.Amount),
		Price:     o.Price,
		Account:   tradingProfileLabel(g.Identity.Config),
		Status:    status,
		PnL:       o.PnL,
		HasPnL:    o.HasPnL,
		Fee:       o.Fee,
		FillPrice: o.FillPrice,
		FillTime:  o.FillTime,
		HasFill:   o.HasFill,
		Params:    a.gridJournalParams(),
	}
	a.appendAutoOrder(log)
}

// gridJournalParams is the settings snapshot attached to each grid order.
func (a *application) gridJournalParams() string {
	g := &a.grid
	r := g.Range
	if !r.Valid {
		r = a.gridPreviewRange(g.Cfg)
	}
	step := r.Step
	if step <= 0 {
		step = g.Cfg.Step
	}
	price := formatGridPrice(step, step)
	if g.Cfg.StepPct > 0 && g.Cfg.Step <= 0 {
		price = lang.F("%s%%", strconv.FormatFloat(g.Cfg.StepPct, 'f', -1, 64))
	}
	return lang.F("区间 %s–%s，中线 %s，间隔 %s，%d 档",
		formatGridPrice(r.Low, step), formatGridPrice(r.High, step),
		formatGridPrice(r.Mid, step), price, g.Cfg.Levels)
}

// gridDetachLadderForBreakout cancels the live ladder but keeps every slot
// whose cancel result is still unknown. The engine stays armed in breached
// state, so those leftovers are retried by gridRetryCancelLeftovers on the
// next poll instead of becoming unmanaged venue orders.
func (a *application) gridDetachLadderForBreakout() {
	g := &a.grid
	// gridCancelAll keeps reduce-only closes, in-flight fill checks, pending
	// opposite placeholders and cancel-pending openings tracked. Deleting the
	// placeholder or dropping protection here would orphan real exposure.
	a.gridCancelAll()
	g.Cleanup = len(g.Orders) > 0
	g.BackTicks = 0
}

// gridAdvanceRecovery keeps the ladder empty until price has really returned
// to the frozen band for gridRecoverTicks consecutive polls. It returns true
// on the poll that re-arms the ladder.
func (a *application) gridAdvanceRecovery(price float64) bool {
	g := &a.grid
	if g.HedgePending {
		return false
	}
	if !gridRecoveryInRange(g.Range, price) {
		g.BackTicks = 0
		g.Error = ""
		g.Status = lang.F("价格 %s 突破区间，已撤单，等待回到区间自动恢复", formatGridPrice(price, g.Range.Step))
		return false
	}
	g.BackTicks++
	if g.BackTicks < gridRecoverTicks {
		g.Error = ""
		g.Status = lang.F("价格 %s 已回到区间，确认 %d/%d 次后恢复挂单",
			formatGridPrice(price, g.Range.Step), g.BackTicks, gridRecoverTicks)
		return false
	}
	g.Breached = false
	g.BackTicks = 0
	g.HedgeSide = ""
	g.Error = ""
	g.Status = lang.T("价格已回到区间，网格已自动恢复")
	return true
}

// gridEnsureBase opens the configured standing base position once per run. It
// uses a market entry so the base is actually held — a passive limit near the
// mid would leave the mid zone flat, which is the problem this feature fixes.
// A rejected/unknown outcome is retried on the next poll until the venue's
// position snapshot shows the base is present.
func (a *application) gridEnsureBase(st *autoAccountState) bool {
	g := &a.grid
	target := gridBaseQty(g.Cfg)
	if target <= 0 || g.BasePlaced || st == nil || g.HedgePending || g.Breached {
		return false
	}
	if strings.TrimSpace(st.PositionErr) != "" {
		return false
	}
	if a.autoWriteBusy() {
		return false
	}
	// A base submitted this run but not yet confirmed is still in flight; do
	// not submit a second one. The fill check owns its outcome.
	for _, o := range g.Orders {
		if o != nil && o.Base {
			return false
		}
	}
	// Already held from a previous run / manual trade: adopt it as the base
	// instead of adding another. Compare in the configured direction only.
	side := gridBaseSide(g.Cfg, g.gridEffectiveDirection())
	long, short := gridPositionTotals(g.Identity, st)
	held := long
	if side == gridSell {
		held = short
	}
	if held >= target-1e-9 {
		g.BasePlaced = true
		return false
	}
	mark := a.autoPriceFromState(st, g.Identity.Symbol)
	if !validPrice(mark) {
		mark = g.Range.Mid
	}
	amount := strconv.FormatFloat(target, 'f', -1, 64)
	req := trading.OrderRequest{
		Symbol: g.Identity.Symbol, Side: side, Type: "market", Amount: amount,
		PositionSide: autoEntryPositionSide(st, side, false),
		MarginMode:   autoMarginMode(st, g.Identity.Symbol),
		ClientID:     a.gridNewClientID("base", g.seq+1),
	}
	o := &gridOrder{
		Slot: "base", ClientID: req.ClientID, JournalSig: req.ClientID,
		Side: side, Price: mark, Amount: amount, Status: "live", Base: true,
	}
	g.seq++
	g.Orders[o.ClientID] = o
	a.gridJournalOrder(o, lang.F("常驻底仓已提交 %s %s", side, amount))
	rt := a.gridAsyncRT()
	a.submitRealAction(realAction{
		Kind: "entry", Identity: g.Identity, Request: req, Auto: true, KeepClientID: true,
		AutoDone: a.gridAutoDone(rt, func(err error, message string) {
			if err != nil {
				g.BasePlaced = false
				if cur := a.grid.Orders[o.ClientID]; cur != nil {
					delete(a.grid.Orders, o.ClientID)
				}
				g.Error = message
				a.gridJournalOrder(o, lang.F("常驻底仓下单失败：%s", message))
				return
			}
			g.BasePlaced = true
			a.gridJournalOrder(o, lang.T("常驻底仓已建立"))
		}),
	})
	return true
}

// gridAdoptExistingExposure adds a reduce-only take-profit for a position that
// was opened before this engine run. The opening cost is unknown, so the fill
// is journalled without a P&L and never queues another opening leg.
func (a *application) gridAdoptExistingExposure(st *autoAccountState) {
	g := &a.grid
	if st == nil || g.HedgePending || g.Range.Step <= 0 {
		return
	}
	if strings.TrimSpace(st.PositionErr) != "" {
		// Unknown positions cannot prove exposure is uncovered; avoid adding a
		// duplicate close order from a stale/empty snapshot.
		return
	}
	long, short := gridPositionTotals(g.Identity, st)
	net := long - short
	// A standing base is an intentional holding. Remove its signed exposure
	// before adopting closes, otherwise the base would be flattened by the
	// very next poll as if it were a leftover rung from a previous run.
	if base := gridBaseSigned(g.Cfg, g.gridEffectiveDirection()); base != 0 {
		if (base > 0 && net > 0) || (base < 0 && net < 0) {
			if mathAbs(net) >= mathAbs(base) {
				net -= base
			}
		}
	}
	if mathAbs(net) <= 1e-9 {
		return
	}
	side := gridSell
	if net < 0 {
		side = gridBuy
	}
	closing, venueClose, localClose := 0.0, 0.0, 0.0
	for _, o := range g.Orders {
		if o == nil || !o.ReduceOnly || o.Slot == "h" || o.Side != side || o.PendingOpposite {
			continue
		}
		qty := realValue(o.Amount)
		closing += qty
		if o.VenueTP > 0 {
			venueClose += qty
		} else {
			localClose += qty
		}
	}
	remaining := mathAbs(net) - closing
	if remaining <= 1e-9 || g.liveCount() >= gridMaxLive(g.Cfg) {
		return
	}
	mark := a.autoPriceFromState(st, g.Identity.Symbol)
	if !validPrice(mark) {
		mark = g.Range.Mid
	}
	var px float64
	if side == gridSell {
		base := mark
		if base < g.Range.Mid {
			base = g.Range.Mid
		}
		px = roundPriceForGrid(base+g.Range.Step, g.Range.Step)
	} else {
		base := mark
		if base > g.Range.Mid {
			base = g.Range.Mid
		}
		px = roundPriceForGrid(base-g.Range.Step, g.Range.Step)
	}
	if px <= 0 || gridRungCooling(g, gridOrderKey(side, px, g.Range.Step)) {
		return
	}
	// Hyperliquid rejects a reduce-only partial close below $10, but exempts a
	// single order that flattens the whole position. A small tail left by a
	// larger close leg would be rejected forever. Resolve it before queuing.
	dec := gridDecideTailClose(g.Identity.Config.Exchange, remaining, px, net, venueClose, localClose)
	if dec.skip {
		g.Status = lang.T("小额敞口低于交易所最小下单金额，已由托管止盈覆盖或过小无法单独平仓，停止重试该尾数")
		return
	}
	closeQty := dec.qty
	if dec.cancelLocal {
		// Replace the locally-tracked close legs with one full-size close. All
		// are reduce-only, so a leg that filled during the cancel race can at
		// worst make the new order be rejected — it cannot open a reverse
		// position. Drop them from the local book before queuing the merge.
		for cid, q := range g.Orders {
			if q == nil || !q.ReduceOnly || q.Slot == "h" || q.Side != side || q.PendingOpposite || q.VenueTP > 0 || q.Status == "filling" {
				continue
			}
			if strings.TrimSpace(q.ClientID) != "" {
				a.gridCancelOrder(q, g.Identity)
			}
			delete(g.Orders, cid)
		}
	}
	g.seq++
	o := &gridOrder{
		Slot: "a", Side: side, Price: px, ReduceOnly: true, Status: "live",
		Adopted: true, PairPrice: mark, PairSide: side, PairAmount: closeQty,
		Amount: formatGridCloseQty(closeQty), PlacedAt: time.Now(),
	}
	o.ClientID = a.gridNewClientID(o.Slot, g.seq)
	o.JournalSig = o.ClientID
	g.Orders[o.ClientID] = o
	netSide := lang.T("多")
	if net < 0 {
		netSide = lang.T("空")
	}
	if dec.promoted {
		g.Status = lang.F("小额敞口已并入全额平仓 %s（避免低于交易所最小金额被拒）",
			formatGridAmount(closeQty))
	} else {
		g.Status = lang.F("已有净%s %s，准备 reduce-only 止盈 %s",
			netSide, formatGridAmount(closeQty), formatGridPrice(px, g.Range.Step))
	}
}

// gridHandleBreakout cancels the ladder and, when enabled, opens an equal and
// opposite position to lock the net exposure. By default it then keeps the
// engine armed and rebuilds the ladder once price returns to the same band.
func (a *application) gridHandleBreakout(price float64, st *autoAccountState) {
	g := &a.grid
	autoRecover := !gridDefaults(g.Cfg).StopOnBreak
	if !g.Breached {
		g.Breached = true
		g.BreachAt = time.Now()
		a.gridDetachLadderForBreakout()
	}
	if st != nil && strings.TrimSpace(st.PositionErr) != "" {
		// Positions failed to refresh: zero would be a fabricated net and could
		// skip the hedge or stop claiming "no exposure". Stay breached and
		// retry once the snapshot is trustworthy.
		g.Status = lang.T("持仓刷新失败，无法确认突破后的净敞口，暂不对冲或停止")
		g.Error = lang.T("持仓刷新失败，等待刷新后重试")
		return
	}
	// Net exposure across both directions of this symbol. Compute it before
	// deciding whether to hedge: even when hedging is off, a breakout that
	// leaves a net position open must say so explicitly so the exposure is
	// never silently abandoned.
	long, short := gridPositionTotals(g.Identity, st)
	net := long - short
	netText := strconv.FormatFloat(mathAbs(net), 'f', -1, 64)
	netSide := lang.T("多")
	if net < 0 {
		netSide = lang.T("空")
	}
	waitStatus := lang.F("价格 %s 突破区间，已撤单，等待回到区间自动恢复", formatGridPrice(price, g.Range.Step))
	if mathAbs(net) > 1e-12 {
		waitStatus += lang.F("；当前净%s %s，恢复后优先止盈", netSide, netText)
	}
	if !g.Cfg.HedgeOnBreak {
		if autoRecover {
			g.Status, g.Error = waitStatus, ""
			return
		}
		status := lang.F("价格 %s 突破区间，震荡网格已停止", formatGridPrice(price, g.Range.Step))
		if mathAbs(net) > 1e-12 {
			status = lang.F("价格 %s 突破区间，震荡网格已停止；未开启突破对冲，请人工处理净%s %s 敞口",
				formatGridPrice(price, g.Range.Step), netSide, netText)
		}
		a.gridStop(status)
		return
	}
	// A rejected hedge is retried on a slow cadence in auto-recover mode so a
	// venue that keeps refusing the close is not hammered every 2 seconds.
	if autoRecover && g.HedgeSide != "" && time.Since(g.BreachAt) < 30*time.Second {
		return
	}
	if a.autoWriteBusy() {
		// Wait for the write slot to free; come back next poll to hedge.
		return
	}
	if mathAbs(net) <= 1e-12 {
		if autoRecover {
			g.Status, g.Error = waitStatus, ""
			return
		}
		a.gridStop(lang.F("价格 %s 突破区间，无净持仓，震荡网格已停止", formatGridPrice(price, g.Range.Step)))
		return
	}
	side := gridSell
	if net < 0 {
		side = gridBuy
	}
	hedgeAmt := strconv.FormatFloat(mathAbs(net), 'f', -1, 64)
	posSide := autoEntryPositionSide(st, side, true)
	req := trading.OrderRequest{
		Symbol: g.Identity.Symbol, Side: side, Type: "market", Amount: hedgeAmt,
		PositionSide: posSide, ReduceOnly: true,
		ClientID: a.gridNewClientID("h", g.seq+1),
	}
	hedgeOrder := &gridOrder{
		Slot: "h", ClientID: req.ClientID, JournalSig: req.ClientID,
		Side: side, Price: price, Amount: hedgeAmt, ReduceOnly: true,
	}
	// Journal the submission before dispatching, so a synchronous failure
	// callback upserts the same row to its real outcome instead of being
	// overwritten by a later "submitted" record.
	a.gridJournalOrder(hedgeOrder, lang.T("突破对冲已提交"))
	stopPrice := formatGridPrice(price, g.Range.Step)
	okStatus := lang.F("价格 %s 突破区间，已按 %s 对冲净持仓并停止", stopPrice, hedgeAmt)
	if autoRecover {
		okStatus = lang.F("价格 %s 突破区间，已按 %s 对冲净持仓，等待回到区间自动恢复", stopPrice, hedgeAmt)
	}
	failPrefix := lang.F("价格 %s 突破区间，对冲下单失败，净%s %s 敞口未平，请人工处理：", stopPrice, netSide, netText)
	// Set the neutral pending status before dispatch. The AutoDone callback
	// owns Status/Error from here on and overwrites it with the confirmed
	// outcome — synchronously on validation failure, asynchronously on the
	// venue reply. No outcome is captured in a local variable, so there is no
	// data race between an async callback and this function returning.
	g.Status = lang.F("价格 %s 突破区间，已提交对冲 %s，等待交易所确认", stopPrice, hedgeAmt)
	g.HedgeSide = side
	g.HedgeCID = req.ClientID
	g.HedgeUnknownAt = time.Time{}
	g.HedgePending = true
	a.submitRealAction(realAction{
		Kind: "entry", Identity: g.Identity, Request: req, Auto: true, KeepClientID: true,
		AutoDone: a.gridAutoDone(a.gridAsyncRT(), func(err error, message string) {
			// UnknownOutcome is not a rejection: the hedge may already sit on
			// the venue. Keep the engine in BREACHED_WAIT with HedgePending
			// set, and re-query by this client id before any ladder rebuild.
			var unknown *trading.UnknownOutcome
			if errors.As(err, &unknown) {
				a.grid.HedgePending = true
				a.grid.HedgeUnknownAt = time.Now()
				a.grid.Status, a.grid.Error = lang.F("价格 %s 突破区间，对冲结果未知，正在按订单编号核对", stopPrice), message
				a.gridJournalOrder(hedgeOrder, lang.T("对冲结果未知，按原编号核对中"))
				a.gridSyncTasks()
				a.save()
				return
			}
			a.grid.HedgePending = false
			a.grid.HedgeUnknownAt = time.Time{}
			if err != nil {
				// A failed hedge leaves the net exposure bare. Say so plainly,
				// keep the error visible and never claim it was closed.
				a.grid.Status, a.grid.Error = failPrefix+message, message
				if autoRecover {
					a.grid.BreachAt = time.Now()
				}
				a.gridJournalOrder(hedgeOrder, message)
			} else {
				a.grid.Status = okStatus
			}
			// Legacy mode tears down only once the outcome is known. In
			// auto-recover mode the feed stays alive so a confirmed return
			// can rebuild the ladder immediately.
			if !autoRecover {
				a.gridHedgeTeardown()
			}
			a.gridSyncTasks()
			a.save()
		}),
	})
}

// gridVerifyHedgeUnknown re-queries the venue by the hedge's own client id
// when its submit result was unknown. Recovery stays blocked until the order
// is confirmed filled/cancelled in history; a hedge that may already be live
// must never be followed by a fresh opposite ladder.
func (a *application) gridVerifyHedgeUnknown() {
	g := &a.grid
	if !g.Breached || !g.HedgePending || g.HedgeCID == "" || g.HedgeUnknownAt.IsZero() {
		return
	}
	if time.Since(g.HedgeUnknownAt) < 3*time.Second {
		return
	}
	g.HedgeUnknownAt = time.Now() // throttle: one history query per 3s
	client, err := a.tradingClient(g.Identity.Config)
	if err != nil {
		g.Error = err.Error()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cid, id, sym := g.HedgeCID, g.Identity, g.Identity.Symbol
	autoRecover := !gridDefaults(g.Cfg).StopOnBreak
	rt := a.gridAsyncRT()
	a.spawn(func() {
		defer cancel()
		history, herr := client.Orders(ctx, sym, true)
		a.gridPost(rt, func() { a.gridResolveHedgeUnknown(cid, id, herr, history, autoRecover) })
	})
}

func (a *application) gridResolveHedgeUnknown(cid string, id realIdentity, err error, history []trading.Order, autoRecover bool) {
	g := &a.grid
	if !g.Breached || !g.HedgePending || trading.ProfileID(g.Identity.Config) != trading.ProfileID(id.Config) {
		return
	}
	if err != nil {
		g.Error = err.Error()
		return
	}
	for i := range history {
		if !gridSameClientID(g.Identity.Config.Exchange, cid, history[i].ClientID) {
			continue
		}
		if realValue(history[i].Filled) > 0 {
			px := realValue(history[i].AvgPrice)
			if px <= 0 {
				px = g.Range.Mid
			}
			g.HedgePending = false
			g.HedgeUnknownAt = time.Time{}
			g.Error = ""
			g.Status = lang.F("突破对冲已按订单编号确认成交 %s", formatGridPrice(px, g.Range.Step))
			hedge := &gridOrder{Slot: "h", ClientID: cid, JournalSig: cid, Side: g.HedgeSide,
				Price: px, Amount: history[i].Filled, ReduceOnly: true}
			a.gridJournalOrder(hedge, lang.T("对冲已确认成交"))
			if !autoRecover {
				a.gridHedgeTeardown()
			}
			return
		}
	}
	// A hedge still live on the venue is a valid unknown outcome: keep
	// waiting for history to report a fill instead of re-arming the ladder.
	st := a.autoAccountStateFor(id.Config)
	if st != nil {
		for _, o := range st.Orders {
			if gridSameClientID(g.Identity.Config.Exchange, cid, o.ClientID) {
				return
			}
		}
	}
	// Neither open nor in history: the venue never accepted it. Release the
	// wait, but surface the open exposure instead of claiming a hedge.
	g.HedgePending = false
	g.HedgeUnknownAt = time.Time{}
	g.Status, g.Error = lang.T("对冲订单在交易所未找到，请人工核对净敞口"), lang.T("对冲订单在交易所未找到，请人工核对净敞口")
	if !autoRecover {
		a.gridHedgeTeardown()
	}
}

// gridHedgeTeardown stops the grid after a breakout hedge without overwriting
// the hedge outcome in Status/Error. Those fields are owned by the hedge
// AutoDone callback, whether it ran inline or arrives from the venue later.
func (a *application) gridHedgeTeardown() {
	g := &a.grid
	if g.feed != nil {
		g.feed.stop()
	}
	if g.probe != nil {
		g.probe.stop()
		g.probe = nil
	}
	// Keep every protection leg, pending opposite placeholder and unconfirmed
	// opening cancel tracked after a legacy breakout stop.
	a.gridCancelAll()
	g.On = false
	g.Breached = false
	g.Cleanup = len(g.Orders) > 0
	cfg := g.Cfg
	cfg.On = false
	if a.gridIsActive() {
		a.set.Grid.On = false
	} else if id := a.grid.TaskID; id != "" {
		taskCfg := a.gridTaskConfigs[id]
		taskCfg.On = false
		a.gridTaskConfigs[id] = taskCfg
	}
	a.gridSyncTasks()
	a.save()
}

func mathAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func formatGridPrice(p, step float64) string {
	return strconv.FormatFloat(roundPriceForGrid(p, step), 'f', -1, 64)
}

// gridAutoProbe runs while the grid is stopped but AutoStart is on. It keeps
// a private feed and starts the grid the moment the market turns into a
// qualifying oscillation. Manual stop always wins over auto detection.
func (a *application) gridAutoProbe() {
	g := &a.grid
	if g.manualStop || gridDefaults(g.Cfg).Suppressed {
		return
	}
	cfg := gridDefaults(g.Cfg)
	if strings.TrimSpace(cfg.Symbol) == "" {
		return
	}
	if _, err := a.gridIdentity(cfg); err != nil {
		g.Error = err.Error()
		return
	}
	if !a.realTrade.On {
		return
	}
	if g.probe == nil || g.probe.symbol != cfg.Symbol || g.probe.interval != cfg.Interval {
		if g.probe != nil {
			g.probe.stop()
		}
		g.probe = a.newBackgroundFeed(cfg.Symbol, cfg.Interval)
	}
	bars := gridClosedBars(g.probe.snapshot())
	if cfg.RangeMode == gridManual {
		if _, ok := gridManualRange(cfg.ManualLow, cfg.ManualHigh); !ok {
			return
		}
	} else if _, ok := gridDetectRange(bars, cfg.Lookback, cfg.WidthPct); !ok {
		g.Status = lang.T("自动探测：等待震荡区间")
		return
	}
	if reason := a.gridStart(); reason != "" {
		g.Error = reason
	}
}
