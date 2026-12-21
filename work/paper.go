package main

import (
	"cmp"
	"math"
	"slices"

	"candle/market"
)

// Paper trading, shared by the bar replay and the live chart: an account of
// play money with leverage, its open positions, orders waiting for a price,
// and its record. Prices come to it as bars, in the replay each bar it steps
// to and live each price heard, a bar of one price.
//
// Each 买入 or 卖出, and each order filling, opens a position of its own,
// longs and shorts side by side, each with its own stops. The replay trades
// the chart's market, its positions' Symbol empty; the live account trades
// any, each position and order in its own, valued at the last price heard
// there (Marks).

const (
	paperDefaultCapital = 10000.0
	paperFeeRate        = 0.0004 // 0.04% of what changes hands, each side
	// paperMaintenance is the equity the positions must keep, of their value:
	// below it they are closed, liquidated, at the price it reached.
	paperMaintenance = 0.005
)

// paperLeverages are the leverages to choose from; paperSizes the parts of
// the buying power an order takes.
var (
	paperLeverages = []float64{1, 2, 3, 5, 10, 20, 50, 100}
	paperSizes     = []float64{0.1, 0.25, 0.5, 1}
)

// A paperExit is why a position closed.
type paperExit int8

const (
	exitManual paperExit = iota
	exitStop             // its stop-loss
	exitTarget           // its take-profit
	exitLiquidated
)

// An orderKind is how a waiting order fills: a limit at its price or better,
// a stop once the price reaches it, at the price then.
type orderKind int8

const (
	orderLimit orderKind = iota
	orderStop
)

// paperPosition is one of the account's open positions. Side is +1 long,
// -1 short. Fee is what opening it cost, for the trade's net; SL and TP its
// stop-loss and take-profit prices, 0 for none.
type paperPosition struct {
	ID     int     `json:",omitempty"`
	Symbol string  `json:",omitempty"` // the live account's market, "" the replay's
	Side   int     `json:",omitempty"`
	Qty    float64 `json:",omitempty"`
	Entry  float64 `json:",omitempty"`
	Fee    float64 `json:",omitempty"`
	Time   int64   `json:",omitempty"` // opened, Unix ms
	SL, TP float64 `json:",omitempty"`
}

// gain is the position's gain at price, its fees aside.
func (p paperPosition) gain(price float64) float64 {
	return float64(p.Side) * p.Qty * (price - p.Entry)
}

// movePct is the price's move from the entry to price, in the position's
// favor, in percent.
func (p paperPosition) movePct(price float64) float64 {
	if p.Entry <= 0 {
		return 0
	}
	return float64(p.Side) * (price/p.Entry - 1) * 100
}

// paperOrder is an order waiting for its price.
type paperOrder struct {
	ID     int
	Symbol string `json:",omitempty"`
	Kind   orderKind
	Side   int
	Qty    float64
	Price  float64
	Placed int64 // Unix ms
}

// paperTrade is a position opened and closed.
type paperTrade struct {
	ID        int
	Symbol    string `json:",omitempty"` // the live account's market; the replay's is the chart's
	Side      int
	Qty       float64
	Entry     float64
	Exit      float64
	Fee       float64 // both sides'
	PnL       float64 // net of the fees
	ReturnPct float64 // the price's move, in the position's favor
	EntryTime int64
	ExitTime  int64
	Why       paperExit `json:",omitempty"`
}

// market is the symbol the trade was in: a replay's is the chart's, a live
// account's its own, "" for one from before trades kept theirs.
func (tr paperTrade) market(live bool, chart string) string {
	if !live {
		return chart
	}
	return tr.Symbol
}

