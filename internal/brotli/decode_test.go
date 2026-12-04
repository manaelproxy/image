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
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
)

// trivial compresses u as the trivial compressor of RFC 7932, Section
// 11.1, does: a window of 2^22 - 16 bytes, uncompressed meta-blocks of
// up to 65536 bytes, and an empty last meta-block.
func trivial(u []byte) []byte {
	if len(u) == 0 {
		return []byte{6}
	}
	c := []byte{12}
	i := 0
	for ; i+65535 < len(u); i += 65536 {
		c = append(c, 248, 255, 15)
		c = append(c, u[i:i+65536]...)
	}
	if i < len(u) {
		r := len(u) - i - 1
		c = append(c, byte(r&31<<3), byte(r>>5), byte(8+r>>13))
		c = append(c, u[i:]...)
	}
	return append(c, 3)
}

func randomBytes(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, 400))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

func TestDecodeTrivial(t *testing.T) {
	for _, n := range []int{0, 1, 2, 100, 65535, 65536, 65537, 200000} {
		u := randomBytes(n, uint64(n))
		got, err := Decode(trivial(u), n)
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if !bytes.Equal(got, u) || got == nil {
			t.Errorf("%d bytes decoded to %d different bytes", n, len(got))
		}
	}
}

// TestDecodeWindowBits reads each window size of RFC 7932, Section 9.1,
// before an uncompressed meta-block.
func TestDecodeWindowBits(t *testing.T) {
	for wbits := 10; wbits <= 24; wbits++ {
		w := &streamWriter{}
		w.windowBits(wbits)
		w.header(false, 3, true)
		w.raw([]byte("abc"))
		w.lastEmpty()
		d := decoder{r: bitReader{data: w.bytes()}}
		if got := d.readWindowBits(); got != uint(wbits) {
			t.Errorf("WBITS %d read as %d", wbits, got)
		}
		if got, err := Decode(w.bytes(), 3); err != nil || string(got) != "abc" {
			t.Errorf("WBITS %d: %q, %v", wbits, got, err)
		}
	}
}

// metadataBlock writes a meta-block of n bytes of metadata, RFC 7932,
// Section 9.2.
func (w *streamWriter) metadataBlock(last bool, n int) {
	w.bool(last)
	if last {
		w.bool(false)
	}
	w.bits(3, 2) // MNIBBLES 0
	w.bits(0, 1) // reserved
	k := 0
	if n > 0 {
		k = max(1, (bitsLen(n-1)+7)/8)
	}
	w.bits(uint64(k), 2)
	if k > 0 {
		w.bits(uint64(n-1), uint(8*k))
	}
	w.raw(bytes.Repeat([]byte{0xa5}, n))
}

func bitsLen(n int) int {
	l := 0
	for ; n > 0; n >>= 1 {
		l++
	}
	return l
}

// TestDecodeMetadata skips meta-blocks of metadata between and after
// uncompressed data, which they are not part of.
func TestDecodeMetadata(t *testing.T) {
	for _, n := range []int{0, 1, 255, 256, 70000} {
		for _, last := range []bool{false, true} {
			w := &streamWriter{}
			w.windowBits(16)
			w.metadataBlock(false, n)
			w.header(false, 2, true)
			w.raw([]byte("ab"))
			w.metadataBlock(last, n)
			if !last {
				w.lastEmpty()
			}
			got, err := Decode(w.bytes(), 2)
			if err != nil || string(got) != "ab" {
				t.Errorf("%d bytes of metadata, last %v: %q, %v", n, last, got, err)
			}
		}
	}
}

// commandWriter writes the commands of a compressed meta-block and keeps
// the data they decode to.
type commandWriter struct {
	w   *streamWriter
	out []byte
}

func (c *commandWriter) literals(code testCode, s string) {
	c.w.literals(code, s)
	c.out = append(c.out, s...)
}

