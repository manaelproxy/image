// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package av1

// Constants of the symbol decoder, Section 3.
const (
	ecProbShift = 6 // EC_PROB_SHIFT
	ecMinProb   = 4 // EC_MIN_PROB
)

// A CDF is the cumulative distribution of a symbol with N values, as
// Section 8.2.6 takes it: N+1 entries, cdf[i] being 32768 times the
// probability that the symbol is at most i, so that cdf[N-1] is 32768,
// and cdf[N] counting the symbols decoded with it, up to 32, which sets
// the rate at which it adapts. The decoder and the encoder adapt a CDF
// in place unless disable_cdf_update is set; a caller copies the default
// CDFs it starts each tile from.

// updateCDF adapts cdf to the symbol just coded, as the end of Section
// 8.2.6 specifies.
func updateCDF(cdf []uint16, symbol int) {
	n := len(cdf) - 1
	rate := 3 + min(floorLog2(uint32(n)), 2)
	if cdf[n] > 15 {
		rate++
	}
	if cdf[n] > 31 {
		rate++
	}
	var tmp uint16
	for i := range n - 1 {
		if i == symbol {
			tmp = 1 << 15
		}
		if tmp < cdf[i] {
			cdf[i] -= (cdf[i] - tmp) >> rate
		} else {
			cdf[i] += (tmp - cdf[i]) >> rate
		}
	}
	if cdf[n] < 32 {
		cdf[n]++
	}
}

// symbolBound returns cur of Section 8.2.6 for symbol: the lower end,
// in the units of SymbolValue, of the interval of the values from
// symbol + 1 up, for a symbol of the n values whose CDF is cdf at
// SymbolRange rng.
func symbolBound(rng uint32, cdf []uint16, n, symbol int) uint32 {
	f := uint32(1<<15 - cdf[symbol])
	return (rng>>8)*(f>>ecProbShift)>>(7-ecProbShift) + ecMinProb*uint32(n-symbol-1)
}

// boolCDF is the CDF that read_bool() uses, Section 8.2.3. It does not
// adapt.
var boolCDF = [3]uint16{1 << 14, 1 << 15, 0}

// symbolDecoder is the symbol decoder of Section 8.2, reading the data of
// one tile.
//
// It reads only the bits that SymbolMaxBits says are left, and pads with
// zeros as Section 8.2.2 describes, so it never reads past the end of
// the data, whatever the data holds. Whether a tile read too far is
// checked once, by exit.
type symbolDecoder struct {
	r       bitReader
	rng     uint32 // SymbolRange
	val     uint32 // SymbolValue, below rng.
	maxBits int    // SymbolMaxBits
	// disableUpdate is disable_cdf_update, with which CDFs do not adapt.
	disableUpdate bool
}

// init is init_symbol( sz ) of Section 8.2.2 over data, which holds sz
// bytes and must hold at least one.
func (d *symbolDecoder) init(data []byte, disableCDFUpdate bool) {
	*d = symbolDecoder{r: bitReader{data: data}, disableUpdate: disableCDFUpdate}
	numBits := min(len(data)*8, 15)
	buf := d.r.f(numBits)
	paddedBuf := buf << (15 - numBits)
	d.val = (1<<15 - 1) ^ paddedBuf
	d.rng = 1 << 15
	d.maxBits = 8*len(data) - 15
}

// readSymbol is read_symbol( cdf ) of Section 8.2.6.
func (d *symbolDecoder) readSymbol(cdf []uint16) int {
	n := len(cdf) - 1
	cur := d.rng
	var prev uint32
	symbol := -1
	for {
		symbol++
		prev = cur
		cur = symbolBound(d.rng, cdf, n, symbol)
		// cur is 0 for the last symbol, since cdf[n-1] is 32768.
		if d.val >= cur || symbol == n-1 {
			break
		}
	}
	d.rng = prev - cur
	d.val -= cur
	d.renormalize()
	if !d.disableUpdate {
		updateCDF(cdf, symbol)
	}
	return symbol
}

// renormalize carries out the ordered steps of Section 8.2.6 that bring
// SymbolRange back to 16 bits.
func (d *symbolDecoder) renormalize() {
	bits := 15 - floorLog2(d.rng)
	d.rng <<= bits
	numBits := min(bits, max(0, d.maxBits))
	newData := d.r.f(numBits)
	paddedData := newData << (bits - numBits)
	d.val = paddedData ^ ((d.val+1)<<bits - 1)
	d.maxBits -= bits
}

// readBool is read_bool() of Section 8.2.3.
func (d *symbolDecoder) readBool() bool {
	cdf := boolCDF
	update := d.disableUpdate
	d.disableUpdate = true
	b := d.readSymbol(cdf[:]) == 1
	d.disableUpdate = update
	return b
}

// readLiteral is read_literal( n ) of Section 8.2.5, L(n) of Section
// 4.10.8, for n <= 32.
func (d *symbolDecoder) readLiteral(n int) uint32 {
	var x uint32
	for range n {
		x <<= 1
		if d.readBool() {
			x |= 1
		}
	}
	return x
}

// readNS is NS(n) of Section 4.10.10, for n >= 1.
func (d *symbolDecoder) readNS(n uint32) uint32 {
	w := floorLog2(n) + 1
	m := uint32(1)<<w - n
	v := d.readLiteral(w - 1)
	if v < m {
		return v
	}
	return v<<1 - m + d.readLiteral(1)
}

