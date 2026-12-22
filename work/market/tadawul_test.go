package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCNBC answers as CNBC's chart service did on 2026-12-21, after the
// session, whatever the window asked: Aramco's days of December to the
// 20th (a session late), its weeks to the one of the 20th, its 5-minute
// bars of the 21st; TASI's minutes of the 21st, the first three and the
// last; 9618's two days, one of negotiated deals only. With fail, its first
// answer is a 503.
type fakeCNBC struct {
	mu    sync.Mutex
	fail  bool
	asked []string
}

func (f *fakeCNBC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL.Path)
	fail := f.fail
	f.fail = false
	f.mu.Unlock()
	if fail {
		http.Error(w, "Backend fetch failed", http.StatusServiceUnavailable)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 6 || parts[5] != "EST5EDT.json" {
		http.NotFound(w, r)
		return
	}
	if parts[0] == "9618-SA" {
		w.Write([]byte(`{"barData":{"priceBars":[` +
			`{"open":"5.7800","high":"5.8100","low":"5.7700","close":"5.8000","volume":14910,"tradeTimeinMills":1745298000000},` +
			`{"open":"-9999401.0000","high":"-9999401.0000","low":"-9999401.0000","close":"5.8000","volume":0,"tradeTimeinMills":1745384400000}]}}`))
		return
	}
	body, err := os.ReadFile("testdata/tadawul_" + strings.TrimPrefix(strings.TrimSuffix(parts[0], "-SA"), ".") + "_" + parts[1] + ".json")
	if err != nil {
		w.Write([]byte(`{"barData":{"priceBars":[]}}`))
		return
	}
	w.Write(body)
}

func newFakeCNBC(t *testing.T) (*fakeCNBC, Tadawul) {
	f := &fakeCNBC{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, Tadawul{HTTP: srv.Client(), Base: srv.URL}
}

func riyadhTimes(bars []Bar) []string {
	var out []string
	for _, b := range bars {
		out = append(out, time.UnixMilli(b.T).In(riyadh).Format("01-02 15:04"))
	}
	return out
}

// CNBC stamps each minute 15 minutes late: TASI's minutes open at 10:00,
// the closing auction's and the trade at last's end the day at 15:19, and
// the prints after it, the index's close, fall in that last minute.
func TestTadawulMinutesMovedBack(t *testing.T) {
	_, f := newFakeCNBC(t)
	bars, err := f.Klines(context.Background(), "TADAWUL:TASI", "1m", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	times := riyadhTimes(bars)
	if times[0] != "12-21 10:00" || bars[0].O != 9963.45 || times[len(times)-1] != "12-21 15:19" || bars[len(bars)-1].C != 9890 {
		t.Fatalf("minutes %v, first %+v, last %+v", times, bars[0], bars[len(bars)-1])
	}
}

// Hours run from 10:00, the last from 15:00 to the end of the trade at last.
func TestTadawulHours(t *testing.T) {
	_, f := newFakeCNBC(t)
	bars, err := f.Klines(context.Background(), "TADAWUL:2222", "1h", 0, 300)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(riyadhTimes(bars), ","); got != "12-21 10:00,12-21 11:00,12-21 12:00,12-21 13:00,12-21 14:00,12-21 15:00" {
		t.Fatalf("hours %s", got)
	}
	if last := bars[len(bars)-1]; last.C != 26.24 {
		t.Fatalf("last hour %+v", last)
	}
}

// CNBC's days come a session late: the 21st is made of its 5-minute bars,
// and so is the week it ends, which opens on Sunday the 20th; the quote
// moves from the 20th's close.
func TestTadawulDaysWeeksAndQuote(t *testing.T) {
	_, f := newFakeCNBC(t)
	ctx := context.Background()
	days, err := f.Klines(ctx, "TADAWUL:2222", "1d", 0, 300)
	if err != nil {
		t.Fatal(err)
	}
	n := len(days)
	if got := riyadhTimes(days[n-2:]); got[0] != "12-20 10:00" || got[1] != "12-21 10:00" || days[n-2].C != 26.14 || days[n-1].C != 26.24 || days[n-1].H != 26.28 {
		t.Fatalf("days %v %+v", got, days[n-2:])
	}
	weeks, err := f.Klines(ctx, "TADAWUL:2222", "1w", 0, 300)
	if err != nil {
		t.Fatal(err)
	}
	w := weeks[len(weeks)-1]
	if at := time.UnixMilli(w.T).In(riyadh); at.Weekday() != time.Sunday || at.Format("01-02 15:04") != "12-20 10:00" || w.O != 26.06 || w.C != 26.24 || w.H != 26.28 {
		t.Fatalf("this week %s %+v", at, w)
	}
	for i := 1; i < len(weeks); i++ {
		if weeks[i].T <= weeks[i-1].T {
			t.Fatalf("weeks %v", riyadhTimes(weeks))
		}
	}
	q, err := f.Quotes(ctx, []string{"TADAWUL:2222"})
	if err != nil || len(q) != 1 || q[0].Open != 26.14 || q[0].Last != 26.24 {
		t.Fatalf("quote %+v, %v", q, err)
	}
}

// A day of negotiated deals only has its close: CNBC writes -9999401 for
// the prices it lacks, and the day is drawn at its close.
func TestTadawulMissingPrices(t *testing.T) {
	_, f := newFakeCNBC(t)
	bars, err := f.Klines(context.Background(), "TADAWUL:9618", "1d", 1745400000000, 10)
	if err != nil || len(bars) != 2 {
		t.Fatalf("%+v, %v", bars, err)
	}
	if b := bars[1]; b.O != 5.8 || b.H != 5.8 || b.L != 5.8 || b.C != 5.8 {
		t.Fatalf("day of deals %+v", b)
	}
}

// A 503 is asked again at another address: CNBC's cache fails the same one
// for a while.
func TestTadawulRetriesAnotherAddress(t *testing.T) {
	fake, f := newFakeCNBC(t)
	fake.fail = true
	if _, err := f.Klines(context.Background(), "TADAWUL:9618", "1d", 1745400000000, 10); err != nil {
		t.Fatal(err)
	}
	if len(fake.asked) != 2 || fake.asked[0] == fake.asked[1] {
		t.Fatalf("asked %v", fake.asked)
	}
}

// The list has the Main Market's and Nomu's stocks and REITs as OpenBar
// names them, in riyals; TASI is CNBC's .TASI.
func TestParseTadawulList(t *testing.T) {
	body, err := os.ReadFile("testdata/tadawul_list.json")
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseTadawulList(body)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, in := range list {
		got = append(got, in.ID+" "+in.Name+" "+in.Currency)
	}
	want := []string{"TADAWUL:2222 Saudi Arabian Oil Company SAR", "TADAWUL:1120 Al Rajhi Banking and Investment Corporation SAR",
		"TADAWUL:9618 Al-Fakhera Men's Tailoring Company SAR", "TADAWUL:4330 Riyad REIT Fund SAR"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("list %q", got)
	}
	if in, ok := InstrumentOf("TADAWUL:TASI"); !ok || !in.Index || in.Ticker != ".TASI" {
		t.Fatalf("TASI %+v", in)
	}
	if in, ok := InstrumentOf("TADAWUL:2222"); !ok || in.Ticker != "2222-SA" || in.Minutes() != 320 {
		t.Fatalf("2222 %+v", in)
	}
}
