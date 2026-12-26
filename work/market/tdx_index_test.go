package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTDXIndexFeedKlines(t *testing.T) {
	for _, tc := range []struct {
		id    string
		index bool
	}{
		{"SSE:000905", true}, {"SSE:000016", true}, {"SZSE:399300", true},
		{"SSE:000906", true}, {"SZSE:399905", true},
		{"SSE:600795", false}, {"SSE:510300", false},
		{"SZSE:000001", false}, {"SZSE:002594", false}, {"SZSE:300750", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			in, ok := InstrumentOf(tc.id)
			if !ok {
				t.Fatalf("unknown instrument %s", tc.id)
			}
			// The server's record format is independent of the client's classification.
			wire := in
			wire.Index = tc.index
			rows := tdxTestRows(3)
			address, _ := newTDXTestHistory(t, wire, rows)
			e := Eastmoney{AShareSource: AShareTDX, Adjustment: AdjustmentNone, TDX: address}
			want := slices.Clone(rows)
			if tc.index {
				for i := range want {
					want[i].V = 0
				}
			}
			got, err := e.Klines(context.Background(), tc.id, "1m", rows[1].T, 3)
			if err != nil || !slices.Equal(got, want[:2]) {
				t.Fatalf("index=%v feed bars: %+v, %v; want %+v", tc.index, got, err, want[:2])
			}
			if in.Index != tc.index {
				t.Fatalf("index classification: %v, want %v", in.Index, tc.index)
			}
		})
	}
}

func TestTDXIndexAutoExtendsHTTPHistory(t *testing.T) {
	for _, id := range []string{"SSE:000905", "SSE:000016", "SZSE:399300"} {
		t.Run(id, func(t *testing.T) {
			in, _ := InstrumentOf(id)
			wire := in
			wire.Index = true
			rows := tdxTestRows(5)
			address, _ := newTDXTestHistory(t, wire, rows)
			stamp := time.UnixMilli(rows[3].T).Add(time.Minute).In(shanghai)
			east := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("secid") != in.Ticker {
					t.Errorf("wrong Eastmoney instrument: %s", r.URL)
				}
				fmt.Fprintf(w, `{"data":{"klines":["%s,5.23,5.21,5.24,5.19,7152"]}}`, stamp.Format("2006-01-02 15:04"))
			}))
			defer east.Close()
			f := &fakeTencent{mkline: map[string][][]string{
				tencentCode(in) + "/m1": {{stamp.Add(-time.Minute).Format("200601021504"), "5.23", "5.21", "5.24", "5.19", "7152"}},
			}}
			tencent := httptest.NewServer(f)
			defer tencent.Close()
			e := Eastmoney{Adjustment: AdjustmentNone, His: east.URL, Tencent: tencent.URL, TDX: address}
			want := slices.Clone(rows[:4])
			want[0].V, want[1].V = 0, 0
			got, err := e.Klines(context.Background(), id, "1m", rows[3].T, 4)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("merged index history: %+v, %v; want %+v", got, err, want)
			}
			older, err := e.Klines(context.Background(), id, "1m", got[1].T, 2)
			if err != nil || !slices.Equal(older, want[:2]) {
				t.Fatalf("older index page: %+v, %v; want %+v", older, err, want[:2])
			}
		})
	}
}

func TestTencentIndexFeedUsesRawFields(t *testing.T) {
	for _, adjustment := range []PriceAdjustment{AdjustmentForward, AdjustmentBackward, AdjustmentNone} {
		for _, id := range []string{"SSE:000905", "SSE:000016", "SZSE:399300"} {
			t.Run(id+"/"+string(adjustment), func(t *testing.T) {
				in, _ := InstrumentOf(id)
				code := tencentCode(in)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					param := r.URL.Query().Get("param")
					if !strings.HasPrefix(param, code+",day,") || !strings.HasSuffix(param, ",") {
						t.Errorf("index requested adjusted Tencent bars: %s", param)
					}
					fmt.Fprintf(w, `{"data":{%q:{"day":[["2026-07-21","3000","3001","3002","2999","12"]],"qfqday":[["2026-07-21","1","1","1","1","1"]]}}}`, code)
				}))
				defer srv.Close()
				e := Eastmoney{AShareSource: AShareTencent, Adjustment: adjustment, His: srv.URL}
				want := []Bar{{T: time.Date(2026, 7, 21, 9, 30, 0, 0, shanghai).UnixMilli(), O: 3000, C: 3001, H: 3002, L: 2999, V: 1200}}
				got, err := e.Klines(context.Background(), id, "1d", 0, 1)
				if err != nil || !slices.Equal(got, want) {
					t.Fatalf("raw index day: %+v, %v; want %+v", got, err, want)
				}
			})
		}
	}
}
