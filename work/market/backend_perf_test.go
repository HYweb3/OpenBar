package market

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// Sample the heap during both download and decompression. The fixture
// lives on disk so neither measurement includes a resident copy of the input.
type archiveSample struct {
	*os.File
	read, next int64
	peak       uint64
}

func (s *archiveSample) sample() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s.peak = max(s.peak, m.HeapAlloc)
}

func (s *archiveSample) Read(p []byte) (int, error) {
	n, err := s.File.Read(p)
	s.read += int64(n)
	if s.read >= s.next {
		s.sample()
		s.next = s.read + 512<<10
	}
	return n, err
}

func BenchmarkDayArchive(b *testing.B) {
	for _, rows := range []int{250_000, 750_000, 6_000_000} {
		b.Run(fmt.Sprint(rows), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "day.zip")
			f, err := os.Create(path)
			if err != nil {
				b.Fatal(err)
			}
			z := zip.NewWriter(f)
			entry, err := z.Create("aggTrades.csv")
			if err != nil {
				b.Fatal(err)
			}
			w := bufio.NewWriter(entry)
			for i := range rows {
				fmt.Fprintf(w, "%d,%d.%02d,0.%04d,%d,%d,%d,%t\n", i, 47300+i%193, i%100, 1+i%9999, i*2, i*2+1, 1796688000000+i*23, i%2 == 0)
			}
			if err := w.Flush(); err != nil {
				b.Fatal(err)
			}
			if err := z.Close(); err != nil {
				b.Fatal(err)
			}
			if err := f.Close(); err != nil {
				b.Fatal(err)
			}
			var s archiveSample
			client := Binance{HTTP: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				f, err := os.Open(path)
				if err != nil {
					return nil, err
				}
				s.File = f
				return &http.Response{StatusCode: 200, Body: &s}, nil
			})}}
			info, err := os.Stat(path)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(info.Size())
			b.ReportAllocs()
			b.ResetTimer()
			var peak uint64
			for range b.N {
				b.StopTimer()
				runtime.GC()
				var start runtime.MemStats
				runtime.ReadMemStats(&start)
				s = archiveSample{peak: start.HeapAlloc}
				b.StartTimer()
				n := 0
				err := client.DayTrades(b.Context(), "BTCUSDT", 0, func(tr Trade) {
					if n%65_536 == 0 || n+1 == rows {
						s.sample()
					}
					if tr.ID != int64(n) {
						b.Fatalf("row %d got id %d", n, tr.ID)
					}
					n++
				})
				if err != nil || n != rows || s.read != info.Size() {
					b.Fatalf("rows %d, zip bytes %d, err %v", n, s.read, err)
				}
				peak = max(peak, s.peak-start.HeapAlloc)
			}
			b.ReportMetric(float64(peak), "sampled-peak-B")
			b.ReportMetric(float64(info.Size()), "zip-B")
		})
	}
}

func BenchmarkTradeStream(b *testing.B) {
	data := []byte(`{"e":"aggTrade","E":1700000000000,"a":1234567,"p":"47394.4","q":"0.002","T":1700000000000,"m":true}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			b.Error(err)
			return
		}
		defer c.CloseNow()
		for range b.N {
			if err := c.Write(r.Context(), websocket.MessageText, data); err != nil {
				b.Error(err)
				return
			}
		}
	}))
	defer srv.Close()
	done := errors.New("all trades received")
	count := 0
	b.ReportAllocs()
	b.ResetTimer()
	err := streamFrom(b.Context(), srv.Client(), "ws"+strings.TrimPrefix(srv.URL, "http"), func(data []byte) error {
		tr, err := parseAggTradeEvent(data)
		if err != nil {
			return err
		}
		if tr.ID != 1234567 {
			return fmt.Errorf("unexpected trade %v", tr)
		}
		count++
		if count == b.N {
			return done
		}
		return nil
	})
	b.StopTimer()
	if !errors.Is(err, done) || count != b.N {
		b.Fatalf("received %d/%d: %v", count, b.N, err)
	}
}

func BenchmarkKlineHistory(b *testing.B) {
	const row = `[1700000000000,"4261.48","4485.39","4200.74","4285.08","795.15",1700003599999,"3454770.05",3427,"616.24","2678216.40","0"]`
	data := []byte("[" + strings.Repeat(row+",", 99) + row + "]")
	for b.Loop() {
		bars, err := parseKlines(data)
		if err != nil || len(bars) != 100 || bars[99].Buy != 616.24 {
			b.Fatal(len(bars), err)
		}
	}
}

func BenchmarkMarketWire(b *testing.B) {
	b.Run("Kline", func(b *testing.B) {
		data := []byte(`{"e":"kline","E":1700000000000,"k":{"t":1700000000000,"T":1700000059999,"o":"47390.1","h":"47400.2","l":"47380.5","c":"47394.4","v":"105.27","V":"45.12","x":false}}`)
		for b.Loop() {
			bar, _, _, err := parseKlineEvent(data)
			if err != nil || bar.C != 47394.4 {
				b.Fatal(bar, err)
			}
		}
	})
	b.Run("Trade", func(b *testing.B) {
		data := []byte(`{"e":"aggTrade","E":1700000000000,"a":1234567,"p":"47394.4","q":"0.002","T":1700000000000,"m":true}`)
		for b.Loop() {
			tr, err := parseAggTradeEvent(data)
			if err != nil || tr.Qty != 0.002 {
				b.Fatal(tr, err)
			}
		}
	})
	b.Run("Depth", func(b *testing.B) {
		data := []byte(`{"e":"depthUpdate","E":1700000000000,"U":12345,"u":12346,"b":[["47394.4","1.23"],["47394.3","4.56"]],"a":[["47394.5","0.00"],["47394.6","2.34"]]}`)
		for b.Loop() {
			d, err := parseDepthDiff(data)
			if err != nil || len(d.Bids) != 2 || d.Asks[1][1] != 2.34 {
				b.Fatal(d, err)
			}
		}
	})
}
