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
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

// decodePrefix reads a prefix code of an alphabet of size symbols from
// the bits written by write, then decodes n symbols with it.
func decodePrefix(size uint32, n int, write func(w *bitWriter)) ([]uint32, error) {
	var w bitWriter
	write(&w)
	r := newBitReader(w.b)
	lengths := readPrefixLengths(r, size, nil)
	if r.err != nil {
		return nil, r.err
	}
	var p prefixCode
	p.build(lengths)
	var got []uint32
	for range n {
		got = append(got, p.decode(r))
	}
	if r.err == nil && r.pos != w.n {
		return got, errors.New("bits left")
	}
	return got, r.err
}

// codeLengthCodes are the bits of each length of the code length code,
// in the order read, from RFC 7932, Section 3.5.
var codeLengthCodes = [6]string{"00", "1110", "110", "01", "10", "1111"}

// complexCode writes a complex prefix code whose code length code has
// the lengths cl, given in codeLengthOrder after hskip zeros, followed
// by the codes of the code length symbols in body, in the order read.
func complexCode(w *bitWriter, hskip uint64, cl map[uint8]uint8, body string) {
	w.u(2, hskip)
	space := 32
	for _, s := range codeLengthOrder[hskip:] {
		if space <= 0 {
			break
		}
		l := cl[s]
		for _, b := range codeLengthCodes[l] {
			w.bool(b == '1')
		}
		if l != 0 {
			space -= 32 >> l
		}
	}
	for _, b := range body {
		if b != ' ' {
			w.bool(b == '1')
		}
	}
}

// canonicalCodes returns the canonical code of each symbol as bits in the
// order read, RFC 7932, Section 3.2.
func canonicalCodes(lengths []uint8) []string {
	codes := make([]string, len(lengths))
	code := 0
	for l := uint8(1); l <= maxPrefixBits; l++ {
		for s, sl := range lengths {
			if sl == l {
				for i := int(l) - 1; i >= 0; i-- {
					codes[s] += string("01"[code>>i&1])
				}
				code++
			}
		}
		code <<= 1
	}
	return codes
}

