package market

import (
	"math"
	"slices"
	"strings"
	"time"
)

// Schedule is the bar-open timeline of a market at one bar size, projecting
// bar indices and timestamps past the loaded bars across lunch breaks,
// overnight closes and weekends. A zero Schedule is continuous (24/7,
// stepping uniformly by interval).
type Schedule struct {
	loc         *time.Location
	week        [7][]slotRun // intraday bar runs by weekday (Sun=0..Sat=6)
	barsPerDay  [7]int
	barsPerWeek int
	daily       bool
	dailyStep   int
	tradingDays [7]bool
	daysPerWeek int
}

// slotRun is evenly spaced bar opens on one weekday:
// first, first+step, ..., first+(count-1)*step, all in [0, 24h).
type slotRun struct {
	first time.Duration
	step  time.Duration
	count int
}

// Active reports whether s models non-24h sessions or weekend closures.
func (s Schedule) Active() bool { return s.barsPerWeek > 0 || s.daily && s.daysPerWeek > 0 }

// ScheduleFor returns the bar-open schedule for symbol at interval. eth enables
// US stock extended hours (4:00–20:00 ET); rth restricts CME futures to regular
// trading hours (9:30–16:15 ET). Returns a zero Schedule for 24/7 markets,
// weekly/monthly intervals, or unrecognized symbols.
func ScheduleFor(symbol, interval string, eth, rth bool) Schedule {
	if IsCryptoCap(symbol) {
		return Schedule{}
	}
	in, ok := InstrumentOf(symbol)
	if !ok {
		in, ok = SpotSession(symbol)
		if !ok {
			return Schedule{}
		}
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return Schedule{}
	}
	switch iv.Unit {
	case 'w', 'M':
		return Schedule{}
	case 'd':
		return dailySchedule(in, iv.N)
	}
	return intradaySchedule(in, interval, iv, eth, rth)
}

var (
	weekdaysMonFri = [7]bool{false, true, true, true, true, true, false}
	weekdaysSunThu = [7]bool{true, true, true, true, true, false, false}
)

// opensTheEveBefore is whether in's day opens at 18:00 in New York the evening
// before, Monday's on Sunday, as the CME's futures and the CFDs on them do.
// China's futures, whose Monday opens on Friday's evening, are not among them.
func (in Instrument) opensTheEveBefore() bool {
	return in.Future && !IsCnFuture(in.ID) || in.Spot > 0 && in.Opens+in.Spot > 24*time.Hour
}

func dailySchedule(in Instrument, n int) Schedule {
	if in.Loc == moscow {
		// MOEX trades every day including weekends.
		return Schedule{}
	}
	td := weekdaysMonFri
	// A bar is dated by its open: the CME's Monday opens on Sunday's evening.
	if IsTadawul(in.ID) || IsDSE(in.ID) || in.opensTheEveBefore() {
		td = weekdaysSunThu
	}
	return Schedule{
		loc:         in.clock(),
		daily:       true,
		dailyStep:   max(n, 1),
		tradingDays: td,
		daysPerWeek: 5,
	}
}

