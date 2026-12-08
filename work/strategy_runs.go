package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
	"candle/pine"
	"candle/trading"
)

// A strategy auto-trade run is one armed strategy. Several can run at once,
// all mirroring onto the single connected live account; the account's own
// Writing/Pending lock serializes their orders so one signal never overlaps
// another. A run is session-only (a restart never re-arms it), but its placed
// orders are journaled to disk so the manager can show them afterwards.

// autoRunKey identifies a run: one strategy on one chart market and interval.
func autoRunKey(indID int64, symbol, interval string) string {
	return strconv.FormatInt(indID, 10) + "|" + symbol + "|" + interval
}

// autoIdentityFor maps a run's chart market onto the connected account: the
// same credentials and market type, but the run's own exchange-native symbol.
// Several runs can therefore share one account across different markets.
func (a *application) autoIdentityFor(run *autoTradeRuntime) (realIdentity, error) {
	cfg := a.realTrade.Config
	if cfg.Market != trading.Perpetual {
		return realIdentity{}, errors.New(lang.T("策略自动交易仅支持永续合约账户：现货无法按平仓信号卖出"))
	}
	native, err := realChartSymbol(cfg, run.Symbol)
	if err != nil {
		return realIdentity{}, err
	}
	return realIdentity{Config: cfg, Symbol: native, Chart: run.Symbol}, nil
}

// autoPosition finds the run's position in the account's position list. One
// account holds positions for every market it trades, so a background run
// closes its own market rather than whichever chart is active.
func autoPosition(positions []trading.Position, id realIdentity, side int) *trading.Position {
	for i := range positions {
		p := &positions[i]
		if p.Symbol != id.Symbol {
			continue
		}
		if side == 0 || side > 0 && p.Side == "long" || side < 0 && p.Side == "short" {
			return p
		}
	}
	return nil
}

// runResultSignals is the signal source for a run. The primary run follows the
// active chart's live strategy result (the vm the chart maintains), so it
// stays in sync frame by frame. Additional runs recompute their own chart's
// Pine result on demand.
func (a *application) runResultSignals(run *autoTradeRuntime) []pine.StrategySignal {
	if run == &a.autoTrade {
		if e, ok := a.autoStrategy(); ok && e.res != nil {
			return e.res.Signals
		}
	}
	return a.runSignals(run)
}

// qtyOf / priceOf turn an order request's string field into a number for the
// order log; blank or malformed values become 0.
func qtyOf(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func priceOf(s string) float64 {
	return qtyOf(s)
}

// runBarTimes is closedBarTimes for a run's own cell. The active chart is
// read through the embedded cell; another chart is looked up by market and
// interval.
func (a *application) runBarTimes(run *autoTradeRuntime) (closed, prev int64, ok bool) {
	if a.symbol == run.Symbol && a.interval == run.Interval {
		return a.closedBarTimes()
	}
	for _, cl := range a.cells {
		if cl.symbol != run.Symbol || cl.interval != run.Interval {
			continue
		}
		bars := cl.live()
		n := len(bars)
		if n == 0 {
			return 0, 0, false
		}
		iv, _ := market.ParseInterval(run.Interval)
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
	return 0, 0, false
}

// runPineEnv builds the script environment for a run's own market and
// interval. Scripts that read syminfo.ticker, timeframe.period or session
// times must see their own chart's values even while another chart is active.
func (a *application) runPineEnv(run *autoTradeRuntime, bars []market.Bar) pine.Env {
	iv, _ := market.ParseInterval(run.Interval)
	ms := iv.Ms()
	env := pine.Env{Tick: a.tick(run.Symbol), Ticker: run.Symbol, IntervalMs: ms,
		Period: tvPeriod(ms), Loc: time.UTC, DayOf: midnights(time.UTC)}
	if in, ok := market.InstrumentOf(run.Symbol); ok {
		env.DayOf, env.Loc = in.SessionStart, newYork
		switch {
		case in.Loc != nil:
			env.Loc = in.Loc
		case in.Future:
			env.Loc = chicago
		}
	}
	if n := len(bars); n > 0 && ms > 0 {
		env.LastClosed = time.Now().UnixMilli()+a.clock >= bars[n-1].T+ms
	}
	return env
}

// runSignals computes the newest signals for a run. A strategy lives on the
// chart cell of its market and interval, so the bars and Pine result come
// from that cell, not from whichever chart is active. Signals are the full
// backtest's; the run's cursor picks only the newly closed ones.
func (a *application) runSignals(run *autoTradeRuntime) []pine.StrategySignal {
	var bars []market.Bar
	var script *pine.Script
	var params []float64
	for _, cl := range a.cells {
		if cl.symbol != run.Symbol || cl.interval != run.Interval {
			continue
		}
		bars = cl.live()
		for i := range cl.indicators {
			ind := &cl.indicators[i]
			if ind.ID != run.IndID {
				continue
			}
			if k, ok := kindOf(ind.Kind); ok && k.script != nil {
				script, params = k.script, ind.Params
			}
		}
		break
	}
	if len(bars) == 0 || script == nil {
		return nil
	}
	env := a.runPineEnv(run, bars)
	res := script.Run(nil, bars, params, 0, env).Strategy
	if res == nil {
		return nil
	}
	return res.Signals
}

// autoOrderLog is one order a strategy mirrored onto the live account.
// Records persist to disk so the manager shows them across restarts.
type autoOrderLog struct {
	Time     string  `json:"time"`     // RFC3339, when the signal was mirrored
	Strategy string  `json:"strategy"` // strategy display name
	Signal   string  `json:"signal"`   // entry / exit / close id
	Action   string  `json:"action"`   // buy / sell / close
	Symbol   string  `json:"symbol"`
	Interval string  `json:"interval"`
	Amount   float64 `json:"amount"`
	Price    float64 `json:"price"`
	Account  string  `json:"account,omitempty"`
	Status   string  `json:"status,omitempty"` // failure reason, empty on success
}

func (a *application) autoOrdersPath() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "auto-orders.json")
}

