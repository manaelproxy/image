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

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

// specDecoder transcribes the symbol decoder of Section 8.2 as the text
// states it, one bit at a time through read_bit() of Section 8.1, as a
// reference for symbolDecoder.
type specDecoder struct {
	data                                    []byte
	pos                                     int
	SymbolValue, SymbolRange, SymbolMaxBits int
	disableCDFUpdate                        bool
}

func (d *specDecoder) readBit() int {
	b := int(d.data[d.pos>>3]>>(7-d.pos&7)) & 1
	d.pos++
	return b
}

func (d *specDecoder) f(n int) int {
	x := 0
	for range n {
		x = 2*x + d.readBit()
	}
	return x
}

func (d *specDecoder) initSymbol(sz int) {
	numBits := min(sz*8, 15)
	buf := d.f(numBits)
	paddedBuf := buf << (15 - numBits)
	d.SymbolValue = ((1 << 15) - 1) ^ paddedBuf
	d.SymbolRange = 1 << 15
	d.SymbolMaxBits = 8*sz - 15
}

func (d *specDecoder) readSymbol(cdf []uint16) int {
	N := len(cdf) - 1
	cur := d.SymbolRange
	symbol := -1
	var prev int
	for {
		symbol++
		prev = cur
		f := (1 << 15) - int(cdf[symbol])
		cur = ((d.SymbolRange >> 8) * (f >> 6)) >> (7 - 6)
		cur += 4 * (N - symbol - 1)
		if d.SymbolValue >= cur { // } while ( SymbolValue < cur )
			break
		}
	}
	d.SymbolRange = prev - cur
	d.SymbolValue = d.SymbolValue - cur
	bits := 15 - floorLog2(uint32(d.SymbolRange))
	d.SymbolRange = d.SymbolRange << bits
	numBits := min(bits, max(0, d.SymbolMaxBits))
	newData := d.f(numBits)
	paddedData := newData << (bits - numBits)
	d.SymbolValue = paddedData ^ (((d.SymbolValue + 1) << bits) - 1)
	d.SymbolMaxBits = d.SymbolMaxBits - bits
	if !d.disableCDFUpdate {
		rate := 3 + min(floorLog2(uint32(N)), 2)
		if cdf[N] > 15 {
			rate++
		}
		if cdf[N] > 31 {
			rate++
		}
		tmp := 0
		for i := 0; i < N-1; i++ {
			if i == symbol {
				tmp = 1 << 15
			}
			if tmp < int(cdf[i]) {
				cdf[i] -= uint16((int(cdf[i]) - tmp) >> rate)
			} else {
				cdf[i] += uint16((tmp - int(cdf[i])) >> rate)
			}
		}
		if cdf[N] < 32 {
			cdf[N]++
		}
	}
	return symbol
}

// randomCDF returns a CDF of n values, each above zero probability's
// floor of 1 as adaptation keeps them, with a random count.
func randomCDF(rnd *rand.Rand, n int) []uint16 {
	cdf := make([]uint16, n+1)
	for i := range n - 1 {
		cdf[i] = uint16(1 + rnd.IntN(32767))
	}
	slices.Sort(cdf[:n-1])
	cdf[n-1] = 1 << 15
	cdf[n] = uint16(rnd.IntN(33))
	return cdf
}

// TestSymbolDecoderSpec decodes random data with random CDFs and checks
// every symbol and the decoder state against specDecoder.
func TestSymbolDecoderSpec(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for iter := range 2000 {
		data := make([]byte, 1+rnd.IntN(40))
		for i := range data {
			data[i] = byte(rnd.Uint32())
		}
		disable := iter%5 == 0
		var d symbolDecoder
		d.init(data, disable)
		// The reference reads up to 15 bits past the end as zeros, from
		// a copy of the data padded for it.
		ref := &specDecoder{data: append(slices.Clone(data), 0, 0, 0), disableCDFUpdate: disable}
		ref.initSymbol(len(data))
		cdfs := make([][]uint16, 4)
		for i := range cdfs {
			cdfs[i] = randomCDF(rnd, 2+rnd.IntN(15))
		}
		refCDFs := make([][]uint16, len(cdfs))
		for i := range cdfs {
			refCDFs[i] = slices.Clone(cdfs[i])
		}
		for k := range 8*len(data) + 40 {
			i := rnd.IntN(len(cdfs))
			got, want := d.readSymbol(cdfs[i]), ref.readSymbol(refCDFs[i])
			if got != want || int(d.val) != ref.SymbolValue || int(d.rng) != ref.SymbolRange || d.maxBits != ref.SymbolMaxBits {
				t.Fatalf("iteration %d, symbol %d: got %d (value %d, range %d, max bits %d), want %d (%d, %d, %d)",
					iter, k, got, d.val, d.rng, d.maxBits, want, ref.SymbolValue, ref.SymbolRange, ref.SymbolMaxBits)
			}
			if !slices.Equal(cdfs[i], refCDFs[i]) {
				t.Fatalf("iteration %d, symbol %d: CDF %v, want %v", iter, k, cdfs[i], refCDFs[i])
			}
		}
	}
}

