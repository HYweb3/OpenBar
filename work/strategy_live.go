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
	Orders       int             // orders mirrored this session
	Error        string          // last reason a signal was not mirrored
	LastAt       time.Time       // last mirrored signal
	LastMessage  string          // short status for the toolbar
	SizeMenu     bool            // size menu open
	NotifyMenu   bool            // notification menu open
	StrategyMenu bool            // strategy picker open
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
	// Start from the last CLOSED bar as it is now. Signals are recorded at
	// their fill bar's open; the newest fill on a forming bar is still ahead
	// of us, so the cursor sits one bar back and catches it when it closes.
	if bars, _ := a.displayBars(); len(bars) > 1 {
		at.LastBarT = bars[len(bars)-2].T
	} else if bars, _ := a.displayBars(); len(bars) == 1 {
		at.LastBarT = bars[0].T
	}
	at.Symbol, at.Interval = a.symbol, a.interval
	at.Strategy = lang.T(e.kind.name)
	if s := a.realTrade.Symbol; s != "" && s != a.symbol {
		at.Error = lang.F("图表品种 %s 与实盘品种 %s 不同，请切换图表或账户", a.symbol, s)
		at.On = false
	}
	a.save()
	a.notify(lang.T("策略自动交易已启动：只对新收盘的信号下单"), "")
}

func (a *application) disarmAutoTrade() {
	at := a.autoState()
	at.On = false
	at.Dialog = false
	at.LastMessage = lang.T("已停止")
	a.notify(lang.T("策略自动交易已停止"), "")
}

// pollAutoTrade is called from the live account's 2s timer. It checks the
// newest CLOSED bar only, so a forming candle can never fire an order early.
func (a *application) pollAutoTrade() {
	at := a.autoState()
	if !at.On {
		return
	}
	if !a.realTrade.On {
		at.Error = lang.T("真实交易已关闭，自动交易暂停")
		return
	}
	cfg := &a.set.AutoTrade
	if cfg.MaxOrders > 0 && at.Orders >= cfg.MaxOrders {
		at.On = false
		at.Error = lang.F("已达到本次会话的下单上限 %d 笔", cfg.MaxOrders)
		return
	}
	if a.symbol != at.Symbol || a.interval != at.Interval {
		at.Error = lang.T("图表品种或周期已改变，自动交易暂停")
		return
	}
	e, ok := a.autoStrategy()
	if !ok || e.res == nil || len(e.res.Signals) == 0 {
		return
	}
	bars, _ := a.displayBars()
	if len(bars) < 2 {
		return
	}
	iv, _ := market.ParseInterval(a.interval)
	closedT := bars[len(bars)-1].T
	// The last bar is still forming unless its whole interval has elapsed.
	if time.Now().UnixMilli()+a.clock < bars[len(bars)-1].T+iv.Ms() {
		closedT = bars[len(bars)-2].T
	}
	if closedT <= at.LastBarT {
		return
	}
	// Only signals on bars that just closed, newest first, oldest executed last.
	var fresh []pine.StrategySignal
	for _, sig := range e.res.Signals {
		if sig.Time > at.LastBarT && sig.Time <= closedT {
			fresh = append(fresh, sig)
		}
	}
	at.LastBarT = closedT
	if len(fresh) == 0 {
		return
	}
	// One signal per bar at most: a script that queues several orders on the
	// same candle is a script bug, not a reason to double the live position.
	last := fresh[len(fresh)-1]
	key := a.autoSignalKey(last)
	if at.Seen[key] {
		return
	}
	at.Seen[key] = true
	switch last.Kind {
	case "entry":
		a.autoEntry(last)
	case "exit", "close":
		a.autoExit(last)
	}
}

