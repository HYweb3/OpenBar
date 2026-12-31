package market

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type tdxQuoteSample struct {
	market          byte
	code            string
	price, previous int64
}

func tdxTestQuoteBody(samples []tdxQuoteSample) []byte {
	body := binary.LittleEndian.AppendUint16(nil, 0xcbb1)
	body = binary.LittleEndian.AppendUint16(body, uint16(len(samples)))
	for _, q := range samples {
		body = append(body, q.market)
		body = append(body, q.code...)
		body = binary.LittleEndian.AppendUint16(body, 2709)
		for _, price := range []int64{q.price, q.previous, -10, 20, -30, 103000000, -q.price, 10000, 1234} {
			body = tdxTestPrice(body, price)
		}
		body = binary.LittleEndian.AppendUint32(body, math.Float32bits(54321))
		for k := 0; k < 24; k++ {
			body = tdxTestPrice(body, int64(k*100-200))
		}
		body = binary.LittleEndian.AppendUint16(body, 234)
		for _, v := range []int64{1234567, -4, 8192, 63} {
			body = tdxTestPrice(body, v)
		}
		body = binary.LittleEndian.AppendUint16(body, 55)
		body = binary.LittleEndian.AppendUint16(body, 987)
	}
	return body
}

func TestTDXQuoteProtocolAndBatches(t *testing.T) {
	var mu sync.Mutex
	var batches []int
	address := newTDXTestServer(t, func(packet []byte) []byte {
		if len(packet) < 22 || binary.LittleEndian.Uint16(packet[0:2]) != 0x010c || binary.LittleEndian.Uint32(packet[2:6]) != 0x02006320 || binary.LittleEndian.Uint32(packet[10:14]) != 0x0005053e || binary.LittleEndian.Uint32(packet[14:18]) != 0 || binary.LittleEndian.Uint16(packet[18:20]) != 0 {
			t.Errorf("quote header: %x", packet)
			return nil
		}
		n := int(binary.LittleEndian.Uint16(packet[20:22]))
		if n < 1 || n > 80 || len(packet) != 22+7*n || int(binary.LittleEndian.Uint16(packet[6:8])) != 12+7*n || int(binary.LittleEndian.Uint16(packet[8:10])) != 12+7*n {
			t.Errorf("unbounded or invalid quote batch: %x", packet)
			return nil
		}
		mu.Lock()
		batches = append(batches, n)
		mu.Unlock()
		var samples []tdxQuoteSample
		for pos := 22; pos < len(packet); pos += 7 {
			samples = append(samples, tdxQuoteSample{packet[pos], string(packet[pos+1 : pos+7]), 542, 4})
		}
		return tdxTestFrame(t, 0x053e, tdxTestQuoteBody(samples), true)
	})
	var ids []string
	for i := 0; i < 163; i++ {
		if i%2 == 0 {
			ids = append(ids, fmt.Sprintf("SSE:%06d", 600000+i))
		} else {
			ids = append(ids, fmt.Sprintf("SZSE:%06d", i))
		}
	}
	request := append(slices.Clone(ids), ids[0], "HKEX:00700", "bad")
	got, err := (Eastmoney{TDX: address}).tdxQuotes(context.Background(), request)
	if err != nil || len(got) != len(ids) {
		t.Fatalf("batch quotes: %d, %v", len(got), err)
	}
	for i, q := range got {
		if q != (Ticker{Symbol: ids[i], Last: 5.42, Open: 5.46}) {
			t.Fatalf("quote %d: %+v", i, q)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(batches, []int{80, 80, 3}) {
		t.Fatalf("batches: %v", batches)
	}
}

func TestTDXQuotePricesAndSuspension(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	for _, tc := range []struct {
		price, diff int64
		last, open  float64
	}{{2700, -175, 27, 25.25}, {542, 4, 5.42, 5.46}, {542, -542, 5.42, 5.42}, {0, 0, 0, 0}} {
		body := tdxTestQuoteBody([]tdxQuoteSample{{1, in.Code, tc.price, tc.diff}})
		got, err := tdxQuoteBody(body, map[string]Instrument{in.Ticker: in})
		if err != nil || tc.price == 0 && len(got) != 0 || tc.price != 0 && (len(got) != 1 || got[0].Last != tc.last || got[0].Open != tc.open) {
			t.Fatalf("price=%d diff=%d: %+v, %v", tc.price, tc.diff, got, err)
		}
	}
}

func TestTDXQuoteMalformedResponses(t *testing.T) {
	in, _ := InstrumentOf("SZSE:000001")
	bySecid := map[string]Instrument{in.Ticker: in}
	body := tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, 1000, 10}})
	for n := 0; n < len(body); n++ {
		if _, err := tdxQuoteBody(body[:n], bySecid); err == nil {
			t.Fatalf("accepted %d/%d quote bytes", n, len(body))
		}
	}
	for _, malformed := range [][]byte{
		append(slices.Clone(body), 0),
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, -1, 10}}),
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, 1, -10}}),
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, math.MaxInt64, 1}}),
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, 1, 10}, {0, in.Code, 1, 10}}),
	} {
		if _, err := tdxQuoteBody(malformed, bySecid); err == nil {
			t.Fatalf("accepted malformed quote %x", malformed)
		}
	}
	// TDX answers a code it does not list with another market's record: it
	// is read past, as a second one of a market asked for is.
	other, _ := InstrumentOf("SSE:600795")
	for _, body := range [][]byte{
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, 1000, 10}, {1, "600839", 500, 1}}),
		tdxTestQuoteBody([]tdxQuoteSample{{0, in.Code, 1000, 10}, {0, in.Code, 1, 10}}),
	} {
		got, err := tdxQuoteBody(body, map[string]Instrument{in.Ticker: in, other.Ticker: other})
		if err != nil || len(got) != 1 || got[0].Symbol != in.ID || got[0].Last != 10 {
			t.Fatalf("a record not asked for: %+v, %v", got, err)
		}
	}
	c := &tdxConn{}
	for _, ins := range [][]Instrument{nil, make([]Instrument, 81), {hkStock("00700")}, {cnStock("SSE", "60079x")}} {
		if _, err := c.quotes(context.Background(), ins); err == nil {
			t.Fatal("accepted invalid quote request")
		}
	}
}

