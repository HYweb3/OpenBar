package main

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/trading"
)

// gridSettings is the persisted configuration of the oscillation grid trader.
// Credentials are never stored: AccountID only names a saved API profile and
// is resolved to a frozen trading.Config when the grid is armed.
type gridSettings struct {
	Symbol       string  `json:",omitempty"` // chart symbol, e.g. BTCUSDT.P
	Interval     string  `json:",omitempty"` // bar size used for range detection
	AccountID    string  `json:",omitempty"` // saved API profile id
	RangeMode    string  `json:",omitempty"` // "auto" (default) or "manual"
	Lookback     int     `json:",omitempty"` // closed bars for auto range detection
	WidthPct     float64 `json:",omitempty"` // max (high-low)/mid % to count as oscillating
	ManualLow    float64 `json:",omitempty"`
	ManualHigh   float64 `json:",omitempty"`
	Step         float64 `json:",omitempty"` // absolute gap between levels; 0 → use StepPct
	StepPct      float64 `json:",omitempty"` // gap as % of range mid
	Levels       int     `json:",omitempty"` // levels per side (default 3)
	SizeMode     string  `json:",omitempty"` // "percent" or "fixed"
	SizePct      float64 `json:",omitempty"` // fraction of equity per order
	Amount       string  `json:",omitempty"` // fixed base/contract quantity per order
	AutoStart    bool    `json:",omitempty"` // detect oscillation and start/stop automatically
	HedgeOnBreak bool    `json:",omitempty"` // hedge the net position when price breaks the range
	MaxOrders    int     `json:",omitempty"` // max live grid orders, 0 = auto (levels*4)
	On           bool    `json:",omitempty"` // running; restored at launch
}

// gridRange is the active oscillating band and the derived order ladder.
type gridRange struct {
	Low, High, Mid, Step float64
	Source               string // "auto" or "manual"
	Valid                bool
}

// gridOrder is one tracked grid slot. ClientID is stable so fills and cancels
// can be matched to a slot across polls and across a restart.
type gridOrder struct {
	Slot       string // "b1".., "s1".., "t" (opposite leg), "h" (hedge)
	ClientID   string
	JournalSig string // unique audit key (client id + nonce), survives restarts
	Side       string // "buy" or "sell"
	Price      float64
	Amount     string
	ReduceOnly bool   // opposite legs flatten the opening fill, locking the spread
	Status     string // "live", "filling" while history is checked, "pending" awaiting its opposite leg
	CheckTries int    // history checks that reported a fill without a quantity

	// Cancel retry state for a leftover obg* order adopted at startup. It stays
	// tracked until the venue confirms the cancel, so a failed cancel is retried
	// instead of silently leaving an unmanaged live order behind.
	CancelAt    time.Time
	CancelTries int

	PlacedAt   time.Time
	Submitted  bool      // false for a queued opposite leg awaiting its write
	CheckAt    time.Time // last history verification attempt

	// Pair fields describe the opening leg an opposite order closes. They let
	// the audit record carry a realized P&L instead of a bare price.
	PairSig    string
	PairSide   string
	PairPrice  float64
	PairAmount float64

	// EntryCID links an opposite (reduce-only) leg back to the rung it closes.
	// PendingOpposite marks a confirmed entry that is waiting for that leg:
	// the rung stays reserved until the leg resolves, so a second identical
	// opening order can never be placed while the first is still unclosed.
	EntryCID        string
	PendingOpposite bool

	// Exchange confirmation: set only after the order is found in the venue's
	// own order history with a non-zero filled quantity. These fields are what
	// separates a real fill from a local submit/cancel event in the journal.
	FillPrice float64
	FillTime  string // raw exchange timestamp (ms or RFC3339)
	HasFill   bool

	PnL    float64
	Fee    float64
	HasPnL bool
}

// gridRuntime is the live, in-memory state of the grid engine. Only the
// settings are persisted; pending order state is rebuilt from the exchange on
// a restart so a stale slot can never place a duplicate order.
type gridRuntime struct {
	Cfg          gridSettings
	Identity     realIdentity
	feed         *backgroundFeed
	probe        *backgroundFeed // auto-start detector, idle while running
	On           bool
	Range        gridRange
	Orders       map[string]*gridOrder // clientID -> order
	seq          int
	PollAt       time.Time
	LastBarT     int64
	Error        string
	Status       string
	Breached     bool
	manualStop   bool // operator stopped the grid; auto detection must not restart it
	HedgeSide    string
	BreachAt     time.Time
	Reconciled   bool                 // startup stale-order sweep has run
	FailAt       map[string]time.Time // rung key -> last rejected write
	FailStreak   int                  // consecutive rejected entry writes
	Editing      bool
	AccountMenu  bool
	SymbolMenu   bool
	IntervalMenu bool
	// Draft text inputs; kept as strings so a partially typed number survives
	// a rebuild and is validated only on start.
	LowText, HighText, StepText, StepPctText string
	SizePctText                              string
}

