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
	// StopOnBreak keeps the legacy behaviour: a breakout cancels the ladder and
	// stops the engine. The default (false) cancels the ladder but keeps the
	// engine alive, then rebuilds it automatically once price returns to the
	// band for gridRecoverTicks consecutive polls.
	StopOnBreak bool `json:",omitempty"`
	MaxOrders   int  `json:",omitempty"` // max live grid orders, 0 = auto (levels*4)
	// DirectionMode is "auto" (detect from closed bars) or "manual".
	// Direction is the manual bias: "both", "short" or "long". An operator
	// choice always wins over the automatic detector.
	DirectionMode string `json:",omitempty"`
	Direction     string `json:",omitempty"`
	// FeeRatePct is the estimated fee per side, in percent. Zero matches a
	// maker-only zero-fee account; it is an estimate, not a venue charge.
	FeeRatePct float64 `json:",omitempty"`
	// CenterMicro adds two tighter rungs on each side of the mid (mid±step/4
	// and mid±step/2) so the highest-dwell zone is covered. Off by default.
	CenterMicro bool `json:",omitempty"`
	// BaseQty is the standing base-position quantity in base units. Empty or
	// zero disables it. BaseSide selects its direction; empty follows the
	// effective grid direction.
	BaseQty  string `json:",omitempty"`
	BaseSide string `json:",omitempty"` // "long", "short", or empty = follow direction
	On       bool   `json:",omitempty"` // running; restored at launch
	// Suppressed is the persisted form of a manual stop. It survives a process
	// restart so AutoStart cannot re-arm a grid the operator deliberately
	// stopped. Only an explicit start (gridStart) clears it.
	Suppressed bool `json:",omitempty"`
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
	// PrevSlot remembers the ladder slot a tracked order had before it was
	// moved to "x" for cancel retry. If that order disappears from the venue
	// it may have filled; the original slot lets the fill check book it and
	// queue its take-profit instead of silently deleting the trade.
	PrevSlot string

	PlacedAt  time.Time
	Submitted bool      // false for a queued opposite leg awaiting its write
	CheckAt   time.Time // last history verification attempt

	// Pair fields describe the opening leg an opposite order closes. They let
	// the audit record carry a realized P&L instead of a bare price.
	PairSig    string
	PairSide   string
	PairPrice  float64
	PairAmount float64
	// ClosedQty accumulates the quantity actually filled on a partial close.
	// A cancelled take-profit that filled only part of its size must keep the
	// remaining exposure reserved instead of releasing the whole rung.
	ClosedQty float64

	// EntryCID links an opposite (reduce-only) leg back to the rung it closes.
	// PendingOpposite marks a confirmed entry that is waiting for that leg:
	// the rung stays reserved until the leg resolves, so a second identical
	// opening order can never be placed while the first is still unclosed.
	EntryCID        string
	PendingOpposite bool
	// Adopted marks a reduce-only close for a position that pre-dates this
	// engine run. Its fill must not queue a new opening leg, and its P&L has no
	// reliable cost basis, so it is journaled without a fabricated profit.
	Adopted bool

	// RungStep is the spacing this rung belongs to: step/4 for a center micro
	// rung, 0 for a normal rung (use the range step). Keeping it on the order
	// makes ladder keys, take-profit spacing and the live-price guard agree on
	// one precision, so two micro rungs never collapse onto one key.
	RungStep float64
	// Base marks the standing base-position entry. Its fill must never queue
	// an opposite take-profit leg: the base is meant to stay open.
	Base bool

	// Exchange confirmation: set only after the order is found in the venue's
	// own order history with a non-zero filled quantity. These fields are what
	// separates a real fill from a local submit/cancel event in the journal.
	FillPrice float64
	FillTime  string // raw exchange timestamp (ms or RFC3339)
	HasFill   bool

	PnL    float64
	Fee    float64
	HasPnL bool

	// VenueTP is the take-profit price attached to this entry at submit time
	// on venues that host protection atomically (e.g. Hyperliquid normalTpsl).
	// When set, the venue owns the closing leg and the local engine must not
	// queue a second reduce-only take-profit after the fill.
	VenueTP       float64
	VenueTPClient string
	SnapFilled    float64 // filled quantity already seen in the account snapshot
	SeenLive      bool    // order observed on the venue at least once; safe to skip the placement grace once it vanishes
}

