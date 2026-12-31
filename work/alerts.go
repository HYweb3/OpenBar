package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/lang"
	"candle/market"
	"candle/pine"
)

// A priceAlert watches a market's price cross Price, or an indicator's
// plot or alertcondition fire on its chart. Once, it stops watching when it
// fires; otherwise it fires again on the next crossing a minute or more
// later (or on the next bar for an indicator condition). Note is its
// message, TradingView's {{placeholders}} filled in as it fires; it tells
// on the chart and the desktop unless NoToast or NoDesktop, and POSTs the
// message to Webhook when set. It stops watching at ExpiresAt, Unix ms,
// when set.
//
// With And it fires only when those conditions hold too: allHold has when.
// With Drawing, a line's ID on Symbol's charts, its level is where that line
// is, not Price: alert_line.go. With List it is on each market of a
// watchlist, and Symbol is empty: alert_list.go.
type priceAlert struct {
	ID          int64   `json:"id"`
	Symbol      string  `json:"symbol"`
	Interval    string  `json:"interval,omitempty"`
	Price       float64 `json:"price"`
	Cond        string  `json:"cond"` // "cross", "up", "down", "liq", "cond", "call"; with And "above", "below" too
	Drawing     int64   `json:"drawing,omitempty"`
	List        string  `json:"list,omitempty"`
	Fired       string  `json:"fired,omitempty"` // the list's markets a once-only alert has fired on
	IndKind     string  `json:"indKind,omitempty"`
	IndParams   string  `json:"indParams,omitempty"`
	IndTimes    string  `json:"indTimes,omitempty"` // as IndParams, the times set
	IndSource   string  `json:"indSource,omitempty"`
	IndItem     int     `json:"indItem,omitempty"`
	IndLabel    string  `json:"indLabel,omitempty"`
	Note        string  `json:"note,omitempty"`
	NoToast     bool    `json:"noToast,omitempty"`
	NoDesktop   bool    `json:"noDesktop,omitempty"`
	NoSound     bool    `json:"noSound,omitempty"`
	Mail        bool    `json:"mail,omitempty"`
	Webhook     string  `json:"webhook,omitempty"`
	WebhookErr  string  `json:"webhookErr,omitempty"` // why the last POST failed
	ExpiresAt   int64   `json:"expiresAt,omitempty"`
	Once        bool    `json:"once"`
	Active      bool    `json:"active"`
	TriggeredAt int64   `json:"triggeredAt,omitempty"` // Unix ms, the last time it fired
	LastBarT    int64   `json:"lastBarT,omitempty"`

	And alertAnds `json:"and,omitzero"`
	Met bool      `json:"met,omitempty"` // its conditions, lasting ones, held when last checked
}

func (al priceAlert) expired(now time.Time) bool {
	return al.ExpiresAt > 0 && now.UnixMilli() >= al.ExpiresAt
}

func encodeIndParams(ps []float64) string {
	if len(ps) == 0 {
		return ""
	}
	parts := make([]string, len(ps))
	for i, v := range ps {
		parts[i] = strconv.FormatFloat(v, 'g', -1, 64)
	}
	return strings.Join(parts, ",")
}

func decodeIndParams(s string) []float64 {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

var alertConds = []option{{"cross", "穿过"}, {"up", "上穿"}, {"down", "下穿"}, {"liq", "大额爆仓 ≥"}}

// alertCooldown keeps an alert that fires every time from firing again
// while the price hovers about its level.
const alertCooldown = time.Minute

func (al priceAlert) valid() bool {
	if al.Symbol == "" && (al.List == "" || al.Interval == "") {
		return false
	}
	if al.multi() {
		first := al.parts()[0]
		if first.Cond == "liq" || slices.ContainsFunc(al.And.list(), func(p alertPart) bool { return !p.valid() }) {
			return false
		}
		if first.valid() {
			return true
		}
	}
	if al.Drawing != 0 {
		return al.IndKind == "" && isAlertCrossing(al.Cond)
	}
	if al.IndKind != "" {
		if al.Cond == "cond" || al.Cond == "call" {
			return true
		}
		return !math.IsNaN(al.Price) && !math.IsInf(al.Price, 0) &&
			slices.ContainsFunc(alertConds, func(o option) bool { return o.key == al.Cond })
	}
	return al.Price > 0 && !math.IsInf(al.Price, 0) &&
		slices.ContainsFunc(alertConds, func(o option) bool { return o.key == al.Cond })
}

// crossed is whether the price moving from prev to cur goes through al's
// level the way al watches for.
func (al priceAlert) crossed(prev, cur float64) bool {
	up := prev < al.Price && cur >= al.Price
	down := prev > al.Price && cur <= al.Price
	switch al.Cond {
	case "up":
		return up
	case "down":
		return down
	}
	return up || down
}

func maxAlertID(as []priceAlert) (id int64) {
	for _, al := range as {
		id = max(id, al.ID)
	}
	return id
}

// checkAlerts hears sym's newest price, from its quotes or its live bar,
// and fires the alerts it crossed since the one before. The first price
// heard of a market only sets where it is, for a crossing.
func (a *application) checkAlerts(sym string, price float64) {
	if price <= 0 {
		return
	}
	prev, seen := a.alertPrev[sym]
	a.alertPrev[sym] = price
	moved := seen && prev != price
	now := time.Now()
	fired := a.expireAlerts(now)
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.onChart() || al.Cond == "liq" || al.Symbol != sym {
			continue
		}
		crossed := moved && al.crossed(prev, price)
		if al.multi() {
			met, parts := al.Met, al.parts()
			crossed = al.allHold(crossed, func(i int) bool { return parts[i].holds(price) }, now)
			fired = fired || al.Met != met
		}
		if !crossed {
			continue
		}
		if !al.Once && al.TriggeredAt > 0 && now.Sub(time.UnixMilli(al.TriggeredAt)) < alertCooldown {
			continue
		}
		al.TriggeredAt = now.UnixMilli()
		if al.Once {
			al.Active = false
		}
		fired = true
		a.fireAlert(*al, price, 0, "", now)
	}
	if fired {
		a.save()
	}
}

// expireAlerts stops the alerts whose time is up, reporting whether any.
func (a *application) expireAlerts(now time.Time) bool {
	changed := false
	for i := range a.set.Alerts {
		if al := &a.set.Alerts[i]; al.Active && al.expired(now) {
			al.Active, changed = false, true
			a.dropIndicatorAlert(al.ID)
		}
	}
	return changed
}

// fireAlert tells that al fired at close on the bar opening at barT (0:
// none known), scriptMsg the script's message for al lacking its own: on
// the chart, on the desktop and to its webhook, as al says.
func (a *application) fireAlert(al priceAlert, close float64, barT int64, scriptMsg string, now time.Time) {
	if al.Drawing != 0 {
		l, _ := a.alertLine(&al)
		al.Price = l.level
	}
	text := lang.F("警报触发：%s", a.alertText(al))
	msg := a.alertMessage(al, cmp.Or(al.Note, scriptMsg), close, barT, now)
	if !al.NoToast {
		toast := text
		if msg != "" {
			toast += " · " + strings.Join(strings.Fields(msg), " ")
		}
		a.notify(toast, "")
	}
	if !al.NoDesktop {
		body := text
		if msg != "" {
			body += "\n" + msg
		}
		a.notifyDesktop(lang.T("OpenBar 价格警报"), body)
	}
	if !al.NoSound {
		a.alertSound()
	}
	if al.Mail {
		a.mailAlert(text, msg)
	}
	if al.Webhook != "" {
		id, hook, body, client := al.ID, al.Webhook, cmp.Or(msg, text), a.webhookHTTP
		a.spawn(func() {
			err := postWebhook(client, hook, body)
			a.post(func() { a.webhookSent(id, err) })
		})
	}
}

// alertPlaceholders are what a message may hold, TradingView's, for the
// alerts dialog to list.
const alertPlaceholders = "{{ticker}} {{exchange}} {{close}} {{price}} {{interval}} {{time}} {{timenow}} {{condition}}"

