package pine

import (
	"math"
	"slices"

	"candle/market"
)

// Pine's strategy.closedtrades and strategy.opentrades are numbers (the
// counts) that are also namespaces for trade getters such as
// closedtrades.exit_comment(t) and opentrades.entry_id(t). The object tags let
// the compiler route a dotted call on the count to those getters.
const (
	objClosedTrades = "strategy.closedtrades"
	objOpenTrades   = "strategy.opentrades"
)

// StrategyConfig holds the capital, sizing, fee, and execution parameters
// declared by strategy(...).
type StrategyConfig struct {
	InitialCapital  float64
	DefaultQtyType  string // "percent_of_equity", "fixed", "cash"
	DefaultQtyValue float64
	CommissionType  string // "percent", "cash_per_order", "cash_per_contract"
	CommissionValue float64
	Slippage        int // in minticks
	Pyramiding      int
	ProcessOnClose  bool
}

// StrategyTrade is one completed round-trip trade produced by a strategy run.
type StrategyTrade struct {
	ID        int
	EntryID   string
	ExitID    string
	Side      int // +1 long, -1 short
	Qty       float64
	EntryBar  int
	ExitBar   int
	EntryTime int64
	ExitTime  int64
	Entry     float64
	Exit      float64
	Fee       float64
	PnL       float64
	ReturnPct float64
	CumEquity float64
}

// StrategySignal is one live-tradable event from a strategy run: an entry
// fill, an exit fill or a close, on the bar it happened. Auto trading watches
// the newest signals to mirror them onto the connected exchange account.
type StrategySignal struct {
	Bar     int     // bar index in the run the signal was produced
	Time    int64   // bar start, Unix ms
	Kind    string  // "entry", "exit" or "close"
	ID      string  // strategy.entry / strategy.exit id
	Side    int     // +1 long, -1 short, 0 for a full close
	Price   float64 // fill price the backtest used
	Qty     float64 // filled quantity, NaN when the close was all
	SL, TP  float64 // absolute protective prices from strategy.exit, NaN when none
	Comment string  // the signal's comment, suitable for an order note
}

// StrategyResult holds the backtest summary, open position, closed trades,
// and per-bar mark-to-market equity curve.
type StrategyResult struct {
	InitialCapital float64
	Equity         float64
	Cash           float64
	NetProfit      float64
	NetProfitPct   float64
	GrossProfit    float64
	GrossLoss      float64
	TotalTrades    int
	WinningTrades  int
	LosingTrades   int
	WinRate        float64
	ProfitFactor   float64
	MaxDrawdown    float64
	MaxDrawdownPct float64
	SharpeRatio    float64
	AvgTrade       float64
	AvgWin         float64
	AvgLoss        float64

	PosSide      int // +1 long, -1 short, 0 flat
	PosSize      float64
	PosAvgPrice  float64
	PosEntryBar  int
	PosEntryTime int64
	PosEntryID   string

	Trades      []StrategyTrade
	Signals     []StrategySignal
	EquityCurve []float64
	FirstBar    int // the bar EquityCurve begins at: Env.TradeFrom
}

const (
	ordEntry = iota
	ordClose
	ordCloseAll
)

type pendingOrder struct {
	kind      int
	id        string
	side      int
	qty       float64
	qtyPct    float64
	limit     float64
	stop      float64
	comment   string
	placedBar int
}

type exitOrder struct {
	id            string
	fromEntry     string
	qty           float64
	qtyPct        float64
	profit        float64
	limit         float64
	loss          float64
	stop          float64
	trailPrice    float64
	trailPoints   float64
	trailOffset   float64
	trailActive   bool
	trailExtreme  float64
	trailStop     float64
	comment       string
	commentProfit string
	commentLoss   string
	commentTrail  string
	placedBar     int
}

type strategyLot struct {
	entryID    string
	qty        float64
	entryPrice float64
	entryFee   float64
	entryBar   int
	entryTime  int64
	// rest is what was left of entryBar once the lot was bought within it;
	// whole is that it was bought at the open.
	rest  market.Bar
	whole bool
}

type strategyState struct {
	cfg StrategyConfig

	cash          float64
	grossProfit   float64
	grossLoss     float64
	winningTrades int
	losingTrades  int

	posSide      int
	posQty       float64
	posAvgPrice  float64
	posEntryFee  float64
	posEntryBar  int
	posEntryTime int64
	posEntryID   string
	entries      int

	lots    []strategyLot
	pending []pendingOrder
	exits   []exitOrder
	trades  []StrategyTrade
	signals []StrategySignal

	equityCurve                      []float64
	posSizeHist                      []float64
	sumPnL, returnSum, returnSquares float64
	returnCount                      int
	peakEquity                       float64
	maxDD                            float64
	maxDDPct                         float64
}

func newStrategyState(cfg StrategyConfig, bars int) *strategyState {
	if cfg.InitialCapital <= 0 {
		cfg.InitialCapital = 10000
	}
	return &strategyState{
		cfg:         cfg,
		cash:        cfg.InitialCapital,
		equityCurve: make([]float64, bars),
		posSizeHist: make([]float64, bars),
		peakEquity:  cfg.InitialCapital,
	}
}

// Only open lots and working orders can overwrite earlier entries. Trades
// and signals append, and the equity and position histories overwrite the tail.
func (st *strategyState) checkpoint(dst *strategyState) *strategyState {
	if dst == nil {
		dst = new(strategyState)
	}
	lots := append(dst.lots[:0], st.lots...)
	pending := append(dst.pending[:0], st.pending...)
	exits := append(dst.exits[:0], st.exits...)
	*dst = *st
	dst.lots, dst.pending, dst.exits = lots, pending, exits
	dst.signals = slices.Clip(st.signals)
	dst.trades = slices.Clip(st.trades)
	return dst
}

func (st *strategyState) ensureLen(n, keep int) {
	st.equityCurve = resizeFloatSlice(st.equityCurve, n, keep)
	st.posSizeHist = resizeFloatSlice(st.posSizeHist, n, keep)
}

func resizeFloatSlice(b []float64, n, keep int) []float64 {
	if cap(b) < n {
		g := make([]float64, n, n+n/4+64)
		copy(g, b[:min(keep, len(b))])
		return g
	}
	b = b[:n]
	if keep < n {
		clear(b[keep:n])
	}
	return b
}

func validPrice(p float64) bool {
	return p > 0 && !math.IsNaN(p) && !math.IsInf(p, 0)
}

func (st *strategyState) fee(price, qty float64) float64 {
	if st.cfg.CommissionValue <= 0 || qty <= 0 || !validPrice(price) {
		return 0
	}
	switch st.cfg.CommissionType {
	case "cash_per_order":
		return st.cfg.CommissionValue
	case "cash_per_contract":
		return qty * st.cfg.CommissionValue
	default: // "percent"
		return price * qty * (st.cfg.CommissionValue / 100.0)
	}
}