// paperAccount is an account of play money. Cash is its balance: the
// initial money, less every fee paid, with every closed trade's gain or
// loss; its equity at a price adds the open positions'.
type paperAccount struct {
	Initial   float64
	Leverage  float64
	Cash      float64
	Positions []paperPosition `json:",omitempty"`
	// LegacyPos is the one position of a file written before there were
	// many; fix moves it into Positions.
	LegacyPos  paperPosition `json:"Pos,omitzero"`
	Orders     []paperOrder  `json:",omitempty"`
	Trades     []paperTrade  `json:",omitempty"`
	PeakEquity float64
	MaxDDPct   float64 `json:",omitempty"`
	Curve      []float64
	// Marks are the last prices heard, by market, "" the replay's.
	Marks map[string]float64 `json:",omitempty"`
	Seq   int                `json:",omitempty"` // the last order's or position's ID
	// LegacySymbol and LegacyLast are the one market of a file from before
	// the account traded many, and its last price; fix gives them to its
	// positions, its orders and its Marks.
	LegacySymbol string  `json:"Symbol,omitzero"`
	LegacyLast   float64 `json:"Last,omitzero"`
	ReportOpen   bool    `json:"-"`
}

func newPaperAccount(initial, leverage float64) paperAccount {
	if !(initial > 0) {
		initial = paperDefaultCapital
	}
	if !slices.Contains(paperLeverages, leverage) {
		leverage = 1
	}
	return paperAccount{Initial: initial, Leverage: leverage, Cash: initial, PeakEquity: initial, Curve: []float64{initial}}
}

// reset starts the account over with its money and leverage, its report
// left as it is.
func (a *paperAccount) reset() {
	open := a.ReportOpen
	*a = newPaperAccount(a.Initial, a.Leverage)
	a.ReportOpen = open
}

// fix makes an account read from a file one to trade with.
func (a *paperAccount) fix() {
	if !(a.Initial > 0) || !slices.Contains(paperLeverages, a.Leverage) || len(a.Curve) == 0 {
		*a = newPaperAccount(a.Initial, a.Leverage)
		return
	}
	if p := a.LegacyPos; p.Side != 0 {
		a.Seq++
		p.ID = a.Seq
		a.Positions = append(a.Positions, p)
	}
	a.LegacyPos = paperPosition{}
	if sym := a.LegacySymbol; sym != "" {
		for i := range a.Positions {
			a.Positions[i].Symbol = cmp.Or(a.Positions[i].Symbol, sym)
		}
		for i := range a.Orders {
			a.Orders[i].Symbol = cmp.Or(a.Orders[i].Symbol, sym)
		}
		if validPrice(a.LegacyLast) {
			a.Marks = map[string]float64{sym: a.LegacyLast}
		}
	}
	a.LegacySymbol, a.LegacyLast = "", 0
}

func validPrice(p float64) bool { return p > 0 && !math.IsInf(p, 0) }

// busy is whether the account has a position or an order.
func (a *paperAccount) busy() bool { return len(a.Positions) > 0 || len(a.Orders) > 0 }

// position is the open position id, nil for none.
func (a *paperAccount) position(id int) *paperPosition {
	for i := range a.Positions {
		if a.Positions[i].ID == id {
			return &a.Positions[i]
		}
	}
	return nil
}

// markets are the markets the live account has a position or an order in.
func (a *paperAccount) markets() []string {
	var out []string
	for _, p := range a.Positions {
		out = append(out, p.Symbol)
	}
	for _, o := range a.Orders {
		out = append(out, o.Symbol)
	}
	slices.Sort(out)
	return slices.DeleteFunc(slices.Compact(out), func(s string) bool { return s == "" })
}

// holds is whether the account has a position or an order in sym.
func (a *paperAccount) holds(sym string) bool { return slices.Contains(a.markets(), sym) }

// in are the positions open in sym.
func (a *paperAccount) in(sym string) []paperPosition {
	var out []paperPosition
	for _, p := range a.Positions {
		if p.Symbol == sym {
			out = append(out, p)
		}
	}
	return out
}

// side is the side every position open in sym is on, 0 with none or both.
func (a *paperAccount) side(sym string) int {
	side := 0
	for _, p := range a.in(sym) {
		if side != 0 && p.Side != side {
			return 0
		}
		side = p.Side
	}
	return side
}

// qtyOn is how much the account holds in sym on side.
func (a *paperAccount) qtyOn(sym string, side int) (qty float64) {
	for _, p := range a.in(sym) {
		if p.Side == side {
			qty += p.Qty
		}
	}
	return qty
}