// alertMessage is msg with its placeholders filled in for al firing at
// close on the bar opening at barT: {{price}} is the level al watches, the
// close for a script's condition; {{time}} the bar's time, now's when not
// known; times in UTC.
func (a *application) alertMessage(al priceAlert, msg string, close float64, barT int64, now time.Time) string {
	if !strings.Contains(msg, "{{") {
		return msg
	}
	interval := cmp.Or(al.Interval, a.interval)
	if iv, ok := intervalOf(interval); ok {
		interval = tvPeriod(iv.ms)
	}
	at := now
	if barT > 0 {
		at = time.UnixMilli(barT)
	}
	price := strconv.FormatFloat(al.Price, 'f', -1, 64)
	switch {
	case al.Cond == "cond" || al.Cond == "call":
		price = a.priceText(al.Symbol, close)
	case al.IndKind == "":
		price = a.priceText(al.Symbol, al.Price)
	}
	return strings.NewReplacer(
		"{{ticker}}", a.tickerName(al.Symbol),
		"{{exchange}}", exchangeName(al.Symbol),
		"{{close}}", a.priceText(al.Symbol, close),
		"{{price}}", price,
		"{{interval}}", interval,
		"{{time}}", at.UTC().Format(time.RFC3339),
		"{{timenow}}", now.UTC().Format(time.RFC3339),
		"{{condition}}", a.alertText(al),
	).Replace(msg)
}

// exchangeName is where sym trades: Binance, Bybit, Cboe.
func exchangeName(sym string) string {
	if tag := exchangeTag(sym); tag != "" {
		return tag
	}
	if ex, ok := market.ExchangeOf(sym); ok {
		return ex.Name
	}
	in, _ := market.InstrumentOf(sym)
	return in.Venue
}

// postWebhook POSTs msg to hook, as JSON when it is a JSON object or
// array, as TradingView does, else as plain text.
func postWebhook(c *http.Client, hook, msg string) error {
	ct := "text/plain; charset=utf-8"
	if t := strings.TrimSpace(msg); (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t)) {
		ct = "application/json; charset=utf-8"
	}
	resp, err := c.Post(hook, ct, strings.NewReader(msg))
	if err != nil {
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			return ue.Err // without the URL, which may hold a token
		}
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("HTTP " + resp.Status)
	}
	return nil
}

// webhookSent keeps how alert id's POST went, and says when it failed.
func (a *application) webhookSent(id int64, err error) {
	i := slices.IndexFunc(a.set.Alerts, func(al priceAlert) bool { return al.ID == id })
	if i < 0 {
		return
	}
	why := ""
	if err != nil {
		why = err.Error()
		a.notify(lang.F("警报的 Webhook 没发出去：%s", why), "")
	}
	if a.set.Alerts[i].WebhookErr != why {
		a.set.Alerts[i].WebhookErr = why
		a.save()
	}
}

// alertText is what an alert watches for: BTCUSDT 上穿 85,000.00.
func (a *application) alertText(al priceAlert) string {
	sep := " "
	if al.IndKind != "" {
		sep = " · "
	}
	name := a.alertName(al.Symbol)
	if al.List != "" {
		name = alertListName(al.List)
	}
	return name + sep + a.alertCondsText(al)
}

// tickerName is a market as TradingView's {{ticker}} names it: BTCUSDT,
// ETHUSDT.P, NQ.
func (a *application) tickerName(sym string) string {
	base, quote := a.names(sym)
	name := base + quote
	if market.IsPerp(sym) {
		name += ".P"
	}
	return name
}

// alertName is a market as an alert names it: its ticker, and the
// exchange but for Binance.
func (a *application) alertName(sym string) string {
	name := a.tickerName(sym)
	if tag := exchangeTag(sym); tag != "" {
		name += " " + tag
	}
	return name
}

