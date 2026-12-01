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
	"fmt"
	"math"
	"math/bits"
	"slices"
)

// The entropy encoder writes the streams that entropy.go reads (Sneyers
// et al. 2025, Section 8), for the Modular and VarDCT encoders and for
// the ICC profile and the permutation of a table of contents. Its user
// gives every symbol of a stream at once, each a value and the context
// it is coded in, and the encoder makes every choice that the format
// leaves to it:
//
//   - LZ77 copies, found by a single greedy pass (see findCopies), if
//     the user allows them and the stream with them is smaller, counted
//     exactly, than the stream without.
//   - The clusters of the contexts, ranges of them fixed by their indices,
//     as many as make the stream smallest, counted exactly (see
//     groupContexts), and how the context map is written: simply, or as a
//     stream of its own with or without move-to-front, whichever is
//     smallest.
//   - A hybrid integer configuration for each cluster, the one that
//     codes its values in the fewest bits by the entropy of its tokens.
//   - Prefix codes or ANS distributions, whichever makes the stream
//     smaller, counted exactly.
//
// The encoder chooses by the exact size of what it writes, or estimates
// it by the Shannon entropy of the tokens, and no choice is revisited
// once a later one is made. It is written from the description of the
// format in the article and the reading of it in entropy.go, ans.go and
// prefix.go; libjxl's encoder, lib/jxl/enc_ans.cc and
// lib/jxl/enc_cluster.cc, makes choices of the same kind in other ways,
// and was not followed.

// entropySymbol is a value of a stream and the context it is coded in.
type entropySymbol struct {
	ctx   uint32
	value uint32
}

// entropyOptions are what the user of a stream allows the encoder.
type entropyOptions struct {
	// lz77 allows LZ77 copies.
	lz77 bool
	// distanceMultiplier is the row width of the special distances that
	// the user's decoder applies, or 0 for a stream without them.
	distanceMultiplier uint32
}

// errNoContexts is returned for a stream of no contexts.
var errNoContexts = errors.New("jxl: entropy-coded stream of no contexts")

// writeEntropyStream writes syms, in numContexts contexts, as an
// entropy-coded stream: its entropy code and then the symbols. It
// returns an error, and writes nothing, for a stream of no contexts or a
// symbol in a context outside them.
func writeEntropyStream(w *bitWriter, numContexts int, syms []entropySymbol, opts entropyOptions) error {
	if numContexts < 1 {
		return errNoContexts
	}
	for _, s := range syms {
		if uint64(s.ctx) >= uint64(numContexts) {
			return fmt.Errorf("jxl: symbol in context %d of a stream of %d contexts", s.ctx, numContexts)
		}
	}
	items := make([]lz77Item, len(syms))
	for i, s := range syms {
		items[i] = lz77Item{ctx: s.ctx, value: s.value}
	}
	best := encodeStream(numContexts, items, nil)
	if opts.lz77 {
		if copies := findCopies(syms, opts.distanceMultiplier); copies != nil {
			if s := encodeStream(numContexts, copies, &lz77Length); s.n < best.n {
				best = s
			}
		}
	}
	w.append(best)
	return nil
}

// lz77Item is a symbol of a stream, or with length set an LZ77 copy of
// length symbols, at least lz77MinCopy, coded in the context of the first
// symbol it copies, whose distance code is value.
type lz77Item struct {
	ctx    uint32
	value  uint32
	length uint32
}

// lz77Length is the configuration in which every stream with LZ77 codes
// the lengths of its copies, less the minimum: lengths up to 15 more than
// the minimum are their own tokens, and longer ones take the position of
// their leading bit.
var lz77Length = hybridUint{splitExponent: 4}

// encode splits v into a token and its raw bits, the inverse of
// value (Section 8.1): n raw bits, raw.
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
// 2^logAlphaSize tokens, as readHybridUint reads it.
func (w *bitWriter) hybridUint(c hybridUint, logAlphaSize uint32) {
	w.u(uint(bits.Len32(logAlphaSize)), uint64(c.splitExponent))
	if c.splitExponent != logAlphaSize {
		w.u(uint(bits.Len32(c.splitExponent)), uint64(c.msbInToken))
		w.u(uint(bits.Len32(c.splitExponent-c.msbInToken)), uint64(c.lsbInToken))
	}
}