func intradaySchedule(in Instrument, interval string, iv Interval, eth, rth bool) Schedule {
	step := time.Duration(iv.Ms()) * time.Millisecond
	if step <= 0 {
		return Schedule{}
	}
	loc := in.clock()
	var week [7][]slotRun

	switch {
	case IsEastmoney(in.ID):
		runs := eastDayRuns(in, interval, step)
		assignWeek(&week, weekdaysMonFri, runs)

	case IsCnFuture(in.ID):
		assignCnFuture(&week, in, step)

	case in.Spot > 0:
		if in.opensTheEveBefore() {
			addOvernightSessions(&week, weekdaysSunThu, in.Opens, in.Spot, step)
		} else {
			assignSessions(&week, weekdaysMonFri, []session{{in.Opens, in.Opens + in.Spot}}, step)
		}

	case in.FX:
		assignSessions(&week, weekdaysMonFri, []session{{0, 24 * time.Hour}}, step)

	case in.Future: // CME futures
		if rth {
			assignSessions(&week, weekdaysMonFri, []session{{hm(9, 30), hm(16, 15)}}, step)
		} else {
			addOvernightSessions(&week, weekdaysSunThu, hm(18, 0), 23*time.Hour, step)
		}

	case IsUSStock(in.ID):
		if eth {
			assignSessions(&week, weekdaysMonFri, []session{{hm(4, 0), hm(20, 0)}}, step)
		} else {
			assignSessions(&week, weekdaysMonFri, []session{{hm(9, 30), hm(16, 0)}}, step)
		}

	case in.ID == "CBOE:VIX":
		assignSessions(&week, weekdaysMonFri, []session{{hm(3, 0), hm(16, 15)}}, step)

	case in.ID == "TVC:DXY":
		addOvernightSessions(&week, weekdaysSunThu, hm(18, 0), 23*time.Hour, step)

	case in.Loc == karachi:
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			week[wd] = sessionsToRuns(psxSessions(wd), step)
		}

	case in.Loc == moscow:
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			week[wd] = sessionsToRuns(moexSessions(wd), step)
		}

	case IsTadawul(in.ID) || IsDSE(in.ID):
		assignSessions(&week, weekdaysSunThu, []session{{in.Opens, in.Closes}}, step)

	case in.Closes > 0:
		assignSessions(&week, weekdaysMonFri, []session{{in.Opens, in.Closes}}, step)

	case len(in.sessions()) > 0:
		assignSessions(&week, weekdaysMonFri, in.sessions(), step)

	case in.Loc == seoul:
		assignSessions(&week, weekdaysMonFri, []session{{hm(9, 0), hm(15, 30)}}, step)

	case in.Loc == saoPaulo:
		assignSessions(&week, weekdaysMonFri, []session{{hm(10, 0), hm(17, 0)}}, step)

	case in.Loc == london:
		assignSessions(&week, weekdaysMonFri, []session{{hm(8, 0), hm(16, 30)}}, step)

	default:
		// US indices (TVC:SPX, TVC:IXIC, TVC:DJI) and any New York regular-hours instrument.
		if in.Loc == nil || in.Loc == newYork {
			assignSessions(&week, weekdaysMonFri, []session{{hm(9, 30), hm(16, 0)}}, step)
		} else {
			return Schedule{}
		}
	}

	return finishIntraday(loc, week)
}

func eastDayRuns(in Instrument, interval string, step time.Duration) []slotRun {
	if p, ok := eastPlanOf(interval); ok && p.grouped() && p.step >= time.Hour {
		return timesToRuns(in.starts(p.step, p.n))
	}
	return sessionsToRuns(in.sessions(), step)
}

func assignCnFuture(week *[7][]slotRun, in Instrument, step time.Duration) {
	if strings.HasPrefix(in.ID, "CFFEX:") {
		closes := hm(15, 0)
		if strings.HasPrefix(in.Code, "T") {
			closes = hm(15, 15)
		}
		assignSessions(week, weekdaysMonFri, []session{{hm(9, 30), hm(11, 30)}, {hm(13, 0), closes}}, step)
		return
	}
	day := []session{{hm(9, 0), hm(10, 15)}, {hm(10, 30), hm(11, 30)}, {hm(13, 30), hm(15, 0)}}
	assignSessions(week, weekdaysMonFri, day, step)
	if in.Night > hm(21, 0) {
		addOvernightSessions(week, weekdaysMonFri, hm(21, 0), in.Night-hm(21, 0), step)
	}
}

func assignWeek(week *[7][]slotRun, days [7]bool, runs []slotRun) {
	for wd, on := range days {
		if on {
			week[wd] = append(week[wd], runs...)
		}
	}
}

func assignSessions(week *[7][]slotRun, days [7]bool, sess []session, step time.Duration) {
	assignWeek(week, days, sessionsToRuns(sess, step))
}

func sessionsToRuns(sess []session, step time.Duration) []slotRun {
	if len(sess) == 0 || step <= 0 {
		return nil
	}
	out := make([]slotRun, 0, len(sess))
	for _, s := range sess {
		if s.close <= s.open {
			continue
		}
		n := int((s.close - s.open + step - 1) / step)
		if n > 0 {
			out = append(out, slotRun{first: s.open, step: step, count: n})
		}
	}
	return out
}

func timesToRuns(times []time.Duration) []slotRun {
	if len(times) == 0 {
		return nil
	}
	out := make([]slotRun, 0, len(times))
	for _, t := range times {
		if n := len(out); n > 0 {
			r := &out[n-1]
			if r.count == 1 {
				r.step, r.count = t-r.first, 2
				continue
			}
			if t == r.first+time.Duration(r.count)*r.step {
				r.count++
				continue
			}
		}
		out = append(out, slotRun{first: t, step: time.Hour, count: 1})
	}
	return out
}