// activeAlertSymbols are the markets an alert watches, once each.
func (a *application) activeAlertSymbols() []string {
	var out []string
	for _, al := range a.set.Alerts {
		if !al.Active {
			continue
		}
		syms := []string{al.Symbol}
		if al.List != "" {
			syms, _ = a.alertListSymbols(al.List)
		}
		for _, s := range syms {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// activeAlertCount is how many alerts can fire as things are.
func (a *application) activeAlertCount() (n int) {
	for _, al := range a.set.Alerts {
		if al.Active && a.lineTrouble(&al) == "" {
			n++
		}
	}
	return n
}

// changeAlerts changes the alerts with fn and saves them, following the
// prices of the markets they watch now: a market no longer watched by the
// watchlist or an alert is let go, a new one followed.
func (a *application) changeAlerts(fn func(as []priceAlert) []priceAlert) {
	before := a.quotedSymbols()
	a.set.Alerts = fn(slices.Clone(a.set.Alerts))
	a.save()
	if !slices.Equal(before, a.quotedSymbols()) {
		a.watchQuotes()
	}
}

// Edits and imported settings replace the alerts slice. Runtime events
// update it in place and retire one-shot and expired IDs when they fire.
func (a *application) syncIndicatorAlerts() {
	old, current := a.evaluatedAlerts, a.set.Alerts
	if len(old) == len(current) && (len(old) == 0 || &old[0] == &current[0]) {
		return
	}
	a.evaluatedAlerts = current
	if len(a.indAlertSeries) == 0 && len(a.indAlertPrev) == 0 {
		return
	}
	active := make(map[int64]priceAlert, len(current))
	for _, al := range current {
		if al.Active && al.onChart() {
			active[al.ID] = al
		}
	}
	for _, al := range old {
		if active[al.ID] != al {
			a.dropIndicatorAlert(al.ID)
		}
	}
}

func (a *application) dropIndicatorAlert(id int64) {
	delete(a.indAlertSeries, id)
	delete(a.indAlertPrev, id)
	delete(a.indAlertSeen, id)
	delete(a.alertBars, id)
}

// addAlert keeps al, watching, and says so.
func (a *application) addAlert(al priceAlert) {
	a.alertID = nextID(a.alertID)
	al.ID, al.Active, al.TriggeredAt = a.alertID, true, 0
	if al.onIndicators() && al.Drawing == 0 && al.Symbol == a.symbol && (al.Interval == "" || al.Interval == a.interval) && len(a.bars) > 0 {
		a.seedOneIndicatorAlert(&al, a.bars)
	}
	a.changeAlerts(func(as []priceAlert) []priceAlert { return append(as, al) })
	a.notify(lang.F("已添加警报：%s", a.alertText(al)), "")
}

func (a *application) canAlertIndicator(kind *indKind) bool {
	if kind == nil || kind.broken != "" || kind.key == "vpvr" || kind.live != nil {
		return false
	}
	if kind.script != nil && (len(kind.script.Alerts) > 0 || kind.script.HasAlertCall) {
		return true
	}
	return slices.ContainsFunc(kind.plots, func(pl plotDef) bool { return !pl.hidden })
}

// evalIndAlertSeries works out the indicator of al's condition i over bars.
func (a *application) evalIndAlertSeries(al *priceAlert, i int, kind *indKind, bars []market.Bar, closed bool) *series {
	a.syncIndicatorAlerts()
	if a.indAlertSeries == nil {
		a.indAlertSeries = map[int64][]*series{}
	}
	if a.indAlertSeries[al.ID] == nil {
		a.indAlertSeries[al.ID] = make([]*series, 1+maxAlertAnds)
	}
	p := al.parts()[i]
	s := a.indAlertSeries[al.ID][i]
	var params []float64
	switch {
	case s == nil:
		params = p.inputs(kind)
		s = &series{}
		a.indAlertSeries[al.ID][i] = s
	case p.IndTimes != "": // past the params, which the script may have more of by now
		params = p.inputs(kind)
	default:
		params = s.params
	}
	var env pine.Env
	var envKey string
	if kind.script != nil {
		iv, _ := intervalOf(cmp.Or(al.Interval, a.interval))
		env, envKey = a.indEnvFor(al.Symbol, iv.ms, closed)
	}
	s.update(kind, params, p.IndSource, bars, 1, env, envKey, nil)
	return s
}

func (a *application) seedOneIndicatorAlert(al *priceAlert, bars []market.Bar) {
	if len(bars) == 0 {
		return
	}
	if a.indAlertPrev == nil {
		a.indAlertPrev = map[int64]float64{}
	}
	if a.indAlertSeen == nil {
		a.indAlertSeen = map[int64]bool{}
	}
	if al.multi() || al.Drawing != 0 {
		a.indAlertPrev[al.ID] = a.alertValue(al, 0, bars, false)
		delete(a.alertBars, al.ID)
		return
	}
	kind, ok := kindOf(al.IndKind)
	if !ok || kind.broken != "" {
		return
	}
	s := a.evalIndAlertSeries(al, 0, kind, bars, false)
	last := len(bars) - 1
	a.indAlertSeen[al.ID] = true
	if al.Cond != "cond" && al.Cond != "call" {
		a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
	}
}

func (a *application) seedIndicatorAlerts(sym, iv string, bars []market.Bar) {
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if al.Active && al.onChart() && al.Symbol == sym && a.checkedOn(al, iv) {
			a.seedOneIndicatorAlert(al, bars)
		}
	}
}

func (a *application) checkIndicatorAlerts(sym, iv string, bars []market.Bar, closed bool) {
	if len(bars) == 0 {
		return
	}
	if a.indAlertPrev == nil {
		a.indAlertPrev = map[int64]float64{}
	}
	if a.indAlertSeen == nil {
		a.indAlertSeen = map[int64]bool{}
	}
	last := len(bars) - 1
	barT := bars[last].T
	now := time.Now()
	saved := a.expireAlerts(now)
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || !al.onChart() || al.Symbol != sym || !a.checkedOn(al, iv) {
			continue
		}
		triggered, extraMsg := false, ""
		if al.multi() || al.Drawing != 0 {
			met := al.Met
			triggered, extraMsg = a.indicatorsHold(al, bars, closed, now)
			saved = saved || al.Met != met
		} else {
			triggered, extraMsg = a.indicatorFires(al, bars, closed, now)
		}
		if !triggered {
			continue
		}
		al.TriggeredAt, al.LastBarT = now.UnixMilli(), barT
		if al.Once {
			al.Active = false
			a.dropIndicatorAlert(al.ID)
		}
		saved = true
		a.fireAlert(*al, bars[last].C, barT, extraMsg, now)
	}
	if saved {
		a.save()
	}
}

// indicatorFires is whether al, of one condition on an indicator, fires at
// the newest of bars, and its script's message.
func (a *application) indicatorFires(al *priceAlert, bars []market.Bar, closed bool, now time.Time) (bool, string) {
	kind, ok := kindOf(al.IndKind)
	if !ok || kind.broken != "" {
		return false, ""
	}
	last, p := len(bars)-1, al.parts()[0]
	s := a.evalIndAlertSeries(al, 0, kind, bars, closed)
	if !a.indAlertSeen[al.ID] {
		a.indAlertSeen[al.ID] = true
		if !p.scripted() {
			a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
		}
		return false, ""
	}
	if p.scripted() {
		on, msg := s.scriptAlert(kind, p, last, closed)
		return on && al.LastBarT != bars[last].T, msg
	}
	cur := s.at(al.IndItem, last)
	prev, hasPrev := a.indAlertPrev[al.ID]
	a.indAlertPrev[al.ID] = cur
	return hasPrev && al.crossed(prev, cur) &&
		(al.Once || al.TriggeredAt == 0 || now.Sub(time.UnixMilli(al.TriggeredAt)) >= alertCooldown), ""
}

// quotedSymbols are the markets whose prices are followed: the watchlist's,
// those an alert watches, the tabs' — the ones not shown too, whose strips
// keep up with the stream — and those the paper account holds, for its
// stops and orders.
func (a *application) quotedSymbols() []string {
	list := a.watchedSymbols()
	for _, s := range slices.Concat(a.activeAlertSymbols(), a.tabSymbols(), a.set.Paper.Acct.markets()) {
		if !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

// roundPrice is p at sym's step, where known.
func (a *application) roundPrice(sym string, p float64) float64 {
	if tick := a.tick(sym); tick > 0 {
		r := math.Round(p/tick) * tick
		v, _ := strconv.ParseFloat(formatPrice(r, decimals(tick)), 64)
		return v
	}
	return p
}

var (
	bellIcon  = svg("<path d='M4 11.5V7.2a4 4 0 0 1 8 0v4.3l1 1H3z'/><path d='M6.6 14a1.5 1.5 0 0 0 2.8 0'/>")
	alarmIcon = svg("<circle cx='8' cy='8.8' r='5'/><path d='M8 6.3v2.6l1.7 1.1M2.4 3.6l2-1.6M13.6 3.6l-2-1.6'/>")
)

// alertsButton, beside 指标, opens the alerts: a bell and 警报, and the
// number watching.
func (a *application) alertsButton(t *ui.Theme, k palette) {
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row().Key("alerts").Style(mygostyle.Height(28), mygostyle.Padding(0, pad), mygostyle.Gap(6), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
		Label(lang.T("警报")).Tooltip(a.tip(lang.T("价格警报"), cmdAlerts))
	switch {
	case a.alertsOpen:
		b.Style(mygostyle.Background(k.chosen))
	default:
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	}
	b.Children(func() {
		ui.Icon(alarmIcon).Style(mygostyle.Width(18), mygostyle.Height(18), mygostyle.TextColor(t.Text))
		if a.bar.fold < foldWords {
			fixedText(ui.Span{Text: lang.T("警报"), Style: mygostyle.Of(mygostyle.FontSize(13.5), mygostyle.FontWeight(500), mygostyle.TextColor(t.Text))})
		}
		if n := a.activeAlertCount(); n > 0 {
			pill(strconv.Itoa(n), k.amber, 16)
		}
	})
	b.OnClick(func() {
		a.openAlerts(0)
	})
}

// alertForm is the alerts dialog's form for a new one, or for alert
// editID's, as typed. Its channels stay from one alert to the next.
type alertForm struct {
	list                              string // the watchlist it is on, as priceAlert.List; "" for symbol
	symbol, target, cond, price, note string
	repeat                            bool // fires every time, not once
	noToast, noDesktop, noSound, hook bool
	mail                              bool
	webhook                           string
	expiry                            string // a key of alertExpiries, or "keep" the alert's own
	editID                            int64
	err                               string
	focus                             bool
	ands                              []alertAndForm // the conditions that must hold too
}

var alertExpiries = []option{{"", "永不过期"}, {"1d", "24 小时后"}, {"7d", "7 天后"}, {"30d", "30 天后"}}

var alertExpiryDays = map[string]int{"1d": 1, "7d": 7, "30d": 30}

// scope puts al, new and on the form's market, on the list the form says.
func (f *alertForm) scope(al *priceAlert, interval string) {
	if f.list != "" {
		al.Symbol, al.List, al.Interval = "", f.list, interval
	}
}

// fill puts what f says of every alert into al: its message, how often it
// fires, how it tells and when it expires; or says what is wrong.
func (f *alertForm) fill(al *priceAlert, now time.Time) bool {
	al.Note, al.Once = strings.TrimSpace(f.note), !f.repeat
	al.NoToast, al.NoDesktop, al.NoSound, al.Mail = f.noToast, f.noDesktop, f.noSound, f.mail
	hook := ""
	if f.hook {
		hook = strings.TrimSpace(f.webhook)
		u, err := url.Parse(hook)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			f.err = lang.T("Webhook 地址要是 http:// 或 https:// 开头的网址")
			return false
		}
	}
	if hook != al.Webhook {
		al.Webhook, al.WebhookErr = hook, ""
	}
	if f.expiry != "keep" {
		al.ExpiresAt = 0
		if d := alertExpiryDays[f.expiry]; d > 0 {
			al.ExpiresAt = now.AddDate(0, 0, d).UnixMilli()
		}
	}
	return true
}

// openAlerts opens the alerts, the form for one on the chart's market at
// price, or at its last price for 0.
func (a *application) openAlerts(price float64) {
	defer a.publishUI()
	if price <= 0 && len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	text := ""
	if price > 0 {
		text = a.priceText(a.symbol, a.roundPrice(a.symbol, price))
	}
	a.alertsOpen = true
	f := a.af
	a.af = alertForm{symbol: a.symbol, target: "price", cond: cmp.Or(crossingOf(f.cond), "cross"), repeat: f.repeat, price: text, focus: !a.mobile,
		noToast: f.noToast, noDesktop: f.noDesktop, noSound: f.noSound, mail: f.mail, hook: f.hook, webhook: f.webhook}
}

// editAlert opens the alerts with al in the form, to change.
func (a *application) editAlert(al priceAlert) {
	defer a.publishUI()
	f := a.af
	a.af = alertForm{symbol: cmp.Or(al.Symbol, a.symbol), list: al.List, target: "price", cond: cmp.Or(al.Cond, "cross"), repeat: !al.Once, note: al.Note,
		noToast: al.NoToast, noDesktop: al.NoDesktop, noSound: al.NoSound, mail: al.Mail, hook: al.Webhook != "", webhook: cmp.Or(al.Webhook, f.webhook),
		editID: al.ID, focus: !a.mobile, ands: a.andForms(al)}
	if al.ExpiresAt > 0 {
		a.af.expiry = "keep"
	}
	switch {
	case al.Drawing != 0:
		a.af.target = lineTarget(al.Drawing)
	case al.Cond == "liq":
		a.af.target, a.af.price = "liq", strconv.FormatFloat(al.Price, 'f', -1, 64)
	case al.IndKind == "":
		a.af.price = a.priceText(al.Symbol, al.Price)
	case al.Cond != "cond" && al.Cond != "call":
		a.af.price = plainNumber(al.Price)
	}
	a.alertsOpen = true
}

// editedAlert is the alert the form changes, if it still is.
func (a *application) editedAlert() (priceAlert, bool) {
	i := slices.IndexFunc(a.set.Alerts, func(al priceAlert) bool { return al.ID == a.af.editID })
	if a.af.editID == 0 || i < 0 {
		return priceAlert{}, false
	}
	return a.set.Alerts[i], true
}

func (a *application) openIndicatorAlert(indID int64) {
	defer a.publishUI()
	a.openAlerts(0)
	prefixCond := fmt.Sprintf("cond:%d:", indID)
	prefixCall := fmt.Sprintf("call:%d", indID)
	prefixPlot := fmt.Sprintf("plot:%d:", indID)
	for _, opt := range a.alertTargets(a.symbol) {
		if strings.HasPrefix(opt.key, prefixCond) || opt.key == prefixCall || strings.HasPrefix(opt.key, prefixPlot) {
			a.pickAlertTarget(opt.key)
			return
		}
	}
}

func (a *application) alertTargets(sym string) []option {
	opts := []option{{"price", lang.T("最新价")}}
	if supportsPerpDerivatives(sym) {
		opts = append(opts, option{"liq", lang.T("大额爆仓")})
	}
	if sym != a.symbol {
		return opts
	}
	for i := range a.indicators {
		ind := &a.indicators[i]
		kind, ok := kindOf(ind.Kind)
		if !ok || kind.broken != "" || kind.key == "vpvr" {
			continue
		}
		if kind.script != nil {
			for j, ac := range kind.script.Alerts {
				opts = append(opts, option{fmt.Sprintf("cond:%d:%d", ind.ID, j), kind.short + " · " + lang.T(ac.Title)})
			}
			if kind.script.HasAlertCall {
				opts = append(opts, option{fmt.Sprintf("call:%d", ind.ID), kind.short + " · " + lang.T("脚本警报")})
			}
		}
		for j, pl := range kind.plots {
			if !pl.hidden {
				opts = append(opts, option{fmt.Sprintf("plot:%d:%d", ind.ID, j), kind.short + " · " + lang.T(pl.name)})
			}
		}
	}
	return opts
}

func (a *application) pickAlertTarget(target string) {
	defer a.publishUI()
	f := &a.af
	f.target, f.err = target, ""
	if target == moveTarget {
		f.price = a.targetLevel(f.symbol, target)
		return
	}
	if target == "liq" {
		f.price = strconv.Itoa(deriv.LargeLiquidation)
		f.ands, f.cond = nil, crossingOf(f.cond) // a liquidation is a moment of its own
		return
	}
	tag, indID, item := splitAlertTarget(target)
	if tag == "cond" {
		if ind := a.indicatorByID(indID); ind != nil && f.note == "" {
			if kind, ok := kindOf(ind.Kind); ok && kind.script != nil && item >= 0 && item < len(kind.script.Alerts) {
				f.note = kind.script.Alerts[item].Message
			}
		}
	}
	f.price = cmp.Or(a.targetLevel(f.symbol, target), f.price)
}

// alertsDialog is the alerts: the form for a new one over the list of them.
func (a *application) alertsDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.alertsOpen {
		return
	}
	size := c.Size()
	f := &a.af
	dialogBase(&a.alertsOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		width := float32(660)
		if !lang.Chinese() { // the names and choices are longer
			width = 740
		}
		panel.Style(mygostyle.Width(width), mygostyle.Height(func() float32 { return min(720, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("价格警报"))
		if a.phone {
			a.dialogSize(panel, size, width, 720, 10)
		}
		parts := func() {
			type formMode struct {
				id                               int64
				symbol, list, target, cond, ands string
				repeat                           bool
			}
			mode := modelValue(a, func() formMode {
				ands := ""
				for _, r := range f.ands {
					ands += r.target + " " + r.cond + " "
				}
				return formMode{f.editID, f.symbol, f.list, f.target, f.cond, ands, f.repeat}
			})
			ui.DynamicOn(mode.Get, func(formMode) { a.alertFormView(t, k, f) })
			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))
			type listState struct {
				first         *priceAlert
				count, active int
				all           bool
				symbol        string
				troubles      string // of the alerts on lines and lists
				fired         string
			}
			state := modelValue(a, func() listState {
				var first *priceAlert
				if len(a.set.Alerts) > 0 {
					first = &a.set.Alerts[0]
				}
				troubles, fired := "", ""
				for i := range a.set.Alerts {
					fired += a.set.Alerts[i].Fired + ";"
					troubles += a.lineTrouble(&a.set.Alerts[i]) + " "
				}
				return listState{first, len(a.set.Alerts), a.activeAlertCount(), a.set.AlertsEvery, f.symbol, troubles, fired}
			})
			ui.DynamicOn(state.Get, func(listState) { a.alertList(t, k, f) })
		}
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			closeAlerts := func() { a.alertsOpen = false; a.publishUI() }
			if a.phone {
				phoneDialogHeader(t, k, "价格警报", "关闭警报", closeAlerts)
			} else {
				dialogHeader(t, k, "价格警报", "关闭警报", closeAlerts)
			}
			if !a.mobile {
				parts()
				return
			}
			// The system suspends a phone's or tablet's app out of sight, its prices with it.
			ui.Text(lang.T("OpenBar 只在打开时盯价：切到后台或锁屏后不会提醒。")).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(8, 16), mygostyle.FontSize(12), mygostyle.TextColor(k.amber), mygostyle.Background(k.amber.Alpha(0.12)))
			if !a.phone {
				parts()
				return
			}
			// The form is taller than a phone on its side: it scrolls, the list with it.
			ui.ScrollView().Key("alert-page").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true)).Children(parts)
			})
		})
	}, func() { a.alertsOpen = false; a.publishUI() })
}