func (a *application) loadAutoOrders() {
	if a.autoOrdersLoaded {
		return
	}
	a.autoOrdersLoaded = true
	path := a.autoOrdersPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 2*1024*1024 {
		return
	}
	var logs []autoOrderLog
	if json.Unmarshal(b, &logs) != nil {
		return
	}
	a.autoOrders = logs
	a.sortAutoOrders()
}

// sortAutoOrders puts the newest order first.
func (a *application) sortAutoOrders() {
	sort.SliceStable(a.autoOrders, func(i, j int) bool {
		return a.autoOrders[i].Time > a.autoOrders[j].Time
	})
}

func (a *application) appendAutoOrder(log autoOrderLog) {
	if log.Time == "" {
		log.Time = time.Now().UTC().Format(time.RFC3339)
	}
	a.autoOrders = append([]autoOrderLog{log}, a.autoOrders...)
	if len(a.autoOrders) > 1000 {
		a.autoOrders = a.autoOrders[:1000]
	}
	a.saveAutoOrders()
}

func (a *application) saveAutoOrders() {
	path := a.autoOrdersPath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	b, err := json.MarshalIndent(a.autoOrders, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0o600)
}

// autoRunStatus is a short human label for a run's state, for the manager.
func (a *application) autoRunStatus(run *autoTradeRuntime) string {
	if !run.On {
		return lang.T("已停止")
	}
	if run.Error != "" {
		return run.Error
	}
	if len(run.Queue) > 0 {
		return lang.T("信号待处理")
	}
	if run.LastMessage != "" {
		return run.LastMessage
	}
	return lang.T("运行中")
}

// findAutoRun returns the run with key k. The primary run (a.autoTrade) is
// also searchable so the manager can address every run uniformly.
func (a *application) findAutoRun(k string) *autoTradeRuntime {
	if a.autoTrade.Key == k && a.autoTrade.Key != "" {
		return &a.autoTrade
	}
	for i := range a.autoRuns {
		if a.autoRuns[i].Key == k {
			return &a.autoRuns[i]
		}
	}
	return nil
}

// registerRun keeps a run in the registry. The primary is a.autoTrade itself
// and is not duplicated; extra runs live in a.autoRuns.
func (a *application) registerRun(run *autoTradeRuntime) {
	if run == &a.autoTrade {
		return
	}
	if a.findAutoRun(run.Key) != nil {
		return
	}
	a.autoRuns = append(a.autoRuns, *run)
}

// runningAutoRuns lists the armed runs (the primary a.autoTrade first).
func (a *application) runningAutoRuns() []*autoTradeRuntime {
	var out []*autoTradeRuntime
	if a.autoTrade.On {
		out = append(out, &a.autoTrade)
	}
	for i := range a.autoRuns {
		run := &a.autoRuns[i]
		if run.On && run.Key != a.autoTrade.Key {
			out = append(out, run)
		}
	}
	return out
}

// newAutoRun builds a run bound to a strategy on the active chart.
func (a *application) newAutoRun(indID int64, name string) *autoTradeRuntime {
	return a.newAutoRunOn(indID, name, a.symbol, a.interval)
}

// newAutoRunOn builds a run bound to a strategy on any chart cell. This lets
// one account run several strategies at once, each on its own market and
// interval, without switching the active chart.
func (a *application) newAutoRunOn(indID int64, name, symbol, interval string) *autoTradeRuntime {
	return &autoTradeRuntime{
		Key:   autoRunKey(indID, symbol, interval),
		IndID: indID, Symbol: symbol, Interval: interval,
		Strategy: name, Seen: map[string]bool{},
	}
}

