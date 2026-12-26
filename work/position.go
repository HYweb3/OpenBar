package main

import (
	"fmt"
	"math"
	"strconv"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// The long and short position tools, after TradingView's: a box from the
// entry to the take-profit and to the stop-loss, which reads out how far
// each is and the risk/reward ratio. Its points are the entry, the
// take-profit and the stop-loss, all three at the box's left edge, and its
// right edge at the entry's price. One click places it.

const (
	positionBars   = 20   // how wide a new box is
	defaultAccount = 1000 // in what the market is priced in
	defaultRisk    = 1    // percent of the account
	// positionMidW and positionMidH are the half size, in DIPs, of the grip
	// on a position's entry line, which moves the entry price up and down.
	positionMidW = 13
	positionMidH = 6
	// All three labels on a position (take-profit, entry, stop-loss) share
	// one font size and weight so none reads smaller than the others.
	positionLabelSize   = 11.5
	positionLabelWeight = 500
)

func account(d *drawing) float64 {
	if d.Account > 0 {
		return d.Account
	}
	return defaultAccount
}

func riskPct(d *drawing) float64 {
	if d.Risk > 0 {
		return d.Risk
	}
	return defaultRisk
}

// riskMoney is what the stop-loss loses: the risk in money, or that part
// of the account.
func riskMoney(d *drawing) float64 {
	if d.RiskAmt {
		if d.Risk > 0 {
			return d.Risk
		}
		return account(d) * defaultRisk / 100
	}
	return account(d) * riskPct(d) / 100
}

// positionSize is how much to buy or sell for the stop-loss to lose the
// risk; false without a stop-loss away from the entry.
func positionSize(d *drawing) (float64, bool) {
	per := math.Abs(d.Pts[0].P - d.Pts[2].P)
	if per == 0 {
		return 0, false
	}
	return riskMoney(d) / per, true
}

// qtyText is a quantity to about four digits.
func qtyText(q float64) string {
	d := 2
	if q > 0 {
		d = min(max(3-int(math.Floor(math.Log10(q))), 0), 8)
	}
	return strconv.FormatFloat(q, 'f', d, 64)
}

func isPosition(kind string) bool { return kind == "long" || kind == "short" }

// position places d, a new box, entered at pt: the stop-loss a twentieth
// of the prices on screen away, the take-profit twice that on the other side.
func position(d drawing, pt point, m mapper) drawing {
	risk := (m.sc.hi - m.sc.lo) * 0.05
	if d.Kind == "short" {
		risk = -risk
	}
	end := point{T: m.timeAt(m.idx(pt.T) + positionBars), P: pt.P}
	d.Pts = []point{pt, {T: pt.T, P: pt.P + 2*risk}, {T: pt.T, P: pt.P - risk}, end}
	return d
}

// fixPosition keeps a box square after one of its points moved: the
// take-profit and the stop-loss at the entry's time, the right edge at its
// price, and each on its side of it.
func fixPosition(d *drawing) {
	e := d.Pts[0]
	d.Pts[1].T, d.Pts[2].T, d.Pts[3].P = e.T, e.T, e.P
	if d.Kind == "long" {
		d.Pts[1].P, d.Pts[2].P = max(d.Pts[1].P, e.P), min(d.Pts[2].P, e.P)
	} else {
		d.Pts[1].P, d.Pts[2].P = min(d.Pts[1].P, e.P), max(d.Pts[2].P, e.P)
	}
}

// riskReward is the reward over the risk; false without risk.
func riskReward(d *drawing) (float64, bool) {
	risk := math.Abs(d.Pts[0].P - d.Pts[2].P)
	if risk == 0 {
		return 0, false
	}
	return math.Abs(d.Pts[1].P-d.Pts[0].P) / risk, true
}

// movePct is the plain distance of price v from the entry, as a percentage
// of the entry and without a sign: the money gain beside it carries the + or -.
func movePct(entry, v float64) string {
	if entry == 0 {
		return ""
	}
	return fmt.Sprintf(" (%.2f%%)", math.Abs((v/entry-1)*100))
}

// moveText is the price v, how far it is from d's entry, and what the
// position wins or loses there: in points, or in money once it has a size.
func moveText(d *drawing, v float64, dec int) string {
	entry := d.Pts[0].P
	s := formatPrice(v, dec) + movePct(entry, v)
	won := v - entry
	if d.Kind == "short" {
		won = -won
	}
	if d.Points {
		return s + "  " + formatSigned(won, dec)
	}
	if qty, ok := positionSize(d); ok {
		s += fmt.Sprintf("  %+.2f", won*qty)
	}
	return s
}

func ratioText(d *drawing) string {
	if r, ok := riskReward(d); ok {
		return lang.F("盈亏比 %.2f", r)
	}
	return lang.T("盈亏比 —")
}

// drawPosition draws the box: the profit in green, the loss in red, the
// entry across them, and their labels beyond them.
func (a *application) drawPosition(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing) {
	at := func(pt point) (float32, float32) {
		x, y := m.xy(pt)
		return plot.X + x, plot.Y + y
	}
	x0, ye := at(d.Pts[0])
	_, yt := at(d.Pts[1])
	_, ys := at(d.Pts[2])
	x1, _ := at(d.Pts[3])
	l, r := min(x0, x1), max(x0, x1)
	box := func(y0, y1 float32) ui.Rect {
		return ui.Rect{X: l, Y: min(y0, y1), W: r - l, H: float32(math.Abs(float64(y1 - y0)))}
	}
	profit, loss := d.Color.or(mygostyle.Hex(barUp)), d.Color2.or(mygostyle.Hex(barDown))
	p.Fill(box(ye, yt), profit.Alpha(0.2), 0)
	p.Fill(box(ye, ys), loss.Alpha(0.2), 0)
	p.Line(l, ye, r, ye, 1, k.muted)
	if !statsOn(d) {
		return
	}

	entry := d.Pts[0].P
	dec := a.chartDecimals(entry)
	// tag puts text in a label of color c, centered at cx, its near edge at y
	// and going up (above) or down.
	cx := (l + r) / 2
	tag := func(text string, c mygostyle.Color, y float32, above bool) {
		sp := span(text, positionLabelSize, onColor(c), positionLabelWeight)

		w, h := paintTextSize(p, 0, sp)
		bw, bh := w+12, h+6
		by := y + 4
		if above {
			by = y - 4 - bh
		}
		p.Fill(ui.Rect{X: cx - bw/2, Y: by, W: bw, H: bh}, c, 3)
		p.RichText(cx-w/2, by+3, 0, sp)
	}
	tag(lang.F("止盈 %s", moveText(d, d.Pts[1].P, dec)), profit, yt, yt < ye)
	tag(lang.F("止损 %s", moveText(d, d.Pts[2].P, dec)), loss, ys, ys < ye)
	text := lang.F("入场 %s", formatPrice(entry, dec)) + "  " + ratioText(d)
	sp := span(text, positionLabelSize, k.onLabel, positionLabelWeight)
	w, h := paintTextSize(p, 0, sp)
	// The label sits just above the entry line, leaving the line's middle
	// for the drag grip that moves the entry up and down.
	ly := ye - h - 12
	p.Fill(ui.Rect{X: cx - w/2 - 6, Y: ly, W: w + 12, H: h + 6}, k.label, 3)
	p.RichText(cx-w/2, ly+3, 0, sp)
}

// numField is a number a position takes in the drawing bar.
type numField struct {
	key, name, tip, unit string
	pick                 *choice[float64]
	cur, lo, hi, step    float64
	set                  func(float64)
}

// riskField is the risk: in percent of the account, or in money.
func riskField(d *drawing, pick *choice[float64]) numField {
	if d.RiskAmt {
		return numField{"risk-amount", "风险金额", "打到止损时亏多少钱（按报价币计）", "风险", pick, riskMoney(d), 0.01, 1e12, 10, func(v float64) { d.Risk = v }}
	}
	return numField{"risk", "风险比例", "打到止损时亏掉账户的百分之几", "风险 %", pick, riskPct(d), 0.01, 100, 0.5, func(v float64) { d.Risk = v }}
}