// pill is a short text on a tint of its color, h high: a count, a state.
func pill(text string, col mygostyle.Color, h float32) {
	ui.Row().Style(mygostyle.Height(h), mygostyle.Padding(0, h/2-2, 0, h/2-2), mygostyle.Radius(h/2), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Background(col.Alpha(0.14))).Children(func() {
		ui.Text(text).Style(mygostyle.FontSize(11), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(col), mygostyle.SingleLine(true))
	})
}

// formLabel is the name before a field of a dialog's form, the names one
// width so the fields line up.
func formLabel(t *ui.Theme, text string) {
	w := float32(32)
	if !lang.Chinese() {
		w = 64
	}
	ui.Text(lang.T(text)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Width(w), mygostyle.NoShrink(true), mygostyle.SingleLine(true))
}

// alertFields lays out fields of the alerts' form in a row of the dialog; a
// phone, which has no room for two side by side, gives each its own.
func (a *application) alertFields(fields ...func()) {
	if a.phone {
		for _, field := range fields {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(40), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(field)
		}
		return
	}
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
		for _, field := range fields {
			field()
		}
	})
}

// alertControl sizes a control of the alerts' form: w wide, or on a phone the
// rest of its row, a finger high.
func (a *application) alertControl(el ui.Element, w float32) ui.Element {
	if a.phone {
		return el.Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(40))
	}
	return el.Style(mygostyle.Width(w))
}

// alertSegments are the form's choices of a few: a phone's share their row.
func (a *application) alertSegments(t *ui.Theme, k palette, key string, opts []tradeOption, cur string, choose func(string)) {
	if a.phone {
		phoneSegments(t, k, key, opts, cur, choose)
		return
	}
	tradeSegments(t, k, key, opts, cur, false, choose)
}