// gridRuntime is the live, in-memory state of the grid engine. Only the
// settings are persisted; pending order state is rebuilt from the exchange on
// a restart so a stale slot can never place a duplicate order.
type gridRuntime struct {
	// TaskID and TaskName identify one independently running grid task. The
	// legacy main task keeps empty/zero values so its client ids, journal key
	// and persisted behaviour stay byte-for-byte compatible after an upgrade.
	TaskID       string
	TaskName     string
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
	HedgePending bool // breakout hedge submitted, venue outcome not yet known
	// HedgeCID is the client id of the pending hedge. UnknownOutcome keeps
	// HedgePending set; the venue is re-queried by this id before the ladder
	// is allowed to rebuild, so a hedge that may already be live cannot be
	// followed by a fresh opposite rung.
	HedgeCID       string
	HedgeUnknownAt time.Time // last cloid verification attempt
	BreachAt       time.Time
	BackTicks      int                  // consecutive polls with price back inside the frozen band
	HoldBars       int                  // keep the restored band through this many new bars
	Reconciled     bool                 // startup stale-order sweep has run
	FailAt         map[string]time.Time // rung key -> last rejected write
	FailStreak     int                  // consecutive rejected entry writes
	// ReplanBurst is the remaining number of opening rungs to place back-to-back
	// after a settings edit. Without it a changed ladder waits for the 2s timer
	// and places only one rung per tick (and rotates across tasks), so a change
	// to 每侧档数 looked like it never took effect. Each placement still goes
	// through the serialized auto-write slot; the burst only removes the wait.
	ReplanBurst int
	// BasePlaced tracks whether this run has already submitted its standing
	// base entry. BaseQty is a one-time position, not a repeating ladder rung.
	BasePlaced bool
	// Cleanup keeps orders whose cancel has not been confirmed by the venue.
	// A stopped grid must keep managing them (retry cancel / reconcile fills)
	// instead of declaring the ladder gone while a live order still trades.
	Cleanup bool
	// FillBackfillAt throttles the journal fill-history reconciliation. A
	// restart rebuilds g.Orders only from still-live orders, so an entry that
	// filled and left the book cannot be confirmed by gridReconcileFills; its
	// audit row needs an independent check against the venue's fill history.
	FillBackfillAt time.Time
	// DirER, DirSlope and DirConfirm feed the automatic direction detector.
	// Dir is the effective bias shown in the UI; manual mode pins it to the
	// operator's choice.
	Dir          string
	DirER        float64
	DirSlope     float64
	DirConfirm   int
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
	gridAuto    = "auto"
	gridManual  = "manual"
	gridFixed   = "fixed"
	gridPercent = "percent"
	gridBuy     = "buy"
	gridSell    = "sell"
	// Direction values. "both" is the original symmetric grid and the default
	// for every config saved before this setting existed.
	gridBoth              = "both"
	gridShort             = "short"
	gridLong              = "long"
	gridDirManual         = "manual"
	gridMaxSlots          = 64
	gridFillGrace         = 8 * time.Second  // wait for a new order to show up before judging a fill
	gridFillBackfillEvery = 30 * time.Second // how often to reconcile the journal against fill history
	gridRecoverTicks      = 3                // consecutive 2s polls inside the band before re-arming
	gridJournalKey        = "grid"           // groups grid rows in the shared auto-order journal
	// gridMinCloseNotional is the venue's minimum order value. Hyperliquid
	// rejects any order below $10 — including a reduce-only partial close —
	// but exempts a single order that closes the whole position. A tail leg
	// under this value must be promoted to the full net exposure, otherwise it
	// is rejected forever and the residual position can never be flattened.
	gridMinCloseNotional = 10
)

// gridSeqWidth is the fixed decimal width of the sequence suffix in a grid
// client id. Keeping seq at a constant width makes it separable from a rung
// slot whose tail is a price (e.g. "b3686"). The old trailing-digit scan folded
// those price digits into seq, inflating it ~10^4x on every restart until the
// id outgrew the venue's 32-character limit and validateOrder rejected every
// order with "Client ID must be 1 to 32 alphanumeric characters".
const gridSeqWidth = 6

