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
	"math"
	"math/bits"
)

// Entropy-coded streams (Sneyers et al. 2025, Section 8). Every stream
// starts with its entropy code: the LZ77 parameters, a context map from
// the contexts that its user defines to clusters, and for each cluster a
// configuration of hybrid integer coding and either a prefix code or an
// ANS distribution (Section 8.2.2). Then come the symbols, each a token
// coded with the cluster of its context followed by raw bits. The order
// in which the entropy code is read is that of DecodeHistograms in
// libjxl's lib/jxl/dec_ans.cc, and the symbols are decoded as
// ANSSymbolReader::ReadHybridUintClusteredInlined in lib/jxl/dec_ans.h
// decodes them.
//
// The readers below take the bitReader of the stream and record errors
// in it, as the header parsers do: a malformed stream records a
// FormatError, and one that ends early io.ErrUnexpectedEOF.

const (
	// ansLogTabSize is the precision of ANS distributions: they sum to
	// 2^12 (Section 8.1.3; ANS_LOG_TAB_SIZE in lib/jxl/ans_params.h).
	ansLogTabSize = 12
	ansTabSize    = 1 << ansLogTabSize

	// ansFinalState is the state that an ANS encoder starts from, so
	// that it is the state after the last symbol of a stream is decoded
	// (Section 8.1.3; ANS_SIGNATURE in lib/jxl/ans_params.h).
	ansFinalState = 0x130000

	// maxPrefixBits is the longest prefix code, and log2 of the largest
	// alphabet of prefix coding (Section 8; PREFIX_MAX_BITS in
	// lib/jxl/ans_params.h).
	maxPrefixBits = 15

	// maxClusters bounds the clusters of a context map: their indices are
	// bytes (Section 8.2.1; kMaxClusters in lib/jxl/dec_context_map.cc).
	maxClusters = 256

	// lz77WindowSize is the number of symbols an LZ77 copy reaches back
	// (Section 8.1.4; kWindowSize in lib/jxl/dec_ans.h).
	lz77WindowSize = 1 << 20
)

// u8 reads U8(), a number from 0 to 255 in 1 to 11 bits: 0 after a zero
// bit, otherwise 2^n + u(n) for a 3-bit n (Section 8.2.2;
// DecodeVarLenUint8 in lib/jxl/dec_ans.cc).
func (r *bitReader) u8() uint32 {
	if !r.bool() {
		return 0
	}
	n := r.u(3)
	return 1<<n + r.u(uint(n))
}

// u16 reads the 16-bit counterpart of U8(), with a 4-bit n, which gives
// the size of the alphabet of a prefix code (Section 8.2.2;
// DecodeVarLenUint16 in lib/jxl/dec_ans.cc).
func (r *bitReader) u16() uint32 {
	if !r.bool() {
		return 0
	}
	n := r.u(4)
	return 1<<n + r.u(uint(n))
}

// hybridUint is a configuration of hybrid integer coding (Section 8.1;
// HybridUintConfig in lib/jxl/dec_ans.h). A token below
// 2^splitExponent is the value itself. A larger token gives the position
// of the leading 1 bit of the value, the msbInToken bits after it and its
// lsbInToken lowest bits; the bits between them follow the token raw.
type hybridUint struct {
	splitExponent, msbInToken, lsbInToken uint32
}

// readHybridUint reads a configuration for an alphabet of at most
// 2^logAlphaSize tokens, as DecodeUintConfig in lib/jxl/dec_ans.cc does:
// each field in as many bits as the values it can take need. libjxl
// does not bound splitExponent by logAlphaSize, and nor does this.
func readHybridUint(r *bitReader, logAlphaSize uint32) hybridUint {
	c := hybridUint{splitExponent: r.u(uint(bits.Len32(logAlphaSize)))}
	if c.splitExponent != logAlphaSize {
		c.msbInToken = r.u(uint(bits.Len32(c.splitExponent)))
		if c.msbInToken > c.splitExponent {
			r.invalid("hybrid integer configuration with msb_in_token %d above split_exponent %d", c.msbInToken, c.splitExponent)
			return hybridUint{}
		}
		c.lsbInToken = r.u(uint(bits.Len32(c.splitExponent - c.msbInToken)))
		if c.msbInToken+c.lsbInToken > c.splitExponent {
			r.invalid("hybrid integer configuration with msb_in_token %d and lsb_in_token %d above split_exponent %d", c.msbInToken, c.lsbInToken, c.splitExponent)
			return hybridUint{}
		}
	}
	return c
}

