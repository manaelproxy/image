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
	"io"
	"math/rand/v2"
	"slices"
	"testing"
)

// isFormatError reports whether err is a FormatError.
func isFormatError(err error) bool {
	var fe FormatError
	return errors.As(err, &fe)
}

// TestHybridUint checks the examples of HybridUintConfig in libjxl's
// lib/jxl/dec_ans.h, for split_exponent 4 and msb_in_token 2, and
// configurations with lsb_in_token, in both directions.
func TestHybridUint(t *testing.T) {
	c := hybridUint{splitExponent: 4, msbInToken: 2}
	for _, k := range []struct {
		v, token uint32
		n        uint
		raw      uint32
	}{
		{0, 0, 0, 0}, {15, 15, 0, 0}, {16, 16, 2, 0}, {17, 16, 2, 1}, {20, 17, 2, 0},
		{24, 18, 2, 0}, {28, 19, 2, 0}, {32, 20, 3, 0}, {65535, 63, 13, 0x1fff},
	} {
		token, n, raw := c.encode(k.v)
		if token != k.token || n != k.n || raw != k.raw {
			t.Errorf("%d: token %d, %d bits %b; want %d, %d bits %b", k.v, token, n, raw, k.token, k.n, k.raw)
		}
	}
	for _, c := range []hybridUint{
		{4, 2, 0}, {4, 1, 1}, {0, 0, 0}, {8, 0, 8}, {3, 0, 2}, {15, 0, 0}, {6, 3, 3},
	} {
		for _, v := range []uint32{0, 1, 7, 8, 100, 1 << 20, 1<<31 - 1, 1 << 31, 1<<32 - 1} {
			token, n, raw := c.encode(v)
			var w bitWriter
			w.u(n, uint64(raw))
			r := newBitReader(w.b)
			if got := c.value(r, token); got != v || r.err != nil || r.pos != uint64(n) {
				t.Errorf("%+v: %d read back as %d after %d bits, %v", c, v, got, r.pos, r.err)
			}
		}
	}
	// A token of more than 32 bits is malformed.
	r := newBitReader(make([]byte, 8))
	if (hybridUint{4, 2, 0}).value(r, 16+4*29); !isFormatError(r.err) {
		t.Errorf("value of 33 bits: %v", r.err)
	}
}

// TestHybridUintConfig reads the configurations of each alphabet back,
// and rejects one whose msb_in_token exceeds split_exponent.
func TestHybridUintConfig(t *testing.T) {
	for _, logAlpha := range []uint32{5, 6, 7, 8, 15} {
		for se := range uint32(1) << bitsLen(logAlpha) {
			for msb := uint32(0); msb <= se; msb++ {
				for lsb := uint32(0); msb+lsb <= se; lsb++ {
					c := hybridUint{se, msb, lsb}
					if se == logAlpha {
						c = hybridUint{splitExponent: se}
					}
					var w bitWriter
					w.hybridUint(c, logAlpha)
					r := newBitReader(w.b)
					if got := readHybridUint(r, logAlpha); got != c || r.err != nil {
						t.Fatalf("%+v for 2^%d: read %+v, %v", c, logAlpha, got, r.err)
					}
				}
			}
		}
	}
	for _, c := range []struct {
		name         string
		se, msb, lsb uint64
		msbN, lsbN   uint
		readLSB      bool
	}{
		{"msb_in_token above split_exponent", 4, 5, 0, 3, 0, false},
		{"msb_in_token + lsb_in_token above split_exponent", 5, 1, 7, 3, 3, true},
	} {
		var w bitWriter
		w.u(4, c.se)
		w.u(c.msbN, c.msb)
		if c.readLSB {
			w.u(c.lsbN, c.lsb)
		}
		r := newBitReader(w.b)
		if readHybridUint(r, 8); !isFormatError(r.err) {
			t.Errorf("%s: %v", c.name, r.err)
		}
	}
}

func bitsLen(v uint32) uint {
	n := uint(0)
	for ; v != 0; v >>= 1 {
		n++
	}
	return n
}

