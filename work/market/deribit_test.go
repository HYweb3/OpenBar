package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeribitOptions(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		w.Write([]byte(`{"result":[
			{"instrument_name":"BTC-10DEC26-90000-C","open_interest":12.5,"mark_iv":48.2,"underlying_price":90100.5,"estimated_delivery_price":90050},
			{"instrument_name":"BTC-27MAR27-60000-P","open_interest":300,"mark_iv":61,"underlying_price":91000,"estimated_delivery_price":90050},
			{"instrument_name":"BTC-27MAR27-60000d5-C","open_interest":0,"mark_iv":25,"underlying_price":91000},
			{"instrument_name":"BTC-PERPETUAL","open_interest":1,"mark_iv":50,"underlying_price":90000},
			{"instrument_name":"BTC-10DEC26-abc-C","open_interest":1,"mark_iv":50,"underlying_price":90000},
			{"instrument_name":"BTC-31FOO26-90000-C","open_interest":1,"mark_iv":50,"underlying_price":90000},
			{"instrument_name":"BTC-10DEC26-90000-X","open_interest":1,"mark_iv":50,"underlying_price":90000},
			{"instrument_name":"BTC-10DEC26-95000-C","open_interest":1,"mark_iv":null,"underlying_price":90000},
			{"instrument_name":"BTC-10DEC26-96000-C","open_interest":1,"mark_iv":50,"underlying_price":0}
		]}`))
	}))
	defer srv.Close()
	was := deribitREST
	deribitREST = srv.URL
	defer func() { deribitREST = was }()

	var provider OptionsProvider = Deribit{HTTP: srv.Client()}
	got, err := provider.Options(context.Background(), "BTC")
	if err != nil {
		t.Fatal(err)
	}
	if asked != "/api/v2/public/get_book_summary_by_currency?currency=BTC&kind=option" {
		t.Errorf("asked %q", asked)
	}
	want := []Option{
		{Strike: 90000, Expiry: time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC), Call: true, OI: 12.5, IV: 0.482, Underlying: 90100.5, Index: 90050},
		{Strike: 60000, Expiry: time.Date(2027, 3, 27, 8, 0, 0, 0, time.UTC), Call: false, OI: 300, IV: 0.61, Underlying: 91000, Index: 90050},
		{Strike: 60000.5, Expiry: time.Date(2027, 3, 27, 8, 0, 0, 0, time.UTC), Call: true, OI: 0, IV: 0.25, Underlying: 91000},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d options, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if g, w := got[i], want[i]; !g.Expiry.Equal(w.Expiry) || g.Strike != w.Strike || g.Call != w.Call ||
			g.OI != w.OI || g.Underlying != w.Underlying || g.Index != w.Index || g.IV < w.IV-1e-12 || g.IV > w.IV+1e-12 {
			t.Errorf("option %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestDeribitOptionsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"error":{"message":"Invalid params","code":-32602}}`))
	}))
	defer srv.Close()
	was := deribitREST
	deribitREST = srv.URL
	defer func() { deribitREST = was }()
	if _, err := (Deribit{HTTP: srv.Client()}).Options(context.Background(), "DOGE"); err == nil {
		t.Fatal("want an error for Deribit's error answer")
	}
}