// copy writes the distance, with a code of NPOSTFIX 0 and NDIRECT 0,
// for a copy of length bytes at distance, and adds the copy to out.
func (c *commandWriter) copy(code testCode, length, distance int) {
	dc, extra, n := distanceCodeOf(distance, 0, 0)
	c.w.symbol(code, dc)
	c.w.bits(extra, n)
	c.repeat(length, distance)
}

// repeat adds to out a copy of length bytes at distance.
func (c *commandWriter) repeat(length, distance int) {
	for range length {
		c.out = append(c.out, c.out[len(c.out)-distance])
	}
}

// TestDecodeCompressed decodes two compressed meta-blocks of one block
// type and one prefix code in each category: literals, copies that
// overlap what they produce and cross into the second meta-block,
// implicit and short distance codes, a static dictionary word, and a
// last command without a copy.
func TestDecodeCompressed(t *testing.T) {
	data, want := compressedStream()
	if string(want[:21]) != "abcdabcdabxdabtiming " {
		t.Fatalf("test data %q", want)
	}
	got, err := Decode(data, len(want))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// compressedStream returns the stream of TestDecodeCompressed and the
// data it decodes to.
func compressedStream() (data, want []byte) {
	w := &streamWriter{}
	c := &commandWriter{w: w}
	var mlen [2]int
	// The meta-blocks are written twice: first to learn their lengths,
	// then with them.
	for range 2 {
		w.buf, w.nbits, c.out = nil, 0, nil
		w.windowBits(10)
		start := 0
		for mb := range 2 {
			w.header(mb == 1, max(mlen[mb], 1), false)
			w.count(1)   // NBLTYPESL
			w.count(1)   // NBLTYPESI
			w.count(1)   // NBLTYPESD
			w.bits(0, 2) // NPOSTFIX
			w.bits(0, 4) // NDIRECT
			w.bits(modeUTF8, 2)
			w.count(1) // NTREESL
			w.count(1) // NTREESD
			lit := w.fullCode(256)
			ins := w.fullCode(704)
			dst := w.fullCode(64)
			if mb == 0 {
				w.insertAndCopy(ins, 4, 6, false)
				c.literals(lit, "abcd")
				c.copy(dst, 6, 4) // abcdabcdab
				w.insertAndCopy(ins, 1, 3, true)
				c.literals(lit, "x")
				c.repeat(3, 4) // the last distance: xdab
				// A distance past the data refers to the static
				// dictionary: word 0 of length 4 with transform 49.
				w.insertAndCopy(ins, 0, 4, false)
				dc, extra, n := distanceCodeOf(len(c.out)+1+49<<10, 0, 0)
				w.symbol(dst, dc)
				w.bits(extra, n)
				c.out = append(c.out, "timing "...)
				// Code 1 is the second-to-last distance, 4 still, as
				// dictionary words are not pushed; code 5 the last + 1.
				w.insertAndCopy(ins, 0, 5, false)
				w.symbol(dst, 1)
				c.repeat(5, 4)
				w.insertAndCopy(ins, 2, 2, false)
				c.literals(lit, "!?")
				w.symbol(dst, 5)
				c.repeat(2, 5)
			} else {
				// A copy back into the first meta-block, and a last
				// command whose copy is ignored.
				w.insertAndCopy(ins, 1, 10, false)
				c.literals(lit, "-")
				c.copy(dst, 10, len(c.out)-2)
				w.insertAndCopy(ins, 3, 7, true)
				c.literals(lit, "end")
			}
			mlen[mb] = len(c.out) - start
			start = len(c.out)
		}
	}
	return w.bytes(), c.out
}

// reversed returns lengths in reverse order, a code of the same alphabet
// whose codes differ.
func reversed(lengths []uint8) []uint8 {
	r := slices.Clone(lengths)
	slices.Reverse(r)
	return r
}

// TestDecodeBlocksAndContexts decodes a meta-block of two block types in
// each category, switched by each kind of block type code, with context
// maps of literals and distances that select codes by the context modes
// and by copy lengths, and NPOSTFIX and NDIRECT.
func TestDecodeBlocksAndContexts(t *testing.T) {
	data, want := blocksStream()
	got, err := Decode(data, len(want))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if !bytes.Contains(want, []byte("X")) {
		t.Errorf("no literal of code 1 in %q", want)
	}
}

// blocksStream returns the stream of TestDecodeBlocksAndContexts and the
// data it decodes to.
func blocksStream() (data, want []byte) {
	const npostfix, ndirect = 1, 4
	write := func(mlen int) (*commandWriter, []byte) {
		w := &streamWriter{}
		c := &commandWriter{w: w}
		w.windowBits(16)
		w.header(true, mlen, false)
		// Literals: types 0 and 1, the first block 5 long.
		w.count(2)
		litTypes := w.simpleCode(4, []int{0, 1, 2, 3}, false)
		litCounts := w.fullCode(26)
		w.blockCount(litCounts, 5)
		// Insert-and-copy lengths: 2 types, the first block 1 long.
		w.count(2)
		insTypes := w.simpleCode(4, []int{1, 3}, false)
		insCounts := w.simpleCode(26, []int{0}, false)
		w.blockCount(insCounts, 1)
		// Distances: 2 types, the first block 1 long.
		w.count(2)
		dstTypes := w.simpleCode(4, []int{0, 1, 2}, false)
		dstCounts := w.simpleCode(26, []int{0}, false)
		w.blockCount(dstCounts, 1)
		w.bits(npostfix, 2)
		w.bits(ndirect>>npostfix, 4)
		w.bits(modeLSB6, 2)
		w.bits(modeUTF8, 2)
		// Literal context map: type 0 uses code 0 for every context;
		// type 1 code 1 after a lowercase vowel, whose UTF8 context
		// IDs are 56 to 59, and code 0 otherwise.
		w.count(2)
		cmapL := make([]int, 128)
		for ctx := 56; ctx < 60; ctx++ {
			cmapL[64+ctx] = 1
		}
		writeContextMap(w, 2, 0, cmapL, nil, false)
		// Distance context map, with the inverse move-to-front
		// transform: indices 1 1 1 1 0 0 1 0 give type 0 the codes
		// 1 0 1 0 and type 1 the codes 0 0 1 1.
		w.count(2)
		writeContextMap(w, 2, 0, []int{1, 1, 1, 1, 0, 0, 1, 0}, nil, true)
		cmapD := []int{1, 0, 1, 0, 0, 0, 1, 1}
		// Literal code 1 is 'X' alone, of no bits.
		lit := []testCode{w.fullCode(256), w.simpleCode(256, []int{'X'}, false)}
		ins := []testCode{w.fullCode(704), w.complexCode(reversed(fullLengths(704)), true)}
		dsize := 16 + ndirect + 48<<npostfix
		dst := []testCode{w.fullCode(dsize), w.complexCode(reversed(fullLengths(dsize)), false)}

		litType, insType, dstType := 0, 0, 0
		litLeft := 5
		literal := func(b byte) {
			if litLeft == 0 {
				w.symbol(litTypes, 1) // the next type
				litType = 1 - litType
				w.blockCount(litCounts, 4)
				litLeft = 4
			}
			litLeft--
			if litType == 1 {
				p1 := c.out[len(c.out)-1]
				if bytes.IndexByte([]byte("aeiou"), p1) >= 0 {
					c.out = append(c.out, 'X')
					return
				}
			}
			w.symbol(lit[0], int(b))
			c.out = append(c.out, b)
		}
		// Each command switches the insert-and-copy block type: type
		// code 3 is type 1, type code 1 the next, which wraps to 0.
		insSwitch := []int{3, 1, 3}
		command := func(i int, literals string, copyLength int, implicit bool) {
			if i > 0 {
				w.symbol(insTypes, insSwitch[i-1])
				insType = 1 - insType
				w.blockCount(insCounts, 1)
			}
			w.insertAndCopy(ins[insType], len(literals), copyLength, implicit)
			for j := range len(literals) {
				literal(literals[j])
			}
		}
		distance := func(i, copyLength, distance int) {
			if i > 0 {
				// Type code 0 is the type before the current one,
				// 1 at the start; type code 2 is type 0.
				w.symbol(dstTypes, []int{0, 2, 0}[i-1])
				dstType = 1 - dstType
				w.blockCount(dstCounts, 1)
			}
			code := dst[cmapD[4*dstType+distanceContext(copyLength)]]
			if distance <= ndirect {
				w.symbol(code, 15+distance)
			} else {
				dc, extra, n := distanceCodeOf(distance, npostfix, ndirect)
				w.symbol(code, dc)
				w.bits(extra, n)
			}
			c.repeat(copyLength, distance)
		}
		command(0, "hello world", 3, false)
		distance(0, 3, 6)
		command(1, "is ", 4, false)
		distance(1, 4, 3)
		command(2, "a test ", 2, false)
		distance(2, 2, 17)
		command(3, "ok", 9, false)
		distance(3, 9, 2)
		return c, w.bytes()
	}
	c, _ := write(1)
	c, data = write(len(c.out))
	return data, c.out
}

// TestDecodeErrors checks that malformed streams return a FormatError,
// truncated ones io.ErrUnexpectedEOF, and streams beyond the limit an
// UnsupportedError.
func TestDecodeErrors(t *testing.T) {
	var fe FormatError
	var ue UnsupportedError
	formatErr := func(err error) bool { return errors.As(err, &fe) }
	eof := func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }
	unsupported := func(err error) bool { return errors.As(err, &ue) }

	// command writes a meta-block of one prefix code in each category,
	// whose literals are all 'a', and one command, with a distance of
	// more than 0.
	command := func(mlen, insert, copyLength, distance int) []byte {
		dcode, extra, extraBits := distanceCodeOf(distance, 0, 0)
		w := &streamWriter{}
		w.windowBits(16)
		w.header(true, mlen, false)
		w.count(1)
		w.count(1)
		w.count(1)
		w.bits(0, 6)
		w.bits(0, 2)
		w.count(1)
		w.count(1)
		w.simpleCode(256, []int{'a'}, false)
		ins := w.fullCode(704)
		w.simpleCode(64, []int{dcode}, false)
		w.insertAndCopy(ins, insert, copyLength, false)
		w.bits(extra, extraBits)
		return w.bytes()
	}
	paddedHeader := func(padding byte) []byte {
		w := &streamWriter{}
		w.windowBits(16)
		w.header(false, 1, true)
		b := w.bytes()
		b[len(b)-1] |= padding
		b = append(b, 'x')
		w = &streamWriter{buf: b}
		w.lastEmpty()
		return w.bytes()
	}

	tr := trivial(randomBytes(1000, 1))
	for _, c := range []struct {
		name  string
		data  []byte
		limit int
		check func(error) bool
	}{
		{"empty input", nil, 10, eof},
		{"trailing byte", []byte{6, 0}, 10, formatErr},
		{"fill bits", []byte{6 | 0x80}, 10, formatErr},
		{"window bits 0010001", []byte{0x11, 0xff}, 10, formatErr},
		{"truncated", tr[:len(tr)-1], 1000, eof},
		{"truncated data", tr[:500], 1000, eof},
		{"limit", tr, 999, unsupported},
		{"padding before uncompressed data", paddedHeader(0x80), 10, formatErr},
		{"metadata reserved bit", func() []byte {
			w := &streamWriter{}
			w.windowBits(16)
			w.bool(true)
			w.bool(false)
			w.bits(3, 2)
			w.bits(1, 1)
			return w.bytes()
		}(), 10, formatErr},
		{"metadata length with a zero last byte", func() []byte {
			w := &streamWriter{}
			w.windowBits(16)
			w.bool(true)
			w.bool(false)
			w.bits(3, 2)
			w.bits(0, 1)
			w.bits(2, 2)
			w.bits(200, 16)
			return w.bytes()
		}(), 10, formatErr},
		{"meta-block length with a zero last nibble", func() []byte {
			w := &streamWriter{}
			w.windowBits(16)
			w.bool(false)
			w.bits(1, 2) // 5 nibbles
			w.bits(0xffff, 20)
			return w.bytes()
		}(), 1 << 20, formatErr},
		{"insert past the meta-block", command(3, 4, 2, 1), 10, formatErr},
		{"copy past the meta-block", command(6, 2, 5, 1), 10, formatErr},
		{"copy at the meta-block's end", command(7, 2, 5, 1), 10, func(err error) bool { return err == nil }},
		{"dictionary length 3", command(6, 2, 3, 3), 10, formatErr},
		{"dictionary length 25", command(30, 2, 25, 3), 30, formatErr},
		{"dictionary transform 121", command(20, 2, 4, 3+121<<10), 30, formatErr},
		{"dictionary transform 120", command(9, 2, 4, 3+120<<10), 30, func(err error) bool { return err == nil }},
		{"dictionary word past the meta-block", command(4, 1, 4, 2), 30, formatErr},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Decode(c.data, c.limit)
			if !c.check(err) {
				t.Errorf("err %v", err)
			}
			if err != nil && got != nil {
				t.Errorf("returned %d bytes with the error", len(got))
			}
		})
	}
}