// maxTokens bounds the tokens of every stream the encoder writes, so
// that ANS, whose alphabets are at most 2^8 tokens, can always code it.
const maxTokens = 1 << 8

// valueBins counts the values of a set of symbols by what a hybrid
// integer configuration of a split exponent of at most 8 and at most 3
// bits in the token on either side needs of them: a value below 2^8
// itself, and a larger one the position of its leading bit, the 3 bits
// after it and its 3 lowest bits. The configurations are compared on the
// bins, which are fewer than the values.
type valueBins [numValueBins]uint32

const (
	maxSplitExponent = 8
	maxBitsInToken   = 3
	numValueBins     = 1<<maxSplitExponent + (32-maxSplitExponent)<<(2*maxBitsInToken)
)

// valueBin returns the bin of v.
func valueBin(v uint32) int {
	if v < 1<<maxSplitExponent {
		return int(v)
	}
	e := bits.Len32(v) - 1
	top := int(v>>(e-maxBitsInToken)) & (1<<maxBitsInToken - 1)
	low := int(v) & (1<<maxBitsInToken - 1)
	return 1<<maxSplitExponent + (e-maxSplitExponent)<<(2*maxBitsInToken) + top<<maxBitsInToken + low
}

// binValue returns a value of bin b, which c codes as it codes every
// value of the bin.
func binValue(b int) uint32 {
	if b < 1<<maxSplitExponent {
		return uint32(b)
	}
	b -= 1 << maxSplitExponent
	e := b>>(2*maxBitsInToken) + maxSplitExponent
	top := uint32(b>>maxBitsInToken) & (1<<maxBitsInToken - 1)
	low := uint32(b) & (1<<maxBitsInToken - 1)
	return 1<<e | top<<(e-maxBitsInToken) | low
}

// hybridUintConfigs are the configurations the encoder chooses from:
// every one of a split exponent of at most 8 and at most 3 bits in the
// token on either side.
var hybridUintConfigs = func() []hybridUint {
	var cs []hybridUint
	for split := uint32(0); split <= maxSplitExponent; split++ {
		for msb := uint32(0); msb <= min(split, maxBitsInToken); msb++ {
			for lsb := uint32(0); lsb <= min(split-msb, maxBitsInToken); lsb++ {
				cs = append(cs, hybridUint{split, msb, lsb})
			}
		}
	}
	return cs
}()

// chooseHybridUint returns the configuration of hybridUintConfigs that
// codes the values of bins in the fewest bits, by the entropy of their
// tokens and their raw bits, among those whose tokens are below limit.
// limit is at least 32, so that the configuration of split exponent 0,
// whose tokens are the positions of the leading bits, always qualifies.
func chooseHybridUint(bins *valueBins, limit uint32) hybridUint {
	var nonZero []int
	for b, n := range bins {
		if n != 0 {
			nonZero = append(nonZero, b)
		}
	}
	best, bestCost := hybridUint{}, math.Inf(1)
	if len(nonZero) == 0 {
		return best
	}
	var hist [maxTokens]uint32
	for _, c := range hybridUintConfigs {
		raw, ok := 0.0, true
		maxToken := uint32(0)
		for _, b := range nonZero {
			token, nbits, _ := c.encode(binValue(b))
			if token >= limit {
				ok = false
				break
			}
			hist[token] += bins[b]
			maxToken = max(maxToken, token)
			raw += float64(bins[b]) * float64(nbits)
		}
		if ok {
			h := hist[:maxToken+1]
			if cost := entropyBits(h) + raw + histogramOverhead(h); cost < bestCost {
				best, bestCost = c, cost
			}
		}
		clear(hist[:])
	}
	return best
}

// entropyBits returns the Shannon entropy of the counts of hist, in bits:
// what an ideal code of hist takes to code what it counts.
func entropyBits(hist []uint32) float64 {
	total, sum := 0.0, 0.0
	for _, n := range hist {
		if n != 0 {
			f := float64(n)
			total += f
			sum += f * math.Log2(f)
		}
	}
	if total == 0 {
		return 0
	}
	return total*math.Log2(total) - sum
}