// gridIDSep is an uppercase letter used to delimit the id's fields. Every
// other field is lowercase/digits (taskID is "g"+base36, slot is a direction
// letter plus price, seq is digits), so uppercase X is an unambiguous separator
// that stays inside the venue's [a-zA-Z0-9]{1,32} client-id charset. The slot
// argument may already carry a taskID prefix; a separator is inserted before
// seq so the trailing counter is visually split from a price-bearing slot.
const gridIDSep = "X"

// gridClientID builds a stable, exchange-safe id for one grid slot. The obg
// prefix keeps grid orders distinguishable from manual and strategy orders;
// seq is zero-padded to gridSeqWidth and separated by gridIDSep so read-back is
// unambiguous even when the slot ends in digits, and the fields are easy to
// tell apart when auditing a venue's order history.
func gridClientID(slot string, seq int) string {
	if seq < 0 {
		seq = 0
	}
	// Keep the suffix exactly gridSeqWidth digits so the id can never grow past
	// the venue limit, even after an extremely long run. A grid task places a
	// few hundred orders in its life, so wrapping at 10^width never collides
	// with a still-open order.
	seq = seq % gridSeqMax
	return "obg" + slot + gridIDSep + fmt.Sprintf("%0*d", gridSeqWidth, seq)
}

// gridSameClientID compares a locally tracked grid client id to one read back
// from a venue. On Hyperliquid the wire echoes a hashed cloid rather than the
// original id, so a plain string compare would never match and a filled rung
// would stay reserved forever. The trading layer normalizes both forms.
func gridSameClientID(exchange trading.Exchange, local, venue string) bool {
	if exchange == trading.Hyperliquid {
		return trading.SameClientID(local, venue)
	}
	return local == venue
}

// gridClosedBars drops the still-forming last candle. The background feed
// returns the forming candle as its final element; range detection and
// breakout checks must use closed bars only, otherwise a spike inside the
// current candle widens the band and hides a real breakout.
func gridClosedBars(bars []market.Bar) []market.Bar {
	if len(bars) <= 1 {
		return nil
	}
	return bars[:len(bars)-1]
}

// gridDefaults fills zero values with safe defaults. A run armed before these
// existed gets the same 3-level / auto-range behaviour the UI shows.
func gridDefaults(s gridSettings) gridSettings {
	if s.BaseQty != "" && strings.TrimSpace(s.BaseSide) == "" {
		s.BaseSide = gridBoth
	}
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
	if s.DirectionMode == "" {
		s.DirectionMode = gridAuto
	}
	if s.Direction == "" {
		s.Direction = gridBoth
	}
	return s
}

// gridDirectionLabel renders the effective bias for the status line.
func gridDirectionLabel(dir string) string {
	switch dir {
	case gridShort:
		return lang.T("偏空")
	case gridLong:
		return lang.T("偏多")
	default:
		return lang.T("震荡（对称）")
	}
}

// gridDetectDirection classifies CLOSED bars into a three-state bias. It uses
// the efficiency ratio (net move / total path) to tell a directional walk from
// a genuine back-and-forth, and a short regression slope for the sign. A low
// ER is chop regardless of the net sign; a high ER with a flat slope stays
// neutral. The caller requires two consecutive confirming bars before it
// switches the live bias, so one spike cannot flip the ladder.
func gridDetectDirection(bars []market.Bar, lookback int) (dir string, er, slope float64) {
	dir = gridBoth
	if lookback <= 0 {
		lookback = 20
	}
	if len(bars) < lookback || lookback < 2 {
		return dir, 0, 0
	}
	recent := bars[len(bars)-lookback:]
	path, first, last := 0.0, recent[0].C, recent[len(recent)-1].C
	for i := 1; i < len(recent); i++ {
		path += math.Abs(recent[i].C - recent[i-1].C)
	}
	if path <= 0 || last <= 0 || first <= 0 {
		return dir, 0, 0
	}
	net := math.Abs(last - first)
	er = net / path
	// Normalise the net move by the mid so the slope threshold is scale free.
	slope = (last - first) / ((first + last) / 2) * 100
	if er < 0.35 || math.Abs(slope) < 0.15 {
		return gridBoth, er, slope
	}
	if slope > 0 {
		return gridLong, er, slope
	}
	return gridShort, er, slope
}