// value reads the raw bits that follow token and returns the integer
// they stand for (Section 8.1; ReadHybridUintConfig in
// lib/jxl/dec_ans.h). An integer of more than 32 bits is malformed:
// libjxl's decoder calls such a stream invalid, but masks the number of
// raw bits rather than report it.
func (c hybridUint) value(r *bitReader, token uint32) uint32 {
	split := uint32(1) << c.splitExponent
	if token < split {
		return token
	}
	inToken := c.msbInToken + c.lsbInToken
	n := uint64(c.splitExponent-inToken) + uint64((token-split)>>inToken)
	if n+uint64(inToken) > 31 {
		r.invalid("hybrid integer token %d of more than 32 bits", token)
		return 0
	}
	low := token & (1<<c.lsbInToken - 1)
	high := 1<<c.msbInToken | token>>c.lsbInToken&(1<<c.msbInToken-1)
	return (high<<n|r.u(uint(n)))<<c.lsbInToken | low
}

// lz77Params are the LZ77 parameters of a stream (Section 8.1.4;
// LZ77Params::VisitFields in lib/jxl/dec_ans.cc for their coding). A
// token from minSymbol up is a copy of minLength plus the value of the
// token in the length configuration, from a distance coded in a context
// of its own after those of the stream.
type lz77Params struct {
	enabled              bool
	minSymbol, minLength uint32
	length               hybridUint
}

var (
	lz77MinSymbolDist = [4]dist{val(224), val(512), val(4096), bitsOffset(15, 8)}
	lz77MinLengthDist = [4]dist{val(3), val(4), bitsOffset(2, 5), bitsOffset(8, 9)}
)

// entropyCode is the entropy code of a stream, read by readEntropyCode.
type entropyCode struct {
	lz77 lz77Params
	// contextMap gives the cluster of each context, the context of LZ77
	// distances last when LZ77 is enabled.
	contextMap []uint8
	// usePrefix selects prefix codes, in prefix, over ANS
	// distributions, in ans; configs is the hybrid integer configuration
	// of each cluster.
	usePrefix    bool
	logAlphaSize uint32
	configs      []hybridUint
	prefix       []prefixCode
	ans          []aliasTable
}

// readEntropyCode reads the entropy code of a stream with numContexts
// contexts (Section 8.2.2; DecodeHistograms in lib/jxl/dec_ans.cc), and
// returns nil when it records an error. A stream that enables LZ77 has a
// context more, for distances, which a stream told to disallow LZ77 must
// not have.
//
// numContexts is fixed by the user of the stream, which bounds it. The
// clusters are at most 256, and each prefix code or ANS distribution is
// bounded by the largest alphabet, 2^15 or 2^8 tokens, as in libjxl.
func readEntropyCode(r *bitReader, numContexts int, disallowLZ77 bool) *entropyCode {
	c := new(entropyCode)
	if c.lz77.enabled = r.bool(); c.lz77.enabled {
		c.lz77.minSymbol = r.u32(lz77MinSymbolDist)
		c.lz77.minLength = r.u32(lz77MinLengthDist)
		c.lz77.length = readHybridUint(r, 8)
		numContexts++
		if disallowLZ77 {
			r.invalid("LZ77 in the stream of a context map of two contexts or fewer")
		}
	}
	if r.err != nil {
		return nil
	}
	c.contextMap = make([]uint8, numContexts)
	numClusters := 1
	if numContexts > 1 {
		numClusters = readContextMap(r, c.contextMap)
		if r.err != nil {
			return nil
		}
	}

	// Section 8.2.2: the choice of prefix codes or ANS, with the largest
	// alphabet of ANS, and the configurations of the clusters.
	if c.usePrefix = r.bool(); c.usePrefix {
		c.logAlphaSize = maxPrefixBits
	} else {
		c.logAlphaSize = 5 + r.u(2)
	}
	c.configs = make([]hybridUint, numClusters)
	for i := range c.configs {
		c.configs[i] = readHybridUint(r, c.logAlphaSize)
	}
	if r.err != nil {
		return nil
	}
	if c.usePrefix {
		c.prefix = readPrefixCodes(r, numClusters)
	} else {
		c.ans = readANSDistributions(r, numClusters, c.logAlphaSize)
	}
	if r.err != nil {
		return nil
	}
	return c
}