// TestUpdateCDF checks the adaptation of Section 8.2.6 on values worked
// out by hand.
func TestUpdateCDF(t *testing.T) {
	// N = 4, count 0: rate = 3 + Min(FloorLog2(4), 2) = 5.
	cdf := []uint16{8192, 16384, 24576, 32768, 0}
	updateCDF(cdf, 1)
	if want := []uint16{8192 - 8192>>5, 16384 + 16384>>5, 24576 + 8192>>5, 32768, 1}; !slices.Equal(cdf, want) {
		t.Errorf("after symbol 1: %v, want %v", cdf, want)
	}
	// N = 2, count 20: rate = 3 + 1 + 1 = 5; the count stops at 32.
	cdf = []uint16{16384, 32768, 20}
	updateCDF(cdf, 0)
	if want := []uint16{16384 + 16384>>5, 32768, 21}; !slices.Equal(cdf, want) {
		t.Errorf("after symbol 0: %v, want %v", cdf, want)
	}
	cdf = []uint16{16384, 32768, 32}
	updateCDF(cdf, 1)
	if want := []uint16{16384 - 16384>>6, 32768, 32}; !slices.Equal(cdf, want) {
		t.Errorf("after symbol 1 at count 32: %v, want %v", cdf, want)
	}
}

// symbolOp is one call to the symbol encoder and decoder in
// TestSymbolRoundTrip.
type symbolOp struct {
	kind  int // 0 symbol, 1 bool, 2 literal, 3 NS(n)
	cdf   int
	n     uint32
	value uint32
}

func randomOps(rnd *rand.Rand, count int, cdfs [][]uint16) []symbolOp {
	ops := make([]symbolOp, count)
	for i := range ops {
		op := symbolOp{kind: rnd.IntN(4)}
		switch op.kind {
		case 0:
			op.cdf = rnd.IntN(len(cdfs))
			n := len(cdfs[op.cdf]) - 1
			// Favour the likely symbols, as real data does.
			op.value = uint32(rnd.IntN(n))
			if rnd.IntN(2) == 0 {
				op.value = 0
			}
		case 1:
			op.value = rnd.Uint32N(2)
		case 2:
			op.n = rnd.Uint32N(33)
			op.value = rnd.Uint32() & uint32(1<<op.n-1)
		case 3:
			op.n = 1 + rnd.Uint32N(1000)
			op.value = rnd.Uint32N(op.n)
		}
		ops[i] = op
	}
	return ops
}

func encodeOps(e *symbolEncoder, ops []symbolOp, cdfs [][]uint16) []byte {
	for _, op := range ops {
		switch op.kind {
		case 0:
			e.writeSymbol(int(op.value), cdfs[op.cdf])
		case 1:
			e.writeBool(op.value == 1)
		case 2:
			e.writeLiteral(int(op.n), op.value)
		case 3:
			e.writeNS(op.n, op.value)
		}
	}
	return e.finish()
}

// decodeOps decodes ops from data and reports the first that decodes
// to another value, or -1.
func decodeOps(d *symbolDecoder, ops []symbolOp, cdfs [][]uint16) int {
	for i, op := range ops {
		var got uint32
		switch op.kind {
		case 0:
			got = uint32(d.readSymbol(cdfs[op.cdf]))
		case 1:
			if d.readBool() {
				got = 1
			}
		case 2:
			got = d.readLiteral(int(op.n))
		case 3:
			got = d.readNS(op.n)
		}
		if got != op.value {
			return i
		}
	}
	return -1
}

func cloneCDFs(cdfs [][]uint16) [][]uint16 {
	c := make([][]uint16, len(cdfs))
	for i := range cdfs {
		c[i] = slices.Clone(cdfs[i])
	}
	return c
}

// TestSymbolRoundTrip encodes random symbols, bools, literals and NS(n)
// values, and checks that the decoder of Section 8.2 returns them, with
// the CDFs adapted alike, and that exit_symbol() accepts the padding.
func TestSymbolRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	var e symbolEncoder
	for iter := range 3000 {
		cdfs := make([][]uint16, 1+rnd.IntN(6))
		for i := range cdfs {
			cdfs[i] = randomCDF(rnd, 2+rnd.IntN(15))
		}
		count := rnd.IntN(300)
		if iter%100 == 0 {
			count = 20000
		}
		ops := randomOps(rnd, count, cdfs)
		disable := iter%7 == 0
		encCDFs, decCDFs := cloneCDFs(cdfs), cloneCDFs(cdfs)
		e.init(disable)
		data := encodeOps(&e, ops, encCDFs)
		var d symbolDecoder
		d.init(data, disable)
		if i := decodeOps(&d, ops, decCDFs); i >= 0 {
			t.Fatalf("iteration %d: op %d of %d (%+v) decoded wrongly from % x", iter, i, len(ops), ops[i], data)
		}
		for i := range encCDFs {
			if !slices.Equal(encCDFs[i], decCDFs[i]) {
				t.Fatalf("iteration %d: encoder CDF %v, decoder %v", iter, encCDFs[i], decCDFs[i])
			}
			if disable && !slices.Equal(encCDFs[i], cdfs[i]) {
				t.Fatalf("iteration %d: CDF adapted with disable_cdf_update", iter)
			}
		}
		if err := d.exit(); err != nil {
			t.Fatalf("iteration %d: exit_symbol: %v for % x", iter, err, data)
		}
	}
}

