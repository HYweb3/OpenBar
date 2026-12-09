package main

import (
	"math"
	"slices"

	"candle/market"
)

// Paper trading, shared by the bar replay and the live chart: an account of
// play money with leverage, one position at a time, orders waiting for a
// price, and its record. Prices come to it as bars, in the replay each bar
// it steps to and live each price heard, a bar of one price.

const (
	paperDefaultCapital = 10000.0
	paperFeeRate        = 0.0004 // 0.04% of what changes hands, each side
	// paperMaintenance is the equity a position must keep, of its value:
	// below it the position is closed, liquidated, at the price it reached.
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

// paperPosition is the account's open position. Side is +1 long, -1 short,
// 0 none. Fee is what opening it cost, for the trade's net; SL and TP its
// stop-loss and take-profit prices, 0 for none.
type paperPosition struct {
	Side   int     `json:",omitempty"`
	Qty    float64 `json:",omitempty"`
	Entry  float64 `json:",omitempty"`
	Fee    float64 `json:",omitempty"`
	Time   int64   `json:",omitempty"` // opened, Unix ms
	SL, TP float64 `json:",omitempty"`
}

// paperOrder is an order waiting for its price.
type paperOrder struct {
	ID     int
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
// loss; its equity at a price adds the open position's.
type paperAccount struct {
	Initial    float64
	Leverage   float64
	Cash       float64
	Pos        paperPosition `json:",omitzero"`
	Orders     []paperOrder  `json:",omitempty"`
	Trades     []paperTrade  `json:",omitempty"`
	PeakEquity float64
	MaxDDPct   float64 `json:",omitempty"`
	Curve      []float64
	Last       float64 `json:",omitempty"` // the last price it heard
	Seq        int     `json:",omitempty"` // the last order's ID
	// Symbol is the market a live account trades, while it has a position
	// or an order there; the replay's leaves it empty.
	Symbol     string `json:",omitempty"`
	ReportOpen bool   `json:"-"`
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
	}
}

func validPrice(p float64) bool { return p > 0 && !math.IsInf(p, 0) }

// busy is whether the account has a position or an order.
func (a *paperAccount) busy() bool { return a.Pos.Side != 0 || len(a.Orders) > 0 }

// unrealized is the open position's gain at price, its fees aside.
func (a *paperAccount) unrealized(price float64) float64 {
	if a.Pos.Side == 0 || !validPrice(price) {
		return 0
	}
	return float64(a.Pos.Side) * a.Pos.Qty * (price - a.Pos.Entry)
}

func (a *paperAccount) equity(price float64) float64 { return a.Cash + a.unrealized(price) }

// buyingPower is how much more, in money's worth at price, the account can
// open with its leverage: its equity times the leverage, less the open
// position's worth.
func (a *paperAccount) buyingPower(price float64) float64 {
	if !validPrice(price) {
		return 0
	}
	return max(a.equity(price)*a.Leverage-a.Pos.Qty*price, 0)
}

// liquidation is the price at which the position's equity falls to the
// maintenance margin, 0 with none (or never, as a long without leverage).
func (a *paperAccount) liquidation() float64 {
	p := a.Pos
	if p.Side == 0 || p.Qty <= 0 {
		return 0
	}
	var at float64
	if p.Side > 0 {
		at = (p.Qty*p.Entry - a.Cash) / (p.Qty * (1 - paperMaintenance))
	} else {
		at = (a.Cash + p.Qty*p.Entry) / (p.Qty * (1 + paperMaintenance))
	}
	return max(at, 0)
}

// open adds qty on side at price, the fee paid: a new position, or more of
// the one open on that side at their average price.
func (a *paperAccount) open(side int, qty, price float64, t int64) {
	fee := qty * price * paperFeeRate
	a.Cash -= fee
	if a.Pos.Side == 0 {
		a.Pos = paperPosition{Side: side, Qty: qty, Entry: price, Fee: fee, Time: t}
		return
	}
	total := a.Pos.Qty + qty
	a.Pos.Entry = (a.Pos.Entry*a.Pos.Qty + price*qty) / total
	a.Pos.Qty, a.Pos.Fee = total, a.Pos.Fee+fee
}

// close closes the position at price, for why, and records the trade.
func (a *paperAccount) close(price float64, t int64, why paperExit) bool {
	p := a.Pos
	if p.Side == 0 || !validPrice(price) {
		return false
	}
	gross := float64(p.Side) * p.Qty * (price - p.Entry)
	fee := p.Qty * price * paperFeeRate
	a.Cash += gross - fee
	a.Trades = append(a.Trades, paperTrade{
		ID: len(a.Trades) + 1, Symbol: a.Symbol, Side: p.Side, Qty: p.Qty, Entry: p.Entry, Exit: price,
		Fee: p.Fee + fee, PnL: gross - p.Fee - fee, ReturnPct: float64(p.Side) * (price/p.Entry - 1) * 100,
		EntryTime: p.Time, ExitTime: t, Why: why,
	})
	a.Pos = paperPosition{}
	a.Curve = append(a.Curve, a.Cash)
	a.mark(price)
	return true
}

// fill is an order of side filling at price: against the open position it
// closes it, as TradingView's do without a size to flip; otherwise it opens
// or adds qty, no more than the buying power takes. False for none.
func (a *paperAccount) fill(side int, qty, price float64, t int64) bool {
	if side != 1 && side != -1 || !validPrice(price) {
		return false
	}
	if a.Pos.Side == -side {
		return a.close(price, t, exitManual)
	}
	qty = min(qty, a.buyingPower(price)/(price*(1+paperFeeRate)))
	if qty*price < 1e-6 {
		return false
	}
	a.open(side, qty, price, t)
	a.mark(price)
	return true
}

// sizeAt is the quantity size, a part of the buying power, buys at price.
func (a *paperAccount) sizeAt(size, price float64) float64 {
	if !validPrice(price) {
		return 0
	}
	return size * a.buyingPower(price) / (price * (1 + paperFeeRate))
}

// market fills an order of side for size of the buying power at price now.
func (a *paperAccount) market(side int, size, price float64, t int64) bool {
	return a.fill(side, a.sizeAt(size, price), price, t)
}

// reverse closes the position and opens the other way, as much as the
// buying power then takes, up to the same quantity.
func (a *paperAccount) reverse(price float64, t int64) bool {
	side, qty := a.Pos.Side, a.Pos.Qty
	if side == 0 || !a.close(price, t, exitManual) {
		return false
	}
	a.fill(-side, qty, price, t)
	return true
}

// place has an order of kind wait for price, sized at mark now; against the
// open position it is sized to close it, as fill closes it whole.
func (a *paperAccount) place(kind orderKind, side int, size, price, mark float64, t int64) bool {
	qty := a.sizeAt(size, mark)
	if a.Pos.Side == -side {
		qty = a.Pos.Qty
	}
	if side != 1 && side != -1 || !validPrice(price) || qty <= 0 {
		return false
	}
	a.Seq++
	a.Orders = append(a.Orders, paperOrder{ID: a.Seq, Kind: kind, Side: side, Qty: qty, Price: price, Placed: t})
	return true
}

func (a *paperAccount) cancel(id int) {
	a.Orders = slices.DeleteFunc(a.Orders, func(o paperOrder) bool { return o.ID == id })
}

// mark keeps the peak equity and the deepest drawdown from it at price.
func (a *paperAccount) mark(price float64) {
	if !validPrice(price) {
		return
	}
	a.Last = price
	eq := a.equity(price)
	a.PeakEquity = max(a.PeakEquity, eq)
	if a.PeakEquity > 0 {
		a.MaxDDPct = max(a.MaxDDPct, (a.PeakEquity-eq)/a.PeakEquity*100)
	}
}

// onBar is the market moving through b: the position's liquidation, its
// stop-loss and its take-profit, then the orders waiting, each at its price
// or, where b opened past it, at b's open. Within a bar the worse comes
// first: what closes a position at a loss before what takes its profit.
// It reports whether anything filled.
func (a *paperAccount) onBar(b market.Bar) (filled bool) {
	if !validPrice(b.C) {
		return false
	}
	// down is the price the bar reached falling to p, or opened at below it;
	// up the same rising.
	down := func(p float64) (float64, bool) { return min(b.O, p), b.L <= p }
	up := func(p float64) (float64, bool) { return max(b.O, p), b.H >= p }
	if p := a.Pos; p.Side != 0 {
		loss, why := p.SL, exitStop
		if liq := a.liquidation(); liq > 0 && (loss == 0 || p.Side > 0 && liq > loss || p.Side < 0 && liq < loss) {
			loss, why = liq, exitLiquidated
		}
		against, toward := down, up
		if p.Side < 0 {
			against, toward = up, down
		}
		if at, hit := against(loss); loss > 0 && hit {
			filled = a.close(at, b.T, why)
		} else if at, hit := toward(p.TP); p.TP > 0 && hit {
			filled = a.close(at, b.T, exitTarget)
		}
	}
	for _, o := range slices.Clone(a.Orders) {
		reach := down
		if o.Side > 0 == (o.Kind == orderStop) {
			reach = up
		}
		at, hit := reach(o.Price)
		if !hit {
			continue
		}
		a.cancel(o.ID)
		if a.fill(o.Side, o.Qty, at, b.T) {
			filled = true
		}
	}
	a.mark(b.C)
	return filled
}

// lockedAt is the newest time the account acted at: a replay steps back no
// further than to it, or what was done would not have happened yet.
func (a *paperAccount) lockedAt() int64 {
	at := a.Pos.Time
	for _, tr := range a.Trades {
		at = max(at, tr.ExitTime)
	}
	for _, o := range a.Orders {
		at = max(at, o.Placed)
	}
	return at
}

// paperStats is the account's performance at a price.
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

func (a *paperAccount) stats(price float64) paperStats {
	unr := a.unrealized(price)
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
	if a.Pos.Side != 0 && validPrice(price) {
		st.EquityCurve = append(st.EquityCurve, equity)
	}
	return st
}
