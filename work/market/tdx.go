package market

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"slices"
	"time"
)

const (
	tdxPageSize = 800
	tdxLastPage = math.MaxUint16 / tdxPageSize
	tdxTimeout  = 5 * time.Second
)

// A connection has one caller at a time; each request owns its deadline.
type tdxConn struct{ net.Conn }

// ctxErr is ctx's error, and DeadlineExceeded as soon as its deadline is
// past: a connection's deadline, set from it, can fire before ctx's own
// timer marks it done.
func ctxErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}

func dialTDX(ctx context.Context, address string) (*tdxConn, error) {
	conn, err := (&net.Dialer{Timeout: tdxTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("tdx dial: %w", err)
	}
	c := &tdxConn{conn}
	for _, setup := range []byte{1, 2} {
		packet := []byte{0x0c, 0x02, 0x18, 0x93, 0, 1, 3, 0, 3, 0, 0x0d, 0, setup}
		packet[3] += setup - 1
		if _, err := c.request(ctx, packet); err != nil {
			c.Close()
			return nil, fmt.Errorf("tdx setup %d: %w", setup, err)
		}
	}
	return c, nil
}

func (c *tdxConn) request(ctx context.Context, packet []byte) (body []byte, err error) {
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if len(packet) < 12 {
		return nil, fmt.Errorf("tdx request: missing opcode")
	}
	deadline := time.Now().Add(tdxTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err = c.SetDeadline(deadline); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		c.SetDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
		c.SetDeadline(time.Time{})
		if err != nil {
			c.Close() // A failed frame cannot be reused as the next response.
			if cerr := ctxErr(ctx); cerr != nil {
				err = cerr
			}
		}
	}()
	for left := packet; len(left) > 0; {
		var n int
		n, err = c.Write(left)
		if err != nil {
			return nil, fmt.Errorf("tdx write: %w", err)
		}
		if n == 0 {
			return nil, io.ErrShortWrite
		}
		left = left[n:]
	}
	var header [16]byte
	if _, err = io.ReadFull(c, header[:]); err != nil {
		return nil, fmt.Errorf("tdx header: %w", err)
	}
	opcode := binary.LittleEndian.Uint16(packet[10:12])
	if got := binary.LittleEndian.Uint16(header[10:12]); got != opcode {
		return nil, fmt.Errorf("tdx response opcode %#04x, want %#04x", got, opcode)
	}
	packed := int(binary.LittleEndian.Uint16(header[12:14]))
	size := int(binary.LittleEndian.Uint16(header[14:16]))
	body = make([]byte, packed)
	if _, err = io.ReadFull(c, body); err != nil {
		return nil, fmt.Errorf("tdx body: %w", err)
	}
	if packed == size {
		return body, nil
	}
	input := bytes.NewReader(body)
	z, err := zlib.NewReader(input)
	if err != nil {
		return nil, fmt.Errorf("tdx zlib: %w", err)
	}
	defer z.Close()
	body, err = io.ReadAll(io.LimitReader(z, int64(size)+1))
	if err != nil {
		return nil, fmt.Errorf("tdx inflate: %w", err)
	}
	if len(body) != size || input.Len() != 0 {
		return nil, fmt.Errorf("tdx inflated length %d, want %d; trailing bytes %d", len(body), size, input.Len())
	}
	return body, nil
}

func (c *tdxConn) bars(ctx context.Context, in Instrument, category uint16, start, count int) ([]Bar, error) {
	if _, ok := tdxPeriods[category]; !ok {
		return nil, fmt.Errorf("tdx unsupported category %d", category)
	}
	if start < 0 || start > math.MaxUint16 || count < 1 || count > tdxPageSize {
		return nil, fmt.Errorf("tdx invalid range %d, %d", start, count)
	}
	market, err := tdxMarket(in)
	if err != nil {
		return nil, err
	}
	packet := make([]byte, 38)
	binary.LittleEndian.PutUint16(packet[0:2], 0x010c)
	binary.LittleEndian.PutUint32(packet[2:6], 0x01016408)
	binary.LittleEndian.PutUint16(packet[6:8], 0x001c)
	binary.LittleEndian.PutUint16(packet[8:10], 0x001c)
	binary.LittleEndian.PutUint16(packet[10:12], 0x052d)
	binary.LittleEndian.PutUint16(packet[12:14], uint16(market))
	copy(packet[14:20], in.Code)
	binary.LittleEndian.PutUint16(packet[20:22], category)
	binary.LittleEndian.PutUint16(packet[22:24], 1)
	binary.LittleEndian.PutUint16(packet[24:26], uint16(start))
	binary.LittleEndian.PutUint16(packet[26:28], uint16(count))
	body, err := c.request(ctx, packet)
	if err != nil {
		return nil, err
	}
	bars, err := tdxBars(body, in, category)
	if err != nil {
		return nil, fmt.Errorf("tdx %s offset %d: %w", in.ID, start, err)
	}
	if len(bars) > count {
		return nil, fmt.Errorf("tdx returned %d bars, requested %d", len(bars), count)
	}
	return bars, nil
}

func (c *tdxConn) history(ctx context.Context, in Instrument, category uint16, end int64, limit int) ([]Bar, error) {
	if limit < 0 {
		return nil, fmt.Errorf("tdx invalid limit %d", limit)
	}
	if limit == 0 {
		return nil, nil
	}
	pages := make(map[int][]Bar)
	page := func(n int) ([]Bar, error) {
		if bars, ok := pages[n]; ok {
			return bars, nil
		}
		bars, err := c.bars(ctx, in, category, n*tdxPageSize, tdxPageSize)
		if err == nil {
			pages[n] = bars
		}
		return bars, err
	}
	first, err := page(0)
	if err != nil || len(first) == 0 {
		return nil, err
	}
	n := 0
	if end > 0 && first[0].T > end {
		if len(first) < tdxPageSize {
			return nil, nil
		}
		lo, hi := 1, tdxLastPage+1
		for lo < hi {
			mid := lo + (hi-lo)/2
			bars, err := page(mid)
			if err != nil {
				return nil, err
			}
			if len(bars) == 0 || bars[0].T <= end {
				hi = mid
			} else if len(bars) < tdxPageSize {
				return nil, nil
			} else {
				lo = mid + 1
			}
		}
		n = lo
	}
	out := make([]Bar, 0, min(limit, tdxPageSize))
	seen := make(map[int64]struct{})
	for ; n <= tdxLastPage; n++ {
		bars, err := page(n)
		if err != nil {
			return nil, err
		}
		for _, b := range bars {
			if end > 0 && b.T > end {
				continue
			}
			if _, ok := seen[b.T]; !ok {
				seen[b.T] = struct{}{}
				out = append(out, b)
			}
		}
		if len(out) >= limit || len(bars) < tdxPageSize {
			break
		}
	}
	slices.SortFunc(out, func(a, b Bar) int {
		if a.T < b.T {
			return -1
		}
		if a.T > b.T {
			return 1
		}
		return 0
	})
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func tdxBars(body []byte, in Instrument, category uint16) ([]Bar, error) {
	if len(body) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.LittleEndian.Uint16(body))
	minimum := 16
	if in.Index {
		minimum += 4
	}
	if count > (len(body)-2)/minimum {
		return nil, io.ErrUnexpectedEOF
	}
	period, ok := tdxPeriods[category]
	if !ok {
		return nil, fmt.Errorf("unsupported category %d", category)
	}
	in.Loc = shanghai
	out := make([]Bar, 0, count)
	pos, base := 2, int64(0)
	for i := 0; i < count; i++ {
		if len(body)-pos < 4 {
			return nil, io.ErrUnexpectedEOF
		}
		var year, month, day, minute int
		if period.step > 0 {
			d := int(binary.LittleEndian.Uint16(body[pos:]))
			year, month, day = (d>>11)+2004, (d&2047)/100, (d&2047)%100
			minute = int(binary.LittleEndian.Uint16(body[pos+2:]))
		} else {
			d := int(binary.LittleEndian.Uint32(body[pos:]))
			year, month, day = d/10000, (d/100)%100, d%100
		}
		pos += 4
		if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 || minute >= 24*60 {
			return nil, fmt.Errorf("bar %d invalid date", i)
		}
		at := time.Date(year, time.Month(month), day, minute/60, minute%60, 0, 0, shanghai)
		if at.Year() != year || int(at.Month()) != month || at.Day() != day {
			return nil, fmt.Errorf("bar %d invalid calendar date", i)
		}
		if period.step > 0 {
			at = in.opening(at, period.step)
		} else {
			at = periodStart(at, period.klt).Add(in.Opens)
		}
		var delta [4]int64
		for k := range delta {
			v, next, err := tdxPrice(body, pos)
			if err != nil {
				return nil, fmt.Errorf("bar %d price %d: %w", i, k, err)
			}
			delta[k], pos = v, next
		}
		open, err := tdxAddPrice(base, delta[0])
		if err != nil {
			return nil, err
		}
		var price [4]int64
		price[0] = open
		for k := 1; k < len(price); k++ {
			price[k], err = tdxAddPrice(open, delta[k])
			if err != nil {
				return nil, err
			}
		}
		base = price[1]
		if len(body)-pos < minimum-8 {
			return nil, io.ErrUnexpectedEOF
		}
		volume := float64(math.Float32frombits(binary.LittleEndian.Uint32(body[pos:])))
		pos += 8
		if in.Index {
			pos += 4 // Advancing and declining counts follow each index bar.
		}
		b := Bar{T: at.UnixMilli(), O: float64(price[0]) / 1000, C: float64(price[1]) / 1000,
			H: float64(price[2]) / 1000, L: float64(price[3]) / 1000, V: volume}
		tolerance := 0.001000001
		if in.Index {
			// Published index extrema can differ from the close by one tick.
			tolerance = max(tolerance, in.Tick+1e-9)
		}
		if b.O < 0 || b.C < 0 || b.H < 0 || b.L < 0 || b.H+tolerance < max(b.O, b.C, b.L) || b.L-tolerance > min(b.O, b.C) {
			return nil, fmt.Errorf("bar %d invalid OHLC: O=%g H=%g L=%g C=%g", i, b.O, b.H, b.L, b.C)
		}
		if math.IsNaN(volume) || math.IsInf(volume, 0) || volume < 0 {
			return nil, fmt.Errorf("bar %d invalid volume", i)
		}
		if len(out) > 0 && out[len(out)-1].T > b.T {
			return nil, fmt.Errorf("bar %d out of chronological order", i)
		}
		out = append(out, b)
	}
	if pos != len(body) {
		return nil, fmt.Errorf("unexpected trailing bytes: %d", len(body)-pos)
	}
	return out, nil
}

func tdxPrice(body []byte, pos int) (int64, int, error) {
	if pos < 0 || pos >= len(body) {
		return 0, pos, io.ErrUnexpectedEOF
	}
	b := body[pos]
	pos++
	n, negative, shift := uint64(b&0x3f), b&0x40 != 0, uint(6)
	for b&0x80 != 0 {
		if pos == len(body) {
			return 0, pos, io.ErrUnexpectedEOF
		}
		b = body[pos]
		pos++
		part := uint64(b & 0x7f)
		if shift >= 63 || part > uint64(math.MaxInt64)>>shift {
			return 0, pos, fmt.Errorf("price varint overflow")
		}
		n |= part << shift
		shift += 7
	}
	v := int64(n)
	if negative {
		v = -v
	}
	return v, pos, nil
}

func tdxAddPrice(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return 0, fmt.Errorf("price delta overflow")
	}
	return a + b, nil
}