// gridChoice is one option in the symbol/interval picker menus.
type gridChoice struct {
	value string
	label string
}

const (
	gridAuto       = "auto"
	gridManual     = "manual"
	gridFixed      = "fixed"
	gridPercent    = "percent"
	gridBuy        = "buy"
	gridSell       = "sell"
	gridMaxSlots   = 64
	gridFillGrace  = 8 * time.Second // wait for a new order to show up before judging a fill
	gridJournalKey = "grid"          // groups grid rows in the shared auto-order journal
)

// gridClientID builds a stable, exchange-safe id for one grid slot. The obg
// prefix keeps grid orders distinguishable from manual and strategy orders.
func gridClientID(slot string, seq int) string {
	return "obg" + slot + strconv.Itoa(seq)
}

// gridDefaults fills zero values with safe defaults. A run armed before these
// existed gets the same 3-level / auto-range behaviour the UI shows.
func gridDefaults(s gridSettings) gridSettings {
	if s.RangeMode == "" {
		s.RangeMode = gridAuto
	}
	if s.Lookback <= 0 {
		s.Lookback = 20
	}
	if s.WidthPct <= 0 {
		s.WidthPct = 3
	}
	if s.Levels <= 0 {
		s.Levels = 3
	}
	if s.StepPct <= 0 && s.Step <= 0 {
		s.StepPct = 0.3
	}
	if s.SizeMode == "" {
		s.SizeMode = gridPercent
	}
	if s.SizeMode == gridPercent && s.SizePct <= 0 {
		s.SizePct = 0.02
	}
	return s
}

// gridDetectRange derives an oscillating band from the last lookback closed
// bars. The band qualifies only when its width stays under widthPct, so a
// trending market never gets a grid hung inside it.
func gridDetectRange(bars []market.Bar, lookback int, widthPct float64) (gridRange, bool) {
	r := gridRange{Source: gridAuto}
	if lookback <= 0 {
		lookback = 20
	}
	if len(bars) < lookback || widthPct <= 0 {
		return r, false
	}
	recent := bars[len(bars)-lookback:]
	hi, lo := recent[0].H, recent[0].L
	for _, b := range recent {
		if b.H > hi {
			hi = b.H
		}
		if b.L < lo {
			lo = b.L
		}
	}
	if hi <= 0 || lo <= 0 || hi <= lo {
		return r, false
	}
	mid := (hi + lo) / 2
	if (hi-lo)/mid*100 > widthPct {
		return r, false
	}
	r.Low, r.High, r.Mid = lo, hi, mid
	r.Valid = true
	return r, true
}

// gridManualRange validates a user-supplied band.
func gridManualRange(low, high float64) (gridRange, bool) {
	r := gridRange{Source: gridManual}
	if low <= 0 || high <= low || !validPrice(low) || !validPrice(high) {
		return r, false
	}
	r.Low, r.High, r.Mid = low, high, (low+high)/2
	r.Valid = true
	return r, true
}

// gridResolveStep turns the configured gap into an absolute price step.
func gridResolveStep(r *gridRange, cfg gridSettings) float64 {
	step := cfg.Step
	if step <= 0 && cfg.StepPct > 0 {
		step = r.Mid * cfg.StepPct / 100
	}
	if step <= 0 || !validPrice(step) {
		return 0
	}
	r.Step = step
	return step
}

// gridPlanPrices returns the entry levels for both sides, top-down. Buy levels
// sit below the mid and sell levels above it, one step apart; prices are kept
// inside the band so orders never hang outside the detected range.
func gridPlanPrices(r gridRange, levels int) (buys, sells []float64) {
	if !r.Valid || r.Step <= 0 || levels <= 0 {
		return nil, nil
	}
	eps := r.Step * 0.1
	for i := 1; i <= levels; i++ {
		p := r.Mid - r.Step*float64(i)
		if p < r.Low+eps {
			break
		}
		buys = append(buys, roundPriceForGrid(p, r.Step))
	}
	for i := 1; i <= levels; i++ {
		p := r.Mid + r.Step*float64(i)
		if p > r.High-eps {
			break
		}
		sells = append(sells, roundPriceForGrid(p, r.Step))
	}
	// Nearest-to-mid first so the first orders placed are the likeliest fills.
	// Buys are ascending from the low, so reverse them; sells are already built
	// ascending from the mid.
	sort.Sort(sort.Reverse(sort.Float64Slice(buys)))
	return buys, sells
}