// addOvernightSessions adds a session starting at open (in [0, 24h)) and
// lasting dur (which may cross midnight into the next weekday) for each
// weekday enabled in startDays.
func addOvernightSessions(week *[7][]slotRun, startDays [7]bool, open, dur, step time.Duration) {
	if dur <= 0 || step <= 0 {
		return
	}
	total := int((dur + step - 1) / step)
	if total <= 0 {
		return
	}
	sameDayMax := 24*time.Hour - open
	n1 := min(total, int((sameDayMax+step-1)/step))
	n2 := total - n1
	firstNext := open + time.Duration(n1)*step - 24*time.Hour
	for wd, on := range startDays {
		if !on {
			continue
		}
		if n1 > 0 {
			week[wd] = append(week[wd], slotRun{first: open, step: step, count: n1})
		}
		if n2 > 0 {
			nextWD := (wd + 1) % 7
			week[nextWD] = append(week[nextWD], slotRun{first: firstNext, step: step, count: n2})
		}
	}
}

func finishIntraday(loc *time.Location, week [7][]slotRun) Schedule {
	s := Schedule{loc: loc, week: week}
	for wd := range 7 {
		if len(s.week[wd]) > 1 {
			slices.SortFunc(s.week[wd], func(a, b slotRun) int {
				switch {
				case a.first < b.first:
					return -1
				case a.first > b.first:
					return 1
				default:
					return 0
				}
			})
		}
		total := 0
		for _, r := range s.week[wd] {
			total += r.count
		}
		s.barsPerDay[wd] = total
		s.barsPerWeek += total
	}
	if s.barsPerWeek == 0 {
		return Schedule{}
	}
	return s
}

// maxStepBars bounds schedule projection so degenerate zoom/pan values never
// overflow Unix milliseconds.
const maxStepBars = 1e8

// Step advances base (Unix ms) by delta bars (positive into the future,
// negative into the past, fractional between adjacent bar opens). For a zero
// Schedule it steps linearly by ivMs.
func (s Schedule) Step(base int64, delta float64, ivMs int64) int64 {
	if !s.Active() || ivMs <= 0 || math.IsNaN(delta) || math.IsInf(delta, 0) || math.Abs(delta) > maxStepBars {
		return base + int64(math.Round(delta*float64(ivMs)))
	}
	if delta == 0 {
		return base
	}
	if s.daily {
		return s.stepDaily(base, delta)
	}
	return s.stepIntraday(base, delta)
}

// Offset returns the signed fractional bar count from base to t (exact inverse
// of Step). For a zero Schedule it returns (t-base)/ivMs.
func (s Schedule) Offset(base, t, ivMs int64) float64 {
	if !s.Active() || ivMs <= 0 {
		return float64(t-base) / float64(ivMs)
	}
	if t == base {
		return 0
	}
	if s.daily {
		return s.offsetDaily(base, t)
	}
	return s.offsetIntraday(base, t)
}

func civilDay(y int, m time.Month, d int) int64 {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func weekdayOf(day int64) int {
	// 1970-01-01 (day 0) was Thursday (4).
	return int(((day+4)%7 + 7) % 7)
}

// --- Daily schedules ---

func (s Schedule) dayTime(day int64, h, m, sec, nsec int) int64 {
	// Split day into year/month/day via UTC to avoid int overflow in time.Date's day param.
	u := time.Unix(day*86400, 0).UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), h, m, sec, nsec, s.loc).UnixMilli()
}

func (s Schedule) addTradingDays(day, k int64) int64 {
	dpw := int64(s.daysPerWeek)
	if k > 0 {
		weeks := (k - 1) / dpw
		day += weeks * 7
		rem := k - weeks*dpw
		for rem > 0 {
			day++
			if s.tradingDays[weekdayOf(day)] {
				rem--
			}
		}
		return day
	}
	m := -k
	weeks := (m - 1) / dpw
	day -= weeks * 7
	rem := m - weeks*dpw
	for rem > 0 {
		day--
		if s.tradingDays[weekdayOf(day)] {
			rem--
		}
	}
	return day
}

// tradingDaysIn counts trading days in [d1, d2) for d2 >= d1.
func (s Schedule) tradingDaysIn(d1, d2 int64) int64 {
	if d2 <= d1 {
		return 0
	}
	diff := d2 - d1
	weeks, rem := diff/7, diff%7
	n := weeks * int64(s.daysPerWeek)
	wd := weekdayOf(d1)
	for range rem {
		if s.tradingDays[wd] {
			n++
		}
		wd = (wd + 1) % 7
	}
	return n
}

