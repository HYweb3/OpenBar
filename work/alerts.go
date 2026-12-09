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
type priceAlert struct {
	ID          int64   `json:"id"`
	Symbol      string  `json:"symbol"`
	Interval    string  `json:"interval,omitempty"`
	Price       float64 `json:"price"`
	Cond        string  `json:"cond"` // "cross", "up", "down", "cond", "call"
	IndKind     string  `json:"indKind,omitempty"`
	IndParams   string  `json:"indParams,omitempty"`
	IndSource   string  `json:"indSource,omitempty"`
	IndItem     int     `json:"indItem,omitempty"`
	IndLabel    string  `json:"indLabel,omitempty"`
	Note        string  `json:"note,omitempty"`
	NoToast     bool    `json:"noToast,omitempty"`
	NoDesktop   bool    `json:"noDesktop,omitempty"`
	Webhook     string  `json:"webhook,omitempty"`
	WebhookErr  string  `json:"webhookErr,omitempty"` // why the last POST failed
	ExpiresAt   int64   `json:"expiresAt,omitempty"`
	Once        bool    `json:"once"`
	Active      bool    `json:"active"`
	TriggeredAt int64   `json:"triggeredAt,omitempty"` // Unix ms, the last time it fired
	LastBarT    int64   `json:"lastBarT,omitempty"`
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
	if al.Symbol == "" {
		return false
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
// heard of a market only sets where it is.
func (a *application) checkAlerts(sym string, price float64) {
	if price <= 0 {
		return
	}
	prev, seen := a.alertPrev[sym]
	a.alertPrev[sym] = price
	if !seen || prev == price {
		return
	}
	now := time.Now()
	fired := a.expireAlerts(now)
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if !al.Active || al.IndKind != "" || al.Cond == "liq" || al.Symbol != sym || !al.crossed(prev, price) {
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
		}
	}
	return changed
}

// fireAlert tells that al fired at close on the bar opening at barT (0:
// none known), scriptMsg the script's message for al lacking its own: on
// the chart, on the desktop and to its webhook, as al says.
func (a *application) fireAlert(al priceAlert, close float64, barT int64, scriptMsg string, now time.Time) {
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
	if al.IndKind != "" {
		if al.Cond == "cond" || al.Cond == "call" {
			return fmt.Sprintf("%s · %s", a.alertName(al.Symbol), al.IndLabel)
		}
		valText := strconv.FormatFloat(al.Price, 'f', -1, 64)
		if k, ok := kindOf(al.IndKind); ok {
			valText = a.valueText(k, al.Price)
		}
		return fmt.Sprintf("%s · %s %s %s", a.alertName(al.Symbol), al.IndLabel, lang.T(labelOf(alertConds, al.Cond)), valText)
	}
	return fmt.Sprintf("%s %s %s", a.alertName(al.Symbol), lang.T(labelOf(alertConds, al.Cond)), a.alertLevel(al))
}

// alertLevel is the level a price alert watches: a price, or a large
// liquidation's notional.
func (a *application) alertLevel(al priceAlert) string {
	if al.Cond == "liq" {
		return "$" + formatVolume(al.Price)
	}
	return a.commaPrice(al.Symbol, al.Price)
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
		if al.Active && !slices.Contains(out, al.Symbol) {
			out = append(out, al.Symbol)
		}
	}
	return out
}

