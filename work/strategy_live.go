package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// Strategy → live trading bridge. A strategy's signals are backtest events on
// closed bars; this file mirrors only newly closed bars' signals onto the
// connected live account, through the same review/confirm path the toolbar
// uses. Nothing here persists an armed session: a restart always needs the
// user to arm it again, and every order still goes through realCanWrite.

type autoTradeRuntime struct {
	On           bool            // armed for this session
	Dialog       bool            // settings dialog open
	Symbol       string          // chart symbol the armed strategy runs on
	Interval     string          // chart interval it runs on
	Strategy     string          // display name
	LastBarT     int64           // newest closed bar already checked
	Seen         map[string]bool // signal keys mirrored, deduped across frames
	Queue        []pine.StrategySignal
	QueueUntil   time.Time // the queue is dropped unsent after this
	PolledAt     time.Time // last poll; a longer gap means bars closed unwatched
	resync       bool      // skip to the newest closed bar without trading
	Orders       int       // orders mirrored this session
	Error        string    // last reason a signal was not mirrored
	LastAt       time.Time // last mirrored signal
	LastMessage  string    // short status for the toolbar
	SizeMenu     bool      // size menu open
	NotifyMenu   bool      // notification menu open
	StrategyMenu bool      // strategy picker open
	// The signal webhook is independent of arming: it follows the strategy
	// on the chart even when no live orders are mirrored.
	SignalT    int64
	SignalSeen map[string]bool
	SignalMsg  string
}

func (a *application) autoState() *autoTradeRuntime {
	at := &a.autoTrade
	if at.Seen == nil {
		at.Seen = map[string]bool{}
	}
	return at
}

// autoStrategy finds the strategy the user armed, on the active chart.
func (a *application) autoStrategy() (strategyEntry, bool) {
	cfg := &a.set.AutoTrade
	if cfg.IndID <= 0 {
		return strategyEntry{}, false
	}
	for _, e := range a.strategyEntries() {
		if e.ind.ID == cfg.IndID && e.kind != nil && e.kind.script != nil {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// armAutoTrade turns the bridge on for the current chart. It refuses unless
// live trading is already on and the strategy is on this very chart, so a
// signal can never be sent for another market's account.
func (a *application) armAutoTrade() {
	at := a.autoState()
	cfg := &a.set.AutoTrade
	e, ok := a.autoStrategy()
	if !ok || !a.realTrade.On {
		at.Error = lang.T("请先选择策略，并打开真实交易工具栏")
		return
	}
	// A spot account has no position to close on an exit signal, so the
	// bridge would only ever buy.
	if a.realTrade.Config.Market != trading.Perpetual {
		at.Error = lang.T("策略自动交易仅支持永续合约账户：现货无法按平仓信号卖出")
		return
	}
	// The live bar trades the chart it was bound to; its exchange symbol is
	// spelled differently (BTCUSDT.P on the chart, BTC-USDT-SWAP at OKX).
	if chart := a.realTrade.Chart; chart != a.symbol {
		at.Error = lang.F("图表品种 %s 与实盘品种 %s 不同，请切换图表或账户", a.symbol, a.realTrade.Symbol)
		return
	}
	if cfg.SizeMode != "fixed" {
		cfg.SizeMode = "percent"
	}
	if cfg.SizePct <= 0 || cfg.SizePct > 1 {
		cfg.SizePct = 0.5
	}
	if s := strings.TrimSpace(atMaxOrders); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			cfg.MaxOrders = n
		}
	}
	if cfg.MaxOrders < 0 {
		cfg.MaxOrders = 0
	}
	at.On, at.Error, at.Orders = true, "", 0
	at.Seen = map[string]bool{}
	at.Queue = nil
	// Start from the last CLOSED bar as it is now. Signals are recorded at
	// their fill bar's open; the newest fill on a forming bar is still ahead
	// of us, so the cursor sits one bar back and catches it when it closes.
	at.LastBarT, _, _ = a.closedBarTimes()
	at.PolledAt, at.resync = time.Now(), false
	at.Symbol, at.Interval = a.symbol, a.interval
	at.Strategy = lang.T(e.kind.name)
	a.save()
	a.notify(lang.T("策略自动交易已启动：只对新收盘的信号下单"), "")
}

func (a *application) disarmAutoTrade() {
	at := a.autoState()
	at.On = false
	at.Dialog = false
	at.Queue = nil
	at.LastMessage = lang.T("已停止")
	a.notify(lang.T("策略自动交易已停止"), "")
}

// autoPollGap is how long the 2s poll may go quiet before the bridge stops
// trusting its cursor: live trading was off, or the machine slept.
const autoPollGap = 10 * time.Second

// autoSignalLife is how long after its bar closed a signal may still be
// sent, while the account refreshes between the orders of one bar.
const autoSignalLife = time.Minute

// closedBarTimes is the open time of the chart's newest closed bar and of
// the bar before it. The last bar is still forming unless its whole
// interval has elapsed.
func (a *application) closedBarTimes() (closed, prev int64, ok bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return 0, 0, false
	}
	iv, _ := market.ParseInterval(a.interval)
	if time.Now().UnixMilli()+a.clock < bars[n-1].T+iv.Ms() {
		n--
	}
	if n == 0 {
		return 0, 0, false
	}
	if n > 1 {
		prev = bars[n-2].T
	}
	return bars[n-1].T, prev, true
}

