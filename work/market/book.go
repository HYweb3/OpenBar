package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// bookSnapshotLimit is how many levels a side the snapshot a book starts
// from has: Binance weighs 1000 at 10 for a spot pair, 20 for a perpetual.
const bookSnapshotLimit = 1000

// DepthDiff is a message of Binance's diff depth stream: the levels that
// changed, to the quantity they have now (0: gone), by the updates First to
// Last; Prev is the Last of the message before it, perpetuals' only.
type DepthDiff struct {
	First, Last, Prev int64
	Bids, Asks        [][2]float64 // price, quantity
}

// Book is a market's whole order book, as a snapshot and the diffs after
// it make it: quantities by price.
type Book struct {
	Bids, Asks map[float64]float64
	ID         int64 // the last update in it: the snapshot's, then each diff's Last
	perp       bool  // a perpetual's: its diffs chain by Prev
	applied    bool  // a diff has been since the snapshot
}

// ErrBookGap is a diff that does not follow on from the book: an update
// went missing, and the book needs a snapshot again.
var ErrBookGap = errors.New("order book: an update went missing")

// Apply brings the book up to date with d, as Binance's "how to manage a
// local order book" has it. A diff from before the book's updates changes
// nothing. The first after the snapshot must span the update after it
// (a spot pair's) or it (a perpetual's); a spot pair's next ones each
// begin at the update after the last, a perpetual's each name the last as
// Prev.
func (b *Book) Apply(d DepthDiff) error {
	if d.Last < b.ID || !b.perp && d.Last == b.ID {
		return nil
	}
	var follows bool
	switch {
	case !b.applied && b.perp:
		follows = d.First <= b.ID
	case !b.applied:
		follows = d.First <= b.ID+1
	case b.perp:
		follows = d.Prev == b.ID
	default:
		follows = d.First == b.ID+1
	}
	if !follows {
		return ErrBookGap
	}
	setLevels(b.Bids, d.Bids)
	setLevels(b.Asks, d.Asks)
	b.ID, b.applied = d.Last, true
	return nil
}

func setLevels(side map[float64]float64, levels [][2]float64) {
	for _, l := range levels {
		if l[1] > 0 {
			side[l[0]] = l[1]
		} else {
			delete(side, l[0])
		}
	}
}

// Top is the n levels a side nearest the middle, best first, their Totals
// summed outward.
func (b *Book) Top(n int) (bids, asks []DepthLevel) {
	return nearest(b.Bids, n, true), nearest(b.Asks, n, false)
}

func nearest(side map[float64]float64, n int, desc bool) []DepthLevel {
	prices := make([]float64, 0, len(side))
	for p := range side {
		prices = append(prices, p)
	}
	slices.SortFunc(prices, func(x, y float64) int {
		if desc {
			return cmp.Compare(y, x)
		}
		return cmp.Compare(x, y)
	})
	out := make([]DepthLevel, 0, min(n, len(prices)))
	cum := 0.0
	for _, p := range prices[:min(n, len(prices))] {
		cum += side[p]
		out = append(out, DepthLevel{Price: p, Qty: side[p], Total: cum})
	}
	return out
}

// depthEvent is a diff as the stream writes it. encoding/json matches a key
// with no exact field case-insensitively: E and U have fields of their own,
// else they would land on e and u.
type depthEvent struct {
	Type  string      `json:"e"`
	Event int64       `json:"E"`
	First int64       `json:"U"`
	Last  int64       `json:"u"`
	Prev  int64       `json:"pu"`
	Bids  [][2]string `json:"b"`
	Asks  [][2]string `json:"a"`
}

func parseLevels(rows [][2]string) ([][2]float64, error) {
	out := make([][2]float64, len(rows))
	for i, r := range rows {
		p, err := strconv.ParseFloat(r[0], 64)
		if err != nil {
			return nil, fmt.Errorf("depth price %q", r[0])
		}
		q, err := strconv.ParseFloat(r[1], 64)
		if err != nil {
			return nil, fmt.Errorf("depth qty %q", r[1])
		}
		out[i] = [2]float64{p, q}
	}
	return out, nil
}

var depthEvents = sync.Pool{New: func() any { return new(depthEvent) }}

