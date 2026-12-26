package market

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"
)

func tdxPeriodRows(n int, step time.Duration) []Bar {
	minutes := tdxTestRows(n * int(step/time.Minute))
	var rows []Bar
	for i := 0; i < len(minutes); i += int(step / time.Minute) {
		b := minutes[i]
		b.V = 100
		rows = append(rows, b)
	}
	return rows
}

func TestTDXNativePeriodsAndBoundaries(t *testing.T) {
	for _, tc := range []struct {
		interval string
		category uint16
		step     time.Duration
	}{
		{"1m", 8, time.Minute}, {"5m", 0, 5 * time.Minute}, {"15m", 1, 15 * time.Minute},
		{"30m", 2, 30 * time.Minute}, {"1h", 3, time.Hour},
		{"1d", 9, 0}, {"1w", 5, 0}, {"1M", 6, 0},
	} {
		t.Run(tc.interval, func(t *testing.T) {
			in, _ := InstrumentOf("SZSE:000001")
			var rows []Bar
			if tc.step > 0 {
				rows = tdxPeriodRows(1800, tc.step)
			} else {
				day := time.Date(2020, 1, 6, 9, 30, 0, 0, shanghai)
				if tc.interval == "1M" {
					day = time.Date(2020, 1, 1, 9, 30, 0, 0, shanghai)
				}
				for i := 0; i < 1800; i++ {
					rows = append(rows, Bar{T: day.UnixMilli(), O: 10, C: 11, H: 12, L: 9, V: 100})
					switch tc.interval {
					case "1d":
						day = day.AddDate(0, 0, 1)
					case "1w":
						day = day.AddDate(0, 0, 7)
					case "1M":
						day = time.Date(day.Year(), day.Month()+1, 1, 9, 30, 0, 0, shanghai)
					}
				}
			}
			address := newTDXTestServer(t, func(packet []byte) []byte {
				if len(packet) != 38 || binary.LittleEndian.Uint16(packet[20:22]) != tc.category {
					t.Errorf("%s request %x", tc.interval, packet)
					return nil
				}
				start := int(binary.LittleEndian.Uint16(packet[24:26]))
				count := int(binary.LittleEndian.Uint16(packet[26:28]))
				last := max(0, len(rows)-start)
				return tdxTestFrame(t, 0x052d, tdxTestBody(t, rows[max(0, last-count):last], false, tc.category), true)
			})
			for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward, AdjustmentNone} {
				e := Eastmoney{AShareSource: AShareTDX, TDX: address, Adjustment: adjustment}
				for _, last := range []int{0, 799, 800, 1799} {
					for _, offset := range []int64{-1, 0, 1} {
						end := rows[last].T + offset
						at := last
						if offset < 0 {
							at--
						}
						want := slices.Clone(rows[max(0, at-999) : at+1])
						if tc.step == 0 {
							for i := range want {
								want[i].V *= 100
							}
						}
						got, err := e.Klines(context.Background(), in.ID, tc.interval, end, 1000)
						if err != nil || !slices.Equal(got, want) {
							t.Fatalf("adjustment=%s last=%d offset=%d: %d bars, %v, want %d", adjustment, last, offset, len(got), err, len(want))
						}
					}
				}
			}
		})
	}
}

func TestTDXCalendarCloseDatesNormalize(t *testing.T) {
	in, _ := InstrumentOf("SSE:000001")
	for _, tc := range []struct {
		category uint16
		date     string
		want     string
	}{{9, "2026-12-11", "2026-12-11"}, {5, "2026-12-11", "2026-12-07"}, {6, "2026-12-31", "2026-12-01"}} {
		day, _ := time.ParseInLocation(time.DateOnly, tc.date, shanghai)
		rows := []Bar{{T: day.UnixMilli(), O: 2, C: 3, H: 4, L: 1, V: 500}}
		body := tdxTestBody(t, rows, true, tc.category)
		got, err := tdxBars(body, in, tc.category)
		want, _ := time.ParseInLocation("2006-01-02 15:04", tc.want+" 09:30", shanghai)
		if err != nil || len(got) != 1 || got[0].T != want.UnixMilli() {
			t.Fatalf("category %d: %+v, %v", tc.category, got, err)
		}
	}
}