// newBarSignals are the strategy's signals on the bar that closed at closed,
// after the cursor. Older ones are never sent late: they belong to bars that
// closed while nobody was watching.
func newBarSignals(signals []pine.StrategySignal, cursor, closed, prev int64) []pine.StrategySignal {
	from := max(cursor, prev)
	var out []pine.StrategySignal
	for _, sig := range signals {
		if sig.Time > from && sig.Time <= closed {
			out = append(out, sig)
		}
	}
	return out
}

// pollAutoTrade is called from the live account's 2s timer. It checks the
// newest CLOSED bar only, so a forming candle can never fire an order early,
// and sends that bar's signals one at a time, in the strategy's order: a
// reversal closes the old position before it opens the new one.
func (a *application) pollAutoTrade() {
	at := a.autoState()
	if !at.On {
		return
	}
	now := time.Now()
	if now.Sub(at.PolledAt) > autoPollGap {
		at.resync = true
	}
	at.PolledAt = now
	if !a.realTrade.On {
		at.Error = lang.T("真实交易已关闭，自动交易暂停")
		at.resync = true
		return
	}
	cfg := &a.set.AutoTrade
	if cfg.MaxOrders > 0 && at.Orders >= cfg.MaxOrders {
		at.On, at.Queue = false, nil
		at.Error = lang.F("已达到本次会话的下单上限 %d 笔", cfg.MaxOrders)
		return
	}
	if a.symbol != at.Symbol || a.interval != at.Interval {
		at.Error = lang.T("图表品种或周期已改变，自动交易暂停")
		at.resync = true
		return
	}
	closedT, prevT, ok := a.closedBarTimes()
	if !ok {
		return
	}
	if at.resync {
		at.LastBarT, at.Queue, at.resync = max(at.LastBarT, closedT), nil, false
		return
	}
	if closedT > at.LastBarT {
		var fresh []pine.StrategySignal
		if e, ok := a.autoStrategy(); ok && e.res != nil {
			fresh = newBarSignals(e.res.Signals, at.LastBarT, closedT, prevT)
		}
		at.LastBarT = closedT
		iv, _ := market.ParseInterval(a.interval)
		at.Queue, at.QueueUntil = autoQueue(fresh, at.Seen), time.UnixMilli(closedT+iv.Ms()-a.clock).Add(autoSignalLife)
	}
	if len(at.Queue) == 0 {
		return
	}
	if now.After(at.QueueUntil) {
		at.Error = lang.F("%d 个信号等待账户就绪超时，已放弃", len(at.Queue))
		at.Queue = nil
		return
	}
	// The previous order of this bar is still being sent or its result is
	// not refreshed yet; the next poll tries again.
	if s := &a.realTrade; s.Writing || s.Pending != nil || !a.realCanWrite() {
		return
	}
	sig := at.Queue[0]
	at.Queue = at.Queue[1:]
	at.Seen[autoSignalKey(sig)] = true
	switch sig.Kind {
	case "entry":
		a.autoEntry(sig)
	case "exit", "close":
		a.autoExit(sig)
	}
}

// autoQueue orders one closed bar's signals for sending: exits as they came,
// and only the bar's last entry, so a script that queues several entries on
// one candle does not multiply the live position.
func autoQueue(fresh []pine.StrategySignal, seen map[string]bool) []pine.StrategySignal {
	lastEntry := -1
	for i, sig := range fresh {
		if sig.Kind == "entry" {
			lastEntry = i
		}
	}
	var out []pine.StrategySignal
	for i, sig := range fresh {
		if sig.Kind == "entry" && i != lastEntry || seen[autoSignalKey(sig)] {
			continue
		}
		out = append(out, sig)
	}
	return out
}