func (st *strategyState) openProfit(mark float64) float64 {
	if st.posSide == 0 || !validPrice(mark) {
		return 0
	}
	return (mark-st.posAvgPrice)*float64(st.posSide)*st.posQty - st.posEntryFee
}

func (st *strategyState) equity(mark float64) float64 {
	return st.cash + st.openProfit(mark)
}

func (st *strategyState) slipPrice(price float64, buy bool, tick float64) float64 {
	if st.cfg.Slippage <= 0 || tick <= 0 {
		return price
	}
	slip := float64(st.cfg.Slippage) * tick
	if buy {
		return price + slip
	}
	return math.Max(price-slip, tick)
}

func (st *strategyState) defaultQty(price float64) float64 {
	if !validPrice(price) {
		return 0
	}
	switch st.cfg.DefaultQtyType {
	case "fixed":
		return st.cfg.DefaultQtyValue
	case "cash":
		return st.cfg.DefaultQtyValue / price
	default: // "percent_of_equity"
		eq := math.Max(st.equity(price), 0)
		return eq * (st.cfg.DefaultQtyValue / 100.0) / price
	}
}

func (st *strategyState) syncPos() {
	if len(st.lots) == 0 {
		st.posSide = 0
		st.posQty = 0
		st.posAvgPrice = 0
		st.posEntryFee = 0
		st.posEntryBar = 0
		st.posEntryTime = 0
		st.posEntryID = ""
		st.entries = 0
		return
	}
	var qty, cost, fee float64
	for _, lot := range st.lots {
		qty += lot.qty
		cost += lot.entryPrice * lot.qty
		fee += lot.entryFee
	}
	st.posQty = qty
	if len(st.lots) == 1 {
		st.posAvgPrice = st.lots[0].entryPrice
	} else if qty > 0 {
		st.posAvgPrice = cost / qty
	} else {
		st.posAvgPrice = 0
	}
	st.posEntryFee = fee
	st.posEntryBar = st.lots[0].entryBar
	st.posEntryTime = st.lots[0].entryTime
	st.posEntryID = st.lots[0].entryID
	st.entries = len(st.lots)
}

func (st *strategyState) matchedLotsInfo(entryID string) (qty, avgPrice float64, ok bool) {
	if st.posSide == 0 || len(st.lots) == 0 {
		return 0, 0, false
	}
	var cost, firstPrice float64
	var count int
	for _, lot := range st.lots {
		if entryID != "" && lot.entryID != entryID {
			continue
		}
		if count == 0 {
			firstPrice = lot.entryPrice
		}
		qty += lot.qty
		cost += lot.entryPrice * lot.qty
		count++
	}
	if count == 0 || qty <= 0 {
		return 0, 0, false
	}
	if count == 1 {
		return qty, firstPrice, true
	}
	return qty, cost / qty, true
}

func (st *strategyState) hasEntry(entryID string) bool {
	for _, lot := range st.lots {
		if lot.entryID == entryID {
			return true
		}
	}
	for _, ord := range st.pending {
		if ord.kind == ordEntry && ord.id == entryID {
			return true
		}
	}
	return false
}

func (st *strategyState) pruneExitsForEntry(entryID string) {
	if entryID == "" || st.hasEntry(entryID) {
		return
	}
	kept := st.exits[:0]
	for _, ex := range st.exits {
		if ex.fromEntry != entryID {
			kept = append(kept, ex)
		}
	}
	st.exits = kept
}

// openPosition adds a lot and reports whether it did: an entry past the
// pyramiding limit, or against an open position, changes nothing.
func (st *strategyState) openPosition(side int, qty, price float64, barIdx int, barTime int64, id string) bool {
	if (side != 1 && side != -1) || !validPrice(price) || qty <= 0 || math.IsNaN(qty) || math.IsInf(qty, 0) {
		return false
	}
	if st.posSide != 0 && st.posSide != side {
		return false
	}
	if st.posSide == side {
		maxEntries := max(st.cfg.Pyramiding, 1)
		if len(st.lots) >= maxEntries {
			return false
		}
	}
	st.posSide = side
	st.lots = append(st.lots, strategyLot{
		entryID:    id,
		qty:        qty,
		entryPrice: price,
		entryFee:   st.fee(price, qty),
		entryBar:   barIdx,
		entryTime:  barTime,
		whole:      true,
	})
	st.syncPos()
	return true
}

func (st *strategyState) closeLots(entryID string, closeQty, exitPrice float64, barIdx int, barTime int64, exitID string) bool {
	if st.posSide == 0 || len(st.lots) == 0 || !validPrice(exitPrice) {
		return false
	}
	matchedQty, _, ok := st.matchedLotsInfo(entryID)
	if !ok {
		return false
	}
	targetQty := closeQty
	if targetQty <= 0 || math.IsNaN(targetQty) || targetQty > matchedQty {
		targetQty = matchedQty
	}
	orderExitFee := st.fee(exitPrice, targetQty)
	rem := targetQty
	kept := st.lots[:0]
	closed := false
	for _, lot := range st.lots {
		if (entryID != "" && lot.entryID != entryID) || rem <= 1e-12 {
			kept = append(kept, lot)
			continue
		}
		take := lot.qty
		if take > rem {
			take = rem
		}
		fullLot := lot.qty-take <= 1e-12
		if fullLot {
			take = lot.qty
		}
		frac := 1.0
		if !fullLot {
			frac = take / lot.qty
		}
		entryFeePart := lot.entryFee * frac
		var exitFee float64
		if st.cfg.CommissionType == "cash_per_order" && take < targetQty {
			exitFee = orderExitFee * (take / targetQty)
		} else {
			exitFee = st.fee(exitPrice, take)
		}
		totalFee := entryFeePart + exitFee
		gross := (exitPrice - lot.entryPrice) * float64(st.posSide) * take
		pnl := gross - totalFee
		retPct := 0.0
		if notional := lot.entryPrice * take; notional > 0 {
			retPct = pnl / notional * 100.0
		}
		st.cash += pnl
		st.sumPnL += pnl
		if pnl > 0 {
			st.winningTrades++
			st.grossProfit += pnl
		} else if pnl < 0 {
			st.losingTrades++
			st.grossLoss += -pnl
		}
		st.trades = append(st.trades, StrategyTrade{
			ID:        len(st.trades) + 1,
			EntryID:   lot.entryID,
			ExitID:    exitID,
			Side:      st.posSide,
			Qty:       take,
			EntryBar:  lot.entryBar,
			ExitBar:   barIdx,
			EntryTime: lot.entryTime,
			ExitTime:  barTime,
			Entry:     lot.entryPrice,
			Exit:      exitPrice,
			Fee:       totalFee,
			PnL:       pnl,
			ReturnPct: retPct,
			CumEquity: st.cash,
		})
		rem -= take
		closed = true
		if !fullLot {
			lot.qty -= take
			lot.entryFee -= entryFeePart
			kept = append(kept, lot)
		}
	}
	st.lots = kept
	if closed {
		st.signals = append(st.signals, StrategySignal{
			Bar: barIdx, Time: barTime, Kind: "exit", ID: exitID, Side: st.posSide,
			Price: exitPrice, Qty: targetQty, Comment: exitID,
		})
	}
	st.syncPos()
	return closed
}

