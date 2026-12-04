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
	"fmt"
	"testing"
)

// readTestCode reads the prefix code that w holds, over an alphabet of
// size symbols, and then decodes each of syms, which w holds after it.
func readTestCode(t *testing.T, w *streamWriter, size int, syms []int) {
	t.Helper()
	r := &bitReader{data: w.bytes()}
	var p prefixCode
	p.read(r, size, make([]uint8, insertAndCopyAlphabet))
	for i, s := range syms {
		if got := p.decode(r); int(got) != s {
			t.Fatalf("symbol %d decoded as %d, want %d", i, got, s)
		}
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.unread() != 0 {
		t.Errorf("%d bytes left after the symbols", r.unread())
	}
}

func TestSimplePrefixCodes(t *testing.T) {
	for _, c := range []struct {
		size       int
		syms       []int
		treeSelect bool
	}{
		{256, []int{200}, false},
		{256, []int{7, 3}, false},
		{704, []int{703, 0, 352}, false},
		{26, []int{25, 1, 13, 2}, false},
		{26, []int{25, 1, 13, 2}, true},
		{3, []int{2, 0, 1}, false},
	} {
		t.Run(fmt.Sprintf("%d-%v-%v", c.size, c.syms, c.treeSelect), func(t *testing.T) {
			w := &streamWriter{}
			code := w.simpleCode(c.size, c.syms, c.treeSelect)
			msg := append(c.syms, c.syms...)
			for _, s := range msg {
				w.symbol(code, s)
			}
			readTestCode(t, w, c.size, msg)
		})
	}
}

func TestComplexPrefixCodes(t *testing.T) {
	long := make([]uint8, 704)
	// Lengths of 1 to 15, and the rest of the code space filled by codes
	// of 15 bits, so that the decoder reads codes past its table.
	for i := range 15 {
		long[i] = uint8(i + 1)
	}
	long[15] = 15
	for _, c := range []struct {
		name    string
		lengths []uint8
	}{
		{"literals", fullLengths(256)},
		{"insert-and-copy", fullLengths(704)},
		{"two", []uint8{0, 1, 0, 1}},
		{"sparse", append(make([]uint8, 300), 2, 2, 0, 0, 0, 0, 0, 2, 2)},
		{"long", long},
	} {
		for _, rle := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/rle=%v", c.name, rle), func(t *testing.T) {
				w := &streamWriter{}
				code := w.complexCode(c.lengths, rle)
				var msg []int
				for s, l := range c.lengths {
					if l != 0 {
						msg = append(msg, s)
					}
				}
				for _, s := range msg {
					w.symbol(code, s)
				}
				readTestCode(t, w, len(c.lengths), msg)
			})
		}
	}
}

// TestRepeatedRepetitionCodes reads the example of RFC 7932, Section 3.5,
// where the code lengths 7, 16 with the bits 11 and 16 with the bits 10
// expand to 22 lengths of 7, and a 17 after a 17, which extends the run
// of zeros of the first to 8 × (10 - 2) + 5 = 69.
func TestRepeatedRepetitionCodes(t *testing.T) {
	var lengths []uint8
	for range 22 {
		lengths = append(lengths, 7)
	}
	lengths = append(lengths, make([]uint8, 69)...)
	// The rest of the code space: 22/128 is taken, and 2 codes of 3
	// bits, 8 of 4, 1 of 5, 1 of 6 and 4 of 7 take the other 106/128.
	tail := []uint8{3, 3, 4, 4, 4, 4, 4, 4, 4, 4, 5, 6, 7, 7, 7, 7}
	lengths = append(lengths, tail...)
	seq := []clSym{{sym: 7}, {16, 0b11}, {16, 0b10}, {17, 7}, {17, 2}}
	for _, l := range tail {
		seq = append(seq, clSym{sym: int(l)})
	}
	w := &streamWriter{}
	w.complexCodeSeq(codeLengthCodeLengths, seq)
	code := canonical(lengths)
	var msg []int
	for s, l := range lengths {
		if l != 0 {
			msg = append(msg, s)
			w.symbol(code, s)
		}
	}
	readTestCode(t, w, len(lengths), msg)
}

