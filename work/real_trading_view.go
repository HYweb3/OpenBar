package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/trading"
)

type realLevel struct {
	Revision         int
	Key, Label, Kind string
	Tone             string // "sl" = stop loss (red), "tp" = take profit (green)
	Price            float64
	Y                float32
	Position         trading.Position
	Order            trading.Order
}

// realStopColor is the chart's semantic colour for a stop line: losses red,
// targets green. Other levels fall back to the caller's default.
func realStopColor(tone string, fallback, sl, tp ui.Color) ui.Color {
	switch tone {
	case "sl":
		return sl
	case "tp":
		return tp
	}
	return fallback
}

func realValue(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// defaultRealLeverage is used for percentage sizing when neither an open
// position nor the exchange's account setting could be read. The user's
// preferred default is 10x; the UI labels it as a fallback so it is clear the
// value is not the exchange's live setting.
const defaultRealLeverage = 10.0

// The live toolbar opens in percentage mode at 50% of available funds; the
// user can still switch to a fixed quantity from the same menu.
const (
	defaultRealSizeMode = "percent"
	defaultRealSizePct  = 0.5
)

// realSizes are the share-of-funds choices on the live toolbar. Paper trading
// keeps its own list; the live bar adds an 80% option.
var realSizes = []float64{0.1, 0.25, 0.5, 0.8, 1}

// realLeverage is the leverage the exchange uses for the account's symbol.
// An open position is the most authoritative source; when there is no position
// the exchange's account leverage setting is used. If neither is available a
// perpetual contract falls back to defaultRealLeverage (10x); spot returns 0
// because spot has no leverage.
func (a *application) realLeverage() float64 {
	s := &a.realTrade
	for _, p := range s.Positions {
		if p.Symbol != s.Symbol {
			continue
		}
		if v := realValue(p.Leverage); v > 0 {
			return v
		}
	}
	for _, l := range s.AccountLeverages {
		if !strings.EqualFold(l.Symbol, s.Symbol) {
			continue
		}
		if s.MarginMode != "" && l.MarginMode != "" && !strings.EqualFold(l.MarginMode, s.MarginMode) {
			continue
		}
		if s.PositionSide != "" && l.PositionSide != "" && l.PositionSide != "net" && !strings.EqualFold(l.PositionSide, s.PositionSide) {
			continue
		}
		if l.Value > 0 {
			return l.Value
		}
	}
	// Never borrow another symbol's leverage. For perpetuals use the agreed
	// fallback so percentage sizing does not silently collapse to 1x.
	if s.Config.Market == trading.Perpetual {
		return defaultRealLeverage
	}
	return 0
}

func (a *application) realLeverageSource() string {
	s := &a.realTrade
	for _, p := range s.Positions {
		if p.Symbol == s.Symbol && realValue(p.Leverage) > 0 {
			return lang.T("来自当前持仓")
		}
	}
	for _, l := range s.AccountLeverages {
		if strings.EqualFold(l.Symbol, s.Symbol) && l.Value > 0 {
			return lang.T("来自交易所账户设置")
		}
	}
	if s.Config.Market == trading.Perpetual {
		return lang.T("默认值")
	}
	return ""
}

func realPositionModeText(mode string) string {
	switch mode {
	case "hedge":
		return lang.T("双向")
	case "net":
		return lang.T("单向")
	}
	return lang.T("自动")
}

func (a *application) realLeverageText() string {
	if v := a.realLeverage(); v > 0 {
		return leverageText(v)
	}
	return "—"
}

// realAccountProfiles is the saved, usable API accounts offered by the live
// bar's leverage/account button. Stored profiles are loaded on first use so
// the menu works without first opening the exchange API dialog.
func (a *application) realAccountProfiles() []trading.Config {
	s := &a.trading
	if len(s.Profiles) == 0 && a.tradingPath() != "" {
		if profiles, err := trading.LoadConfigs(a.tradingPath()); err == nil {
			s.Profiles = profiles
		}
	}
	out := make([]trading.Config, 0, len(s.Profiles))
	for _, p := range s.Profiles {
		if p.Validate() == nil {
			out = append(out, p)
		}
	}
	return out
}

// realOrderAmount turns the selected size mode into the quantity sent to the
// exchange. Fixed uses the typed amount; percent sizes from available quote,
// leverage and the current price, mirroring the paper account's size control.
// The note is shown in the confirmation so the final quantity is always visible.
func (a *application) realOrderAmount(side, price string) (string, string) {
	s := &a.realTrade
	if s.SizeMode != "percent" {
		return strings.TrimSpace(s.Amount), ""
	}
	pct := s.SizePct
	if pct <= 0 || pct > 1 {
		pct = 1
	}
	free := a.realOpenMargin()
	if free <= 0 {
		return "", lang.T("可用计价币余额不足，无法按百分比下单")
	}
	spotQuote := s.Config.Market == trading.Spot && s.QuantityUnit == "quote"
	lev := 1.0
	if s.Config.Market == trading.Perpetual {
		if v := a.realLeverage(); v > 0 {
			lev = v
		}
	}
	if spotQuote {
		amount := floorText(free * pct)
		return amount, lang.F("按可用余额 %s × %s 估算的计价币金额", sizeText(pct), leverageText(lev))
	}
	px := realValue(price)
	// The chart's last close is only this account symbol's price when the
	// chart actually shows it. Otherwise ETH's price would size a BTC order
	// thirty times too large.
	if px <= 0 && a.realSymbolHere() {
		if p, ok := a.livePrice(); ok {
			px = p
		}
	}
	if px <= 0 {
		for _, p := range s.Positions {
			if p.Symbol == s.Symbol {
				px = realValue(p.MarkPrice)
				break
			}
		}
	}
	if px <= 0 {
		return "", lang.T("无法取得价格，无法按百分比下单")
	}
	// Perpetual size must respect the exchange's lot size and minimums; the
	// spec book keeps fixed and percent modes consistent with what the
	// exchange will actually accept.
	if s.Config.Market == trading.Perpetual {
		amount, unitKey, notional, err := trading.PercentAmount(s.Config.Exchange, s.Symbol, px, free, pct, lev)
		unit := lang.T(map[string]string{"base": "基础币", "contracts": "张"}[unitKey])
		sp, _ := trading.OrderSpec(s.Config.Exchange, s.Symbol)
		switch err {
		case trading.ErrNoSpec:
			return "", lang.T("此品种的下单规格未知，请切换到固定数量手动输入")
		case trading.ErrBelowMinQty:
			return "", lang.F("按百分比估算的数量 %s %s 低于交易所最小下单数量 %s %s，请提高百分比或改用固定数量", amount, unit, trading.FormatQty(sp.MinQty, sp.Step), unit)
		case trading.ErrBelowNotional:
			return "", lang.F("按百分比估算的名义金额 %s USDT 低于交易所最低 %s USDT，请提高百分比或改用固定数量", a.realMoney(notional), a.realMoney(sp.MinValue(px)))
		}
		marginMode := s.MarginMode
		if marginMode == "" {
			marginMode = s.Config.AccountMode
		}
		if marginMode == "" {
			marginMode = "cross"
		}
		freeLabel := balanceModeLabel(s.Balances, a.realQuote(), marginMode)
		return amount, lang.F("%s%s %s × %s × 杠杆 %s ÷ 市价估算为 %s %s（约 %s）", lang.T("按"), freeLabel, a.realMoney(free), sizeText(pct), leverageText(lev), amount, unit, a.realMoney(notional))
	}
	amount := floorText(free * pct * lev / px)
	return amount, lang.F("%s 可用 %s × %s × 杠杆 %s ÷ 市价估算为 %s %s", lang.T("按"), a.realMoney(free), sizeText(pct), leverageText(lev), amount, lang.T("基础币"))
}

// floorText is a spot size at six decimals, rounded down so it never asks
// for more than the funds it was sized from.
func floorText(v float64) string {
	return strconv.FormatFloat(trading.FloorToStep(v, 1e-6), 'f', 6, 64)
}

func (a *application) realVisibleHere() bool {
	s := &a.realTrade
	if !s.On || a.cell != a.activeCell() || a.replay.active || a.replay.picking || s.MappingErr != "" {
		return false
	}
	id, err := a.realIdentity()
	return err == nil && id == s.identity
}

func (a *application) realStatus() string {
	s := &a.realTrade
	if s.GuardBusy {
		return lang.T("正在核对成交保护…")
	}
	if s.Writing {
		return lang.T("正在提交真实交易…")
	}
	if s.Querying && s.Updated.IsZero() {
		return lang.T("正在查询真实账户…")
	}
	if s.MappingErr != "" {
		return s.MappingErr
	}
	if s.BalanceErr != "" || s.PositionErr != "" || s.OrderErr != "" {
		return lang.T("账户查询失败，交易已暂停")
	}
	if s.Updated.IsZero() {
		return lang.T("尚未取得交易所账户数据")
	}
	if time.Since(s.Updated) > 12*time.Second {
		return lang.T("账户数据已过期，请刷新")
	}
	return lang.F("交易所数据 %s · 每 2 秒刷新", s.Updated.Format("15:04:05"))
}

// realStatusShort is the terse status shown at the bar's right edge. The full
// status lives in the 真实交易统计 dialog; on the bar only the essentials fit.
func (a *application) realStatusShort() string {
	s := &a.realTrade
	switch {
	case s.GuardBusy:
		return lang.T("核对中")
	case s.Writing:
		return lang.T("提交中")
	case s.Querying && s.Updated.IsZero():
		return lang.T("查询中")
	case s.MappingErr != "" || s.BalanceErr != "" || s.PositionErr != "" || s.OrderErr != "":
		return lang.T("账户异常")
	case s.Updated.IsZero():
		return lang.T("未连接")
	case time.Since(s.Updated) > 12*time.Second:
		return lang.T("数据过期")
	}
	return s.Updated.Format("15:04:05")
}

// realBarSize returns the toolbar's width and its one-line height.
func (a *application) realBarSize() (float32, float32) {
	return max(float32(320), min(float32(1060), a.plotW-20)), 40
}

// realBarRoom is how far the bar's top-left can travel across and down the
// plot, keeping it off the price axis and the time axis.
func (a *application) realBarRoom() (float32, float32) {
	w, h := a.realBarSize()
	bottom := float32(timeH + 12)
	if a.set.Paper.On {
		bottom += 54
	}
	return max(a.plotW-w, 0), max(a.plotH-h-bottom, 0)
}

// realBarAt is the bar's top-left within the cell, from its saved fraction.
// The default (0.5, 1) docks it bottom-centre, where it used to sit.
func (a *application) realBarAt() (float32, float32) {
	rw, rh := a.realBarRoom()
	return float32(a.set.RealBarX) * rw, float32(a.set.RealBarY) * rh
}

// moveRealBar drags the bar by dx, dy, keeping it on the chart, and persists
// the new position.
func (a *application) moveRealBar(dx, dy float32) {
	rw, rh := a.realBarRoom()
	x, y := a.realBarAt()
	x, y = min(max(x+dx, 0), rw), min(max(y+dy, 0), rh)
	if rw > 0 {
		a.set.RealBarX = float64(x / rw)
	}
	if rh > 0 {
		a.set.RealBarY = float64(y / rh)
	}
}

func (a *application) realBalance() (float64, float64, float64) {
	var balance, free, pnl float64
	quote := a.realQuote()
	for _, b := range a.realTrade.Balances {
		if b.Asset == quote {
			balance += realValue(b.Total)
			free += realValue(b.Free)
		}
	}
	for _, p := range a.realTrade.Positions {
		pnl += realValue(p.UnrealizedPnL)
	}
	return balance, free, pnl
}

// realOpenMargin is the toolbar's funding figure for a NEW position. Unlike
// realBalance(), which reports the wallet-style available amount for equity
// displays, this uses the exchange's max available-to-open margin for the
// selected margin mode when the venue reports it (Bitget classic), so manual
// and automatic percent sizing follow the same account-page number.
func (a *application) realOpenMargin() float64 {
	s := &a.realTrade
	quote, mode := a.realQuote(), ""
	if s.Config.Market == trading.Perpetual {
		mode = s.MarginMode
		if mode == "" {
			mode = s.Config.AccountMode
		}
		if mode == "" {
			mode = "cross"
		}
	}
	var free float64
	for _, b := range s.Balances {
		if strings.EqualFold(b.Asset, quote) {
			usable, _ := balanceForMode(b, mode)
			free += realValue(usable)
		}
	}
	return free
}

// realTradingBar is a single draggable lane floating over the chart. It keeps
// the account's PnL pill (opens 真实交易统计), the order controls, 买入 / 卖出,
// the open position's 平仓 / 止盈止损 (止盈止损 only when the position is on
// this chart), the account status and refresh — all on one line, followed by
// the close button. It can be dragged by its grip and
// remembers where it was dropped.
func (a *application) realTradingBar(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.realTrade
	if !s.On || a.cell != a.activeCell() {
		return
	}
	a.syncRealIdentity()
	width, _ := a.realBarSize()
	compact := width < 900
	x, y := a.realBarAt()
	ui.Column(c.Key("real-trading-bar")).Absolute().Left(x).Top(y).Width(width).Padding(0, 6).Radius(8).Background(k.field).Border(1, k.accent.Alpha(0.6)).
		Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.25)).Label(lang.T("真实交易工具栏")).Children(func() {
		ui.Row(c).Height(40).Gap(2).AlignItems(ui.Center).Children(func() {
			// The grip drags the whole bar and saves its new place.
			grip := ui.Box(c.Key("real-bar-grip")).Width(14).Height(30).Shrink(0).Center().Radius(4).Cursor(ui.CursorGrab).
				Label(lang.T("拖动真实交易工具栏")).Tooltip(lang.T("按住拖动工具栏"))
			if grip.Hovered() || grip.Dragging() {
				grip.Background(k.hover)
			}
			grip.Children(func() { ui.Icon(c, gripIcon).Size(13, 13).TextColor(t.TextMuted) })
			if dx, dy, ok := grip.Dragged(); ok && (dx != 0 || dy != 0) {
				a.moveRealBar(dx, dy)
				c.Invalidate()
			}
			if _, _, ended := grip.DragEnded(); ended {
				a.save()
			}

			a.realAccountPill(c, t, k, compact)
			replayDivider(c, k, compact)
			// The order form uses the chart's price for percent sizing and the
			// limit prefill. On another symbol it would price the account's
			// market with the chart's, so hide it and offer 切过去 instead.
			if a.realSymbolHere() {
				a.realOrderControls(c, t, k, compact)
			}
			if a.realHasPosition() {
				replayDivider(c, k, compact)
				// When the position lives on another symbol, only 平仓 stays
				// next to 切过去: the position's 止盈止损 is dropped here.
				a.realPositionControls(c, t, k, compact, a.realHere())
			}
			if !a.realSymbolHere() {
				replayDivider(c, k, compact)
				if a.replayIconButton(c, t, k, "real-goto", "切过去", "切到账户品种", replayIcon, false, true) {
					a.afterBuild(a.realGoto)
				}
			}
			// The former second line, abbreviated and moved to the right of
			// the first: a message takes precedence over the terse status. A
			// hover tip shows the whole text above the bar, since this line
			// is clipped to keep the toolbar on one row.
			replayDivider(c, k, compact)
			status, ink := a.realStatusShort(), t.TextMuted
			if s.Message != "" {
				status, ink = s.Message, k.accent
			}
			realHintText(c, t, k, "real-status-hint", status, 10.5, 95, ink)
			if a.replayIconButton(c, t, k, "real-refresh", "刷新", "刷新真实账户", refreshIcon, s.Querying || s.Writing, true) {
				a.afterBuild(func() { a.refreshRealTrading(true) })
			}
			replayDivider(c, k, compact)
			at := a.autoState()
			autoLabel := lang.T("策略自动")
			autoTip := lang.T("设置策略信号自动下单与通知")
			if at.On {
				autoLabel = lang.F("自动 %d", at.Orders)
				autoTip = at.LastMessage
			}
			a.replayTextButton(c, t, k, "real-auto", autoLabel, autoTip, strategyIcon, compact, func() {
				at.Dialog = true
			})
			if a.replayIconButton(c, t, k, "real-off", "关闭真实交易", "关闭真实交易工具栏", clearIcon, s.Writing, compact) {
				a.afterBuild(a.stopRealTrading)
			}
		})
	})
}