func (st *strategyState) hasPendingEntry(id string) bool {
	if id == "" {
		return false
	}
	for _, ord := range st.pending {
		if ord.kind == ordEntry && ord.id == id {
			return true
		}
	}
	return false
}

func (st *strategyState) pruneExitsForFlat(keepEntryID string, placedBar int) {
	kept := st.exits[:0]
	for _, ex := range st.exits {
		if (keepEntryID != "" && (ex.fromEntry == keepEntryID || (ex.fromEntry == "" && ex.placedBar == placedBar))) ||
			st.hasPendingEntry(ex.fromEntry) {
			kept = append(kept, ex)
		}
	}
	if len(kept) == 0 {
		st.exits = nil
		return
	}
	st.exits = kept
}

func (st *strategyState) queueEntry(id string, side int, qty, limit, stop float64, comment string, barIdx int) {
	if side != 1 && side != -1 {
		return
	}
	ord := pendingOrder{
		kind:      ordEntry,
		id:        id,
		side:      side,
		qty:       qty,
		limit:     limit,
		stop:      stop,
		comment:   comment,
		placedBar: barIdx,
	}
	for i := range st.pending {
		if st.pending[i].kind == ordEntry && st.pending[i].id == id {
			st.pending[i] = ord
			return
		}
	}
	st.pending = append(st.pending, ord)
}

func (st *strategyState) queueClose(id, comment string, qty, qtyPct float64, immediate bool, barIdx int, bar market.Bar, tick float64) {
	if immediate {
		st.execClose(id, comment, qty, qtyPct, barIdx, bar.T, bar.C, tick)
		return
	}
	st.pending = append(st.pending, pendingOrder{
		kind:      ordClose,
		id:        id,
		qty:       qty,
		qtyPct:    qtyPct,
		comment:   comment,
		placedBar: barIdx,
	})
}

func (st *strategyState) queueCloseAll(comment string, immediate bool, barIdx int, bar market.Bar, tick float64) {
	if immediate {
		st.execClose("", comment, nan, nan, barIdx, bar.T, bar.C, tick)
		return
	}
	st.pending = append(st.pending, pendingOrder{
		kind:      ordCloseAll,
		comment:   comment,
		placedBar: barIdx,
	})
}

func (st *strategyState) execClose(id, comment string, qty, qtyPct float64, barIdx int, barTime int64, price, tick float64) {
	matchedQty, _, ok := st.matchedLotsInfo(id)
	if !ok {
		return
	}
	closeQty := matchedQty
	if !math.IsNaN(qty) && qty > 0 {
		closeQty = math.Min(qty, matchedQty)
	} else if !math.IsNaN(qtyPct) && qtyPct > 0 {
		closeQty = matchedQty * math.Min(qtyPct, 100.0) / 100.0
	}
	exitID := comment
	if exitID == "" {
		exitID = id
	}
	if exitID == "" {
		exitID = "Close"
	}
	fill := st.slipPrice(price, st.posSide < 0, tick)
	st.closeLots(id, closeQty, fill, barIdx, barTime, exitID)
	if st.posSide == 0 {
		st.pruneExitsForFlat("", -1)
	} else if id != "" {
		st.pruneExitsForEntry(id)
	}
}

func (st *strategyState) registerExit(ex exitOrder) {
	for i := range st.exits {
		if st.exits[i].id == ex.id {
			// Preserve trailing state if already tracking the same exit id.
			ex.trailActive = st.exits[i].trailActive
			ex.trailExtreme = st.exits[i].trailExtreme
			ex.trailStop = st.exits[i].trailStop
			st.exits[i] = ex
			return
		}
	}
	st.exits = append(st.exits, ex)
}

func (st *strategyState) cancel(id string) {
	kept := st.pending[:0]
	for _, ord := range st.pending {
		if ord.id != id {
			kept = append(kept, ord)
		}
	}
	st.pending = kept
	keptEx := st.exits[:0]
	for _, ex := range st.exits {
		if ex.id != id {
			keptEx = append(keptEx, ex)
		}
	}
	st.exits = keptEx
}

func (st *strategyState) cancelAll() {
	st.pending = nil
	st.exits = nil
}

// entryProtection returns the absolute stop and target a strategy.exit
// attached to id, so the live bridge can protect the mirrored order too.
func (st *strategyState) entryProtection(id string, ref float64, tick float64) (float64, float64) {
	sl, tp := math.NaN(), math.NaN()
	for _, ex := range st.exits {
		if ex.fromEntry != id && ex.fromEntry != "" {
			continue
		}
		if validPrice(ex.stop) {
			sl = ex.stop
		} else if !math.IsNaN(ex.loss) && ex.loss > 0 {
			sl = ref - float64(st.posSide)*ex.loss*tick
		}
		if validPrice(ex.limit) {
			tp = ex.limit
		} else if !math.IsNaN(ex.profit) && ex.profit > 0 {
			tp = ref + float64(st.posSide)*ex.profit*tick
		}
	}
	return sl, tp
}

func (st *strategyState) fillEntryOrder(ord pendingOrder, fillPrice float64, barIdx int, barTime int64, tick float64) {
	buy := ord.side > 0
	price := st.slipPrice(fillPrice, buy, tick)
	if !validPrice(price) {
		return
	}
	if st.posSide == -ord.side {
		exitLabel := ord.comment
		if exitLabel == "" {
			exitLabel = ord.id
		}
		st.closeLots("", st.posQty, price, barIdx, barTime, exitLabel)
		st.pruneExitsForFlat(ord.id, ord.placedBar)
	}
	qty := ord.qty
	if math.IsNaN(qty) || qty <= 0 {
		qty = st.defaultQty(price)
	}
	// Live trading mirrors these signals, so an entry the backtest refused
	// must not become one.
	if !st.openPosition(ord.side, qty, price, barIdx, barTime, ord.id) {
		return
	}
	sl, tp := st.entryProtection(ord.id, price, tick)
	st.signals = append(st.signals, StrategySignal{
		Bar: barIdx, Time: barTime, Kind: "entry", ID: ord.id, Side: ord.side,
		Price: price, Qty: qty, SL: sl, TP: tp, Comment: ord.comment,
	})
}

