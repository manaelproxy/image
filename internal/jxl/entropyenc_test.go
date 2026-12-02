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

package jxl

import (
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"
)

// decodeSymbols reads a stream of numContexts contexts from data with the
// decoder, n symbols in the contexts of syms, and checks its final state.
func decodeSymbols(t *testing.T, data []byte, numContexts int, syms []entropySymbol, multiplier uint32) []uint32 {
	t.Helper()
	r := newBitReader(data)
	code := readEntropyCode(r, numContexts, false)
	if code == nil {
		t.Fatalf("entropy code: %v", r.err)
	}
	d := newSymbolDecoder(r, code, multiplier)
	out := make([]uint32, len(syms))
	for i, s := range syms {
		out[i] = d.readUint(r, int(s.ctx))
	}
	d.checkFinalState(r)
	if r.err != nil {
		t.Fatalf("symbols: %v", r.err)
	}
	if left := uint64(len(data))*8 - r.pos; left >= 8 {
		t.Errorf("%d bits left after the stream", left)
	}
	return out
}

// roundTrip writes syms and checks that the decoder reads them back, and
// returns the size of the stream in bits.
func roundTrip(t *testing.T, numContexts int, syms []entropySymbol, opts entropyOptions) uint64 {
	t.Helper()
	var w bitWriter
	if err := writeEntropyStream(&w, numContexts, syms, opts); err != nil {
		t.Fatal(err)
	}
	// The encoder compares streams by the sizes it counts without
	// writing them, which must be what it writes.
	if n := planEntropyStream(numContexts, syms, opts).n; n != w.n {
		t.Errorf("stream counted as %d bits, written in %d", n, w.n)
	}
	got := decodeSymbols(t, w.b, numContexts, syms, opts.distanceMultiplier)
	for i, s := range syms {
		if got[i] != s.value {
			t.Fatalf("symbol %d: %d, want %d", i, got[i], s.value)
		}
	}
	return w.n
}

func TestEntropyEncodeRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	geometric := func(scale float64) uint32 { return uint32(rng.ExpFloat64() * scale) }
	tests := []struct {
		name        string
		numContexts int
		syms        func() []entropySymbol
		opts        entropyOptions
	}{
		{"empty", 1, func() []entropySymbol { return nil }, entropyOptions{}},
		{"empty with LZ77", 3, func() []entropySymbol { return nil }, entropyOptions{lz77: true}},
		{"one symbol", 1, func() []entropySymbol { return []entropySymbol{{0, 7}} }, entropyOptions{}},
		{"one large symbol", 2, func() []entropySymbol { return []entropySymbol{{1, 1<<32 - 1}} }, entropyOptions{}},
		{"two tokens", 1, func() []entropySymbol {
			s := make([]entropySymbol, 100)
			for i := range s {
				s[i].value = uint32(i % 7 / 6 * 3)
			}
			return s
		}, entropyOptions{}},
		{"bytes", 41, func() []entropySymbol {
			s := make([]entropySymbol, 3000)
			for i := range s {
				s[i] = entropySymbol{uint32(i % 41), uint32(rng.IntN(256))}
			}
			return s
		}, entropyOptions{lz77: true}},
		{"skewed by context", 8, func() []entropySymbol {
			s := make([]entropySymbol, 5000)
			for i := range s {
				ctx := uint32(rng.IntN(8))
				s[i] = entropySymbol{ctx, geometric(float64(uint32(1) << (2 * ctx)))}
			}
			return s
		}, entropyOptions{}},
		{"large values", 3, func() []entropySymbol {
			s := make([]entropySymbol, 2000)
			for i := range s {
				s[i] = entropySymbol{uint32(i % 3), rng.Uint32() >> rng.IntN(32)}
			}
			return s
		}, entropyOptions{lz77: true}},
		{"runs", 4, func() []entropySymbol {
			var s []entropySymbol
			for i := range 200 {
				v := uint32(rng.IntN(20))
				for range rng.IntN(40) + 1 {
					s = append(s, entropySymbol{uint32(i % 4), v})
				}
			}
			return s
		}, entropyOptions{lz77: true}},
		{"repeated block", 2, func() []entropySymbol {
			block := make([]entropySymbol, 500)
			for i := range block {
				block[i] = entropySymbol{uint32(i % 2), rng.Uint32N(1000)}
			}
			var s []entropySymbol
			for range 20 {
				s = append(s, block...)
			}
			return s
		}, entropyOptions{lz77: true}},
		{"special distances", 1, func() []entropySymbol {
			row := make([]entropySymbol, 37)
			for i := range row {
				row[i].value = rng.Uint32N(50)
			}
			var s []entropySymbol
			for range 30 {
				s = append(s, row...)
				s[len(s)-1-rng.IntN(37)].value = rng.Uint32N(50)
			}
			return s
		}, entropyOptions{lz77: true, distanceMultiplier: 37}},
		{"many contexts", 600, func() []entropySymbol {
			s := make([]entropySymbol, 20000)
			for i := range s {
				ctx := rng.IntN(600)
				s[i] = entropySymbol{uint32(ctx), geometric(float64(ctx%13 + 1))}
			}
			return s
		}, entropyOptions{lz77: true}},
		{"all tokens", 2, func() []entropySymbol {
			s := make([]entropySymbol, 0, 512)
			for v := range uint32(256) {
				s = append(s, entropySymbol{0, v}, entropySymbol{1, v * 0x01010101})
			}
			return s
		}, entropyOptions{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			syms := tt.syms()
			n := roundTrip(t, tt.numContexts, syms, tt.opts)
			t.Logf("%d symbols in %d bits", len(syms), n)
		})
	}
}