// realHintText is the clipped right-side status in the live bar. The visible
// label stays on one line so the toolbar keeps its compact size; hovering it
// shows the unabridged text in a wide tooltip above the bar.
func realHintText(c *ui.Context, t *ui.Theme, k palette, key, text string, size, maxW float32, ink ui.Color) {
	hint := ui.Text(c.Key(key), text).FontSize(size).TextColor(ink).Shrink(0).MaxWidth(maxW).SingleLine()
	ui.TooltipBase(c, hint, func(tip ui.Element) {
		tip.MaxWidth(360).Padding(6, 9).Radius(6).Background(k.label).TextColor(k.onLabel).FontSize(11.5).
			Shadow(0, 3, 10, 0, ui.RGBA(0, 0, 0, 0.28)).
			Children(func() { ui.Text(c, text).FontSize(11.5) })
	})
}

// realAccountPill shows the account's equity, or the open position's unrealized
// gain, opening 真实交易统计 — the same control as the paper account pill.
func (a *application) realAccountPill(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade
	_, _, pnl := a.realBalance()
	text, col := lang.F("权益 %s", a.realMoneyShort()), t.Text
	if p := a.realAnyPosition(); p != nil {
		if p.Side == "long" {
			text, col = lang.F("多 %s", formatCompactSignedUSD(pnl)), k.move(pnl)
		} else {
			text, col = lang.F("空 %s", formatCompactSignedUSD(pnl)), k.move(pnl)
		}
	} else if compact {
		text = a.realMoneyShort()
	}
	b := ui.ButtonBase(c.Key("real-stats")).Height(28).PaddingX(8).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
		Label(lang.T("真实交易统计")).Tooltip(lang.T("查看真实账户持仓、成交与盈亏"))
	switch {
	case s.ReportOpen:
		b.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
	case b.Hovered():
		b.Background(k.hover).Border(1, k.line)
	default:
		b.Background(k.bg.Alpha(0.5)).Border(1, k.line)
	}
	if b.Children(func() {
		fixedText(c, ui.Span{Text: text, Size: 12, Weight: 600, Color: col, Features: "tnum"})
	}).Clicked() {
		s.ReportOpen = true
		a.afterBuild(func() { a.refreshRealTrading(true) })
	}
}

