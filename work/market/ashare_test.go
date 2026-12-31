package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAShareSourceContract(t *testing.T) {
	for _, tc := range []struct {
		source AShareSource
		normal AShareSource
		label  string
	}{{AShareAuto, AShareAuto, "自动"}, {AShareEastmoney, AShareEastmoney, "东方财富"},
		{AShareTencent, AShareTencent, "腾讯行情"}, {AShareTDX, AShareTDX, "通达信"},
		{"bad", AShareAuto, "自动"}, {"TDX", AShareAuto, "自动"}} {
		if tc.source.Normalized() != tc.normal || tc.source.Label() != tc.label {
			t.Fatalf("source %q: %q, %q", tc.source, tc.source.Normalized(), tc.source.Label())
		}
	}
	for _, id := range []string{"SSE:600795", "SZSE:000001", "SSE:000001", "SZSE:399001"} {
		if !IsAShare(id) {
			t.Errorf("not recognized: %s", id)
		}
	}
	for _, id := range []string{"HKEX:00700", "HKEX:HSI", "US:AAPL", "SSE:60079x", "SZSE:", "SZSE:900001", "CFFEX:IF"} {
		if IsAShare(id) {
			t.Errorf("unsupported A-share recognized: %s", id)
		}
	}
}

var ashareIntervals = []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "12h", "1d", "1w", "1M", "7m", "45m", "6h", "2d", "2w", "3M"}

func TestAShareStrictKlinesEmptyAndError(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareTDX} {
		for _, failure := range []bool{false, true} {
			for _, interval := range ashareIntervals {
				t.Run(fmt.Sprintf("%s/%s/error=%v", source, interval, failure), func(t *testing.T) {
					var eastCalls, tcCalls, tdxCalls atomic.Int32
					east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						eastCalls.Add(1)
						if source != AShareEastmoney {
							t.Errorf("crossed to eastmoney: %s", r.URL)
						}
						if failure {
							http.Error(w, "offline failure", 503)
						} else {
							fmt.Fprint(w, `{"data":{"klines":[]}}`)
						}
					}))
					defer east.Close()
					defer eastGates.Delete(east.URL) // a later server may get this port, and would be left to rest
					tc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						tcCalls.Add(1)
						if source != AShareTencent {
							t.Errorf("crossed to tencent: %s", r.URL)
						}
						if failure {
							http.Error(w, "offline failure", 503)
						} else {
							fmt.Fprint(w, `{"data":{"sh600795":{"m1":[],"m5":[],"m15":[],"m30":[],"m60":[],"qfqday":[],"qfqweek":[],"qfqmonth":[]}}}`)
						}
					}))
					defer tc.Close()
					address := newTDXTestServer(t, func([]byte) []byte {
						tdxCalls.Add(1)
						if source != AShareTDX {
							t.Error("crossed to tdx")
						}
						if failure {
							return nil
						}
						return tdxTestFrame(t, 0x052d, []byte{0, 0}, false)
					})
					e := Eastmoney{AShareSource: source, HTTP: east.Client(), His: east.URL, Push: east.URL, Tencent: tc.URL, TDX: address}
					got, err := e.Klines(context.Background(), "SSE:600795", interval, 0, 10)
					if len(got) != 0 || (err != nil) != failure {
						t.Fatalf("empty/error result: %+v, %v", got, err)
					}
					if source == AShareEastmoney && eastCalls.Load() == 0 || source == AShareTencent && tcCalls.Load() == 0 || source == AShareTDX && tdxCalls.Load() == 0 {
						t.Fatal("chosen provider was not used")
					}
				})
			}
		}
	}
}

