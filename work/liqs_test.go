package main

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/deriv"
	"candle/market"
)

// fakeLiqs is a perpetual's liquidation stream: what the test sends on it.
type fakeLiqs struct{ in chan market.ForceOrder }

func (f fakeLiqs) StreamForceOrders(ctx context.Context, _ string, fn func(market.ForceOrder)) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case o := <-f.in:
			fn(o)
		}
	}
}

// 订单流 › 爆仓 on BTCUSDT.P's minute bars: added from the list, it follows
// the liquidations, keeping those come in time once each; the pane has each
// bar's, longs' below zero, from the bar the stream began in; the legend
// has the pace in 15s, 1m and 5m buckets. A 大额爆仓 alert fires on one as
// large as its threshold, and follows its market with no pane.
func TestLiquidationPane(t *testing.T) {
	a := perpApp()
	a.open("BTCUSDT.P", "1m")
	a.loading, a.bars, a.stream = false, fakeBars(600, 60_000), live
	feed := fakeLiqs{make(chan market.ForceOrder)}
	a.liqsOf = func(sym string) (liqSource, bool) { return feed, binancePerp(sym) }
	posts := make(chan func(), 64)
	a.post = func(f func()) { posts <- f }
	a.spawn = func(f func()) { go f() }
	var desk []string
	a.notifyDesktop = func(_, body string) { desk = append(desk, body) }
	tt := newTester(a, true)
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("爆仓")
	tt.Frame()
	click(t, tt, "添加 LIQ")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	f := a.liqs["BTCUSDT.P"]
	if f == nil {
		t.Fatal("no stream followed")
	}
	now := time.Now().UnixMilli()
	price := a.bars[599].C
	// send tells of o, and runs what comes in after till it is quiet: the
	// watchlist's work comes in too.
	send := func(o market.ForceOrder) {
		t.Helper()
		feed.in <- o
		for quiet := false; !quiet; {
			select {
			case fn := <-posts:
				fn()
			case <-time.After(100 * time.Millisecond):
				quiet = true
			}
		}
		tt.Frame()
	}
	// Within the newest bar, which a new minute may have begun just now.
	recent := func(ago int64) int64 { return max(now-ago, a.bars[599].T) }
	long := market.ForceOrder{Symbol: "BTCUSDT.P", T: recent(2000), Sell: true, Price: price, Qty: 300_000 / price}
	send(long)
	send(long)                                                                                       // again: one
	send(market.ForceOrder{Symbol: "BTCUSDT.P", T: now - 120_000, Price: price, Qty: 1})             // too late
	send(market.ForceOrder{Symbol: "BTCUSDT.P", T: recent(1000), Price: price, Qty: 20_000 / price}) // a short's
	if len(f.list) != 2 || f.rev != 2 {
		t.Fatalf("kept %d: %+v", len(f.list), f.list)
	}
	ind := &a.indicators[len(a.indicators)-1]
	s := a.seriesFor(ind)
	if math.Abs(s.at(0, 599)-20_000) > 1e-6 || math.Abs(s.at(1, 599)+300_000) > 1e-6 {
		t.Fatalf("the newest bar: shorts %v, longs %v", s.at(0, 599), s.at(1, 599))
	}
	if !math.IsNaN(s.at(0, 590)) {
		t.Fatalf("a bar before the stream began: %v", s.at(0, 590))
	}
	if !tt.HasText("活跃") || !tt.HasText("15s ") {
		t.Fatal("no pace in the legend")
	}
	// A cascade: the newest 15 seconds five times the median of those before,
	// counted from the clock the legend reads as it draws, not from when the
	// test began: those seconds may have passed into the bucket before.
	at := time.Now().UnixMilli()
	for i := int64(1); i <= 4; i++ {
		f.list = append([]deriv.Liquidation{{ID: "x", T: at/15_000*15_000 - i*15_000, Long: true, Price: price, Qty: 1, Notional: 20_000}}, f.list...)
	}
	f.list = append(f.list, deriv.Liquidation{ID: "y", T: at, Long: true, Price: price, Qty: 1, Notional: 300_000})
	f.rev++
	a.cell.repaintData()
	tt.Frame()
	if !tt.HasText("连环") {
		t.Fatal("no cascade")
	}
	shot(t, tt, "liq-pane")

	// 大额爆仓, from the alerts dialog.
	a.openAlerts(0)
	tt.Frame()
	a.pickAlertTarget("liq")
	tt.Frame()
	if !tt.HasText("单笔爆仓金额不小于阈值（币安每秒只推一笔）") || a.af.price != "250000" {
		t.Fatalf("the form: %q", a.af.price)
	}
	click(t, tt, "创建警报")
	if n := len(a.set.Alerts); n != 1 || a.set.Alerts[0].Cond != "liq" || a.set.Alerts[0].Price != 250_000 {
		t.Fatalf("alerts: %+v", a.set.Alerts)
	}
	shot(t, tt, "liq-alert")
	a.alertsOpen = false
	send(market.ForceOrder{Symbol: "BTCUSDT.P", T: now - 500, Price: price, Qty: 100_000 / price})
	if len(desk) != 0 {
		t.Fatalf("fired under the threshold: %v", desk)
	}
	send(market.ForceOrder{Symbol: "BTCUSDT.P", T: now - 400, Sell: true, Price: price, Qty: 260_000 / price})
	if len(desk) != 1 || !strings.Contains(desk[0], "多头爆仓 $260.00K") || a.set.Alerts[0].Active {
		t.Fatalf("fired: %v, active %v", desk, a.set.Alerts[0].Active)
	}
	// With the pane gone and the alert fired, the stream stops; an alert
	// watching keeps it going with no pane.
	a.deleteIndicator(ind.ID)
	tt.Frame()
	if a.liqs["BTCUSDT.P"] != nil {
		t.Fatal("followed with nothing reading it")
	}
	a.set.Alerts[0].Active = true
	a.save()
	tt.Frame()
	if a.liqs["BTCUSDT.P"] == nil {
		t.Fatal("an alert watching, not followed")
	}
}
