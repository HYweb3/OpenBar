package market

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strconv"
)

const tdxQuoteBatch = 80

func tdxMarket(in Instrument) (byte, error) {
	if !digits(in.Code, 6) {
		return 0, fmt.Errorf("tdx invalid code %q", in.Code)
	}
	switch in.Ticker {
	case "1." + in.Code:
		return 1, nil
	case "0." + in.Code:
		return 0, nil
	}
	return 0, fmt.Errorf("tdx unsupported instrument %q", in.ID)
}

// tdxQuoteDivisor uses the quote channel's units, not bars' units or Tick.
// Reference: One-sixth/tdxpy at 79fb014250be4b31fa45a07ec155a16db7779239,
// tdxpy/helper.py get_security_type and constants.py SECURITY_COEFFICIENT.
// https://github.com/One-sixth/tdxpy/tree/79fb014250be4b31fa45a07ec155a16db7779239/tdxpy
func tdxQuoteDivisor(market byte, code string) (float64, error) {
	if !digits(code, 6) {
		return 0, fmt.Errorf("tdx invalid quote code %q", code)
	}
	switch market {
	case 1:
		switch code[:3] {
		case "110", "111", "113", "118": // Shanghai convertible bonds.
			return 10000, nil
		case "000": // Shanghai indices, including ones outside the built-in list.
			return 100, nil
		}
		switch code[:2] {
		case "50", "51", "52", "53", "55", "56", "58", "90": // Funds and B shares.
			return 1000, nil
		case "60", "68": // Main board and STAR A shares.
			return 100, nil
		}
	case 0:
		switch code[:3] {
		case "123", "127", "128": // Shenzhen convertible bonds.
			return 10000, nil
		case "399": // Shenzhen indices.
			return 100, nil
		}
		switch code[:2] {
		case "15", "16", "18": // ETFs, LOFs and REITs.
			return 1000, nil
		case "00", "20", "30": // Main board, B shares and ChiNext.
			return 100, nil
		}
	}
	return 0, fmt.Errorf("tdx unsupported quote units for %d.%s", market, code)
}

func (c *tdxConn) quotes(ctx context.Context, ins []Instrument) ([]Ticker, error) {
	if len(ins) == 0 || len(ins) > tdxQuoteBatch {
		return nil, fmt.Errorf("tdx invalid quote count %d", len(ins))
	}
	packet := make([]byte, 22, 22+7*len(ins))
	binary.LittleEndian.PutUint16(packet[0:2], 0x010c)
	binary.LittleEndian.PutUint32(packet[2:6], 0x02006320)
	binary.LittleEndian.PutUint16(packet[6:8], uint16(12+7*len(ins)))
	binary.LittleEndian.PutUint16(packet[8:10], uint16(12+7*len(ins)))
	binary.LittleEndian.PutUint32(packet[10:14], 0x0005053e)
	binary.LittleEndian.PutUint16(packet[20:22], uint16(len(ins)))
	bySecid := make(map[string]Instrument, len(ins))
	for _, in := range ins {
		market, err := tdxMarket(in)
		if err != nil {
			return nil, err
		}
		if _, err := tdxQuoteDivisor(market, in.Code); err != nil {
			return nil, err
		}
		packet = append(packet, market)
		packet = append(packet, in.Code...)
		bySecid[in.Ticker] = in
	}
	body, err := c.request(ctx, packet)
	if err != nil {
		return nil, err
	}
	return tdxQuoteBody(body, bySecid)
}