// restOf is what is left of bar once its price has come to each of levels in
// turn: from the last of them on, as a bar opening there. Within a bar the
// price goes as on TradingView, from the open to the nearer of the high and
// the low, to the other, and to the close.
func restOf(bar market.Bar, levels ...float64) market.Bar {
	path := []float64{bar.O, bar.L, bar.H, bar.C}
	if bar.H-bar.O < bar.O-bar.L {
		path[1], path[2] = bar.H, bar.L
	}
	at := path[0]
	path = path[1:]
	for _, level := range levels {
		for len(path) > 1 && (level < min(at, path[0]) || level > max(at, path[0])) {
			at, path = path[0], path[1:]
		}
		at = level
	}
	rest := bar
	rest.O, rest.H, rest.L = at, max(at, slices.Max(path)), min(at, slices.Min(path))
	return rest
}

// fillWithin fills ord at price within bar i, once the price has come by
// way of via. What came before is no part of the bar its exits are held
// against.
func (st *strategyState) fillWithin(ord pendingOrder, price float64, i int, bar market.Bar, tick float64, via ...float64) {
	st.fillEntryOrder(ord, price, i, bar.T, tick)
	if n := len(st.lots); n > 0 && price != bar.O && st.lots[n-1].entryBar == i && st.lots[n-1].entryID == ord.id {
		st.lots[n-1].rest, st.lots[n-1].whole = restOf(bar, append(via, price)...), false
	}
}

// exitBar is what of bar i an exit from entryID is held against: what was
// left of it when the lots it closes were bought within it.
func (st *strategyState) exitBar(entryID string, i int, bar market.Bar) market.Bar {
	rest := bar
	for _, lot := range st.lots {
		if entryID != "" && lot.entryID != entryID {
			continue
		}
		if lot.whole || lot.entryBar != i {
			return bar
		}
		rest = lot.rest
	}
	return rest
}

func (st *strategyState) beforeBar(i int, bar market.Bar, tick float64) {
	// 1. Process pending orders placed on earlier bars.
	if len(st.pending) > 0 {
		remaining := st.pending[:0]
		for _, ord := range st.pending {
			if ord.placedBar >= i {
				remaining = append(remaining, ord)
				continue
			}
			switch ord.kind {
			case ordClose:
				st.execClose(ord.id, ord.comment, ord.qty, ord.qtyPct, i, bar.T, bar.O, tick)
			case ordCloseAll:
				st.execClose("", ord.comment, nan, nan, i, bar.T, bar.O, tick)
			case ordEntry:
				hasLimit := validPrice(ord.limit)
				hasStop := validPrice(ord.stop)
				switch {
				case !hasLimit && !hasStop:
					st.fillEntryOrder(ord, bar.O, i, bar.T, tick)
				case hasLimit && !hasStop:
					if ord.side > 0 && bar.L <= ord.limit {
						st.fillWithin(ord, math.Min(bar.O, ord.limit), i, bar, tick)
					} else if ord.side < 0 && bar.H >= ord.limit {
						st.fillWithin(ord, math.Max(bar.O, ord.limit), i, bar, tick)
					} else {
						remaining = append(remaining, ord)
					}
				case hasStop && !hasLimit:
					if ord.side > 0 && bar.H >= ord.stop {
						st.fillWithin(ord, math.Max(bar.O, ord.stop), i, bar, tick)
					} else if ord.side < 0 && bar.L <= ord.stop {
						st.fillWithin(ord, math.Min(bar.O, ord.stop), i, bar, tick)
					} else {
						remaining = append(remaining, ord)
					}
				default:
					// Stop-limit: trigger on stop, fill at limit if reachable on this bar.
					if ord.side > 0 && bar.H >= ord.stop && bar.L <= ord.limit {
						st.fillWithin(ord, math.Min(math.Max(bar.O, ord.stop), ord.limit), i, bar, tick, max(bar.O, ord.stop))
					} else if ord.side < 0 && bar.L <= ord.stop && bar.H >= ord.limit {
						st.fillWithin(ord, math.Max(math.Min(bar.O, ord.stop), ord.limit), i, bar, tick, min(bar.O, ord.stop))
					} else {
						remaining = append(remaining, ord)
					}
				}
			}
		}
		st.pending = remaining
	}

	// 2. Check active strategy.exit stop/limit/trailing brackets against bar.
	if st.posSide == 0 || len(st.exits) == 0 {
		return
	}
	kept := st.exits[:0]
	var closedEntryIDs []string
	for idx := range st.exits {
		ex := st.exits[idx]
		if st.posSide == 0 {
			if st.hasPendingEntry(ex.fromEntry) {
				kept = append(kept, ex)
			}
			continue
		}
		matchedQty, refPrice, ok := st.matchedLotsInfo(ex.fromEntry)
		if !ok {
			kept = append(kept, ex)
			continue
		}
		bar := st.exitBar(ex.fromEntry, i, bar)
		stopPrice := ex.stop
		if !validPrice(stopPrice) && !math.IsNaN(ex.loss) && ex.loss > 0 {
			stopPrice = refPrice - float64(st.posSide)*ex.loss*tick
		}
		limitPrice := ex.limit
		if !validPrice(limitPrice) && !math.IsNaN(ex.profit) && ex.profit > 0 {
			limitPrice = refPrice + float64(st.posSide)*ex.profit*tick
		}
		// Trailing stop resolution.
		trailHit := false
		trailFill := nan
		hasTrail := !math.IsNaN(ex.trailOffset) && ex.trailOffset > 0
		if hasTrail {
			off := ex.trailOffset * tick
			if !ex.trailActive {
				act := refPrice
				if validPrice(ex.trailPrice) {
					act = ex.trailPrice
				} else if !math.IsNaN(ex.trailPoints) && ex.trailPoints >= 0 {
					act = refPrice + float64(st.posSide)*ex.trailPoints*tick
				}
				if st.posSide > 0 && bar.H >= act {
					ex.trailActive = true
					ex.trailExtreme = bar.H
					ex.trailStop = bar.H - off
				} else if st.posSide < 0 && bar.L <= act {
					ex.trailActive = true
					ex.trailExtreme = bar.L
					ex.trailStop = bar.L + off
				}
			} else {
				if st.posSide > 0 {
					if bar.L <= ex.trailStop {
						trailHit = true
						trailFill = math.Min(bar.O, ex.trailStop)
					} else if bar.H > ex.trailExtreme {
						ex.trailExtreme = bar.H
						ex.trailStop = bar.H - off
					}
				} else {
					if bar.H >= ex.trailStop {
						trailHit = true
						trailFill = math.Max(bar.O, ex.trailStop)
					} else if bar.L < ex.trailExtreme {
						ex.trailExtreme = bar.L
						ex.trailStop = bar.L + off
					}
				}
			}
		}

		// Conservative order: stop checked before limit on same bar.
		filled := false
		fillPrice := nan
		reason := ex.id
		if ex.comment != "" {
			reason = ex.comment
		}
		if st.posSide > 0 {
			if validPrice(stopPrice) && bar.L <= stopPrice {
				filled = true
				fillPrice = st.slipPrice(math.Min(bar.O, stopPrice), false, tick)
				if ex.commentLoss != "" {
					reason = ex.commentLoss
				}
			} else if trailHit {
				filled = true
				fillPrice = st.slipPrice(trailFill, false, tick)
				if ex.commentTrail != "" {
					reason = ex.commentTrail
				}
			} else if validPrice(limitPrice) && bar.H >= limitPrice {
				filled = true
				fillPrice = math.Max(bar.O, limitPrice)
				if ex.commentProfit != "" {
					reason = ex.commentProfit
				}
			}
		} else {
			if validPrice(stopPrice) && bar.H >= stopPrice {
				filled = true
				fillPrice = st.slipPrice(math.Max(bar.O, stopPrice), true, tick)
				if ex.commentLoss != "" {
					reason = ex.commentLoss
				}
			} else if trailHit {
				filled = true
				fillPrice = st.slipPrice(trailFill, true, tick)
				if ex.commentTrail != "" {
					reason = ex.commentTrail
				}
			} else if validPrice(limitPrice) && bar.L <= limitPrice {
				filled = true
				fillPrice = math.Min(bar.O, limitPrice)
				if ex.commentProfit != "" {
					reason = ex.commentProfit
				}
			}
		}
		if filled {
			closeQty := matchedQty
			if !math.IsNaN(ex.qty) && ex.qty > 0 {
				closeQty = math.Min(ex.qty, matchedQty)
			} else if !math.IsNaN(ex.qtyPct) && ex.qtyPct > 0 {
				closeQty = matchedQty * math.Min(ex.qtyPct, 100.0) / 100.0
			}
			if st.closeLots(ex.fromEntry, closeQty, fillPrice, i, bar.T, reason) && ex.fromEntry != "" {
				closedEntryIDs = append(closedEntryIDs, ex.fromEntry)
			}
			continue
		}
		kept = append(kept, ex)
	}
	st.exits = kept
	if st.posSide == 0 {
		st.pruneExitsForFlat("", -1)
	} else {
		for _, id := range closedEntryIDs {
			st.pruneExitsForEntry(id)
		}
	}
}

