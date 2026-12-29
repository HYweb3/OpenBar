package market

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The API's days (2026-12-26): GP's, and an index's whose high and low are
// its close.
const (
	dseGP = `{"ok":true,"symbol":"GP","count":7,"history":[
{"date":"2026-12-24","open":232.5,"high":233.9,"low":231.5,"close":233.5,"volume":32694,"trades":349,"value_mn":7.62},
{"date":"2026-12-23","open":232.5,"high":233.5,"low":231.2,"close":232.2,"volume":39021,"trades":414,"value_mn":9.046},
{"date":"2026-12-22","open":231.5,"high":232.5,"low":231,"close":232.1,"volume":34457,"trades":404,"value_mn":7.979},
{"date":"2026-12-21","open":232.9,"high":232.9,"low":231,"close":231.4,"volume":50449,"trades":469,"value_mn":11.662},
{"date":"2026-12-20","open":231,"high":233,"low":230,"close":231.7,"volume":100,"trades":4,"value_mn":1},
{"date":"2026-12-17","open":0,"high":0,"low":0,"close":230,"volume":0,"trades":0,"value_mn":0},
{"date":"2026-12-15","open":229,"high":231,"low":228,"close":230,"volume":200,"trades":4,"value_mn":1}]}`
	dseDSEX = `{"ok":true,"symbol":"DSEX","count":1,"history":[
{"date":"2026-07-08","open":5781.27425,"high":5770.27356,"low":5770.27356,"close":5770.27356,"volume":0,"trades":null,"value_mn":null}]}`
)

// dseServer is the API, and what it was asked for.
func dseServer(t *testing.T) (DSE, func() []string) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		asked = append(asked, q.Get("endpoint")+" "+q.Get("symbol")+" "+q.Get("limit"))
		mu.Unlock()
		switch q.Get("symbol") {
		case "GP", "KAY&QUE":
			fmt.Fprint(w, dseGP)
		case "DSEX":
			fmt.Fprint(w, dseDSEX)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"ok":false,"error":"No history"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return DSE{HTTP: srv.Client(), Base: srv.URL}, func() []string { mu.Lock(); defer mu.Unlock(); return asked }
}

// Days as the API has them, weeks from Sunday and months made of them, one
// request for them all; nothing shorter than a day.
func TestDSEKlines(t *testing.T) {
	d, asked := dseServer(t)
	at := func(s string) int64 { return localAt(dhaka, s+" 10:00") }
	days, err := d.Klines(t.Context(), "DSEBD:GP", "1d", 0, 100)
	if err != nil || len(days) != 7 || days[6] != (Bar{T: at("2026-12-24"), O: 232.5, H: 233.9, L: 231.5, C: 233.5, V: 32694}) {
		t.Fatalf("days %+v %v", days, err)
	}
	if days[1] != (Bar{T: at("2026-12-17"), O: 230, H: 230, L: 230, C: 230}) {
		t.Errorf("a day without a trade %+v", days[1])
	}
	weeks, err := d.Klines(t.Context(), "DSEBD:GP", "1w", 0, 100)
	if err != nil || len(weeks) != 2 || weeks[1] != (Bar{T: at("2026-12-20"), O: 231, H: 233.9, L: 230, C: 233.5, V: 156721}) {
		t.Errorf("weeks %+v %v", weeks, err)
	}
	if months, err := d.Klines(t.Context(), "DSEBD:GP", "1M", 0, 100); err != nil || len(months) != 1 || months[0].V != 156921 {
		t.Errorf("months %+v %v", months, err)
	}
	if older, err := d.Klines(t.Context(), "DSEBD:GP", "1d", at("2026-12-21")-1, 2); err != nil || len(older) != 2 || older[1].T != at("2026-12-20") {
		t.Errorf("before the 21st %+v %v", older, err)
	}
	if got := asked(); len(got) != 1 || got[0] != "history GP 1000" {
		t.Errorf("asked %q", got)
	}
	if _, err := d.Klines(t.Context(), "DSEBD:GP", "1h", 0, 10); err == nil {
		t.Error("an hour's bars of a feed of days")
	}
	if _, err := d.Klines(t.Context(), "DSEBD:KAY&QUE", "1d", 0, 10); err != nil {
		t.Error(err)
	}
	if ix, err := d.Klines(t.Context(), "DSEBD:DSEX", "1d", 0, 10); err != nil || ix[0].H != ix[0].O || ix[0].L != ix[0].C {
		t.Errorf("an index's day leaves its open out: %+v %v", ix, err)
	}
	if _, err := d.Klines(t.Context(), "DSEBD:NOSUCH", "1d", 0, 10); err == nil {
		t.Error("a share the API lacks")
	}
}

func TestDSEQuotesAndStream(t *testing.T) {
	d, _ := dseServer(t)
	got, err := d.Quotes(t.Context(), []string{"DSEBD:GP", "DSEBD:NOSUCH"})
	if err != nil || len(got) != 1 || got[0].Last != 233.5 || got[0].Symbol != "DSEBD:GP" {
		t.Fatalf("quotes %+v %v", got, err)
	}
	week := make(chan Bar, 8)
	go d.Stream(t.Context(), "DSEBD:GP", "1w", func(b Bar, _ bool, _ int64) { week <- b })
	select {
	case b := <-week:
		if time.UnixMilli(b.T).In(dhaka).Weekday() != time.Sunday {
			t.Errorf("the week streamed %+v", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no bar")
	}
}

// Every listed share is one OpenBar can name, once.
func TestDhakaList(t *testing.T) {
	seen := map[string]bool{}
	for _, in := range Dhaka {
		if got, ok := InstrumentOf(in.ID); !ok || got != in || seen[in.ID] || strings.TrimSpace(in.Name) != in.Name {
			t.Errorf("%+v, listed as %+v", in, got)
		}
		seen[in.ID] = true
	}
	if len(seen) < 400 || !seen["DSEBD:GP"] || !seen["DSEBD:KAY&QUE"] {
		t.Errorf("%d shares", len(seen))
	}
}
