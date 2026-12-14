package main

import (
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
	cfg := gridDefaults(a.set.Grid)
	cfg.On = true
	id, err := a.gridIdentity(cfg)
	if err != nil {
		return err.Error()
	}
	if a.grid.probe != nil {
		a.grid.probe.stop()
	}
	g := &gridRuntime{
		Cfg:      cfg,
		Identity: id,
		On:       true,
		Orders:   map[string]*gridOrder{},
		PollAt:   time.Now(),
		Status:   lang.T("正在加载区间数据"),
	}
	g.feed = a.newBackgroundFeed(cfg.Symbol, cfg.Interval)
	a.grid = *g
	a.set.Grid = cfg
	// Force an immediate balance refresh on the grid's own account. Without
	// this the first poll sees a zero/stale snapshot and the panel sticks at
	// "账户余额未刷新" until some other run happens to refresh it.
	if st := a.autoAccountStateFor(id.Config); st != nil {
		st.Updated = time.Time{}
	}
	a.refreshAutoAccounts()
	a.save()
	return ""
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
	// Cancel live orders through the account's own client. A failure to cancel
	// one slot must not stop the others or the teardown.
	a.gridCancelAll()
	g.On = false
	g.Breached = false
	g.Orders = map[string]*gridOrder{}
	g.HedgeSide = ""
	g.Status = reason
	g.Error = ""
	cfg.On = false
	a.set.Grid.On = false
	a.save()
}

// armGridAfterRestore re-arms a persisted running grid at launch, the same way
// background strategies rebuild without a chart. Called once from startup.
func (a *application) armGridAfterRestore() {
	if !a.set.Grid.On {
		return
	}
	if reason := a.gridStart(); reason != "" {
		a.grid.On = false
		a.grid.Error = reason
		a.grid.Status = lang.T("启动失败")
		a.set.Grid.On = false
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
	}
	a.publishUI()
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
	g.Cfg = cfg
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
	if old.AccountID != cfg.AccountID {
		if st := a.autoAccountStateFor(id.Config); st != nil {
			st.Updated = time.Time{}
		}
		a.refreshAutoAccounts()
	}

	var r gridRange
	if cfg.RangeMode == gridManual {
		r, _ = gridManualRange(cfg.ManualLow, cfg.ManualHigh)
	} else if g.feed != nil {
		r, _ = gridDetectRange(g.feed.snapshot(), cfg.Lookback, cfg.WidthPct)
	}
	if !r.Valid {
		g.Range.Valid = false
		g.Status = lang.T("未识别到震荡区间，等待行情")
		a.gridCancelAllWith(oldIdentity)
		g.Orders = map[string]*gridOrder{}
		return
	}
	gridResolveStep(&r, cfg)
	g.Range = r

	buys, sells := gridPlanPrices(r, cfg.Levels)
	wanted := map[string]bool{}
	for _, p := range buys {
		wanted[gridOrderKey(gridBuy, p, r.Step)] = true
	}
	for _, p := range sells {
		wanted[gridOrderKey(gridSell, p, r.Step)] = true
	}
	for cid, o := range g.Orders {
		if o == nil || o.Slot == "h" {
			continue
		}
		// Keep a reduce-only opposite leg while it is still inside the band.
		if o.ReduceOnly && r.Low <= o.Price && o.Price <= r.High {
			continue
		}
		if wanted[gridOrderKey(o.Side, o.Price, r.Step)] {
			continue
		}
		a.gridCancelOrder(o, oldIdentity)
		delete(g.Orders, cid)
	}
	g.Error = ""
	g.Status = lang.T("设置已更新，正在重新规划挂单")
}

// gridOrderKey identifies a ladder slot without depending on the client id,
// which changes every time an order is replaced.
func gridOrderKey(side string, price, step float64) string {
	return side + "|" + formatGridPrice(price, step)
}

// gridCancelOrder cancels one tracked order and journals it. A missing live
// order is harmless: cancelling by client id is idempotent on every venue.
func (a *application) gridCancelOrder(o *gridOrder, id realIdentity) {
	if o == nil {
		return
	}
	st := a.autoAccountStateFor(id.Config)
	order := trading.Order{ID: o.ClientID, ClientID: o.ClientID, Symbol: id.Symbol}
	for _, live := range st.Orders {
		if strings.TrimSpace(live.ClientID) != "" && live.ClientID == o.ClientID {
			order = live
			break
		}
	}
	a.submitRealAction(realAction{Kind: "cancel", Identity: id, Order: order})
	a.gridJournalOrder(o, lang.T("已撤销"))
}

// gridCancelAll sends a cancel for every tracked live order.
func (a *application) gridCancelAll() {
	a.gridCancelAllWith(a.grid.Identity)
}

func (a *application) gridCancelAllWith(id realIdentity) {
	g := &a.grid
	if len(g.Orders) == 0 {
		return
	}
	for _, o := range g.Orders {
		a.gridCancelOrder(o, id)
	}
}