func autoSignalKey(s pine.StrategySignal) string {
	return fmt.Sprintf("%d|%s|%s|%d", s.Time, s.Kind, s.ID, s.Side)
}

// autoEntry mirrors a strategy's entry. Protection prices come from the
// script's strategy.exit when available, else from the configured overrides.
func (a *application) autoEntry(sig pine.StrategySignal) {
	at, s, cfg := a.autoState(), &a.realTrade, &a.set.AutoTrade
	if !a.realCanWrite() || s.Writing || s.Pending != nil {
		at.Error = lang.T("账户尚未就绪或有一笔正在提交，跳过本次信号")
		return
	}
	if sig.Side < 0 && !cfg.AllowShort {
		at.Error = lang.T("策略出现空头信号，但允许做空未开启")
		return
	}
	if s.Chart != at.Symbol {
		at.Error = lang.F("实盘品种 %s 与策略品种 %s 不符", s.Symbol, at.Symbol)
		return
	}
	side := "buy"
	if sig.Side < 0 {
		side = "sell"
	}
	// The order is built from the toolbar's fields; put back what the user
	// had there, or their next manual order would carry the strategy's
	// size and stop.
	kind, mode, pct, amount, sl, tp := s.Kind, s.SizeMode, s.SizePct, s.Amount, s.SL, s.TP
	defer func() { s.Kind, s.SizeMode, s.SizePct, s.Amount, s.SL, s.TP = kind, mode, pct, amount, sl, tp }()
	s.Kind = "market"
	s.SizeMode, s.SizePct, s.Amount = cfg.SizeMode, cfg.SizePct, cfg.Amount
	s.SL, s.TP = strings.TrimSpace(cfg.SL), strings.TrimSpace(cfg.TP)
	if s.SL == "" && validPrice(sig.SL) {
		s.SL = strconv.FormatFloat(sig.SL, 'f', -1, 64)
	}
	if s.TP == "" && validPrice(sig.TP) {
		s.TP = strconv.FormatFloat(sig.TP, 'f', -1, 64)
	}
	a.reviewRealEntry(side)
	if s.Pending != nil {
		s.Pending.Auto = true
	}
	if s.Pending == nil {
		at.Error = lang.F("信号 %s 未生成订单：%s", sig.ID, s.Message)
		return
	}
	at.Error = ""
	a.confirmRealTrade()
	at.Orders++
	at.LastAt = time.Now()
	at.LastMessage = lang.F("已按 %s 信号%s %s", sig.ID, lang.T("买入"), a.symbol)
	if sig.Side < 0 {
		at.LastMessage = lang.F("已按 %s 信号%s %s", sig.ID, lang.T("卖出"), a.symbol)
	}
}

// autoExit closes the live position on the side the strategy closed: a
// hedge account may hold both.
func (a *application) autoExit(sig pine.StrategySignal) {
	at, s := a.autoState(), &a.realTrade
	if !a.realCanWrite() || s.Writing || s.Pending != nil {
		at.Error = lang.T("账户尚未就绪或有一笔正在提交，跳过本次平仓信号")
		return
	}
	if s.Chart != at.Symbol {
		at.Error = lang.F("实盘品种 %s 与策略品种 %s 不符", s.Symbol, at.Symbol)
		return
	}
	side := "short"
	if sig.Side > 0 {
		side = "long"
	}
	var pos *trading.Position
	for i, p := range s.Positions {
		if p.Symbol == s.Symbol && (sig.Side == 0 || p.Side == side) {
			pos = &s.Positions[i]
			break
		}
	}
	if pos == nil {
		at.Error = lang.T("策略出现平仓信号，但实盘没有持仓")
		return
	}
	a.reviewRealPosition("close", *pos)
	if s.Pending != nil {
		s.Pending.Auto = true
	}
	if s.Pending == nil {
		at.Error = lang.T("平仓信号未生成订单")
		return
	}
	at.Error = ""
	a.confirmRealTrade()
	at.Orders++
	at.LastAt = time.Now()
	at.LastMessage = lang.F("已按 %s 信号平仓 %s", sig.ID, pos.Symbol)
}