// TestSymbolEncoderCarry codes symbols whose intervals keep the lower
// end just below a carry, so that a carry ripples through bytes of
// 0xff in the encoder.
func TestSymbolEncoderCarry(t *testing.T) {
	// A symbol of CDF {1, 32768} near the top of each interval leaves
	// a lower end that grows in long runs of ones.
	cdf := []uint16{1, 32768, 0}
	for _, run := range []int{1, 7, 8, 9, 100, 5000} {
		var e symbolEncoder
		e.init(true)
		ops := make([]symbolOp, 0, run+2)
		for range run {
			ops = append(ops, symbolOp{kind: 0, value: 0})
		}
		ops = append(ops, symbolOp{kind: 0, value: 1}, symbolOp{kind: 0, value: 0})
		data := encodeOps(&e, ops, [][]uint16{slices.Clone(cdf)})
		var d symbolDecoder
		d.init(data, true)
		if i := decodeOps(&d, ops, [][]uint16{slices.Clone(cdf)}); i >= 0 {
			t.Fatalf("run %d: op %d decoded wrongly", run, i)
		}
		if err := d.exit(); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}
}

// TestSymbolEncoderEmpty checks the shortest tile, which codes no
// symbol: one byte holding the trailing one.
func TestSymbolEncoderEmpty(t *testing.T) {
	var e symbolEncoder
	e.init(false)
	data := e.finish()
	if !bytes.Equal(data, []byte{0x80}) {
		t.Fatalf("empty tile % x, want 80", data)
	}
	var d symbolDecoder
	d.init(data, false)
	if err := d.exit(); err != nil {
		t.Fatal(err)
	}
}

// TestSymbolDecoderExit checks the requirements that exit_symbol(),
// Section 8.2.4, sets on the padding at the end of a tile.
func TestSymbolDecoderExit(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"one byte", []byte{0x80}, true},
		{"two bytes", []byte{0x80, 0x00}, true},
		{"zero padding bits only", []byte{0x00, 0x00}, false},
		{"one after the trailing bit", []byte{0x80, 0x01}, false},
		{"padding byte", []byte{0x80, 0x00, 0x00, 0x00}, true},
		{"nonzero padding byte", []byte{0x80, 0x00, 0x00, 0x10}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var d symbolDecoder
			d.init(c.data, false)
			if err := d.exit(); (err == nil) != c.ok {
				t.Fatalf("exit_symbol() = %v", err)
			}
		})
	}
	// A decoder that has used more than 14 bits of padding fails,
	// whatever the bits.
	for _, data := range [][]byte{{0x80}, {0x01}, {0xff, 0xff}} {
		var d symbolDecoder
		d.init(data, false)
		for d.maxBits >= -14 {
			d.readBool()
		}
		if err := d.exit(); err == nil {
			t.Errorf("exit_symbol() accepted SymbolMaxBits %d for % x", d.maxBits, data)
		}
	}
	// An encoded tile passes, however few bits its symbols take.
	var e symbolEncoder
	e.init(false)
	for range 7 {
		e.writeBool(true)
	}
	data := e.finish()
	var d symbolDecoder
	d.init(data, false)
	for i := range 7 {
		if !d.readBool() {
			t.Fatalf("bool %d decoded false", i)
		}
	}
	if err := d.exit(); err != nil {
		t.Fatalf("exit_symbol() = %v at SymbolMaxBits %d", err, d.maxBits)
	}
}

// TestSymbolDecoderShortData decodes past the end of tiles of 1 to 3
// bytes, which pads with zeros, and checks that it neither panics nor
// reads out of bounds.
func TestSymbolDecoderShortData(t *testing.T) {
	cdf := []uint16{4096, 8192, 30000, 32768, 0}
	for n := 1; n <= 3; n++ {
		for b := range 256 {
			data := bytes.Repeat([]byte{byte(b)}, n)
			var d symbolDecoder
			d.init(data, false)
			for range 64 {
				d.readSymbol(cdf)
				d.readLiteral(3)
			}
			if d.r.overrun {
				t.Fatalf("read past %d bytes", n)
			}
			if err := d.exit(); err == nil {
				t.Fatalf("exit_symbol() accepted %d symbols from %d bytes", 128, n)
			}
		}
	}
}