// histogramOverhead estimates the bits that signalling a code of hist
// takes, for the clustering and the choice of configurations, which
// count what a cluster saves against its code.
func histogramOverhead(hist []uint32) float64 {
	n := 0
	for _, c := range hist {
		if c != 0 {
			n++
		}
	}
	return 16 + 5*float64(n)
}

// streamToken is a token of a stream and the raw bits that follow it.
type streamToken struct {
	cluster uint8
	token   uint32
	nbits   uint8
	raw     uint32
}

// encodeStream writes items, the symbols of a stream of numContexts
// contexts, with its entropy code to a new writer. When length is not
// nil, items holds LZ77 copies whose lengths length codes, and their
// distances are coded in a context after the others.
func encodeStream(numContexts int, items []lz77Item, length *hybridUint) *bitWriter {
	nc := numContexts
	if length != nil {
		nc++
	}
	distCtx := uint32(numContexts)

	// The values of each context, the distances in theirs, and the
	// largest token of a length.
	bins := make([]*valueBins, nc)
	maxLengthToken := uint32(0)
	count := func(ctx, v uint32) {
		if bins[ctx] == nil {
			bins[ctx] = new(valueBins)
		}
		b := valueBin(v)
		bins[ctx][b]++
	}
	for _, it := range items {
		if it.length == 0 {
			count(it.ctx, it.value)
			continue
		}
		t, _, _ := length.encode(it.length - lz77MinCopy)
		maxLengthToken = max(maxLengthToken, t)
		count(distCtx, it.value)
	}

	// Literal tokens stay below the copies, which stay below maxTokens.
	limit := uint32(maxTokens)
	if length != nil {
		limit -= maxLengthToken + 1
	}

	// The contexts are grouped as groupContexts groups them, into one
	// group and then twice as many each time, up to one for each context,
	// for as long as the stream gets smaller.
	maxGroups := min(numContexts, maxClusters-(nc-numContexts))
	var best *bitWriter
	for k := 1; ; k *= 2 {
		k = min(k, maxGroups)
		contextMap, numClusters := groupContexts(numContexts, k, length != nil)
		s := encodeGrouped(items, length, contextMap, numClusters, bins, limit)
		if best != nil && s.n >= best.n {
			break
		}
		best = s
		if k == maxGroups {
			break
		}
	}
	return best
}

// groupContexts returns the context map of numContexts contexts in k
// groups, and the number of clusters: the groups are ranges of the
// contexts in order, of sizes that differ by at most 1, and the context
// of LZ77 distances, after them when lz77 is set, has a cluster of its
// own.
//
// This design is deliberate; see PATENTS.md. Which cluster a context
// takes is fixed by its index alone, before any statistics are counted:
// no context is assigned to a cluster, merged with another or moved
// between clusters by the frequencies of its symbols (US 9,223,765 B1).
// The statistics decide only how many of the fixed groups the stream
// takes, by its exact size.
func groupContexts(numContexts, k int, lz77 bool) ([]uint8, int) {
	m := make([]uint8, numContexts, numContexts+1)
	for ctx := range m {
		m[ctx] = uint8(ctx * k / numContexts)
	}
	if lz77 {
		m = append(m, uint8(k))
		k++
	}
	return m, k
}