func (a *application) activeAlertCount() (n int) {
	for _, al := range a.set.Alerts {
		if al.Active {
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

// addAlert keeps al, watching, and says so.
func (a *application) addAlert(al priceAlert) {
	a.alertID++
	al.ID, al.Active, al.TriggeredAt = a.alertID, true, 0
	if al.IndKind != "" && al.Symbol == a.symbol && (al.Interval == "" || al.Interval == a.interval) && len(a.bars) > 0 {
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

func (a *application) indEnvFor(sym, ivKey string, bars []market.Bar, closed bool) (pine.Env, string) {
	iv, _ := intervalOf(ivKey)
	env := pine.Env{Tick: a.tick(sym), Ticker: sym, IntervalMs: iv.ms, Period: tvPeriod(iv.ms), Loc: time.UTC,
		DayOf: midnights(time.UTC), LastClosed: closed}
	if in, ok := market.InstrumentOf(sym); ok {
		env.DayOf, env.Loc = in.SessionStart, newYork
		switch {
		case in.Loc != nil:
			env.Loc = in.Loc
		case in.Future:
			env.Loc = chicago
		}
	}
	return env, fmt.Sprint(sym, iv.ms, env.Tick, closed)
}

func (a *application) evalIndAlertSeries(al *priceAlert, kind *indKind, bars []market.Bar, closed bool) *series {
	if a.indAlertSeries == nil {
		a.indAlertSeries = map[int64]*series{}
	}
	s := a.indAlertSeries[al.ID]
	if s == nil {
		s = &series{}
		a.indAlertSeries[al.ID] = s
	}
	env, envKey := a.indEnvFor(al.Symbol, cmp.Or(al.Interval, a.interval), bars, closed)
	s.update(kind, decodeIndParams(al.IndParams), al.IndSource, bars, 1, env, envKey, nil)
	return s
}

func (a *application) seedOneIndicatorAlert(al *priceAlert, bars []market.Bar) {
	if len(bars) == 0 {
		return
	}
	kind, ok := kindOf(al.IndKind)
	if !ok || kind.broken != "" {
		return
	}
	if a.indAlertPrev == nil {
		a.indAlertPrev = map[int64]float64{}
	}
	if a.indAlertSeen == nil {
		a.indAlertSeen = map[int64]bool{}
	}
	s := a.evalIndAlertSeries(al, kind, bars, false)
	last := len(bars) - 1
	a.indAlertSeen[al.ID] = true
	if al.Cond != "cond" && al.Cond != "call" {
		a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
	}
}

func (a *application) seedIndicatorAlerts(sym, iv string, bars []market.Bar) {
	for i := range a.set.Alerts {
		al := &a.set.Alerts[i]
		if al.Active && al.IndKind != "" && al.Symbol == sym && (al.Interval == "" || al.Interval == iv) {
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
		if !al.Active || al.IndKind == "" || al.Symbol != sym || (al.Interval != "" && al.Interval != iv) {
			continue
		}
		kind, ok := kindOf(al.IndKind)
		if !ok || kind.broken != "" {
			continue
		}
		s := a.evalIndAlertSeries(al, kind, bars, closed)
		if !a.indAlertSeen[al.ID] {
			a.indAlertSeen[al.ID] = true
			if al.Cond != "cond" && al.Cond != "call" {
				a.indAlertPrev[al.ID] = s.at(al.IndItem, last)
			}
			continue
		}
		triggered, extraMsg := false, ""
		switch al.Cond {
		case "cond":
			if s.vm != nil && al.IndItem >= 0 && al.IndItem < len(s.vm.AlertVals) && last < len(s.vm.AlertVals[al.IndItem]) {
				if pine.Truth(s.vm.AlertVals[al.IndItem][last]) && al.LastBarT != barT {
					triggered = true
					if kind.script != nil && al.IndItem < len(kind.script.Alerts) {
						extraMsg = kind.script.Alerts[al.IndItem].Message
					}
				}
			}
		case "call":
			if s.vm != nil && len(s.vm.AlertCalls) > 0 {
				ac := s.vm.AlertCalls[len(s.vm.AlertCalls)-1]
				if ac.Bar == last && (!ac.CloseOnly || closed) && al.LastBarT != barT {
					triggered, extraMsg = true, ac.Message
				}
			}
		default:
			cur := s.at(al.IndItem, last)
			prev, hasPrev := a.indAlertPrev[al.ID]
			a.indAlertPrev[al.ID] = cur
			if hasPrev && !math.IsNaN(prev) && !math.IsNaN(cur) && prev != cur && al.crossed(prev, cur) {
				if al.Once || al.TriggeredAt == 0 || now.Sub(time.UnixMilli(al.TriggeredAt)) >= alertCooldown {
					triggered = true
				}
			}
		}
		if !triggered {
			continue
		}
		al.TriggeredAt, al.LastBarT = now.UnixMilli(), barT
		if al.Once {
			al.Active = false
		}
		saved = true
		a.fireAlert(*al, bars[last].C, barT, extraMsg, now)
	}
	if saved {
		a.save()
	}
}

// quotedSymbols are the markets whose prices are followed: the watchlist's,
// those an alert watches, and the tabs' — the ones not shown too, whose
// strips keep up with the stream.
func (a *application) quotedSymbols() []string {
	list := a.watchedSymbols()
	for _, s := range append(a.activeAlertSymbols(), a.tabSymbols()...) {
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
func (a *application) alertsButton(c *ui.Context, t *ui.Theme, k palette) {
	pad := float32(10)
	if a.bar.fold >= foldWords {
		pad = 7
	}
	b := ui.Row(c.Key("alerts")).Height(28).Padding(0, pad).Gap(6).Shrink(0).AlignItems(ui.Center).Radius(4).Cursor(ui.CursorPointer).
		Label(lang.T("警报")).Tooltip(lang.T("价格警报（Alt+A）"))
	switch {
	case a.alertsOpen:
		b.Background(k.chosen)
	case b.Hovered():
		b.Background(k.hover)
	}
	b.Children(func() {
		ui.Icon(c, alarmIcon).Size(18, 18).TextColor(t.Text)
		if a.bar.fold < foldWords {
			fixedText(c, ui.Span{Text: lang.T("警报"), Size: 13.5, Weight: 500, Color: t.Text})
		}
		if n := a.activeAlertCount(); n > 0 {
			pill(c, strconv.Itoa(n), k.amber, 16)
		}
	})
	if b.Clicked() {
		a.openAlerts(0)
	}
}

// alertForm is the alerts dialog's form for a new one, or for alert
// editID's, as typed. Its channels stay from one alert to the next.
type alertForm struct {
	symbol, target, cond, price, note string
	repeat                            bool // fires every time, not once
	noToast, noDesktop, hook          bool
	webhook                           string
	expiry                            string // a key of alertExpiries, or "keep" the alert's own
	editID                            int64
	err                               string
	focus                             bool
}

var alertExpiries = []option{{"", "永不过期"}, {"1d", "24 小时后"}, {"7d", "7 天后"}, {"30d", "30 天后"}}

var alertExpiryDays = map[string]int{"1d": 1, "7d": 7, "30d": 30}

// fill puts what f says of every alert into al: its message, how often it
// fires, how it tells and when it expires; or says what is wrong.
func (f *alertForm) fill(al *priceAlert, now time.Time) bool {
	al.Note, al.Once = strings.TrimSpace(f.note), !f.repeat
	al.NoToast, al.NoDesktop = f.noToast, f.noDesktop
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
	if price <= 0 && len(a.bars) > 0 {
		price = a.bars[len(a.bars)-1].C
	}
	text := ""
	if price > 0 {
		text = a.priceText(a.symbol, a.roundPrice(a.symbol, price))
	}
	a.alertsOpen = true
	f := a.af
	a.af = alertForm{symbol: a.symbol, target: "price", cond: cmp.Or(f.cond, "cross"), repeat: f.repeat, price: text, focus: true,
		noToast: f.noToast, noDesktop: f.noDesktop, hook: f.hook, webhook: f.webhook}
}

// editAlert opens the alerts with al in the form, to change.
func (a *application) editAlert(al priceAlert) {
	f := a.af
	a.af = alertForm{symbol: al.Symbol, target: "price", cond: cmp.Or(al.Cond, "cross"), repeat: !al.Once, note: al.Note,
		noToast: al.NoToast, noDesktop: al.NoDesktop, hook: al.Webhook != "", webhook: cmp.Or(al.Webhook, f.webhook),
		editID: al.ID, focus: true}
	if al.ExpiresAt > 0 {
		a.af.expiry = "keep"
	}
	switch {
	case al.Cond == "liq":
		a.af.target, a.af.price = "liq", strconv.FormatFloat(al.Price, 'f', -1, 64)
	case al.IndKind == "":
		a.af.price = a.priceText(al.Symbol, al.Price)
	case al.Cond != "cond" && al.Cond != "call":
		a.af.price = strconv.FormatFloat(al.Price, 'f', -1, 64)
		if k, ok := kindOf(al.IndKind); ok {
			a.af.price = a.valueText(k, al.Price)
		}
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
	if binancePerp(sym) {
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
	f := &a.af
	f.target, f.err = target, ""
	if target == "liq" {
		f.price = strconv.Itoa(deriv.LargeLiquidation)
		return
	}
	if target == "price" || target == "" {
		f.target = "price"
		if len(a.bars) > 0 {
			p := a.bars[len(a.bars)-1].C
			f.price = a.priceText(f.symbol, a.roundPrice(f.symbol, p))
		}
		return
	}
	kindTag, rest, _ := strings.Cut(target, ":")
	idStr, itemStr, _ := strings.Cut(rest, ":")
	indID, _ := strconv.ParseInt(idIDOrZero(idStr), 10, 64)
	itemIdx, _ := strconv.Atoi(itemStr)
	ind := a.indicatorByID(indID)
	if ind == nil {
		f.target = "price"
		return
	}
	kind, ok := kindOf(ind.Kind)
	if !ok {
		f.target = "price"
		return
	}
	switch kindTag {
	case "cond":
		if kind.script != nil && itemIdx >= 0 && itemIdx < len(kind.script.Alerts) && f.note == "" {
			f.note = kind.script.Alerts[itemIdx].Message
		}
	case "plot":
		s := a.seriesFor(ind)
		if bars, _ := a.displayBars(); len(bars) > 0 {
			if v := s.at(itemIdx, len(bars)-1); !math.IsNaN(v) && !math.IsInf(v, 0) {
				f.price = a.valueText(kind, v)
			}
		}
	}
}

func idIDOrZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// alertsDialog is the alerts: the form for a new one over the list of them.
func (a *application) alertsDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.alertsOpen {
		return
	}
	_, wh := c.Size()
	f := &a.af
	dialogBase(c.Key("alerts-dialog"), &a.alertsOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(660).Height(min(720, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("价格警报"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "价格警报", "关闭警报", func() { a.alertsOpen = false })
			a.alertFormView(c, t, k, f)
			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)
			a.alertList(c, t, k, f)
		})
	})
}

// pill is a short text on a tint of its color, h high: a count, a state.
func pill(c *ui.Context, text string, col ui.Color, h float32) {
	ui.Row(c).Height(h).PaddingX(h/2 - 2).Radius(h / 2).Shrink(0).AlignItems(ui.Center).Background(col.Alpha(0.14)).Children(func() {
		ui.Text(c, text).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(col).SingleLine()
	})
}

// formLabel is the name before a field of a dialog's form, the names one
// width so the fields line up.
func formLabel(c *ui.Context, t *ui.Theme, text string) {
	w := float32(32)
	if lang.English() {
		w = 64
	}
	ui.Text(c, lang.T(text)).FontSize(12).TextColor(t.TextMuted).Width(w).Shrink(0).SingleLine()
}

func (a *application) alertFormView(c *ui.Context, t *ui.Theme, k palette, f *alertForm) {
	editing, editingOK := a.editedAlert()
	if f.editID != 0 && !editingOK {
		f.editID = 0
	}
	targets := a.alertTargets(f.symbol)
	if f.target == "" || !slices.ContainsFunc(targets, func(o option) bool { return o.key == f.target }) {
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
	ui.Column(c).FillWidth().Shrink(0).Padding(4, 20, 16, 20).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Height(32).Gap(10).AlignItems(ui.Center).Children(func() {
			formLabel(c, t, "品种")
			a.symIcon(c, f.symbol, 20)
			base, _ := a.names(f.symbol)
			ui.RichText(c, ui.Span{Text: base, Size: 14, Weight: 600}, ui.Span{Text: a.after(f.symbol), Size: 12, Color: t.TextMuted}).SingleLine().MinWidth(0).Shrink(1)
			ui.Box(c).Grow(1)
			if editingOK {
				formLabel(c, t, "监控")
				what := cmp.Or(editing.IndLabel, lang.T("最新价"))
				if liq {
					what = lang.T("大额爆仓")
				}
				ui.Text(c, what).FontSize(13).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1).Width(210)
			} else if len(targets) > 1 {
				formLabel(c, t, "监控")
				a.dropdown(c, "alert-target", targets, f.target, func(v string) { a.pickAlertTarget(v) }).Width(210).MinWidth(160).Label(lang.T("监控对象"))
			} else if q, ok := a.quotes[f.symbol]; ok {
				ui.Text(c, lang.F("现价 %s", a.commaPrice(f.symbol, q.Last))).FontSize(12).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine().Shrink(0)
			}
		})
		ui.Row(c).FillWidth().Height(32).Gap(10).AlignItems(ui.Center).Children(func() {
			formLabel(c, t, "条件")
			switch {
			case isCond:
				ui.Text(c, lang.T("满足警报条件")).FontSize(13).TextColor(t.Text).Shrink(0)
				ui.Box(c).Grow(1)
			case liq:
				ui.Text(c, lang.T("单笔爆仓金额不小于阈值（币安每秒只推一笔）")).FontSize(13).TextColor(t.Text).Shrink(1).MinWidth(0)
				ui.Box(c).Grow(1)
			default:
				conds := []tradeOption{{"cross", lang.T("穿过")}, {"up", lang.T("上穿")}, {"down", lang.T("下穿")}}
				if picked, ok := tradeSegments(c, t, k, "alert-cond", conds, f.cond, false); ok {
					f.cond = picked
				}
				ui.Box(c).Width(8)
			}
			formLabel(c, t, "触发")
			curMode := "once"
			if f.repeat {
				curMode = "every"
			}
			if picked, ok := tradeSegments(c, t, k, "alert-mode", []tradeOption{{"once", lang.T("仅一次")}, {"every", lang.T("每次")}}, curMode, false); ok {
				f.repeat = picked == "every"
			}
		})
		ui.Row(c).FillWidth().Height(32).Gap(10).AlignItems(ui.Center).Children(func() {
			if !isCond {
				lbl := "价格"
				switch {
				case threshold:
					lbl = "阈值"
				}
				formLabel(c, t, lbl)
				in := ui.TextInput(c.Key("alert-price"), &f.price).Width(150).Height(32).FontSize(13).FontFeatures("tnum").Background(k.field).Label(lang.T(lbl))
				if f.focus {
					in.Focus()
					f.focus = false
				}
				if in.Submitted() {
					a.later = append(a.later, func() { a.submitAlert() })
				}
			}
			ui.Box(c).Grow(1)
			formLabel(c, t, "过期")
			expiries := alertExpiries
			if f.expiry == "keep" && editingOK {
				expiries = append(slices.Clone(alertExpiries), option{"keep", lang.F("到 %s 为止", a.alertTime(editing.ExpiresAt))})
			}
			a.dropdown(c, "alert-expiry", expiries, f.expiry, func(v string) { f.expiry = v }).Width(180).Label(lang.T("过期时间"))
		})
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Padding(7, 0, 0, 0).Shrink(0).Children(func() { formLabel(c, t, "消息") })
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				msg := ui.TextArea(c.Key("alert-note"), &f.note).FillWidth().Height(56).FontSize(13).Background(k.field).
					Placeholder(lang.T("留空则用默认的警报文字")).Label(lang.T("消息"))
				if isCond && f.focus {
					msg.Focus()
					f.focus = false
				}
				ui.Text(c, lang.F("可用占位符：%s", alertPlaceholders)).FontSize(11).TextColor(t.TextMuted).MinWidth(0)
			})
		})
		ui.Row(c).FillWidth().Height(32).Gap(12).AlignItems(ui.Center).Children(func() {
			formLabel(c, t, "通知")
			toast, desktop := !f.noToast, !f.noDesktop
			ui.Checkbox(c.Key("alert-toast"), &toast, lang.T("弹出提示")).Shrink(0)
			ui.Checkbox(c.Key("alert-desktop"), &desktop, lang.T("桌面通知")).Shrink(0)
			f.noToast, f.noDesktop = !toast, !desktop
			ui.Checkbox(c.Key("alert-hook"), &f.hook, "Webhook").Shrink(0)
			if f.hook {
				ui.TextInput(c.Key("alert-webhook"), &f.webhook).Grow(1).MinWidth(0).Height(32).FontSize(13).Background(k.field).
					Placeholder("https://").Label(lang.T("Webhook 地址"))
			}
		})
		ui.Row(c).FillWidth().Height(32).Gap(10).AlignItems(ui.Center).Children(func() {
			if f.err != "" {
				ui.Text(c, f.err).FontSize(12).TextColor(k.down).SingleLine().MinWidth(0).Shrink(1)
			}
			ui.Box(c).Grow(1)
			if editingOK {
				if ui.Button(c.Key("alert-edit-cancel"), lang.T("取消编辑")).Clicked() {
					a.later = append(a.later, func() { a.openAlerts(0) })
				}
				if ui.PrimaryButton(c.Key("alert-save"), lang.T("保存警报")).Label(lang.T("保存警报")).Clicked() {
					a.later = append(a.later, func() { a.submitAlert() })
				}
			} else if ui.PrimaryButton(c.Key("alert-create"), lang.T("创建警报")).Label(lang.T("创建警报")).Clicked() {
				a.later = append(a.later, func() { a.submitAlert() })
			}
		})
	})
}

// submitAlert keeps the alert the form says, or says what is wrong with it.
func (a *application) submitAlert() {
	f := &a.af
	if f.editID != 0 {
		a.saveEditedAlert()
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
		targets := a.alertTargets(f.symbol)
		lbl := labelOf(targets, f.target)
		kindTag, rest, _ := strings.Cut(f.target, ":")
		idStr, itemStr, _ := strings.Cut(rest, ":")
		indID, _ := strconv.ParseInt(idIDOrZero(idStr), 10, 64)
		itemIdx, _ := strconv.Atoi(itemStr)
		ind := a.indicatorByID(indID)
		if ind == nil {
			f.err = lang.T("指标已不在图表上")
			return
		}
		al := priceAlert{
			Symbol: f.symbol, Interval: a.interval,
			IndKind: ind.Kind, IndParams: encodeIndParams(ind.Params), IndSource: ind.Source,
			IndItem: itemIdx, IndLabel: lbl,
		}
		switch kindTag {
		case "cond", "call":
			al.Cond = kindTag
		default:
			p, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(f.price), ",", ""), 64)
			if err != nil || math.IsNaN(p) || math.IsInf(p, 0) {
				f.err = lang.T("请输入有效的数值")
				return
			}
			al.Cond, al.Price = f.cond, p
		}
		if !f.fill(&al, time.Now()) {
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
	if !f.fill(&al, time.Now()) {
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
	if al.Cond != "cond" && al.Cond != "call" {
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
	if !f.fill(&al, now) {
		return
	}
	if al.expired(now) {
		al.ExpiresAt = 0 // saved past its time: open-ended, as resuming does
	}
	al.Active = true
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
func (a *application) alertList(c *ui.Context, t *ui.Theme, k palette, f *alertForm) {
	var shown []priceAlert
	for _, al := range slices.Backward(a.set.Alerts) {
		if a.set.AlertsEvery || al.Symbol == f.symbol {
			shown = append(shown, al)
		}
	}
	ui.Row(c).FillWidth().Height(44).Shrink(0).Padding(0, 20).Gap(10).AlignItems(ui.Center).Children(func() {
		curFilter := "here"
		if a.set.AlertsEvery {
			curFilter = "all"
		}
		if picked, ok := tradeSegments(c, t, k, "alert-filter", []tradeOption{{"here", lang.T("当前品种")}, {"all", lang.T("全部")}}, curFilter, false); ok {
			a.set.AlertsEvery = picked == "all"
			a.save()
		}
		ui.Box(c).Grow(1)
		ui.Text(c, lang.F("%d 个监控中", a.activeAlertCount())).FontSize(12).TextColor(t.TextMuted).SingleLine()
	})
	if len(shown) == 0 {
		ui.Text(c, lang.T("还没有警报。在价格轴上点 ⊕，或在上面填好价格创建一个")).FontSize(12).TextColor(t.TextMuted).Padding(12, 20)
		return
	}
	ui.Scroll(c.Key("alert-rows")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		for _, al := range shown {
			a.alertRow(c, t, k, al)
		}
	})
}

// alertRow is an alert in the list: its market, a click on which shows it
// on the chart; what it watches for and its note; its state; and buttons
// pausing or resuming it and deleting it.
func (a *application) alertRow(c *ui.Context, t *ui.Theme, k palette, al priceAlert) {
	id := strconv.FormatInt(al.ID, 10)
	ui.Row(c.Key("alert-"+id)).FillWidth().Height(48).Shrink(0).Padding(0, 12, 0, 20).Gap(10).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.6)).Children(func() {
		name := ui.Row(c.Key("alert-sym-" + id)).Width(150).Shrink(0).Height(32).PaddingX(4).Gap(8).Radius(4).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(lang.F("在图表上显示%s", a.alertName(al.Symbol)))
		if name.Hovered() {
			name.Background(k.hover)
		}
		name.Children(func() {
			a.symIcon(c, al.Symbol, 18)
			ui.Text(c, a.alertName(al.Symbol)).FontSize(13).FontWeight(600).SingleLine().MinWidth(0).Shrink(1)
		})
		if name.Clicked() {
			sym, iv := al.Symbol, cmp.Or(al.Interval, a.interval)
			a.later = append(a.later, func() {
				a.alertsOpen = false
				if sym != a.symbol || iv != a.interval {
					a.openSynced(sym, iv)
				}
			})
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			switch {
			case al.IndKind != "" && (al.Cond == "cond" || al.Cond == "call"):
				ui.RichText(c, ui.Span{Text: al.IndLabel, Size: 13, Weight: 600}).SingleLine()
			case al.IndKind != "":
				valText := strconv.FormatFloat(al.Price, 'f', -1, 64)
				if kind, ok := kindOf(al.IndKind); ok {
					valText = a.valueText(kind, al.Price)
				}
				ui.RichText(c,
					ui.Span{Text: al.IndLabel + " ", Size: 13, Weight: 600},
					ui.Span{Text: lang.T(labelOf(alertConds, al.Cond)) + " ", Size: 13, Color: t.TextMuted},
					ui.Span{Text: valText, Size: 13, Weight: 600, Features: "tnum"}).SingleLine()
			default:
				ui.RichText(c, ui.Span{Text: lang.T(labelOf(alertConds, al.Cond)) + " ", Size: 13, Color: t.TextMuted},
					ui.Span{Text: a.alertLevel(al), Size: 13, Weight: 600, Features: "tnum"}).SingleLine()
			}
			sub := lang.T(map[bool]string{true: "仅一次", false: "每次"}[al.Once])
			if al.Interval != "" {
				if iv, ok := intervalOf(al.Interval); ok {
					sub = iv.name() + " · " + sub
				}
			}
			spans := []ui.Span{{Text: sub, Size: 11, Color: t.TextMuted}}
			if al.WebhookErr != "" {
				spans = append(spans, ui.Span{Text: " · " + lang.F("Webhook 失败：%s", al.WebhookErr), Size: 11, Color: k.down})
			}
			rest := ""
			if al.ExpiresAt > 0 {
				rest += " · " + lang.F("到 %s 为止", a.alertTime(al.ExpiresAt))
			}
			if al.Webhook != "" && al.WebhookErr == "" {
				rest += " · Webhook"
			}
			if al.Note != "" {
				rest += " · " + strings.Join(strings.Fields(al.Note), " ")
			}
			spans = append(spans, ui.Span{Text: rest, Size: 11, Color: t.TextMuted})
			ui.RichText(c, spans...).SingleLine().MinWidth(0)
		})
		text, col := lang.T("监控中"), k.accent
		expired := al.expired(time.Now())
		switch {
		case !al.Active && al.TriggeredAt > 0 && (al.Once || !expired):
			text, col = lang.F("已触发 %s", a.alertTime(al.TriggeredAt)), k.amber
		case expired:
			text, col = lang.T("已过期"), t.TextMuted
		case !al.Active:
			text, col = lang.T("已暂停"), t.TextMuted
		}
		pill(c, text, col, 20)
		if ui.Button(c.Key("alert-edit-"+id), lang.T("编辑")).Label(lang.T("编辑这个警报")).Clicked() {
			a.later = append(a.later, func() { a.editAlert(al) })
		}
		pause := map[bool]string{true: "暂停", false: "恢复"}[al.Active]
		if ui.Button(c.Key("alert-toggle-"+id), lang.T(pause)).Label(lang.F("%s这个警报", lang.T(pause))).Clicked() {
			a.later = append(a.later, func() {
				a.changeAlerts(func(as []priceAlert) []priceAlert {
					for i := range as {
						if as[i].ID == al.ID {
							as[i].Active = !as[i].Active
							if as[i].Active && as[i].expired(time.Now()) {
								as[i].ExpiresAt = 0 // resumed past its time: open-ended
							}
						}
					}
					return as
				})
			})
		}
		del := ui.ButtonBase(c.Key("alert-del-"+id)).Size(28, 28).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).
			Label(lang.T("删除警报")).Tooltip(lang.T("删除警报"))
		if del.Hovered() {
			del.Background(k.hover)
		}
		if del.Children(func() { ui.Icon(c, trashIcon).Size(15, 15).TextColor(t.TextMuted) }).Clicked() {
			a.later = append(a.later, func() {
				a.changeAlerts(func(as []priceAlert) []priceAlert {
					return slices.DeleteFunc(as, func(x priceAlert) bool { return x.ID == al.ID })
				})
			})
		}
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
func (a *application) plusButton(c *ui.Context, k palette, hx, hy float32, over bool) {
	inPlot := over && hx >= 0 && hx < a.plotW && hy >= 0 && hy < a.plotH && a.shown.hi > a.shown.lo
	mine := a.plus.cell == a.cell
	held := mine && (a.plus.hovered || a.plus.menu) // where it was, at the price it was
	switch {
	case a.plus.menu && !mine:
		return
	case inPlot && !held:
		a.plus.cell, a.plus.y, a.plus.price = a.cell, hy, a.roundPrice(a.symbol, a.shown.at(hy, a.axis))
	case !held:
		return
	}
	const size = 20
	b := ui.ButtonBase(c.Key("price-plus")).Absolute().Left(a.plotW-size-4).Top(min(max(a.plus.y-size/2, 0), a.plotH-size)).
		Size(size, size).Center().Radius(size/2).Cursor(ui.CursorPointer).Background(k.bg).Border(1, k.line).
		Label(lang.T("在这个价格添加警报或水平线")).Tooltip(lang.T("在这个价格添加警报或水平线"))
	a.plus.hovered = b.Hovered()
	ink := k.text
	if a.plus.hovered || a.plus.menu {
		b.Background(k.label)
		ink = k.onLabel
	}
	b.Children(func() { ui.Icon(c, plusIcon).Size(12, 12).TextColor(ink) })
	if b.Clicked() {
		a.plus.menu = !a.plus.menu
	}
	price, sym, cl := a.plus.price, a.symbol, a.cell
	ui.Popover(c, b, &a.plus.menu, func() {
		ui.Column(c).Width(240).Padding(4).Gap(2).Children(func() {
			text := a.commaPrice(sym, price)
			if menuItem(c, k, "plus-alert", alarmIcon, lang.F("在 %s 添加警报", text)) {
				a.plus.menu = false
				a.later = append(a.later, func() {
					a.on(cl, func() { a.addAlert(priceAlert{Symbol: sym, Price: price, Cond: "cross", Once: true}) })
				})
			}
			if menuItem(c, k, "plus-hline", hlineIcon, lang.F("在 %s 画水平线", text)) {
				a.plus.menu = false
				a.later = append(a.later, func() { a.on(cl, func() { a.addHLine(price) }) })
			}
		})
	})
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
func menuItem(c *ui.Context, k palette, key string, icon *ui.SVG, text string) bool {
	row := ui.Row(c.Key(key)).FillWidth().Height(32).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(4).Cursor(ui.CursorPointer).Label(text)
	if row.Hovered() {
		row.Background(k.hover)
	}
	row.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(k.text)
		ui.Text(c, text).FontSize(13).FontFeatures("tnum").TextColor(k.text).SingleLine()
	})
	return row.Clicked()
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
		if yy := y(al.Price); al.Active && al.IndKind == "" && al.Cond != "liq" && al.Symbol == a.symbol && yy >= plot.Y && yy <= plot.Y+plot.H {
			out = append(out, al.Price)
		}
	}
	return out
}

// alertInk is the text on an alert's amber label: dark, which white on
// the light theme's amber is too faint against (2.2:1).
var alertInk = ui.Hex("#131722")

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