// markOf is the price p is worth with sym at price: price for a position
// in sym, the last heard in its market for another, its entry while none
// has been heard there.
func (a *paperAccount) markOf(p paperPosition, sym string, price float64) float64 {
	if p.Symbol == sym && validPrice(price) {
		return price
	}
	if m := a.Marks[p.Symbol]; validPrice(m) {
		return m
	}
	return p.Entry
}

// unrealized is the open positions' gain with sym at price, their fees
// aside.
func (a *paperAccount) unrealized(sym string, price float64) (sum float64) {
	for _, p := range a.Positions {
		sum += p.gain(a.markOf(p, sym, price))
	}
	return sum
}

func (a *paperAccount) equity(sym string, price float64) float64 {
	return a.Cash + a.unrealized(sym, price)
}

// buyingPower is how much more, in money's worth, the account can open
// with its leverage with sym at price: its equity times the leverage, less
// what the open positions are worth, longs and shorts alike.
func (a *paperAccount) buyingPower(sym string, price float64) float64 {
	held := 0.0
	for _, p := range a.Positions {
		held += p.Qty * a.markOf(p, sym, price)
	}
	return max(a.equity(sym, price)*a.Leverage-held, 0)
}

// liquidation is the price of sym at which the account's equity falls to
// the maintenance margin of what it holds, the other markets at their last
// prices, and whether sym's price gets there falling; 0 with nothing open
// in sym, or never (a long without leverage). The equity is linear in the
// price P, Cash + others' gain - Σ side·qty·entry + P·Σ side·qty, and the
// margin m·(others' worth + P·Σ qty): they meet at one price.
func (a *paperAccount) liquidation(sym string) (at float64, falling bool) {
	var net, gross, basis float64
	cash, worth := a.Cash, 0.0
	for _, p := range a.Positions {
		if p.Symbol != sym {
			m := a.markOf(p, sym, 0)
			cash, worth = cash+p.gain(m), worth+p.Qty*m
			continue
		}
		s := float64(p.Side)
		net, gross, basis = net+s*p.Qty, gross+p.Qty, basis+s*p.Qty*p.Entry
	}
	slope := net - paperMaintenance*gross
	if gross <= 0 || slope == 0 {
		return 0, false
	}
	if at = (basis - cash + paperMaintenance*worth) / slope; at <= 0 {
		return 0, false
	}
	return at, slope > 0
}

// add opens a position of qty in sym on side at price, the fee paid.
func (a *paperAccount) add(sym string, side int, qty, price float64, t int64) {
	fee := qty * price * paperFeeRate
	a.Cash -= fee
	a.Seq++
	a.Positions = append(a.Positions, paperPosition{ID: a.Seq, Symbol: sym, Side: side, Qty: qty, Entry: price, Fee: fee, Time: t})
}

// open opens a position of its own in sym on side for size of the buying
// power at price, beside those open: 买入 and 卖出. False when there is no
// buying power left for it.
func (a *paperAccount) open(sym string, side int, size, price float64, t int64) bool {
	return a.fill(sym, side, a.sizeAt(sym, size, price), price, t)
}

// close closes position id at price, for why, and records the trade.
func (a *paperAccount) close(id int, price float64, t int64, why paperExit) bool {
	p := a.position(id)
	if p == nil || !validPrice(price) {
		return false
	}
	gross := p.gain(price)
	fee := p.Qty * price * paperFeeRate
	a.Cash += gross - fee
	a.Trades = append(a.Trades, paperTrade{
		ID: len(a.Trades) + 1, Symbol: p.Symbol, Side: p.Side, Qty: p.Qty, Entry: p.Entry, Exit: price,
		Fee: p.Fee + fee, PnL: gross - p.Fee - fee, ReturnPct: p.movePct(price),
		EntryTime: p.Time, ExitTime: t, Why: why,
	})
	sym := p.Symbol
	a.Positions = slices.DeleteFunc(a.Positions, func(q paperPosition) bool { return q.ID == id })
	a.Curve = append(a.Curve, a.Cash)
	a.mark(sym, price)
	return true
}