// TestDecodeShortDistanceNotPositive decodes a distance code that
// resolves to 0, the last distance of 1 minus 1.
func TestDecodeShortDistanceNotPositive(t *testing.T) {
	w := &streamWriter{}
	w.windowBits(16)
	w.header(true, 8, false)
	w.count(1)
	w.count(1)
	w.count(1)
	w.bits(0, 6)
	w.bits(0, 2)
	w.count(1)
	w.count(1)
	w.simpleCode(256, []int{'a'}, false)
	ins := w.fullCode(704)
	dst := w.fullCode(64)
	w.insertAndCopy(ins, 2, 2, false)
	c, extra, n := distanceCodeOf(1, 0, 0)
	w.symbol(dst, c)
	w.bits(extra, n)
	w.insertAndCopy(ins, 0, 2, false)
	w.symbol(dst, 4) // the last distance, 1, minus 1
	_, err := Decode(w.bytes(), 10)
	var fe FormatError
	if !errors.As(err, &fe) {
		t.Errorf("err %v, want a FormatError", err)
	}
}

// TestDecodeLimit checks that Decode stops at the limit a stream that
// expands without end, and that the memory it allocates is bounded by
// the limit, and not by the lengths the stream claims.
func TestDecodeLimit(t *testing.T) {
	const n = 1 << 24
	data := expandStream(n)
	got, err := Decode(data, n)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n || cap(got) != n || got[n-1] != 'z' {
		t.Fatalf("%d bytes of capacity %d", len(got), cap(got))
	}
	if _, err := Decode(data, n-1); !errors.As(err, new(UnsupportedError)) {
		t.Errorf("limit of %d: err %v, want an UnsupportedError", n-1, err)
	}

	// The same header, with the stream cut after the first command,
	// allocates little.
	cut := data[:len(data)-1]
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err = Decode(cut, n)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut stream: err %v", err)
	}
	if a := after.TotalAlloc - before.TotalAlloc; a > 1<<20 {
		t.Errorf("a stream of %d bytes claiming %d allocated %d bytes", len(cut), n, a)
	}
}

// expandStream returns a stream of one meta-block of mlen bytes, 2 or
// more: a literal and a copy of the rest at distance 1, which takes a
// few bytes whatever mlen is.
func expandStream(mlen int) []byte {
	w := &streamWriter{}
	w.windowBits(24)
	w.header(true, mlen, false)
	w.count(1)
	w.count(1)
	w.count(1)
	w.bits(0, 6)
	w.bits(0, 2)
	w.count(1)
	w.count(1)
	w.simpleCode(256, []int{'z'}, false)
	ins := w.fullCode(704)
	w.simpleCode(64, []int{16}, false) // distance 1, one extra bit
	w.insertAndCopy(ins, 1, mlen-1, false)
	w.bits(0, 1)
	return w.bytes()
}
