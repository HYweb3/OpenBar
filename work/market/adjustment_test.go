package market

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var adjustmentCases = []struct {
	name       string
	adjustment PriceAdjustment
	fqt, fq    string
	open       float64
}{
	{"default", AdjustmentForward, "1", "qfq", 1},
	{"backward", AdjustmentBackward, "2", "hfq", 10},
	{"raw", AdjustmentNone, "0", "", 5},
	{"unknown", "unknown", "1", "qfq", 1},
}

func TestPriceAdjustmentContract(t *testing.T) {
	for _, tc := range []struct {
		adjustment, normal PriceAdjustment
		label              string
	}{
		{AdjustmentForward, AdjustmentForward, "前复权"},
		{AdjustmentBackward, AdjustmentBackward, "后复权"},
		{AdjustmentNone, AdjustmentNone, "不复权"},
		{"qfq", AdjustmentForward, "前复权"},
		{"HFQ", AdjustmentForward, "前复权"},
		{"bad", AdjustmentForward, "前复权"},
	} {
		if tc.adjustment.Normalized() != tc.normal || tc.adjustment.Label() != tc.label {
			t.Errorf("%q: normalized %q, label %q", tc.adjustment, tc.adjustment.Normalized(), tc.adjustment.Label())
		}
	}
	if AdjustmentForward != "" || AdjustmentBackward != "hfq" || AdjustmentNone != "raw" {
		t.Fatal("persisted adjustment values changed")
	}
}

func TestEffectiveAdjustment(t *testing.T) {
	for _, source := range []AShareSource{AShareAuto, AShareEastmoney, AShareTencent, AShareTDX, "unknown"} {
		for _, tc := range adjustmentCases {
			for _, sym := range []string{"SSE:600795", "SZSE:000001", "HKEX:00700", "SSE:000001", "SZSE:399006", "HKEX:HSI"} {
				for _, key := range []string{"1s", "1m", "5m", "1h", "4h", "1d", "1w", "1M", "2d", "2w", "3M"} {
					e := Eastmoney{AShareSource: source, Adjustment: tc.adjustment}
					iv, _ := ParseInterval(key)
					want := tc.adjustment.Normalized()
					switch sym {
					case "SSE:000001", "SZSE:399006", "HKEX:HSI":
						want = AdjustmentNone
					case "SSE:600795", "SZSE:000001":
						if source == AShareTDX {
							want = AdjustmentNone
						}
					}
					switch key {
					case "1s", "1m", "5m", "1h", "4h":
						want = AdjustmentNone
					}
					if got := e.EffectiveAdjustment(sym, iv); got != want {
						t.Errorf("%s/%s/%s/%s: %q, want %q", source, tc.name, sym, key, got, want)
					}
				}
			}
		}
	}
}

func adjustmentTencentReply(w http.ResponseWriter, code, unit string) {
	fmt.Fprintf(w, `{"data":{%q:{%q:[["2026-10-29","1",2,"3",0,"8"]],%q:[["2026-10-29",10,"11",12,"9",8]],%q:[["2026-10-29","5",6,"7",4,"8"]]}}}`,
		code, "qfq"+unit, "hfq"+unit, unit)
}

func TestPriceAdjustmentRequestsAndParsing(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent} {
		for _, tc := range adjustmentCases {
			for _, period := range []struct {
				interval, unit, klt, start string
			}{
				{"1d", "day", "101", "2026-10-29 09:30"},
				{"1w", "week", "102", "2026-10-26 09:30"},
				{"1M", "month", "103", "2026-10-01 09:30"},
			} {
				t.Run(string(source)+"/"+tc.name+"/"+period.interval, func(t *testing.T) {
					var calls atomic.Int32
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						calls.Add(1)
						if source == AShareEastmoney {
							q := r.URL.Query()
							if r.URL.Path != "/api/qt/stock/kline/get" || q.Get("secid") != "1.600795" || q.Get("fqt") != tc.fqt || q.Get("klt") != period.klt {
								t.Errorf("eastmoney request: %s", r.URL)
							}
							fmt.Fprintf(w, `{"data":{"klines":["2026-10-29,%g,%g,%g,%g,8"]}}`, tc.open, tc.open+1, tc.open+2, tc.open-1)
						} else {
							want := "sh600795," + period.unit + ",,,3," + tc.fq
							if r.URL.Path != "/appstock/app/fqkline/get" || r.URL.Query().Get("param") != want {
								t.Errorf("tencent request: %s, want %s", r.URL, want)
							}
							adjustmentTencentReply(w, "sh600795", period.unit)
						}
					}))
					defer srv.Close()
					e := Eastmoney{AShareSource: source, Adjustment: tc.adjustment, HTTP: srv.Client(), His: srv.URL, Tencent: srv.URL}
					got, err := e.Klines(context.Background(), "SSE:600795", period.interval, 0, 2)
					want := Bar{T: localAt(shanghai, period.start), O: tc.open, C: tc.open + 1, H: tc.open + 2, L: tc.open - 1, V: 800}
					if err != nil || len(got) != 1 || got[0] != want || calls.Load() != 1 {
						t.Fatalf("bars %+v, error %v, requests %d; want %+v", got, err, calls.Load(), want)
					}
				})
			}
		}
	}
}