// readContextMap reads the context map m (Section 8.2.1; DecodeContextMap
// in lib/jxl/dec_context_map.cc) and returns the number of clusters,
// which must each have a context.
func readContextMap(r *bitReader, m []uint8) int {
	if r.bool() {
		// Simple clustering: 0 to 3 bits for each context.
		n := uint(r.u(2))
		for i := range m {
			m[i] = uint8(r.u(n))
		}
	} else {
		// Complex clustering: an entropy-coded stream of one context, in
		// which LZ77 is disallowed when the map has two contexts or fewer,
		// so that the recursion ends, and an optional move-to-front
		// transform.
		mtf := r.bool()
		code := readEntropyCode(r, 1, len(m) <= 2)
		if code == nil {
			return 0
		}
		d := newSymbolDecoder(r, code, 0)
		for i := range m {
			v := d.readUint(r, 0)
			if r.err != nil {
				return 0
			}
			if v >= maxClusters {
				r.invalid("cluster %d in a context map", v)
				return 0
			}
			m[i] = uint8(v)
		}
		d.checkFinalState(r)
		if mtf {
			inverseMoveToFront(m)
		}
	}
	if r.err != nil {
		return 0
	}
	// Every cluster up to the largest has a context
	// (VerifyContextMap in lib/jxl/dec_context_map.cc).
	var seen [maxClusters]bool
	n := 0
	for _, v := range m {
		seen[v] = true
		n = max(n, int(v)+1)
	}
	for v := range n {
		if !seen[v] {
			r.invalid("context map without a context for cluster %d", v)
			return 0
		}
	}
	return n
}

// inverseMoveToFront undoes the move-to-front transform of a context map
// (Section 8.2.1; InverseMoveToFrontTransform in
// lib/jxl/inverse_mtf-inl.h): each value is an index into a list of the
// clusters, initially in order, and the cluster it selects moves to the
// front of the list.
func inverseMoveToFront(m []uint8) {
	var list [maxClusters]uint8
	for i := range list {
		list[i] = uint8(i)
	}
	for i, b := range m {
		index := int(b)
		v := list[index]
		copy(list[1:index+1], list[:index])
		list[0] = v
		m[i] = v
	}
}

// specialDistances are the first 120 LZ77 distance codes when the stream
// has a distance multiplier: code i stands for the symbol dx columns
// before and dy rows above the next one, in rows of the multiplier
// (Sneyers et al. 2025, Section 8.1.5). They are the distance map of
// lossless WebP, RFC 9649, Section 3.6.2.2.1, in the same order, as
// kSpecialDistances in lib/jxl/dec_ans.h also gives them.
var specialDistances = [120][2]int8{
	{0, 1}, {1, 0}, {1, 1}, {-1, 1}, {0, 2}, {2, 0}, {1, 2}, {-1, 2},
	{2, 1}, {-2, 1}, {2, 2}, {-2, 2}, {0, 3}, {3, 0}, {1, 3}, {-1, 3},
	{3, 1}, {-3, 1}, {2, 3}, {-2, 3}, {3, 2}, {-3, 2}, {0, 4}, {4, 0},
	{1, 4}, {-1, 4}, {4, 1}, {-4, 1}, {3, 3}, {-3, 3}, {2, 4}, {-2, 4},
	{4, 2}, {-4, 2}, {0, 5}, {3, 4}, {-3, 4}, {4, 3}, {-4, 3}, {5, 0},
	{1, 5}, {-1, 5}, {5, 1}, {-5, 1}, {2, 5}, {-2, 5}, {5, 2}, {-5, 2},
	{4, 4}, {-4, 4}, {3, 5}, {-3, 5}, {5, 3}, {-5, 3}, {0, 6}, {6, 0},
	{1, 6}, {-1, 6}, {6, 1}, {-6, 1}, {2, 6}, {-2, 6}, {6, 2}, {-6, 2},
	{4, 5}, {-4, 5}, {5, 4}, {-5, 4}, {3, 6}, {-3, 6}, {6, 3}, {-6, 3},
	{0, 7}, {7, 0}, {1, 7}, {-1, 7}, {5, 5}, {-5, 5}, {7, 1}, {-7, 1},
	{4, 6}, {-4, 6}, {6, 4}, {-6, 4}, {2, 7}, {-2, 7}, {7, 2}, {-7, 2},
	{3, 7}, {-3, 7}, {7, 3}, {-7, 3}, {5, 6}, {-5, 6}, {6, 5}, {-6, 5},
	{8, 0}, {4, 7}, {-4, 7}, {7, 4}, {-7, 4}, {8, 1}, {8, 2}, {6, 6},
	{-6, 6}, {8, 3}, {5, 7}, {-5, 7}, {7, 5}, {-7, 5}, {8, 4}, {6, 7},
	{-6, 7}, {7, 6}, {-7, 6}, {8, 5}, {7, 7}, {-7, 7}, {8, 6}, {8, 7},
}

// symbolDecoder decodes the symbols of a stream with its entropy code:
// the ANS state, shared by its contexts, and the LZ77 window and the copy
// in progress.
type symbolDecoder struct {
	code  *entropyCode
	state uint32
	// distanceMultiplier is the row width of the special distances, or 0
	// for a stream without them.
	distanceMultiplier uint32

	// window holds the last symbols decoded, up to lz77WindowSize of
	// them, once LZ77 is enabled; it grows with the stream, so that what
	// it takes is bounded by what was decoded.
	window     []uint32
	numDecoded uint64
	copyPos    uint64
	numToCopy  uint64
}

