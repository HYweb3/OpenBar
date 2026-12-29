package market

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// CoinMarketCap's values at moments make bars from one open to the next,
// page after page back to where they begin, a gap in them no beginning.
func TestCryptoCapBars(t *testing.T) {
	const hour = int64(3_600_000)
	now := time.Now().UnixMilli()
	gap := now - now%(24*hour) - 700*24*hour
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		q := r.URL.Query()
		from, _ := strconv.ParseInt(q.Get("timeStart"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("timeEnd"), 10, 64)
		step, _ := ParseInterval(q.Get("interval"))
		var quotes []map[string]any
		for at := from * 1000; at <= to*1000; at += step.Ms() {
			if at >= gap-10*24*hour && at < gap {
				continue
			}
			eth := 10.0
			if at < capSince+365*24*hour {
				eth = 0 // not counted yet
			}
			total := 1e12 + float64(at/hour)*1e6
			quotes = append(quotes, map[string]any{"timestamp": time.UnixMilli(at).UTC().Format("2006-01-02T15:04:05.000Z"), "btcDominance": 60.0, "ethDominance": eth,
				"quote": []any{map[string]any{"totalMarketCap": total, "altcoinMarketCap": total * 0.4}}})
		}
		if len(quotes) > 2200 {
			t.Errorf("asked for %d values", len(quotes))
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"quotes": quotes}, "status": map[string]any{"error_code": "0"}})
	}))
	defer srv.Close()
	c := CryptoCap{HTTP: srv.Client(), Base: srv.URL}
	total := func(at int64) float64 { return 1000 + float64(at/hour)/1000 }
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

	days, err := c.Klines(t.Context(), "CRYPTOCAP:TOTAL", "1d", 0, 1000)
	if err != nil || len(days) != 1000 {
		t.Fatalf("%d days, %v", len(days), err)
	}
	for i, b := range days[:999] {
		if b.T%(24*hour) != 0 || i > 0 && b.T <= days[i-1].T || !near(b.O, total(b.T)) || !near(b.L, b.O) || b.T != gap-11*24*hour && !near(b.C, total(b.T+24*hour)) || b.H != b.C {
			t.Fatalf("day %d %s: %+v", i, time.UnixMilli(b.T).UTC(), b)
		}
	}
	older, err := c.Klines(t.Context(), "CRYPTOCAP:TOTAL", "1d", days[0].T-1, 10)
	if err != nil || len(older) != 10 || older[9].T != days[0].T-24*hour || !near(older[9].C, days[0].O) {
		t.Fatalf("the page before: %+v, %v", older, err)
	}
	for code, want := range map[string]float64{"BTC.D": 60, "ETH.D": 10, "TOTAL2": 0.4 * total(days[500].T), "TOTAL3": 0.3 * total(days[500].T)} {
		got, err := c.Klines(t.Context(), "CRYPTOCAP:"+code, "4h", days[500].T, 3)
		if err != nil || len(got) != 3 || got[2].T != days[500].T || !near(got[2].O, want) {
			t.Errorf("%s: %+v %v, want %v", code, got, err, want)
		}
	}
	months, err := c.Klines(t.Context(), "CRYPTOCAP:ETH.D", "1M", 0, 1000)
	if first := time.UnixMilli(months[0].T).UTC(); err != nil || first.Year() != 2014 || first.Month() != time.April {
		t.Fatalf("Ether's share from %s, %v", first, err)
	}
	if _, err := c.Klines(t.Context(), "CRYPTOCAP:TOTAL", "1m", 0, 10); err == nil {
		t.Fatal("made minutes of values 5 minutes apart")
	}

	stop := errStop{}
	asked = 0
	func() {
		defer func() { recover() }()
		var got []Ticker
		c.Watch(t.Context(), []string{"CRYPTOCAP:BTC.D", "CRYPTOCAP:TOTAL"}, func(k Ticker) {
			if got = append(got, k); len(got) == 2 {
				if asked != 1 || got[0].Last != 60 || !(got[1].Last > got[1].Open) {
					t.Errorf("%d requests for %+v", asked, got)
				}
				panic(stop)
			}
		})
	}()
}

type errStop struct{}