func (a *application) realMoneyShort() string {
	balance, _, _ := a.realBalance()
	return formatWholeUSD(balance)
}

// realSymbolHere reports whether the chart shows the account's symbol. Order
// controls are only safe there: both percent sizing and the limit prefill
// take their price from the chart, which is a different market elsewhere.
func (a *application) realSymbolHere() bool {
	s := &a.realTrade
	chart := s.Chart
	if chart == "" {
		chart = s.Symbol
	}
	return chart == a.symbol
}

// realHere reports whether the chart shows the account's symbol, so a position
// elsewhere offers 切过去 like the paper bar does.
func (a *application) realHere() bool {
	return !a.realHasPosition() || a.realSymbolHere()
}

// realAnyPosition returns the first open position of the account's symbol.
func (a *application) realAnyPosition() *trading.Position {
	s := &a.realTrade
	for i := range s.Positions {
		if s.Positions[i].Symbol == s.Symbol {
			return &s.Positions[i]
		}
	}
	return nil
}

func (a *application) realHasPosition() bool {
	return a.realAnyPosition() != nil
}

func (a *application) realGoto() {
	a.choose(a.realTrade.Chart)
}

// realOrderControls are the order's kind, price, size and 买入 / 卖出.
func (a *application) realOrderControls(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade
	kindLabel := lang.T(map[string]string{"market": "市价", "limit": "限价"}[s.Kind])
	if s.Config.Market == trading.Perpetual {
		kindLabel += " · " + s.MarginMode + " / " + realPositionModeText(s.PositionMode)
	}
	a.paperMenuButton(c, t, k, "real-lev", a.realLeverageText(), lang.T("账户杠杆 / 切换默认 API 账户"), &s.LeverageMenu, nil, func() {
		ui.Column(c).Width(320).Padding(6).Gap(2).Children(func() {
			ui.Text(c, lang.T("切换默认 API 账户")).FontSize(12).FontWeight(600).Padding(4, 6)
			profiles := a.realAccountProfiles()
			if len(profiles) == 0 {
				ui.Text(c, lang.T("尚未配置 API 账户")).FontSize(11.5).TextColor(t.TextMuted).Padding(4, 6)
			}
			currentID := ""
			if cfg, ok := a.defaultTradingProfile(); ok {
				currentID = trading.ProfileID(cfg)
			}
			for _, p := range profiles {
				cfg := p
				id := trading.ProfileID(cfg)
				label := tradingProfileLabel(cfg)
				if id == currentID {
					label += " · " + lang.T("当前")
				}
				if paperChoice(c, t, k, "real-account-"+id, label, id == currentID, s.Writing) {
					s.LeverageMenu = false
					a.afterBuild(func() { a.switchRealTradingAccount(cfg) })
				}
			}
			replayDivider(c, k, false)
			ui.Text(c, lang.T("账户杠杆")).FontSize(13).FontWeight(600).Padding(4, 6)
			ui.Text(c, lang.T("真实账户的杠杆由交易所设置，请在交易所调整后刷新账户。")).FontSize(11.5).TextColor(t.TextMuted).Padding(0, 6, 4, 6)
			if v := a.realLeverage(); v > 0 {
				if src := a.realLeverageSource(); src != "" {
					ui.Text(c, lang.F("当前品种杠杆 %s（%s）", leverageText(v), src)).FontSize(12).Padding(0, 6)
				} else {
					ui.Text(c, lang.F("当前品种杠杆 %s", leverageText(v))).FontSize(12).Padding(0, 6)
				}
			} else {
				ui.Text(c, lang.T("尚未读取到杠杆设置，百分比下单暂按默认 10 倍估算")).FontSize(12).TextColor(t.TextMuted).Padding(0, 6)
			}
		})
	})
	a.paperMenuButton(c, t, k, "real-kind", kindLabel, lang.T("订单类型与仓位模式"), &s.Kinds, nil, func() {
		ui.Column(c).Width(190).Padding(4).Gap(2).Children(func() {
			for _, kind := range []struct{ id, label string }{{"market", "市价"}, {"limit", "限价"}} {
				if paperChoice(c, t, k, "real-kind-"+kind.id, lang.T(kind.label), s.Kind == kind.id, s.Writing) {
					s.Kind, s.Kinds = kind.id, false
					if p, ok := a.livePrice(); ok && s.Price == "" && a.realSymbolHere() {
						s.Price = strconv.FormatFloat(p, 'f', -1, 64)
					}
				}
			}
			if s.Config.Market == trading.Perpetual {
				replayDivider(c, k, false)
				for _, mode := range []string{"cross", "isolated"} {
					if paperChoice(c, t, k, "real-margin-"+mode, mode, s.MarginMode == mode, s.Writing) {
						s.MarginMode = mode
					}
				}
				replayDivider(c, k, false)
				ui.Text(c, lang.F("账户仓位模式：%s（交易所自动适配）", realPositionModeText(s.PositionMode))).FontSize(11).TextColor(t.TextMuted)
				replayDivider(c, k, false)
				ui.Text(c, lang.T("入场止盈止损")).FontSize(11).TextColor(t.TextMuted)
				for _, in := range []struct {
					key, name string
					text      *string
				}{{"real-entry-sl", "下单止损", &s.SL}, {"real-entry-tp", "下单止盈", &s.TP}} {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T(in.name)).FontSize(11).Width(56).Shrink(0)
						ui.TextInput(c.Key(in.key), in.text).FillWidth().Height(28).FontSize(12).FontFeatures("tnum").
							Background(k.bg).Placeholder(lang.T("不设")).Label(lang.T(in.name)).ReadOnly(s.Writing)
					})
				}
				ui.Text(c, lang.T("按交易所与标的分别保存；切换标的不会沿用，切回同一标的会恢复。")).FontSize(10.5).TextColor(t.TextMuted)
			}
		})
	})
	if s.Kind == "limit" {
		a.realPriceControls(c, t, k, compact)
	}
	sizeLabel := lang.T("固定数量")
	if s.SizeMode == "percent" {
		sizeLabel = sizeText(s.SizePct)
	}
	a.paperMenuButton(c, t, k, "real-size", sizeLabel, lang.T("下单数量：固定数量或可用资金百分比"), &s.SizeMenu, nil, func() {
		ui.Column(c).Width(150).Padding(4).Gap(2).Children(func() {
			if paperChoice(c, t, k, "real-size-fixed", lang.T("固定数量"), s.SizeMode == "fixed", false) {
				s.SizeMode, s.SizeMenu = "fixed", false
				a.rememberRealSize()
			}
			replayDivider(c, k, false)
			for _, p := range realSizes {
				if paperChoice(c, t, k, "real-size-"+sizeText(p), sizeText(p), s.SizeMode == "percent" && s.SizePct == p, false) {
					s.SizeMode, s.SizePct, s.SizeMenu = "percent", p, false
					a.rememberRealSize()
				}
			}
			ui.Text(c, lang.T("按交易所与标的分别保存；切换标的不会沿用，切回同一标的会恢复。")).FontSize(10.5).TextColor(t.TextMuted)
		})
	})
	if s.SizeMode == "fixed" {
		ui.TextInput(c.Key("real-amount"), &s.Amount).Width(86).Height(28).FontSize(12.5).FontFeatures("tnum").Background(k.bg).
			Placeholder(lang.T("数量")).Label(lang.T("真实委托数量")).ReadOnly(s.Writing)
	}
	unit := lang.T("基础币")
	if s.Config.Exchange == trading.OKX && s.Config.Market == trading.Perpetual {
		unit = lang.T("张")
	}
	if s.Config.Exchange == trading.Bitget && s.Config.Market == trading.Spot {
		unit = lang.T("金额")
	}
	ui.Text(c, unit).FontSize(10.5).TextColor(t.TextMuted).SingleLine()
	padX := float32(9)
	if compact {
		padX = 6
	}
	for _, o := range []struct {
		key, label string
		tint, ink  ui.Color
		side       string
	}{{"real-buy", lang.T("买入"), k.up, k.upInk, "buy"}, {"real-sell", lang.T("卖出"), k.down, k.downInk, "sell"}} {
		b := ui.ButtonBase(c.Key(o.key)).Height(28).PaddingX(padX).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
			Label(o.label).Border(1, o.tint.Alpha(0.45)).Disabled(!a.realCanWrite())
		bg := o.tint.Alpha(0.16)
		if b.Hovered() {
			bg = o.tint.Alpha(0.28)
		}
		b.Background(bg)
		if b.Children(func() {
			fixedText(c, ui.Span{Text: o.label, Size: 12.5, Weight: 600, Color: o.ink})
		}).Clicked() {
			side := o.side
			a.afterBuild(func() { a.reviewRealEntryUI(side) })
		}
	}
	// Stops sit right after 买入 / 卖出: without a position they preset the
	// next entry's protection; with one they open the protection editor.
	stopLabel := lang.T("止盈 止损")
	if s.SL != "" || s.TP != "" {
		stopLabel = lang.T("止盈止损已设")
	}
	var current *trading.Position
	for i := range s.Positions {
		if s.Positions[i].Symbol == s.Symbol {
			current = &s.Positions[i]
			break
		}
	}
	if current != nil {
		a.paperMenuButton(c, t, k, "real-entry-stops", stopLabel, lang.T("设置下单止盈止损或修改持仓保护"), &s.EntryStopsMenu, func() { a.editRealStops(*current) }, func() { a.realStopsMenu(c, t, k, current) })
	} else {
		a.paperMenuButton(c, t, k, "real-entry-stops", stopLabel, lang.T("设置下单止盈止损或修改持仓保护"), &s.EntryStopsMenu, nil, func() { a.realStopsMenu(c, t, k, nil) })
	}
	// The eye toggle hides the chart's order/PnL pills without removing
	// their price lines. It sits right after 止盈止损, as asked.
	tagLabel, tagTip, tagIcon := lang.T("隐藏提示"), lang.T("隐藏图表订单盈亏提示条"), eyeIcon
	if a.set.RealTagsHidden {
		tagLabel, tagTip, tagIcon = lang.T("显示提示"), lang.T("显示图表订单盈亏提示条"), eyeOffIcon
	}
	// Icon-only: the word is kept as the label/tooltip for accessibility, but
	// the bar shows just the eye so it takes a single button's width.
	toggle := ui.Row(c.Key("real-tag-toggle")).Height(30).Width(30).Shrink(0).Center().Radius(6).Cursor(ui.CursorPointer).
		Label(tagLabel).Tooltip(tagTip)
	if toggle.Hovered() {
		toggle.Background(k.hover)
	}
	toggle.Children(func() {
		ui.Icon(c, tagIcon).Size(15, 15).TextColor(t.Text)
	})
	if toggle.Clicked() {
		a.set.RealTagsHidden = !a.set.RealTagsHidden
		a.save()
	}
	if n := len(a.realOpenOrders()); n > 0 {
		a.paperMenuButton(c, t, k, "real-orders", lang.F("挂单 %d", n), lang.T("挂单"), &s.OrdersMenu, nil, func() { a.realOrdersMenu(c, t, k) })
	}
}

