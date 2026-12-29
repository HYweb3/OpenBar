package market

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Each of Europe's exchanges names its markets by a prefix of OpenBar's and
// Yahoo's suffix, one to one: from one to the other and back, nothing lost,
// Euronext's four markets apart (#135).
func TestEuropeTickers(t *testing.T) {
	for _, c := range []struct{ id, ticker, currency string }{
		{"EURONEXT:MC", "MC.PA", "EUR"},
		{"EURONEXT:AIR", "AIR.PA", "EUR"},
		{"XAMS:ASML", "ASML.AS", "EUR"},
		{"XAMS:IWDA", "IWDA.AS", "EUR"},
		{"XBRU:ABI", "ABI.BR", "EUR"},
		{"XLIS:EDP", "EDP.LS", "EUR"},
		{"XETR:SAP", "SAP.DE", "EUR"},
		{"XETR:VWCE", "VWCE.DE", "EUR"},
		{"XETR:1N8", "1N8.DE", "EUR"},
		{"LSE:AZN", "AZN.L", "GBX"},
		{"LSE:CSPX", "CSPX.L", "USD"},
		{"LSE:VWRL", "VWRL.L", "GBP"},
		{"LSE:BT-A", "BT-A.L", "GBX"},
		{"SIX:NESN", "NESN.SW", "CHF"},
		{"MIL:RACE", "RACE.MI", "EUR"},
		{"MIL:VWCE", "VWCE.MI", "EUR"},
		{"BME:SAN", "SAN.MC", "EUR"},
		{"BVB:TLV", "TLV.RO", "RON"},
		{"BVB:H2O", "H2O.RO", "RON"},
		{"BVB:TVBETETF", "TVBETETF.RO", "RON"},
		{"BVB:BET", "^BET.RO", "RON"},
		{"BVB:TRP", "TRP.RO", "RON"},
		{"BVB:TEL", "TEL.RO", "RON"},
		{"BVB:M", "M.RO", "RON"},
		{"BVB:WINE", "WINE.RO", "RON"},
		{"XDUB:RYA", "RYA.IR", "EUR"},
		{"XDUB:ISEQ", "^ISEQ", "EUR"},
		{"XOSL:EQNR", "EQNR.OL", "NOK"},
		{"XOSL:OSEBX", "OSEBX.OL", "NOK"},
		{"ATHEX:ETE", "ETE.AT", "EUR"},
		{"ATHEX:GD", "GD.AT", "EUR"},
		{"GPW:XTB", "XTB.WA", "PLN"},
		{"GPW:WIG20", "WIG20.WA", "PLN"},
	} {
		in, ok := InstrumentOf(c.id)
		if !ok || in.Ticker != c.ticker || in.Delay != 15*time.Minute || in.Currency != c.currency || !IsYahoo(c.id) || !IsListed(c.id) {
			t.Errorf("%s: %+v %v", c.id, in, ok)
		}
		for _, q := range []string{c.ticker, strings.ToLower(c.ticker), c.id} {
			if back, ok := EuShare(q); !ok || back.ID != c.id {
				t.Errorf("%q names %q %v, want %s", q, back.ID, ok, c.id)
			}
		}
	}
	for _, q := range []string{"SAP.F", "SAP", "XETR:", "XETR:BT-", "FOO:SAP", "MC.PAR", "7203.T", ".DE", "BET", "BVB:"} {
		if in, ok := EuShare(q); ok {
			t.Errorf("%q names %s", q, in.ID)
		}
	}
	if in, _ := InstrumentOf("XETR:SAP"); in.Name != "思爱普" || in.Venue != "Xetra" {
		t.Errorf("SAP from the catalog: %+v", in)
	}
	if in, ok := EuShare("BET.RO"); !ok || in.ID != "BVB:BET" || !in.Index || in.Name != "布加勒斯特 BET 指数" {
		t.Errorf("BET.RO names %+v %v", in, ok)
	}
}