func (a *application) alertFormView(t *ui.Theme, k palette, f *alertForm) {
	editing, editingOK := a.editedAlert()
	if f.editID != 0 && !editingOK {
		f.editID = 0
	}
	targets := a.formTargets(f)
	line := f.line()
	if line == 0 && !slices.ContainsFunc(targets, func(o option) bool { return o.key == f.target }) {
		f.target = "price"
	}
	isCond := strings.HasPrefix(f.target, "cond:") || strings.HasPrefix(f.target, "call:")
	threshold := f.target != "price"
	liq := f.target == "liq"
	if editingOK {
		isCond = editing.Cond == "cond" || editing.Cond == "call"
		threshold = editing.IndKind != "" || editing.Cond == "liq"
		liq = editing.Cond == "liq"
	}
	// Whether the form picks what it watches, or only says the price now.
	picks := editingOK || line != 0 || len(targets) > 1
	scopes := !editingOK && line == 0 // it may go on a whole list
	nowPrice := func() {
		if q, ok := a.quotes[f.symbol]; ok {
			ui.Text(lang.F("现价 %s", a.commaPrice(f.symbol, q.Last))).Style(mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
		}
	}
	scope := func() {
		a.alertControl(a.dropdown("alert-scope", a.alertScopes(), f.list, a.pickAlertScope).Style(mygostyle.MinWidth(110), mygostyle.Shrink(1)), 170).Label(lang.T("警报范围"))
	}
	marketField := func() {
		formLabel(t, "品种")
		switch {
		case f.list == "":
			a.symIcon(f.symbol, 20)
			base, _ := a.names(f.symbol)
			ui.RichText(func() {
				ui.Text(base).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600))
				ui.Text(a.after(f.symbol)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
			}).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
		case editingOK:
			ui.Text(alertListName(f.list)).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
		}
		if scopes && !a.phone {
			scope()
		}
		ui.Box().Style(mygostyle.Grow(1))
		if a.phone && !picks {
			nowPrice()
		}
	}
	watchedField := func() {
		if editingOK || line != 0 {
			formLabel(t, "监控")
			what := cmp.Or(editing.IndLabel, lang.T("最新价"))
			switch {
			case liq:
				what = lang.T("大额爆仓")
			case line != 0:
				what = a.lineText(f.symbol, line, 0)
			}
			ui.Text(what).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Width(210))
		} else if len(targets) > 1 {
			formLabel(t, "监控")
			a.alertControl(a.dropdown("alert-target", targets, f.target, func(v string) { a.pickAlertTarget(v) }).Style(mygostyle.MinWidth(160)), 210).Label(lang.T("监控对象"))
		} else {
			nowPrice()
		}
	}
	condField := func() {
		formLabel(t, "条件")
		switch {
		case isCond:
			ui.Text(lang.T("满足警报条件")).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.NoShrink(true))
			ui.Box().Style(mygostyle.Grow(1))
		case liq:
			text := lang.T("单笔爆仓金额不小于阈值（币安每秒只推一笔）")
			if strings.HasPrefix(f.symbol, "GATE:") {
				text = lang.T("单笔爆仓金额不小于阈值")
			}
			ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.Shrink(1), mygostyle.MinWidth(0))
			ui.Box().Style(mygostyle.Grow(1))
		case len(f.ands) > 0 && line == 0: // five to choose from, too wide for segments in English
			a.alertControl(a.dropdown("alert-cond", slices.Concat(alertConds[:3], alertStates), f.cond, func(v string) { f.cond = v }).
				Style(mygostyle.MinWidth(0), mygostyle.Shrink(1)), 210).Label(lang.T("条件"))
			if !a.phone {
				ui.Box().Style(mygostyle.Grow(1))
			}
		default:
			conds := []tradeOption{{"cross", lang.T("穿过")}, {"up", lang.T("上穿")}, {"down", lang.T("下穿")}}
			a.alertSegments(t, k, "alert-cond", conds, f.cond, func(picked string) {
				f.cond = picked
				a.publishUI()
			})
			if !a.phone {
				ui.Box().Style(mygostyle.Width(8))
			}
		}
	}
	modeField := func() {
		formLabel(t, "触发")
		curMode := "once"
		if f.repeat {
			curMode = "every"
		}
		a.alertSegments(t, k, "alert-mode", []tradeOption{{"once", lang.T("仅一次")}, {"every", lang.T("每次")}}, curMode, func(picked string) {
			f.repeat = picked == "every"
			a.publishUI()
		})
	}
	levelField := func() {
		if line != 0 {
			formLabel(t, "价格")
			a.lineLevelText(t, k, cmp.Or(editing, priceAlert{Symbol: f.symbol, Interval: a.interval, Drawing: line}))
		} else if !isCond {
			lbl := "价格"
			switch {
			case threshold:
				lbl = "阈值"
			}
			formLabel(t, lbl)

			priceValue := ui.NewSignal(f.price)
			in := ui.TextInput(priceValue).OnChange(func() { f.price = priceValue.Peek() })
			in.Key("alert-price").Style(mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.Background(k.field)).Label(lang.T(lbl))
			a.alertControl(in.Element, 150)
			if f.focus {
				in.Focus()
				f.focus = false
			}
			in.OnSubmit(func() {
				a.submitAlert()
			})
		}
		if !a.phone {
			ui.Box().Style(mygostyle.Grow(1))
		}
	}
	expiryField := func() {
		formLabel(t, "过期")
		expiries := alertExpiries
		if f.expiry == "keep" && editingOK {
			expiries = append(slices.Clone(alertExpiries), option{"keep", lang.F("到 %s 为止", a.alertTime(editing.ExpiresAt))})
		}
		a.alertControl(a.dropdown("alert-expiry", expiries, f.expiry, func(v string) { f.expiry = v }), 180).Label(lang.T("过期时间"))
	}
	finger := func(el ui.Element) ui.Element {
		if a.phone {
			el.Style(mygostyle.Height(40))
		}
		return el
	}
	pad := mygostyle.Padding(4, 20, 16, 20)
	if a.phone {
		pad = mygostyle.Padding(8, 16, 16, 16)
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), pad, mygostyle.Gap(10)).Children(func() {
		if a.phone {
			if f.list == "" || editingOK { // else the scope names the list
				a.alertFields(marketField)
			}
			if scopes {
				a.alertFields(func() { formLabel(t, "范围"); scope() })
			}
			if picks { // else the price is beside the market
				a.alertFields(watchedField)
			}
		} else {
			a.alertFields(marketField, watchedField)
		}
		a.alertFields(condField, modeField)
		a.alertFields(levelField, expiryField)
		if !liq {
			a.alertAndRows(t, k, f)
		}
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Start)).Children(func() {
			ui.Box().Style(mygostyle.Padding(7, 0, 0, 0), mygostyle.NoShrink(true)).Children(func() { formLabel(t, "消息") })
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(4)).Children(func() {
				noteValue := ui.NewSignal(f.note)
				msg := ui.TextArea(noteValue).OnChange(func() { f.note = noteValue.Peek() }).
					Placeholder(lang.T("留空则用默认的警报文字")).Key("alert-note").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(56), mygostyle.FontSize(13), mygostyle.Background(k.field)).
					Label(lang.T("消息"))
				if (isCond || line != 0) && f.focus {
					msg.Focus()
					f.focus = false
				}
				ui.Text(lang.F("可用占位符：%s", alertPlaceholders)).Style(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted), mygostyle.MinWidth(0))
			})
		})
		var hookValue *ui.Signal[bool]
		address := func() {
			ui.Show(hookValue, func() {
				webhookValue := ui.NewSignal(f.webhook)
				in := ui.TextInput(webhookValue).OnChange(func() { f.webhook = webhookValue.Peek() }).
					Placeholder("https://").Key("alert-webhook").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(32), mygostyle.FontSize(13), mygostyle.Background(k.field)).
					Label(lang.T("Webhook 地址"))
				if a.phone {
					in.Style(mygostyle.Height(40))
				}
			})
		}
		notify := ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center))
		if a.phone { // the last of them go on a line below where they do not fit
			notify.Style(mygostyle.Height(mygostyle.Auto), mygostyle.Wrap(true), mygostyle.GapY(0))
		}
		notify.Children(func() {
			formLabel(t, "通知")

			toastValue := ui.NewSignal(!f.noToast)
			finger(ui.Checkbox(toastValue, lang.T("弹出提示")).OnChange(func() { f.noToast = !toastValue.Peek() }).Key("alert-toast").Style(mygostyle.NoShrink(true)))

			// A phone or tablet has no desktop: it posts the system's notification.
			system := "桌面通知"
			if a.mobile {
				system = "系统通知"
			}
			desktopValue := ui.NewSignal(!f.noDesktop)
			finger(ui.Checkbox(desktopValue, lang.T(system)).OnChange(func() { f.noDesktop = !desktopValue.Peek() }).Key("alert-desktop").Style(mygostyle.NoShrink(true)))

			soundValue := ui.NewSignal(!f.noSound)
			finger(ui.Checkbox(soundValue, lang.T("声音")).OnChange(func() {
				if f.noSound = !soundValue.Peek(); !f.noSound {
					a.alertSound() // to hear what it is
				}
			}).Key("alert-sound").Style(mygostyle.NoShrink(true)))

			if a.set.Mail.ready() || f.mail {
				mailValue := ui.NewSignal(f.mail)
				finger(ui.Checkbox(mailValue, lang.T("邮件")).OnChange(func() { f.mail = mailValue.Peek() }).Key("alert-mail").Style(mygostyle.NoShrink(true)))
			}

			hookValue = ui.NewSignal(f.hook)
			finger(ui.Checkbox(hookValue, "Webhook").OnChange(func() { f.hook = hookValue.Peek() }).Key("alert-hook").Style(mygostyle.NoShrink(true)))
			if !a.phone {
				address()
			}
		})
		if a.phone { // the address has a row to itself
			ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Children(address)
		}
		submit := ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center))
		if a.phone {
			submit.Style(mygostyle.Height(40))
		}
		submit.Children(func() {
			message := modelValue(a, func() string { return f.err })
			ui.Show(func() bool { return message.Get() != "" }, func() {
				ui.Text(message).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
			})
			ui.Box().Style(mygostyle.Grow(1))
			if editingOK {
				finger(ui.Button(lang.T("取消编辑")).Key("alert-edit-cancel")).OnClick(func() {
					a.openAlerts(0)
				})
				finger(ui.PrimaryButton(lang.T("保存警报")).Key("alert-save").Label(lang.T("保存警报"))).OnClick(func() {
					a.submitAlert()
				})
			} else {
				finger(ui.PrimaryButton(lang.T("创建警报")).Key("alert-create").Label(lang.T("创建警报"))).OnClick(func() {
					a.submitAlert()
				})
			}
		})
	})
}

