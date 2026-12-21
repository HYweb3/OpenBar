package market

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

func liveClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = SystemProxy
	return &http.Client{Transport: tr, Timeout: 60 * time.Second}
}

// checkLiveBars asks f for each id's hours and days: each has bars, ordered,
// none at 0, the newest within recent of now; it logs the newest session's
// hours, to read the session off.
func checkLiveBars(t *testing.T, f Feed, ids []string, recent time.Duration) {
	ctx := context.Background()
	for _, id := range ids {
		in, ok := InstrumentOf(id)
		if !ok {
			t.Fatalf("%s: unknown", id)
		}
		for _, iv := range []string{"1h", "1d", "1w"} {
			bars, err := f.Klines(ctx, id, iv, 0, 300)
			if err != nil || len(bars) == 0 {
				t.Fatalf("%s %s: %d bars, %v", id, iv, len(bars), err)
			}
			for i, b := range bars {
				if i > 0 && b.T <= bars[i-1].T {
					t.Fatalf("%s %s: bar %d out of order", id, iv, i)
				}
				if b.L <= 0 || b.H < b.L {
					t.Fatalf("%s %s: bar %d %+v", id, iv, i, b)
				}
			}
			last := bars[len(bars)-1]
			if iv != "1w" && time.Since(time.UnixMilli(last.T)) > recent {
				t.Errorf("%s %s: newest bar from %s", id, iv, time.UnixMilli(last.T).In(in.Loc))
			}
			t.Logf("%s %s: %d bars, %s .. %s, last %+v", id, iv, len(bars),
				time.UnixMilli(bars[0].T).In(in.Loc).Format("2006-01-02 15:04"), time.UnixMilli(last.T).In(in.Loc).Format("Mon 01-02 15:04"), last)
			if iv == "1h" {
				day := time.UnixMilli(last.T).In(in.Loc).Format(time.DateOnly)
				var hours []string
				for _, b := range bars {
					if at := time.UnixMilli(b.T).In(in.Loc); at.Format(time.DateOnly) == day {
						hours = append(hours, at.Format("15:04"))
					}
				}
				t.Logf("%s hours of %s: %v", id, day, hours)
			}
		}
	}
	q, err := f.(interface {
		Quotes(context.Context, []string) ([]Ticker, error)
	}).Quotes(ctx, ids)
	if err != nil || len(q) != len(ids) {
		t.Fatalf("quotes: %+v, %v", q, err)
	}
	for _, tk := range q {
		if tk.Last <= 0 || tk.Open <= 0 {
			t.Errorf("quote %+v", tk)
		}
	}
	t.Logf("quotes: %+v", q)
	syms, err := f.Symbols(ctx, ids...)
	if err != nil {
		t.Fatalf("symbols: %v", err)
	}
	t.Logf("symbols: %+v", syms)
}

// TestPSXLive asks the PSX's Data Portal for shares and indices (#159), and
// its list of shares. CANDLE_LIVE=1 turns it on.
func TestPSXLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	c := liveClient()
	checkLiveBars(t, PSX{HTTP: c}, []string{"PSX:HBL", "PSX:OGDC", "PSX:KSE100", "PSX:KSE30", "PSX:KMI30", "PSX:ALLSHR"}, 4*24*time.Hour)
	body, err := PSXList(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := ParsePSXList(body)
	if len(list) < 500 {
		t.Fatalf("%d shares", len(list))
	}
	t.Logf("%d shares, %+v", len(list), list[0])
}

// TestMOEXLive asks the Moscow Exchange's ISS for shares and indices
// (#158), and its list of shares. CANDLE_LIVE=1 turns it on.
func TestMOEXLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	c := liveClient()
	checkLiveBars(t, MOEX{HTTP: c}, []string{"MOEX:SBER", "MOEX:GAZP", "MOEX:YDEX", "MOEX:IMOEX", "MOEX:RTSI"}, 4*24*time.Hour)
	body, err := MOEXList(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := ParseMOEXList(body)
	if len(list) < 200 {
		t.Fatalf("%d shares", len(list))
	}
	t.Logf("%d shares, %+v", len(list), list[0])
}
