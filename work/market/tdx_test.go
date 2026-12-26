package market

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

func tdxTestFrame(t *testing.T, opcode uint16, body []byte, compressed bool) []byte {
	t.Helper()
	packed := body
	if compressed {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		packed = b.Bytes()
	}
	frame := make([]byte, 16, 16+len(packed))
	binary.LittleEndian.PutUint16(frame[10:12], opcode)
	binary.LittleEndian.PutUint16(frame[12:14], uint16(len(packed)))
	binary.LittleEndian.PutUint16(frame[14:16], uint16(len(body)))
	return append(frame, packed...)
}

// reply receives complete non-setup packets and returns a complete frame.
// A nil reply closes the connection. Setup1/2 are checked and answered here.
func newTDXTestServer(t *testing.T, reply func(packet []byte) []byte) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var connections []net.Conn
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, conn)
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				setup := byte(1)
				for {
					var header [10]byte
					if _, err := io.ReadFull(conn, header[:]); err != nil {
						return
					}
					size := int(binary.LittleEndian.Uint16(header[8:10]))
					packet := make([]byte, 10+size)
					copy(packet, header[:])
					if _, err := io.ReadFull(conn, packet[10:]); err != nil {
						return
					}
					var frame []byte
					if setup <= 2 {
						want := []byte{0x0c, 0x02, 0x18, 0x92 + setup, 0, 1, 3, 0, 3, 0, 0x0d, 0, setup}
						if !bytes.Equal(packet, want) {
							t.Errorf("setup %d: %x, want %x", setup, packet, want)
							return
						}
						setup++
						frame = tdxTestFrame(t, 0x000d, nil, false)
					} else {
						frame = reply(packet)
					}
					if frame == nil {
						return
					}
					for pos := 0; pos < len(frame); {
						n := min(1024, len(frame)-pos)
						if pos < 16 {
							n = 1
						}
						if _, err := conn.Write(frame[pos : pos+n]); err != nil {
							return
						}
						pos += n
					}
					if len(frame) < 16 || len(frame) != 16+int(binary.LittleEndian.Uint16(frame[12:14])) {
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		for _, c := range connections {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return listener.Addr().String()
}

func tdxTestPrice(body []byte, value int64) []byte {
	n := uint64(value)
	sign := byte(0)
	if value < 0 {
		n, sign = uint64(-value), 0x40
	}
	first := byte(n&0x3f) | sign
	n >>= 6
	if n > 0 {
		first |= 0x80
	}
	body = append(body, first)
	for n > 0 {
		b := byte(n & 0x7f)
		n >>= 7
		if n > 0 {
			b |= 0x80
		}
		body = append(body, b)
	}
	return body
}

func tdxTestBody(t *testing.T, bars []Bar, index bool, category uint16) []byte {
	t.Helper()
	body := binary.LittleEndian.AppendUint16(nil, uint16(len(bars)))
	base := int64(0)
	for _, b := range bars {
		at := time.UnixMilli(b.T).In(shanghai)
		if step := map[uint16]time.Duration{8: time.Minute, 0: 5 * time.Minute, 1: 15 * time.Minute, 2: 30 * time.Minute, 3: time.Hour}[category]; step > 0 {
			at = at.Add(step)
			day := (at.Year()-2004)<<11 | int(at.Month())*100 + at.Day()
			body = binary.LittleEndian.AppendUint16(body, uint16(day))
			body = binary.LittleEndian.AppendUint16(body, uint16(at.Hour()*60+at.Minute()))
		} else {
			body = binary.LittleEndian.AppendUint32(body, uint32(at.Year()*10000+int(at.Month())*100+at.Day()))
		}
		o, c, h, l := int64(math.Round(b.O*1000)), int64(math.Round(b.C*1000)), int64(math.Round(b.H*1000)), int64(math.Round(b.L*1000))
		for _, delta := range []int64{o - base, c - o, h - o, l - o} {
			body = tdxTestPrice(body, delta)
		}
		base = c
		body = binary.LittleEndian.AppendUint32(body, math.Float32bits(float32(b.V)))
		body = binary.LittleEndian.AppendUint32(body, math.Float32bits(float32(b.V*b.C)))
		if index {
			body = binary.LittleEndian.AppendUint16(body, 123)
			body = binary.LittleEndian.AppendUint16(body, 456)
		}
	}
	return body
}

func tdxTestRows(n int) []Bar {
	rows := make([]Bar, 0, n)
	day := time.Date(2026, 7, 21, 0, 0, 0, 0, shanghai)
	for len(rows) < n {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			for i := 0; i < 240 && len(rows) < n; i++ {
				tod := hm(9, 30) + time.Duration(i)*time.Minute
				if i >= 120 {
					tod = hm(13, 0) + time.Duration(i-120)*time.Minute
				}
				rows = append(rows, Bar{T: day.Add(tod).UnixMilli(), O: 5.23, H: 5.24, L: 5.19, C: 5.21, V: 715200})
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return rows
}

func newTDXTestHistory(t *testing.T, in Instrument, rows []Bar) (string, func() []int) {
	t.Helper()
	var mu sync.Mutex
	var starts []int
	address := newTDXTestServer(t, func(packet []byte) []byte {
		if len(packet) != 38 || binary.LittleEndian.Uint16(packet[10:12]) != 0x052d || string(packet[14:20]) != in.Code {
			t.Errorf("invalid bars request %x", packet)
			return nil
		}
		market := uint16(1)
		if in.Ticker == "0."+in.Code {
			market = 0
		}
		if binary.LittleEndian.Uint16(packet[12:14]) != market || binary.LittleEndian.Uint16(packet[22:24]) != 1 {
			t.Errorf("invalid market or adjustment field %x", packet)
			return nil
		}
		category := binary.LittleEndian.Uint16(packet[20:22])
		start, count := int(binary.LittleEndian.Uint16(packet[24:26])), int(binary.LittleEndian.Uint16(packet[26:28]))
		mu.Lock()
		starts = append(starts, start)
		mu.Unlock()
		last := max(0, len(rows)-start)
		first := max(0, last-count)
		return tdxTestFrame(t, 0x052d, tdxTestBody(t, rows[first:last], in.Index, category), start%1600 == 0)
	})
	return address, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(starts)
	}
}

func tdxTestDial(t *testing.T, address string) *tdxConn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := dialTDX(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestTDXRealMinuteSamples(t *testing.T) {
	in := cnStock("SSE", "600795")
	for _, tc := range []struct {
		name, hex, date string
		o, h, l, c, v   float64
	}{
		{"latest", "0200b8b435039455000a0000469b48902ed449b8b4360300000a0000d6b5478039f848", "2026-12-08 13:40", 5.46, 5.47, 5.46, 5.46, 318000},
		{"august", "02003cb33b02ae5154005e009c2e4924c8634a3cb33c02004a0054c0ab6d498e979a4a", "2026-08-28 09:30", 5.23, 5.23, 5.20, 5.21, 715200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := hex.DecodeString(tc.hex)
			if err != nil {
				t.Fatal(err)
			}
			bars, err := tdxBars(body, in, 8)
			if err != nil || len(bars) != 2 {
				t.Fatalf("bars %v, error %v", bars, err)
			}
			at, _ := time.ParseInLocation("2006-01-02 15:04", tc.date, shanghai)
			want := Bar{T: at.UnixMilli(), O: tc.o, H: tc.h, L: tc.l, C: tc.c, V: tc.v}
			if bars[0] != want || bars[1].T != want.T+60000 {
				t.Fatalf("bars %+v, want first %+v and next minute", bars, want)
			}
		})
	}
}

func TestTDXBars(t *testing.T) {
	for _, index := range []bool{false, true} {
		for _, ex := range []string{"SSE", "SZSE"} {
			t.Run(ex+map[bool]string{false: "/stock", true: "/index"}[index], func(t *testing.T) {
				in := cnStock(ex, "000001")
				in.Index = index
				rows := tdxTestRows(3)
				rows[1].O, rows[1].H, rows[1].L, rows[1].C, rows[1].V = 4.975, 5.05, 4.91, 5.001, 3024000
				address, _ := newTDXTestHistory(t, in, rows)
				c := tdxTestDial(t, address)
				got, err := c.bars(context.Background(), in, 8, 0, 800)
				if err != nil || !reflect.DeepEqual(got, rows) {
					t.Fatalf("bars %+v, error %v, want %+v", got, err, rows)
				}
				days, err := c.bars(context.Background(), in, 9, 0, 800)
				if err != nil || len(days) != 3 {
					t.Fatalf("days %+v, error %v", days, err)
				}
				for i, b := range days {
					if b.T != rows[0].T || b.O != rows[i].O || b.V != rows[i].V {
						t.Fatalf("daily open or OHLCV: %+v", days)
					}
				}
			})
		}
	}
}

func TestTDXMinuteHistory(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(23520)
	for _, tc := range []struct {
		name string
		end  int64
		last int
	}{
		{"latest", 0, len(rows) - 1},
		{"november", time.Date(2026, 11, 12, 10, 30, 0, 0, shanghai).UnixMilli(), -1},
		{"august", time.Date(2026, 8, 28, 9, 30, 0, 0, shanghai).UnixMilli(), -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last := tc.last
			if last < 0 {
				last = slices.IndexFunc(rows, func(b Bar) bool { return b.T == tc.end })
				if last < 0 {
					t.Fatal("missing boundary in fixture")
				}
			}
			address, requests := newTDXTestHistory(t, in, rows)
			c := tdxTestDial(t, address)
			got, err := c.history(context.Background(), in, 8, tc.end, 1000)
			want := rows[last-999 : last+1]
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %d bars, error %v, want %d ending at %d", len(got), err, len(want), last)
			}
			starts := requests()
			if len(starts) > 11 || len(slices.Compact(slices.Sorted(slices.Values(starts)))) != len(starts) {
				t.Fatalf("linear scan or repeated page: %v", starts)
			}
			if tc.end == 0 && !reflect.DeepEqual(starts, []int{0, 800}) {
				t.Fatalf("latest 1000 requests: %v", starts)
			}
			// A second request must not reuse offset data from an earlier call.
			before := len(starts)
			if _, err := c.history(context.Background(), in, 8, tc.end, 1); err != nil {
				t.Fatal(err)
			}
			if requests()[before] != 0 {
				t.Fatalf("cross-call page cache: %v", requests())
			}
		})
	}
}

func TestTDXMinuteEndBoundary(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(1800)
	address, _ := newTDXTestHistory(t, in, rows)
	c := tdxTestDial(t, address)
	for _, last := range []int{0, 199, 200, 999, 1000, 1799} {
		for _, offset := range []int64{-1, 0, 1} {
			end := rows[last].T + offset
			at := last
			if offset < 0 {
				at--
			}
			got, err := c.history(context.Background(), in, 8, end, 1000)
			if err != nil {
				t.Fatal(err)
			}
			want := rows[max(0, at-999) : at+1]
			if !slices.Equal(got, want) {
				t.Fatalf("last %d offset %d: %d bars, want %d", last, offset, len(got), len(want))
			}
		}
	}
}

func TestTDXMinuteTerminalPages(t *testing.T) {
	in := cnStock("SSE", "600795")
	for _, n := range []int{0, 1, 320, 800, 1600, 23520, (tdxLastPage + 1) * 800} {
		rows := tdxTestRows(n)
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			address, requests := newTDXTestHistory(t, in, rows)
			c := tdxTestDial(t, address)
			got, err := c.history(context.Background(), in, 8, 0, n+1000)
			if err != nil || !slices.Equal(got, rows) {
				t.Fatalf("got %d bars, error %v, want %d", len(got), err, n)
			}
			starts := requests()
			wantPages := n/800 + 1
			if wantPages > tdxLastPage+1 {
				wantPages = tdxLastPage + 1
			}
			if len(starts) != wantPages || starts[len(starts)-1] > math.MaxUint16 {
				t.Fatalf("terminal page requests %v, want %d", starts, wantPages)
			}
			if n == 23520 && starts[len(starts)-1] != 23200 {
				t.Fatalf("partial terminal page: %v", starts)
			}
		})
	}
}