// idleBar ends a bar before Env.TradeFrom: what the script ordered on it is
// dropped.
func (st *strategyState) idleBar(i int) {
	st.cancelAll()
	st.equityCurve[i], st.posSizeHist[i] = st.cash, 0
}

func (st *strategyState) afterBar(i int, bar market.Bar, tick float64) {
	if st.cfg.ProcessOnClose && len(st.pending) > 0 {
		remaining := st.pending[:0]
		for _, ord := range st.pending {
			switch ord.kind {
			case ordClose:
				st.execClose(ord.id, ord.comment, ord.qty, ord.qtyPct, i, bar.T, bar.C, tick)
			case ordCloseAll:
				st.execClose("", ord.comment, nan, nan, i, bar.T, bar.C, tick)
			case ordEntry:
				if !validPrice(ord.limit) && !validPrice(ord.stop) {
					st.fillEntryOrder(ord, bar.C, i, bar.T, tick)
				} else {
					remaining = append(remaining, ord)
				}
			}
		}
		st.pending = remaining
	}
	eq := st.equity(bar.C)
	if i > 0 {
		prev := st.equityCurve[i-1]
		if prev > 0 && !math.IsNaN(eq) {
			r := (eq - prev) / prev
			st.returnSum += r
			st.returnSquares += r * r
			st.returnCount++
		}
	}
	st.equityCurve[i] = eq
	st.posSizeHist[i] = float64(st.posSide) * st.posQty
	if eq > st.peakEquity {
		st.peakEquity = eq
	}
	if dd := st.peakEquity - eq; dd > st.maxDD {
		st.maxDD = dd
	}
	if st.peakEquity > 0 {
		if ddPct := (st.peakEquity - eq) / st.peakEquity * 100.0; ddPct > st.maxDDPct {
			st.maxDDPct = ddPct
		}
	}
}

func (st *strategyState) finalize(bars []market.Bar, env Env, prev *StrategyResult, from int) *StrategyResult {
	lastClose := 0.0
	if n := len(bars); n > 0 {
		lastClose = bars[n-1].C
	}
	eq := st.equity(lastClose)
	netProfit := eq - st.cfg.InitialCapital
	netPct := 0.0
	if st.cfg.InitialCapital > 0 {
		netPct = netProfit / st.cfg.InitialCapital * 100.0
	}
	total := len(st.trades)
	winRate := 0.0
	avgTrade := 0.0
	if total > 0 {
		winRate = float64(st.winningTrades) / float64(total) * 100.0
		avgTrade = st.sumPnL / float64(total)
	}
	avgWin := 0.0
	if st.winningTrades > 0 {
		avgWin = st.grossProfit / float64(st.winningTrades)
	}
	avgLoss := 0.0
	if st.losingTrades > 0 {
		avgLoss = -st.grossLoss / float64(st.losingTrades)
	}
	pf := 0.0
	switch {
	case st.grossProfit <= 0:
		pf = 0
	case st.grossLoss <= 0:
		pf = math.Inf(1)
	default:
		pf = st.grossProfit / st.grossLoss
	}
	sharpe := computeSharpe(st.returnCount, st.returnSum, st.returnSquares, barsPerYear(bars, env.TradeFrom, env.IntervalMs))
	// A retained result must keep its published equity history. Share the
	// immutable prefix on append; fork it only if a published value changed.
	var curve []float64
	if env.TradeFrom > 0 {
		curve = slices.Clone(st.equityCurve[min(env.TradeFrom, len(bars)):])
	} else if prev != nil && from > 0 && len(prev.EquityCurve) > from && math.Float64bits(prev.EquityCurve[from]) == math.Float64bits(st.equityCurve[from]) {
		curve = append(prev.EquityCurve, st.equityCurve[len(prev.EquityCurve):]...)
	} else {
		curve = slices.Clone(st.equityCurve)
	}
	return &StrategyResult{
		InitialCapital: st.cfg.InitialCapital,
		Equity:         eq,
		Cash:           st.cash,
		NetProfit:      netProfit,
		NetProfitPct:   netPct,
		GrossProfit:    st.grossProfit,
		GrossLoss:      st.grossLoss,
		TotalTrades:    total,
		WinningTrades:  st.winningTrades,
		LosingTrades:   st.losingTrades,
		WinRate:        winRate,
		ProfitFactor:   pf,
		MaxDrawdown:    st.maxDD,
		MaxDrawdownPct: st.maxDDPct,
		SharpeRatio:    sharpe,
		AvgTrade:       avgTrade,
		AvgWin:         avgWin,
		AvgLoss:        avgLoss,
		PosSide:        st.posSide,
		PosSize:        float64(st.posSide) * st.posQty,
		PosAvgPrice:    st.posAvgPrice,
		PosEntryBar:    st.posEntryBar,
		PosEntryTime:   st.posEntryTime,
		PosEntryID:     st.posEntryID,
		Trades:         st.trades,
		Signals:        st.signals,
		EquityCurve:    curve,
		FirstBar:       env.TradeFrom,
	}
}