// submitAlert keeps the alert the form says, or says what is wrong with it.
func (a *application) submitAlert() {
	defer a.publishUI()
	f := &a.af
	if f.editID != 0 {
		a.saveEditedAlert()
		return
	}
	if line := f.line(); line != 0 {
		al := priceAlert{Symbol: f.symbol, Interval: a.interval, Cond: f.cond, Drawing: line}
		if !a.fillAnds(&al) || !f.fill(&al, time.Now()) {
			return
		}
		f.err = ""
		a.addAlert(al)
		f.note = ""
		return
	}
	if f.target == "liq" {
		p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
		if err != nil || p <= 0 || math.IsInf(p, 0) {
			f.err = lang.T("金额要是大于 0 的数字")
			return
		}
		al := priceAlert{Symbol: f.symbol, Price: p, Cond: "liq"}
		if !f.fill(&al, time.Now()) {
			return
		}
		f.err = ""
		a.addAlert(al)
		f.note = ""
		return
	}
	if f.target != "" && f.target != "price" {
		p, ok := a.targetPart(f.symbol, f.target)
		if !ok {
			f.err = lang.T("指标已不在图表上")
			return
		}
		al := priceAlert{
			Symbol: f.symbol, Interval: a.interval, Cond: p.Cond,
			IndKind: p.IndKind, IndParams: p.IndParams, IndTimes: p.IndTimes, IndSource: p.IndSource,
			IndItem: p.IndItem, IndLabel: p.IndLabel,
		}
		if !p.scripted() {
			v, ok := alertNumber(f.price)
			if !ok {
				f.err = lang.T("请输入有效的数值")
				return
			}
			al.Cond, al.Price = f.cond, v
		}
		f.scope(&al, a.interval)
		if !a.fillAnds(&al) || !f.fill(&al, time.Now()) {
			return
		}
		f.err = ""
		a.addAlert(al)
		f.note = ""
		return
	}
	p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
	if err != nil || p <= 0 || math.IsInf(p, 0) {
		f.err = lang.T("价格要是大于 0 的数字")
		return
	}
	al := priceAlert{Symbol: f.symbol, Price: p, Cond: f.cond}
	f.scope(&al, a.interval)
	if !a.fillAnds(&al) || !f.fill(&al, time.Now()) {
		return
	}
	f.err = ""
	a.addAlert(al)
	f.note = ""
}

// saveEditedAlert keeps the form's changes to the alert it edits, which
// watches again, or says what is wrong with them.
func (a *application) saveEditedAlert() {
	f := &a.af
	al, ok := a.editedAlert()
	if !ok {
		f.editID = 0
		return
	}
	if al.Drawing != 0 {
		al.Cond = f.cond
	} else if al.Cond != "cond" && al.Cond != "call" {
		p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
		switch {
		case al.IndKind == "" && (err != nil || p <= 0 || math.IsInf(p, 0)):
			f.err = lang.T("价格要是大于 0 的数字")
			return
		case err != nil || math.IsNaN(p) || math.IsInf(p, 0):
			f.err = lang.T("请输入有效的数值")
			return
		}
		al.Price = p
		if al.Cond != "liq" {
			al.Cond = f.cond
		}
	}
	now := time.Now()
	if al.Cond != "liq" && !a.fillAnds(&al) || !f.fill(&al, now) {
		return
	}
	if al.expired(now) {
		al.ExpiresAt = 0 // saved past its time: open-ended, as resuming does
	}
	al.Active, al.Fired = true, ""
	a.changeAlerts(func(as []priceAlert) []priceAlert {
		for i := range as {
			if as[i].ID == al.ID {
				as[i] = al
			}
		}
		return as
	})
	a.notify(lang.F("已更新警报：%s", a.alertText(al)), "")
	a.openAlerts(0)
}

// alertList is the alerts kept, the chart's market's or every market's,
// the newest first.
func (a *application) alertList(t *ui.Theme, k palette, f *alertForm) {
	var shown []priceAlert
	for _, al := range slices.Backward(a.set.Alerts) {
		if a.set.AlertsEvery || al.Symbol == f.symbol || al.List != "" {
			shown = append(shown, al)
		}
	}
	filter := ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center))
	if a.phone {
		filter.Style(mygostyle.Height(52), mygostyle.Padding(0, 16))
	}
	filter.Children(func() {
		curFilter := "here"
		if a.set.AlertsEvery {
			curFilter = "all"
		}
		a.alertSegments(t, k, "alert-filter", []tradeOption{{"here", lang.T("当前品种")}, {"all", lang.T("全部")}}, curFilter, func(picked string) {
			a.set.AlertsEvery = picked == "all"
			a.save()
		})
		if !a.phone { // a phone's choices take the room
			ui.Box().Style(mygostyle.Grow(1))
		}
		ui.Text(lang.F("%d 个监控中", a.activeAlertCount())).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
	})
	if len(shown) == 0 {
		hint := "还没有警报。在价格轴上点 ⊕，或在上面填好价格创建一个"
		if a.mobile {
			hint = "还没有警报。长按图表后点 ⊕，或在上面填好价格创建一个"
		}
		ui.Text(lang.T(hint)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(12, 20))
		return
	}
	if a.phone { // the page scrolls them
		for _, al := range shown {
			a.alertRow(t, k, al)
		}
		return
	}
	ui.ScrollView().Key("alert-rows").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		for _, al := range shown {
			a.alertRow(t, k, al)
		}
	})
}