func TestTDXQuoteBackupAndBatchFailure(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	broken := newTDXTestServer(t, func([]byte) []byte { return nil })
	good := newTDXTestServer(t, func([]byte) []byte {
		return tdxTestFrame(t, 0x053e, tdxTestQuoteBody([]tdxQuoteSample{{1, in.Code, 500, 1}}), false)
	})
	previous := tdxHistoryServers
	tdxHistoryServers = []string{broken, good}
	t.Cleanup(func() { tdxHistoryServers = previous })
	got, err := (Eastmoney{AShareSource: AShareTDX}).Quotes(context.Background(), []string{in.ID})
	if err != nil || !slices.Equal(got, []Ticker{{Symbol: in.ID, Last: 5, Open: 5.01}}) {
		t.Fatalf("quote backup: %+v, %v", got, err)
	}
	var calls atomic.Int32
	address := newTDXTestServer(t, func(packet []byte) []byte {
		if calls.Add(1) == 2 {
			return nil
		}
		var samples []tdxQuoteSample
		for pos := 22; pos < len(packet); pos += 7 {
			samples = append(samples, tdxQuoteSample{packet[pos], string(packet[pos+1 : pos+7]), 500, 1})
		}
		return tdxTestFrame(t, 0x053e, tdxTestQuoteBody(samples), true)
	})
	var ids []string
	for i := 0; i < 81; i++ {
		ids = append(ids, fmt.Sprintf("SSE:%06d", 600000+i))
	}
	if got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Quotes(context.Background(), ids); err == nil || len(got) != 0 {
		t.Fatalf("batch failure swallowed: %d quotes, %v", len(got), err)
	}
}

func TestTDXQuoteCancellation(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if deadline {
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
		}
		release := make(chan struct{})
		address := newTDXTestServer(t, func([]byte) []byte {
			if !deadline {
				cancel()
			}
			<-release
			return nil
		})
		got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Quotes(ctx, []string{"SSE:600795"})
		close(release)
		cancel()
		want := context.Canceled
		if deadline {
			want = context.DeadlineExceeded
		}
		if len(got) != 0 || !errors.Is(err, want) {
			t.Fatalf("quote cancellation: %+v, %v", got, err)
		}
	}
}

func TestAShareStrictQuoteEmptyAndError(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareTDX} {
		for _, failure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/error=%v", source, failure), func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if source == AShareTDX || source == AShareEastmoney && r.URL.Path != "/api/qt/ulist.np/get" || source == AShareTencent && r.URL.Path != "/q=sh600795" {
						t.Errorf("cross-provider quote: %s", r.URL)
					}
					if failure {
						http.Error(w, "failed", 503)
					} else if source == AShareEastmoney {
						fmt.Fprint(w, `{"data":{"diff":[]}}`)
					}
				}))
				defer srv.Close()
				defer eastGates.Delete(srv.URL) // a later server may get this port, and would be left to rest
				address := newTDXTestServer(t, func([]byte) []byte {
					if source != AShareTDX {
						t.Error("quote crossed to TDX")
					}
					if failure {
						return nil
					}
					return tdxTestFrame(t, 0x053e, tdxTestQuoteBody(nil), false)
				})
				e := Eastmoney{AShareSource: source, His: srv.URL, Push: srv.URL, Tencent: srv.URL, TDX: address}
				got, err := e.Quotes(context.Background(), []string{"SSE:600795"})
				if len(got) != 0 || (err != nil) != failure {
					t.Fatalf("strict quote empty/error: %+v, %v", got, err)
				}
			})
		}
	}
}