func TestTDXMinuteDeduplicatesAndFills(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(1601)
	rows[800] = rows[801]
	address, _ := newTDXTestHistory(t, in, rows)
	c := tdxTestDial(t, address)
	got, err := c.history(context.Background(), in, 8, 0, 1600)
	want := slices.Compact(slices.Clone(rows))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("deduplication returned %d bars, error %v, want %d", len(got), err, len(want))
	}
}

func TestTDXMinutePartialIsExhaustion(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(320)
	address, requests := newTDXTestHistory(t, in, rows)
	c := tdxTestDial(t, address)
	got, err := c.history(context.Background(), in, 8, rows[0].T-1, 1000)
	if err != nil || len(got) != 0 || !slices.Equal(requests(), []int{0}) {
		t.Fatalf("partial oldest page: %d bars, %v, requests %v", len(got), err, requests())
	}
}

func TestTDXMinuteErrorsAreNotExhaustion(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(800)
	for _, bad := range []string{"seek", "append", "empty-body", "bad-body"} {
		t.Run(bad, func(t *testing.T) {
			address := newTDXTestServer(t, func(packet []byte) []byte {
				start := binary.LittleEndian.Uint16(packet[24:26])
				if start == 0 && bad != "empty-body" && bad != "bad-body" {
					return tdxTestFrame(t, 0x052d, tdxTestBody(t, rows, false, 8), true)
				}
				if bad == "empty-body" {
					return tdxTestFrame(t, 0x052d, nil, false)
				}
				if bad == "bad-body" {
					return tdxTestFrame(t, 0x052d, []byte{1, 0}, false)
				}
				return nil
			})
			c := tdxTestDial(t, address)
			end := int64(0)
			if bad == "seek" {
				end = rows[0].T - 1
			}
			got, err := c.history(context.Background(), in, 8, end, 1000)
			if err == nil || len(got) != 0 {
				t.Fatalf("error became exhaustion: %d bars, %v", len(got), err)
			}
		})
	}
}

