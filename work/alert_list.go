package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"candle/lang"
	"candle/market"
	"candle/pine"
)

// An alert over a watchlist (#234) is one alert whose conditions are worked
// out on each market of the list by itself, chart open or not. Its List is
// the one by market, listByMarket, or deckPrefix and the name of one of the
// user's own; its Symbol is empty.
const (
	listByMarket = "watch"
	deckPrefix   = "deck:"
)

// moveTarget is the form's target for how far the newest bar is from the
// close before it, in percent: the ROC of one bar.
const moveTarget = "move"

const (
	listAlertEvery = 5 * time.Second
	// listAlertBars is how much history the conditions are worked out on.
	listAlertBars = 500
	// listAlertFetches is how many markets' bars are asked for at once.
	listAlertFetches = 4
	// listAlertWait is how long a market's bars are left before asking again.
	listAlertWait = 50 * time.Second
)

// listAlert is the checking of one alert over its list.
type listAlert struct {
	al   priceAlert // as set, to tell a change by
	kids map[string]*listKid
	ctx  context.Context
	stop context.CancelFunc
}

// listKid is an alert over a list on one of its markets. While busy it is
// its worker's, else the main thread's.
type listKid struct {
	al     priceAlert
	series [1 + maxAlertAnds]*series
	prev   float64
	seen   bool
	bars   []market.Bar
	asked  map[string][]market.Bar // for its scripts' request.security

	busy    bool
	quote   float64 // the market's price when its bars were asked for
	retryAt time.Time
	wait    time.Duration // longer each time no new bar came, as of a feed that is late
}

// listJob is a kid to check: on new bars from feed, or on those it has with
// the newest at price.
type listJob struct {
	w     *listAlert
	kid   *listKid
	kinds [1 + maxAlertAnds]*indKind
	feed  market.Feed
	price float64
	at    int64 // when, Unix ms on the exchange's clock
	env   pine.Env
}

// listHit is a kid that fired at close on the bar opening at barT.
type listHit struct {
	al    priceAlert
	close float64
	barT  int64
	msg   string
}

// asSet is al without what changes as it runs.
func (al priceAlert) asSet() priceAlert {
	al.TriggeredAt, al.LastBarT, al.WebhookErr, al.Met, al.Fired = 0, 0, "", false, ""
	return al
}

// alertListSymbols are the markets of the list named by an alert's List,
// false when the user has deleted it.
func (a *application) alertListSymbols(list string) ([]string, bool) {
	name, own := strings.CutPrefix(list, deckPrefix)
	if !own {
		return deckSymbols(nil, a.set.Watch), true
	}
	i := slices.IndexFunc(a.set.WatchDecks, func(d watchDeck) bool { return d.Name == name })
	if i < 0 {
		return nil, false
	}
	return deckSymbols(&a.set.WatchDecks[i], nil), true
}

// alertListName is the list as its menu names it.
func alertListName(list string) string {
	if name, own := strings.CutPrefix(list, deckPrefix); own {
		return name
	}
	return lang.T("默认自选")
}

// alertScopes are what the form's alert may be on: its market, or a list.
func (a *application) alertScopes() []option {
	out := []option{{"", lang.T("仅这个品种")}, {listByMarket, lang.F("列表：%s", alertListName(listByMarket))}}
	for _, d := range a.set.WatchDecks {
		out = append(out, option{deckPrefix + d.Name, lang.F("列表：%s", d.Name)})
	}
	return out
}

// pickAlertScope puts the form's alert on list, or on its market for "".
func (a *application) pickAlertScope(list string) {
	defer a.publishUI()
	f := &a.af
	was := f.list
	f.list, f.err = list, ""
	if (was == "") == (list == "") {
		return
	}
	f.ands, f.cond = nil, crossingOf(f.cond)
	if list == "" && f.target == moveTarget {
		a.pickAlertTarget("price")
	} else if list != "" && (f.target == "price" || f.target == "liq") {
		a.pickAlertTarget(moveTarget)
	}
}

