package market

import (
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
	for _, q := range []string{"SAP.F", "SAP", "XETR:", "XETR:BT-", "FOO:SAP", "MC.PAR", "7203.T", ".DE"} {
		if in, ok := EuShare(q); ok {
			t.Errorf("%q names %s", q, in.ID)
		}
	}
	if in, _ := InstrumentOf("XETR:SAP"); in.Name != "思爱普" || in.Venue != "Xetra" {
		t.Errorf("SAP from the catalog: %+v", in)
	}
}

// Each trades straight from its open to its close on its own clock: Paris,
// Frankfurt, Zurich, Milan and Madrid 9:00 to 17:30, London 8:00 to 16:30,
// Lisbon an hour behind Paris; the day lines fall on the open, summer and
// winter alike.
func TestEuropeSessions(t *testing.T) {
	for _, c := range []struct {
		id, zone string
		opens    int
	}{
		{"EURONEXT:MC", "Europe/Paris", 9},
		{"XAMS:ASML", "Europe/Amsterdam", 9},
		{"XETR:SAP", "Europe/Berlin", 9},
		{"LSE:AZN", "Europe/London", 8},
		{"XLIS:EDP", "Europe/Lisbon", 8},
		{"SIX:NESN", "Europe/Zurich", 9},
		{"MIL:ENI", "Europe/Rome", 9},
		{"BME:ITX", "Europe/Madrid", 9},
	} {
		in, _ := InstrumentOf(c.id)
		if in.Minutes() != 510 {
			t.Errorf("%s trades %d minutes, want 510", c.id, in.Minutes())
		}
		loc, _ := time.LoadLocation(c.zone)
		for _, day := range []time.Time{time.Date(2026, 1, 14, 15, 0, 0, 0, loc), time.Date(2026, 7, 14, 15, 0, 0, 0, loc)} {
			want := time.Date(day.Year(), day.Month(), day.Day(), c.opens, 0, 0, 0, loc)
			if got := in.SessionStart(day.UnixMilli()); got != want.UnixMilli() {
				t.Errorf("%s on %s opens %s, want %s", c.id, day.Format("Jan 2"), time.UnixMilli(got).In(loc), want)
			}
		}
		if starts := in.starts(4*time.Hour, 1); len(starts) != 3 || starts[0] != hm(c.opens, 0) {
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
		{"symbol":"AAPL","exchange":"NMS","quoteType":"EQUITY","shortname":"Apple Inc."}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var ids, names []string
	for _, in := range got {
		ids, names = append(ids, in.ID), append(names, in.Name)
	}
	if want := []string{"SIX:NESN", "XAMS:ADYEN", "XETR:1N8", "LSE:CSPX", "US:AAPL"}; !slices.Equal(ids, want) {
		t.Fatalf("found %v, want %v", ids, want)
	}
	if want := []string{"雀巢", "Adyen", "Adyen N.V.", "iShares 核心标普500 UCITS ETF", "Apple Inc."}; !slices.Equal(names, want) {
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