func TestTDXRequestOpcodeAndCompression(t *testing.T) {
	for _, opcode := range []uint16{0x052d, 0x000f} {
		for _, compressed := range []bool{false, true} {
			body := bytes.Repeat([]byte("stock-history"), 100)
			address := newTDXTestServer(t, func(packet []byte) []byte {
				return tdxTestFrame(t, opcode, body, compressed)
			})
			c := tdxTestDial(t, address)
			packet := make([]byte, 12)
			binary.LittleEndian.PutUint16(packet[6:8], 2)
			binary.LittleEndian.PutUint16(packet[8:10], 2)
			binary.LittleEndian.PutUint16(packet[10:12], opcode)
			got, err := c.request(context.Background(), packet)
			if err != nil || !bytes.Equal(got, body) {
				t.Fatalf("opcode %x compressed %v: length %d, error %v", opcode, compressed, len(got), err)
			}
		}
	}
}

func TestTDXBadFrames(t *testing.T) {
	for _, bad := range []string{"header", "body", "opcode", "zlib", "inflate-short", "inflate-long", "inflate-limit", "zlib-checksum", "zlib-trailing"} {
		t.Run(bad, func(t *testing.T) {
			address := newTDXTestServer(t, func(packet []byte) []byte {
				frame := tdxTestFrame(t, 0x052d, []byte{0, 0}, false)
				switch bad {
				case "header":
					return frame[:15]
				case "body":
					return frame[:17]
				case "opcode":
					binary.LittleEndian.PutUint16(frame[10:12], 0x000f)
				case "zlib":
					binary.LittleEndian.PutUint16(frame[14:16], 20)
				case "inflate-short", "inflate-long", "zlib-checksum", "zlib-trailing":
					frame = tdxTestFrame(t, 0x052d, bytes.Repeat([]byte{0}, 100), true)
					switch bad {
					case "inflate-short":
						binary.LittleEndian.PutUint16(frame[14:16], 101)
					case "inflate-long":
						binary.LittleEndian.PutUint16(frame[14:16], 99)
					case "zlib-checksum":
						frame[len(frame)-1] ^= 1
					case "zlib-trailing":
						frame = append(frame, 42)
						binary.LittleEndian.PutUint16(frame[12:14], uint16(len(frame)-16))
					}
				case "inflate-limit":
					frame = tdxTestFrame(t, 0x052d, bytes.Repeat([]byte{0}, 128*1024), true)
					binary.LittleEndian.PutUint16(frame[14:16], math.MaxUint16)
				}
				return frame
			})
			c := tdxTestDial(t, address)
			if got, err := c.bars(context.Background(), cnStock("SSE", "600795"), 8, 0, 800); err == nil || got != nil {
				t.Fatalf("accepted bad frame: %v, %v", got, err)
			}
		})
	}
}