// TestEntropyEncodeLZ77 checks that copies are used where they make the
// stream smaller, and not where they do not.
func TestEntropyEncodeLZ77(t *testing.T) {
	zeros := make([]entropySymbol, 10000)
	without := roundTrip(t, 1, zeros, entropyOptions{})
	with := roundTrip(t, 1, zeros, entropyOptions{lz77: true})
	if with > without {
		t.Errorf("zeros: %d bits with LZ77, %d without", with, without)
	}
	rng := rand.New(rand.NewPCG(3, 4))
	block := make([]entropySymbol, 1000)
	for i := range block {
		block[i].value = rng.Uint32N(1 << 16)
	}
	repeated := slices.Concat(block, block, block, block)
	without = roundTrip(t, 1, repeated, entropyOptions{})
	with = roundTrip(t, 1, repeated, entropyOptions{lz77: true})
	if with*2 > without {
		t.Errorf("a block four times: %d bits with LZ77, %d without", with, without)
	}
	noise := make([]entropySymbol, 1000)
	for i := range noise {
		noise[i].value = rng.Uint32N(4)
	}
	without = roundTrip(t, 1, noise, entropyOptions{})
	with = roundTrip(t, 1, noise, entropyOptions{lz77: true})
	if with > without {
		t.Errorf("noise: %d bits with LZ77, %d without", with, without)
	}
}

func TestEntropyEncodeErrors(t *testing.T) {
	for _, tt := range []struct {
		name        string
		numContexts int
		syms        []entropySymbol
	}{
		{"no contexts", 0, nil},
		{"negative contexts", -1, nil},
		{"context outside", 3, []entropySymbol{{0, 1}, {3, 1}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var w bitWriter
			if err := writeEntropyStream(&w, tt.numContexts, tt.syms, entropyOptions{}); err == nil {
				t.Fatal("no error")
			}
			if w.n != 0 {
				t.Errorf("%d bits written", w.n)
			}
		})
	}
}

// countBins returns the counts of the values of the symbols of streams
// in each of numContexts contexts, as newSharedCode takes them.
func countBins(numContexts int, streams [][]entropySymbol) []*valueBins {
	bins := make([]*valueBins, numContexts)
	for _, syms := range streams {
		for _, s := range syms {
			if bins[s.ctx] == nil {
				bins[s.ctx] = new(valueBins)
			}
			bins[s.ctx][valueBin(s.value)]++
		}
	}
	return bins
}

