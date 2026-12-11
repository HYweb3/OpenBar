package market

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// bqHubServer is biquote's API and hub together: an ohlc of one open bar,
// a latest tick, and a hub pushing what pushes says. The hub speaks SignalR's
// JSON protocol as biquote's does: negotiate, handshake, Subscribe, then the
// ticks on ReceiveTick, one record at a time. asks counts the REST requests
// the API answered, which is what a poll while the hub is up would show.
func bqHubServer(t *testing.T, open Bar, pushes []any) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	asks := &atomic.Int32{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/XAUUSD/ohlc", func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		bar, _ := json.Marshal(map[string]any{
			"openTime": time.UnixMilli(open.T).UTC().Format(time.RFC3339),
			"open":     open.O, "high": open.H, "low": open.L, "close": open.C,
			"tickVolume": open.V, "isOpen": true,
		})
		fmt.Fprintf(w, `{"symbol":"XAUUSD","bars":[%s]}`, bar)
	})
	mux.HandleFunc("/api/latest", func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		fmt.Fprint(w, `{"XAUUSD":{"symbol":"XAUUSD","mid":3649.5,"dayDiffPercent":1}}`)
	})
	mux.HandleFunc("/hubs/tick/negotiate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "the negotiate is a POST", http.StatusMethodNotAllowed)
			return
		}
		fmt.Fprint(w, `{"negotiateVersion":1,"connectionId":"c1","connectionToken":"t1",`+
			`"availableTransports":[{"transport":"WebSockets","transferFormats":["Text"]}]}`)
	})
	mux.HandleFunc("/hubs/tick", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") == "" {
			http.Error(w, "no connection id", http.StatusBadRequest)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()
		if _, data, err := c.Read(ctx); err != nil || !bytes.Contains(data, []byte(`"protocol"`)) {
			return // no handshake, no records
		}
		c.Write(ctx, websocket.MessageText, append([]byte("{}"), 0x1e))
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			for _, rec := range bytes.Split(data, []byte{0x1e}) {
				var m struct {
					Type   int    `json:"type"`
					Target string `json:"target"`
				}
				if json.Unmarshal(rec, &m) != nil || m.Type != 1 {
					continue // the client's ping, or a completion
				}
				if m.Target != "Subscribe" {
					continue // SubscribeCandles takes no ticks of its own
				}
				go func() {
					for _, p := range pushes {
						body, _ := json.Marshal(p)
						msg := append([]byte(`{"type":1,"target":"ReceiveTick","arguments":[`), body...)
						msg = append(msg, []byte("]}")...)
						msg = append(msg, 0x1e)
						if c.Write(ctx, websocket.MessageText, msg) != nil {
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
				}()
			}
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s, asks
}

// tickNow is a tick of XAUUSD at at, priced mid.
func tickNow(at time.Time, mid float64) biquoteTick {
	return biquoteTick{Symbol: "XAUUSD", Mid: mid, DayDiffPercent: 2, Timestamp: at.UTC().Format(time.RFC3339Nano)}
}

// The watchlist is priced by the hub's ticks, the REST answer only a floor.
func TestBiquoteHubWatch(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := bqHubServer(t, Bar{}, []any{tickNow(now, 3652.5), tickNow(now, 3653.5)})
	b := Biquote{HTTP: srv.Client(), Base: srv.URL, Every: time.Hour} // the floor never comes
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	var lasts []float64
	err := b.Watch(ctx, []string{"Biquote:XAUUSD"}, func(tk Ticker) {
		mu.Lock()
		lasts = append(lasts, tk.Last)
		mu.Unlock()
	})
	if err == nil {
		t.Fatal("Watch ended without its context")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lasts) < 3 || lasts[len(lasts)-2] != 3652.5 || lasts[len(lasts)-1] != 3653.5 {
		t.Fatalf("the ticks are %v", lasts)
	}
	if lasts[0] != 3649.5 {
		t.Fatalf("the floor is not asked first: %v", lasts)
	}
}

// A closed market's quote is pushed again every few seconds. The open bar
// stays the feed's own: the dead tick does not price it, nor close it.
func TestBiquoteHubStreamStaleTick(t *testing.T) {
	m := time.Now().UTC().Add(-6 * time.Hour).Truncate(time.Minute)
	seed := Bar{T: m.UnixMilli(), O: 3794.172, H: 3795.934, L: 3794.172, C: 3794.721, V: 131}
	srv, _ := bqHubServer(t, seed, []any{tickNow(m.Add(39*time.Second), 3795.08)})
	b := Biquote{HTTP: srv.Client(), Base: srv.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var open []Bar
	err := b.Stream(ctx, "Biquote:XAUUSD", "1m", func(bar Bar, closed bool, at int64) {
		if closed {
			t.Errorf("the dead tick closed the bar: %+v", bar)
			return
		}
		mu.Lock()
		open = append(open, bar)
		mu.Unlock()
	})
	if err == nil {
		t.Fatal("Stream ended without its context")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(open) == 0 {
		t.Fatal("the feed's open bar never came")
	}
	for _, bar := range open {
		if bar.C != seed.C || bar.H != seed.H || bar.L != seed.L || bar.T != seed.T {
			t.Fatalf("the dead tick priced the open bar: %+v", bar)
		}
	}
}

// The chart's open bar is the ticks': its close moves on every one, and the
// first tick of a new window closes it.
func TestBiquoteHubStream(t *testing.T) {
	m := time.Now().UTC().Truncate(time.Minute)
	seed := Bar{T: m.UnixMilli(), O: 3650, H: 3651, L: 3649, C: 3650, V: 7}
	pushes := []any{
		tickNow(m.Add(30*time.Second), 3652),
		tickNow(m.Add(40*time.Second), 3653),
		tickNow(m.Add(65*time.Second), 3655), // a minute on: the bar before it closes
		tickNow(m.Add(70*time.Second), 3656),
	}
	srv, _ := bqHubServer(t, seed, pushes)
	b := Biquote{HTTP: srv.Client(), Base: srv.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	var open []Bar
	var closed []Bar
	err := b.Stream(ctx, "Biquote:XAUUSD", "1m", func(bar Bar, isClosed bool, at int64) {
		mu.Lock()
		defer mu.Unlock()
		if isClosed {
			closed = append(closed, bar)
			return
		}
		open = append(open, bar)
	})
	if err == nil {
		t.Fatal("Stream ended without its context")
	}
	mu.Lock()
	defer mu.Unlock()
	// The floor repeats the feed's own bar; the ticks' bars come on top of it.
	for _, want := range []struct {
		t, close float64
	}{{float64(m.UnixMilli()), 3652}, {float64(m.UnixMilli()), 3653}, {float64(m.Add(time.Minute).UnixMilli()), 3656}} {
		if !slices.ContainsFunc(open, func(b Bar) bool { return float64(b.T) == want.t && b.C == want.close }) {
			t.Fatalf("no bar closing at %v in %v", want.close, open)
		}
	}
	if !slices.ContainsFunc(open, func(b Bar) bool { return b.H == 3653 }) {
		t.Fatalf("the high does not follow the ticks: %v", open)
	}
	if len(closed) != 1 || closed[0].T != m.UnixMilli() || closed[0].C != 3653 || closed[0].L != 3649 {
		t.Fatalf("the closed bar is %v", closed)
	}
	if last := open[len(open)-1]; last.T != m.Add(time.Minute).UnixMilli() || last.O != 3655 {
		t.Fatalf("the new bar opens at the tick: %+v", last)
	}
}

// The REST API is the floor under a dropped socket, not the feed: while the
// hub's subscriptions are in, nothing is polled. biquote's documentation and
// terms ask exactly that.
func TestBiquoteHubPollsRestOnlyWhenDown(t *testing.T) {
	now := time.Now().UTC()
	srv, asks := bqHubServer(t, Bar{}, []any{tickNow(now, 3652.5)})
	b := Biquote{HTTP: srv.Client(), Base: srv.URL, Every: 40 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go b.Watch(ctx, []string{"Biquote:XAUUSD"}, func(Ticker) {})
	time.Sleep(400 * time.Millisecond) // the handshake, the subscription, the first ask
	settled := asks.Load()
	if settled == 0 {
		t.Fatal("the watchlist was never priced by the REST API")
	}
	time.Sleep(600 * time.Millisecond) // fifteen floors' worth, were the hub not carrying it
	if got := asks.Load(); got != settled {
		t.Fatalf("the REST API was asked %d more times with the hub up", got-settled)
	}
}