func TestTDXCancellation(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "deadline"}[timeout], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if timeout {
				ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
			}
			defer cancel()
			release := make(chan struct{})
			address := newTDXTestServer(t, func(packet []byte) []byte {
				if !timeout {
					cancel()
				}
				<-release
				return nil
			})
			c := tdxTestDial(t, address)
			_, err := c.bars(ctx, cnStock("SSE", "600795"), 8, 0, 800)
			close(release)
			want := context.Canceled
			if timeout {
				want = context.DeadlineExceeded
			}
			if !errors.Is(err, want) {
				t.Fatalf("error %v, want %v", err, want)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dialTDX(ctx, "127.0.0.1:1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled dial: %v", err)
	}
}

func TestTDXPriceVarints(t *testing.T) {
	for _, v := range []int64{0, 1, -1, 63, -63, 64, -64, 8191, -8192, 1 << 40, -(1 << 40), math.MaxInt64, -math.MaxInt64} {
		body := tdxTestPrice(nil, v)
		got, pos, err := tdxPrice(body, 0)
		if got != v || pos != len(body) || err != nil {
			t.Fatalf("varint %d: %d, %d, %v", v, got, pos, err)
		}
		for n := 0; n < len(body); n++ {
			if _, _, err := tdxPrice(body[:n], 0); err == nil {
				t.Fatalf("accepted truncated varint %x", body[:n])
			}
		}
	}
	for _, b := range [][]byte{bytes.Repeat([]byte{0x80}, 20), bytes.Repeat([]byte{0xff}, 10), tdxTestPrice(nil, math.MinInt64)} {
		if _, _, err := tdxPrice(b, 0); err == nil {
			t.Fatalf("accepted overflowing varint %x", b)
		}
	}
	for _, tc := range [][2]int64{{math.MaxInt64, 1}, {math.MinInt64, -1}} {
		if _, err := tdxAddPrice(tc[0], tc[1]); err == nil {
			t.Fatal("accepted overflowing price sum")
		}
	}
}

