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

package brotli

import (
	"errors"
	"hash/crc32"
	"slices"
	"testing"
)

// TestContextLookupTables checks Lut0, Lut1 and Lut2 against the lengths
// and CRC-32 check values that RFC 7932, Section 7.1, gives for them,
// computed as Appendix C computes them, which is the IEEE CRC-32 of
// hash/crc32.
func TestContextLookupTables(t *testing.T) {
	for _, c := range []struct {
		name string
		lut  *[256]uint8
		crc  uint32
	}{
		{"Lut0", &lut0, 0x8e91efb7},
		{"Lut1", &lut1, 0xd01a32f4},
		{"Lut2", &lut2, 0x0dd7a0d6},
	} {
		if got := crc32.ChecksumIEEE(c.lut[:]); got != c.crc {
			t.Errorf("%s has CRC-32 %#08x, want %#08x", c.name, got, c.crc)
		}
	}
}

func TestLiteralContext(t *testing.T) {
	for _, c := range []struct {
		mode   uint8
		p1, p2 byte
		want   uint8
	}{
		{modeLSB6, 0xff, 0, 0x3f},
		{modeLSB6, 0x41, 0x7f, 0x01},
		{modeMSB6, 0xff, 0, 0x3f},
		{modeMSB6, 0x41, 0x7f, 0x10},
		// UTF8: Lut0[p1] | Lut1[p2], where Lut1 is 0 for a space and
		// for a byte that continues a UTF-8 sequence.
		{modeUTF8, 'a', ' ', 56},
		{modeUTF8, 'B', 'z', 52 | 3},
		{modeUTF8, '0', '9', 44 | 2},
		{modeUTF8, 0xc3, 0xa9, 3},
		{modeUTF8, 0, 0, 0},
		// Signed: Lut2[p1] << 3 | Lut2[p2].
		{modeSigned, 0xff, 0, 7 << 3},
		{modeSigned, 0x80, 0x40, 4<<3 | 3},
		{modeSigned, 0x01, 0xfe, 1<<3 | 6},
	} {
		if got := literalContext(c.mode, c.p1, c.p2); got != c.want {
			t.Errorf("mode %d, p1 %#x, p2 %#x: context %d, want %d", c.mode, c.p1, c.p2, got, c.want)
		}
	}
	// Every context ID is below 64, Section 7.1.
	for mode := range uint8(4) {
		for p := range 1 << 16 {
			if id := literalContext(mode, byte(p), byte(p>>8)); id >= 64 {
				t.Fatalf("mode %d, p1 %#x, p2 %#x: context %d", mode, byte(p), byte(p>>8), id)
			}
		}
	}
}

func TestDistanceContext(t *testing.T) {
	for l, want := range map[int]int{2: 0, 3: 1, 4: 2, 5: 3, 100: 3, 16779333: 3} {
		if got := distanceContext(l); got != want {
			t.Errorf("copy length %d: context %d, want %d", l, got, want)
		}
	}
}

// TestInverseMoveToFront follows the function of RFC 7932, Section 7.3.
func TestInverseMoveToFront(t *testing.T) {
	v := []uint8{0, 0, 1, 1, 2, 0, 3, 255, 0, 1}
	inverseMoveToFront(v)
	// The list starts 0, 1, 2, 3, …: index 1 takes 1 to the front (1 0
	// 2 3), index 1 takes 0 back (0 1 2 3), index 2 takes 2 (2 0 1 3),
	// index 0 keeps it, index 3 takes 3 (3 2 0 1), index 255 takes 255
	// (255 3 2 0 1), index 0 keeps it and index 1 takes 3.
	want := []uint8{0, 0, 1, 0, 2, 2, 3, 255, 255, 3}
	if !slices.Equal(v, want) {
		t.Errorf("got %v, want %v", v, want)
	}
}

// writeContextMap writes the context map values, RFC 7932, Section 7.3,
// with RLEMAX rlemax and the inverse move-to-front bit imtf, and its
// prefix code over all the symbols.
func writeContextMap(w *streamWriter, ntrees, rlemax int, symbols []int, extras []uint64, imtf bool) {
	if rlemax == 0 {
		w.bits(0, 1)
	} else {
		w.bits(1, 1)
		w.bits(uint64(rlemax-1), 4)
	}
	code := w.fullCode(ntrees + rlemax)
	for i, s := range symbols {
		w.symbol(code, s)
		if s >= 1 && s <= rlemax {
			w.bits(extras[i], uint(s))
		}
	}
	w.bool(imtf)
}

func TestReadContextMap(t *testing.T) {
	for _, c := range []struct {
		name    string
		size    int
		ntrees  int
		rlemax  int
		symbols []int
		extras  []uint64
		imtf    bool
		want    []uint8
	}{
		{"plain", 4, 3, 0, []int{2, 0, 1, 2}, nil, false, []uint8{2, 0, 1, 2}},
		{"runs", 64, 2, 4,
			// 2 + 1 zeros, a 1, 16 + 15 zeros, 8 + 0 zeros, 1, 1, 4 +
			// 2 zeros, a zero, then 8 + 4 zeros.
			[]int{1, 5, 4, 3, 5, 5, 2, 0, 3},
			[]uint64{1, 0, 15, 0, 0, 0, 2, 0, 4},
			false,
			slices.Concat(make([]uint8, 3), []uint8{1}, make([]uint8, 31+8), []uint8{1, 1}, make([]uint8, 6+1+12))},
		{"inverse move-to-front", 6, 3, 1, []int{3, 1, 2, 3}, []uint64{0, 1, 0, 0}, true,
			// Values 2, 0, 0, 0, 1, 2 before the transform.
			[]uint8{2, 2, 2, 2, 0, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := &streamWriter{}
			writeContextMap(w, c.ntrees, c.rlemax, c.symbols, c.extras, c.imtf)
			r := &bitReader{data: w.bytes()}
			got := readContextMap(r, c.size, c.ntrees, nil, make([]uint8, insertAndCopyAlphabet))
			if r.err != nil {
				t.Fatal(r.err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v\nwant %v", got, c.want)
			}
		})
	}
}

func TestReadContextMapRunPastEnd(t *testing.T) {
	w := &streamWriter{}
	writeContextMap(w, 2, 3, []int{0, 3}, []uint64{0, 7}, false)
	r := &bitReader{data: w.bytes()}
	readContextMap(r, 15, 2, nil, make([]uint8, insertAndCopyAlphabet))
	var fe FormatError
	if !errors.As(r.err, &fe) {
		t.Errorf("err %v, want a FormatError", r.err)
	}
}