// gridEffectiveDirection resolves the bias actually used by the ladder. In
// manual mode the operator's choice is final; in auto mode the live detected
// bias is used, defaulting to the neutral grid until it is confirmed.
func (g *gridRuntime) gridEffectiveDirection() string {
	if gridDefaults(g.Cfg).DirectionMode == gridDirManual {
		return gridDefaults(g.Cfg).Direction
	}
	if g.Dir == gridShort || g.Dir == gridLong {
		return g.Dir
	}
	return gridBoth
}

func gridBaseQty(cfg gridSettings) float64 {
	q := realValue(cfg.BaseQty)
	if q <= 0 {
		return 0
	}
	return q
}

// gridBaseSide resolves the standing base direction. An explicit long/short
// wins; empty follows the grid bias (short -> short base, else long base).
func gridBaseSide(cfg gridSettings, effectiveDir string) string {
	s := strings.ToLower(strings.TrimSpace(cfg.BaseSide))
	switch s {
	case gridShort, gridSell:
		return gridSell
	case gridLong, gridBuy:
		return gridBuy
	}
	if effectiveDir == gridShort {
		return gridSell
	}
	return gridBuy
}

// gridBaseSigned is the signed exposure the standing base contributes to net
// (positive long, negative short). It is excluded from legacy-exposure TP and
// sized into the net cap so the base never gets auto-closed as a stray rung.
func gridBaseSigned(cfg gridSettings, effectiveDir string) float64 {
	q := gridBaseQty(cfg)
	if q <= 0 {
		return 0
	}
	if gridBaseSide(cfg, effectiveDir) == gridSell {
		return -q
	}
	return q
}