// autoCandidates lists every usable strategy on every chart, including the
// charts hidden by the layout, for the manager's "add a strategy" section.
func (a *application) autoCandidates() []autoTradeRuntime {
	var out []autoTradeRuntime
	seen := map[string]bool{}
	for _, cl := range a.cells {
		for i := range cl.indicators {
			ind := &cl.indicators[i]
			k, ok := kindOf(ind.Kind)
			if !ok || !strategyKindUsable(k) {
				continue
			}
			key := autoRunKey(ind.ID, cl.symbol, cl.interval)
			if seen[key] || a.findAutoRun(key) != nil {
				continue
			}
			seen[key] = true
			out = append(out, *a.newAutoRunOn(ind.ID, lang.T(k.name), cl.symbol, cl.interval))
		}
	}
	return out
}

// armRun arms a run from the newest closed bar. Every run trades its own chart
// market on the one connected account: the chart need not be the toolbar's
// active one, as long as it maps to a native symbol on this exchange.
func (a *application) armRun(run *autoTradeRuntime) bool {
	cfg := &a.set.AutoTrade
	if !a.realTrade.On {
		run.Error = lang.T("真实交易工具栏未打开，无法启动")
		return false
	}
	id, err := a.autoIdentityFor(run)
	if err != nil {
		run.Error = err.Error()
		return false
	}
	if cfg.SizeMode != "fixed" {
		cfg.SizeMode = "percent"
	}
	if cfg.SizePct <= 0 || cfg.SizePct > 1 {
		cfg.SizePct = 0.5
	}
	run.Native, run.Identity = id.Symbol, id
	run.On, run.Error, run.Orders = true, "", 0
	run.Seen = map[string]bool{}
	run.Queue = nil
	closed, _, ok := a.runBarTimes(run)
	if !ok {
		closed = 0
	}
	run.LastBarT = closed
	run.PolledAt, run.resync = time.Now(), false
	return true
}

// runTimeText renders a run's last order time, or a dash.
func runTimeText(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("01-02 15:04")
}