func TestTDXParserBoundaries(t *testing.T) {
	in := cnStock("SSE", "600795")
	rows := tdxTestRows(2)
	for _, index := range []bool{false, true} {
		in.Index = index
		body := tdxTestBody(t, rows, index, 8)
		for n := 0; n < len(body); n++ {
			if _, err := tdxBars(body[:n], in, 8); err == nil {
				t.Fatalf("accepted %d/%d bytes, index %v", n, len(body), index)
			}
		}
		if _, err := tdxBars(append(body, 0), in, 8); err == nil {
			t.Fatal("accepted trailing byte")
		}
	}
	in.Index = false
	for _, bad := range []string{"month", "day", "leap", "minute", "negative-volume", "nan-volume", "infinite-volume", "negative-price", "high", "low", "ordering", "varint"} {
		t.Run(bad, func(t *testing.T) {
			changed := slices.Clone(rows)
			switch bad {
			case "negative-volume":
				changed[0].V = -1
			case "nan-volume":
				changed[0].V = math.NaN()
			case "infinite-volume":
				changed[0].V = math.Inf(1)
			case "negative-price":
				changed[0].O = -1
			case "high":
				changed[0].H = 5.20
			case "low":
				changed[0].L = 5.23
			case "ordering":
				changed[0], changed[1] = changed[1], changed[0]
			}
			body := tdxTestBody(t, changed, false, 8)
			switch bad {
			case "month":
				binary.LittleEndian.PutUint16(body[2:4], uint16((2026-2004)<<11|1301))
			case "day":
				binary.LittleEndian.PutUint16(body[2:4], uint16((2026-2004)<<11|431))
			case "leap":
				binary.LittleEndian.PutUint16(body[2:4], uint16((2026-2004)<<11|229))
			case "minute":
				binary.LittleEndian.PutUint16(body[4:6], 1440)
			case "varint":
				copy(body[6:], bytes.Repeat([]byte{0x80}, len(body)-6))
			}
			if _, err := tdxBars(body, in, 8); err == nil {
				t.Fatalf("accepted invalid %s", bad)
			}
		})
	}
	// A one-unit rounding difference in OHLC is within wire precision.
	rows[0].H = rows[0].O - 0.001
	if _, err := tdxBars(tdxTestBody(t, rows, false, 8), in, 8); err != nil {
		t.Fatalf("wire precision tolerance: %v", err)
	}
	for _, day := range []uint32{0, 20261301, 20260431, 20260229} {
		body := tdxTestBody(t, rows, false, 9)
		binary.LittleEndian.PutUint32(body[2:6], day)
		if _, err := tdxBars(body, in, 9); err == nil {
			t.Fatalf("accepted daily date %d", day)
		}
	}
}

