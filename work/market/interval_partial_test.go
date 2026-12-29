package market

import (
	"context"
	"errors"
	"testing"
	"time"
)

type partialMinutes struct {
	Feed
	calls int
	err   error
}

func (f *partialMinutes) Klines(context.Context, string, string, int64, int) ([]Bar, error) {
	f.calls++
	if f.calls == 2 {
		return nil, f.err
	}
	return []Bar{
		{T: 180000, O: 1, H: 2, L: 1, C: 2, V: 1},
		{T: 240000, O: 2, H: 3, L: 2, C: 3, V: 1},
		{T: 300000, O: 3, H: 4, L: 3, C: 4, V: 1},
		{T: 360000, O: 4, H: 5, L: 4, C: 5, V: 1},
		{T: 420000, O: 5, H: 6, L: 5, C: 6, V: 1},
		{T: 480000, O: 6, H: 7, L: 6, C: 7, V: 1},
	}, nil
}

func TestGroupedHistoryPreservesPartialError(t *testing.T) {
	failure := errors.New("older history unavailable")
	f := &partialMinutes{err: failure}
	g := grouping{iv: Interval{N: 3, Unit: 'm'}, base: "1m", n: 3, loc: time.UTC}
	bars, err := g.klines(context.Background(), f, "BTCUSDT", 0, 3, 6)
	if !errors.Is(err, failure) || len(bars) != 1 || bars[0].T != 360000 || bars[0].O != 4 || bars[0].C != 7 || bars[0].V != 3 {
		t.Fatalf("partial grouped bars=%v error=%v", bars, err)
	}
}