// notifyRealTrade reports a live order's result, for manual orders and
// strategy-mirrored ones alike. It never blocks or fails the trade it reports.
func (a *application) notifyRealTrade(action realAction, message string, err error) {
	cfg := &a.set.TradeNotify
	if !cfg.On && strings.TrimSpace(cfg.Webhook) == "" {
		return
	}
	kind := map[string]string{
		"entry": lang.T("买入下单"), "close": lang.T("平仓"), "protect": lang.T("止盈止损"),
		"cancel": lang.T("撤单"), "cancel-protection": lang.T("撤销保护"),
	}[action.Kind]
	if kind == "" {
		kind = action.Kind
	}
	status := lang.T("成功")
	if err != nil {
		status = lang.T("失败")
	}
	symbol := action.Request.Symbol
	if symbol == "" {
		symbol = action.Position.Symbol
	}
	if symbol == "" {
		symbol = action.Identity.Symbol
	}
	title := lang.F("真实交易 %s %s", kind, status)
	body := lang.F("%s · %s · %s", symbol, status, message)
	if cfg.On {
		a.notify(body, "")
		a.notifyDesktop(title, body)
	}
	hook := strings.TrimSpace(cfg.Webhook)
	if hook == "" {
		return
	}
	msg := struct {
		Event, Title, Message, Kind, Symbol, Side, Status, Account, Time string
		Auto                                                             bool
	}{
		Event: "live_order", Title: title, Message: body, Kind: action.Kind,
		Symbol: symbol, Side: action.Request.Side, Status: status,
		Account: tradingProfileLabel(action.Identity.Config),
		Time:    time.Now().UTC().Format(time.RFC3339), Auto: action.Auto,
	}
	data, e := json.Marshal(msg)
	if e != nil {
		return
	}
	client, payload := a.webhookHTTP, string(data)
	a.spawn(func() { _ = postWebhook(client, hook, payload) })
}

