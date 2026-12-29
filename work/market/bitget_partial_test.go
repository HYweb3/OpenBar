package market

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBitgetKlinesPreservesPartialHistoryError(t *testing.T) {
	for _, recent := range []bool{false, true} {
		t.Run(fmt.Sprintf("recent=%v", recent), func(t *testing.T) {
			newest := time.Now().Truncate(time.Hour).UnixMilli()
			end := newest - 31*24*time.Hour.Milliseconds()
			if recent {
				end = 0
			}
			historyCalls := 0
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				at := newest
				if strings.HasSuffix(r.URL.Path, "/history-candles") {
					historyCalls++
					if historyCalls == 2 {
						return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader("history throttled")), Request: r}, nil
					}
					if recent {
						at -= time.Hour.Milliseconds()
					} else {
						at = end
					}
				}
				body := fmt.Sprintf(`{"code":"00000","data":[["%d","1","2","0.5","1.5","10"]]}`, at)
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			bars, err := (Bitget{HTTP: client}).Klines(context.Background(), "BITGET:BTCUSDT", "1h", end, 3)
			want := 1
			if recent {
				want = 2
			}
			var status *StatusError
			if len(bars) != want || !errors.As(err, &status) || status.Code != 429 || status.RetryAfter != time.Minute {
				t.Fatalf("partial history: bars=%v error=%v", bars, err)
			}
			for i := 1; i < len(bars); i++ {
				if bars[i-1].T >= bars[i].T {
					t.Fatalf("bars are not chronological: %v", bars)
				}
			}
		})
	}
}