func TestTencentStrictUsesHisPushWithoutAuto(t *testing.T) {
	f := &fakeTencent{mkline: map[string][][]string{"sh600795/m5": {{"202612020935", "5", "6", "7", "4", "8"}}}, quotes: map[string]string{"sh600795": "1~国电电力~600795~17~18"}}
	his := httptest.NewServer(f)
	defer his.Close()
	push := httptest.NewServer(f)
	defer push.Close()
	e := Eastmoney{AShareSource: AShareTencent, His: his.URL, Push: push.URL, HTTP: his.Client()}
	for _, interval := range []string{"5m", "1d", "1w", "1M", "2d", "2w", "3M"} {
		got, err := e.Klines(context.Background(), "SSE:600795", interval, 0, 2)
		if err != nil || len(got) == 0 {
			t.Fatalf("strict %s using His: %d bars, %v", interval, len(got), err)
		}
	}
	got, err := e.Quotes(context.Background(), []string{"SSE:600795"})
	if err != nil || !slices.Equal(got, []Ticker{{Symbol: "SSE:600795", Last: 17, Open: 18}}) {
		t.Fatalf("strict quotes using Push: %+v, %v", got, err)
	}
	if _, err := e.Symbols(context.Background(), "SSE:600795"); err != nil {
		t.Fatal(err)
	}
}

func TestAShareChosenStream(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareTDX} {
		t.Run(string(source), func(t *testing.T) {
			east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if source != AShareEastmoney {
					t.Error("stream crossed to eastmoney")
				}
				fmt.Fprint(w, `{"data":{"klines":["2026-12-01,7,7,7,7,1","2026-12-02,7,7,7,7,1"]}}`)
			}))
			defer east.Close()
			tc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if source != AShareTencent {
					t.Error("stream crossed to tencent")
				}
				fmt.Fprint(w, `{"data":{"sh600795":{"qfqday":[["2026-12-01","17","17","17","17","1"],["2026-12-02","17","17","17","17","1"]]}}}`)
			}))
			defer tc.Close()
			in, _ := InstrumentOf("SSE:600795")
			day := time.Date(2026, 12, 2, 9, 30, 0, 0, shanghai).UnixMilli()
			rows := []Bar{{T: day - 86_400_000, O: 27, C: 27, H: 27, L: 27, V: 100}, {T: day, O: 27, C: 27, H: 27, L: 27, V: 100}}
			address, _ := newTDXTestHistory(t, in, rows)
			e := Eastmoney{AShareSource: source, His: east.URL, Push: east.URL, Tencent: tc.URL, TDX: address, Every: time.Millisecond}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var got []Bar
			err := e.Stream(ctx, in.ID, "1d", func(b Bar, _ bool, _ int64) { got = append(got, b); cancel() })
			want := map[AShareSource]float64{AShareEastmoney: 7, AShareTencent: 17, AShareTDX: 27}[source]
			if !errors.Is(err, context.Canceled) || len(got) != 2 || got[0].C != want || got[1].C != want {
				t.Fatalf("chosen stream: %+v, %v", got, err)
			}
		})
	}
}

func TestAShareHKAlwaysAuto(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareTDX} {
		t.Run(string(source), func(t *testing.T) {
			his := hangUp(t)
			f := &fakeTencent{}
			tc := httptest.NewServer(f)
			defer tc.Close()
			e := Eastmoney{AShareSource: source, His: his.URL, Push: his.URL, Tencent: tc.URL, TDX: "127.0.0.1:1", Every: time.Millisecond}
			got, err := e.Klines(context.Background(), "HKEX:00700", "1d", 0, 2)
			if err != nil || len(got) != 2 {
				t.Fatalf("HK automatic fallback: %d bars, %v", len(got), err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var streamed []Bar
			err = e.Stream(ctx, "HKEX:00700", "1d", func(b Bar, _ bool, _ int64) { streamed = append(streamed, b); cancel() })
			if !errors.Is(err, context.Canceled) || len(streamed) != 2 {
				t.Fatalf("HK stream automatic fallback: %+v, %v", streamed, err)
			}
			if _, err := e.Symbols(context.Background(), "HKEX:00700"); err != nil {
				t.Fatalf("HK symbols automatic fallback: %v", err)
			}
		})
	}
}

func TestTDXSymbolsUseLocalMetadata(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Error(w, "no network metadata", 503) }))
	defer srv.Close()
	e := Eastmoney{AShareSource: AShareTDX, His: srv.URL, Push: srv.URL, Tencent: srv.URL, TDX: "127.0.0.1:1"}
	got, err := e.Symbols(context.Background(), "SSE:000001", "SZSE:000001")
	if err != nil || len(got) != 2 || got[0].Desc != "上证指数" || got[1].Base != "000001" || got[1].Tick != 0.01 || calls.Load() != 0 {
		t.Fatalf("local metadata: %+v, %v, %d HTTP requests", got, err, calls.Load())
	}
}

