package market

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"testing"
)

func zipped(t *testing.T, name, csv string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, csv)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The archives are read with their header line or without, their times in
// ms or in µs.
func TestDayTradesReadsArchives(t *testing.T) {
	const day = 1796688000000 // 2026-12-08
	want := []Trade{
		{ID: 3609125783, T: day, Price: 47394.4, Qty: 0.002, Buy: false},
		{ID: 3609125784, T: day + 1500, Price: 47394.5, Qty: 1.25, Buy: true},
	}
	files := map[string]string{
		"ms, no header": "3609125783,47394.4,0.002,8475872788,8475872788,1796688000000,true\n" +
			"3609125784,47394.5,1.25,8475872789,8475872790,1796688001500,false\n",
		"µs, header": "agg_trade_id,price,quantity,first_trade_id,last_trade_id,transact_time,is_buyer_maker\r\n" +
			"3609125783,47394.4,0.002,8475872788,8475872788,1796688000000000,True\r\n" +
			"3609125784,47394.5,1.25,8475872789,8475872790,1796688001500123,False\r\n",
	}
	for name, csv := range files {
		t.Run(name, func(t *testing.T) {
			var asked []string
			p := Perp{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				asked = append(asked, r.URL.String())
				return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{},
					Body: io.NopCloser(bytes.NewReader(zipped(t, "BTCUSDT-aggTrades-2026-12-08.csv", csv)))}, nil
			})}}
			var got []Trade
			if err := p.DayTrades(context.Background(), "BTCUSDT.P", day, func(tr Trade) { got = append(got, tr) }); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("trades %+v", got)
			}
			if u := "https://data.binance.vision/data/futures/um/daily/aggTrades/BTCUSDT/BTCUSDT-aggTrades-2026-12-08.zip"; !slices.Equal(asked, []string{u}) {
				t.Fatalf("asked %v", asked)
			}
		})
	}
}

func TestDayTradesRemovesDownload(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	for _, tc := range []struct {
		name string
		body []byte
		ok   bool
	}{
		{"complete", zipped(t, "trades.csv", "1,2,3,4,5,6,false\n"), true},
		{"invalid zip", []byte("incomplete"), false},
		{"invalid row", zipped(t, "trades.csv", "1,2,x,4,5,6,false\n"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Binance{HTTP: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(tc.body))}, nil
			})}}
			var count int
			err := b.DayTrades(t.Context(), "BTCUSDT", 0, func(tr Trade) {
				count++
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 1 || tr != (Trade{ID: 1, T: 6, Price: 2, Qty: 3, Buy: true}) {
					t.Fatalf("download during decode: %v, %v, %+v", entries, err, tr)
				}
			})
			if (err == nil) != tc.ok || (count == 1) != tc.ok {
				t.Fatalf("%d rows, err %v", count, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatalf("after return: %v, %v", files, err)
			}
		})
	}
}

// A day not yet published answers 404: ErrNoArchive, for the chart to page
// its trades from the API instead.
func TestDayTradesUnpublished(t *testing.T) {
	b := Binance{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/data/spot/daily/aggTrades/ETHUSDT/ETHUSDT-aggTrades-2026-12-09.zip" {
			t.Errorf("asked %s", r.URL)
		}
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	})}}
	err := b.DayTrades(context.Background(), "ETHUSDT", 1796688000000+dayMs, func(Trade) { t.Fatal("a trade from a 404") })
	if !errors.Is(err, ErrNoArchive) {
		t.Fatalf("err %v", err)
	}
}