// TestInverseMoveToFront checks the example of Sneyers et al. 2025,
// Section 8.2.1.
func TestInverseMoveToFront(t *testing.T) {
	m := []uint8{0, 1, 2, 0, 0, 0, 3, 4, 5, 6, 7, 0, 0, 0, 8, 9, 10, 11, 12, 13, 14, 15, 0, 0, 0, 15, 0, 1, 1, 15, 1, 0, 0, 0, 3, 3, 0, 0, 0, 1, 4, 5, 6, 7, 5, 4, 8, 9}
	want := []uint8{0, 1, 2, 2, 2, 2, 3, 4, 5, 6, 7, 7, 7, 7, 8, 9, 10, 11, 12, 13, 14, 15, 15, 15, 15, 0, 0, 15, 0, 1, 0, 0, 0, 0, 14, 15, 15, 15, 15, 14, 13, 12, 11, 10, 15, 13, 9, 8}
	inverseMoveToFront(m)
	if !slices.Equal(m, want) {
		t.Errorf("got %v\nwant %v", m, want)
	}
	// The last index moves the last cluster to the front.
	m = []uint8{255, 255, 0}
	if inverseMoveToFront(m); !slices.Equal(m, []uint8{255, 254, 254}) {
		t.Errorf("index 255: got %v", m)
	}
}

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