// encodeGrouped writes items with the context map contextMap of
// numClusters clusters to a new writer, as encodeStream describes; bins
// holds the values of each context and limit bounds the literal tokens.
// Each cluster takes the configuration that codes its values best.
func encodeGrouped(items []lz77Item, length *hybridUint, contextMap []uint8, numClusters int, bins []*valueBins, limit uint32) *bitWriter {
	nc := len(contextMap)
	distCtx := uint32(nc - 1)
	configs := make([]hybridUint, numClusters)
	for c := range configs {
		merged := new(valueBins)
		for ctx, cl := range contextMap {
			if int(cl) == c && bins[ctx] != nil {
				for b, n := range bins[ctx] {
					merged[b] += n
				}
			}
		}
		configs[c] = chooseHybridUint(merged, limit)
	}

	// The tokens, and the smallest LZ77 minSymbol above every literal.
	tokens := make([]streamToken, 0, len(items))
	var lz lz77Params
	if length != nil {
		maxLiteral := uint32(0)
		for _, it := range items {
			if it.length == 0 {
				t, _, _ := configs[contextMap[it.ctx]].encode(it.value)
				maxLiteral = max(maxLiteral, t)
			}
		}
		lz = lz77Params{enabled: true, minSymbol: max(maxLiteral+1, 8), minLength: lz77MinCopy, length: *length}
	}
	for _, it := range items {
		cl := contextMap[it.ctx]
		if it.length == 0 {
			t, n, raw := configs[cl].encode(it.value)
			tokens = append(tokens, streamToken{cl, t, uint8(n), raw})
			continue
		}
		t, n, raw := length.encode(it.length - lz77MinCopy)
		tokens = append(tokens, streamToken{cl, lz.minSymbol + t, uint8(n), raw})
		dcl := contextMap[distCtx]
		t, n, raw = configs[dcl].encode(it.value)
		tokens = append(tokens, streamToken{dcl, t, uint8(n), raw})
	}
	clusterHists := make([][]uint32, numClusters)
	for i := range clusterHists {
		clusterHists[i] = make([]uint32, maxTokens)
	}
	for _, t := range tokens {
		clusterHists[t.cluster][t.token]++
	}

	// The entropy code (Section 8.2.2): the LZ77 parameters, the context
	// map, and then prefix codes or ANS distributions, whichever makes
	// the stream smaller.
	w := new(bitWriter)
	w.bool(lz.enabled)
	if lz.enabled {
		w.u32(lz77MinSymbolDist, lz.minSymbol)
		w.u32(lz77MinLengthDist, lz.minLength)
		w.hybridUint(lz.length, 8)
	}
	if nc > 1 {
		writeContextMap(w, contextMap, numClusters)
	}
	prefix := writePrefixStream(configs, clusterHists, tokens)
	if ans := writeANSStream(configs, clusterHists, tokens); ans.n < prefix.n {
		prefix = ans
	}
	w.append(prefix)
	return w
}

// writeContextMap writes the context map m of numClusters clusters, as
// readContextMap reads it: simply, if the clusters are at most 8, or as
// a stream of one context, with or without move-to-front, whichever is
// smallest. The stream of a map of two contexts or fewer must not use
// LZ77, which ends the recursion.
func writeContextMap(w *bitWriter, m []uint8, numClusters int) {
	var best *bitWriter
	if numClusters <= 8 {
		best = new(bitWriter)
		best.bool(true)
		n := uint(bits.Len(uint(numClusters - 1)))
		best.u(2, uint64(n))
		for _, c := range m {
			best.u(n, uint64(c))
		}
	}
	for _, mtf := range []bool{false, true} {
		values := m
		if mtf {
			values = moveToFront(m)
		}
		syms := make([]entropySymbol, len(values))
		for i, v := range values {
			syms[i].value = uint32(v)
		}
		s := new(bitWriter)
		s.bool(false)
		s.bool(mtf)
		// One context, and contexts below 2^32: this cannot fail.
		_ = writeEntropyStream(s, 1, syms, entropyOptions{lz77: len(m) > 2})
		if best == nil || s.n < best.n {
			best = s
		}
	}
	w.append(best)
}

// moveToFront returns the move-to-front transform of m, which
// inverseMoveToFront undoes: each cluster is replaced by its index in a
// list of the clusters, initially in order, and then moves to its front.
func moveToFront(m []uint8) []uint8 {
	var list [maxClusters]uint8
	for i := range list {
		list[i] = uint8(i)
	}
	out := make([]uint8, len(m))
	for i, v := range m {
		index := slices.Index(list[:], v)
		copy(list[1:index+1], list[:index])
		list[0] = v
		out[i] = uint8(index)
	}
	return out
}

// A sharedCode is an entropy code that several streams share, as the
// streams of the groups of a Modular frame share the code that follows
// its global tree in LfGlobal (Sneyers et al. 2025, Section 5): its
// context map, the configuration of each cluster and the prefix codes or
// ANS distributions, without LZ77. Each stream that uses it codes its
// symbols with it on its own, from an ANS state of its own.
type sharedCode struct {
	contextMap []uint8
	configs    []hybridUint
	// prefix are the codes of the clusters, or nil for ANS, whose
	// distributions are counts, of alphabets of 2^logAlphaSize tokens.
	prefix       []prefixEncoding
	counts       [][]int32
	logAlphaSize uint32
	// hists counts the tokens of each cluster that the code was made for,
	// the only ones it can code.
	hists [][]uint32
	// code is the signalling of the code, which the user writes once.
	code *bitWriter
	// dataBits estimates the bits that the symbols counted take with it.
	dataBits float64
}