func TestTDXQuoteSecurityUnits(t *testing.T) {
	for _, tc := range []struct {
		id          string
		price, diff int64
		last, base  float64
	}{
		{"SSE:510300", 4077, -17, 4.077, 4.060},
		{"SZSE:159915", 2392, 8, 2.392, 2.400},
		{"SSE:588000", 1234, -34, 1.234, 1.200},
		{"SSE:501018", 1234, -34, 1.234, 1.200},
		{"SSE:520000", 1234, -34, 1.234, 1.200},
		{"SSE:530000", 1234, -34, 1.234, 1.200},
		{"SSE:550000", 1234, -34, 1.234, 1.200},
		{"SSE:560050", 1234, -34, 1.234, 1.200},
		{"SZSE:161725", 1234, -34, 1.234, 1.200},
		{"SZSE:180101", 1234, -34, 1.234, 1.200},
		{"SSE:900901", 1234, -34, 1.234, 1.200},
		{"SZSE:200002", 2700, -175, 27, 25.25},
		{"SSE:113052", 1106400, -6400, 110.6400, 110.0000},
		{"SSE:110059", 1234567, 433, 123.4567, 123.5000},
		{"SSE:118001", 1098765, -8765, 109.8765, 109.0000},
		{"SZSE:123001", 1234567, 433, 123.4567, 123.5000},
		{"SZSE:127001", 1098765, -8765, 109.8765, 109.0000},
		{"SZSE:128001", 1106400, -6400, 110.6400, 110.0000},
		{"SSE:600795", 542, 4, 5.42, 5.46},
		{"SSE:688001", 2700, -175, 27, 25.25},
		{"SZSE:000001", 1050, -50, 10.50, 10.00},
		{"SZSE:300001", 2700, -175, 27, 25.25},
		{"SSE:000001", 407712, -1712, 4077.12, 4060.00},
		{"SSE:000016", 270123, 175, 2701.23, 2702.98},
		{"SSE:000905", 570751, -751, 5707.51, 5700.00},
		{"SZSE:399001", 1234567, -4567, 12345.67, 12300.00},
		{"SZSE:399300", 407712, -1712, 4077.12, 4060.00},
	} {
		t.Run(tc.id, func(t *testing.T) {
			in, ok := InstrumentOf(tc.id)
			if !ok {
				t.Fatal("missing instrument")
			}
			market, err := tdxMarket(in)
			if err != nil {
				t.Fatal(err)
			}
			body := tdxTestQuoteBody([]tdxQuoteSample{{market, in.Code, tc.price, tc.diff}})
			got, err := tdxQuoteBody(body, map[string]Instrument{in.Ticker: in})
			if err != nil || len(got) != 1 {
				t.Fatalf("quote: %+v, %v", got, err)
			}
			in.Tick, in.Index = 1, !in.Index
			if again, err := tdxQuoteBody(body, map[string]Instrument{in.Ticker: in}); err != nil || !slices.Equal(got, again) {
				t.Fatalf("quote units depended on Tick or Index: %+v, %v", again, err)
			}
			q := got[0]
			if q.Symbol != tc.id || q.Last != tc.last || q.Open != tc.base {
				t.Errorf("last/base = %.4f/%.4f, want %.4f/%.4f", q.Last, q.Open, tc.last, tc.base)
			}
			if want := tc.last/tc.base - 1; math.Abs(q.Change()-want) > 1e-12 {
				t.Errorf("change = %g, want %g", q.Change(), want)
			}
		})
	}
}

func TestTDXQuoteUnsupportedUnits(t *testing.T) {
	for _, id := range []string{"SSE:999999", "SZSE:999999", "SSE:204001", "SZSE:131810", "SSE:100001", "SZSE:100001", "SSE:159915", "SZSE:510300", "SZSE:113052", "SSE:123001"} {
		t.Run(id, func(t *testing.T) {
			in := cnStock(id[:len(id)-7], id[len(id)-6:])
			market, err := tdxMarket(in)
			if err != nil {
				t.Fatal(err)
			}
			body := tdxTestQuoteBody([]tdxQuoteSample{{market, in.Code, 100000, 100}})
			if got, err := tdxQuoteBody(body, map[string]Instrument{in.Ticker: in}); err == nil || got != nil {
				t.Fatalf("accepted unsupported quote: %+v, %v", got, err)
			}
		})
	}
}