// autoDialog is the strategy → live setup, opened from the backtest report.
func (a *application) autoDialog(c *ui.Context, t *ui.Theme, k palette) {
	at, cfg := a.autoState(), &a.set.AutoTrade
	if !at.Dialog {
		return
	}
	ww, wh := c.Size()
	dialogBase(c.Key("auto-dialog"), &at.Dialog, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(min(620, ww-32)).Height(min(620, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("策略自动交易"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "策略自动交易", "关闭", func() { at.Dialog, at.StrategyMenu = false, false; a.save() })
			ui.Row(c).FillWidth().Height(44).Shrink(0).Padding(0, 22).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.line).Children(func() {
				a.strategyPicker(c, t, k, "auto-strategy", lang.T("选择自动交易策略"), &at.StrategyMenu, cfg.IndID, true)
				ui.Box(c).Grow(1)
				if at.On {
					ui.Text(c, lang.F("运行中 · 已处理 %d 笔 · %s", at.Orders, at.LastMessage)).FontSize(12).TextColor(k.up).SingleLine()
				}
			})
			field := func(label string, controls func()) {
				ui.Row(c).FillWidth().MinHeight(34).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, lang.T(label)).FontSize(12.5).TextColor(t.TextMuted).Width(72).Shrink(0).SingleLine()
					ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(controls)
				})
			}
			rule := func() { ui.Box(c).FillWidth().Height(1).Margin(4, 0).Background(k.line) }
			ui.Scroll(c.Key("auto-body")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(14, 22, 18, 22).Gap(10).Children(func() {
					ui.Text(c, lang.T("只对新收盘 K 线的信号下单。每次启动都需要重新点击「启动自动交易」，重启程序不会自动下单。")).
						FontSize(12).TextColor(t.TextMuted)
					if !a.realTrade.On {
						ui.Text(c, lang.T("真实交易工具栏未打开，无法启动。")).FontSize(12).TextColor(k.down)
					}
					if at.Error != "" {
						ui.Text(c, at.Error).FontSize(12).TextColor(k.down)
					}

					rule()
					ui.Text(c, lang.T("下单数量")).FontSize(13).FontWeight(600)
					field("方式", func() {
						modes := []tradeOption{{"percent", lang.T("百分比")}, {"fixed", lang.T("固定数量")}}
						cur := "percent"
						if cfg.SizeMode == "fixed" {
							cur = "fixed"
						}
						if m, ok := tradeSegments(c, t, k, "auto-size", modes, cur, false); ok {
							cfg.SizeMode = m
						}
					})
					if cfg.SizeMode == "percent" {
						field("仓位", func() {
							var opts []tradeOption
							cur := ""
							for _, p := range realSizes {
								id := sizeText(p)
								opts = append(opts, tradeOption{id, id})
								if autoAbs(cfg.SizePct-p) < 1e-9 {
									cur = id
								}
							}
							if picked, ok := tradeSegments(c, t, k, "auto-pct", opts, cur, false); ok {
								for _, p := range realSizes {
									if sizeText(p) == picked {
										cfg.SizePct = p
									}
								}
							}
						})
					} else {
						field("数量", func() {
							ui.TextInput(c.Key("auto-amount"), &cfg.Amount).Grow(1).MinWidth(0).Height(32).FontSize(13).Background(k.field).Label(lang.T("数量"))
						})
					}
					field("下单上限", func() {
						ui.TextInput(c.Key("auto-max"), &atMaxOrders).Width(96).Height(32).FontSize(13).FontFeatures("tnum").Background(k.field).Label(lang.T("下单上限"))
					})
					if atMaxOrders == "" && cfg.MaxOrders > 0 {
						atMaxOrders = strconv.Itoa(cfg.MaxOrders)
					}
					ui.Checkbox(c.Key("auto-short"), &cfg.AllowShort, lang.T("跟随空头信号")).Shrink(0)

					rule()
					ui.Text(c, lang.T("止盈止损")).FontSize(13).FontWeight(600)
					ui.Text(c, lang.T("留空则使用策略脚本 strategy.exit 的价格；脚本没给就不设。")).FontSize(12).TextColor(t.TextMuted)
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("止损价")).FontSize(12.5).TextColor(t.TextMuted).Width(72).Shrink(0).SingleLine()
						ui.TextInput(c.Key("auto-sl"), &cfg.SL).Grow(1).MinWidth(0).Height(32).FontSize(13).FontFeatures("tnum").Background(k.field).Placeholder(lang.T("自动")).Label(lang.T("止损价"))
						ui.Text(c, lang.T("止盈价")).FontSize(12.5).TextColor(t.TextMuted).Width(56).Shrink(0).SingleLine()
						ui.TextInput(c.Key("auto-tp"), &cfg.TP).Grow(1).MinWidth(0).Height(32).FontSize(13).FontFeatures("tnum").Background(k.field).Placeholder(lang.T("自动")).Label(lang.T("止盈价"))
					})

					rule()
					ui.Text(c, lang.T("通知")).FontSize(13).FontWeight(600)
					ui.Text(c, lang.T("所有实盘下单和平仓（手动与自动）完成后通知。")).FontSize(12).TextColor(t.TextMuted)
					ui.Checkbox(c.Key("auto-notify"), &a.set.TradeNotify.On, lang.T("桌面通知")).Shrink(0)
					field("Webhook", func() {
						ui.TextInput(c.Key("auto-webhook"), &a.set.TradeNotify.Webhook).Grow(1).MinWidth(0).Height(32).FontSize(13).Background(k.field).Placeholder("https://").Label("Webhook")
					})

					rule()
					ui.Text(c, lang.T("策略信号警报")).FontSize(13).FontWeight(600)
					ui.Text(c, lang.T("只发策略信号，不发实盘成交；TradingView 风格 JSON：ticker / action / price / time。")).
						FontSize(12).TextColor(t.TextMuted)
					ui.Checkbox(c.Key("auto-signal-hook"), &cfg.SignalHook, lang.T("信号出现时发送 Webhook")).Shrink(0)
					field("信号地址", func() {
						ui.TextInput(c.Key("auto-signal-webhook"), &cfg.SignalWebhook).Grow(1).MinWidth(0).Height(32).FontSize(13).Background(k.field).Placeholder("https://").Label(lang.T("信号地址"))
					})
					if at.SignalMsg != "" {
						ui.Text(c, at.SignalMsg).FontSize(12).TextColor(t.TextMuted)
					}
				})
			})
			ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 22).Gap(10).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(k.line).Children(func() {
				if ui.Button(c.Key("auto-cancel"), lang.T("取消")).Clicked() {
					at.Dialog = false
					a.save()
				}
				ui.Box(c).Grow(1)
				if at.On {
					if ui.Button(c.Key("auto-stop"), lang.T("停止自动交易")).Clicked() {
						a.afterBuild(a.disarmAutoTrade)
					}
				} else if ui.PrimaryButton(c.Key("auto-start"), lang.T("启动自动交易")).Clicked() {
					a.afterBuild(func() {
						a.armAutoTrade()
						if at.On {
							at.Dialog = false
						}
					})
				}
			})
		})
	})
}

// atMaxOrders is the dialog's input buffer for the session's order cap.
var atMaxOrders string

func autoAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// webhookStrategyEntry picks the strategy the user armed if any, else the
// first strategy added to the chart. The signal alert follows the chart, so
// enabling it does not require arming live trading.
func (a *application) webhookStrategyEntry() (strategyEntry, bool) {
	if e, ok := a.autoStrategy(); ok {
		return e, true
	}
	for _, e := range a.strategyEntries() {
		if e.kind != nil && e.kind.script != nil && e.kind.script.IsStrategy {
			return e, true
		}
	}
	return strategyEntry{}, false
}

// signalAlertJSON builds the webhook body in the shape TradingView alerts
// commonly use: ticker / exchange / interval / action / price / time, with
// the strategy's own id and protective prices alongside.
func (a *application) signalAlertJSON(sig pine.StrategySignal, e strategyEntry, closedT int64) (string, error) {
	action := "buy"
	if sig.Side < 0 {
		action = "sell"
	}
	if sig.Kind != "entry" { // an exit trades the other way
		if action == "buy" {
			action = "sell"
		} else {
			action = "buy"
		}
	}
	exchange := strings.ToUpper(string(a.realTrade.Config.Exchange))
	if exchange == "" {
		if p, ok := a.defaultTradingProfile(); ok {
			exchange = strings.ToUpper(string(p.Exchange))
		}
	}
	name := ""
	if e.kind != nil {
		name = lang.T(e.kind.name)
	}
	qty, sl, tp := 0.0, 0.0, 0.0
	if !math.IsNaN(sig.Qty) && sig.Qty > 0 {
		qty = sig.Qty
	}
	if validPrice(sig.SL) {
		sl = sig.SL
	}
	if validPrice(sig.TP) {
		tp = sig.TP
	}
	alert := struct {
		Ticker    string  `json:"ticker"`
		Exchange  string  `json:"exchange,omitempty"`
		Interval  string  `json:"interval"`
		Action    string  `json:"action"`
		Contracts float64 `json:"contracts,omitempty"`
		Price     float64 `json:"price"`
		Time      string  `json:"time"`
		Timestamp int64   `json:"timestamp"`
		Strategy  string  `json:"strategy"`
		Signal    string  `json:"signal"`
		ID        string  `json:"id"`
		SL        float64 `json:"sl,omitempty"`
		TP        float64 `json:"tp,omitempty"`
	}{
		Ticker: a.symbol, Exchange: exchange, Interval: a.interval,
		Action: action, Contracts: qty, Price: sig.Price,
		Time: time.UnixMilli(closedT).UTC().Format(time.RFC3339), Timestamp: closedT,
		Strategy: name, Signal: sig.Kind, ID: sig.ID, SL: sl, TP: tp,
	}
	b, err := json.Marshal(alert)
	return string(b), err
}

// strategySignalHook posts one alert per newly closed bar's newest signal.
// It is called from the chart frame, never from a trading timer, so the
// webhook works even with live trading closed. The cursor starts at the
// latest closed bar when enabled, so history is never replayed as alerts.
func (a *application) strategySignalHook() {
	cfg := &a.set.AutoTrade
	at := a.autoState()
	hook := strings.TrimSpace(cfg.SignalWebhook)
	if !cfg.SignalHook || hook == "" {
		at.SignalT = 0 // re-enabling starts from the bar closed then
		return
	}
	e, ok := a.webhookStrategyEntry()
	if !ok || e.res == nil || len(e.res.Signals) == 0 {
		return
	}
	closedT, prevT, ok := a.closedBarTimes()
	if !ok {
		return
	}
	if at.SignalSeen == nil {
		at.SignalSeen = map[string]bool{}
	}
	if at.SignalT == 0 {
		at.SignalT = closedT
		return
	}
	if closedT <= at.SignalT {
		return
	}
	fresh := newBarSignals(e.res.Signals, at.SignalT, closedT, prevT)
	at.SignalT = closedT
	if len(fresh) == 0 {
		return
	}
	sig := fresh[len(fresh)-1]
	key := autoSignalKey(sig)
	if at.SignalSeen[key] {
		return
	}
	at.SignalSeen[key] = true
	payload, err := a.signalAlertJSON(sig, e, closedT)
	if err != nil {
		at.SignalMsg = err.Error()
		return
	}
	client := a.webhookHTTP
	a.spawn(func() { _ = postWebhook(client, hook, payload) })
	at.SignalMsg = lang.F("已发送 %s 信号：%s", sig.ID, sig.Kind)
}
