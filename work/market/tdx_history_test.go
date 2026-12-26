package market

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestTDXAnswersBeyondTencentMinuteBoundary(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	rows := tdxTestRows(23520)
	address, _ := newTDXTestHistory(t, in, rows)
	boundary := time.Date(2026, 11, 12, 9, 30, 0, 0, shanghai).UnixMilli()
	f := &fakeTencent{mkline: map[string][][]string{}}
	for _, b := range rows {
		if b.T >= boundary {
			stamp := time.UnixMilli(b.T).Add(time.Minute).In(shanghai).Format("200601021504")
			f.mkline["sh600795/m1"] = append(f.mkline["sh600795/m1"], []string{stamp, "5.23", "5.21", "5.24", "5.19", "7152"})
		}
	}
	tc := httptest.NewServer(f)
	defer tc.Close()
	his := hangUp(t)
	e := Eastmoney{HTTP: tc.Client(), His: his.URL, Push: his.URL, Tencent: tc.URL, Adjustment: AdjustmentNone}
	before, err := e.Klines(context.Background(), in.ID, "1m", boundary-1, 1000)
	if err != nil || len(before) != 0 {
		t.Fatalf("original boundary: %d bars, %v", len(before), err)
	}
	t.Log("before TDX: 0 bars before 2026-11-12")
	e.TDX = address
	page, err := e.Klines(context.Background(), in.ID, "1m", boundary-1, 1000)
	if err != nil || len(page) != 1000 || page[len(page)-1].T >= boundary {
		t.Fatalf("extended history: %d bars, %v", len(page), err)
	}
	t.Log("after TDX: 1000 bars before 2026-11-12")
	end, total := int64(0), 0
	for pageNumber := 0; pageNumber < 30; pageNumber++ {
		got, err := e.Klines(context.Background(), in.ID, "1m", end, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for i, b := range got {
			if i > 0 && b.T <= got[i-1].T || end != 0 && b.T > end || b.V != 715200 {
				t.Fatalf("page %d bar %d: %+v", pageNumber, i, b)
			}
		}
		total += len(got)
		if len(got) > 0 {
			end = got[0].T - 1
		}
		if len(got) < 1000 {
			if end != rows[0].T-1 || total != len(rows) {
				t.Fatalf("lost minute history: total=%d, first=%s", total, time.UnixMilli(end+1).In(shanghai))
			}
			return
		}
	}
	t.Fatal("never reached the actual minute-history start")
}

func TestTDXHistoricalNodesUseTheLongestAvailablePage(t *testing.T) {
	in, _ := InstrumentOf("SSE:600795")
	rows := tdxTestRows(1000)
	short, _ := newTDXTestHistory(t, in, rows[500:])
	long, _ := newTDXTestHistory(t, in, rows)
	previous := tdxHistoryServers
	tdxHistoryServers = []string{short, long}
	t.Cleanup(func() { tdxHistoryServers = previous })
	bars, err := (Eastmoney{Adjustment: AdjustmentNone}).tdxPeriodKlines(context.Background(), in, "1m", 0, 1000)
	if err != nil || !slices.Equal(bars, rows) {
		t.Fatalf("longer server not used: %d bars, %v", len(bars), err)
	}
}

func TestTDXHistoricalNodesDoNotHideFailures(t *testing.T) {
	for _, order := range []string{"short-first", "short-last", "cancel-last", "full-last"} {
		t.Run(order, func(t *testing.T) {
			in, _ := InstrumentOf("SSE:600795")
			rows := tdxTestRows(1000)
			short, _ := newTDXTestHistory(t, in, rows[500:])
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			broken := newTDXTestServer(t, func([]byte) []byte {
				if order == "cancel-last" {
					cancel()
				}
				return nil
			})
			previous := tdxHistoryServers
			tdxHistoryServers = []string{short, broken}
			t.Cleanup(func() { tdxHistoryServers = previous })
			if order == "short-last" {
				tdxHistoryServers = []string{broken, short}
			}
			if order == "full-last" {
				full, _ := newTDXTestHistory(t, in, rows)
				tdxHistoryServers = []string{broken, full}
			}
			bars, err := (Eastmoney{}).tdxPeriodKlines(ctx, in, "1m", 0, 1000)
			if order == "full-last" {
				if err != nil || !slices.Equal(bars, rows) {
					t.Fatalf("full backup page: %d bars, %v", len(bars), err)
				}
			} else if err == nil || len(bars) != 0 {
				t.Fatalf("network failure became a history boundary: %d bars, %v", len(bars), err)
			}
			if order == "cancel-last" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation swallowed: %v", err)
			}
		})
	}
}

func TestTDXPublicHistoryIsDisabledForOfflineHTTPFeeds(t *testing.T) {
	for _, e := range []Eastmoney{{His: "http://127.0.0.1"}, {Push: "http://127.0.0.1"}, {His: "http://127.0.0.1", Tencent: "http://127.0.0.2"}} {
		if e.hasTDX() {
			t.Fatalf("offline feed enabled public TCP history: %+v", e)
		}
	}
	if (Eastmoney{}).hasTDX() || !(Eastmoney{MinuteHistory: true}).hasTDX() || !(Eastmoney{His: "http://127.0.0.1", TDX: "127.0.0.1:7709"}).hasTDX() {
		t.Fatal("production or explicit local TDX history disabled")
	}
}

func TestTDXMinutePricesStayUnadjusted(t *testing.T) {
	in, _ := InstrumentOf("SZSE:000001")
	rows := tdxTestRows(1000)
	address, _ := newTDXTestHistory(t, in, rows)
	for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward, AdjustmentNone} {
		bars, err := (Eastmoney{TDX: address, Adjustment: adjustment}).tdxPeriodKlines(context.Background(), in, "1m", 0, 1000)
		if err != nil || !slices.Equal(bars, rows) {
			t.Fatalf("intraday adjustment=%s: %d bars, %v", adjustment, len(bars), err)
		}
	}
}