func TestTDXQuoteSecuritySuspension(t *testing.T) {
	for _, id := range []string{"SSE:600795", "SZSE:000001", "SSE:510300", "SZSE:159915", "SSE:113052", "SZSE:127045", "SSE:000001", "SZSE:399001"} {
		t.Run(id, func(t *testing.T) {
			in, _ := InstrumentOf(id)
			market, _ := tdxMarket(in)
			for _, sample := range []tdxQuoteSample{{market, in.Code, 100000, -100000}, {market, in.Code, 100000, 0}, {market, in.Code, 0, 0}} {
				got, err := tdxQuoteBody(tdxTestQuoteBody([]tdxQuoteSample{sample}), map[string]Instrument{in.Ticker: in})
				if err != nil {
					t.Fatal(err)
				}
				if sample.price == 0 {
					if len(got) != 0 {
						t.Fatalf("suspended quote: %+v", got)
					}
				} else if len(got) != 1 || got[0].Last != got[0].Open || got[0].Change() != 0 {
					t.Fatalf("zero previous close/difference: %+v", got)
				}
			}
		})
	}
}

func TestTDXQuoteUnsupportedBatchAndSource(t *testing.T) {
	known, _ := InstrumentOf("SSE:510300")
	unknown := cnStock("SSE", "204001")
	for _, price := range []int64{0, 100000} {
		body := tdxTestQuoteBody([]tdxQuoteSample{{1, known.Code, 4077, -17}, {1, unknown.Code, price, 0}})
		if got, err := tdxQuoteBody(body, map[string]Instrument{known.Ticker: known, unknown.Ticker: unknown}); err == nil || got != nil {
			t.Fatalf("unsupported batch returned partial or guessed quotes: %+v, %v", got, err)
		}
	}
	c := &tdxConn{}
	if got, err := c.quotes(context.Background(), []Instrument{known, unknown}); err == nil || got != nil {
		t.Fatalf("unsupported request accepted: %+v, %v", got, err)
	}
	var httpCalls atomic.Int32
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		http.Error(w, "unexpected provider", http.StatusInternalServerError)
	}))
	defer httpServer.Close()
	// Asked with others, the one of unknown units goes unpriced and theirs
	// still come.
	address := newTDXTestServer(t, func(req []byte) []byte {
		if bytes.Contains(req, []byte(unknown.Code)) {
			t.Error("unsupported quote request reached TDX")
		}
		return tdxTestFrame(t, 0x053e, tdxTestQuoteBody([]tdxQuoteSample{{1, known.Code, 4077, -17}}), true)
	})
	e := Eastmoney{AShareSource: AShareTDX, TDX: address, HTTP: httpServer.Client(), His: httpServer.URL, Push: httpServer.URL, Tencent: httpServer.URL}
	want := []Ticker{{Symbol: known.ID, Last: 4.077, Open: 4.060}}
	if got, err := e.Quotes(context.Background(), []string{known.ID, unknown.ID}); err != nil || !slices.Equal(got, want) {
		t.Fatalf("a market of unknown units with 510300: %+v, %v; want %+v", got, err, want)
	}
	if httpCalls.Load() != 0 {
		t.Fatalf("unsupported TDX units switched provider: %d HTTP requests", httpCalls.Load())
	}
}

func TestTDXQuoteMixedSecurityUnits(t *testing.T) {
	ids := []string{"SSE:600795", "SZSE:000001", "SSE:510300", "SZSE:159915", "SSE:113052", "SZSE:127045", "SSE:000001", "SZSE:399001", "SSE:111016"}
	samples := []tdxQuoteSample{
		{1, "600795", 542, 4}, {0, "000001", 1050, -50},
		{1, "510300", 4077, -17}, {0, "159915", 2392, 8},
		{1, "113052", 1106400, -6400}, {0, "127045", 1234567, 433},
		{1, "000001", 407712, -1712}, {0, "399001", 1234567, -4567},
		{1, "111016", 1232500, -2500},
	}
	want := []Ticker{
		{Symbol: ids[0], Last: 5.42, Open: 5.46}, {Symbol: ids[1], Last: 10.50, Open: 10.00},
		{Symbol: ids[2], Last: 4.077, Open: 4.060}, {Symbol: ids[3], Last: 2.392, Open: 2.400},
		{Symbol: ids[4], Last: 110.64, Open: 110.00}, {Symbol: ids[5], Last: 123.4567, Open: 123.5000},
		{Symbol: ids[6], Last: 4077.12, Open: 4060.00}, {Symbol: ids[7], Last: 12345.67, Open: 12300.00},
		{Symbol: ids[8], Last: 123.25, Open: 123.00},
	}
	address := newTDXTestServer(t, func([]byte) []byte {
		return tdxTestFrame(t, 0x053e, tdxTestQuoteBody(samples), true)
	})
	got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Quotes(context.Background(), ids)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("mixed market/type quote batch: %+v, %v; want %+v", got, err, want)
	}
}