// computeSharpe calculates the annualized Sharpe ratio from per-bar equity returns.
func computeSharpe(count int, sum, sumSq, perYear float64) float64 {
	if count < 2 {
		return 0
	}
	meanR := sum / float64(count)
	variance := (sumSq - float64(count)*meanR*meanR) / float64(count-1)
	if variance <= 1e-24 {
		return 0
	}
	stdR := math.Sqrt(variance)
	return (meanR / stdR) * math.Sqrt(perYear)
}

// barsPerYear is how many bars a year of this market has, counted over the
// bars traded on: a share has none at night, on weekends and on holidays.
// Under 30 days one weekend more or less would change the count too much, so
// there the market is taken to be always open.
func barsPerYear(bars []market.Bar, tradeFrom int, intervalMs int64) float64 {
	const dayMs = 24 * 3600 * 1000
	const yearMs = 365.0 * dayMs
	// The first return is from the bar before to the first one traded on.
	first, last := max(tradeFrom-1, 0), len(bars)-1
	if first < last {
		if span := bars[last].T - bars[first].T; span >= 30*dayMs {
			return yearMs / (float64(span) / float64(last-first))
		}
	}
	if intervalMs > 0 {
		return yearMs / float64(intervalMs)
	}
	return 252
}

// --- Pine compiler bindings for strategy() and strategy.* ---

var strategyDeclParams = []string{
	"title", "shorttitle", "overlay", "format", "precision", "scale", "pyramiding",
	"calc_on_order_fills", "calc_on_every_tick", "max_bars_back", "backtest_fill_limits_assumption",
	"default_qty_type", "default_qty_value", "initial_capital", "currency", "slippage",
	"commission_type", "commission_value", "process_orders_on_close", "close_entries_rule",
	"margin_long", "margin_short", "explicit_plot_zorder", "max_lines_count", "max_labels_count",
	"max_boxes_count", "max_polylines_count", "risk_free_rate", "use_bar_magnifier",
	"fill_orders_on_standard_ohlc",
}

func paramByName(params []string, a []cx, name string) cx {
	for i, p := range params {
		if p == name && i < len(a) {
			return a[i]
		}
	}
	return cx{k: kMissing}
}

func compileStrategy(c *compiler, a []cx, x *callX) (cx, error) {
	s := c.s
	if s.declared {
		return cx{}, errAt(x.t, "strategy 只能写一次")
	}
	get := func(name string) cx { return paramByName(strategyDeclParams, a, name) }
	title, ok := konstStr(get("title"), "")
	if !ok || title == "" {
		return cx{}, errAt(x.t, "strategy 的第一个参数要是策略名字，如 strategy(\"我的策略\")")
	}
	short, _ := konstStr(get("shorttitle"), "")
	overlayArg := get("overlay")
	overlay, ok := konstNum(overlayArg, 0)
	if !ok {
		return cx{}, errAt(overlayArg.tok, "overlay 要写 true 或 false")
	}
	if f, ok := konstStr(get("format"), "inherit"); ok {
		s.Format = f
		if f == "mintick" {
			s.Format = "price"
		}
	}
	if p, ok := konstNum(get("precision"), -1); ok && p >= 0 {
		s.Precision = min(int(p), 10)
	}
	for _, spec := range []struct {
		name string
		dst  *int
	}{
		{"max_labels_count", &s.MaxLabels},
		{"max_lines_count", &s.MaxLines},
		{"max_boxes_count", &s.MaxBoxes},
	} {
		if n, ok := konstNum(get(spec.name), defaultObjects); ok && !math.IsNaN(n) {
			*spec.dst = min(max(int(n), 1), maxObjects)
		}
	}

	if n, ok := konstNum(get("max_polylines_count"), defaultObjects); ok && !math.IsNaN(n) {
		s.MaxPolylines = min(max(int(n), 1), maxPolylines)
	}

	cfg := StrategyConfig{
		InitialCapital:  10000,
		DefaultQtyType:  "percent_of_equity",
		DefaultQtyValue: 100,
		CommissionType:  "percent",
		CommissionValue: 0,
	}
	if v, ok := konstNum(get("initial_capital"), 10000); ok && v > 0 {
		cfg.InitialCapital = v
	}
	if qt, ok := konstStr(get("default_qty_type"), "percent_of_equity"); ok && qt != "" {
		cfg.DefaultQtyType = qt
	}
	defaultQty := 100.0
	switch cfg.DefaultQtyType {
	case "fixed":
		defaultQty = 1
	case "cash":
		defaultQty = 1000
	}
	cfg.DefaultQtyValue = defaultQty
	if qv, ok := konstNum(get("default_qty_value"), defaultQty); ok && qv > 0 {
		cfg.DefaultQtyValue = qv
	}
	if ct, ok := konstStr(get("commission_type"), "percent"); ok && ct != "" {
		cfg.CommissionType = ct
	}
	if cv, ok := konstNum(get("commission_value"), 0); ok && cv >= 0 {
		cfg.CommissionValue = cv
	}
	if sl, ok := konstNum(get("slippage"), 0); ok && sl >= 0 {
		cfg.Slippage = int(math.Round(sl))
	}
	if py, ok := konstNum(get("pyramiding"), 0); ok && py >= 0 {
		cfg.Pyramiding = int(math.Round(py))
	}
	if poc, ok := konstNum(get("process_orders_on_close"), 0); ok {
		cfg.ProcessOnClose = truth(poc)
	}

	s.Title, s.Short, s.Overlay = title, short, truth(overlay)
	s.IsStrategy, s.Strategy, s.declared = true, cfg, true
	return cx{k: kVoid}, nil
}

func optStrArg(a cx, fn, name string) (func(*Machine) string, error) {
	if !given(a) || isNaX(a) {
		return func(*Machine) string { return "" }, nil
	}
	if a.k != kStr {
		return nil, errAt(a.tok, "%s 的参数 %s 要是文字", fn, name)
	}
	return a.s, nil
}

func optNumArg(a cx, fn, name string) (func(*Machine) float64, error) {
	if !given(a) {
		return func(*Machine) float64 { return nan }, nil
	}
	if a.k != kFloat {
		return nil, errAt(a.tok, "%s 的参数 %s 要是数值", fn, name)
	}
	return a.f, nil
}

func optWhenArg(a cx, fn string) (func(*Machine) bool, error) {
	if !given(a) {
		return func(*Machine) bool { return true }, nil
	}
	if a.k != kFloat {
		return nil, errAt(a.tok, "%s 的参数 %s 要是数值", fn, "when")
	}
	return func(m *Machine) bool { return truth(a.f(m)) }, nil
}