// TestSimplePrefixCode checks the codes of RFC 7932, Section 3.4: the
// lengths that follow from the number of symbols and their order, with
// codes assigned in order of length and symbol.
func TestSimplePrefixCode(t *testing.T) {
	for _, c := range []struct {
		name    string
		symbols []uint32
		tree    bool
		// codes are the bits of each symbol in order, in the order read.
		codes map[uint32]string
	}{
		{"one", []uint32{9}, false, map[uint32]string{9: ""}},
		{"two", []uint32{9, 3}, false, map[uint32]string{3: "0", 9: "1"}},
		{"three", []uint32{9, 7, 3}, false, map[uint32]string{9: "0", 3: "10", 7: "11"}},
		{"four", []uint32{9, 7, 3, 1}, false, map[uint32]string{1: "00", 3: "01", 7: "10", 9: "11"}},
		{"four of 1, 2, 3, 3 bits", []uint32{9, 7, 3, 1}, true, map[uint32]string{9: "0", 7: "10", 1: "110", 3: "111"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var order []uint32
			for s := range c.codes {
				order = append(order, s)
			}
			slices.Sort(order)
			got, err := decodePrefix(10, len(order), func(w *bitWriter) {
				w.u(2, 1)
				w.u(2, uint64(len(c.symbols)-1))
				for _, s := range c.symbols {
					w.u(4, uint64(s))
				}
				if len(c.symbols) == 4 {
					w.bool(c.tree)
				}
				for _, s := range order {
					for _, b := range c.codes[s] {
						w.bool(b == '1')
					}
				}
			})
			if err != nil || !slices.Equal(got, order) {
				t.Errorf("decoded %v, %v; want %v", got, err, order)
			}
		})
	}

	for _, c := range []struct {
		name    string
		size    uint32
		symbols []uint32
	}{
		{"symbol outside the alphabet", 10, []uint32{3, 10}},
		{"symbol twice", 10, []uint32{3, 5, 3}},
	} {
		_, err := decodePrefix(c.size, 0, func(w *bitWriter) {
			w.u(2, 1)
			w.u(2, uint64(len(c.symbols)-1))
			for _, s := range c.symbols {
				w.u(4, uint64(s))
			}
		})
		if !isFormatError(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestComplexPrefixCode reads complex codes, RFC 7932, Section 3.5, with
// literal and repeated lengths, and rejects malformed ones.
func TestComplexPrefixCode(t *testing.T) {
	// Code length symbols 1, 2, 16 and 17 of 2 bits each: in the
	// canonical code 1 is 00, 2 is 01, 16 is 10 and 17 is 11.
	cl := map[uint8]uint8{1: 2, 2: 2, 16: 2, 17: 2}
	// Lengths: symbol 0 of 1 bit, 1 to 3 of 0 bits (17, 3 times), 4 and
	// 5 of 2 bits; 1/2 + 1/4 + 1/4 fills the code, in which 0 is 0, 4
	// is 10 and 5 is 11.
	got, err := decodePrefix(8, 3, func(w *bitWriter) {
		complexCode(w, 0, cl, "00 11 000 01 01"+" 0 10 11")
	})
	if want := []uint32{0, 4, 5}; err != nil || !slices.Equal(got, want) {
		t.Errorf("decoded %v, %v; want %v", got, err, want)
	}

	// 16 repeats the last non-zero length, initially 8, 3 + 2 bits
	// times, and a 16 after a 16 makes the count 4 × (count - 2) + 3 + 2
	// bits: 5, then 17, 65 and 256, which fill the code with lengths of
	// 8, the canonical code of each symbol below 256 being itself. The
	// code length code gives 16 and 17 one bit each, from hskip 2.
	got, err = decodePrefix(300, 2, func(w *bitWriter) {
		complexCode(w, 2, map[uint8]uint8{16: 1, 17: 1}, "001 001 001 010")
		w.prefixSymbol(200)
		w.prefixSymbol(7)
	})
	if want := []uint32{200, 7}; err != nil || !slices.Equal(got, want) {
		t.Errorf("repetitions: %v, %v; want %v", got, err, want)
	}

	for _, c := range []struct {
		name string
		size uint32
		code func(w *bitWriter)
	}{
		{"incomplete code length code", 8, func(w *bitWriter) {
			complexCode(w, 0, map[uint8]uint8{1: 2, 2: 2, 3: 2}, "")
			for range 18 - 3 {
				w.u(2, 0)
			}
		}},
		{"incomplete code", 4, func(w *bitWriter) { complexCode(w, 0, cl, "01 11 000") }},
		{"over-subscribed code", 8, func(w *bitWriter) { complexCode(w, 0, cl, "01 00 00") }},
		{"repetition past the alphabet", 8, func(w *bitWriter) { complexCode(w, 0, cl, "11 111") }},
	} {
		if _, err := decodePrefix(c.size, 0, c.code); !isFormatError(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestPrefixCodeRandom builds codes of random lengths that fill the code
// space, longer than the root table too, and decodes every symbol.
func TestPrefixCodeRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		// A complete code: split a random code of fewer than 15 bits in
		// two, from a code of two of 1 bit.
		lengths := []uint8{1, 1}
		for n := rng.IntN(600); len(lengths) < n; {
			i := rng.IntN(len(lengths))
			if lengths[i] == maxPrefixBits {
				continue
			}
			lengths[i]++
			lengths = append(lengths, lengths[i])
		}
		// Leave some symbols unused, and shuffle the lengths.
		lengths = append(lengths, make([]uint8, rng.IntN(5))...)
		rng.Shuffle(len(lengths), func(i, j int) { lengths[i], lengths[j] = lengths[j], lengths[i] })
		codes := canonicalCodes(lengths)

		var p prefixCode
		p.build(lengths)
		var w bitWriter
		var want []uint32
		for range 100 {
			s := rng.IntN(len(lengths))
			if lengths[s] == 0 {
				continue
			}
			want = append(want, uint32(s))
			for _, b := range codes[s] {
				w.bool(b == '1')
			}
		}
		r := newBitReader(w.b)
		for i, s := range want {
			if got := p.decode(r); got != s || r.err != nil {
				t.Fatalf("lengths %v: symbol %d decoded as %d, %v", lengths, i, got, r.err)
			}
		}
	}
}
