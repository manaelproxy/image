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
	"encoding/binary"
	"math/bits"
	"slices"
)

// This file writes entropy-coded streams for the tests, from the
// description of Sneyers et al. 2025, Section 8, and the decoder's
// reading of it. It writes only what the tests need: simple context
// maps, prefix codes of 256 tokens of 8 bits each, and ANS
// distributions in their general form at full precision.

// u8 writes v as U8() codes it.
func (w *bitWriter) u8(v uint32) {
	if v == 0 {
		w.bool(false)
		return
	}
	n := uint(bits.Len32(v) - 1)
	w.bool(true)
	w.u(3, uint64(n))
	w.u(n, uint64(v-1<<n))
}

// u16 writes v as the 16-bit counterpart of U8().
func (w *bitWriter) u16(v uint32) {
	if v == 0 {
		w.bool(false)
		return
	}
	n := uint(bits.Len32(v) - 1)
	w.bool(true)
	w.u(4, uint64(n))
	w.u(n, uint64(v-1<<n))
}

// encode splits v into a token and its raw bits, the inverse of value.
func (c hybridUint) encode(v uint32) (token uint32, n uint, raw uint32) {
	split := uint32(1) << c.splitExponent
	if v < split {
		return v, 0, 0
	}
	e := uint32(bits.Len32(v) - 1)
	m := v - 1<<e
	token = split + (e-c.splitExponent)<<(c.msbInToken+c.lsbInToken) +
		(m>>(e-c.msbInToken))<<c.lsbInToken + m&(1<<c.lsbInToken-1)
	n = uint(e - c.msbInToken - c.lsbInToken)
	return token, n, v >> c.lsbInToken & (1<<n - 1)
}

// hybridUint writes the configuration c for an alphabet of
// 2^logAlphaSize tokens.
func (w *bitWriter) hybridUint(c hybridUint, logAlphaSize uint32) {
	w.u(uint(bits.Len32(logAlphaSize)), uint64(c.splitExponent))
	if c.splitExponent != logAlphaSize {
		w.u(uint(bits.Len32(c.splitExponent)), uint64(c.msbInToken))
		w.u(uint(bits.Len32(c.splitExponent-c.msbInToken)), uint64(c.lsbInToken))
	}
}

// testCode is an entropy code for the tests to write.
type testCode struct {
	lz77 lz77Params
	// contextMap is written as a simple context map, so its clusters are
	// at most 8.
	contextMap []uint8
	// prefix selects prefix codes of 256 tokens, each coded in 8 bits as
	// itself; otherwise counts holds the ANS distribution of each
	// cluster.
	prefix       bool
	logAlphaSize uint32
	configs      []hybridUint
	counts       [][]int32
}

// entropyCode writes c, for as many contexts as c.contextMap has,
// less the context of distances when LZ77 is enabled.
func (w *bitWriter) entropyCode(c *testCode) {
	w.bool(c.lz77.enabled)
	if c.lz77.enabled {
		w.u32(lz77MinSymbolDist, c.lz77.minSymbol)
		w.u32(lz77MinLengthDist, c.lz77.minLength)
		w.hybridUint(c.lz77.length, 8)
	}
	if len(c.contextMap) > 1 {
		w.bool(true) // simple
		n := uint(bits.Len8(slices.Max(c.contextMap)))
		w.u(2, uint64(n))
		for _, v := range c.contextMap {
			w.u(n, uint64(v))
		}
	}
	w.bool(c.prefix)
	logAlphaSize := uint32(maxPrefixBits)
	if !c.prefix {
		logAlphaSize = c.logAlphaSize
		w.u(2, uint64(logAlphaSize-5))
	}
	for _, cfg := range c.configs {
		w.hybridUint(cfg, logAlphaSize)
	}
	if c.prefix {
		for range c.configs {
			w.u16(255)
		}
		for range c.configs {
			w.flatPrefixCode()
		}
		return
	}
	for _, counts := range c.counts {
		w.ansDistribution(counts)
	}
}

// flatPrefixCode writes a complex prefix code of 256 symbols of 8 bits:
// its code length code has a single length, that of 8, and so codes each
// length in no bits; the lengths end when the 256th fills the code.
func (w *bitWriter) flatPrefixCode() {
	w.u(2, 0) // HSKIP 0
	// The lengths in codeLengthOrder up to 8 are 0, as 0 0; 8 has length
	// 1, as 1 1 1 0, and the 7 after it 0.
	for _, s := range codeLengthOrder {
		if s == 8 {
			w.u(4, 0b0111)
		} else {
			w.u(2, 0)
		}
	}
}

// prefixSymbol writes token in the code of flatPrefixCode, whose
// canonical code is the token itself, most significant bit first.
func (w *bitWriter) prefixSymbol(token uint32) {
	if token > 255 {
		panic("token outside the flat prefix code")
	}
	w.u(8, uint64(bits.Reverse8(uint8(token))))
}

// ansDistribution writes counts, which sum to 2^12 with none of 2^12, in
// the general form with a shift of 13, which gives each count exactly.
func (w *bitWriter) ansDistribution(counts []int32) {
	w.bool(false) // not one or two tokens
	w.bool(false) // not flat
	w.u(3, 0b111) // 3 bits for the shift, which is 14 - 1
	w.u(3, 0b110)
	length := max(len(counts), 3)
	w.u8(uint32(length - 3))
	logs := make([]int, length)
	omit, best := -1, -2
	for i := range logs {
		logs[i] = -1
		if i < len(counts) && counts[i] > 0 {
			logs[i] = bits.Len32(uint32(counts[i])) - 1
		}
		if logs[i] > best {
			omit, best = i, logs[i]
		}
	}
	for _, l := range logs {
		c := logCountCode[l+1]
		w.u(uint(c.length), uint64(c.bits))
	}
	for i, l := range logs {
		if i != omit && l > 0 {
			w.u(uint(l), uint64(counts[i]-1<<l))
		}
	}
}