// newSymbolDecoder starts decoding the symbols that follow an entropy
// code. With ANS the stream starts with the 32-bit state (Section 8.1.3;
// the ANSSymbolReader constructor in lib/jxl/dec_ans.cc); prefix codes
// have none, and the state is left at the final state.
func newSymbolDecoder(r *bitReader, code *entropyCode, distanceMultiplier uint32) *symbolDecoder {
	d := &symbolDecoder{code: code, state: ansFinalState, distanceMultiplier: distanceMultiplier}
	if !code.usePrefix {
		d.state = r.u(32)
	}
	return d
}

// checkFinalState records a FormatError unless the ANS state is the one
// the encoder started from, which it must be after the last symbol
// (Section 8.1.3; ANSSymbolReader::CheckANSFinalState in
// lib/jxl/dec_ans.h).
func (d *symbolDecoder) checkFinalState(r *bitReader) {
	if r.err == nil && d.state != ansFinalState {
		r.invalid("final ANS state 0x%x", d.state)
	}
}

// token decodes the next token of cluster c.
func (d *symbolDecoder) token(r *bitReader, c uint8) uint32 {
	if d.code.usePrefix {
		return d.code.prefix[c].decode(r)
	}
	// rANS with an alias table (Section 8.1.3;
	// ANSSymbolReader::ReadSymbolANSWithoutRefill in lib/jxl/dec_ans.h):
	// the low 12 bits of the state select the token, the state then
	// moves by its frequency and offset, and it takes 16 more bits when
	// it falls below 2^16.
	s, offset, freq := d.code.ans[c].lookup(d.state & (ansTabSize - 1))
	d.state = freq*(d.state>>ansLogTabSize) + offset
	if d.state < 1<<16 {
		d.state = d.state<<16 | r.u(16)
	}
	return s
}

// readUint decodes the next integer of the stream, in context ctx.
func (d *symbolDecoder) readUint(r *bitReader, ctx int) uint32 {
	c := d.code
	if !c.lz77.enabled {
		cluster := c.contextMap[ctx]
		return c.configs[cluster].value(r, d.token(r, cluster))
	}
	if d.numToCopy == 0 {
		cluster := c.contextMap[ctx]
		token := d.token(r, cluster)
		if token < c.lz77.minSymbol {
			v := c.configs[cluster].value(r, token)
			d.push(v)
			return v
		}
		d.startCopy(r, token-c.lz77.minSymbol)
		if r.err != nil {
			return 0
		}
	}
	// A copy from before the first symbol, which a distance of 0 makes,
	// copies zeros (ReadHybridUintClusteredInlined in lib/jxl/dec_ans.h
	// clears its window for it).
	var v uint32
	if d.copyPos < d.numDecoded {
		v = d.window[d.copyPos%lz77WindowSize]
	}
	d.copyPos++
	d.numToCopy--
	d.push(v)
	return v
}

// startCopy reads the length and the distance of an LZ77 copy whose
// length token is lengthToken (Sections 8.1.4 and 8.1.5;
// ReadHybridUintClusteredInlined in lib/jxl/dec_ans.h). A distance is
// limited to the symbols decoded and to the window, as libjxl limits it.
func (d *symbolDecoder) startCopy(r *bitReader, lengthToken uint32) {
	c := d.code
	length := uint64(c.lz77.length.value(r, lengthToken)) + uint64(c.lz77.minLength)
	if length > math.MaxUint32 {
		// libjxl's decoder stops on the overflow of this sum in 32 bits.
		r.invalid("LZ77 length %d of more than 32 bits", length)
		return
	}
	cluster := c.contextMap[len(c.contextMap)-1]
	code := uint64(c.configs[cluster].value(r, d.token(r, cluster)))
	var distance uint64
	if d.distanceMultiplier != 0 && code < uint64(len(specialDistances)) {
		o := specialDistances[code]
		distance = uint64(max(int64(o[0])+int64(d.distanceMultiplier)*int64(o[1]), 1))
	} else {
		if d.distanceMultiplier != 0 {
			code -= uint64(len(specialDistances))
		}
		distance = code + 1
	}
	distance = min(distance, d.numDecoded, lz77WindowSize)
	d.copyPos = d.numDecoded - distance
	d.numToCopy = length
}

// push adds v to the window.
func (d *symbolDecoder) push(v uint32) {
	if len(d.window) < lz77WindowSize {
		d.window = append(d.window, v)
	} else {
		d.window[d.numDecoded%lz77WindowSize] = v
	}
	d.numDecoded++
}