// Each trades straight from its open to its close on its own clock: Paris,
// Frankfurt, Zurich, Milan and Madrid 9:00 to 17:30, London 8:00 to 16:30,
// Lisbon an hour behind Paris, Bucharest 10:00 to 18:00, Dublin 8:00 to
// 16:30, Oslo 9:00 to 16:20, Athens 10:30 to 17:20 (#211) and Warsaw 9:00 to
// 17:05 (#242); the day lines
// fall on the open, summer and winter alike.
func TestEuropeSessions(t *testing.T) {
	for _, c := range []struct {
		id, zone       string
		opens, minutes int
		four           int
		half           int // minutes past the hour it opens at
	}{
		{"EURONEXT:MC", "Europe/Paris", 9, 510, 3, 0},
		{"XAMS:ASML", "Europe/Amsterdam", 9, 510, 3, 0},
		{"XETR:SAP", "Europe/Berlin", 9, 510, 3, 0},
		{"LSE:AZN", "Europe/London", 8, 510, 3, 0},
		{"XLIS:EDP", "Europe/Lisbon", 8, 510, 3, 0},
		{"SIX:NESN", "Europe/Zurich", 9, 510, 3, 0},
		{"MIL:ENI", "Europe/Rome", 9, 510, 3, 0},
		{"BME:ITX", "Europe/Madrid", 9, 510, 3, 0},
		{"BVB:TLV", "Europe/Bucharest", 10, 480, 2, 0},
		{"BVB:BET", "Europe/Bucharest", 10, 480, 2, 0},
		{"XDUB:RYA", "Europe/Dublin", 8, 510, 3, 0},
		{"XDUB:ISEQ", "Europe/Dublin", 8, 510, 3, 0},
		{"XOSL:EQNR", "Europe/Oslo", 9, 440, 2, 0},
		{"XOSL:OSEBX", "Europe/Oslo", 9, 440, 2, 0},
		{"ATHEX:ETE", "Europe/Athens", 10, 410, 2, 30},
		{"ATHEX:GD", "Europe/Athens", 10, 410, 2, 30},
		{"GPW:XTB", "Europe/Warsaw", 9, 485, 3, 0},
		{"GPW:WIG20", "Europe/Warsaw", 9, 485, 3, 0},
	} {
		in, _ := InstrumentOf(c.id)
		if in.Minutes() != c.minutes {
			t.Errorf("%s trades %d minutes, want %d", c.id, in.Minutes(), c.minutes)
		}
		loc, _ := time.LoadLocation(c.zone)
		for _, day := range []time.Time{time.Date(2026, 1, 14, 15, 0, 0, 0, loc), time.Date(2026, 7, 14, 15, 0, 0, 0, loc)} {
			want := time.Date(day.Year(), day.Month(), day.Day(), c.opens, c.half, 0, 0, loc)
			if got := in.SessionStart(day.UnixMilli()); got != want.UnixMilli() {
				t.Errorf("%s on %s opens %s, want %s", c.id, day.Format("Jan 2"), time.UnixMilli(got).In(loc), want)
			}
		}
		if starts := in.starts(4*time.Hour, 1); len(starts) != c.four || starts[0] != hm(c.opens, c.half) {
			t.Errorf("%s's 4-hour bars open at %v", c.id, starts)
		}
	}
}