// realStopsMenu is the toolbar's quick 止盈 止损 editor. With no position the
// values are entry presets, drawn on the chart and submitted with the next
// order; with a position the same values apply to live protection orders.
func (a *application) realStopsMenu(c *ui.Context, t *ui.Theme, k palette, p *trading.Position) {
	s := &a.realTrade
	ui.Column(c).Width(240).Padding(10).Gap(8).Children(func() {
		if p != nil {
			ui.Text(c, lang.T("修改持仓止盈止损")).FontSize(13).FontWeight(600)
		} else {
			ui.Text(c, lang.T("下单止盈止损")).FontSize(13).FontWeight(600)
			ui.Text(c, lang.T("填写后随下一笔委托提交，并显示为图表上的虚线。")).FontSize(11).TextColor(t.TextMuted)
			ui.Text(c, lang.T("按交易所与标的分别保存；切换标的不会沿用，切回同一标的会恢复。")).FontSize(11).TextColor(t.TextMuted)
		}
		for _, in := range []struct {
			key, name string
			text      *string
		}{{"real-quick-sl", "止损", &s.SL}, {"real-quick-tp", "止盈", &s.TP}} {
			ui.Text(c, lang.T(in.name)).FontSize(11).TextColor(t.TextMuted)
			ui.TextInput(c.Key(in.key), in.text).FillWidth().Height(30).FontSize(13).FontFeatures("tnum").Background(k.field).
				Placeholder(lang.T("不设")).Label(lang.T(in.name)).ReadOnly(s.Writing)
		}
		if p != nil {
			if ui.PrimaryButton(c.Key("real-quick-apply"), lang.T("应用到持仓")).Clicked() {
				a.reviewRealPositionUI("protect", *p)
				s.EntryStopsMenu = false
			}
		}
		if ui.Button(c.Key("real-quick-clear"), lang.T("清除预设")).Clicked() {
			s.SL, s.TP = "", ""
			a.rememberRealStops()
			a.save()
			s.EntryStopsMenu = false
		}
	})
}

// realPriceControls holds the limit price field.
func (a *application) realPriceControls(c *ui.Context, t *ui.Theme, k palette, compact bool) {
	s := &a.realTrade
	ui.TextInput(c.Key("real-limit-price"), &s.Price).Width(92).Height(28).FontSize(12.5).FontFeatures("tnum").
		Background(k.bg).Placeholder(lang.T("限价")).Label(lang.T("真实限价价格")).ReadOnly(s.Writing)
}

// realOpenOrders lists this symbol's live orders, including protections.
func (a *application) realOpenOrders() []trading.Order {
	s := &a.realTrade
	out := []trading.Order{}
	for _, o := range s.Orders {
		if o.Symbol == s.Symbol {
			out = append(out, o)
		}
	}
	return out
}