func compileStrategyEntry(c *compiler, a []cx, x *callX) (cx, error) {
	if !given(a[0]) || a[0].k != kStr {
		return cx{}, errAt(x.t, "%s 少了参数 %s", x.fn, "id")
	}
	if !given(a[1]) || a[1].k != kFloat {
		return cx{}, errAt(x.t, "%s 少了参数 %s", x.fn, "direction")
	}
	qtyF, err := optNumArg(a[2], x.fn, "qty")
	if err != nil {
		return cx{}, err
	}
	limitF, err := optNumArg(a[3], x.fn, "limit")
	if err != nil {
		return cx{}, err
	}
	stopF, err := optNumArg(a[4], x.fn, "stop")
	if err != nil {
		return cx{}, err
	}
	commentS, err := optStrArg(a[7], x.fn, "comment")
	if err != nil {
		return cx{}, err
	}
	whenF, err := optWhenArg(a[10], x.fn)
	if err != nil {
		return cx{}, err
	}
	idS, dirF := a[0].s, a[1].f
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		dir := dirF(m)
		side := 0
		if dir > 0 {
			side = 1
		} else if dir < 0 {
			side = -1
		}
		m.strat.queueEntry(idS(m), side, qtyF(m), limitF(m), stopF(m), commentS(m), m.i)
		return nan
	}}, nil
}

func compileStrategyClose(c *compiler, a []cx, x *callX) (cx, error) {
	if !given(a[0]) || a[0].k != kStr {
		return cx{}, errAt(x.t, "%s 少了参数 %s", x.fn, "id")
	}
	commentS, err := optStrArg(a[1], x.fn, "comment")
	if err != nil {
		return cx{}, err
	}
	qtyF, err := optNumArg(a[2], x.fn, "qty")
	if err != nil {
		return cx{}, err
	}
	qtyPctF, err := optNumArg(a[3], x.fn, "qty_percent")
	if err != nil {
		return cx{}, err
	}
	immF, err := optNumArg(a[5], x.fn, "immediately")
	if err != nil {
		return cx{}, err
	}
	whenF, err := optWhenArg(a[7], x.fn)
	if err != nil {
		return cx{}, err
	}
	idS := a[0].s
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		m.strat.queueClose(idS(m), commentS(m), qtyF(m), qtyPctF(m), truth(immF(m)), m.i, m.bars[m.i], m.tick())
		return nan
	}}, nil
}

func compileStrategyCloseAll(c *compiler, a []cx, x *callX) (cx, error) {
	commentS, err := optStrArg(a[0], x.fn, "comment")
	if err != nil {
		return cx{}, err
	}
	immF, err := optNumArg(a[2], x.fn, "immediately")
	if err != nil {
		return cx{}, err
	}
	whenF, err := optWhenArg(a[4], x.fn)
	if err != nil {
		return cx{}, err
	}
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		m.strat.queueCloseAll(commentS(m), truth(immF(m)), m.i, m.bars[m.i], m.tick())
		return nan
	}}, nil
}

func compileStrategyExit(c *compiler, a []cx, x *callX) (cx, error) {
	if !given(a[0]) || a[0].k != kStr {
		return cx{}, errAt(x.t, "%s 少了参数 %s", x.fn, "id")
	}
	fromS, err := optStrArg(a[1], x.fn, "from_entry")
	if err != nil {
		return cx{}, err
	}
	qtyF, err := optNumArg(a[2], x.fn, "qty")
	if err != nil {
		return cx{}, err
	}
	qtyPctF, err := optNumArg(a[3], x.fn, "qty_percent")
	if err != nil {
		return cx{}, err
	}
	profitF, err := optNumArg(a[4], x.fn, "profit")
	if err != nil {
		return cx{}, err
	}
	limitF, err := optNumArg(a[5], x.fn, "limit")
	if err != nil {
		return cx{}, err
	}
	lossF, err := optNumArg(a[6], x.fn, "loss")
	if err != nil {
		return cx{}, err
	}
	stopF, err := optNumArg(a[7], x.fn, "stop")
	if err != nil {
		return cx{}, err
	}
	trailPriceF, err := optNumArg(a[8], x.fn, "trail_price")
	if err != nil {
		return cx{}, err
	}
	trailPointsF, err := optNumArg(a[9], x.fn, "trail_points")
	if err != nil {
		return cx{}, err
	}
	trailOffsetF, err := optNumArg(a[10], x.fn, "trail_offset")
	if err != nil {
		return cx{}, err
	}
	commentS, err := optStrArg(a[12], x.fn, "comment")
	if err != nil {
		return cx{}, err
	}
	commentProfitS, err := optStrArg(a[13], x.fn, "comment_profit")
	if err != nil {
		return cx{}, err
	}
	commentLossS, err := optStrArg(a[14], x.fn, "comment_loss")
	if err != nil {
		return cx{}, err
	}
	commentTrailS, err := optStrArg(a[15], x.fn, "comment_trailing")
	if err != nil {
		return cx{}, err
	}
	whenF, err := optWhenArg(a[21], x.fn)
	if err != nil {
		return cx{}, err
	}
	idS := a[0].s
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		m.strat.registerExit(exitOrder{
			id:            idS(m),
			fromEntry:     fromS(m),
			qty:           qtyF(m),
			qtyPct:        qtyPctF(m),
			profit:        profitF(m),
			limit:         limitF(m),
			loss:          lossF(m),
			stop:          stopF(m),
			trailPrice:    trailPriceF(m),
			trailPoints:   trailPointsF(m),
			trailOffset:   trailOffsetF(m),
			comment:       commentS(m),
			commentProfit: commentProfitS(m),
			commentLoss:   commentLossS(m),
			commentTrail:  commentTrailS(m),
			placedBar:     m.i,
		})
		return nan
	}}, nil
}

func compileStrategyCancel(c *compiler, a []cx, x *callX) (cx, error) {
	if !given(a[0]) || a[0].k != kStr {
		return cx{}, errAt(x.t, "%s 少了参数 %s", x.fn, "id")
	}
	whenF, err := optWhenArg(a[1], x.fn)
	if err != nil {
		return cx{}, err
	}
	idS := a[0].s
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		m.strat.cancel(idS(m))
		return nan
	}}, nil
}

func compileStrategyCancelAll(c *compiler, a []cx, x *callX) (cx, error) {
	whenF, err := optWhenArg(a[0], x.fn)
	if err != nil {
		return cx{}, err
	}
	return cx{k: kVoid, f: func(m *Machine) float64 {
		if m.strat == nil || !whenF(m) {
			return nan
		}
		m.strat.cancelAll()
		return nan
	}}, nil
}