func (s Schedule) stepDaily(base int64, delta float64) int64 {
	bt := time.UnixMilli(base).In(s.loc)
	baseDay := civilDay(bt.Year(), bt.Month(), bt.Day())
	h, m, sec, nsec := bt.Hour(), bt.Minute(), bt.Second(), bt.Nanosecond()
	step := int64(s.dailyStep)

	dayAt := func(k int64) int64 {
		if k == 0 {
			return base
		}
		return s.dayTime(s.addTradingDays(baseDay, k*step), h, m, sec, nsec)
	}

	if delta > 0 {
		k := int64(math.Floor(delta))
		frac := delta - float64(k)
		a := dayAt(k)
		if frac == 0 {
			return a
		}
		b := dayAt(k + 1)
		return a + int64(math.Round(frac*float64(b-a)))
	}
	k := int64(math.Ceil(delta)) // <= 0
	frac := float64(k) - delta   // in [0, 1)
	b := dayAt(k)
	if frac == 0 {
		return b
	}
	a := dayAt(k - 1)
	return b - int64(math.Round(frac*float64(b-a)))
}

func (s Schedule) offsetDaily(base, t int64) float64 {
	bt := time.UnixMilli(base).In(s.loc)
	baseDay := civilDay(bt.Year(), bt.Month(), bt.Day())
	h, m, sec, nsec := bt.Hour(), bt.Minute(), bt.Second(), bt.Nanosecond()
	step := int64(s.dailyStep)

	dayAt := func(k int64) int64 {
		if k == 0 {
			return base
		}
		return s.dayTime(s.addTradingDays(baseDay, k*step), h, m, sec, nsec)
	}

	tt := time.UnixMilli(t).In(s.loc)
	tDay := civilDay(tt.Year(), tt.Month(), tt.Day())

	if t > base {
		td := s.tradingDaysIn(baseDay+1, tDay+1)
		if td > 0 && s.tradingDays[weekdayOf(tDay)] && s.dayTime(tDay, h, m, sec, nsec) > t {
			td--
		}
		k := td / step
		a, b := dayAt(k), dayAt(k+1)
		for t < a && k > 0 {
			k--
			b, a = a, dayAt(k)
		}
		for t >= b {
			k++
			a, b = b, dayAt(k+1)
		}
		return float64(k) + float64(t-a)/float64(b-a)
	}

	// t < base
	td := s.tradingDaysIn(tDay, baseDay)
	if td > 0 && s.tradingDays[weekdayOf(tDay)] && s.dayTime(tDay, h, m, sec, nsec) < t {
		td--
	}
	k := -td / step // <= 0
	// Find bracketing pair dayAt(k-1) <= t < dayAt(k), with k <= 0.
	b := dayAt(k)
	for t >= b && k < 0 {
		k++
		b = dayAt(k)
	}
	a := dayAt(k - 1)
	for t < a {
		k--
		b, a = a, dayAt(k-1)
	}
	return float64(k-1) + float64(t-a)/float64(b-a)
}

// --- Intraday schedules ---

type slotPos struct {
	day int64
	idx int
}

func (s Schedule) todAt(wd, idx int) time.Duration {
	for _, r := range s.week[wd] {
		if idx < r.count {
			return r.first + time.Duration(idx)*r.step
		}
		idx -= r.count
	}
	return 0
}

// floorIdx returns the largest slot index on wd whose time of day is <= tod,
// or -1 if tod is before the day's first slot (or the day has no slots).
func (s Schedule) floorIdx(wd int, tod time.Duration) int {
	base := 0
	best := -1
	for _, r := range s.week[wd] {
		if tod < r.first {
			return best
		}
		last := r.first + time.Duration(r.count-1)*r.step
		if tod <= last {
			return base + int((tod-r.first)/r.step)
		}
		base += r.count
		best = base - 1
	}
	return best
}

func (s Schedule) slotTime(p slotPos) int64 {
	tod := s.todAt(weekdayOf(p.day), p.idx)
	sec := int(tod / time.Second)
	u := time.Unix(p.day*86400, 0).UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), sec/3600, (sec%3600)/60, sec%60, 0, s.loc).UnixMilli()
}

func (s Schedule) advance(p slotPos, k int64) slotPos {
	if k <= 0 {
		return p
	}
	wd := weekdayOf(p.day)
	if rem := int64(s.barsPerDay[wd] - 1 - p.idx); k <= rem {
		return slotPos{p.day, p.idx + int(k)}
	} else {
		k -= rem + 1
	}
	d := p.day + 1
	bpw := int64(s.barsPerWeek)
	weeks := k / bpw
	d += weeks * 7
	k -= weeks * bpw
	for {
		n := int64(s.barsPerDay[weekdayOf(d)])
		if k < n {
			return slotPos{d, int(k)}
		}
		k -= n
		d++
	}
}