// alertRow is an alert in the list: its market, a click on which shows it
// on the chart; what it watches for and its note; its state; and buttons
// pausing or resuming it and deleting it.
func (a *application) alertRow(t *ui.Theme, k palette, al priceAlert) {
	id := strconv.FormatInt(al.ID, 10)
	market := func() {
		name := ui.Row().Key("alert-sym-"+id).Style(mygostyle.Width(150), mygostyle.NoShrink(true), mygostyle.Height(32), mygostyle.Padding(0, 4, 0, 4), mygostyle.Gap(8), mygostyle.Radius(4), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.F("在图表上显示%s", cmp.Or(a.alertName(al.Symbol), alertListName(al.List))))
		name.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		name.Children(func() {
			text := a.alertName(al.Symbol)
			if al.List != "" {
				text = alertListName(al.List)
			} else {
				a.symIcon(al.Symbol, 18)
			}
			ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
		})
		if a.phone {
			name.Style(mygostyle.Width(mygostyle.Auto), mygostyle.Height(40), mygostyle.Shrink(1), mygostyle.MinWidth(0))
		}
		name.OnClick(func() {
			sym, iv := al.Symbol, cmp.Or(al.Interval, a.interval)
			a.alertsOpen = false
			if al.List != "" {
				a.showDeck(strings.TrimPrefix(strings.TrimPrefix(al.List, listByMarket), deckPrefix))
				a.showPhoneWatch(true) // a phone's list is behind its tab
				return
			}
			if sym != a.symbol || iv != a.interval {
				a.openSynced(sym, iv)
			}
		})
	}
	words := func() {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
			for i, p := range al.parts() {
				if i > 0 && p.IndKind == "" {
					p.IndLabel = lang.T("最新价")
				}
				ui.RichText(func() {
					if i > 0 {
						ui.Text(lang.T("并且")+" ").Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
					}
					if p.scripted() {
						ui.Text(p.IndLabel).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
						return
					}
					what, level := a.alertPartWords(al.Symbol, p)
					if p.IndLabel != "" {
						ui.Text(p.IndLabel+" ").Style(mygostyle.FontSize(13), mygostyle.FontWeight(600))
					}
					ui.Text(what+" ").Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
					ui.Text(level).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"))
				}).Style(mygostyle.SingleLine(true))
			}
			sub := lang.T(map[bool]string{true: "仅一次", false: "每次"}[al.Once])
			if al.Interval != "" {
				if iv, ok := intervalOf(al.Interval); ok {
					sub = iv.name() + " · " + sub
				}
			}
			spans := []ui.Span{{Text: sub, Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))}}
			if al.WebhookErr != "" {
				spans = append(spans, ui.Span{Text: " · " + lang.F("Webhook 失败：%s", al.WebhookErr), Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(k.down))})
			}
			rest := ""
			if n := len(strings.Fields(al.Fired)); n > 0 {
				rest += " · " + lang.F("已触发 %d 个品种", n)
			}
			if al.ExpiresAt > 0 {
				rest += " · " + lang.F("到 %s 为止", a.alertTime(al.ExpiresAt))
			}
			if al.Webhook != "" && al.WebhookErr == "" {
				rest += " · Webhook"
			}
			if al.Note != "" {
				rest += " · " + strings.Join(strings.Fields(al.Note), " ")
			}
			spans = append(spans, ui.Span{Text: rest, Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.TextColor(t.TextMuted))})
			ui.Spans(spans).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0))
		})
	}
	state := func() {
		text, col := lang.T("监控中"), k.accent
		expired := al.expired(time.Now())
		switch {
		case !al.Active && al.TriggeredAt > 0 && (al.Once || !expired):
			text, col = lang.F("已触发 %s", a.alertTime(al.TriggeredAt)), k.amber
		case expired:
			text, col = lang.T("已过期"), t.TextMuted
		case !al.Active:
			text, col = lang.T("已暂停"), t.TextMuted
		default:
			if why := a.lineTrouble(&al); why != "" {
				text, col = why, t.TextMuted
			}
		}
		pill(text, col, 20)
	}
	high := float32(0) // the buttons' own height
	if a.phone {
		high = 40
	}
	finger := func(b ui.Element) ui.Element {
		if high > 0 {
			b.Style(mygostyle.Height(high), mygostyle.Padding(0, 16))
		}
		return b
	}
	buttons := func() {
		finger(ui.Button(lang.T("编辑")).Key("alert-edit-" + id).Label(lang.T("编辑这个警报"))).OnClick(func() {
			a.editAlert(al)
		})
		pause := map[bool]string{true: "暂停", false: "恢复"}[al.Active]
		finger(ui.Button(lang.T(pause)).Key("alert-toggle-" + id).Label(lang.F("%s这个警报", lang.T(pause)))).OnClick(func() {
			a.changeAlerts(func(as []priceAlert) []priceAlert {
				for i := range as {
					if as[i].ID == al.ID {
						as[i].Active = !as[i].Active
						if as[i].Active {
							as[i].Fired, as[i].Met = "", as[i].Met && as[i].List == ""
						}
						if as[i].Active && as[i].expired(time.Now()) {
							as[i].ExpiresAt = 0 // resumed past its time: open-ended
						}
					}
				}
				return as
			})
		})
		side := max(28, high)
		del := ui.ButtonBase().Key("alert-del-"+id).Style(mygostyle.Width(side), mygostyle.Height(side), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
			Label(lang.T("删除警报")).Tooltip(lang.T("删除警报"))
		del.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		del.Children(func() {
			ui.Icon(trashIcon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.TextMuted))
		}).OnClick(func() { a.deleteAlert(al.ID) })
	}
	line := k.line.Alpha(0.6)
	if a.phone {
		ui.Column().Key("alert-"+id).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(8, 16), mygostyle.Gap(6), mygostyle.BorderColor(line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				market()
				ui.Box().Style(mygostyle.Grow(1))
				state()
			})
			ui.Row().Style(mygostyle.Width(mygostyle.Fill)).Children(words)
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.End)).Children(buttons)
		})
		return
	}
	ui.Row().Key("alert-"+id).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(float32(48+19*len(al.And.list()))), mygostyle.NoShrink(true), mygostyle.Padding(mygostyle.Pad(0, 12, 0, 20).Logical()), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(line), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		market()
		words()
		state()
		buttons()
	})
}

// alertTime is when an alert fired, in the chart's zone: 14:05 today,
// 12-01 14:05 before.
func (a *application) alertTime(ms int64) string {
	loc := a.set.Chart.loc()
	at, now := time.UnixMilli(ms).In(loc), time.Now().In(loc)
	if at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return clockText(at, a.set.Chart.Clock12)
	}
	return at.Format("01-02 ") + clockText(at, a.set.Chart.Clock12)
}

// plusButton is TradingView's ⊕ by the price axis, at the crosshair's
// price: a menu adding an alert there, or a horizontal line. While its menu
// is open it stays at the price it was opened at.
func (a *application) plusButton(k palette) func(float32, float32, bool) {
	const size = 20
	cl := a.cell
	plot, hover, open := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	y := ui.NewSignal(float32(0))
	b := ui.ButtonBase().Key("price-plus").Group().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(axisW+4), mygostyle.Top(0), ui.LivePose(func() mygostyle.Transform { return mygostyle.Transform{Y: y.Get()} }), mygostyle.Width(size), mygostyle.Height(size), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(size/2), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Background(func() mygostyle.Color {
		if open.Get() {
			return k.label
		}
		return k.bg
	}), mygostyle.Hover(mygostyle.Background(k.label))).Label(lang.T("在这个价格添加警报或水平线")).Tooltip(lang.T("在这个价格添加警报或水平线"))
	b.Hidden(func() bool { return !plot.Get() && !hover.Get() && !open.Get() }).OnHover(func(in bool) {
		hover.Set(in)
		if cl == a.plus.cell {
			a.plus.hovered = in
		}
	})
	b.Children(func() {
		ui.Icon(plusIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(func() mygostyle.Color {
			if open.Get() {
				return k.onLabel
			}
			return k.text
		}), mygostyle.GroupHover(mygostyle.TextColor(k.onLabel)))
	})
	b.OnClick(func() { open.Set(!open.Peek()) })
	ui.Watch(open.Get, func(on, _ bool) {
		if on || a.plus.cell == cl {
			a.plus.menu = on
		}
	})
	a.popover(b, open, func(panel ui.Element, m *menuKeys) {
		price, sym := a.plus.price, cl.symbol
		ui.Column().Style(mygostyle.Width(240), mygostyle.Padding(4), mygostyle.Gap(2)).Children(func() {
			text := a.commaPrice(sym, price)
			m.row(menuItem(k, "plus-alert", alarmIcon, lang.F("在 %s 添加警报", text))).OnClick(func() {
				open.Set(false)
				a.on(cl, func() { a.addAlert(priceAlert{Symbol: sym, Price: price, Cond: "cross", Once: true}) })
			})
			m.row(menuItem(k, "plus-hline", hlineIcon, lang.F("在 %s 画水平线", text))).OnClick(func() { open.Set(false); a.on(cl, func() { a.addHLine(price) }) })
		})
	})
	return func(hx, hy float32, over bool) {
		inside := over && hx >= 0 && hx < cl.plotW && hy >= 0 && hy < cl.plotH && cl.shown.hi > cl.shown.lo && (!a.plus.menu || a.plus.cell == cl)
		plot.Set(inside)
		if inside && !hover.Peek() && !open.Peek() {
			a.plus.cell, a.plus.y, a.plus.price = cl, hy, a.roundPrice(cl.symbol, cl.shown.at(hy, cl.axis))
			y.Set(min(max(hy-size/2, 0), cl.plotH-size))
		}
	}
}

// phonePlusButton is plusButton on a phone, TradingView app's: by the price
// axis at the height of the crosshair a long press put up, a tap opening the
// alert's form at that price. It reports to as plusButton's does.
func (a *application) phonePlusButton(k palette) func(float32, float32, bool) {
	const size, ring = 40, 28
	cl := a.cell
	shown := ui.NewSignal(false)
	y := ui.NewSignal(float32(0))
	var at float32 // the crosshair's height
	b := ui.ButtonBase().Key("price-plus").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(axisW), mygostyle.Top(0), ui.LivePose(func() mygostyle.Transform { return mygostyle.Transform{Y: y.Get()} }), mygostyle.Width(size), mygostyle.Height(size), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Label(lang.T("在这个价格添加警报"))
	b.Hidden(func() bool { return !shown.Get() })
	b.Children(func() {
		ui.Box().Style(mygostyle.Width(ring), mygostyle.Height(ring), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(ring/2), mygostyle.Background(k.label)).Children(func() {
			ui.Icon(plusIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(k.onLabel))
		})
	})
	b.OnClick(func() {
		a.on(cl, func() {
			price := cl.shown.at(at, cl.axis)
			cl.tracking = false
			shown.Set(false)
			a.openAlerts(price)
		})
	})
	return func(hx, hy float32, over bool) {
		inside := cl.tracking && !cl.replay.picking && over && hx >= 0 && hx < cl.plotW && hy >= 0 && hy < cl.plotH && cl.shown.hi > cl.shown.lo
		shown.Set(inside)
		if inside {
			at = hy
			y.Set(min(max(hy-size/2, 0), cl.plotH-size))
		}
	}
}