func (a *application) realOrdersMenu(c *ui.Context, t *ui.Theme, k palette) {
	ui.Column(c).Width(260).Padding(4).Gap(2).Children(func() {
		for i, o := range a.realOpenOrders() {
			labelText := o.Side + " " + o.Type + "  " + o.Amount
			if o.StopLoss != "" {
				labelText += "  SL " + o.StopLoss
			}
			if o.TakeProfit != "" {
				labelText += "  TP " + o.TakeProfit
			}
			ui.Row(c.Key(fmt.Sprintf("real-order-%d", i))).FillWidth().Height(30).Padding(0, 4, 0, 10).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, labelText).FontSize(12.5).FontFeatures("tnum").Grow(1).SingleLine()
				if a.replayIconButton(c, t, k, fmt.Sprintf("real-cancel-%d", i), "撤单", "撤单", clearIcon, !a.realCanWrite(), true) {
					o := o
					a.afterBuild(func() { a.reviewRealCancelUI(o) })
				}
			})
		}
	})
}

// realPositionControls closes the position and, when showStops is set, offers
// its 止盈止损. A position on another chart symbol keeps 平仓 and 切过去 only.
func (a *application) realPositionControls(c *ui.Context, t *ui.Theme, k palette, compact, showStops bool) {
	s := &a.realTrade
	p := a.realAnyPosition()
	if p == nil {
		return
	}
	a.replayTextButton(c, t, k, "real-close", "平仓", "按市价平掉真实持仓", powerIcon, compact, func() { a.reviewRealPositionUI("close", *p) })
	if !showStops {
		return
	}
	hasStops := false
	for _, o := range s.Orders {
		if realProtectiveOrder(o, *p) {
			hasStops = true
			break
		}
	}
	stops := lang.T("止盈止损")
	if hasStops {
		stops += " ✓"
	}
	a.paperMenuButton(c, t, k, "real-stops", stops, lang.T("给真实持仓设止损和止盈"), &s.Stops, func() { a.editRealStops(*p) }, func() {
		ui.Column(c).Width(220).Padding(10).Gap(8).Children(func() {
			for _, in := range []struct {
				key, name string
				text      *string
			}{{"real-sl", "止损", &s.SL}, {"real-tp", "止盈", &s.TP}} {
				ui.Text(c, lang.T(in.name)).FontSize(12).TextColor(t.TextMuted)
				ui.TextInput(c.Key(in.key), in.text).FillWidth().Height(30).FontSize(13).FontFeatures("tnum").Background(k.field).
					Placeholder(lang.T("不设")).Label(lang.T(in.name)).ReadOnly(s.Writing)
			}
			if ui.PrimaryButton(c.Key("real-stops-set"), lang.T("设置")).Clicked() {
				a.reviewRealPositionUI("protect", *p)
				s.Stops = false
			}
			if ui.Button(c.Key("real-stops-clear"), lang.T("移除全部止盈止损")).Clicked() {
				a.reviewRealPositionUI("cancel-protection", *p)
				s.Stops = false
			}
		})
	})
}

// realPresetLevels turns the toolbar's SL/TP presets into chart lines while
// there is no position to attach real protection orders to yet.
func realPresetLevels(s *realTradingState) []realLevel {
	var out []realLevel
	if len(s.Positions) != 0 {
		return out
	}
	if price := realValue(s.SL); price > 0 {
		out = append(out, realLevel{Key: "preset-sl", Kind: "preset", Tone: "sl", Price: price, Label: lang.T("预设止损")})
	}
	if price := realValue(s.TP); price > 0 {
		out = append(out, realLevel{Key: "preset-tp", Kind: "preset", Tone: "tp", Price: price, Label: lang.T("预设止盈")})
	}
	return out
}

// sortedRealHistoryDesc returns the exchange's order records newest first.
// Orders with an unparseable timestamp go last, keeping their relative order.
// The caller's slice is left untouched: stats and other views use it as-is.
func sortedRealHistoryDesc(orders []trading.Order) []trading.Order {
	out := append([]trading.Order(nil), orders...)
	slices.SortStableFunc(out, func(x, y trading.Order) int {
		xt, yt := trading.OrderTimeValue(x.Time), trading.OrderTimeValue(y.Time)
		if xt == 0 {
			xt = math.MinInt64
		}
		if yt == 0 {
			yt = math.MinInt64
		}
		return cmp.Compare(yt, xt) // descending: newest first
	})
	return out
}

func (a *application) drawRealTrading(p *ui.Painter, plot ui.Rect, y func(float64) float32, k palette) {
	s := &a.realTrade
	if !a.realVisibleHere() {
		if a.cell == a.activeCell() {
			s.Levels = nil
		}
		return
	}
	levels := []realLevel{}
	for i, pos := range s.Positions {
		if pos.Symbol != s.Symbol {
			continue
		}
		levels = append(levels, realLevel{Key: fmt.Sprintf("position-%d", i), Kind: "position", Price: realValue(pos.EntryPrice), Position: pos, Label: lang.F("真实持仓 %s · %s · 盈亏 %s", pos.Side, pos.Amount, pos.UnrealizedPnL)})
	}
	for i, o := range s.Orders {
		if o.Symbol != s.Symbol {
			continue
		}
		if !o.Algo {
			if price := realValue(o.Price); price > 0 {
				levels = append(levels, realLevel{Key: fmt.Sprintf("order-%d", i), Kind: "order", Price: price, Order: o, Label: lang.F("真实委托 %s · %s", o.Side, o.Amount)})
			}
			continue
		}
		var pos trading.Position
		ok := false
		for _, candidate := range s.Positions {
			if realProtectiveOrder(o, candidate) {
				pos = candidate
				ok = true
				break
			}
		}
		if !ok {
			continue
		}
		if o.StopLoss != "" {
			levels = append(levels, realLevel{Key: fmt.Sprintf("sl-%d", i), Kind: "stop", Tone: "sl", Price: realValue(o.StopLoss), Position: pos, Order: o})
		}
		if o.TakeProfit != "" {
			levels = append(levels, realLevel{Key: fmt.Sprintf("tp-%d", i), Kind: "stop", Tone: "tp", Price: realValue(o.TakeProfit), Position: pos, Order: o})
		}
		if o.StopLoss == "" && o.TakeProfit == "" && realValue(o.TriggerPrice) > 0 {
			levels = append(levels, realLevel{Key: fmt.Sprintf("stop-%d", i), Kind: "stop", Price: realValue(o.TriggerPrice), Position: pos, Order: o, Label: lang.F("真实保护 %s", o.Type)})
		}
	}
	levels = append(levels, realPresetLevels(s)...)
	for i := range levels {
		level := &levels[i]
		level.Revision = s.Revision
		if level.Price <= 0 {
			continue
		}
		yy := y(level.Price)
		if math.IsNaN(float64(yy)) || math.IsInf(float64(yy), 0) {
			continue
		}
		col := k.accent
		if level.Kind == "stop" || level.Kind == "preset" {
			col = k.amber
		}
		if level.Kind == "position" {
			col = k.move(realValue(level.Position.UnrealizedPnL))
		}
		// Stop loss is red, take profit is green, as asked; the label only
		// carries the price, so the colour tells the two apart.
		col = realStopColor(level.Tone, col, k.down, k.up)
		stopTag := level.Tone == "sl" || level.Tone == "tp"
		if yy >= plot.Y && yy <= plot.Y+plot.H {
			dash(p, plot.X, yy, plot.X+plot.W, yy, 1, col, "dotted")
			if stopTag {
				// Paint the price tag here, in the same frame and with the very
				// same price->pixel mapping as the line. A UI overlay would use
				// last frame's position and drift off while zooming or panning.
				drawRealStopTag(p, plot, yy, level.Price, col, k)
			}
		}
		if stopTag {
			// The invisible click target in the overlay uses this Y too: keep
			// it on the line, never clamped away from it.
			level.Y = yy - a.bounds.Y - 11
		} else {
			level.Y = max(float32(48), min(yy-a.bounds.Y-11, a.plotH-230))
		}
	}
	s.Levels = levels
}

// drawRealStopTag paints a stop/target price pill centred on its line, right
// against the price axis. It runs inside drawChart, in the very same frame and
// with the very same price->pixel map as the dashed line, so zooming, panning
// or any other chart operation can never pull the price off the line.
func drawRealStopTag(p *ui.Painter, plot ui.Rect, yy float32, price float64, col ui.Color, k palette) {
	sp := span(strconv.FormatFloat(price, 'f', -1, 64), 11.5, col, 600)
	tw, _ := p.MeasureText(0, sp)
	const padX, tagH = float32(7), float32(22)
	w := tw + 2*padX
	x := plot.X + plot.W - axisW - 8 - w
	// One-pixel accent frame, like the old UI pill's border.
	p.Fill(ui.Rect{X: x - 1, Y: yy - tagH/2 - 1, W: w + 2, H: tagH + 2}, k.accent.Alpha(0.7), 5)
	p.Fill(ui.Rect{X: x, Y: yy - tagH/2, W: w, H: tagH}, k.field, 4)
	label(p, x+padX, yy, sp, alignStart)
}