// Yahoo's search finds Europe's shares and funds by name, each under its
// exchange's prefix; the US ones as before, other markets left out.
func TestParseSearchEurope(t *testing.T) {
	got, err := parseSearch([]byte(`{"quotes":[
		{"symbol":"NESN.SW","exchange":"EBS","quoteType":"EQUITY","shortname":"NESTLE N"},
		{"symbol":"NSRGY","exchange":"PNK","quoteType":"EQUITY","shortname":"Nestle S.A."},
		{"symbol":"ADYEN.AS","exchange":"AMS","quoteType":"EQUITY","shortname":"ADYEN"},
		{"symbol":"1N8.DE","exchange":"GER","quoteType":"EQUITY","longname":"Adyen N.V."},
		{"symbol":"0YP5.IL","exchange":"IOB","quoteType":"EQUITY","shortname":"ADYEN NV"},
		{"symbol":"CSPX.L","exchange":"LSE","quoteType":"ETF","longname":"iShares Core S&P 500 UCITS ETF USD (Acc)"},
		{"symbol":"SAP.DE","exchange":"GER","quoteType":"OPTION","shortname":"SAP"},
		{"symbol":"TRP.RO","exchange":"BVB","quoteType":"EQUITY","longname":"TeraPlast S.A."},
		{"symbol":"^BET.RO","exchange":"BVB","quoteType":"INDEX","shortname":"BET"},
		{"symbol":"AAPL","exchange":"NMS","quoteType":"EQUITY","shortname":"Apple Inc."}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var ids, names []string
	for _, in := range got {
		ids, names = append(ids, in.ID), append(names, in.Name)
	}
	if want := []string{"SIX:NESN", "XAMS:ADYEN", "XETR:1N8", "LSE:CSPX", "BVB:TRP", "US:AAPL"}; !slices.Equal(ids, want) {
		t.Fatalf("found %v, want %v", ids, want)
	}
	if want := []string{"雀巢", "Adyen", "Adyen N.V.", "iShares 核心标普500 UCITS ETF", "TeraPlast S.A.", "Apple Inc."}; !slices.Equal(names, want) {
		t.Fatalf("named %q, want %q", names, want)
	}
}

// A European market's bars are Yahoo's of its ticker.
func TestYahooEuropeKlines(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		w.Write(chartBody("1d", []int64{1_768_377_600, 1_768_464_000}, []float64{240.5, 242}, []float64{1e6, 2e6}, ""))
	}))
	defer srv.Close()
	bars, err := Yahoo{HTTP: srv.Client(), Base: srv.URL}.Klines(t.Context(), "XETR:SAP", "1d", 0, 2)
	if err != nil || len(bars) != 2 || bars[1].C != 242 {
		t.Fatalf("bars %+v %v", bars, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(asked, "/v8/finance/chart/SAP.DE") {
		t.Fatalf("asked %v, want SAP.DE's chart", asked)
	}
}

// A European market's weeks and months are made of its days, a stray one out
// of them: Yahoo's own week of 21 December has EXUS open at 43.119 (#211).
func TestEuropeWeeksLeaveOutStrayDays(t *testing.T) {
	berlin := euExchanges[6].loc
	var ts []int64
	for _, d := range []int{14, 15, 16, 17, 21, 22, 23} {
		ts = append(ts, time.Date(2026, 12, d, 9, 0, 0, 0, berlin).Unix())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("interval"); got != "1d" {
			t.Errorf("asked for %s bars", got)
		}
		w.Write(chartBody("1d", ts, []float64{39.9, 39.5, 39.05, 39.71, 43.119, 40.54, 40.85}, []float64{9, 9, 9, 9, 0, 9, 9}, ""))
	}))
	defer srv.Close()
	y := Yahoo{HTTP: srv.Client(), Base: srv.URL}
	end := time.Date(2026, 12, 23, 12, 0, 0, 0, berlin).UnixMilli()
	for interval, want := range map[string]Bar{
		"1w": {T: ts[5] * 1000, O: 40.54, H: 40.85, L: 40.54, C: 40.85, V: 18},
		"1M": {T: ts[0] * 1000, O: 39.9, H: 40.85, L: 39.05, C: 40.85, V: 54},
	} {
		bars, err := y.Klines(t.Context(), "XETR:EXUS", interval, end, 3)
		if err != nil || len(bars) == 0 || bars[len(bars)-1] != want {
			t.Errorf("%s: %+v %v, want the last %+v", interval, bars, err, want)
		}
	}
}

// The BVB catalog holds the 276 Bucharest shares Yahoo Finance lists, beside
// the BET ETF: each is a Bucharest share Yahoo carries as a .RO ticker, in
// RON, 15 minutes late, with no ID twice; a searched ticker takes the
// catalog's name.
func TestBucharestCatalog(t *testing.T) {
	seen := map[string]bool{}
	count := 0
	for _, in := range Europe {
		if !strings.HasPrefix(in.ID, "BVB:") {
			continue
		}
		if seen[in.ID] {
			t.Errorf("%s twice in the catalog", in.ID)
		}
		seen[in.ID] = true
		count++
		if in.Ticker != in.Code+".RO" || in.Currency != "RON" || in.Delay != 15*time.Minute || in.Tick != 0.01 {
			t.Errorf("%s: %+v", in.ID, in)
		}
	}
	if count != 277 { // the 276 shares Yahoo Finance lists, and the BET ETF
		t.Errorf("%d BVB markets in the catalog, want 277", count)
	}
	for _, c := range []struct{ q, id, name string }{
		{"TRP.RO", "BVB:TRP", "TeraPlast S.A."},
		{"TEL.RO", "BVB:TEL", "CNTEE Transelectrica SA"},
		{"M.RO", "BVB:M", "Med Life S.A."},
		{"WINE.RO", "BVB:WINE", "Purcari Wineries Public Company Limited"},
	} {
		if in, ok := EuShare(c.q); !ok || in.ID != c.id || in.Name != c.name {
			t.Errorf("%s: %+v %v, want %s %q", c.q, in, ok, c.id, c.name)
		}
	}
}

// Yahoo has no days of the BET index but the newest: they are made of its
// hours, from the open, and its weeks and months of those.
func TestBucharestIndexDaysFromHours(t *testing.T) {
	now := time.Now().In(bucharest)
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, bucharest)
	var times []int64
	var closes []float64
	type bar struct {
		T int64
		C float64
	}
	want := map[string][]bar{}
	periods := map[string]string{}
	for d := end.AddDate(0, 0, -100); d.Before(end); d = d.AddDate(0, 0, 1) {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		open := time.Date(d.Year(), d.Month(), d.Day(), 10, 0, 0, 0, bucharest)
		for h := range 8 {
			times = append(times, open.Add(time.Duration(h)*time.Hour).Unix())
			closes = append(closes, float64(len(times)))
		}
		year, week := d.ISOWeek()
		for interval, period := range map[string]string{"1d": d.Format("01-02"), "1w": fmt.Sprint(year, week), "1M": d.Format("2006-01")} {
			if periods[interval] != period {
				periods[interval] = period
				want[interval] = append(want[interval], bar{T: open.UnixMilli()})
			}
			want[interval][len(want[interval])-1].C = float64(len(times))
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("interval"); got != "1h" {
			t.Errorf("asked for %s bars", got)
		}
		w.Write(chartBody("1h", times, closes, make([]float64, len(times)), ""))
	}))
	defer srv.Close()
	for interval, all := range want {
		bars, err := Yahoo{HTTP: srv.Client(), Base: srv.URL}.Klines(t.Context(), "BVB:BET", interval, end.UnixMilli()-1, 2)
		var got []bar
		for _, b := range bars {
			got = append(got, bar{b.T, b.C})
		}
		if want := all[len(all)-2:]; err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v, want %v", interval, got, err, want)
		}
	}
}