func parseDepthDiff(data []byte) (DepthDiff, error) {
	e := depthEvents.Get().(*depthEvent)
	defer func() {
		clear(e.Bids)
		clear(e.Asks)
		*e = depthEvent{Bids: e.Bids[:0], Asks: e.Asks[:0]}
		depthEvents.Put(e)
	}()
	if err := json.Unmarshal(data, e); err != nil {
		return DepthDiff{}, err
	}
	if e.Type != "depthUpdate" {
		return DepthDiff{}, fmt.Errorf("unexpected message %.200s", data)
	}
	d := DepthDiff{First: e.First, Last: e.Last, Prev: e.Prev}
	var err error
	if d.Bids, err = parseLevels(e.Bids); err != nil {
		return DepthDiff{}, err
	}
	if d.Asks, err = parseLevels(e.Asks); err != nil {
		return DepthDiff{}, err
	}
	return d, nil
}

func parseBookSnapshot(body []byte, perp bool) (*Book, error) {
	var r struct {
		ID   int64       `json:"lastUpdateId"`
		Bids [][2]string `json:"bids"`
		Asks [][2]string `json:"asks"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	b := &Book{Bids: map[float64]float64{}, Asks: map[float64]float64{}, ID: r.ID, perp: perp}
	for _, side := range []struct {
		rows [][2]string
		m    map[float64]float64
	}{{r.Bids, b.Bids}, {r.Asks, b.Asks}} {
		levels, err := parseLevels(side.rows)
		if err != nil {
			return nil, err
		}
		setLevels(side.m, levels)
	}
	return b, nil
}

// streamBook keeps a book from the diffs the stream at wsURL sends and the
// snapshot asked for once the first comes, calling fn with it after each
// diff, until ctx ends or the connection drops. The diffs that come while
// the snapshot is being asked for wait for it; one that does not follow on
// drops the book till a new snapshot.
func streamBook(ctx context.Context, client *http.Client, wsURL string, snapshot func(context.Context) (*Book, error), fn func(*Book)) error {
	type snap struct {
		book *Book
		err  error
	}
	var book *Book
	var waiting []DepthDiff
	var asked chan snap
	return streamFrom(ctx, client, wsURL, func(data []byte) error {
		d, err := parseDepthDiff(data)
		if err != nil {
			return err
		}
		if book != nil {
			if book.Apply(d) != nil {
				book = nil
				return nil
			}
			fn(book)
			return nil
		}
		waiting = append(waiting, d)
		if asked == nil {
			asked = make(chan snap, 1)
			go func(c chan<- snap) {
				b, err := snapshot(ctx)
				c <- snap{b, err}
			}(asked)
		}
		select {
		case s := <-asked:
			asked = nil
			if s.err != nil {
				return s.err
			}
			diffs := waiting
			waiting = nil
			for _, d := range diffs {
				if s.book.Apply(d) != nil { // the snapshot is older than the diffs: another
					return nil
				}
			}
			book = s.book
			fn(book)
		default:
		}
		return nil
	})
}

func bookSnapshot(client *http.Client, u string, perp bool) func(context.Context) (*Book, error) {
	return func(ctx context.Context) (*Book, error) {
		body, err := get(ctx, client, u)
		if err != nil {
			return nil, err
		}
		return parseBookSnapshot(body, perp)
	}
}

func bookQuery(symbol string) string {
	return url.Values{"symbol": {symbol}, "limit": {strconv.Itoa(bookSnapshotLimit)}}.Encode()
}

// StreamBook calls fn with the pair's whole order book as it changes, ten
// times a second, until ctx ends or the connection drops. fn runs on the
// stream's goroutine and must not keep the book.
func (b Binance) StreamBook(ctx context.Context, symbol string, fn func(*Book)) error {
	err := streamBook(ctx, b.HTTP, b.ws()+"/ws/"+strings.ToLower(symbol)+"@depth@100ms",
		bookSnapshot(b.HTTP, b.rest()+"/api/v3/depth?"+bookQuery(symbol), false), fn)
	return fmt.Errorf("binance book stream: %w", err)
}

// StreamBook follows the perpetual's book as Binance.StreamBook does. Its
// diff stream is on the /public route.
func (p Perp) StreamBook(ctx context.Context, symbol string, fn func(*Book)) error {
	s := perpSymbol(symbol)
	err := streamBook(ctx, p.HTTP, p.ws()+"/public/ws/"+strings.ToLower(s)+"@depth@100ms",
		bookSnapshot(p.HTTP, p.rest()+"/fapi/v1/depth?"+bookQuery(s), true), fn)
	return fmt.Errorf("binance perp book stream: %w", err)
}