func TestTDXAuctionOpening(t *testing.T) {
	in := cnStock("SSE", "600795")
	row := tdxTestRows(1)
	body := tdxTestBody(t, row, false, 8)
	binary.LittleEndian.PutUint16(body[4:6], 9*60+30)
	got, err := tdxBars(body, in, 8)
	if err != nil || len(got) != 1 || got[0].T != row[0].T {
		t.Fatalf("auction opening %+v, error %v", got, err)
	}
}

func TestTDXInvalidArguments(t *testing.T) {
	in := cnStock("SSE", "600795")
	c := &tdxConn{}
	for _, tc := range []struct {
		category     uint16
		start, count int
	}{{7, 0, 800}, {8, -1, 800}, {8, 65536, 800}, {8, 0, 0}, {8, 0, 801}} {
		if _, err := c.bars(context.Background(), in, tc.category, tc.start, tc.count); err == nil {
			t.Fatalf("accepted invalid argument %+v", tc)
		}
	}
	for _, bad := range []Instrument{cnStock("SSE", "60079"), cnStock("SSE", "60079x"), hkStock("00700")} {
		if _, err := c.bars(context.Background(), bad, 8, 0, 800); err == nil {
			t.Fatal("accepted invalid instrument")
		}
	}
	if got, err := c.history(context.Background(), in, 8, 0, 0); got != nil || err != nil {
		t.Fatalf("zero limit: %v, %v", got, err)
	}
	if _, err := c.history(context.Background(), in, 8, 0, -1); err == nil {
		t.Fatal("accepted negative limit")
	}
	if _, err := c.request(context.Background(), nil); err == nil {
		t.Fatal("accepted missing opcode")
	}
}