// exit is exit_symbol() of Section 8.2.4. It returns a FormatError if
// the tile broke one of the requirements that section sets: that the
// decoder read at most 14 bits of padding, and that the bits it did not
// read are a one followed by zeros. The saving of the CDFs for
// context_update_tile_id is left to the caller.
func (d *symbolDecoder) exit() error {
	if d.maxBits < -14 {
		return FormatError("tile shorter than its symbols")
	}
	// paddingEndPosition is the end of the data; trailingBitPosition is
	// where the bits that were read ahead of the decoding start.
	trailingBitPosition := d.r.pos - min(15, d.maxBits+15)
	r := bitReader{data: d.r.data, pos: trailingBitPosition}
	if !r.trailingBits() {
		return FormatError("invalid padding at the end of a tile")
	}
	return nil
}

// symbolEncoder writes what symbolDecoder reads: it is an arithmetic
// encoder whose output, given to init_symbol(), makes the decoding
// process of Section 8.2 return the symbols that were encoded.
//
// The encoder narrows an interval in the units of SymbolValue as the
// decoder does, with the same symbolBound, and keeps its lower end, low,
// as a number of 15 + n bits, where n is the number of bits the decoder
// has shifted in: the decoder's SymbolValue is the bits of the coded
// data, inverted, less the lower end. The bits of low that no later
// symbol can change, except by a carry, are moved to buf.
type symbolEncoder struct {
	buf []byte // The settled high bits of low, before inversion.
	low uint64 // The low bits of the lower end, below 1 << lowBits.
	// lowBits is the number of bits of the lower end in low, at least
	// 16 so that a symbol only changes buf by a carry.
	lowBits int
	rng     uint32 // SymbolRange
	// disableUpdate is disable_cdf_update, with which CDFs do not adapt.
	disableUpdate bool
}

// init starts the encoding of a tile. It keeps the memory of buf.
func (e *symbolEncoder) init(disableCDFUpdate bool) {
	*e = symbolEncoder{buf: e.buf[:0], lowBits: 15, rng: 1 << 15, disableUpdate: disableCDFUpdate}
}

// writeSymbol encodes symbol with cdf, which it adapts as readSymbol
// does.
func (e *symbolEncoder) writeSymbol(symbol int, cdf []uint16) {
	n := len(cdf) - 1
	prev := e.rng
	if symbol > 0 {
		prev = symbolBound(e.rng, cdf, n, symbol-1)
	}
	cur := symbolBound(e.rng, cdf, n, symbol)
	e.low += uint64(cur)
	e.rng = prev - cur
	if e.low>>e.lowBits != 0 {
		e.carry()
		e.low &= 1<<e.lowBits - 1
	}
	bits := 15 - floorLog2(e.rng)
	e.rng <<= bits
	e.low <<= bits
	e.lowBits += bits
	for e.lowBits >= 24 {
		e.lowBits -= 8
		e.buf = append(e.buf, byte(e.low>>e.lowBits))
		e.low &= 1<<e.lowBits - 1
	}
	if !e.disableUpdate {
		updateCDF(cdf, symbol)
	}
}

// carry adds one to the number in buf.
func (e *symbolEncoder) carry() {
	for i := len(e.buf) - 1; i >= 0; i-- {
		e.buf[i]++
		if e.buf[i] != 0 {
			return
		}
	}
}

// writeBool encodes b as read_bool() reads it.
func (e *symbolEncoder) writeBool(b bool) {
	cdf := boolCDF
	update := e.disableUpdate
	e.disableUpdate = true
	if b {
		e.writeSymbol(1, cdf[:])
	} else {
		e.writeSymbol(0, cdf[:])
	}
	e.disableUpdate = update
}

// writeLiteral encodes the low n bits of x as read_literal( n ) reads
// them.
func (e *symbolEncoder) writeLiteral(n int, x uint32) {
	for i := n - 1; i >= 0; i-- {
		e.writeBool(x>>i&1 != 0)
	}
}

// writeNS encodes v as NS(n), for v < n.
func (e *symbolEncoder) writeNS(n, v uint32) {
	w := floorLog2(n) + 1
	m := uint32(1)<<w - n
	if v < m {
		e.writeLiteral(w-1, v)
		return
	}
	v += m
	e.writeLiteral(w-1, v>>1)
	e.writeLiteral(1, v&1)
}

// finish ends the tile and returns its data, which aliases the memory
// of the encoder until the next init.
//
// The coded value must lie in the final interval and be followed by the
// padding that exit_symbol() requires: a one at trailingBitPosition,
// which is bit n of the data, then zeros. Inverted, that is an n-bit
// prefix P, then a zero, then ones, including the zeros that the decoder
// pads with; the decoder reads it as (P << 15) + (1 << 14) - 1 in the
// units of low, never carrying the ones that follow into it. The
// smallest P for which that is at least low is (low + (1 << 14)) >> 15,
// and the value is then below low + (1 << 15), so within the interval,
// whose width is at least 1 << 15. It is coded in n + 1 bits rounded up
// to whole bytes.
func (e *symbolEncoder) finish() []byte {
	v := e.low + 1<<14
	if v>>e.lowBits != 0 {
		e.carry()
		v &= 1<<e.lowBits - 1
	}
	// v>>15 is the low part of P, with lowBits - 15 bits; append the zero
	// and pad with ones to a whole number of bytes.
	m := e.lowBits - 14
	pad := (8 - m%8) % 8
	t := (v>>15)<<1<<pad | (1<<pad - 1)
	for m += pad; m > 0; m -= 8 {
		e.buf = append(e.buf, byte(t>>(m-8)))
	}
	for i := range e.buf {
		e.buf[i] = ^e.buf[i]
	}
	return e.buf
}