func TestTencentAdjustedStockRejectsRaw(t *testing.T) {
	for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward} {
		for _, unit := range []string{"day", "week", "month"} {
			for _, missing := range []string{"absent", "null"} {
				t.Run(adjustment.Label()+"/"+unit+"/"+missing, func(t *testing.T) {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						key, other := "qfq"+unit, "hfq"+unit
						if adjustment == AdjustmentBackward {
							key, other = other, key
						}
						field := ""
						if missing == "null" {
							field = fmt.Sprintf("%q:null,", key)
						}
						fmt.Fprintf(w, `{"data":{"sh600795":{%s%q:[["2026-10-29","1","2","3","0","8"]],%q:[["2026-10-29","5","6","7","4","8"]]}}}`, field, other, unit)
					}))
					defer srv.Close()
					e := Eastmoney{AShareSource: AShareTencent, Adjustment: adjustment, HTTP: srv.Client(), Tencent: srv.URL}
					in, _ := InstrumentOf("SSE:600795")
					bars, err := e.tencentDays(context.Background(), in, unit, 0, 2)
					if err == nil || len(bars) != 0 || !strings.Contains(err.Error(), "no ") {
						t.Fatalf("raw bars accepted as adjusted: %+v, %v", bars, err)
					}
				})
			}
		}
	}
}

func TestAdjustmentPreservesAutoRouting(t *testing.T) {
	for _, tc := range adjustmentCases[:3] {
		for _, period := range []struct{ interval, unit string }{{"1d", "day"}, {"1w", "week"}, {"1M", "month"}} {
			for _, outcome := range []string{"eastmoney", "tencent", "both-fail", "tencent-raw-only"} {
				t.Run(tc.name+"/"+period.interval+"/"+outcome, func(t *testing.T) {
					var eastCalls, tcCalls, tdxCalls atomic.Int32
					east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						eastCalls.Add(1)
						if r.URL.Query().Get("fqt") != tc.fqt {
							t.Errorf("auto eastmoney adjustment: %s", r.URL)
						}
						if outcome != "eastmoney" {
							http.Error(w, "unavailable", http.StatusServiceUnavailable)
							return
						}
						fmt.Fprint(w, `{"data":{"klines":["2026-10-29,20,21,22,19,8"]}}`)
					}))
					defer east.Close()
					defer eastGates.Delete(east.URL) // a later server may get this port, and would be left to rest
					tcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						tcCalls.Add(1)
						if !strings.HasSuffix(r.URL.Query().Get("param"), ","+tc.fq) || eastCalls.Load() == 0 {
							t.Errorf("auto tencent request/order: %s", r.URL)
						}
						if outcome == "both-fail" {
							http.Error(w, "unavailable", http.StatusServiceUnavailable)
						} else if outcome == "tencent-raw-only" {
							fmt.Fprintf(w, `{"data":{"sh600795":{%q:[["2026-10-29","5","6","7","4","8"]]}}}`, period.unit)
						} else {
							adjustmentTencentReply(w, "sh600795", period.unit)
						}
					}))
					defer tcServer.Close()
					address := newTDXTestServer(t, func([]byte) []byte {
						tdxCalls.Add(1)
						return tdxTestFrame(t, 0x052d, []byte{0, 0}, false)
					})
					e := Eastmoney{Adjustment: tc.adjustment, HTTP: east.Client(), His: east.URL, Tencent: tcServer.URL, MinuteHistory: true, TDX: address}
					got, err := e.Klines(context.Background(), "SSE:600795", period.interval, 0, 10)
					failure := outcome == "both-fail" || outcome == "tencent-raw-only" && tc.adjustment != AdjustmentNone
					if (err != nil) != failure || failure && len(got) != 0 || !failure && len(got) != 1 || eastCalls.Load() != 1 || tdxCalls.Load() != 0 {
						t.Fatalf("auto result %+v, %v; calls east=%d tencent=%d tdx=%d", got, err, eastCalls.Load(), tcCalls.Load(), tdxCalls.Load())
					}
					wantTC := int32(1)
					if outcome == "eastmoney" {
						wantTC = 0
						if got[0].O != 20 {
							t.Fatalf("replaced eastmoney's short daily page: %+v", got)
						}
					} else if !failure && got[0].O != tc.open {
						t.Fatalf("wrong fallback adjustment: %+v", got)
					}
					if tcCalls.Load() != wantTC {
						t.Fatalf("tencent calls %d, want %d", tcCalls.Load(), wantTC)
					}
				})
			}
		}
	}
}