func (a *application) realTradingOverlay(c *ui.Context, t *ui.Theme, k palette) {
	if !a.realVisibleHere() {
		return
	}
	s := &a.realTrade
	used := []float32{}
	for _, level := range s.Levels {
		if level.Price <= 0 || level.Revision != s.Revision {
			continue
		}
		y := level.Y
		stopTag := level.Tone == "sl" || level.Tone == "tp"
		if a.set.RealTagsHidden && !stopTag {
			// The toggle hides the order/PnL pills; price lines and their
			// stop-price tags stay on the chart.
			continue
		}
		if !stopTag {
			// Ordinary pills step aside from one another. Stop/target prices
			// are painted onto their lines: nudging the hit area would take
			// it off the visible price tag.
			for _, previous := range used {
				if math.Abs(float64(y-previous)) < 25 {
					y = previous + 26
				}
			}
			used = append(used, y)
		}
		children := func() {
			if level.Kind == "position" {
				a.realPositionTag(c, t, k, level)
			} else if stopTag {
				// The visible pill comes from drawRealStopTag. Keep an invisible
				// hit area so clicking the price still opens the stop editor.
				if ui.ButtonBase(c.Key("real-level-label-"+level.Key)).Size(64, 22).Shrink(0).Center().
					Background(ui.Transparent).Border(0, ui.Transparent).Disabled(s.Writing).Clicked() {
					if level.Kind == "preset" {
						s.EntryStopsMenu = true
					} else {
						a.editRealStops(level.Position)
					}
				}
			} else {
				price := strconv.FormatFloat(level.Price, 'f', -1, 64)
				if ui.Button(c.Key("real-level-label-"+level.Key), level.Label+" · "+price).FontSize(11).Disabled(s.Writing).Clicked() {
					if level.Kind == "preset" {
						s.EntryStopsMenu = true
					} else {
						a.reviewRealCancelUI(level.Order)
					}
				}
			}
			if level.Kind == "position" && ui.Button(c.Key("real-level-close-"+level.Key), lang.T("平仓")).FontSize(11).Disabled(!a.realCanWrite()).Clicked() {
				a.reviewRealPositionUI("close", level.Position)
			}
		}
		row := ui.Row(c.Key("real-level-" + level.Key)).Absolute().Top(y).Gap(2).AlignItems(ui.Center)
		if level.Kind == "position" {
			// The live position's PnL pill lives on the left of the chart.
			row = row.Left(8)
		} else {
			row = row.Right(axisW + 8)
		}
		if stopTag {
			row.Background(ui.Transparent).Border(0, ui.Transparent).Children(children)
		} else {
			row.Background(k.field).Border(1, k.accent.Alpha(0.7)).Radius(4).Children(children)
		}
	}
}

// realPositionTint picks the left pill's background and a readable ink for
// "side + entry price". The ink must contrast with the tint: reusing upInk /
// downInk paints red text on a red field (a profitable short) or green text on
// a green field, which makes the entry price disappear.
func realPositionTint(p trading.Position, k palette) (ui.Color, ui.Color, string) {
	tint, side := k.up, lang.T("多")
	if p.Side == "short" {
		tint, side = k.down, lang.T("空")
	}
	if realValue(p.UnrealizedPnL) < 0 {
		tint = k.move(realValue(p.UnrealizedPnL))
	}
	return tint, onColor(tint), side
}

// realPositionTag draws the open position's chart tag as a two-tone pill, like
// the paper chart: the side and entry on a coloured field, then the live PnL
// and its percentage. Clicking it opens 止盈止损.
func (a *application) realPositionTag(c *ui.Context, t *ui.Theme, k palette, level realLevel) {
	p := level.Position
	pnl := realValue(p.UnrealizedPnL)
	tint, ink, side := realPositionTint(p, k)
	retPct := 0.0
	entry, mark := realValue(p.EntryPrice), realValue(p.MarkPrice)
	if entry > 0 {
		retPct = (mark - entry) / entry * map[bool]float64{true: 1, false: -1}[p.Side == "long"] * 100
	}
	left := ui.ButtonBase(c.Key("real-level-label-" + level.Key)).Height(22).PaddingX(7).Shrink(0).Center().Radius(4).
		Background(tint).Label(lang.T("修改真实止盈止损")).Disabled(a.realTrade.Writing)
	right := ui.ButtonBase(c.Key("real-level-pnl-" + level.Key)).Height(22).PaddingX(7).Shrink(0).Center().Radius(4).
		Background(k.field).Label(lang.T("修改真实止盈止损")).Disabled(a.realTrade.Writing)
	left.Children(func() {
		fixedText(c, ui.Span{Text: side + " " + a.commaPrice(p.Symbol, level.Price), Size: 11, Weight: 600, Color: ink})
	})
	right.Children(func() {
		fixedText(c, ui.Span{Text: formatSignedUSD(pnl) + " (" + pctText(retPct, 1) + ")", Size: 11, Weight: 600, Color: k.move(pnl)})
	})
	if left.Clicked() || right.Clicked() {
		a.editRealStops(p)
	}
}

func (a *application) editRealStops(p trading.Position) {
	if !a.realCanWrite() {
		return
	}
	s := &a.realTrade
	s.SL = ""
	s.TP = ""
	for _, o := range s.Orders {
		if !realProtectiveOrder(o, p) {
			continue
		}
		if o.StopLoss != "" {
			s.SL = o.StopLoss
		}
		if o.TakeProfit != "" {
			s.TP = o.TakeProfit
		}
		if o.StopLoss == "" && o.TakeProfit == "" {
			if strings.Contains(o.Type, "loss") || strings.Contains(o.Type, "stop") {
				s.SL = o.TriggerPrice
			} else if strings.Contains(o.Type, "profit") {
				s.TP = o.TriggerPrice
			}
		}
	}
	a.rememberRealStops()
	copy := p
	s.Editing = &copy
}

// realReportStats mirrors the paper report's KPI cards and equity curve so
// both pages present the same win rate, profit factor, drawdown and curve.
func (a *application) realReportStats(c *ui.Context, t *ui.Theme, k palette, st realStats) {
	winRateText := "—"
	if st.TotalTrades > 0 {
		winRateText = fmt.Sprintf("%.1f%%", st.WinRate)
	}
	pfText, pfSub := "—", ""
	switch {
	case st.TotalTrades == 0:
	case st.Losses == 0 && st.Wins > 0:
		pfText = "∞"
		pfSub = lang.T("无亏损")
	default:
		pfText = fmt.Sprintf("%.2f", st.ProfitFactor)
	}
	ddText, ddCol := "0.00%", t.Text
	if st.MaxDrawdown >= 0.005 {
		ddText = fmt.Sprintf("-%.2f%%", st.MaxDrawdown)
		ddCol = k.downInk
	}
	kpiCard := func(title, value, note string, valCol, noteCol ui.Color) {
		ui.Column(c).Grow(1).MinWidth(0).Height(74).Padding(10, 12).Gap(2).Radius(8).Background(k.field).Border(1, k.line).Children(func() {
			ui.Text(c, title).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
			ui.Text(c, value).FontSize(16).FontWeight(700).FontFeatures("tnum").TextColor(valCol).SingleLine()
			if note != "" {
				ui.Text(c, note).FontSize(11.5).FontFeatures("tnum").TextColor(noteCol).SingleLine()
			}
		})
	}
	ui.Column(c).FillWidth().Shrink(0).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			kpiCard(lang.T("账户权益"), a.realMoney(st.Equity), lang.F("初始 %s", a.realMoney(st.Initial)), t.Text, t.TextMuted)
			kpiCard(lang.T("已实现盈亏"), a.realSignedMoney(st.RealizedPnL), lang.F("未实现 %s", a.realSignedMoney(st.Unrealized)), k.move(st.RealizedPnL), k.move(st.RealizedPnL))
			kpiCard(lang.T("胜率"), winRateText, lang.F("%d胜 / %d负", st.Wins, st.Losses), t.Text, t.TextMuted)
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			kpiCard(lang.T("盈亏比"), pfText, pfSub, t.Text, t.TextMuted)
			kpiCard(lang.T("最大回撤"), ddText, "", ddCol, t.TextMuted)
			kpiCard(lang.T("成交笔数"), strconv.Itoa(st.TotalTrades), lang.T("近100笔按先进先出配对"), t.Text, t.TextMuted)
		})
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, lang.T("资金曲线")).FontSize(12.5).FontWeight(600).Grow(1).SingleLine()
				ui.Text(c, lang.F("基准 %s", a.realMoney(st.Initial))).FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
			})
			ui.Box(c.Key("real-equity-curve")).FillWidth().Height(130).Radius(8).Background(k.field).Border(1, k.line).
				Draw(func(p *ui.Painter, r ui.Rect) {
					drawReplayEquityCurve(p, r, paperStats{Initial: st.Initial, Equity: st.Initial + st.RealizedPnL, NetPnL: st.RealizedPnL, EquityCurve: st.EquityCurve}, k)
				})
		})
	})
}