func TestTDXCustomSessionPeriods(t *testing.T) {
	for _, tc := range []struct {
		interval string
		category uint16
		base     time.Duration
		starts   []time.Duration
		volumes  []float64
	}{
		{"3m", 8, time.Minute, []time.Duration{hm(9, 30), hm(9, 33)}, []float64{300, 300}},
		{"2h", 3, time.Hour, []time.Duration{hm(9, 30), hm(13, 0)}, []float64{200, 200}},
		{"4h", 3, time.Hour, []time.Duration{hm(9, 30)}, []float64{400}},
		{"12h", 3, time.Hour, []time.Duration{hm(9, 30)}, []float64{400}},
		{"7m", 8, time.Minute, []time.Duration{hm(9, 30), hm(11, 29), hm(13, 0)}, []float64{700, 100, 700}},
		{"45m", 1, 15 * time.Minute, []time.Duration{hm(9, 30), hm(11, 0), hm(13, 0)}, []float64{300, 200, 300}},
		{"90m", 2, 30 * time.Minute, []time.Duration{hm(9, 30), hm(11, 0), hm(13, 0)}, []float64{300, 100, 300}},
		{"6h", 3, time.Hour, []time.Duration{hm(9, 30), hm(13, 0)}, []float64{200, 200}},
		{"24h", 3, time.Hour, []time.Duration{hm(9, 30), hm(13, 0)}, []float64{200, 200}},
		{"1440m", 3, time.Hour, nil, nil}, // Noncanonical keys are rejected.
	} {
		t.Run(tc.interval, func(t *testing.T) {
			in, _ := InstrumentOf("SSE:600795")
			rows := tdxPeriodRows(3*240/int(tc.base/time.Minute), tc.base)
			address := newTDXTestServer(t, func(packet []byte) []byte {
				if got := binary.LittleEndian.Uint16(packet[20:22]); got != tc.category {
					t.Errorf("%s category %d, want %d", tc.interval, got, tc.category)
				}
				start := int(binary.LittleEndian.Uint16(packet[24:26]))
				last := max(0, len(rows)-start)
				return tdxTestFrame(t, 0x052d, tdxTestBody(t, rows[max(0, last-800):last], false, tc.category), true)
			})
			e := Eastmoney{AShareSource: AShareTDX, TDX: address}
			got, err := e.Klines(context.Background(), in.ID, tc.interval, 0, 1000)
			if tc.starts == nil {
				if err == nil {
					t.Fatal("invalid interval accepted")
				}
				return
			}
			if err != nil || len(got) == 0 {
				t.Fatalf("%d bars, %v", len(got), err)
			}
			day := time.UnixMilli(rows[0].T).In(shanghai)
			day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, shanghai)
			for i, start := range tc.starts {
				end := day.Add(start).UnixMilli()
				at := slices.IndexFunc(got, func(b Bar) bool { return b.T == end })
				if at < 0 || got[at].V != tc.volumes[i] {
					t.Fatalf("start %v missing or wrong volume: %+v", start, got)
				}
				page, err := e.Klines(context.Background(), in.ID, tc.interval, end, 1)
				if err != nil || len(page) != 1 || page[0] != got[at] {
					t.Fatalf("exact group boundary %v: %+v, %v; want %+v", start, page, err, got[at])
				}
				older, err := e.Klines(context.Background(), in.ID, tc.interval, end-1, 1)
				if err != nil || len(older) > 0 && older[0].T >= end {
					t.Fatalf("group end filtering: %+v, %v", older, err)
				}
			}
		})
	}
}

func TestTDXCustomPartialOldestGroup(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	rows := tdxPeriodRows(240, time.Minute)[1:]
	address, _ := newTDXTestHistory(t, in, rows)
	got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Klines(context.Background(), in.ID, "3m", 0, 1000)
	if err != nil || len(got) != 79 || got[0].T != rows[2].T || got[0].V != 300 {
		t.Fatalf("oldest partial group: %d bars, %v, %+v", len(got), err, got)
	}
}