// TestANSDistribution reads the special forms of distributions, as
// Sneyers et al. 2025, Section 8.2.2, describes them, the general form
// that the test encoder writes, and malformed ones.
func TestANSDistribution(t *testing.T) {
	read := func(write func(w *bitWriter)) ([]int32, error) {
		var w bitWriter
		write(&w)
		r := newBitReader(w.b)
		counts := readANSDistribution(r)
		if r.err == nil && r.pos != w.n {
			return counts, errors.New("bits left")
		}
		return counts, r.err
	}
	for _, c := range []struct {
		name  string
		write func(w *bitWriter)
		want  []int32
	}{
		{"one token", func(w *bitWriter) { w.u(2, 0b01); w.u8(5) }, []int32{0, 0, 0, 0, 0, 4096}},
		{"two tokens", func(w *bitWriter) { w.u(2, 0b11); w.u8(2); w.u8(0); w.u(12, 1000) }, []int32{3096, 0, 1000}},
		// Flat over 3 tokens: 4096 = 3 × 1365 + 1, the larger first.
		{"flat", func(w *bitWriter) { w.u(2, 0b10); w.u8(2) }, []int32{1366, 1365, 1365}},
		{"general", func(w *bitWriter) { w.ansDistribution([]int32{100, 0, 3000, 1, 995}) }, []int32{100, 0, 3000, 1, 995}},
		{"general, short", func(w *bitWriter) { w.ansDistribution([]int32{4000, 96}) }, []int32{4000, 96, 0}},
		// A run of 13: shift 0, 7 counts, the first 2^9 and then a run of
		// 4 + 1 more of it, and one omitted for the rest.
		{"run", func(w *bitWriter) {
			w.u(2, 0)
			w.u(1, 0) // shift 0
			w.u8(7 - 3)
			c := logCountCode[10]
			w.u(uint(c.length), uint64(c.bits))
			c = logCountCode[13]
			w.u(uint(c.length), uint64(c.bits))
			w.u8(1)
			c = logCountCode[12]
			w.u(uint(c.length), uint64(c.bits))
		}, []int32{512, 512, 512, 512, 512, 512, 4096 - 6*512}},
	} {
		got, err := read(c.write)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}

	for _, c := range []struct {
		name  string
		write func(w *bitWriter)
	}{
		{"same token twice", func(w *bitWriter) { w.u(2, 0b11); w.u8(2); w.u8(2); w.u(12, 1) }},
		{"shift 14", func(w *bitWriter) { w.u(2, 0); w.u(3, 0b111); w.u(3, 0b111); w.u8(0) }},
		{"counts above 2^12", func(w *bitWriter) {
			w.u(2, 0)
			w.u(1, 0)
			w.u8(0)
			for _, s := range []int{12, 12, 12} { // three counts of 2^11
				c := logCountCode[s]
				w.u(uint(c.length), uint64(c.bits))
			}
		}},
		{"run after the omitted count", func(w *bitWriter) {
			w.u(2, 0)
			w.u(1, 0)
			w.u8(5 - 3)
			for _, s := range []int{10, 13} {
				c := logCountCode[s]
				w.u(uint(c.length), uint64(c.bits))
			}
			w.u8(0)
		}},
	} {
		if _, err := read(c.write); !isFormatError(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// A distribution of more tokens than the alphabet.
	var w bitWriter
	w.u(2, 0b10)
	w.u8(32)
	r := newBitReader(w.b)
	if readANSDistributions(r, 1, 5); !isFormatError(r.err) {
		t.Errorf("33 tokens of 32: %v", r.err)
	}
}

// TestAliasTable checks that the alias table of a distribution gives
// each token as many slots as its count, with offsets 0 to its count -
// 1, and that a token of every slot leaves the ANS state as it is.
func TestAliasTable(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		logAlpha := uint32(5 + rng.IntN(4))
		counts := randomCounts(rng, 1+rng.IntN(1<<logAlpha))
		tab := newAliasTable(counts, logAlpha)
		seen := make([]map[uint32]bool, len(counts))
		for x := range uint32(ansTabSize) {
			tok, off, f := tab.lookup(x)
			if int(tok) >= len(counts) || int32(f) != counts[tok] || off >= f {
				t.Fatalf("%v: slot %d gives token %d, offset %d, count %d", counts, x, tok, off, f)
			}
			if seen[tok] == nil {
				seen[tok] = map[uint32]bool{}
			}
			if seen[tok][off] {
				t.Fatalf("%v: offset %d of token %d twice", counts, off, tok)
			}
			seen[tok][off] = true
		}
	}
	tab := newAliasTable([]int32{0, 0, ansTabSize}, 5)
	for x := range uint32(ansTabSize) {
		if tok, off, f := tab.lookup(x); tok != 2 || f != ansTabSize || off != x {
			t.Fatalf("slot %d: token %d, offset %d, count %d", x, tok, off, f)
		}
	}
}

// randomCounts returns n counts, at least 2, that sum to 2^12, none of
// 2^12, some 0.
func randomCounts(rng *rand.Rand, n int) []int32 {
	n = max(n, 2)
	for {
		counts := make([]int32, n)
		for range ansTabSize {
			if i := rng.IntN(n); rng.IntN(4) != 0 || i == 0 {
				counts[i]++
			} else {
				counts[rng.IntN(1+i/4)]++
			}
		}
		if slices.Max(counts) < ansTabSize {
			return counts
		}
	}
}

// TestSymbolsRoundTrip writes random streams with the test encoder, with
// ANS and prefix codes, several clusters and configurations, and decodes
// them back, checking the final ANS state.
func TestSymbolsRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for i := range 300 {
		c := &testCode{prefix: i%3 == 0, logAlphaSize: uint32(5 + rng.IntN(4))}
		clusters := 1 + rng.IntN(4)
		contexts := clusters + rng.IntN(4)
		c.contextMap = make([]uint8, contexts)
		for j := range c.contextMap {
			c.contextMap[j] = uint8(j % clusters)
		}
		logAlpha := c.logAlphaSize
		if c.prefix {
			logAlpha = 8
		}
		for range clusters {
			se := uint32(rng.IntN(int(logAlpha) + 1))
			msb := uint32(rng.IntN(int(se) + 1))
			lsb := uint32(rng.IntN(int(se-msb) + 1))
			c.configs = append(c.configs, hybridUint{se, msb, lsb})
			if !c.prefix {
				c.counts = append(c.counts, randomCounts(rng, 1+rng.IntN(1<<c.logAlphaSize)))
			}
		}
		// Values whose tokens the distributions give, from the hybrid
		// integer coding of the cluster of each context.
		var ctxs []int
		var syms []testSymbol
		for range rng.IntN(300) {
			ctx := rng.IntN(contexts)
			cl := c.contextMap[ctx]
			var v uint32
			for {
				v = rng.Uint32() >> rng.IntN(33)
				tok, _, _ := c.configs[cl].encode(v)
				if c.prefix && tok < 256 || !c.prefix && int(tok) < len(c.counts[cl]) && c.counts[cl][tok] > 0 {
					break
				}
			}
			ctxs = append(ctxs, ctx)
			syms = append(syms, testSymbol{cluster: cl, value: v})
		}
		var w bitWriter
		w.entropyCode(c)
		w.symbols(c, syms)
		r := newBitReader(w.b)
		code := readEntropyCode(r, contexts, false)
		if code == nil {
			t.Fatalf("stream %d: %v", i, r.err)
		}
		d := newSymbolDecoder(r, code, 0)
		for j, s := range syms {
			if got := d.readUint(r, ctxs[j]); got != s.value || r.err != nil {
				t.Fatalf("stream %d, symbol %d: %d, %v; want %d", i, j, got, r.err, s.value)
			}
		}
		if d.checkFinalState(r); r.err != nil || r.pos != w.n {
			t.Fatalf("stream %d: %v at bit %d of %d", i, r.err, r.pos, w.n)
		}
	}

	// A stream cut short ends in io.ErrUnexpectedEOF, and one decoded
	// short of its end has another final ANS state.
	c := &testCode{logAlphaSize: 5, configs: []hybridUint{{splitExponent: 4}}, counts: [][]int32{{1000, 3096}}, contextMap: []uint8{0}}
	var w bitWriter
	w.entropyCode(c)
	w.symbols(c, []testSymbol{{value: 1}, {value: 0}, {value: 1}, {value: 1}})
	r := newBitReader(w.b[:len(w.b)-3])
	if code := readEntropyCode(r, 1, false); code != nil {
		d := newSymbolDecoder(r, code, 0)
		for range 4 {
			d.readUint(r, 0)
		}
	}
	if r.err != io.ErrUnexpectedEOF {
		t.Errorf("stream cut short: %v", r.err)
	}
	r = newBitReader(w.b)
	d := newSymbolDecoder(r, readEntropyCode(r, 1, false), 0)
	d.readUint(r, 0)
	if d.checkFinalState(r); !isFormatError(r.err) {
		t.Errorf("final state after 1 of 4 symbols: %v", r.err)
	}
}