// formTargets are what the form's alert may watch. A level in one market's
// price says little of a list's, whose moves come first.
func (a *application) formTargets(f *alertForm) []option {
	opts := a.alertTargets(f.symbol)
	if f.list == "" {
		return opts
	}
	opts = slices.DeleteFunc(opts, func(o option) bool { return o.key == "liq" })
	return append([]option{{moveTarget, lang.T("单根 K 线涨跌幅 %")}}, opts...)
}

// movePart is the condition moveTarget names.
func movePart() (alertPart, bool) {
	kind, ok := kindOf("roc")
	if !ok {
		return alertPart{}, false
	}
	params := make([]float64, len(kind.params))
	for i, p := range kind.params {
		params[i] = p.def
	}
	params[0] = 1
	return alertPart{IndKind: kind.key, IndParams: encodeIndParams(params), IndLabel: lang.T("单根 K 线涨跌幅 %")}, true
}

// renameAlertList keeps the alerts over a list the user renames on it.
func (a *application) renameAlertList(from, to string) {
	for i := range a.set.Alerts {
		if al := &a.set.Alerts[i]; al.List == deckPrefix+from {
			al.List = deckPrefix + to
		}
	}
}

// listBarFeed is where the bars of sym's chart at iv come from.
func (a *application) listBarFeed(sym, iv string) market.Feed {
	if a.compareFeed != nil {
		return a.compareFeed(sym)
	}
	return a.barFeedFor(sym, iv)
}

// watchListAlerts checks the alerts over watchlists every few seconds.
func (a *application) watchListAlerts() {
	for range time.Tick(listAlertEvery) {
		a.post(func() { a.checkListAlerts(time.Now()) })
	}
}

// checkListAlerts has what is due of the alerts over watchlists worked out,
// off the main thread and on all its cores.
func (a *application) checkListAlerts(now time.Time) {
	changed := a.expireAlerts(now)
	keep := map[int64]bool{}
	var jobs []listJob
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.List == "" {
			continue
		}
		syms, ok := a.alertListSymbols(al.List)
		if !ok {
			continue
		}
		keep[al.ID] = true
		w := a.listAlerts[al.ID]
		if w == nil || w.al != al.asSet() {
			if w != nil {
				w.stop()
			}
			w = &listAlert{al: al.asSet(), kids: map[string]*listKid{}}
			w.ctx, w.stop = context.WithCancel(context.Background())
			if a.listAlerts == nil {
				a.listAlerts = map[int64]*listAlert{}
			}
			a.listAlerts[al.ID] = w
		}
		due, settled := a.dueKids(w, al, syms, now)
		jobs = append(jobs, due...)
		if settled && !al.Met {
			// Every market has been looked at once: what holds from here on
			// without having stopped, after a restart too, is not news.
			al.Met, changed = true, true
		}
	}
	for id, w := range a.listAlerts {
		if !keep[id] {
			w.stop()
			delete(a.listAlerts, id)
		}
	}
	if changed {
		a.save()
		a.publishUI()
	}
	a.runListJobs(jobs)
}

// dueKids are the markets of w to check now, and whether each has been
// checked or has no bars to be.
func (a *application) dueKids(w *listAlert, al *priceAlert, syms []string, now time.Time) (due []listJob, settled bool) {
	iv, ok := intervalOf(al.Interval)
	if !ok {
		return nil, false
	}
	for sym := range w.kids {
		if !slices.Contains(syms, sym) {
			delete(w.kids, sym)
		}
	}
	fired := strings.Fields(al.Fired)
	settled = len(syms) > 0
	clock := now.UnixMilli() + a.clock
	for _, sym := range syms {
		if slices.Contains(fired, sym) || !a.hasBarsOf(sym, al.Interval) {
			continue
		}
		kid := w.kids[sym]
		if kid == nil {
			kid = &listKid{al: al.asSet()}
			kid.al.Symbol, kid.al.Met = sym, al.Met
			w.kids[sym] = kid
		}
		if kid.busy {
			settled = false
			continue
		}
		settled = settled && !kid.retryAt.IsZero()
		price := a.quotes[sym].Last
		job := listJob{w: w, kid: kid, price: price, at: clock}
		n := len(kid.bars)
		switch {
		case n == 0 || clock >= kid.bars[n-1].T+iv.ms:
			// A new bar has begun, unless the market is closed: its price
			// stands still then, and there is nothing to ask for.
			if now.Before(kid.retryAt) || n > 0 && price > 0 && price == kid.quote {
				continue
			}
			job.feed = a.listBarFeed(sym, al.Interval)
			kid.quote, kid.retryAt = price, now.Add(max(kid.wait, listAlertWait))
		case price <= 0 || price == kid.bars[n-1].C:
			continue
		}
		job.env, _ = a.indEnvFor(sym, iv.ms, false)
		for i, p := range kid.al.parts() {
			if p.IndKind != "" {
				job.kinds[i], _ = kindOf(p.IndKind)
			}
		}
		kid.busy = true
		due = append(due, job)
	}
	return due, settled
}

