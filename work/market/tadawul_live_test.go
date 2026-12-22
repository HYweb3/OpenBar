package market

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestTadawulLive asks CNBC for Saudi shares and TASI (#172), and
// stockanalysis.com for the list of Saudi stocks. CANDLE_LIVE=1 turns it on.
func TestTadawulLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	c := liveClient()
	checkLiveBars(t, Tadawul{HTTP: c}, []string{"TADAWUL:2222", "TADAWUL:1120", "TADAWUL:7010", "TADAWUL:9618", "TADAWUL:TASI"}, 4*24*time.Hour)
	body, err := TadawulList(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := ParseTadawulList(body)
	if len(list) < 300 {
		t.Fatalf("%d stocks", len(list))
	}
	t.Logf("%d stocks, %+v", len(list), list[0])
}