// TestLZ77 decodes copies: of the symbols before, longer than the
// distance, of zeros before the first symbol, limited to the symbols
// decoded, and at the special distances of a row width.
func TestLZ77(t *testing.T) {
	c := flatCode(1)
	c.lz77 = lz77Params{enabled: true, minSymbol: 224, minLength: 3, length: hybridUint{splitExponent: 4}}
	c.contextMap = []uint8{0, 0}
	copyOf := func(length, distance uint32) []testSymbol {
		return []testSymbol{
			{token: true, value: 224 + length - 3},
			{value: distance},
		}
	}
	decode := func(multiplier uint32, n int, syms ...testSymbol) []uint32 {
		t.Helper()
		var w bitWriter
		w.entropyCode(c)
		w.symbols(c, syms)
		r := newBitReader(w.b)
		code := readEntropyCode(r, 1, false)
		if code == nil {
			t.Fatal(r.err)
		}
		d := newSymbolDecoder(r, code, multiplier)
		var got []uint32
		for range n {
			got = append(got, d.readUint(r, 0))
		}
		if r.err != nil || r.pos != w.n {
			t.Fatalf("%v at bit %d of %d", r.err, r.pos, w.n)
		}
		return got
	}
	syms := []testSymbol{{value: 1}, {value: 2}, {value: 3}}
	// Distance code 1 is 2 back, as there are no special distances.
	syms = append(syms, copyOf(5, 1)...)
	syms = append(syms, testSymbol{value: 9})
	if got, want := decode(0, 9, syms...), []uint32{1, 2, 3, 2, 3, 2, 3, 2, 9}; !slices.Equal(got, want) {
		t.Errorf("copies: %v, want %v", got, want)
	}
	// Before the first symbol, a copy is of zeros; from far back, of the
	// first symbol.
	syms = append(copyOf(3, 0), testSymbol{value: 7})
	syms = append(syms, copyOf(4, 100)...)
	if got, want := decode(0, 8, syms...), []uint32{0, 0, 0, 7, 0, 0, 0, 7}; !slices.Equal(got, want) {
		t.Errorf("clamped copies: %v, want %v", got, want)
	}
	// With rows of 3, special distance 0 is a row back, 3 symbols, and
	// code 120 is the first distance past them, 1 back.
	syms = []testSymbol{{value: 1}, {value: 2}, {value: 3}, {value: 4}}
	syms = append(syms, copyOf(3, 0)...)
	syms = append(syms, copyOf(3, 120)...)
	if got, want := decode(3, 10, syms...), []uint32{1, 2, 3, 4, 2, 3, 4, 4, 4, 4}; !slices.Equal(got, want) {
		t.Errorf("special distances: %v, want %v", got, want)
	}

	// LZ77 is disallowed in the stream of a context map of 2 contexts.
	var w bitWriter
	w.bool(false) // not simple
	w.bool(false) // no MTF
	w.entropyCode(c)
	r := newBitReader(w.b)
	if readContextMap(r, make([]uint8, 2)); !isFormatError(r.err) {
		t.Errorf("LZ77 in a context map of 2: %v", r.err)
	}
}

