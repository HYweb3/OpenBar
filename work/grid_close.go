package main

import (
	"math/big"
	"strconv"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

// gridCloseDraft is a manual close of one grid-account position waiting for
// the user's confirmation in the grid status panel. It carries the account
// that owns the position (never the toolbar's current account) so an account
// switch between opening the dialog and confirming cannot retarget the close.
type gridCloseDraft struct {
	Key      string         // stable id of the position row that opened it
	Identity realIdentity   // the account that owns the position
	Position trading.Position
	Percent  int // one of gridClosePercents
}

var gridClosePercents = []int{25, 50, 75, 100}

// gridPositionKey identifies a position row across account refreshes. A
// single account can hold both long and short (hedge mode) and several
// margin modes for the same symbol, so all four fields are part of the key.
func gridPositionKey(p trading.Position) string {
	return p.Symbol + "|" + p.Side + "|" + p.PositionSide + "|" + p.MarginMode
}

// gridCloseAmount returns the quantity to close for pct percent of the held
// position, as an exact decimal string. It never rounds up past the holding:
// big.Rat keeps 100% exactly equal to the original amount, and Client.Close
// caps anything larger to the live position on the venue anyway. An invalid
// percent or a non-positive holding yields an empty string, which the confirm
// step refuses before any write is queued.
func gridCloseAmount(amount string, pct int) string {
	if pct <= 0 || pct > 100 {
		return ""
	}
	held := realDecimal(amount)
	if held.Sign() <= 0 {
		return ""
	}
	n := new(big.Rat).Mul(held, new(big.Rat).SetFrac64(int64(pct), 100))
	if n.Sign() <= 0 {
		return ""
	}
	return realDecimalText(n)
}

func (a *application) gridOpenClose(id realIdentity, p trading.Position) {
	a.gridClose = &gridCloseDraft{Key: gridPositionKey(p), Identity: id, Position: p, Percent: 100}
	a.publishUI()
}

func (a *application) gridCancelClose() {
	if a.gridClose == nil {
		return
	}
	a.gridClose = nil
	a.publishUI()
}

func (a *application) gridSetClosePercent(pct int) {
	if a.gridClose == nil {
		return
	}
	a.gridClose.Percent = pct
	a.publishUI()
}

// gridConfirmClose submits the reviewed reduce-only close through the same
// serialized write queue the grid itself uses, carrying the grid's own account.
// It is an Auto action so neither a chart nor a toolbar account switch can
// retarget it, and close actions are exempt from the balance-freshness gate.
// The live position is re-read before sizing so a refresh between opening the
// dialog and confirming is reflected in the submitted quantity.
func (a *application) gridConfirmClose() {
	d := a.gridClose
	if d == nil {
		return
	}
	a.gridClose = nil
	defer a.publishUI()

	pos := d.Position
	if st := a.autoAccountStateFor(d.Identity.Config); st != nil {
		for _, cur := range st.Positions {
			if gridPositionKey(cur) == d.Key {
				pos = cur
				break
			}
		}
	}
	amount := gridCloseAmount(pos.Amount, d.Percent)
	if amount == "" || realValue(amount) <= 0 {
		a.realTrade.Message = lang.T("平仓数量无效，请刷新持仓后重试")
		return
	}
	pos.Amount = amount
	a.submitRealAction(realAction{
		Kind:     "close",
		Identity: d.Identity,
		Position: pos,
		Auto:     true,
	})
}

// gridCloseActions renders the per-position 平仓 control. Opening it reveals
// a percentage picker, a preview of the exact quantity, and an explicit
// confirm. The button is disabled unless real trading is on and the grid's
// account is still the one on file.
func (a *application) gridCloseActions(t *ui.Theme, k palette, id realIdentity, p trading.Position) {
	key := gridPositionKey(p)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(5), mygostyle.Padding(0, 0, 6, 62)).Children(func() {
		if d := a.gridClose; d == nil || d.Key != key {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
				ui.Button(lang.T("平仓")).Key("grid-close-open-"+key).
					Style(mygostyle.FontSize(10.5), mygostyle.Height(22)).
					Disabled(modelValue(a, func() bool { return !a.realTrade.On || !a.autoAccountStillValid(id.Config) })).
					OnClick(func() { a.gridOpenClose(id, p) })
			})
			return
		}
		d := a.gridClose
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Text(lang.T("平仓比例")).Style(mygostyle.FontSize(10.5), mygostyle.TextColor(t.TextMuted), mygostyle.NoShrink(true))
			for _, pct := range gridClosePercents {
				pct := pct
				button := ui.Button(strconv.Itoa(pct)+"%").Key("grid-close-pct-"+key+"-"+strconv.Itoa(pct)).
					Style(mygostyle.FontSize(10.5), mygostyle.Height(22)).
					OnClick(func() { a.gridSetClosePercent(pct) })
				if d.Percent == pct {
					button.Style(mygostyle.Background(k.chosen))
				}
			}
		})
		amount := gridCloseAmount(p.Amount, d.Percent)
		ui.Text(lang.F("平仓数量 %s / 持仓 %s", amount, p.Amount)).
			Style(mygostyle.FontSize(10.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted))
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			ui.PrimaryButton(lang.T("确认平仓")).Key("grid-close-confirm-"+key).
				Style(mygostyle.FontSize(10.5), mygostyle.Height(24)).
				Disabled(modelValue(a, func() bool {
					return !a.realTrade.On || !a.autoAccountStillValid(id.Config) || amount == ""
				})).
				OnClick(func() { a.gridConfirmClose() })
			ui.Button(lang.T("取消")).Key("grid-close-cancel-"+key).
				Style(mygostyle.FontSize(10.5), mygostyle.Height(24)).
				OnClick(func() { a.gridCancelClose() })
		})
	})
}