func (a *application) realTradingDialog(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.realTrade
	if s.Pending != nil {
		a.realConfirmation(c, t, k)
		return
	}
	if s.Editing != nil {
		a.realStopDialog(c, t, k)
		return
	}
	if !s.ReportOpen {
		return
	}
	_, wh := c.Size()
	dialogBase(c.Key("real-report"), &s.ReportOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(880).Height(min(760, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).Label(lang.T("真实交易统计"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "真实交易统计", "关闭真实交易统计", func() { s.ReportOpen = false })
			ui.Scroll(c.Key("real-report-body")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 22, 20, 22).Gap(12).Children(func() {
					var meta []string
					if p := realProfileLabel(s.Config); p != "" {
						meta = append(meta, p)
					}
					if sym := strings.TrimSpace(s.Symbol); sym != "" {
						meta = append(meta, sym)
					}
					if len(meta) > 0 {
						ui.Text(c, strings.Join(meta, " · ")).FontSize(12).TextColor(t.TextMuted)
					}
					ui.Text(c, a.realStatus()).FontSize(11.5).TextColor(t.TextMuted)
					balance, _, pnl := a.realBalance()
					st := computeRealStats(s.Config.Exchange, s.History, balance, pnl)
					// Balance / available / unrealized tiles are hidden here;
					// those figures stay available in the trading bar and the
					// asset balances list below.
					a.realReportStats(c, t, k, st)
					ui.Text(c, lang.T("当前持仓")).FontSize(13).FontWeight(600).Padding(6, 0, 0, 0)
					if s.Config.Market == trading.Spot {
						ui.Text(c, lang.T("现货资产请查看下方余额，未计算成本盈亏")).FontSize(12).TextColor(t.TextMuted)
					} else if len(s.Positions) == 0 {
						ui.Text(c, lang.T("没有持仓")).FontSize(12).TextColor(t.TextMuted)
					}
					for i, p := range s.Positions {
						ui.Column(c.Key(fmt.Sprintf("real-report-position-%d", i))).FillWidth().Padding(12).Gap(6).Background(k.field).Radius(6).Children(func() {
							ui.Text(c, fmt.Sprintf("%s · %s · %s", p.Symbol, p.Side, p.Amount)).FontSize(13).FontWeight(600)
							ui.Text(c, lang.F("开仓价 %s · 标记价 %s · 未实现盈亏 %s", p.EntryPrice, p.MarkPrice, p.UnrealizedPnL)).FontSize(12)
							ui.Row(c).Gap(8).Children(func() {
								if ui.Button(c.Key(fmt.Sprintf("real-report-close-%d", i)), lang.T("平仓")).Disabled(!a.realCanWrite()).Clicked() {
									a.reviewRealPositionUI("close", p)
								}
								if ui.Button(c.Key(fmt.Sprintf("real-report-stops-%d", i)), lang.T("修改止盈止损")).Disabled(!a.realCanWrite()).Clicked() {
									a.editRealStops(p)
								}
							})
						})
					}
					ui.Text(c, lang.T("资产余额")).FontSize(13).FontWeight(600).Padding(6, 0, 0, 0)
					if len(s.Balances) == 0 {
						ui.Text(c, lang.T("没有非零余额")).FontSize(12).TextColor(t.TextMuted)
					}
					for _, b := range s.Balances {
						ui.Text(c, lang.F("%s · 可用 %s · 可开仓保证金 %s · 冻结 %s · 总额 %s", b.Asset, b.Free, balanceOpenMarginText(b), b.Locked, b.Total)).FontSize(12).FontFeatures("tnum")
					}
					// Order tables mirror the paper account's 成交记录: a labeled
					// header with divider, then rows with a tinted direction chip.
					orderTable := func(title string, orders []trading.Order, cancellable, showPnL bool) {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T(title)).FontSize(12.5).FontWeight(600).SingleLine()
							ui.Text(c, strconv.Itoa(len(orders))).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine()
						})
						ui.Row(c).FillWidth().Height(28).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
							ui.Text(c, lang.T("时间")).FontSize(11.5).TextColor(t.TextMuted).Width(176).Shrink(0).SingleLine()
							ui.Text(c, lang.T("方向")).FontSize(11.5).TextColor(t.TextMuted).Width(52).Shrink(0).SingleLine()
							ui.Text(c, lang.T("品种")).FontSize(11.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
							ui.Text(c, lang.T("数量")).FontSize(11.5).TextColor(t.TextMuted).Width(120).Shrink(0).TextAlign(ui.End).SingleLine()
							ui.Text(c, lang.T("价格")).FontSize(11.5).TextColor(t.TextMuted).Width(90).Shrink(0).TextAlign(ui.End).SingleLine()
							ui.Text(c, lang.T("状态")).FontSize(11.5).TextColor(t.TextMuted).Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
							if showPnL {
								ui.Text(c, lang.T("收益")).FontSize(11.5).TextColor(t.TextMuted).Width(112).Shrink(0).TextAlign(ui.End).SingleLine()
							}
							if cancellable {
								ui.Text(c, "").Width(44).Shrink(0)
							}
						})
						if len(orders) == 0 {
							ui.Column(c).FillWidth().Padding(18, 0).AlignItems(ui.Center).Children(func() {
								ui.Text(c, lang.T("没有订单")).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
							})
							return
						}
						ui.Column(c).FillWidth().Padding(2, 0, 10, 0).Children(func() {
							for i, o := range orders {
								sideText, sideTint, sideInk := lang.T("买入"), k.up, k.upInk
								if o.Side == "sell" {
									sideText, sideTint, sideInk = lang.T("卖出"), k.down, k.downInk
								}
								statusInk := t.Text
								if strings.Contains(strings.ToLower(o.Status), "cancel") || strings.Contains(strings.ToLower(o.Status), "reject") || strings.Contains(strings.ToLower(o.Status), "expire") {
									statusInk = t.TextMuted
								}
								ui.Row(c.Key(fmt.Sprintf("real-report-%s-row-%d", title, i))).FillWidth().Height(32).Shrink(0).Gap(8).AlignItems(ui.Center).
									BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.5)).Children(func() {
									ui.Text(c, trading.OrderTimeText(o.Time)).FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted).Width(176).Shrink(0).SingleLine()
									ui.Row(c).Width(52).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Padding(2, 6).Radius(4).Background(sideTint.Alpha(0.16)).Children(func() {
											ui.Text(c, sideText).FontSize(11).FontWeight(600).TextColor(sideInk).SingleLine()
										})
									})
									typeText := o.Type
									if o.Algo {
										if o.StopLoss != "" {
											typeText = lang.T("止损") + " " + o.StopLoss
										} else if o.TakeProfit != "" {
											typeText = lang.T("止盈") + " " + o.TakeProfit
										}
									}
									ui.Text(c, o.Symbol+" · "+typeText).FontSize(11.5).FontFeatures("tnum").Grow(1).MinWidth(0).SingleLine()
									ui.Text(c, o.Filled+"/"+o.Amount).FontSize(11.5).FontFeatures("tnum").Width(120).Shrink(0).TextAlign(ui.End).SingleLine()
									price := o.Price
									if price == "" || price == "0" {
										price = o.TriggerPrice
									}
									ui.Text(c, price).FontSize(11.5).FontFeatures("tnum").Width(90).Shrink(0).TextAlign(ui.End).SingleLine()
									ui.Text(c, o.Status).FontSize(11.5).FontFeatures("tnum").TextColor(statusInk).Width(76).Shrink(0).TextAlign(ui.End).SingleLine()
									if showPnL {
										if pnl, ok := st.PnLByOrder[o.ID]; ok && math.Abs(pnl) > 0.0001 {
											ui.Text(c, a.realSignedMoney(pnl)).FontSize(11.5).FontFeatures("tnum").FontWeight(600).TextColor(k.move(pnl)).Width(112).Shrink(0).TextAlign(ui.End).SingleLine()
										} else {
											ui.Text(c, "").Width(112).Shrink(0)
										}
									}
									if cancellable {
										if ui.Button(c.Key(fmt.Sprintf("real-report-cancel-%d", i)), lang.T("撤单")).FontSize(11).Disabled(!a.realCanWrite()).Clicked() {
											a.reviewRealCancelUI(o)
										}
									}
								})
							}
						})
					}
					orderTable("当前委托", s.Orders, true, false)
					if s.HistoryErr != "" {
						ui.Text(c, s.HistoryErr).TextColor(k.down).FontSize(12)
					}
					orderTable("交易所订单记录", sortedRealHistoryDesc(s.History), false, true)
					for _, in := range s.Journal.Intents {
						if in.State == "complete" || in.State == "rejected" {
							continue
						}
						ui.Text(c, lang.F("保护跟踪 %s · 已保护 %s / %s · %s", in.Symbol, in.Protected, in.Amount, in.State)).FontSize(12).TextColor(k.amber)
						if in.Error != "" {
							ui.Text(c, in.Error).FontSize(11).TextColor(k.down)
						}
					}
					if s.Message != "" {
						ui.Text(c, s.Message).FontSize(12).MaxWidth(700)
					}
				})
			})
			ui.Row(c).FillWidth().Height(54).Shrink(0).Padding(8, 22).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				if ui.Button(c, lang.T("刷新账户与记录")).Disabled(s.Querying || s.Writing).Clicked() {
					a.afterBuild(func() { a.refreshRealTrading(true) })
				}
				if ui.Button(c.Key("real-report-export-excel"), lang.T("导出 Excel")).Label(lang.T("把真实交易记录导出为 Excel 文件")).Clicked() {
					a.later = append(a.later, func() { a.exportRealTradingExcel() })
				}
				ui.Box(c).Grow(1)
				if ui.PrimaryButton(c, lang.T("关闭")).Clicked() {
					s.ReportOpen = false
				}
			})
		})
	})
}