func (a *application) autoSignalKey(s pine.StrategySignal) string {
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
	if at.Symbol != "" && s.Symbol != at.Symbol {
		at.Error = lang.F("实盘品种 %s 与策略品种 %s 不符", s.Symbol, at.Symbol)
		return
	}
	side := "buy"
	if sig.Side < 0 {
		side = "sell"
	}
	s.Kind = "market"
	s.Symbol = a.symbol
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
	if a.realTrade.Config.Exchange == trading.Binance && (s.SL != "" || s.TP != "") {
		// Binance needs the guardian to attach protection after the fill;
		// confirmRealTrade registers that intent itself.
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

// autoExit closes the live position on the matching side.
func (a *application) autoExit(sig pine.StrategySignal) {
	at, s := a.autoState(), &a.realTrade
	if !a.realCanWrite() || s.Writing || s.Pending != nil {
		at.Error = lang.T("账户尚未就绪或有一笔正在提交，跳过本次平仓信号")
		return
	}
	pos := a.realAnyPosition()
	if pos == nil {
		at.Error = lang.T("策略出现平仓信号，但实盘没有持仓")
		return
	}
	if at.Symbol != "" && pos.Symbol != at.Symbol && s.Symbol != at.Symbol {
		at.Error = lang.F("持仓 %s 与策略品种 %s 不符", pos.Symbol, at.Symbol)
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
			ui.Row(c).FillWidth().Height(42).Shrink(0).Padding(0, 18).AlignItems(ui.Center).Children(func() {
				a.strategyPicker(c, t, k, "auto-strategy", lang.T("选择自动交易策略"), &at.StrategyMenu, cfg.IndID, true)
			})
			ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(18, 22).Gap(12).Children(func() {
					e, ok := a.autoStrategy()
					name := lang.T("未选择策略")
					if ok {
						name = lang.T(e.kind.name)
					}
					ui.Text(c, lang.F("策略：%s", name)).FontSize(13).FontWeight(600)
					ui.Text(c, lang.T("只对新收盘 K 线的信号下单。每次启动都需要重新点击「启动自动交易」，重启程序不会自动下单。")).
						FontSize(12).TextColor(t.TextMuted)
					if !a.realTrade.On {
						ui.Text(c, lang.T("真实交易工具栏未打开，无法启动。")).FontSize(12).TextColor(k.down)
					}
					if at.Error != "" {
						ui.Text(c, at.Error).FontSize(12).TextColor(k.down)
					}

					replayDivider(c, k, false)
					ui.Text(c, lang.T("下单数量")).FontSize(12.5).FontWeight(600)
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("方式")).FontSize(12).Width(56).Shrink(0)
						if tradeSegment(c, t, k, "auto-size-percent", lang.T("百分比"), cfg.SizeMode != "fixed", false) {
							cfg.SizeMode = "percent"
						}
						if tradeSegment(c, t, k, "auto-size-fixed", lang.T("固定数量"), cfg.SizeMode == "fixed", false) {
							cfg.SizeMode = "fixed"
						}
					})
					if cfg.SizeMode == "percent" {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T("仓位")).FontSize(12).Width(56).Shrink(0)
							for _, p := range realSizes {
								if tradeSegment(c, t, k, fmt.Sprintf("auto-pct-%v", p), sizeText(p), autoAbs(cfg.SizePct-p) < 1e-9, false) {
									cfg.SizePct = p
								}
							}
						})
					} else {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, lang.T("数量")).FontSize(12).Width(56).Shrink(0)
							ui.TextInput(c.Key("auto-amount"), &cfg.Amount).Grow(1).Height(32).FontSize(13).Background(k.field).Label(lang.T("数量"))
						})
					}
					ui.Checkbox(c.Key("auto-short"), &cfg.AllowShort, lang.T("跟随空头信号")).Shrink(0)

					replayDivider(c, k, false)
					ui.Text(c, lang.T("止盈止损")).FontSize(12.5).FontWeight(600)
					ui.Text(c, lang.T("留空则使用策略脚本 strategy.exit 的价格；脚本没给就不设。")).FontSize(11.5).TextColor(t.TextMuted)
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("止损价")).FontSize(12).Width(56).Shrink(0)
						ui.TextInput(c.Key("auto-sl"), &cfg.SL).Grow(1).Height(32).FontSize(13).Background(k.field).Placeholder(lang.T("自动")).Label(lang.T("止损价"))
						ui.Text(c, lang.T("止盈价")).FontSize(12).Width(56).Shrink(0)
						ui.TextInput(c.Key("auto-tp"), &cfg.TP).Grow(1).Height(32).FontSize(13).Background(k.field).Placeholder(lang.T("自动")).Label(lang.T("止盈价"))
					})

					replayDivider(c, k, false)
					ui.Text(c, lang.T("通知")).FontSize(12.5).FontWeight(600)
					ui.Text(c, lang.T("所有实盘下单和平仓（手动与自动）完成后通知。")).FontSize(11.5).TextColor(t.TextMuted)
					ui.Checkbox(c.Key("auto-notify"), &a.set.TradeNotify.On, lang.T("桌面通知")).Shrink(0)
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Webhook").FontSize(12).Width(56).Shrink(0)
						ui.TextInput(c.Key("auto-webhook"), &a.set.TradeNotify.Webhook).Grow(1).Height(32).FontSize(13).Background(k.field).Placeholder("https://").Label("Webhook")
					})

					replayDivider(c, k, false)
					ui.Text(c, lang.T("策略信号警报")).FontSize(12.5).FontWeight(600)
					ui.Text(c, lang.T("只发策略信号，不发实盘成交；TradingView 风格 JSON：ticker / action / price / time。")).
						FontSize(11.5).TextColor(t.TextMuted)
					ui.Checkbox(c.Key("auto-signal-hook"), &cfg.SignalHook, lang.T("信号出现时发送 Webhook")).Shrink(0)
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("信号地址")).FontSize(12).Width(56).Shrink(0)
						ui.TextInput(c.Key("auto-signal-webhook"), &cfg.SignalWebhook).Grow(1).Height(32).FontSize(13).Background(k.field).Placeholder("https://").Label(lang.T("信号地址"))
					})
					if at.SignalMsg != "" {
						ui.Text(c, at.SignalMsg).FontSize(11.5).TextColor(t.TextMuted)
					}
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, lang.T("下单上限")).FontSize(12).Width(56).Shrink(0)
						ui.TextInput(c.Key("auto-max"), &atMaxOrders).Width(80).Height(32).FontSize(13).Background(k.field).Label(lang.T("下单上限"))
					})
					if atMaxOrders == "" && cfg.MaxOrders > 0 {
						atMaxOrders = strconv.Itoa(cfg.MaxOrders)
					}
					if at.On {
						ui.Text(c, lang.F("运行中 · 已处理 %d 笔 · %s", at.Orders, at.LastMessage)).FontSize(12).TextColor(t.TextMuted)
					}
				})
			})
			ui.Row(c).FillWidth().Height(54).Shrink(0).Padding(0, 22).Gap(10).AlignItems(ui.Center).Children(func() {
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
	hook := strings.TrimSpace(cfg.SignalWebhook)
	if !cfg.SignalHook || hook == "" {
		return
	}
	e, ok := a.webhookStrategyEntry()
	if !ok || e.res == nil || len(e.res.Signals) == 0 {
		return
	}
	bars, _ := a.displayBars()
	if len(bars) == 0 {
		return
	}
	iv, _ := market.ParseInterval(a.interval)
	closedT := bars[len(bars)-1].T
	if len(bars) > 1 && time.Now().UnixMilli()+a.clock < closedT+iv.Ms() {
		closedT = bars[len(bars)-2].T
	}
	at := a.autoState()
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
	var fresh []pine.StrategySignal
	for _, sig := range e.res.Signals {
		if sig.Time > at.SignalT && sig.Time <= closedT {
			fresh = append(fresh, sig)
		}
	}
	at.SignalT = closedT
	if len(fresh) == 0 {
		return
	}
	sig := fresh[len(fresh)-1]
	key := a.autoSignalKey(sig)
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
