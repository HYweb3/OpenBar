package market

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakePSX answers as the PSX's Data Portal does, from what it answered on
// 2026-12-21: its page carries key, and its data answers only the requests
// carrying it in X-Req-Id, 403 and nothing else to the others. trades, when
// set, stands for the last session's trades.
type fakePSX struct {
	mu     sync.Mutex
	key    string
	pages  int
	asked  map[string]int // by path
	trades []byte
}

func (f *fakePSX) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked[r.URL.Path]++
	file := map[string]string{"/timeseries/int/HBL": "psx_int_HBL.json", "/timeseries/eod/HBL": "psx_eod_HBL.json",
		"/historical": "psx_historical_HBL.html", "/symbols": "psx_symbols.json"}[r.URL.Path]
	switch {
	case r.URL.Path == "/":
		f.pages++
		page, _ := os.ReadFile("testdata/psx_page.html")
		w.Write(regexp.MustCompile(`"_k":"[^"]*"`).ReplaceAll(page, []byte(`"_k":"`+f.key+`"`)))
	case file == "":
		http.NotFound(w, r)
	case r.Header.Get("X-Req-Id") != f.key || r.Header.Get("X-Requested-With") != "XMLHttpRequest":
		w.WriteHeader(http.StatusForbidden)
	case r.URL.Path == "/historical" && (r.Method != http.MethodPost || r.FormValue("symbol") != "HBL"):
		http.Error(w, "", http.StatusBadRequest)
	case r.URL.Path == "/timeseries/int/HBL" && f.trades != nil:
		w.Write(f.trades)
	default:
		body, _ := os.ReadFile("testdata/" + file)
		w.Write(body)
	}
}