func (a *application) realConfirmation(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.realTrade
	action := s.Pending
	open := true
	ww, wh := c.Size()
	dialogBase(c.Key("real-confirmation"), &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(min(620, ww-32)).Height(min(420, wh-48)).Radius(10).Background(k.bg).Border(1, k.accent).Label(lang.T("确认真实交易"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "确认真实交易", "取消真实交易", func() { s.Pending = nil })
			ui.Column(c).Grow(1).FillWidth().Padding(12, 24).Gap(12).Children(func() {
				ui.Text(c, realProfileLabel(action.Identity.Config)).FontSize(14).FontWeight(600)
				switch action.Kind {
				case "entry":
					ui.Text(c, fmt.Sprintf("%s · %s %s · %s", action.Request.Symbol, action.Request.Side, action.Request.Type, action.Request.Amount)).FontSize(15)
					if action.SizeNote != "" {
						ui.Text(c, action.SizeNote).FontSize(12).TextColor(k.amber).MaxWidth(550)
					}
					ui.Text(c, lang.F("价格 %s · 止损 %s · 止盈 %s", action.Request.Price, action.SL, action.TP)).FontSize(13)
				case "close":
					ui.Text(c, lang.F("市价平仓 %s · %s · 数量 %s", action.Position.Symbol, action.Position.Side, action.Position.Amount)).FontSize(14)
				case "protect":
					ui.Text(c, lang.F("保护持仓 %s · %s · 数量 %s", action.Position.Symbol, action.Position.Side, action.Position.Amount)).FontSize(14)
					ui.Text(c, lang.F("止损 %s · 止盈 %s", action.SL, action.TP)).FontSize(13)
				case "cancel-protection":
					ui.Text(c, lang.F("移除 %s · %s 的全部已选保护单", action.Position.Symbol, action.Position.Side)).FontSize(14)
					ui.Text(c, lang.T("此操作同时停用对应入场委托的自动保护，尚未成交的数量也不会自动补设保护。")).FontSize(12).TextColor(k.amber).MaxWidth(550)
				case "cancel":
					ui.Text(c, lang.F("撤销订单 %s · %s", action.Order.ID, action.Order.Symbol)).FontSize(14)
				}
				if action.Identity.Config.Exchange == trading.Binance && action.Kind == "entry" && (action.SL != "" || action.TP != "") {
					ui.Text(c, lang.T("币安入场成交后由本机提交保护单；应用关闭时无法监控新的成交。")).FontSize(12).TextColor(k.amber).MaxWidth(550)
				}
				ui.Text(c, lang.T("提交后不会自动重试；网络超时后请先查询订单状态。")).FontSize(12).TextColor(t.TextMuted)
			})
			ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(8, 24).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.PrimaryButton(c.Key("real-confirm-submit"), lang.T("确认提交真实交易")).Disabled(!a.realCanWrite()).Clicked() {
					a.confirmRealTrade()
				}
				if ui.Button(c, lang.T("取消")).Clicked() {
					s.Pending = nil
				}
			})
		})
	})
	if !open {
		s.Pending = nil
	}
}

func (a *application) realStopDialog(c *ui.Context, t *ui.Theme, k palette) {
	s := &a.realTrade
	position := *s.Editing
	open := true
	dialogBase(c.Key("real-edit-stops"), &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(500).Height(330).Radius(10).Background(k.bg).Border(1, k.line).Label(lang.T("修改真实止盈止损"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "修改真实止盈止损", "关闭止盈止损", func() { s.Editing = nil })
			ui.Column(c).Grow(1).FillWidth().Padding(8, 22).Gap(10).Children(func() {
				ui.Text(c, position.Symbol+" · "+position.Side+" · "+position.Amount).FontSize(13)
				tradeInput(c, k, "real-edit-sl", "止损触发价", &s.SL, false, s.Writing)
				tradeInput(c, k, "real-edit-tp", "止盈触发价", &s.TP, false, s.Writing)
				ui.Text(c, lang.T("先建立新的保护单，再撤销旧的保护单。")).FontSize(12).TextColor(t.TextMuted)
			})
			ui.Row(c).FillWidth().Height(52).Shrink(0).Padding(8, 22).Children(func() {
				if ui.PrimaryButton(c.Key("real-review-stops"), lang.T("核对止盈止损")).Disabled(!a.realCanWrite()).Clicked() {
					a.reviewRealPositionUI("protect", position)
				}
				if ui.Button(c.Key("real-remove-stops"), lang.T("移除全部止盈止损")).Disabled(!a.realCanWrite()).Clicked() {
					a.reviewRealPositionUI("cancel-protection", position)
				}
			})
		})
	})
	if !open {
		s.Editing = nil
	}
}

func (a *application) realQuote() string {
	s := a.realTrade.Symbol
	for _, quote := range []string{"USDT", "USDC", "FDUSD", "BTC", "ETH", "BNB", "EUR", "TRY"} {
		if strings.HasSuffix(strings.TrimSuffix(s, "-SWAP"), quote) {
			return quote
		}
	}
	return "USDT"
}
func (a *application) realMoney(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64) + " " + a.realQuote()
}

// realSignedMoney keeps the sign visible for gains and losses in the report.
func (a *application) realSignedMoney(v float64) string {
	if math.Abs(v) < 0.005 {
		return "0.00 " + a.realQuote()
	}
	sign := "+"
	if v < 0 {
		sign = "-"
	}
	return sign + strconv.FormatFloat(math.Abs(v), 'f', 2, 64) + " " + a.realQuote()
}