// Quote units depend on the security type. The previous close is
// a signed difference from the current price, not the session's open.
// A code TDX does not list, as a bond since redeemed, comes back as another
// market's record: one not asked for, or asked for again, is read past, and
// the code asked for goes unpriced.
func tdxQuoteBody(body []byte, bySecid map[string]Instrument) ([]Ticker, error) {
	if len(body) < 4 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.LittleEndian.Uint16(body[2:4]))
	if count > len(bySecid) {
		return nil, fmt.Errorf("tdx quote count %d exceeds request %d", count, len(bySecid))
	}
	var out []Ticker
	seen := make(map[string]bool, count)
	pos := 4
	for i := 0; i < count; i++ {
		if len(body)-pos < 9 {
			return nil, io.ErrUnexpectedEOF
		}
		secid := strconv.Itoa(int(body[pos])) + "." + string(body[pos+1:pos+7])
		in, asked := bySecid[secid]
		asked = asked && !seen[secid]
		divisor := 0.0
		if asked {
			var err error
			if divisor, err = tdxQuoteDivisor(body[pos], string(body[pos+1:pos+7])); err != nil {
				return nil, err
			}
			seen[secid] = true
		}
		pos += 9
		var prices [9]int64
		for k := range prices {
			v, next, err := tdxPrice(body, pos)
			if err != nil {
				return nil, fmt.Errorf("tdx quote %s: %w", secid, err)
			}
			prices[k], pos = v, next
		}
		if len(body)-pos < 4 {
			return nil, io.ErrUnexpectedEOF
		}
		pos += 4                  // Turnover, encoded as a float.
		for k := 0; k < 24; k++ { // Volumes, reserved fields and five bid/ask levels.
			_, next, err := tdxPrice(body, pos)
			if err != nil {
				return nil, fmt.Errorf("tdx quote %s: %w", secid, err)
			}
			pos = next
		}
		if len(body)-pos < 2 {
			return nil, io.ErrUnexpectedEOF
		}
		pos += 2
		for k := 0; k < 4; k++ {
			_, next, err := tdxPrice(body, pos)
			if err != nil {
				return nil, fmt.Errorf("tdx quote %s: %w", secid, err)
			}
			pos = next
		}
		if len(body)-pos < 4 {
			return nil, io.ErrUnexpectedEOF
		}
		pos += 4 // Change speed and activity counter.
		if !asked {
			continue
		}
		previous, err := tdxAddPrice(prices[0], prices[1])
		if err != nil || prices[0] < 0 || previous < 0 {
			return nil, fmt.Errorf("tdx quote %s: invalid price", secid)
		}
		if prices[0] > 0 {
			q := Ticker{Symbol: in.ID, Last: float64(prices[0]) / divisor, Open: float64(previous) / divisor}
			if previous == 0 {
				q.Open = q.Last
			}
			out = append(out, q)
		}
	}
	if pos != len(body) {
		return nil, fmt.Errorf("tdx quotes trailing bytes: %d", len(body)-pos)
	}
	return out, nil
}

// tdxQuotes leaves out the markets whose quote units it does not know, with
// no price for them rather than a guessed one, so one of them in a watchlist
// does not cost the others theirs.
func (e Eastmoney) tdxQuotes(ctx context.Context, ids []string) ([]Ticker, error) {
	var ins []Instrument
	for _, id := range ids {
		if !IsAShare(id) || slices.ContainsFunc(ins, func(in Instrument) bool { return in.ID == id }) {
			continue
		}
		in, _ := InstrumentOf(id)
		market, err := tdxMarket(in)
		if err == nil {
			_, err = tdxQuoteDivisor(market, in.Code)
		}
		if err != nil {
			continue
		}
		ins = append(ins, in)
	}
	if len(ins) == 0 {
		return nil, ctx.Err()
	}
	servers := tdxHistoryServers
	if e.TDX != "" {
		servers = []string{e.TDX}
	}
	var last error
	for _, address := range servers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, err := dialTDX(ctx, address)
		if err != nil {
			last = err
			continue
		}
		var out []Ticker
		for chunk := range slices.Chunk(ins, tdxQuoteBatch) {
			var got []Ticker
			got, err = c.quotes(ctx, chunk)
			if err != nil {
				break
			}
			out = append(out, got...)
		}
		c.Close()
		if err == nil {
			return out, nil
		}
		last = err
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	return nil, last
}