// testSymbol is a symbol of a stream for the tests: a value coded in
// the configuration of its cluster, or with token set, a token written
// as it is, with raw bits n bits of raw, for LZ77 copies.
type testSymbol struct {
	cluster uint8
	value   uint32
	token   bool
	n       uint
	raw     uint32
}

// symbols writes the symbols of a stream with entropy code c.
func (w *bitWriter) symbols(c *testCode, syms []testSymbol) {
	tokens := make([]uint32, len(syms))
	ns := make([]uint, len(syms))
	raws := make([]uint32, len(syms))
	for i, s := range syms {
		if s.token {
			tokens[i], ns[i], raws[i] = s.value, s.n, s.raw
		} else {
			tokens[i], ns[i], raws[i] = c.configs[s.cluster].encode(s.value)
		}
	}
	if c.prefix {
		for i := range syms {
			w.prefixSymbol(tokens[i])
			w.u(ns[i], uint64(raws[i]))
		}
		return
	}

	// ANS codes the tokens in reverse, from the final state, and the
	// decoder reads the 16 bits the encoder outputs before coding a token
	// after it decodes the token.
	tables := make([]aliasTable, len(c.counts))
	slots := make([][][]uint32, len(c.counts))
	for i, counts := range c.counts {
		tables[i] = newAliasTable(counts, c.logAlphaSize)
		slots[i] = make([][]uint32, len(tables[i].counts))
		for tok, n := range tables[i].counts {
			slots[i][tok] = make([]uint32, n)
		}
		for x := range uint32(ansTabSize) {
			tok, off, _ := tables[i].lookup(x)
			slots[i][tok][off] = x
		}
	}
	x := uint32(ansFinalState)
	words := make([]int32, len(syms))
	for i := len(syms) - 1; i >= 0; i-- {
		cl, tok := syms[i].cluster, tokens[i]
		f := uint32(tables[cl].counts[tok])
		words[i] = -1
		if x >= f<<20 {
			words[i] = int32(x & 0xffff)
			x >>= 16
		}
		x = (x/f)<<ansLogTabSize + slots[cl][tok][x%f]
	}
	w.u(32, uint64(x))
	for i := range syms {
		if words[i] >= 0 {
			w.u(16, uint64(words[i]))
		}
		w.u(ns[i], uint64(raws[i]))
	}
}

// flatCode is an entropy code of one cluster of flat prefix codes in
// which a value below 2^15 is its own token, for numContexts contexts.
func flatCode(numContexts int) *testCode {
	return &testCode{
		contextMap: make([]uint8, numContexts),
		prefix:     true,
		configs:    []hybridUint{{splitExponent: maxPrefixBits}},
	}
}

// flatStream writes values, each below 256, as a stream of flatCode.
func (w *bitWriter) flatStream(numContexts int, values ...uint32) {
	c := flatCode(numContexts)
	w.entropyCode(c)
	syms := make([]testSymbol, len(values))
	for i, v := range values {
		syms[i].value = v
	}
	w.symbols(c, syms)
}

// encodeICC returns the stream bytes of profile in the simplest form
// that the ICC scheme has: its sizes, the difference of the header from
// its prediction, and the rest of the profile inserted as it is.
func encodeICC(profile []byte) []byte {
	var cmds, data []byte
	header := iccHeaderPrediction
	binary.BigEndian.PutUint32(header[:], uint32(len(profile)))
	for i := range min(len(profile), iccHeaderSize) {
		predictICCHeader(&header, profile[:i])
		data = append(data, profile[i]-header[i])
	}
	if len(profile) > iccHeaderSize {
		cmds = append(cmds, 0, iccInsert)
		cmds = binary.AppendUvarint(cmds, uint64(len(profile)-iccHeaderSize))
		data = append(data, profile[iccHeaderSize:]...)
	}
	enc := binary.AppendUvarint(nil, uint64(len(profile)))
	enc = binary.AppendUvarint(enc, uint64(len(cmds)))
	return append(append(enc, cmds...), data...)
}

// icc writes the stream of profile.
func (w *bitWriter) icc(profile []byte) {
	w.iccStream(encodeICC(profile))
}

// iccStream writes enc as the stream of an ICC profile.
func (w *bitWriter) iccStream(enc []byte) {
	w.u64(uint64(len(enc)))
	values := make([]uint32, len(enc))
	for i, b := range enc {
		values[i] = uint32(b)
	}
	w.flatStream(iccContexts, values...)
}

// permutation writes perm, a permutation of its indices, as a Lehmer
// code with every number given.
func (w *bitWriter) permutation(perm []uint32) {
	left := make([]uint32, len(perm))
	for i := range left {
		left[i] = uint32(i)
	}
	code := []uint32{uint32(len(perm))}
	for _, p := range perm {
		i := slices.Index(left, p)
		code = append(code, uint32(i))
		left = slices.Delete(left, i, i+1)
	}
	w.flatStream(permutationContexts, code...)
}
