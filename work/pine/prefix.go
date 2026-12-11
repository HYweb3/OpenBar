package pine

import (
	"bytes"
	"unique"
	"unsafe"

	"candle/market"
)

// Bars can be corrected in place. Share immutable chunks between machines
// on the same chart. Keep newly closed bars locally until a chunk is full.
type barPrefix struct {
	chunks []unique.Handle[string]
	tail   []byte
}

// Bar contains only int64 and float64 fields. Compare their bits so signed
// zero and NaN payload changes also invalidate a cached execution.
func barBytes(b []market.Bar) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), len(b)*int(unsafe.Sizeof(market.Bar{})))
}

func (p *barPrefix) matches(b []market.Bar) bool {
	data := barBytes(b)
	for _, h := range p.chunks {
		chunk := h.Value()
		if chunk != string(data[:len(chunk)]) {
			return false
		}
		data = data[len(chunk):]
	}
	return bytes.Equal(p.tail, data)
}

func (p *barPrefix) remember(b []market.Bar, from int) {
	const chunkBytes = 512 * int(unsafe.Sizeof(market.Bar{}))
	if from == 0 {
		clear(p.chunks)
		p.chunks = p.chunks[:0]
		p.tail = p.tail[:0]
		data := barBytes(b)
		for len(data) > 0 {
			n := min(chunkBytes, len(data))
			p.chunks = append(p.chunks, unique.Make(string(data[:n])))
			data = data[n:]
		}
		return
	}
	for data := barBytes(b[from:]); len(data) > 0; {
		n := min(chunkBytes-len(p.tail), len(data))
		p.tail = append(p.tail, data[:n]...)
		data = data[n:]
		if len(p.tail) == chunkBytes {
			p.chunks = append(p.chunks, unique.Make(string(p.tail)))
			p.tail = p.tail[:0]
		}
	}
}