func TestTDXPeriodFailureAndCancellation(t *testing.T) {
	for _, interval := range []string{"5m", "1h", "4h", "1d", "1w", "1M"} {
		t.Run(interval, func(t *testing.T) {
			address := newTDXTestServer(t, func([]byte) []byte { return nil })
			e := Eastmoney{AShareSource: AShareTDX, TDX: address}
			if got, err := e.Klines(context.Background(), "SSE:600795", interval, 0, 1000); err == nil || len(got) != 0 {
				t.Fatalf("failure became exhaustion: %d bars, %v", len(got), err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := e.Klines(ctx, "SSE:600795", interval, 0, 10); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation lost: %v", err)
			}
		})
	}
}

func TestTDXIndexVolumeAndCalendarGrouping(t *testing.T) {
	in, _ := InstrumentOf("SSE:000001")
	for _, interval := range []string{"1m", "3m", "5m", "15m", "30m", "1h", "2h", "4h", "12h", "1d", "1w", "1M", "2d", "2w", "3M"} {
		t.Run(interval, func(t *testing.T) {
			var rows []Bar
			day := time.Date(2026, 10, 1, 9, 30, 0, 0, shanghai)
			if interval[len(interval)-1] == 'm' || interval[len(interval)-1] == 'h' {
				base, _ := tdxPlanOf(interval)
				rows = tdxPeriodRows(720/int(tdxPeriods[base.category].step/time.Minute), tdxPeriods[base.category].step)
			} else {
				for i := 0; i < 9; i++ {
					rows = append(rows, Bar{T: day.UnixMilli(), O: 100, C: 101, H: 102, L: 99, V: 1000})
					switch interval[len(interval)-1] {
					case 'd':
						day = day.AddDate(0, 0, 1)
					case 'w':
						day = day.AddDate(0, 0, 7)
					case 'M':
						day = day.AddDate(0, 1, 0)
					}
				}
			}
			address, _ := newTDXTestHistory(t, in, rows)
			got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Klines(context.Background(), in.ID, interval, 0, 100)
			if err != nil || len(got) == 0 {
				t.Fatalf("index %s: %d bars, %v", interval, len(got), err)
			}
			for _, b := range got {
				if b.V != 0 {
					t.Fatalf("index volume is not shares: %+v", b)
				}
			}
			if interval == "3M" && (len(got) != 3 || got[0].T != rows[0].T || got[0].O != 100 || got[0].C != 101 || got[0].H != 102 || got[0].L != 99) {
				t.Fatalf("chosen-source calendar grouping: %+v", got)
			}
		})
	}
}

func TestTDXCustomPaginationAcrossOldHistory(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	for _, interval := range []string{"3m", "7m", "45m", "2h", "4h", "12h"} {
		t.Run(interval, func(t *testing.T) {
			plan, _ := tdxPlanOf(interval)
			rows := tdxPeriodRows(24000/int(tdxPeriods[plan.category].step/time.Minute), tdxPeriods[plan.category].step)
			address, _ := newTDXTestHistory(t, in, rows)
			e := Eastmoney{AShareSource: AShareTDX, TDX: address}
			all, err := e.Klines(context.Background(), in.ID, interval, 0, 30000)
			if err != nil {
				t.Fatal(err)
			}
			var pages []Bar
			end := int64(0)
			for page := 0; page < 120; page++ {
				got, err := e.Klines(context.Background(), in.ID, interval, end, 97)
				if err != nil {
					t.Fatal(err)
				}
				pages = append(got, pages...)
				if len(got) < 97 {
					break
				}
				end = got[0].T - 1
			}
			if len(all) == 0 || !slices.Equal(pages, all) {
				t.Fatalf("lost custom history: pages=%d whole=%d", len(pages), len(all))
			}
		})
	}
}

func TestTDXStockCalendarVolumeIsShares(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	rows := []Bar{{T: time.Date(2026, 12, 18, 9, 30, 0, 0, shanghai).UnixMilli(), O: 5.31, H: 5.36, L: 5.26, C: 5.34, V: 1206477}}
	address, _ := newTDXTestHistory(t, in, rows)
	for _, interval := range []string{"1d", "1w", "1M", "2d", "2w", "3M"} {
		got, err := (Eastmoney{AShareSource: AShareTDX, TDX: address}).Klines(context.Background(), in.ID, interval, 0, 10)
		if err != nil || len(got) != 1 || got[0].V != 120647700 || got[0].O != 5.31 || got[0].C != 5.34 {
			t.Fatalf("%s raw OHLC, volume in shares: %+v, %v", interval, got, err)
		}
	}
}

func TestTDXIndexExtremaWireRounding(t *testing.T) {
	in, _ := InstrumentOf("SSE:000001")
	rows := []Bar{{T: time.Date(2026, 12, 18, 9, 30, 0, 0, shanghai).UnixMilli(), O: 3631.86, H: 3632.58, L: 3631.16, C: 3632.59, V: 100}}
	got, err := tdxBars(tdxTestBody(t, rows, true, 0), in, 0)
	if err != nil || !slices.Equal(got, rows) {
		t.Fatalf("published index values changed or rejected: %+v, %v", got, err)
	}
	rows[0].H -= 0.01
	if _, err := tdxBars(tdxTestBody(t, rows, true, 0), in, 0); err == nil {
		t.Fatal("accepted index extrema beyond one tick")
	}
	rows[0].H += 0.01
	in.Index = false
	if _, err := tdxBars(tdxTestBody(t, rows, false, 0), in, 0); err == nil {
		t.Fatal("relaxed stock wire precision")
	}
}