// newSharedCode returns the code for the symbols of numContexts contexts
// whose values bins counts, a nil bins for a context of none. The
// contexts are grouped as groupContexts groups them, into one group and
// then twice as many each time, for as long as the code and the symbols
// take fewer bits, which are counted exactly for the code and for the
// symbols coded with prefix codes, and estimated for those coded with ANS
// by the cost of each token in its distribution. It chooses between
// prefix codes and ANS in the same way. Only the values that bins counts
// can be coded with it.
func newSharedCode(numContexts int, bins []*valueBins) *sharedCode {
	var best *sharedCode
	maxGroups := min(numContexts, maxClusters)
	for k := 1; ; k *= 2 {
		k = min(k, maxGroups)
		contextMap, numClusters := groupContexts(numContexts, k, false)
		c := sharedCodeOf(contextMap, numClusters, bins)
		if best != nil && float64(c.code.n)+c.dataBits >= float64(best.code.n)+best.dataBits {
			break
		}
		best = c
		if k == maxGroups {
			break
		}
	}
	return best
}

// sharedCodeOf returns the code of the context map contextMap of
// numClusters clusters for the values that bins counts, with prefix codes
// or ANS, whichever is estimated to take fewer bits.
func sharedCodeOf(contextMap []uint8, numClusters int, bins []*valueBins) *sharedCode {
	configs := make([]hybridUint, numClusters)
	merged := make([]valueBins, numClusters)
	for ctx, cl := range contextMap {
		if bins[ctx] != nil {
			for b, n := range bins[ctx] {
				merged[cl][b] += n
			}
		}
	}
	hists := make([][]uint32, numClusters)
	raw := 0.0
	for c := range configs {
		configs[c] = chooseHybridUint(&merged[c], maxTokens)
		hists[c] = make([]uint32, maxTokens)
		for b, n := range merged[c] {
			if n != 0 {
				t, nbits, _ := configs[c].encode(binValue(b))
				hists[c][t] += n
				raw += float64(n) * float64(nbits)
			}
		}
	}
	head := new(bitWriter)
	head.bool(false) // LZ77
	if len(contextMap) > 1 {
		writeContextMap(head, contextMap, numClusters)
	}

	prefix := &sharedCode{contextMap: contextMap, configs: configs, hists: hists, code: new(bitWriter), dataBits: raw}
	prefix.code.append(head)
	prefix.prefix = writePrefixCodes(prefix.code, configs, hists)
	for c, h := range hists {
		if l := prefix.prefix[c].lengths; l != nil {
			for t, n := range h[:len(l)] {
				prefix.dataBits += float64(n) * float64(l[t])
			}
		}
	}

	ans := &sharedCode{contextMap: contextMap, configs: configs, hists: hists, code: new(bitWriter), dataBits: raw}
	ans.code.append(head)
	ans.counts, ans.logAlphaSize = writeANSCodes(ans.code, configs, hists)
	for c, h := range hists {
		for t, n := range h {
			if n != 0 {
				ans.dataBits += float64(n) * (ansLogTabSize - math.Log2(float64(ans.counts[c][t])))
			}
		}
	}
	if float64(ans.code.n)+ans.dataBits < float64(prefix.code.n)+prefix.dataBits {
		return ans
	}
	return prefix
}

// write writes syms with the code, as a stream that uses it reads them,
// and returns false, having written nothing, if the code cannot code one
// of them: a token that the code was not made for.
func (c *sharedCode) write(w *bitWriter, syms []entropySymbol) bool {
	tokens := make([]streamToken, len(syms))
	for i, s := range syms {
		if int(s.ctx) >= len(c.contextMap) {
			return false
		}
		cl := c.contextMap[s.ctx]
		t, n, raw := c.configs[cl].encode(s.value)
		if t >= maxTokens || c.hists[cl][t] == 0 {
			return false
		}
		tokens[i] = streamToken{cl, t, uint8(n), raw}
	}
	if c.prefix != nil {
		writePrefixTokens(w, c.prefix, tokens)
	} else {
		writeANSTokens(w, c.counts, c.logAlphaSize, tokens)
	}
	return true
}
