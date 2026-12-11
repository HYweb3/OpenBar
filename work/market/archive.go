package market

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// ErrNoArchive is a day Binance has not published the trades archive of:
// today, and yesterday until some hours into today.
var ErrNoArchive = errors.New("binance: no trades archive for the day")

const (
	binanceArchive = "https://data.binance.vision"
	dayMs          = 86_400_000
	maxArchive     = 1 << 30
	archiveTimeout = 10 * time.Minute
)

// DayTrades calls fn with each of the pair's trades on the UTC day opening
// at day (Unix ms), oldest first, from Binance's daily archive of them.
func (b Binance) DayTrades(ctx context.Context, symbol string, day int64, fn func(Trade)) error {
	return dayTrades(ctx, b.HTTP, archiveBase(b.Archive)+"/data/spot/daily/aggTrades/", symbol, day, fn)
}

// DayTrades calls fn with each of the perpetual's trades on the UTC day
// opening at day, as Binance.DayTrades.
func (p Perp) DayTrades(ctx context.Context, symbol string, day int64, fn func(Trade)) error {
	return dayTrades(ctx, p.HTTP, archiveBase(p.Archive)+"/data/futures/um/daily/aggTrades/", perpSymbol(symbol), day, fn)
}

func archiveBase(host string) string {
	if host != "" {
		return host
	}
	return binanceArchive
}

func dayTrades(ctx context.Context, c *http.Client, dir, sym string, day int64, fn func(Trade)) error {
	if day%dayMs != 0 {
		return fmt.Errorf("binance archive: %d is not a UTC day's start", day)
	}
	name := sym + "-aggTrades-" + time.UnixMilli(day).UTC().Format(time.DateOnly)
	// The client's own timeout is for API calls, far shorter than a download.
	hc := &http.Client{Timeout: archiveTimeout}
	if c != nil {
		*hc = *c
		hc.Timeout = archiveTimeout
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dir+sym+"/"+name+".zip", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return fmt.Errorf("%s: %w", name, ErrNoArchive)
	default:
		return &StatusError{Code: res.StatusCode, Text: "binance archive " + name + ": " + res.Status, RetryAfter: retryAfter(res.Header)}
	}
	archive, err := os.CreateTemp("", "openbar-aggTrades-*.zip")
	if err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	size, err := io.Copy(archive, io.LimitReader(res.Body, maxArchive+1))
	if err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	if size > maxArchive {
		return fmt.Errorf("binance archive %s: over %d bytes", name, maxArchive)
	}
	zr, err := zip.NewReader(archive, size)
	if err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	if len(zr.File) == 0 {
		return fmt.Errorf("binance archive %s: empty", name)
	}
	f, err := zr.File[0].Open()
	if err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	defer f.Close()
	if err := parseArchive(f, fn); err != nil {
		return fmt.Errorf("binance archive %s: %w", name, err)
	}
	return nil
}

// parseArchive reads an aggTrades archive's CSV, a header line or none:
// agg_trade_id, price, quantity, first_trade_id, last_trade_id,
// transact_time, is_buyer_maker. The time is in ms, or µs in newer files.
func parseArchive(r io.Reader, fn func(Trade)) error {
	sc := bufio.NewScanner(r)
	var cols [7][]byte
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if n == 1 && (line[0] < '0' || line[0] > '9') {
			continue // the header
		}
		rest := line
		for i := range cols {
			j := bytes.IndexByte(rest, ',')
			if j < 0 {
				if i < len(cols)-1 {
					return fmt.Errorf("line %d: %d columns, want 7", n, i+1)
				}
				j = len(rest)
			}
			cols[i], rest = rest[:j], rest[min(j+1, len(rest)):]
		}
		id, err1 := strconv.ParseInt(string(cols[0]), 10, 64)
		price, err2 := strconv.ParseFloat(string(cols[1]), 64)
		qty, err3 := strconv.ParseFloat(string(cols[2]), 64)
		at, err4 := strconv.ParseInt(string(cols[5]), 10, 64)
		maker, err5 := strconv.ParseBool(string(cols[6]))
		if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
		if at > 1e14 {
			at /= 1000
		}
		fn(Trade{ID: id, T: at, Price: price, Qty: qty, Buy: !maker})
	}
	return sc.Err()
}
