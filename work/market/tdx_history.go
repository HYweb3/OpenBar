package market

import (
	"context"
	"fmt"
	"slices"
	"time"
)

type tdxPeriod struct {
	step time.Duration
	klt  int
	lot  float64
}

var tdxPeriods = map[uint16]tdxPeriod{
	8: {step: time.Minute},
	0: {step: 5 * time.Minute},
	1: {step: 15 * time.Minute},
	2: {step: 30 * time.Minute},
	3: {step: time.Hour},
	9: {klt: 101, lot: 100},
	5: {klt: 102, lot: 100},
	6: {klt: 103, lot: 100},
}

type tdxPlan struct {
	category uint16
	step     time.Duration
	n        int
}

var tdxPlans = map[string]tdxPlan{
	"1m": {category: 8}, "5m": {category: 0}, "15m": {category: 1},
	"30m": {category: 2}, "1h": {category: 3},
	"1d": {category: 9}, "1w": {category: 5}, "1M": {category: 6},
	"3m":  {category: 8, step: time.Minute, n: 3},
	"2h":  {category: 3, step: time.Hour, n: 2},
	"4h":  {category: 3, step: time.Hour, n: 4},
	"12h": {category: 3, step: time.Hour, n: 12},
}

func tdxPlanOf(interval string) (tdxPlan, bool) {
	if p, ok := tdxPlans[interval]; ok {
		return p, true
	}
	iv, ok := ParseInterval(interval)
	if !ok || !iv.Intraday() || iv.Unit == 's' {
		return tdxPlan{}, false
	}
	step := time.Duration(iv.Ms()) * time.Millisecond
	for _, category := range []uint16{3, 2, 1, 0, 8} {
		if step%tdxPeriods[category].step == 0 {
			return tdxPlan{category: category, step: step, n: 1}, true
		}
	}
	return tdxPlan{}, false
}

var tdxHistoryServers = []string{"110.41.147.114:7709", "124.70.199.56:7709", "180.153.18.170:7709"}

func (e Eastmoney) hasTDX() bool {
	return e.TDX != "" || e.MinuteHistory && e.His == "" && e.Push == ""
}

func (e Eastmoney) tdxPeriodKlines(ctx context.Context, in Instrument, interval string, end int64, limit int) ([]Bar, error) {
	p, ok := tdxPlanOf(interval)
	if !ok {
		return nil, fmt.Errorf("tdx: no %s bars", interval)
	}
	if limit < 0 {
		return nil, fmt.Errorf("tdx invalid limit %d", limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit == 0 {
		return nil, nil
	}
	servers := tdxHistoryServers
	if e.TDX != "" {
		servers = []string{e.TDX}
	}
	var last error
	var best []Bar
	for _, address := range servers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		bars, err := tdxPeriodHistory(ctx, address, in, p, end, limit)
		if err != nil {
			last = err
			continue
		}
		if len(bars) >= limit {
			return bars, nil
		}
		if len(bars) > len(best) {
			best = bars
		}
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	if last != nil {
		return nil, last
	}
	return best, nil
}

func tdxPeriodHistory(ctx context.Context, address string, in Instrument, p tdxPlan, end int64, limit int) ([]Bar, error) {
	c, err := dialTDX(ctx, address)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	rows, before := limit, end
	var starts []time.Duration
	if p.n > 0 {
		starts = in.starts(p.step, p.n)
		per := min(int(p.step*time.Duration(p.n)/tdxPeriods[p.category].step), in.Minutes()/int(tdxPeriods[p.category].step/time.Minute))
		rows = (limit + 1) * max(per, 1)
		if end > 0 {
			day := time.UnixMilli(end).In(in.Loc)
			day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, in.Loc)
			before = day.AddDate(0, 0, 1).Add(starts[0]).UnixMilli() - 1
			for _, start := range starts {
				if at := day.Add(start).UnixMilli(); at > end {
					before = at - 1
					break
				}
			}
		}
	}
	bars, err := c.history(ctx, in, p.category, before, rows)
	if err != nil {
		return nil, err
	}
	if p.n > 0 {
		bars = in.group(bars, starts)
	}
	if end > 0 {
		bars = slices.DeleteFunc(bars, func(b Bar) bool { return b.T > end })
	}
	if in.Index {
		// TDX's index volume is turnover divided by 100, not shares.
		for i := range bars {
			bars[i].V = 0
		}
	} else if lot := tdxPeriods[p.category].lot; lot > 0 {
		// Calendar volumes are lots; intraday volumes already are shares.
		for i := range bars {
			bars[i].V *= lot
		}
	}
	return bars[max(len(bars)-limit, 0):], nil
}