func (a *application) runListJobs(jobs []listJob) {
	if len(jobs) == 0 {
		return
	}
	ch := make(chan listJob, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	fetches := make(chan struct{}, listAlertFetches)
	for range min(len(jobs), max(runtime.GOMAXPROCS(0), listAlertFetches)) {
		a.spawn(func() {
			for j := range ch {
				if j.w.ctx.Err() != nil {
					continue
				}
				hits := a.runListJob(j, fetches)
				a.post(func() { a.listJobDone(j, hits) })
			}
		})
	}
}

// runListJob checks a kid, off the main thread: at the close of the bar
// before when a new one has begun, and on the newest.
func (a *application) runListJob(j listJob, fetches chan struct{}) (hits []listHit) {
	kid, now := j.kid, time.Now()
	check := func(bars []market.Bar, closed bool) {
		j.env.LastClosed = closed
		fires, msg := kid.fires(j, bars, closed, now)
		if !fires {
			return
		}
		last := bars[len(bars)-1]
		kid.al.TriggeredAt, kid.al.LastBarT = now.UnixMilli(), last.T
		hits = append(hits, listHit{kid.al, last.C, last.T, msg})
	}
	if j.feed == nil {
		tradeBar(&kid.bars[len(kid.bars)-1], j.price)
		j.env.Security = a.listSecurity(j)
		check(kid.bars, false)
		return hits
	}
	fetches <- struct{}{}
	ctx, cancel := context.WithTimeout(j.w.ctx, 15*time.Second)
	got, _ := j.feed.Klines(ctx, kid.al.Symbol, kid.al.Interval, 0, listAlertBars)
	cancel()
	<-fetches
	iv, _ := intervalOf(kid.al.Interval)
	later := min(max(kid.wait, listAlertWait)*2, max(time.Duration(iv.ms)*time.Millisecond, listAlertWait))
	if len(got) == 0 {
		kid.wait = later
		return nil
	}
	n, before := len(got), int64(math.MaxInt64)
	if len(kid.bars) > 0 {
		before = kid.bars[len(kid.bars)-1].T
	}
	if kid.wait = 0; got[n-1].T == before {
		kid.wait = later
	}
	kid.bars, kid.asked = slices.Clone(got), nil
	j.env.Security = a.listSecurity(j)
	if n > 1 && got[n-1].T > before {
		check(kid.bars[:n-1], true)
	}
	// The bars may be a little behind the price, which would have a condition
	// that has held all along come to hold just now.
	if j.price > 0 && j.at < got[n-1].T+iv.ms {
		tradeBar(&kid.bars[n-1], j.price)
	}
	if len(hits) == 0 || !kid.al.Once {
		check(kid.bars, false)
	}
	return hits
}

// tradeBar takes a trade at price into b, the newest bar.
func tradeBar(b *market.Bar, price float64) {
	b.C, b.H, b.L = price, max(b.H, price), min(b.L, price)
}

// fires is whether kid's alert fires at the newest of bars, and the message
// of the first of its scripts, as indicatorsHold and indicatorFires have it
// for a chart's.
func (kid *listKid) fires(j listJob, bars []market.Bar, closed bool, now time.Time) (bool, string) {
	al, last, msg := &kid.al, len(bars)-1, ""
	parts := al.parts()
	eval := func(i int) *series {
		if kid.series[i] == nil {
			kid.series[i] = &series{}
		}
		key := strconv.FormatBool(closed) + fmt.Sprint(j.env.Tick)
		kid.series[i].update(j.kinds[i], decodeIndParams(parts[i].IndParams), parts[i].IndSource, bars, 1, j.env, key, nil)
		return kid.series[i]
	}
	broken := func(i int) bool { return j.kinds[i] == nil || j.kinds[i].broken != "" }
	value := func(i int) float64 {
		switch {
		case parts[i].IndKind == "":
			return bars[last].C
		case broken(i) || parts[i].scripted():
			return math.NaN()
		}
		return eval(i).at(parts[i].IndItem, last)
	}
	holds := func(i int) bool {
		if !parts[i].scripted() {
			return parts[i].holds(value(i))
		}
		if broken(i) {
			return false
		}
		on, said := eval(i).scriptAlert(j.kinds[i], parts[i], last, closed)
		if msg == "" {
			msg = said
		}
		return on
	}
	prev, seen := kid.prev, kid.seen
	kid.prev, kid.seen = value(0), true
	switch {
	case al.multi():
		return al.allHold(seen && al.crossed(prev, kid.prev), holds, now), msg
	case !seen:
		return false, ""
	case parts[0].scripted():
		return holds(0) && al.LastBarT != bars[last].T, msg
	}
	quiet := !al.Once && al.TriggeredAt > 0 && now.Sub(time.UnixMilli(al.TriggeredAt)) < alertCooldown
	return al.crossed(prev, kid.prev) && !quiet, ""
}

// listSecurity is request.security for a kid's scripts: bars asked for once
// until its own are asked for again, where a chart would follow them live.
func (a *application) listSecurity(j listJob) func(sym, tf string) ([]market.Bar, error) {
	return func(sym, tf string) ([]market.Bar, error) {
		iv, ok := pine.IntervalKey(tf)
		if !ok {
			return nil, errors.New(lang.F("认不出周期 %s", tf))
		}
		key := sym + " " + iv
		if bars, ok := j.kid.asked[key]; ok {
			return bars, nil
		}
		feeds := make(chan market.Feed, 1)
		a.post(func() {
			if !a.hasBarsOf(sym, iv) {
				feeds <- nil
				return
			}
			feeds <- a.listBarFeed(sym, iv)
		})
		var feed market.Feed
		select {
		case feed = <-feeds:
		case <-j.w.ctx.Done():
			return nil, j.w.ctx.Err()
		}
		if feed == nil {
			return nil, errors.New(lang.F("%s 没有这个周期的 K 线", sym))
		}
		ctx, cancel := context.WithTimeout(j.w.ctx, 15*time.Second)
		defer cancel()
		bars, err := feed.Klines(ctx, sym, iv, 0, 1000)
		if len(bars) == 0 && err != nil {
			return nil, err
		}
		if j.kid.asked == nil {
			j.kid.asked = map[string][]market.Bar{}
		}
		j.kid.asked[key] = bars
		return bars, nil
	}
}

// listJobDone takes a checked kid back on the main thread and tells of what
// fired, unless its alert has been changed or stopped since.
func (a *application) listJobDone(j listJob, hits []listHit) {
	j.kid.busy = false
	i := slices.IndexFunc(a.set.Alerts, func(al priceAlert) bool { return al.ID == j.w.al.ID })
	if len(hits) == 0 || i < 0 || a.listAlerts[j.w.al.ID] != j.w {
		return
	}
	al := &a.set.Alerts[i]
	if !al.Active || al.asSet() != j.w.al {
		return
	}
	for _, h := range hits {
		al.TriggeredAt = h.al.TriggeredAt
		h.al.List = ""
		a.fireAlert(h.al, h.close, h.barT, h.msg, time.UnixMilli(h.al.TriggeredAt))
	}
	if al.Once {
		sym := j.kid.al.Symbol
		al.Fired = strings.TrimSpace(al.Fired + " " + sym)
		delete(j.w.kids, sym)
		syms, _ := a.alertListSymbols(al.List)
		fired := strings.Fields(al.Fired)
		al.Active = slices.ContainsFunc(syms, func(s string) bool { return !slices.Contains(fired, s) })
	}
	a.save()
	a.publishUI()
}
