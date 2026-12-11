package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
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
	defer a.publishUI()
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
	defer a.publishUI()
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
	if time.Now().UnixMilli()+a.clock < bars[n-1].T+a.intervalMs() {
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
		at.Queue, at.QueueUntil = autoQueue(fresh, at.Seen), time.UnixMilli(closedT+a.intervalMs()-a.clock).Add(autoSignalLife)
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
func (a *application) autoDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	at, cfg := a.autoState(), &a.set.AutoTrade
	if !at.Dialog {
		return
	}
	size := c.Size()
	a.tradingModal("auto-dialog", func() { at.Dialog = false }, func() bool { return at.Dialog }, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(620, size.Get().Width-32) })).Style(mygostyle.Height(func() float32 { return min(620, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("策略自动交易"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "策略自动交易", "关闭", func() { at.Dialog, at.StrategyMenu = false, false; a.publishUI(); a.save() })
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0, 22), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
				tradeRegion(a, func() int64 { return cfg.IndID }, func() {
					a.strategyPicker(t, k, "auto-strategy", lang.T("选择自动交易策略"), &at.StrategyMenu, cfg.IndID, true)
				})
				ui.Box().Style(mygostyle.Grow(1))
				ui.Show(modelValue(a, func() bool { return at.On }), func() {
					ui.Text(modelValue(a, func() string { return lang.F("运行中 · 已处理 %d 笔 · %s", at.Orders, at.LastMessage) })).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.up), mygostyle.SingleLine(true))
				})
			})
			field := func(label string, controls func()) {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(34), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
					ui.Text(lang.T(label)).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
					ui.Row().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(controls)
				})
			}
			rule := func() {
				ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.Margin(4, 0), mygostyle.Background(k.line))
			}
			ui.ScrollView().Key("auto-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(14, 22, 18, 22), mygostyle.Gap(10)).Children(func() {
					ui.Text(lang.T("只对新收盘 K 线的信号下单。每次启动都需要重新点击「启动自动交易」，重启程序不会自动下单。")).
						Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					ui.Show(modelValue(a, func() bool { return !a.realTrade.On }), func() {
						ui.Text(lang.T("真实交易工具栏未打开，无法启动。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
					})
					ui.Show(modelValue(a, func() bool { return at.Error != "" }), func() {
						ui.Text(modelValue(a, func() string { return at.Error })).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down))
					})

					rule()
					ui.Text(lang.T("下单数量")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					tradeRegion(a, func() autoSizeState { return autoSizeState{cfg.SizeMode, cfg.SizePct} }, func() {
						field("方式", func() {
							modes := []tradeOption{{"percent", lang.T("百分比")}, {"fixed", lang.T("固定数量")}}
							cur := "percent"
							if cfg.SizeMode == "fixed" {
								cur = "fixed"
							}
							tradeSegments(t, k, "auto-size", modes, cur, false, func(m string) {
								cfg.SizeMode = m
								a.publishUI()
							})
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
								tradeSegments(t, k, "auto-pct", opts, cur, false, func(picked string) {
									for _, p := range realSizes {
										if sizeText(p) == picked {
											cfg.SizePct = p
											a.publishUI()
										}
									}
								})
							})
						} else {
							field("数量", func() {
								amountValue := ui.NewSignal(cfg.Amount)
								ui.TextInput(amountValue).OnChange(func() { cfg.Amount = amountValue.Peek() }).Key("auto-amount").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("数量"))
							})
						}
					})
					if atMaxOrders == "" && cfg.MaxOrders > 0 {
						atMaxOrders = strconv.Itoa(cfg.MaxOrders)
					}
					field("下单上限", func() {
						atMaxOrdersValue := ui.NewSignal(atMaxOrders)
						ui.TextInput(atMaxOrdersValue).OnChange(func() { atMaxOrders = atMaxOrdersValue.Peek() }).Key("auto-max").Style(mygostyle.Width(96), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("下单上限"))
					})

					allowShortValue := ui.NewSignal(cfg.AllowShort)
					ui.Checkbox(allowShortValue, lang.T("跟随空头信号")).OnChange(func() { cfg.AllowShort = allowShortValue.Peek() }).Key("auto-short").Style(mygostyle.NoShrink(true))

					rule()
					ui.Text(lang.T("止盈止损")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					ui.Text(lang.T("留空则使用策略脚本 strategy.exit 的价格；脚本没给就不设。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Text(lang.T("止损价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(72), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

						sLValue := ui.NewSignal(cfg.SL)
						ui.TextInput(sLValue).OnChange(func() { cfg.SL = sLValue.Peek() }).Placeholder(lang.T("自动")).Key("auto-sl").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("止损价"))
						ui.Text(lang.T("止盈价")).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(t.TextMuted), mygostyle.Width(56), mygostyle.NoShrink(true), mygostyle.SingleLine(true))

						tPValue := ui.NewSignal(cfg.TP)
						ui.TextInput(tPValue).OnChange(func() { cfg.TP = tPValue.Peek() }).Placeholder(lang.T("自动")).Key("auto-tp").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T("止盈价"))
					})

					rule()
					ui.Text(lang.T("通知")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					ui.Text(lang.T("所有实盘下单和平仓（手动与自动）完成后通知。")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

					onValue := ui.NewSignal(a.set.TradeNotify.On)
					ui.Checkbox(onValue, lang.T("桌面通知")).OnChange(func() { a.set.TradeNotify.On = onValue.Peek() }).Key("auto-notify").Style(mygostyle.NoShrink(true))
					field("Webhook", func() {
						webhookValue := ui.NewSignal(a.set.TradeNotify.Webhook)
						ui.TextInput(webhookValue).OnChange(func() { a.set.TradeNotify.Webhook = webhookValue.Peek() }).Placeholder("https://").Key("auto-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label("Webhook")
					})

					rule()
					ui.Text(lang.T("策略信号警报")).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					ui.Text(lang.T("只发策略信号，不发实盘成交；TradingView 风格 JSON：ticker / action / price / time。")).
						Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))

					signalHookValue := ui.NewSignal(cfg.SignalHook)
					ui.Checkbox(signalHookValue, lang.T("信号出现时发送 Webhook")).OnChange(func() { cfg.SignalHook = signalHookValue.Peek() }).Key("auto-signal-hook").Style(mygostyle.NoShrink(true))
					field("信号地址", func() {
						signalWebhookValue := ui.NewSignal(cfg.SignalWebhook)
						ui.TextInput(signalWebhookValue).OnChange(func() { cfg.SignalWebhook = signalWebhookValue.Peek() }).Placeholder("https://").Key("auto-signal-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("信号地址"))
					})
					ui.Show(modelValue(a, func() bool { return at.SignalMsg != "" }), func() {
						ui.Text(modelValue(a, func() string { return at.SignalMsg })).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
					})
				})
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.NoShrink(true), mygostyle.Padding(0, 22), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(k.line), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Button(lang.T("取消")).Key("auto-cancel").OnClick(func() {
					at.Dialog = false
					a.publishUI()
					a.save()
				})
				ui.Box().Style(mygostyle.Grow(1))
				tradeRegion(a, func() bool { return at.On }, func() {
					if at.On {
						ui.Button(lang.T("停止自动交易")).Key("auto-stop").OnClick(func() {
							a.disarmAutoTrade()
						})
					} else {
						ui.PrimaryButton(lang.T("启动自动交易")).Key("auto-start").OnClick(func() {
							a.armAutoTrade()
							if at.On {
								at.Dialog = false
								a.publishUI()
							}
						})
					}
				})
			})
		})
	})
}

type autoSizeState struct {
	mode string
	pct  float64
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