// TestSingleCodeLengthSymbol reads the code that RFC 7932, Section 3.5,
// gives as an example of a code length code of one symbol: all 256
// literals of 8 bits, coded by the symbol 16 alone, which takes no bits
// and repeats the initial previous length of 8. Its extra bits 2, 2, 2
// and 1 repeat it 5, then 4 × 3 + 5 = 17, 4 × 15 + 5 = 65 and
// 4 × 63 + 4 = 256 times.
func TestSingleCodeLengthSymbol(t *testing.T) {
	cl := make([]uint8, 18)
	cl[16] = 3
	w := &streamWriter{}
	// With one non-zero length, all 18 lengths are given.
	w.bits(0, 2)
	for _, s := range codeLengthOrder {
		l := cl[s]
		w.bits(codeLengthCodeLengthBits[l].v, codeLengthCodeLengthBits[l].n)
	}
	for _, e := range []uint64{2, 2, 2, 1} {
		w.bits(e, 2)
	}
	code := canonical(fullLengths(256))
	msg := []int{0, 255, 'a', 128}
	for _, s := range msg {
		w.symbol(code, s)
	}
	readTestCode(t, w, 256, msg)
}

func TestPrefixCodeErrors(t *testing.T) {
	for _, c := range []struct {
		name  string
		size  int
		write func(w *streamWriter)
	}{
		{"simple symbol outside the alphabet", 26, func(w *streamWriter) {
			w.bits(1, 2)
			w.bits(0, 2)
			w.bits(26, 5)
		}},
		{"simple symbol twice", 256, func(w *streamWriter) {
			w.bits(1, 2)
			w.bits(2, 2)
			w.bits(5, 8)
			w.bits(6, 8)
			w.bits(5, 8)
		}},
		{"over-full code length code", 256, func(w *streamWriter) {
			w.bits(0, 2)
			for range 18 {
				w.bits(codeLengthCodeLengthBits[1].v, codeLengthCodeLengthBits[1].n)
				w.bits(codeLengthCodeLengthBits[3].v, codeLengthCodeLengthBits[3].n)
				w.bits(0, 2)
			}
		}},
		{"no code length", 256, func(w *streamWriter) {
			w.bits(0, 2)
			for range 18 {
				w.bits(0, 2)
			}
		}},
		{"incomplete code length code", 256, func(w *streamWriter) {
			w.bits(3, 2) // HSKIP 3
			for range 3 {
				w.bits(codeLengthCodeLengthBits[2].v, codeLengthCodeLengthBits[2].n)
			}
			for range 12 {
				w.bits(0, 2)
			}
		}},
		{"lengths that do not fill the code", 4, func(w *streamWriter) {
			w.complexCodeSeq(codeLengthCodeLengths, []clSym{{sym: 2}, {sym: 2}, {sym: 2}})
		}},
		{"lengths that overfill the code", 4, func(w *streamWriter) {
			w.complexCodeSeq(codeLengthCodeLengths, []clSym{{sym: 1}, {sym: 2}, {sym: 1}})
		}},
		{"zeros past the alphabet", 10, func(w *streamWriter) {
			w.complexCodeSeq(codeLengthCodeLengths, []clSym{{sym: 1}, {17, 7}})
		}},
		{"repeats past the alphabet", 8, func(w *streamWriter) {
			w.complexCodeSeq(codeLengthCodeLengths, []clSym{{sym: 3}, {16, 3}, {16, 0}})
		}},
		{"only zeros", 10, func(w *streamWriter) {
			w.complexCodeSeq(codeLengthCodeLengths, []clSym{{17, 7}})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := &streamWriter{}
			c.write(w)
			r := &bitReader{data: w.bytes()}
			var p prefixCode
			p.read(r, c.size, make([]uint8, insertAndCopyAlphabet))
			var fe FormatError
			if !errors.As(r.err, &fe) {
				t.Errorf("err %v, want a FormatError", r.err)
			}
		})
	}
}

// TestPrefixCodeNotInCode decodes bits that no code of an incomplete
// table holds, which build is never given by the readers, to check that
// decode fails rather than index past its symbols.
func TestPrefixCodeNotInCode(t *testing.T) {
	var p prefixCode
	p.build([]uint16{0, 1}, []uint8{1, 10})
	r := &bitReader{data: []byte{0xff, 0xff, 0xff}}
	p.decode(r)
	var fe FormatError
	if !errors.As(r.err, &fe) {
		t.Errorf("err %v, want a FormatError", r.err)
	}
}