func TestAShareInvalidSourceKeepsAuto(t *testing.T) {
	f := &fakeTencent{}
	tc := httptest.NewServer(f)
	defer tc.Close()
	e := Eastmoney{AShareSource: "unknown", His: hangUp(t).URL, Tencent: tc.URL}
	if got, err := e.Klines(context.Background(), "SSE:600795", "1d", 0, 2); err != nil || len(got) != 2 {
		t.Fatalf("invalid source automatic fallback: %+v, %v", got, err)
	}
}

func TestAShareMixedQuotesAndWatch(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent, AShareTDX} {
		t.Run(string(source), func(t *testing.T) {
			east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				secids := r.URL.Query().Get("secids")
				if secids == "116.00700" {
					http.Error(w, "HK eastmoney down", 503)
					return
				}
				if source != AShareEastmoney || secids != "1.600795" {
					t.Errorf("wrong eastmoney quotes: %q", secids)
				}
				fmt.Fprint(w, `{"data":{"diff":[{"f12":"600795","f13":1,"f2":7,"f18":8}]}}`)
			}))
			defer east.Close()
			defer eastGates.Delete(east.URL) // a later server may get this port, and would be left to rest
			tc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/q=hk00700":
					fmt.Fprint(w, `v_hk00700="100~腾讯控股~00700~107~108";`)
				case "/q=sh600795":
					if source != AShareTencent {
						t.Error("A-share quotes crossed to tencent")
					}
					fmt.Fprint(w, `v_sh600795="1~国电电力~600795~17~18";`)
				default:
					t.Errorf("mixed quote list was not separated: %s", r.URL)
				}
			}))
			defer tc.Close()
			address := newTDXTestServer(t, func(packet []byte) []byte {
				if source != AShareTDX || len(packet) != 29 || string(packet[23:29]) != "600795" {
					t.Errorf("wrong tdx quotes: %x", packet)
				}
				return tdxTestFrame(t, 0x053e, tdxTestQuoteBody([]tdxQuoteSample{{1, "600795", 2700, 100}}), true)
			})
			e := Eastmoney{AShareSource: source, His: east.URL, Push: east.URL, Tencent: tc.URL, TDX: address, Every: time.Millisecond}
			ids := []string{"HKEX:00700", "SSE:600795"}
			got, err := e.Quotes(context.Background(), ids)
			wantLast := map[AShareSource]float64{AShareEastmoney: 7, AShareTencent: 17, AShareTDX: 27}[source]
			want := []Ticker{{Symbol: "SSE:600795", Last: wantLast, Open: wantLast + 1}, {Symbol: "HKEX:00700", Last: 107, Open: 108}}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("mixed quotes: %+v, %v", got, err)
			}
			// Eastmoney's refusal rests this server; keep the next A-share poll independent.
			eastGates.Delete(east.URL)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var watched []Ticker
			err = e.Watch(ctx, ids, func(q Ticker) {
				watched = append(watched, q)
				if len(watched) == 2 {
					cancel()
				}
			})
			if !errors.Is(err, context.Canceled) || !slices.Equal(watched, want) {
				t.Fatalf("mixed watch: %+v, %v", watched, err)
			}
		})
	}
}

func TestAShareAutoOnlyAddsTDXSupportedIntraday(t *testing.T) {
	var tcpCalls atomic.Int32
	address := newTDXTestServer(t, func([]byte) []byte { tcpCalls.Add(1); return nil })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fmt.Fprint(w, `{"data":{"klines":[]}}`)
			return
		}
		http.Error(w, "unexpected", 503)
	}))
	defer srv.Close()
	for _, interval := range []string{"1d", "1w", "1M", "2d", "2w", "3M", "1s"} {
		got, err := (Eastmoney{His: srv.URL, TDX: address}).Klines(context.Background(), "SSE:600795", interval, 0, 10)
		if err != nil || len(got) != 0 || tcpCalls.Load() != 0 {
			t.Fatalf("auto %s crossed to raw TDX: %+v, %v", interval, got, err)
		}
	}
}
