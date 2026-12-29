package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The replay and the time in sight, for an agent to set up and walk through
// an example: open the replay at a moment, step it on, look at another
// chart, and leave it.

const (
	// apiReplayWait is how long a call waits for the bars it needs to come,
	// inside the server's own limit on a response.
	apiReplayWait  = 15 * time.Second
	apiReplaySteps = 300 // the most a call steps
)

// apiMoment is a time as a tool takes it: Unix ms, or a date with or without
// a time, in Timezone or else the chart's.
type apiMoment struct {
	Time     json.RawMessage `json:"time"`
	Timezone string          `json:"timezone"`
}

func (m apiMoment) given() bool { return len(m.Time) > 0 && string(m.Time) != "null" }

func (m apiMoment) unixMs(chart *time.Location) (int64, error) {
	s := strings.Trim(string(m.Time), `" `)
	if !m.given() || s == "" {
		return 0, errors.New("time is required")
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil && len(s) > 8 { // not 20060102
		return ms, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UnixMilli(), nil
	}
	loc := chart
	if m.Timezone != "" {
		var err error
		if loc, err = time.LoadLocation(m.Timezone); err != nil {
			return 0, fmt.Errorf("unknown timezone %q: use an IANA name such as America/New_York", m.Timezone)
		}
	}
	s = strings.Join(strings.Fields(strings.Replace(s, "T", " ", 1)), " ")
	for _, l := range gotoLayouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t.UnixMilli(), nil
		}
	}
	return 0, errors.New("time must be Unix ms, RFC 3339, or like 2026-12-02 09:30 or 2026-12-02")
}

// apiReplayChart is a chart of the layout in a replay's state: its newest
// bar shown, and whether it shows one.
type apiReplayChart struct {
	ID       int     `json:"id"`
	Symbol   string  `json:"symbol"`
	Interval string  `json:"interval"`
	Active   bool    `json:"active"`
	Role     string  `json:"role"` // lead, following or live
	Loading  bool    `json:"loading"`
	BarOpen  int64   `json:"barOpen,omitempty"`
	BarTime  string  `json:"barTime,omitempty"`
	Close    float64 `json:"close,omitempty"`
}

// apiReplayState is the replay as every one of its tools answers.
type apiReplayState struct {
	Active    bool             `json:"active"`
	Loading   bool             `json:"loading"` // its bars are still on their way
	Playing   bool             `json:"playing"`
	Until     int64            `json:"until,omitempty"` // when the newest bar shown closed, Unix ms
	UntilTime string           `json:"untilTime,omitempty"`
	Stepped   int              `json:"stepped"`
	AtEnd     bool             `json:"atEnd"`
	Positions int              `json:"paperPositions"`
	Trades    int              `json:"paperTrades"`
	Charts    []apiReplayChart `json:"charts"`
}

// replayLead is the chart whose replay the active one is in, else the first
// of the layout's with one, nil for none.
func (a *application) replayLead() *cell {
	act := a.activeCell()
	if act.replay.active {
		return cmp.Or(act.replay.lead, act)
	}
	for _, c := range a.cells[:a.shownCells()] {
		if c.replay.active && c.replay.lead == nil {
			return c
		}
	}
	return nil
}

// apiTime is ms on the chart's clock, with its offset then.
func (a *application) apiTime(ms int64) string {
	return time.UnixMilli(ms).In(a.set.Chart.loc()).Format(time.RFC3339)
}

// apiReplayNow is the replay as it is, on the main thread.
func (a *application) apiReplayNow() apiReplayState {
	out := apiReplayState{Charts: []apiReplayChart{}}
	lead := a.replayLead()
	for i, c := range a.cells[:a.shownCells()] {
		r := &c.replay
		chart := apiReplayChart{ID: i + 1, Symbol: c.symbol, Interval: c.interval, Active: i == a.active, Role: "live", Loading: c.loading || r.restoring()}
		switch {
		case r.active && r.lead == nil:
			chart.Role = "lead"
		case r.active:
			chart.Role = "following"
		}
		if n := len(c.bars); n > 0 {
			chart.BarOpen, chart.BarTime, chart.Close = c.bars[n-1].T, a.apiTime(c.bars[n-1].T), c.bars[n-1].C
		}
		out.Loading = out.Loading || lead != nil && chart.Loading
		out.Charts = append(out.Charts, chart)
	}
	if lead == nil {
		return out
	}
	r := &lead.replay
	out.Active, out.Playing, out.Positions, out.Trades = true, r.playing, len(r.sim.Positions), len(r.sim.Trades)
	out.Loading = out.Loading || r.stepping
	if !r.restoring() {
		out.AtEnd = r.atEnd()
		a.on(lead, func() { out.Until = a.replayMoment().at })
		out.UntilTime = a.apiTime(out.Until)
	}
	return out
}