func TestUnsupportedAdjustmentRequestsRaw(t *testing.T) {
	for _, source := range []AShareSource{AShareEastmoney, AShareTencent} {
		for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward, AdjustmentNone} {
			for _, sym := range []string{"SSE:600795", "SSE:000001", "HKEX:HSI"} {
				for _, interval := range []string{"5m", "1d", "1w", "1M"} {
					if sym == "SSE:600795" && interval != "5m" || sym == "HKEX:HSI" && interval == "5m" {
						continue
					}
					t.Run(string(source)+"/"+adjustment.Label()+"/"+sym+"/"+interval, func(t *testing.T) {
						in, _ := InstrumentOf(sym)
						srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							if source == AShareEastmoney {
								if r.URL.Query().Get("fqt") != "0" {
									t.Errorf("unsupported eastmoney adjustment: %s", r.URL)
								}
								date := "2026-10-29"
								if interval == "5m" {
									date += " 09:35"
								}
								fmt.Fprintf(w, `{"data":{"klines":["%s,5,6,7,4,8"]}}`, date)
							} else {
								p := strings.Split(r.URL.Query().Get("param"), ",")
								if interval == "5m" {
									if p[1] != "m5" {
										t.Errorf("minute request: %s", r.URL)
									}
									fmt.Fprintf(w, `{"data":{%q:{"m5":[["202610290935","5","6","7","4","8"]]}}}`, tencentCode(in))
								} else {
									if p[len(p)-1] != "" {
										t.Errorf("unsupported tencent adjustment: %s", r.URL)
									}
									adjustmentTencentReply(w, tencentCode(in), p[1])
								}
							}
						}))
						defer srv.Close()
						defer eastGates.Delete(srv.URL) // a later server may get this port, and would be left to rest
						e := Eastmoney{AShareSource: source, Adjustment: adjustment, HTTP: srv.Client(), His: srv.URL, Tencent: srv.URL}
						got, err := e.Klines(context.Background(), sym, interval, 0, 2)
						if err != nil || len(got) != 1 || got[0].O != 5 || got[0].C != 6 {
							t.Fatalf("unsupported mode returned %+v, %v", got, err)
						}
					})
				}
			}
		}
	}
}

func TestTDXAdjustmentsRemainRaw(t *testing.T) {
	for _, period := range []struct {
		interval string
		category uint16
	}{
		{"5m", 0}, {"1d", 9}, {"1w", 5}, {"1M", 6},
	} {
		t.Run(period.interval, func(t *testing.T) {
			in, _ := InstrumentOf("SSE:600795")
			rows := []Bar{{T: localAt(shanghai, "2026-10-29 09:30"), O: 5, C: 6, H: 7, L: 4, V: 8}}
			address := newTDXTestServer(t, func(packet []byte) []byte {
				if binary.LittleEndian.Uint16(packet[20:22]) != period.category {
					t.Errorf("TDX category: %x", packet)
				}
				return tdxTestFrame(t, 0x052d, tdxTestBody(t, rows, false, period.category), false)
			})
			for _, tc := range adjustmentCases {
				e := Eastmoney{AShareSource: AShareTDX, Adjustment: tc.adjustment, TDX: address}
				got, err := e.Klines(context.Background(), in.ID, period.interval, 0, 2)
				iv, _ := ParseInterval(period.interval)
				if err != nil || len(got) != 1 || got[0].O != 5 || got[0].C != 6 || e.EffectiveAdjustment(in.ID, iv) != AdjustmentNone {
					t.Fatalf("%s TDX raw result %+v, %v", tc.name, got, err)
				}
			}
		})
	}
}

func TestAdjustmentStreaming(t *testing.T) {
	for _, source := range []AShareSource{AShareAuto, AShareEastmoney, AShareTencent} {
		for _, tc := range adjustmentCases {
			t.Run(string(source)+"/"+tc.name, func(t *testing.T) {
				var eastCalls, tcCalls atomic.Int32
				east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					eastCalls.Add(1)
					if r.URL.Query().Get("fqt") != tc.fqt {
						t.Errorf("stream eastmoney request: %s", r.URL)
					}
					if source == AShareAuto {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprintf(w, `{"data":{"klines":["2026-10-29,%g,%g,%g,%g,8"]}}`, tc.open, tc.open+1, tc.open+2, tc.open-1)
				}))
				defer east.Close()
				defer eastGates.Delete(east.URL) // a later server may get this port, and would be left to rest
				tcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					tcCalls.Add(1)
					if !strings.HasSuffix(r.URL.Query().Get("param"), ","+tc.fq) {
						t.Errorf("stream tencent request: %s", r.URL)
					}
					adjustmentTencentReply(w, "sh600795", "day")
				}))
				defer tcServer.Close()
				e := Eastmoney{AShareSource: source, Adjustment: tc.adjustment, HTTP: east.Client(), His: east.URL, Tencent: tcServer.URL, Every: time.Millisecond}
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				var got []Bar
				err := e.Stream(ctx, "SSE:600795", "1d", func(b Bar, _ bool, _ int64) { got = append(got, b); cancel() })
				if !errors.Is(err, context.Canceled) || len(got) != 1 || got[0].O != tc.open || got[0].C != tc.open+1 {
					t.Fatalf("stream %+v, %v", got, err)
				}
				if source == AShareEastmoney && tcCalls.Load() != 0 || source == AShareTencent && eastCalls.Load() != 0 {
					t.Fatalf("strict stream crossed providers: east=%d tencent=%d", eastCalls.Load(), tcCalls.Load())
				}
			})
		}
	}
}