// TestContextMap reads complex context maps, with and without
// move-to-front, and rejects maps that skip a cluster or exceed 255.
func TestContextMap(t *testing.T) {
	read := func(mtf bool, values ...uint32) ([]uint8, int, error) {
		var w bitWriter
		w.bool(false)
		w.bool(mtf)
		w.flatStream(1, values...)
		r := newBitReader(w.b)
		m := make([]uint8, len(values))
		n := readContextMap(r, m)
		return m, n, r.err
	}
	if m, n, err := read(false, 0, 2, 1, 2, 0); err != nil || n != 3 || !slices.Equal(m, []uint8{0, 2, 1, 2, 0}) {
		t.Errorf("complex map: %v, %d clusters, %v", m, n, err)
	}
	if m, n, err := read(true, 0, 2, 1, 2, 0); err != nil || n != 3 || !slices.Equal(m, []uint8{0, 2, 0, 1, 1}) {
		t.Errorf("complex map with MTF: %v, %d clusters, %v", m, n, err)
	}
	if _, _, err := read(false, 0, 2, 2); !isFormatError(err) {
		t.Errorf("map without cluster 1: %v", err)
	}
	// A cluster of 256, which the flat code gives as token 9 and 8 raw
	// bits in a configuration of split exponent 0.
	var w bitWriter
	w.bool(false)
	w.bool(false)
	c := flatCode(1)
	c.configs[0] = hybridUint{}
	w.entropyCode(c)
	w.symbols(c, []testSymbol{{value: 0}, {value: 256}})
	r := newBitReader(w.b)
	if readContextMap(r, make([]uint8, 2)); !isFormatError(r.err) {
		t.Errorf("cluster 256: %v", r.err)
	}
}

// TestLehmer decodes Lehmer codes against the definition: each number is
// the index of the next element among those left.
func TestLehmer(t *testing.T) {
	if got := decodeLehmer([]uint32{2, 0, 1, 0}); !slices.Equal(got, []uint32{2, 0, 3, 1}) {
		t.Errorf("got %v", got)
	}
	rng := rand.New(rand.NewPCG(7, 8))
	for range 100 {
		n := 1 + rng.IntN(300)
		code := make([]uint32, n)
		left := make([]uint32, n)
		for i := range left {
			left[i] = uint32(i)
		}
		want := make([]uint32, n)
		for i := range code {
			code[i] = uint32(rng.IntN(n - i))
			want[i] = left[code[i]]
			left = slices.Delete(left, int(code[i]), int(code[i])+1)
		}
		if got := decodeLehmer(code); !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", code, got, want)
		}
	}
}

// TestReadPermutation reads permutations, with numbers left out as zeros,
// and rejects one whose numbers exceed the elements left.
func TestReadPermutation(t *testing.T) {
	read := func(n uint64, values ...uint32) ([]uint32, error) {
		var w bitWriter
		w.flatStream(permutationContexts, values...)
		r := newBitReader(w.b)
		return readPermutation(r, n), r.err
	}
	if got, err := read(5, 2, 3, 1); err != nil || !slices.Equal(got, []uint32{3, 1, 0, 2, 4}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := read(3, 0); err != nil || !slices.Equal(got, []uint32{0, 1, 2}) {
		t.Errorf("identity: %v, %v", got, err)
	}
	for _, c := range [][]uint32{{4}, {2, 0, 2}, {3, 0, 0, 1}} {
		if _, err := read(3, c...); !isFormatError(err) {
			t.Errorf("%v: %v", c, err)
		}
	}
}