// nonEmpty joins the account label pieces, ignoring blanks.
func nonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// autoManagerView is the "运行管理" tab: the strategies armed this session
// with start/stop controls, and the persisted strategy order records.
func (a *application) autoManagerView(c *ui.Context, t *ui.Theme, k palette) {
	a.loadAutoOrders()
	ui.Column(c).FillWidth().Padding(16, 20).Gap(10).Children(func() {
		// --- Running strategies ---
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, lang.T("运行中的策略")).FontSize(13).FontWeight(600).Grow(1)
			ui.Text(c, lang.F("%d 个", len(a.runningAutoRuns()))).FontSize(11.5).TextColor(t.TextMuted)
		})
		ui.Text(c, lang.T("每个策略独立启停，共用当前实盘账户；下单由账户串行处理，互不冲突。")).
			FontSize(11.5).TextColor(t.TextMuted)

		rows := a.allAutoRuns()
		if len(rows) == 0 {
			ui.Text(c, lang.T("暂无运行记录。在「设置」页选择策略并启动后，会显示在这里。")).
				FontSize(12).TextColor(t.TextMuted).Padding(8, 0, 4, 0)
		}
		for _, run := range rows {
			run := run
			ui.Row(c.Key("auto-run-"+run.Key)).FillWidth().MinHeight(44).Padding(6, 8).Gap(8).
				AlignItems(ui.Center).Background(k.field).Radius(6).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, nonEmpty(run.Strategy, run.Symbol, run.Interval)).FontSize(12.5).SingleLine()
					ink := t.TextMuted
					if run.On {
						ink = k.up
					}
					ui.Text(c, lang.F("%s · %s · %s", a.autoRunStatus(run),
						lang.F("%d 笔", run.Orders), runTimeText(run.LastAt))).FontSize(10.5).TextColor(ink).SingleLine()
				})
				if run.On {
					if ui.Button(c.Key("auto-run-stop-"+run.Key), lang.T("停止")).Clicked() {
						a.afterBuild(func() { a.stopRun(run) })
					}
				} else {
					if ui.PrimaryButton(c.Key("auto-run-start-"+run.Key), lang.T("启动")).Clicked() {
						a.afterBuild(func() { a.startRun(run) })
					}
				}
			})
		}

		// --- Add a strategy from any chart ---
		ui.Text(c, lang.T("添加策略：可为任意图表的策略启动一个独立运行，共用这一个实盘账户。")).
			FontSize(11.5).TextColor(t.TextMuted).Padding(4, 0, 0, 0)
		candidates := a.autoCandidates()
		if len(candidates) == 0 {
			ui.Text(c, lang.T("各图表都没有可运行的策略。先在图表上添加策略脚本。")).
				FontSize(11.5).TextColor(t.TextMuted)
		}
		for _, cand := range candidates {
			cand := cand
			ui.Row(c.Key("auto-cand-"+cand.Key)).FillWidth().MinHeight(38).Padding(4, 8).Gap(8).
				AlignItems(ui.Center).Background(k.field).Radius(6).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, nonEmpty(cand.Strategy, cand.Symbol, cand.Interval)).FontSize(12).SingleLine()
					native := ""
					if id, err := a.autoIdentityFor(&cand); err == nil {
						native = id.Symbol
					}
					ui.Text(c, lang.F("交易所品种 %s", native)).FontSize(10.5).TextColor(t.TextMuted).SingleLine()
				})
				if ui.PrimaryButton(c.Key("auto-cand-add-"+cand.Key), lang.T("添加")).Clicked() {
					a.afterBuild(func() { a.addCandidate(cand) })
				}
			})
		}

		// --- Order records ---
		replayDivider(c, k, false)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, lang.T("策略自动交易订单记录")).FontSize(13).FontWeight(600).Grow(1)
			ui.Text(c, lang.F("%d 条", len(a.autoOrders))).FontSize(11.5).TextColor(t.TextMuted)
		})
		ui.Text(c, lang.T("仅记录策略自动镜像的订单，按时间倒序；重启程序后仍保留。")).
			FontSize(11.5).TextColor(t.TextMuted)
		if len(a.autoOrders) == 0 {
			ui.Text(c, lang.T("暂无自动交易订单。")).FontSize(12).TextColor(t.TextMuted).Padding(6, 0, 4, 0)
		}
		for i, o := range a.autoOrders {
			if i >= 100 {
				break
			}
			o := o
			ui.Column(c.Key("auto-order-"+strconv.Itoa(i))).FillWidth().Padding(5, 2).Gap(2).Children(func() {
				ink := t.TextMuted
				if strings.Contains(o.Action, lang.T("买入")) {
					ink = k.up
				} else if strings.Contains(o.Action, lang.T("平仓")) || strings.Contains(o.Action, lang.T("卖出")) {
					ink = k.down
				}
				status := ""
				if o.Status != "" {
					status = " · " + o.Status
				}
				ui.Text(c, lang.F("%s · %s · %s %s %s", o.Time, o.Strategy, o.Action, o.Symbol, o.Signal)).
					FontSize(11.5).TextColor(ink).SingleLine()
				ui.Text(c, lang.F("数量 %s · 价格 %s · %s%s", fmtFloat(o.Amount), fmtFloat(o.Price), o.Account, status)).
					FontSize(10.5).TextColor(t.TextMuted).SingleLine()
			})
		}
	})
}

// allAutoRuns returns every run known this session, primary first, then the
// additional ones. The primary may share a key with a stored extra run; the
// extra is skipped then.
func (a *application) allAutoRuns() []*autoTradeRuntime {
	out := []*autoTradeRuntime{}
	if a.autoTrade.Key != "" || a.autoTrade.Strategy != "" || a.autoTrade.On {
		out = append(out, &a.autoTrade)
	}
	for i := range a.autoRuns {
		r := &a.autoRuns[i]
		if r.Key == a.autoTrade.Key && a.autoTrade.Key != "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// startRun / stopRun toggle a run without touching the shared settings. A run
// on a strategy other than the selected one cannot use autoStrategy() for its
// result, but runSignals finds it on its own chart cell.
func (a *application) startRun(run *autoTradeRuntime) {
	if run.Key == a.autoTrade.Key && a.autoTrade.Key != "" {
		a.armAutoTrade()
		return
	}
	if a.armRun(run) {
		a.notify(lang.F("策略自动交易已启动：%s", nonEmpty(run.Strategy, run.Symbol)), "")
	}
}

// addCandidate registers and arms a run found on any chart. The run is stored
// by value, so arm the stored copy and keep its state in the registry.
func (a *application) addCandidate(cand autoTradeRuntime) {
	a.registerRun(&cand)
	stored := a.findAutoRun(cand.Key)
	if stored == nil {
		return
	}
	a.startRun(stored)
}

func (a *application) stopRun(run *autoTradeRuntime) {
	if run == &a.autoTrade || (run.Key == a.autoTrade.Key && a.autoTrade.Key != "") {
		a.autoTrade.On = false
		a.autoTrade.Queue = nil
		a.autoTrade.LastMessage = lang.T("已停止")
	} else {
		run.On = false
		run.Queue = nil
		run.LastMessage = lang.T("已停止")
	}
	a.notify(lang.T("策略自动交易已停止"), "")
}

// fmtFloat renders a log number compactly for display.
func fmtFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