// TestSharedCode checks that streams written with a code that they share
// decode with the code read once, each from a state of its own, with
// prefix codes and with ANS.
func TestSharedCode(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	geometric := func(scale float64) uint32 { return uint32(rng.ExpFloat64() * scale) }
	tests := []struct {
		name        string
		numContexts int
		// coding is the coding that the code must take, "prefix" or
		// "ans", or "" for either.
		coding string
		value  func(ctx int) uint32
	}{
		// Uniform values of 4 bits take prefix codes of 4 bits each,
		// which ANS cannot better, and a skewed source takes ANS, which
		// codes a token in less than a bit.
		{"uniform", 1, "prefix", func(int) uint32 { return uint32(rng.IntN(16)) }},
		{"skewed", 9, "ans", func(ctx int) uint32 {
			if rng.IntN(50) != 0 {
				return 0
			}
			return geometric(float64(ctx + 1))
		}},
		{"large values", 3, "", func(int) uint32 { return rng.Uint32() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streams := make([][]entropySymbol, 4)
			for i := range streams {
				// One stream empty, and the others of different lengths.
				streams[i] = make([]entropySymbol, i*700)
				for j := range streams[i] {
					ctx := rng.IntN(tt.numContexts)
					streams[i][j] = entropySymbol{uint32(ctx), tt.value(ctx)}
				}
			}
			code := newSharedCode(tt.numContexts, countBins(tt.numContexts, streams))
			coding := "prefix"
			if code.prefix == nil {
				coding = "ans"
			}
			if tt.coding != "" && coding != tt.coding {
				t.Errorf("coded with %s, want %s", coding, tt.coding)
			}
			r := newBitReader(code.code.b)
			dc := readEntropyCode(r, tt.numContexts, false)
			if dc == nil {
				t.Fatalf("entropy code: %v", r.err)
			}
			for i, syms := range streams {
				w := new(bitWriter)
				if !code.write(w, syms) {
					t.Fatalf("stream %d not written", i)
				}
				r := newBitReader(w.b)
				d := newSymbolDecoder(r, dc, 0)
				for j, s := range syms {
					if v := d.readUint(r, int(s.ctx)); v != s.value {
						t.Fatalf("stream %d, symbol %d: %d, want %d", i, j, v, s.value)
					}
				}
				d.checkFinalState(r)
				if r.err != nil {
					t.Fatalf("stream %d: %v", i, r.err)
				}
			}
		})
	}
}

// TestSharedCodeUncounted checks that a code refuses a symbol that it
// was not made for.
func TestSharedCodeUncounted(t *testing.T) {
	syms := []entropySymbol{{0, 0}, {0, 0}, {1, 0}}
	code := newSharedCode(2, countBins(2, [][]entropySymbol{syms}))
	// Every configuration codes a value of 2^20 in a token other than
	// that of 0.
	for _, s := range []entropySymbol{{0, 1 << 20}, {1, 1 << 20}, {2, 0}} {
		if code.write(new(bitWriter), []entropySymbol{s}) {
			t.Errorf("symbol %+v written", s)
		}
	}
}

// TestHybridBinCodes checks that each configuration the encoder chooses
// from codes every value of a bin as hybridBinCodes says it codes the
// bin, which the encoder counts the tokens of a stream by: the values of
// each bin up to 2^20, or 2^16 under the race detector, which finds
// nothing in it, and its least and greatest below 2^32.
func TestHybridBinCodes(t *testing.T) {
	codes := hybridBinCodes()
	exhaustive := uint32(1 << 20)
	if raceEnabled {
		exhaustive = 1 << 16
	}
	check := func(v uint32) {
		b := valueBin(v)
		for i, c := range hybridUintConfigs {
			token, nbits, _ := c.encode(v)
			if got := codes[i][b]; uint32(got.token) != token || uint(got.nbits) != nbits {
				t.Fatalf("%+v codes %d as token %d with %d bits, its bin %d as token %d with %d", c, v, token, nbits, b, got.token, got.nbits)
			}
		}
	}
	for v := range exhaustive {
		check(v)
	}
	for e := bits.Len32(exhaustive) - 1; e < 32; e++ {
		for top := range uint32(1 << maxBitsInToken) {
			for low := range uint32(1 << maxBitsInToken) {
				base := uint32(1)<<e | top<<(e-maxBitsInToken) | low
				check(base)
				check(base | (1<<(e-maxBitsInToken)-1)&^(1<<maxBitsInToken-1))
			}
		}
	}
}