// roundPriceForGrid rounds to the step's decimal precision so the wire price
// never carries meaningless digits (Hyperliquid and others reject those).
func roundPriceForGrid(p, step float64) float64 {
	places := 0
	for v := step; v > 0 && v < 1 && places < 8; v *= 10 {
		places++
	}
	f := math.Pow(10, float64(places))
	return math.Round(p*f) / f
}

// gridBreached reports whether price has left the band beyond one step of
// buffer. A touch of the edge is not a breakout; a close beyond it is.
func gridBreached(r gridRange, price float64) bool {
	if !r.Valid || !validPrice(price) || r.Step <= 0 {
		return false
	}
	buf := r.Step
	return price > r.High+buf || price < r.Low-buf
}

// gridOppositePrice is the take-profit price for a filled grid order: one
// step to the other side of the fill. It is the core of the refill cycle.
func gridOppositePrice(fillPrice, step float64, wasBuy bool) float64 {
	if wasBuy {
		return roundPriceForGrid(fillPrice+step, step)
	}
	return roundPriceForGrid(fillPrice-step, step)
}

// gridPreviewRange returns the band the UI draws. A running grid uses its
// live range; a stopped one previews from manual bounds or, in auto mode, from
// the active chart's closed bars, so the ladder can be checked before arming.
// It never places orders and never mutates runtime state.
func (a *application) gridPreviewRange(cfg gridSettings) gridRange {
	if g := &a.grid; g.On && g.Range.Valid && g.Range.Step > 0 {
		return g.Range
	}
	s := gridDefaults(cfg)
	var r gridRange
	if s.RangeMode == gridManual {
		r, _ = gridManualRange(s.ManualLow, s.ManualHigh)
	} else if g := &a.grid; g.On && g.feed != nil {
		// A running grid must preview the band from its own K-line source,
		// not from whichever chart happens to be in front.
		r, _ = gridDetectRange(g.feed.snapshot(), s.Lookback, s.WidthPct)
	} else if c := a.activeCell(); c != nil {
		r, _ = gridDetectRange(c.bars, s.Lookback, s.WidthPct)
	}
	if r.Valid {
		gridResolveStep(&r, s)
	}
	return r
}

// gridPositionTotals reads the grid account snapshot for one symbol. Both the
// side and the venue's positionSide are checked so a hedge-mode short is not
// mistaken for a long.
func gridPositionTotals(id realIdentity, st *autoAccountState) (long, short float64) {
	if st == nil {
		return 0, 0
	}
	for _, p := range st.Positions {
		if p.Symbol != id.Symbol {
			continue
		}
		qty := realValue(p.Amount)
		if qty <= 0 {
			continue
		}
		side := strings.ToLower(p.Side + " " + p.PositionSide)
		if strings.Contains(side, "short") || strings.Contains(side, "sell") {
			short += qty
		} else {
			long += qty
		}
	}
	return long, short
}

// gridLotSize resolves one order's amount from the frozen config and the
// account's cached state. Percent sizing follows the same balance/leverage
// rules as strategy orders so a grid never over-commits an account.
func (a *application) gridLotSize(cfg gridSettings, st *autoAccountState, symbol string, price float64) (string, string) {
	s := gridSettingsDefaults(cfg)
	if s.SizeMode == gridFixed {
		return strings.TrimSpace(s.Amount), ""
	}
	run := autoRunCfg{SizeMode: gridPercent, SizePct: s.SizePct, Account: st.Config}
	return a.autoOrderAmount(&run, st, symbol, strconv.FormatFloat(price, 'f', -1, 64))
}

func (a *application) gridIdentity(cfg gridSettings) (realIdentity, error) {
	c, err := a.autoAccountByID(cfg.AccountID)
	if err != nil {
		return realIdentity{}, err
	}
	if c.Market != trading.Perpetual {
		return realIdentity{}, fmt.Errorf("%s", lang.T("震荡网格仅支持永续合约账户"))
	}
	native, err := realChartSymbol(c, cfg.Symbol)
	if err != nil {
		return realIdentity{}, err
	}
	return realIdentity{Config: c, Symbol: native, Chart: cfg.Symbol}, nil
}

// gridSettingsDefaults is the value-form of gridDefaults for callers that
// hold a copy rather than a pointer.
func gridSettingsDefaults(s gridSettings) gridSettings { return gridDefaults(s) }

// gridMaxLive returns the cap on simultaneously live grid orders.
func gridMaxLive(s gridSettings) int {
	s = gridDefaults(s)
	if s.MaxOrders > 0 {
		return s.MaxOrders
	}
	return s.Levels * 4
}

func (g *gridRuntime) liveCount() int {
	n := 0
	for _, o := range g.Orders {
		if o != nil && o.Status != "" && !o.PendingOpposite {
			n++
		}
	}
	return n
}