func newFakePSX(t *testing.T) (*fakePSX, PSX) {
	f := &fakePSX{key: "k1", asked: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, PSX{HTTP: srv.Client(), Base: srv.URL}
}

// psxTrades is the portal's answer of trades: Unix seconds, price, shares.
func psxTrades(trades ...[3]float64) []byte {
	b, _ := json.Marshal(map[string]any{"status": 1, "message": "", "data": trades})
	return b
}

func karachiAt(s string) int64 { return localAt(karachi, s) }

// The portal answers its data only with the key its page carries, which
// changes every few minutes: OpenBar reads it once, and again when the data
// answers 403 (#159).
func TestPSXAsksWithThePagesKey(t *testing.T) {
	f, p := newFakePSX(t)
	ctx := context.Background()
	if _, err := p.Klines(ctx, "PSX:HBL", "1d", 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Klines(ctx, "PSX:HBL", "1h", 0, 5); err != nil || f.pages != 1 {
		t.Fatalf("the page read %d times, %v", f.pages, err)
	}
	f.mu.Lock()
	f.key = "k2"
	f.mu.Unlock()
	if bars, err := p.Klines(ctx, "PSX:HBL", "1d", 0, 5); err != nil || len(bars) != 5 || f.pages != 2 {
		t.Fatalf("after the key changed: %d bars, the page read %d times, %v", len(bars), f.pages, err)
	}
}

// Days come from the table of /historical, each opening at 9:15 in Karachi;
// the page before a day holds the days before it; a week is its days'.
func TestPSXDays(t *testing.T) {
	_, p := newFakePSX(t)
	ctx := context.Background()
	days, err := p.Klines(ctx, "PSX:HBL", "1d", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := times(days, karachi); len(got) != 10 || got[0] != "12-07 09:15" || got[9] != "12-18 09:15" {
		t.Fatalf("days: %v", got)
	}
	if last := days[9]; last != (Bar{T: karachiAt("2026-12-18 09:15"), O: 288.44, H: 289.29, L: 286.50, C: 288.52, V: 336418}) {
		t.Fatalf("Dec 18: %+v", last)
	}
	if older, _ := p.Klines(ctx, "PSX:HBL", "1d", days[9].T-1, 2); !slices.Equal(times(older, karachi), []string{"12-16 09:15", "12-17 09:15"}) {
		t.Fatalf("the page before Dec 18: %v", times(older, karachi))
	}
	weeks, err := p.Klines(ctx, "PSX:HBL", "1w", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Dec 14 to 18: its Monday's open, the five days' high, low and volume, Friday's close.
	if w := weeks[len(weeks)-1]; len(weeks) != 2 || w != (Bar{T: karachiAt("2026-12-14 09:15"), O: 287.50, H: 291, L: 285.12, C: 288.52, V: 3353289}) {
		t.Fatalf("weeks: %+v", weeks)
	}
}

// Hours are made of the last session's trades from the open of each part of
// the day: a Friday's from 9:15 to noon and from 14:30, after the prayers; a
// Thursday's from 9:30, the trades before the open in the first and after
// the close (the post-close session's) in the last.
func TestPSXHours(t *testing.T) {
	f, p := newFakePSX(t)
	ctx := context.Background()
	hours, err := p.Klines(ctx, "PSX:HBL", "1h", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := times(hours, karachi); !slices.Equal(got, []string{"12-18 09:15", "12-18 10:15", "12-18 11:15", "12-18 14:30", "12-18 15:30"}) {
		t.Fatalf("Friday's hours: %v", got)
	}
	var r struct{ Data [][3]float64 }
	body, _ := os.ReadFile("testdata/psx_int_HBL.json")
	json.Unmarshal(body, &r)
	var traded, got float64
	for _, d := range r.Data {
		traded += d[2]
	}
	for _, b := range hours {
		got += b.V
	}
	if got != traded || hours[4].C != 288.52 {
		t.Fatalf("hours hold %v shares of %v, close %v", got, traded, hours[4].C)
	}
	sec := func(s string) float64 { return float64(karachiAt(s) / 1000) }
	f.trades = psxTrades([3]float64{sec("2026-12-17 15:40"), 101, 5}, [3]float64{sec("2026-12-17 10:30"), 103, 3},
		[3]float64{sec("2026-12-17 10:29"), 102, 2}, [3]float64{sec("2026-12-17 09:29"), 100, 1})
	thu, err := p.Klines(ctx, "PSX:HBL", "1h", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := times(thu, karachi); !slices.Equal(got, []string{"12-17 09:30", "12-17 10:30", "12-17 14:30"}) ||
		thu[0] != (Bar{T: karachiAt("2026-12-17 09:30"), O: 100, H: 102, L: 100, C: 102, V: 3}) || thu[2].V != 5 {
		t.Fatalf("Thursday's hours: %v %+v", got, thu)
	}
}

// A share's price is its last trade's, its move from the close before: the
// day before the session's once the session is among the days, the last
// day's while it is not.
func TestPSXQuotes(t *testing.T) {
	f, p := newFakePSX(t)
	ctx := context.Background()
	q, err := p.Quotes(ctx, []string{"PSX:HBL"})
	if err != nil || len(q) != 1 || q[0].Last != 288.52 || q[0].Open != 287.30 {
		t.Fatalf("Friday's close: %+v, %v", q, err)
	}
	monday := psxTrades([3]float64{float64(karachiAt("2026-12-21 09:45") / 1000), 290.10, 100})
	f.trades = monday
	if q, err = p.Quotes(ctx, []string{"PSX:HBL"}); err != nil || len(q) != 1 || q[0].Last != 290.10 || q[0].Open != 288.52 {
		t.Fatalf("Monday's session: %+v, %v", q, err)
	}

	// Watch asks for the closes once a session: again when the trades are
	// of another day.
	p.Every = time.Millisecond
	f.mu.Lock()
	f.trades, f.asked = nil, map[string]int{}
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var seen []Ticker
	p.Watch(ctx, []string{"PSX:HBL"}, func(tk Ticker) {
		seen = append(seen, tk)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch len(seen) {
		case 3:
			f.trades = monday
		case 5:
			cancel()
		}
	})
	if n := f.asked["/timeseries/eod/HBL"]; n != 2 || f.asked["/timeseries/int/HBL"] != 5 || seen[2].Open != 287.30 || seen[4].Open != 288.52 {
		t.Fatalf("closes asked %d times for 5 quotes: %+v", n, seen)
	}
}

// The portal's list gives the shares and funds by code and name, the bonds
// and bills left out.
func TestParsePSXList(t *testing.T) {
	body, _ := os.ReadFile("testdata/psx_symbols.json")
	list, err := ParsePSXList(body)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, in := range list {
		ids = append(ids, in.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"PSX:786", "PSX:HBL", "PSX:JSKSE100ETF", "PSX:OGDC"}) {
		t.Fatalf("listed: %v", ids)
	}
	if i := slices.IndexFunc(list, func(in Instrument) bool { return in.ID == "PSX:HBL" }); list[i].Name != "Habib Bank Limited" || list[i].Loc != karachi {
		t.Fatalf("HBL: %+v", list[i])
	}
	if _, err := ParsePSXList([]byte("<!DOCTYPE html><html>")); err == nil {
		t.Fatal("a page taken for the list")
	}
}

// A day of the PSX is shorter on Friday, a day of MOEX at the weekend; their
// days open at 9:15 in Karachi and 6:50 in Moscow.
func TestPSXAndMOEXDays(t *testing.T) {
	psx, _ := InstrumentOf("PSX:HBL")
	moex, _ := InstrumentOf("MOEX:SBER")
	for _, c := range []struct {
		in   Instrument
		at   int64
		want int
	}{
		{psx, karachiAt("2026-12-17 12:00"), 360}, // Thursday, 9:30 to 15:30
		{psx, karachiAt("2026-12-18 12:00"), 285}, // Friday, 9:15 to 12:00 and 14:30 to 16:30
		{psx, karachiAt("2026-12-20 12:00"), 0},
		{moex, localAt(moscow, "2026-12-18 12:00"), 1020}, // 6:50 to 23:50
		{moex, localAt(moscow, "2026-12-20 12:00"), 550},  // Sunday, 9:50 to 19:00
	} {
		if got := c.in.DayMinutes(c.at); got != c.want {
			t.Errorf("%s on %s: %d minutes, want %d", c.in.ID, time.UnixMilli(c.at).In(c.in.Loc).Format("Mon"), got, c.want)
		}
	}
	if got := psx.SessionStart(karachiAt("2026-12-18 14:40")); got != karachiAt("2026-12-18 09:15") {
		t.Errorf("Friday's day opens at %s", time.UnixMilli(got).In(karachi))
	}
	if got := moex.SessionStart(localAt(moscow, "2026-12-18 21:00")); got != localAt(moscow, "2026-12-18 06:50") {
		t.Errorf("MOEX's day opens at %s", time.UnixMilli(got).In(moscow))
	}
}