func (s Schedule) retreat(p slotPos, k int64) slotPos {
	if k <= 0 {
		return p
	}
	if k <= int64(p.idx) {
		return slotPos{p.day, p.idx - int(k)}
	}
	k -= int64(p.idx) + 1
	d := p.day - 1
	bpw := int64(s.barsPerWeek)
	weeks := k / bpw
	d -= weeks * 7
	k -= weeks * bpw
	for {
		n := int64(s.barsPerDay[weekdayOf(d)])
		if k < n {
			return slotPos{d, int(n - 1 - k)}
		}
		k -= n
		d--
	}
}

func (s Schedule) diff(a, b slotPos) int64 {
	if b.day < a.day {
		return -s.diff(b, a)
	}
	days := b.day - a.day
	weeks, rem := days/7, days%7
	total := weeks * int64(s.barsPerWeek)
	wd := weekdayOf(a.day)
	for range rem {
		total += int64(s.barsPerDay[wd])
		wd = (wd + 1) % 7
	}
	return total + int64(b.idx-a.idx)
}

func (s Schedule) lastSlotAtOrBefore(t int64) slotPos {
	tm := time.UnixMilli(t).In(s.loc)
	d := civilDay(tm.Year(), tm.Month(), tm.Day())
	tod := time.Duration(tm.Hour())*time.Hour + time.Duration(tm.Minute())*time.Minute +
		time.Duration(tm.Second())*time.Second + time.Duration(tm.Nanosecond())
	var p slotPos
	if idx := s.floorIdx(weekdayOf(d), tod); idx >= 0 {
		p = slotPos{d, idx}
	} else {
		for {
			d--
			if n := s.barsPerDay[weekdayOf(d)]; n > 0 {
				p = slotPos{d, n - 1}
				break
			}
		}
	}
	// Guard against DST fold/gap wall-clock ambiguity.
	for s.slotTime(p) > t {
		p = s.retreat(p, 1)
	}
	for next := s.advance(p, 1); s.slotTime(next) <= t; next = s.advance(p, 1) {
		p = next
	}
	return p
}

func (s Schedule) firstSlotAfter(t int64) slotPos {
	return s.advance(s.lastSlotAtOrBefore(t), 1)
}

func (s Schedule) lastSlotBefore(t int64) slotPos {
	return s.lastSlotAtOrBefore(t - 1)
}

func (s Schedule) stepIntraday(base int64, delta float64) int64 {
	if delta > 0 {
		s1 := s.firstSlotAfter(base)
		if delta < 1 {
			t1 := s.slotTime(s1)
			return base + int64(math.Round(delta*float64(t1-base)))
		}
		k := int64(math.Floor(delta)) // >= 1
		frac := delta - float64(k)
		p := s.advance(s1, k-1)
		a := s.slotTime(p)
		if frac == 0 {
			return a
		}
		b := s.slotTime(s.advance(p, 1))
		return a + int64(math.Round(frac*float64(b-a)))
	}

	// delta < 0
	sNeg1 := s.lastSlotBefore(base)
	if delta > -1 {
		tNeg1 := s.slotTime(sNeg1)
		return tNeg1 + int64(math.Round((1+delta)*float64(base-tNeg1)))
	}
	m := int64(math.Floor(-delta)) // >= 1
	rem := -delta - float64(m)     // in [0, 1)
	p := s.retreat(sNeg1, m-1)
	b := s.slotTime(p)
	if rem == 0 {
		return b
	}
	a := s.slotTime(s.retreat(p, 1))
	return b - int64(math.Round(rem*float64(b-a)))
}

func (s Schedule) offsetIntraday(base, t int64) float64 {
	if t > base {
		s1 := s.firstSlotAfter(base)
		t1 := s.slotTime(s1)
		if t < t1 {
			return float64(t-base) / float64(t1-base)
		}
		u := s.lastSlotAtOrBefore(t)
		tu := s.slotTime(u)
		k := 1 + s.diff(s1, u)
		if t == tu {
			return float64(k)
		}
		tv := s.slotTime(s.advance(u, 1))
		return float64(k) + float64(t-tu)/float64(tv-tu)
	}

	// t < base
	sNeg1 := s.lastSlotBefore(base)
	tNeg1 := s.slotTime(sNeg1)
	if t >= tNeg1 {
		return -float64(base-t) / float64(base-tNeg1)
	}
	u := s.lastSlotAtOrBefore(t)
	tu := s.slotTime(u)
	k := 1 + s.diff(u, sNeg1) // >= 1, representing -k at u
	if t == tu {
		return -float64(k)
	}
	tv := s.slotTime(s.advance(u, 1))
	return -float64(k) + float64(t-tu)/float64(tv-tu)
}