// apiReplaySettled waits for the replay's bars to have come, and answers it
// as it is then, still loading if they take too long.
func (a *application) apiReplaySettled(ctx context.Context, stepped int) (apiReplayState, error) {
	for end := time.Now().Add(apiReplayWait); ; {
		var out apiReplayState
		if err := a.callMain(ctx, func() { out = a.apiReplayNow() }); err != nil {
			return out, err
		}
		out.Stepped = stepped
		if !out.Loading || time.Now().After(end) {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// onMainErr is callMain for fn that can fail.
func (a *application) onMainErr(ctx context.Context, fn func() error) error {
	var fail error
	if err := a.callMain(ctx, func() { fail = fn() }); err != nil {
		return err
	}
	return fail
}

// agentChart is chart id of the layout's, 1 the first, 0 the active one.
func (a *application) agentChart(id int) (*cell, error) {
	if id < 0 || id > a.shownCells() {
		return nil, fmt.Errorf("chartId must be 0 (active) or 1..%d in the current layout", a.shownCells())
	}
	if id == 0 {
		return a.activeCell(), nil
	}
	return a.cells[id-1], nil
}

// replayFrom starts a replay on the chart with the bars closed by at, older
// ones asked for as switching timeframes in a replay does.
func (a *application) replayFrom(at int64) {
	a.clearRuler()
	a.creating = nil
	a.replay = replayState{
		active: true, full: a.bars,
		sim:     newPaperAccount(a.set.Paper.Acct.Initial, a.set.Paper.Acct.Leverage),
		pending: &replayPending{at: at, step: a.interval, other: true},
	}
	a.restoreReplay()
	a.syncReplays()
	a.cell.repaintData()
	a.publishUI()
}

// agentHandsOff is why an agent is not to change what the user's hands are on,
// nil for nothing: a dialog, which keeps the pointer off the charts and may
// be of one of them, or the live trading bar, open on the active chart, taken
// to sym's market or, for "", into a replay, where it has no orders.
func (a *application) agentHandsOff(sym string) error {
	switch {
	case a.modalOpen():
		return errors.New("a dialog is open in OpenBar: ask the user to close it, then try again")
	case a.realTrade.On && sym != a.activeCell().symbol:
		return errors.New("the user's live trading bar is open on " + a.activeCell().symbol + ": ask them to close it, or to do this themselves")
	}
	return nil
}

var errPaperTrades = errors.New("the replay running has the user's paper trades, which this would discard: ask them first, then pass discardTrades true")

func (a *application) apiReplayStart(ctx context.Context, m apiMoment, chartID int, discard bool) (apiReplayState, error) {
	from := ""
	err := a.onMainErr(ctx, func() error {
		at, err := m.unixMs(a.set.Chart.loc())
		if err != nil {
			return err
		}
		c, err := a.agentChart(chartID)
		if err != nil {
			return err
		}
		if err := a.agentHandsOff(""); err != nil {
			return err
		}
		from = a.apiTime(at)
		for _, o := range a.cells[:a.shownCells()] {
			if r := &o.replay; r.active && r.lead == nil && (o == c || o == c.replay.lead || !a.set.Sync.OwnReplay) {
				if r.sim.lockedAt() != 0 && !discard {
					return errPaperTrades
				}
			}
		}
		live := c.live()
		switch {
		case c.loading || len(live) < 2:
			return errors.New("the chart has no bars yet: try again once it has loaded")
		case at > live[len(live)-1].T:
			return fmt.Errorf("%s is not before the market's newest bar", a.apiTime(at))
		}
		for _, o := range a.cells[:a.shownCells()] {
			if r := &o.replay; r.active && r.lead == nil && (o == c || o == c.replay.lead || !a.set.Sync.OwnReplay) {
				a.on(o, a.exitReplay)
			}
		}
		a.on(c, func() { a.replayFrom(at) })
		return nil
	})
	if err != nil {
		return apiReplayState{}, err
	}
	out, err := a.apiReplaySettled(ctx, 0)
	if err == nil && !out.Active {
		err = fmt.Errorf("this market has no bars back to %s at this interval: try a longer one", from)
	}
	return out, err
}

func (a *application) apiReplayStep(ctx context.Context, bars int, to apiMoment) (apiReplayState, error) {
	stepped := 0
	err := a.onMainErr(ctx, func() error {
		lead := a.replayLead()
		if lead == nil {
			return errors.New("no replay is running: start one with replay_start")
		}
		r := &lead.replay
		if r.restoring() || r.stepping {
			return errors.New("the replay's bars are still loading: try again")
		}
		until, by, n := int64(0), 1, bars
		if to.given() {
			var err error
			if until, err = to.unixMs(a.set.Chart.loc()); err != nil {
				return err
			}
			n = apiReplaySteps
		} else if n = cmp.Or(n, 1); n < 0 {
			by, n = -1, -n
		}
		if n > apiReplaySteps {
			return fmt.Errorf("at most %d bars a call", apiReplaySteps)
		}
		r.playing = false
		a.on(lead, func() {
			for range n {
				if at, ok := a.nextStep(); until != 0 && ok && at > until || !a.replayStep(by) {
					break
				}
				stepped += by
			}
		})
		return nil
	})
	if err != nil {
		return apiReplayState{}, err
	}
	return a.apiReplaySettled(ctx, stepped)
}

func (a *application) apiReplayStop(ctx context.Context, discard bool) (apiReplayState, error) {
	err := a.onMainErr(ctx, func() error {
		lead := a.replayLead()
		if lead == nil {
			return nil
		}
		if lead.replay.sim.lockedAt() != 0 && !discard {
			return errPaperTrades
		}
		a.on(lead, a.exitReplay)
		return nil
	})
	if err != nil {
		return apiReplayState{}, err
	}
	return a.apiReplaySettled(ctx, 0)
}

type apiGotoResult struct {
	OK       bool   `json:"ok"`
	Loading  bool   `json:"loading"` // the bars back to it are still on their way
	ChartID  int    `json:"chartId"`
	Symbol   string `json:"symbol"`
	Interval string `json:"interval"`
	Time     int64  `json:"time"`
}

// apiGoto centers a chart on a time, as 转到日期 does.
func (a *application) apiGoto(ctx context.Context, m apiMoment, chartID int) (apiGotoResult, error) {
	var out apiGotoResult
	var c *cell
	err := a.onMainErr(ctx, func() error {
		at, err := m.unixMs(a.set.Chart.loc())
		if err != nil {
			return err
		}
		if c, err = a.agentChart(chartID); err != nil {
			return err
		}
		if chartID == 0 {
			chartID = a.active + 1
		}
		out = apiGotoResult{OK: true, ChartID: chartID, Symbol: c.symbol, Interval: c.interval, Time: at}
		a.on(c, func() {
			a.gotoAt = at
			if len(a.bars) > 0 && !a.loading && a.plotW > 0 {
				a.seekDate()
				a.syncChart()
				a.cell.repaintData()
			}
		})
		a.publishUI()
		return nil
	})
	for end := time.Now().Add(apiReplayWait); err == nil; {
		err = a.onMainErr(ctx, func() error {
			out.Loading = c.gotoAt != 0
			if n := len(c.bars); !out.Loading && (n == 0 || c.bars[0].T > out.Time) {
				return fmt.Errorf("this market has no bars back to %s at this interval: the chart shows its first", a.apiTime(out.Time))
			}
			return nil
		})
		if !out.Loading || time.Now().After(end) {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return out, err
}

func init() {
	moment := map[string]any{"type": []string{"string", "integer"}, "description": "Unix ms, RFC 3339, or a local date such as 2026-12-02 09:30 or 2026-12-02"}
	zone := map[string]any{"type": "string", "description": "IANA timezone of a local date, for example America/New_York; the chart's when omitted"}
	chart := map[string]any{"type": "integer", "minimum": 0, "description": "1-based chart from chart_list; 0 or omitted is the active chart"}
	discard := map[string]any{"type": "boolean", "default": false, "description": "Discard the user's paper trades of the replay running; only after they agreed"}
	mcpTools = append(mcpTools,
		mcpTool{
			Name:        "chart_select",
			Description: "Make a chart of the layout the active one, for the tools that read or change the active chart, such as chart_snapshot, chart_bars and chart_update. Refused while a dialog is open, or while the live trading bar is and the chart is of another market. Returns the charts as chart_list does.",
			Schema:      mcpObject(map[string]any{"chartId": map[string]any{"type": "integer", "minimum": 1, "description": "1-based chart from chart_list"}}, "chartId"),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct{ ChartID int }
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				err := a.onMainErr(ctx, func() error {
					i := req.ChartID - 1
					if i < 0 || i >= a.shownCells() {
						return fmt.Errorf("chartId must be 1..%d in the current layout", a.shownCells())
					}
					if err := a.agentHandsOff(a.cells[i].symbol); err != nil {
						return err
					}
					if a.maxed >= 0 { // the one in sight is the active one
						a.maxed = i
					}
					a.setActive(i)
					a.publishUI()
					return nil
				})
				if err != nil {
					return nil, err
				}
				return a.apiListCharts(ctx)
			},
		},
		mcpTool{
			Name:        "chart_goto",
			Description: "Scroll a chart to a time, centered, loading older bars as needed. Shows what came after it too: use replay_start to hide that. The active chart stays the same. With the layout's Time sync the other charts go along.",
			Schema:      mcpObject(map[string]any{"time": moment, "timezone": zone, "chartId": chart}, "time"),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct {
					apiMoment
					ChartID int
				}
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiGoto(ctx, req.apiMoment, req.ChartID)
			},
		},
		mcpTool{
			Name:        "replay_state",
			Description: "The bar replay: whether one runs, the time it has got to, its paper trades counted, and each chart's newest bar shown.",
			Schema:      mcpObject(map[string]any{}),
			Call: func(ctx context.Context, a *application, _ json.RawMessage) (any, error) {
				var out apiReplayState
				err := a.callMain(ctx, func() { out = a.apiReplayNow() })
				return out, err
			},
		},
		mcpTool{
			Name:        "replay_start",
			Description: "Start the bar replay at a time in the past: charts show only bars that had closed by then, and the layout's other charts follow. Loads older bars as needed; short intervals may not reach far back. With loading true in the answer, wait and ask replay_state. Refused while a dialog or the live trading bar is open. Set symbol and interval with chart_update first.",
			Schema:      mcpObject(map[string]any{"time": moment, "timezone": zone, "chartId": chart, "discardTrades": discard}, "time"),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct {
					apiMoment
					ChartID       int
					DiscardTrades bool
				}
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiReplayStart(ctx, req.apiMoment, req.ChartID, req.DiscardTrades)
			},
		},
		mcpTool{
			Name:        "replay_step",
			Description: "Step the replay by bars, back when negative, or on to the last bar closed by a time, at most 300 bars a call. The user's open paper trades trade through the bars stepped, and it does not step back past the newest. Pauses playback. stepped says how many bars it moved.",
			Schema: mcpObject(map[string]any{
				"bars": map[string]any{"type": "integer", "minimum": -apiReplaySteps, "maximum": apiReplaySteps, "default": 1},
				"time": moment, "timezone": zone,
			}),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct {
					apiMoment
					Bars int
				}
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiReplayStep(ctx, req.Bars, req.apiMoment)
			},
		},
		mcpTool{
			Name:        "replay_stop",
			Description: "Leave the replay: every chart shows its newest bars again.",
			Schema:      mcpObject(map[string]any{"discardTrades": discard}),
			Call: func(ctx context.Context, a *application, raw json.RawMessage) (any, error) {
				var req struct{ DiscardTrades bool }
				if err := mcpArgs(raw, &req); err != nil {
					return nil, err
				}
				return a.apiReplayStop(ctx, req.DiscardTrades)
			},
		},
	)
}
