package market

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestGateLive asks Gate's spot and perpetual APIs themselves through the
// system proxy. CANDLE_LIVE=1 turns it on.
func TestGateLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE is not set")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = SystemProxy
	c := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	for _, id := range []string{"GATE:BTC_USDT", "GATE:BTC_USDT.P"} {
		t.Run(id, func(t *testing.T) {
			g := Gate{HTTP: c, Perp: IsPerp(id)}
			liveFeed(t, g, id)

			bids, asks, _, err := g.bookSnapshot(context.Background(), Code(id))
			if err != nil || len(bids) == 0 || len(asks) == 0 {
				t.Fatalf("book snapshot: %d bids, %d asks, %v", len(bids), len(asks), err)
			}
			ob, err := FetchDepth(context.Background(), c, id, 20)
			if err != nil || len(ob.Bids) == 0 || len(ob.Asks) == 0 {
				t.Fatalf("depth: %+v, %v", ob, err)
			}
			t.Logf("depth: best bid %v (%v), best ask %v (%v)", ob.Bids[0].Price, ob.Bids[0].Qty, ob.Asks[0].Price, ob.Asks[0].Qty)
			if IsPerp(id) && ob.Bids[0].Qty > 1000 {
				t.Fatalf("perp depth quantity %v is in contracts, not BTC", ob.Bids[0].Qty)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			n := 0
			_ = g.StreamBook(ctx, id, func(b *Book) {
				n++
				if len(b.Bids) == 0 || len(b.Asks) == 0 {
					t.Errorf("empty book")
				}
				cancel()
			})
			if n == 0 {
				t.Fatal("StreamBook sent no book")
			}
		})
	}
}