// gridRungStep returns the spacing a rung uses for its ladder key, its
// take-profit distance and its live-price guard.
func gridRungStep(o *gridOrder, fallback float64) float64 {
	if o != nil && o.RungStep > 0 {
		return o.RungStep
	}
	return fallback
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

// gridMicroStep is the spacing of the two tighter rungs added near the mid.
// A quarter of the outer step fills the highest-dwell zone that the standard
// ladder leaves empty (its first buy sits a full step below the mid).
func gridMicroStep(step float64) float64 {
	if step <= 0 {
		return 0
	}
	return step / 4
}

// gridMicroPrices returns the two inner rungs on each side of the mid. They
// are only used when CenterMicro is enabled. Keeping them in a separate helper
// lets the ladder, the preview diagram and the tests all use one definition.
func gridMicroPrices(r gridRange) (buys, sells []float64) {
	s := gridMicroStep(r.Step)
	if !r.Valid || s <= 0 {
		return nil, nil
	}
	eps := s * 0.1
	if p := roundPriceForGrid(r.Mid-s, s); p > r.Low+eps {
		buys = append(buys, p)
	}
	if p := roundPriceForGrid(r.Mid-2*s, s); p > r.Low+eps {
		buys = append(buys, p)
	}
	if p := roundPriceForGrid(r.Mid+s, s); p < r.High-eps {
		sells = append(sells, p)
	}
	if p := roundPriceForGrid(r.Mid+2*s, s); p < r.High-eps {
		sells = append(sells, p)
	}
	return buys, sells
}

// gridPlanPrices returns the entry levels for both sides, top-down. Buy levels
// sit below the mid and sell levels above it, one step apart; prices are kept
// inside the band so orders never hang outside the detected range. A directional
// bias shifts weight to one side of the mid without opening a naked position:
// short puts one extra sell rung above and drops one buy rung below, long does
// the opposite. The symmetric default keeps the original 3/3 ladder.
func gridPlanPrices(r gridRange, levels int, dir string) (buys, sells []float64) {
	if !r.Valid || r.Step <= 0 || levels <= 0 {
		return nil, nil
	}
	buyLevels, sellLevels := levels, levels
	switch dir {
	case gridShort:
		if levels > 1 {
			buyLevels = levels - 1
		}
		sellLevels = levels + 1
	case gridLong:
		buyLevels = levels + 1
		if levels > 1 {
			sellLevels = levels - 1
		}
	}
	eps := r.Step * 0.1
	for i := 1; i <= buyLevels; i++ {
		p := r.Mid - r.Step*float64(i)
		if p < r.Low+eps {
			break
		}
		buys = append(buys, roundPriceForGrid(p, r.Step))
	}
	for i := 1; i <= sellLevels; i++ {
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

// gridRung is one ladder level with the precision it must be keyed and
// formatted at. Outer rungs use the range step; center micro rungs use step/4.
type gridRung struct {
	Side  string
	Price float64
	Step  float64 // >0 means a micro rung; 0 means the range step
}

// gridLadderRungs is the single source of truth for the planned ladder. When
// CenterMicro is off it is exactly gridPlanPrices; when on, two tighter rungs
// per side are prepended so the mid zone — where price dwells most — is covered.
func gridLadderRungs(r gridRange, levels int, dir string, micro bool) []gridRung {
	buys, sells := gridPlanPrices(r, levels, dir)
	var out []gridRung
	if micro {
		mb, ms := gridMicroPrices(r)
		for _, p := range mb {
			out = append(out, gridRung{Side: gridBuy, Price: p, Step: gridMicroStep(r.Step)})
		}
		for _, p := range ms {
			out = append(out, gridRung{Side: gridSell, Price: p, Step: gridMicroStep(r.Step)})
		}
	}
	for _, p := range buys {
		out = append(out, gridRung{Side: gridBuy, Price: p})
	}
	for _, p := range sells {
		out = append(out, gridRung{Side: gridSell, Price: p})
	}
	return out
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

// formatGridCloseQty renders a reduce-only/closing quantity without binary
// floating-point dust. A venue fill of 0.01 parsed back from history is often
// 0.009999999999999998; formatting it with 'f', -1 forwards that tail to the
// wire, and Binance answers -1111 "Precision is over the maximum defined for
// this asset" — leaving an open position with no protective closing leg.
// Grid close quantities never need more than 8 decimals (the same cap used by
// the lot-size formatter), so round to 8 and trim trailing zeros. This keeps
// every legitimate size while dropping only the arithmetic artifact.
func formatGridCloseQty(v float64) string {
	s := strconv.FormatFloat(v, 'f', 8, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

// gridTickFromStep returns the smallest price increment implied by the step's
// display precision. It is the floor for the live-price guard, so a gap that
// rounds to less than one tick can never make a limit order marketable.
func gridTickFromStep(step float64) float64 {
	places := 0
	for v := step; v > 0 && v < 1 && places < 8; v *= 10 {
		places++
	}
	return math.Pow(10, -float64(places))
}

// gridOpeningPriceGap is the minimum distance an opening limit must keep from
// the live quote: half a rung, but never less than one displayed tick.
func gridOpeningPriceGap(step float64) float64 {
	gap := step / 2
	if tick := gridTickFromStep(step); gap < tick {
		gap = tick
	}
	if gap <= 0 {
		return 0
	}
	return gap
}

// gridOpeningCrossesLive reports whether an opening limit is already on the
// wrong side of the market. A sell must sit at least one gap ABOVE the live
// price and a buy at least one gap BELOW it; anything closer would be taken
// immediately at the market instead of earning the grid spread. Reduce-only
// take-profit legs never call this: their job is to close exposure, not wait
// for a better entry. An unknown live price leaves the guard inert, matching
// the breakout check which also treats a zero quote as "no signal".
func gridOpeningCrossesLive(side string, price, live, step float64) bool {
	if live <= 0 || price <= 0 || step <= 0 {
		return false
	}
	gap := gridOpeningPriceGap(step)
	if side == gridSell {
		return price <= live+gap
	}
	return side == gridBuy && price >= live-gap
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

// gridRecoveryInRange is stricter than gridBreached: after a breakout the
// engine only re-arms once price is really back between the original edges,
// not merely inside the old breakout buffer. A wick back to the edge is not
// enough to rebuild a ladder.
func gridRecoveryInRange(r gridRange, price float64) bool {
	if !r.Valid || !validPrice(price) {
		return false
	}
	return price >= r.Low && price <= r.High
}

// gridSideIncreasesExposure reports whether a new opening order on side would
// grow the current net position. Reducing orders can be placed even when the
// net cap is full: the worst they can do is bring the position back towards
// flat, and a cancelled one leaves the exposure exactly where it was.
func gridSideIncreasesExposure(net float64, side string) bool {
	if net > 1e-9 {
		return side == gridBuy
	}
	if net < -1e-9 {
		return side == gridSell
	}
	return true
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
		r, _ = gridDetectRange(gridClosedBars(g.feed.snapshot()), s.Lookback, s.WidthPct)
	} else if c := a.activeCell(); c != nil {
		r, _ = gridDetectRange(gridClosedBars(c.bars), s.Lookback, s.WidthPct)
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