// closeAll closes the positions in sym on side at price, every one there
// for side 0.
func (a *paperAccount) closeAll(sym string, side int, price float64, t int64, why paperExit) (closed bool) {
	for _, p := range a.in(sym) {
		if side == 0 || p.Side == side {
			closed = a.close(p.ID, price, t, why) || closed
		}
	}
	return closed
}

// fill opens a position of qty in sym on side at price, no more than the
// buying power takes: an order filling. False for none.
func (a *paperAccount) fill(sym string, side int, qty, price float64, t int64) bool {
	if side != 1 && side != -1 || !validPrice(price) {
		return false
	}
	qty = min(qty, a.buyingPower(sym, price)/(price*(1+paperFeeRate)))
	if qty*price < 1e-6 {
		return false
	}
	a.add(sym, side, qty, price, t)
	a.mark(sym, price)
	return true
}

// sizeAt is the quantity size, a part of the buying power, buys in sym at
// price.
func (a *paperAccount) sizeAt(sym string, size, price float64) float64 {
	if !validPrice(price) {
		return 0
	}
	return size * a.buyingPower(sym, price) / (price * (1 + paperFeeRate))
}

// reverse closes what is open in sym, all on one side, and opens the other
// way, as much as the buying power then takes, up to the same quantity.
func (a *paperAccount) reverse(sym string, price float64, t int64) bool {
	side := a.side(sym)
	qty := a.qtyOn(sym, side)
	if side == 0 || !a.closeAll(sym, side, price, t, exitManual) {
		return false
	}
	a.fill(sym, -side, qty, price, t)
	return true
}

// place has an order of kind in sym wait for price, sized at mark now.
func (a *paperAccount) place(sym string, kind orderKind, side int, size, price, mark float64, t int64) bool {
	a.mark(sym, mark)
	qty := a.sizeAt(sym, size, mark)
	if side != 1 && side != -1 || !validPrice(price) || qty <= 0 {
		return false
	}
	a.Seq++
	a.Orders = append(a.Orders, paperOrder{ID: a.Seq, Symbol: sym, Kind: kind, Side: side, Qty: qty, Price: price, Placed: t})
	return true
}

func (a *paperAccount) cancel(id int) {
	a.Orders = slices.DeleteFunc(a.Orders, func(o paperOrder) bool { return o.ID == id })
}

// stopFits is whether at may be a stop-loss (loss) or take-profit of a
// position of side with the price at now: a stop on the side it loses on,
// a target on the side it gains on, so that neither fills the moment it is
// set.
func stopFits(side int, loss bool, at, now float64) bool {
	sign := 1.0
	if loss {
		sign = -1
	}
	return validPrice(at) && (at-now)*float64(side)*sign > 0
}

// setStop sets position id's stop-loss (loss) or take-profit at price, 0
// clearing it, with the price at now; false where it does not fit.
func (a *paperAccount) setStop(id int, loss bool, at, now float64) bool {
	p := a.position(id)
	if p == nil || at != 0 && !stopFits(p.Side, loss, at, now) {
		return false
	}
	if loss {
		p.SL = at
	} else {
		p.TP = at
	}
	return true
}

// mark is price heard in sym: it keeps it, and the peak equity and the
// deepest drawdown from it.
func (a *paperAccount) mark(sym string, price float64) {
	if !validPrice(price) {
		return
	}
	if a.Marks == nil {
		a.Marks = map[string]float64{}
	}
	a.Marks[sym] = price
	eq := a.equity(sym, price)
	a.PeakEquity = max(a.PeakEquity, eq)
	if a.PeakEquity > 0 {
		a.MaxDDPct = max(a.MaxDDPct, (a.PeakEquity-eq)/a.PeakEquity*100)
	}
}