func initStrategyBuiltins() {
	builtinFuncs["strategy"] = &bfn{params: strategyDeclParams, global: true, compile: compileStrategy}
	builtinFuncs["strategy.entry"] = &bfn{
		params:  []string{"id", "direction", "qty", "limit", "stop", "oca_name", "oca_type", "comment", "alert_message", "disable_alert", "when"},
		compile: compileStrategyEntry,
	}
	builtinFuncs["strategy.close"] = &bfn{
		params:  []string{"id", "comment", "qty", "qty_percent", "alert_message", "immediately", "disable_alert", "when"},
		compile: compileStrategyClose,
	}
	builtinFuncs["strategy.close_all"] = &bfn{
		params:  []string{"comment", "alert_message", "immediately", "disable_alert", "when"},
		compile: compileStrategyCloseAll,
	}
	builtinFuncs["strategy.exit"] = &bfn{
		params: []string{
			"id", "from_entry", "qty", "qty_percent", "profit", "limit", "loss", "stop",
			"trail_price", "trail_points", "trail_offset", "oca_name",
			"comment", "comment_profit", "comment_loss", "comment_trailing",
			"alert_message", "alert_profit", "alert_loss", "alert_trailing", "disable_alert", "when",
		},
		compile: compileStrategyExit,
	}
	builtinFuncs["strategy.cancel"] = &bfn{
		params:  []string{"id", "when"},
		compile: compileStrategyCancel,
	}
	builtinFuncs["strategy.cancel_all"] = &bfn{
		params:  []string{"when"},
		compile: compileStrategyCancelAll,
	}

	// Constants.
	builtinVars["strategy.long"] = func(*compiler) cx { return konstX(1) }
	builtinVars["strategy.short"] = func(*compiler) cx { return konstX(-1) }
	for k, v := range map[string]string{
		"strategy.fixed":                        "fixed",
		"strategy.percent_of_equity":            "percent_of_equity",
		"strategy.cash":                         "cash",
		"strategy.commission.percent":           "percent",
		"strategy.commission.cash_per_order":    "cash_per_order",
		"strategy.commission.cash_per_contract": "cash_per_contract",
		"strategy.oca.cancel":                   "cancel",
		"strategy.oca.reduce":                   "reduce",
		"strategy.oca.none":                     "none",
		"strategy.direction.all":                "all",
		"strategy.direction.long":               "long",
		"strategy.direction.short":              "short",
	} {
		val := v
		builtinVars[k] = func(*compiler) cx { return strX(val) }
	}

	// Read-only series variables.
	builtinVars["strategy.position_size"] = func(*compiler) cx {
		v := numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return float64(m.strat.posSide) * m.strat.posQty
		})
		v.hist = func(m *Machine, k int) float64 {
			if m.strat == nil {
				return 0
			}
			if k == 0 {
				return float64(m.strat.posSide) * m.strat.posQty
			}
			if k > m.i {
				return nan
			}
			return m.strat.posSizeHist[m.i-k]
		}
		return v
	}
	builtinVars["strategy.position_avg_price"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil || m.strat.posSide == 0 {
				return nan
			}
			return m.strat.posAvgPrice
		})
	}
	builtinVars["strategy.equity"] = func(*compiler) cx {
		v := numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.equity(m.bars[m.i].C)
		})
		v.hist = func(m *Machine, k int) float64 {
			if m.strat == nil {
				return 0
			}
			if k == 0 {
				return m.strat.equity(m.bars[m.i].C)
			}
			if k > m.i {
				return nan
			}
			return m.strat.equityCurve[m.i-k]
		}
		return v
	}
	builtinVars["strategy.netprofit"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.cash - m.strat.cfg.InitialCapital
		})
	}
	builtinVars["strategy.openprofit"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.openProfit(m.bars[m.i].C)
		})
	}
	builtinVars["strategy.grossprofit"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.grossProfit
		})
	}
	builtinVars["strategy.grossloss"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.grossLoss
		})
	}
	// closedtrades and opentrades are counts as numbers, and at the same time
	// the namespaces of Pine's trade getters (closedtrades.exit_comment(t),
	// opentrades.entry_id(t)). Keep the count as the value and tag the object
	// so c.method routes those getters to initStrategyTradeMethods.
	builtinVars[objClosedTrades] = func(*compiler) cx {
		return objX(objClosedTrades, func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return float64(len(m.strat.trades))
		})
	}
	builtinVars[objOpenTrades] = func(*compiler) cx {
		return objX(objOpenTrades, func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return float64(len(m.strat.lots))
		})
	}
	builtinVars["strategy.wintrades"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return float64(m.strat.winningTrades)
		})
	}
	builtinVars["strategy.losstrades"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return float64(m.strat.losingTrades)
		})
	}
	builtinVars["strategy.initial_capital"] = func(*compiler) cx {
		return numX(func(m *Machine) float64 {
			if m.strat == nil {
				return 0
			}
			return m.strat.cfg.InitialCapital
		})
	}
	initStrategyTradeMethods()
}

// initStrategyTradeMethods registers the getters Pine hangs off
// strategy.closedtrades and strategy.opentrades. Pine indexes trades from
// zero in the order they happened: trades[0] is the first close, and lots[0]
// the first still-open position. An out-of-range or missing index reads as
// an empty string, like Pine's na string.
//
// No trade data needs copying: execClose already stores strategy.exit()'s
// comment in StrategyTrade.ExitID (its id when no comment was given), and
// each open lot keeps the entry id from strategy.entry().
func initStrategyTradeMethods() {
	objMethods[objClosedTrades] = map[string]objMethod{}
	objMethods[objOpenTrades] = map[string]objMethod{}

	closedString := map[string]func(StrategyTrade) string{
		"exit_comment": func(t StrategyTrade) string { return t.ExitID },
		"entry_id":     func(t StrategyTrade) string { return t.EntryID },
	}
	for name, field := range closedString {
		get := field
		objMethods[objClosedTrades][name] = objMethod{
			params: []string{"id", "index"},
			build: func(_ *compiler, o objArgs, _ bool) cx {
				idx := o.num("index", math.NaN())
				return cx{k: kStr, s: func(m *Machine) string {
					if m.strat == nil {
						return ""
					}
					n := idx(m)
					if math.IsNaN(n) || n < 0 || n >= float64(len(m.strat.trades)) {
						return ""
					}
					return get(m.strat.trades[int(n)])
				}}
			},
		}
	}

	objMethods[objOpenTrades]["entry_id"] = objMethod{
		params: []string{"id", "index"},
		build: func(_ *compiler, o objArgs, _ bool) cx {
			idx := o.num("index", math.NaN())
			return cx{k: kStr, s: func(m *Machine) string {
				if m.strat == nil {
					return ""
				}
				n := idx(m)
				if math.IsNaN(n) || n < 0 || n >= float64(len(m.strat.lots)) {
					return ""
				}
				return m.strat.lots[int(n)].entryID
			}}
		},
	}
}