// pollGrid runs from the live account's 2s timer, after accounts refresh. It
// is the single place the grid state machine advances. Every write is guarded
// by the same Writing/AutoPending slot as strategy orders, so at most one grid
// order is in flight at a time.
func (a *application) pollGrid() {
	g := &a.grid
	if !g.On {
		if !gridDefaults(a.set.Grid).AutoStart {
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
	id, err := a.gridIdentity(g.Cfg)
	if err != nil {
		g.Error, g.Status = err.Error(), lang.T("账户不可用")
		a.gridStop(g.Error)
		return
	}
	g.Identity = id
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

	// Advance the range on a newly closed bar, or on every poll in manual mode.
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
	if newBar {
		g.LastBarT = closedT
	}
	if g.Cfg.RangeMode == gridManual {
		r, ok := gridManualRange(g.Cfg.ManualLow, g.Cfg.ManualHigh)
		if !ok {
			a.gridStop(lang.T("手动区间无效，震荡网格已停止"))
			return
		}
		g.Range = r
		gridResolveStep(&g.Range, g.Cfg)
	} else if newBar || !g.Range.Valid {
		r, ok := gridDetectRange(bars, g.Cfg.Lookback, g.Cfg.WidthPct)
		if !ok {
			g.Status = lang.T("未识别到震荡区间，等待行情")
			g.Range.Valid = false
			if g.Cfg.AutoStart && len(g.Orders) > 0 {
				a.gridCancelAll()
				g.Orders = map[string]*gridOrder{}
			}
			return
		}
		g.Range = r
		gridResolveStep(&g.Range, g.Cfg)
	}
	if !g.Range.Valid || g.Range.Step <= 0 {
		g.Status = lang.T("区间或挂单间隔无效")
		return
	}

	// Breakout: cancel the ladder, optionally hedge the net exposure, stop.
	price := a.autoPriceFromState(st, g.Identity.Symbol)
	if gridBreached(g.Range, price) {
		a.gridHandleBreakout(price, st)
		return
	}
	if g.Breached {
		g.Breached = false
	}

	// Reconcile fills: an order we placed that is no longer live on the
	// exchange has either filled or been cancelled. Both free the slot; a fill
	// also queues one opposite order one step away.
	a.gridReconcileFills(st)

	// Place at most one order per poll to respect the shared write slot.
	if a.gridPlaceNext(st) {
		return
	}

	buys, sells := gridPlanPrices(g.Range, g.Cfg.Levels)
	g.Status = lang.F("区间 %s–%s · 中线 %s · 间隔 %s · %d 买 / %d 卖 · %d 挂单",
		formatGridPrice(g.Range.Low, g.Range.Step), formatGridPrice(g.Range.High, g.Range.Step),
		formatGridPrice(g.Range.Mid, g.Range.Step), formatGridPrice(g.Range.Step, g.Range.Step),
		len(buys), len(sells), g.liveCount())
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

// gridReconcileFills matches tracked orders against the exchange's open order
// list. A tracked order that has gone from the list is resolved; if it filled,
// add one opposite order to keep the cycle going.
func (a *application) gridReconcileFills(st *autoAccountState) {
	g := &a.grid
	live := map[string]trading.Order{}
	for _, o := range st.Orders {
		if strings.TrimSpace(o.ClientID) != "" {
			live[o.ClientID] = o
		}
	}
	for cid, go_ := range g.Orders {
		if go_ == nil || go_.Slot == "h" {
			continue
		}
		// A freshly dispatched order may not appear in the account's order
		// list for a poll or two. Give it a grace window before treating its
		// absence as a fill, or we would hang duplicate opposite orders.
		if time.Since(go_.PlacedAt) < gridFillGrace {
			continue
		}
		ex, stillLive := live[cid]
		if stillLive {
			continue
		}
		delete(g.Orders, cid)
		// Gone from the open-order list: treat as filled and make it auditable.
		a.gridJournalOrder(go_, lang.T("已成交"))
		// A price fully through the ladder means the leg filled. Queue the
		// opposite leg one step away; the next poll places it.
		a.gridQueueOpposite(go_, ex)
	}
}

// gridQueueOpposite adds the take-profit leg for a filled grid order, unless
// the ladder is already at its order cap.
func (a *application) gridQueueOpposite(filled *gridOrder, exchange trading.Order) {
	g := &a.grid
	if g.liveCount() >= gridMaxLive(g.Cfg) || g.Range.Step <= 0 {
		return
	}
	wasBuy := filled.Side == gridBuy
	px := gridOppositePrice(filled.Price, g.Range.Step, wasBuy)
	if px <= 0 {
		return
	}
	// A filled buy opened a long → sell higher; a filled sell opened a short
	// → buy lower. This opposite leg is what harvests the range move.
	side := gridSell
	if !wasBuy {
		side = gridBuy
	}
	a.gridAddPending("t", side, px, true)
}

// gridPlaceNext places one pending order, or fills out the initial ladder if
// nothing is pending. Returns true when an order write has been dispatched.
func (a *application) gridPlaceNext(st *autoAccountState) bool {
	g := &a.grid
	// Pending opposite legs live in Orders with an empty ClientID.
	for _, o := range g.Orders {
		if o != nil && o.ClientID == "" {
			return a.gridDispatch(o, st)
		}
	}
	if g.liveCount() >= gridMaxLive(g.Cfg) {
		return false
	}
	buys, sells := gridPlanPrices(g.Range, g.Cfg.Levels)
	existing := map[string]bool{}
	for _, o := range g.Orders {
		if o != nil {
			existing[formatGridPrice(o.Price, g.Range.Step)] = true
		}
	}
	for i, p := range buys {
		if existing[formatGridPrice(p, g.Range.Step)] {
			continue
		}
		o := &gridOrder{Slot: "b" + strconv.Itoa(i+1), Side: gridBuy, Price: p, Status: "live"}
		return a.gridDispatch(o, st)
	}
	for i, p := range sells {
		if existing[formatGridPrice(p, g.Range.Step)] {
			continue
		}
		o := &gridOrder{Slot: "s" + strconv.Itoa(i+1), Side: gridSell, Price: p, Status: "live"}
		return a.gridDispatch(o, st)
	}
	return false
}

func (a *application) gridAddPending(slot, side string, price float64, reduceOnly bool) {
	g := &a.grid
	g.seq++
	o := &gridOrder{Slot: slot, Side: side, Price: price, ReduceOnly: reduceOnly, Status: "live"}
	o.ClientID = gridClientID(slot, g.seq)
	g.Orders[o.ClientID] = o
}

// gridDispatch submits one limit order through the shared action pipeline,
// keeping the stable client id so fills can be matched back to this slot.
func (a *application) gridDispatch(o *gridOrder, st *autoAccountState) bool {
	g := &a.grid
	amount, note := a.gridLotSize(g.Cfg, st, g.Identity.Symbol, o.Price)
	if amount == "" || realValue(amount) <= 0 {
		g.Error = note
		if g.Error == "" {
			g.Error = lang.T("每档下单数量无效")
		}
		return false
	}
	g.seq++
	if strings.TrimSpace(o.ClientID) == "" {
		o.ClientID = gridClientID(o.Slot, g.seq)
		g.Orders[o.ClientID] = o
	}
	amount = strings.TrimSpace(amount)
	o.Amount = amount
	o.PlacedAt = time.Now()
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
	a.gridJournalOrder(o, lang.T("挂单已提交，等待成交"))
	a.submitRealAction(realAction{
		Kind: "entry", Identity: g.Identity, Request: req, Auto: true, KeepClientID: true,
		AutoDone: func(err error, message string) {
			if err != nil {
				if cur := a.grid.Orders[cid]; cur != nil {
					delete(a.grid.Orders, cid)
				}
				a.grid.Error = message
				a.gridJournalOrder(o, message)
			}
		},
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
		Key:      gridJournalKey,
		Sig:      sig,
		Strategy: label,
		Signal:   o.Slot,
		Action:   action,
		Symbol:   g.Cfg.Symbol,
		Interval: g.Cfg.Interval,
		Amount:   realValue(o.Amount),
		Price:    o.Price,
		Account:  tradingProfileLabel(g.Identity.Config),
		Status:   status,
		Params:   a.gridJournalParams(),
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

// gridHandleBreakout cancels the ladder and, when enabled, opens an equal and
// opposite position to lock the net exposure before stopping.
func (a *application) gridHandleBreakout(price float64, st *autoAccountState) {
	g := &a.grid
	if !g.Breached {
		g.Breached = true
		g.BreachAt = time.Now()
		a.gridCancelAll()
		g.Orders = map[string]*gridOrder{}
	}
	if !g.Cfg.HedgeOnBreak {
		a.gridStop(lang.F("价格 %s 突破区间，震荡网格已停止", formatGridPrice(price, g.Range.Step)))
		return
	}
	if a.autoWriteBusy() {
		// Wait for the write slot to free; come back next poll to hedge.
		return
	}
	// Net exposure across both directions of this symbol.
	net := 0.0
	for _, p := range st.Positions {
		if p.Symbol != g.Identity.Symbol {
			continue
		}
		qty := realValue(p.Amount)
		if strings.Contains(strings.ToLower(p.Side), "short") {
			net -= qty
		} else {
			net += qty
		}
	}
	if mathAbs(net) <= 1e-12 {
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
		ClientID: gridClientID("h", g.seq+1),
	}
	a.submitRealAction(realAction{Kind: "entry", Identity: g.Identity, Request: req, Auto: true, KeepClientID: true})
	hedgeOrder := &gridOrder{
		Slot: "h", ClientID: req.ClientID, JournalSig: req.ClientID,
		Side: side, Price: price, Amount: hedgeAmt, ReduceOnly: true,
	}
	a.gridJournalOrder(hedgeOrder, lang.T("突破对冲已提交"))
	g.HedgeSide = side
	a.gridStop(lang.F("价格 %s 突破区间，已按 %s 对冲净持仓并停止", formatGridPrice(price, g.Range.Step), hedgeAmt))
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
	cfg := gridDefaults(a.set.Grid)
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
	bars := g.probe.snapshot()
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