// onBar is sym's market moving through b: each of its positions' stop-loss,
// the liquidation of the account, each of its positions' take-profit, then
// its orders waiting, each at its price or, where b opened past it, at b's
// open. Within a bar the worse comes first: what closes a position at a loss
// before what takes its profit. It reports whether anything filled.
func (a *paperAccount) onBar(sym string, b market.Bar) (filled bool) {
	if !validPrice(b.C) {
		return false
	}
	// down is the price the bar reached falling to p, or opened at below it;
	// up the same rising.
	down := func(p float64) (float64, bool) { return min(b.O, p), b.L <= p }
	up := func(p float64) (float64, bool) { return max(b.O, p), b.H >= p }
	against := func(side int) func(float64) (float64, bool) {
		if side > 0 {
			return down
		}
		return up
	}
	liq, falling := a.liquidation(sym)
	for _, p := range a.in(sym) {
		// A stop past the liquidation price, on the way there, is never
		// reached: the liquidation comes first.
		past := liq > 0 && falling == (p.Side > 0) && (p.SL-liq)*float64(p.Side) < 0
		if at, hit := against(p.Side)(p.SL); p.SL > 0 && !past && hit {
			filled = a.close(p.ID, at, b.T, exitStop) || filled
		}
	}
	if liq, falling := a.liquidation(sym); liq > 0 {
		reach := up
		if falling {
			reach = down
		}
		if at, hit := reach(liq); hit {
			for _, p := range slices.Clone(a.Positions) {
				filled = a.close(p.ID, a.markOf(p, sym, at), b.T, exitLiquidated) || filled
			}
		}
	}
	for _, p := range a.in(sym) {
		if at, hit := against(-p.Side)(p.TP); p.TP > 0 && hit {
			filled = a.close(p.ID, at, b.T, exitTarget) || filled
		}
	}
	for _, o := range slices.Clone(a.Orders) {
		if o.Symbol != sym {
			continue
		}
		reach := down
		if o.Side > 0 == (o.Kind == orderStop) {
			reach = up
		}
		at, hit := reach(o.Price)
		if !hit {
			continue
		}
		a.cancel(o.ID)
		if a.fill(sym, o.Side, o.Qty, at, b.T) {
			filled = true
		}
	}
	a.mark(sym, b.C)
	return filled
}

// lockedAt is the newest time the account acted at: a replay steps back no
// further than to it, or what was done would not have happened yet.
func (a *paperAccount) lockedAt() (at int64) {
	for _, p := range a.Positions {
		at = max(at, p.Time)
	}
	for _, tr := range a.Trades {
		at = max(at, tr.ExitTime)
	}
	for _, o := range a.Orders {
		at = max(at, o.Placed)
	}
	return at
}

// paperStats is the account's performance.
type paperStats struct {
	Initial      float64
	Equity       float64
	Cash         float64
	RealizedPnL  float64
	Unrealized   float64
	NetPnL       float64
	NetPct       float64
	TotalTrades  int
	Wins         int
	Losses       int
	WinRate      float64
	ProfitFactor float64
	MaxDrawdown  float64
	EquityCurve  []float64
}

// stats is the account's performance with sym at price.
func (a *paperAccount) stats(sym string, price float64) paperStats {
	unr := a.unrealized(sym, price)
	equity := a.Cash + unr
	st := paperStats{Initial: a.Initial, Equity: equity, Cash: a.Cash, RealizedPnL: a.Cash - a.Initial, Unrealized: unr,
		NetPnL: equity - a.Initial, TotalTrades: len(a.Trades), MaxDrawdown: a.MaxDDPct}
	if a.Initial > 0 {
		st.NetPct = st.NetPnL / a.Initial * 100
	}
	var won, lost float64
	for _, tr := range a.Trades {
		switch {
		case tr.PnL > 0:
			st.Wins++
			won += tr.PnL
		case tr.PnL < 0:
			st.Losses++
			lost -= tr.PnL
		}
	}
	if st.TotalTrades > 0 {
		st.WinRate = float64(st.Wins) / float64(st.TotalTrades) * 100
	}
	switch {
	case won <= 0:
	case lost <= 0:
		st.ProfitFactor = won
	default:
		st.ProfitFactor = won / lost
	}
	if peak := max(a.PeakEquity, equity); peak > 0 {
		st.MaxDrawdown = max(st.MaxDrawdown, (peak-equity)/peak*100)
	}
	st.EquityCurve = slices.Clone(a.Curve)
	if len(a.Positions) > 0 {
		st.EquityCurve = append(st.EquityCurve, equity)
	}
	return st
}