// plusState is plusButton's: the chart it is on, where on it, at what
// price, whether the pointer is on it and whether its menu is open.
type plusState struct {
	cell          *cell
	y             float32
	price         float64
	hovered, menu bool
}

var hlineIcon = svg("<path d='M1.5 8h13'/><circle cx='8' cy='8' r='1.6' fill='currentColor'/>")

// menuItem is a row of a popover's menu, an icon and its text; it reports
// a click.
func menuItem(k palette, key string, icon *ui.SVG, text string) ui.Element {
	row := ui.Row().Key(key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(32), mygostyle.Padding(0, 10), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(text)
	row.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
	row.Children(func() {
		ui.Icon(icon).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(k.text))
		ui.Text(text).Style(mygostyle.FontSize(13), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.text), mygostyle.SingleLine(true))
	})
	return row
}

// addHLine draws a horizontal line at price on the chart's market, for 撤销
// to take back.
func (a *application) addHLine(price float64) {
	if len(a.bars) == 0 {
		return
	}
	a.remember("")
	d := a.newDrawing("hline", a.newID(), 1)
	d.Pts[0] = point{T: a.bars[len(a.bars)-1].T, P: price}
	a.setDrawings(append(cloneDrawings(a.set.Drawings[a.symbol]), d))
	a.save()
}

// alertLevels are the prices of the chart's market's alerts watching that
// are in sight on plot, y giving their heights: drawChart draws them as
// dashed amber lines across it, labeled on the price axis.
func (a *application) alertLevels(plot ui.Rect, y func(float64) float32) (out []float64) {
	for _, al := range a.set.Alerts {
		for _, l := range a.alertLines(al) {
			if yy := y(l.price); yy >= plot.Y && yy <= plot.Y+plot.H {
				out = append(out, l.price)
			}
		}
	}
	return out
}

// alertGrab is a line of an alert's: that of its condition part, the first
// 0, at price. A line dragged is where the pointer has it, 0 till it moves.
type alertGrab struct {
	id    int64
	part  int
	price float64
}

// alertLines are the lines the chart has of al's: none for one of another
// market, paused, or on indicators alone.
func (a *application) alertLines(al priceAlert) (out []alertGrab) {
	if !al.Active || al.Symbol != a.symbol {
		return nil
	}
	for i, p := range al.parts() {
		if p.IndKind == "" && p.Cond != "liq" && p.Drawing == 0 {
			l := alertGrab{al.ID, i, p.Price}
			if g := a.alertGrab; a.drag == dragAlert && g.price > 0 && g.id == l.id && g.part == l.part {
				l = g
			}
			out = append(out, l)
		}
	}
	return out
}

// draggingLine is whether a line across the chart is dragged, an alert's or a
// paper position's stop.
func (a *application) draggingLine() bool { return a.drag == dragAlert || a.drag == dragPaper }

// alertLineAt is the alert's line to drag at x, y on the candles, where no
// drawing is.
func (a *application) alertLineAt(x, y float32) (alertGrab, bool) {
	if !a.mapReady() || x < 0 || x >= a.plotW || y < 0 || y >= a.plotH {
		return alertGrab{}, false
	}
	m := a.mapper()
	for _, al := range a.set.Alerts {
		for _, l := range a.alertLines(al) {
			if yy := m.y(l.price); max(yy-y, y-yy) <= 4 {
				d, _ := a.drawingAt(x, y)
				return l, d == nil
			}
		}
	}
	return alertGrab{}, false
}

// alertInput is the pointer on the alerts' lines: one dragged up or down
// moves its alert's price, set where it is let go, so that an alert dragged
// across the price does not fire on the way.
func (a *application) alertInput(ev ui.PointerEvent) bool {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || ev.Clicks >= 2 || a.tool != "" || a.creating != nil || a.ruler.state != rulerOff {
			return false
		}
		if a.mobile && ev.Pointer != ui.PointerMouse { // panning, a finger lands on lines: it would move an alert unseen
			return false
		}
		l, ok := a.alertLineAt(ev.X, ev.Y)
		if !ok {
			return false
		}
		l.price = 0
		a.drag, a.alertGrab, a.pressY, a.sel = dragAlert, l, ev.Y, 0
		return true
	case ui.PointerMove:
		if a.drag != dragAlert {
			return false
		}
		if ev.Button != 0 { // let go somewhere we did not hear of
			a.drag = dragNone
			return true
		}
		if a.shown.hi > a.shown.lo && (a.alertGrab.price > 0 || max(ev.Y-a.pressY, a.pressY-ev.Y) > 3) {
			a.alertGrab.price = a.roundPrice(a.symbol, a.shown.at(min(max(ev.Y, 0), a.plotH), a.axis))
		}
		return true
	case ui.PointerRelease, ui.PointerCancel:
		if a.drag != dragAlert {
			return false
		}
		a.drag = dragNone
		if g := a.alertGrab; ev.Kind == ui.PointerRelease && g.price > 0 {
			a.moveAlert(g)
		}
		return true
	}
	return false
}

// moveAlert sets the price of the alert's condition g is the line of, if it
// is watching still.
func (a *application) moveAlert(g alertGrab) {
	a.changeAlerts(func(as []priceAlert) []priceAlert {
		for i := range as {
			switch al := &as[i]; {
			case al.ID != g.id || !al.Active || g.part > len(al.And.list()):
			case g.part == 0:
				al.Price = g.price
			default:
				al.And[g.part-1].Price = g.price
			}
		}
		return as
	})
}

// alertsAt are the alerts whose line is at x, y on the chart, or whose
// label on the price axis is, and those on the drawing right-clicked.
func (a *application) alertsAt(x, y float32) (out []priceAlert) {
	if !a.mapReady() || y < 0 || y >= a.plotH {
		return nil
	}
	slack := float32(5)
	if x >= a.plotW {
		slack = 10 // the label's half height
	}
	m := a.mapper()
	for _, al := range a.set.Alerts {
		if al.Active && al.Symbol == a.symbol && al.Drawing != 0 && al.Drawing == a.menuDrawing ||
			slices.ContainsFunc(a.alertLines(al), func(l alertGrab) bool { return max(m.y(l.price)-y, y-m.y(l.price)) <= slack }) {
			out = append(out, al)
		}
	}
	return out
}

// alertItems are the chart's menu's for the alerts at x, y.
func (a *application) alertItems(m *ui.Menu, x, y float32) {
	at := a.alertsAt(x, y)
	for _, al := range at {
		id, text := strconv.FormatInt(al.ID, 10), shorten(a.alertCondsText(al), 40)
		m.Item(lang.F("编辑警报 %s…", text)).ID("alert-edit-" + id).OnClick(func() { a.editAlert(al) })
		m.Item(lang.F("删除警报 %s", text)).ID("alert-delete-" + id).OnClick(func() { a.deleteAlert(al.ID) })
	}
	if len(at) > 0 {
		m.Separator()
	}
}

func (a *application) deleteAlert(id int64) {
	a.changeAlerts(func(as []priceAlert) []priceAlert {
		return slices.DeleteFunc(as, func(al priceAlert) bool { return al.ID == id })
	})
}

// alertInk is the text on an alert's amber label: dark, which white on
// the light theme's amber is too faint against (2.2:1).
var alertInk = mygostyle.Hex("#131722")

// alertTag is an alert's label on the price axis at yy: a bell and its
// price, on amber.
func alertTag(p *ui.Painter, x, yy float32, text ui.Span, k palette) {
	p.Fill(ui.Rect{X: x, Y: yy - 10, W: axisW, H: 20}, k.amber, 2)
	p.Icon(bellIcon, ui.Rect{X: x + 5, Y: yy - 6, W: 12, H: 12}, alertInk)
	label(p, x+20, yy, text, alignStart)
}

// microAlert tells of an absorption or iceberg the 吸收与冰山 kind found,
// where its 警报 is on: a toast, and the desktop's notification.
func (a *application) microAlert(sym, text string) {
	text = a.tickerName(sym) + " · " + text
	a.notify(text, "")
	a.notifyDesktop(lang.T("OpenBar 订单流警报"), text)
}
