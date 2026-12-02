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
	"sync"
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
// once a later one is made. It counts the exact size of each candidate
// without writing it, from the histograms of its tokens, which the bins
// of its values give, and from the states that ANS goes through coding
// them, and writes only the stream it chooses.
//
// It is written from the description of the format in the article and
// the reading of it in entropy.go, ans.go and prefix.go; libjxl's
// encoder, lib/jxl/enc_ans.cc and lib/jxl/enc_cluster.cc, makes choices
// of the same kind in other ways, and was not followed.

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
	p := planEntropyStream(numContexts, syms, opts)
	p.write(w)
	p.release()
	return nil
}

// planEntropyStream returns the plan of the stream that
// writeEntropyStream writes, whose contexts it has checked.
func planEntropyStream(numContexts int, syms []entropySymbol, opts entropyOptions) *entropyPlan {
	items := itemBufs.get(len(syms))
	for _, s := range syms {
		items = append(items, lz77Item{ctx: s.ctx, value: s.value})
	}
	best := encodeStream(numContexts, items, nil)
	if opts.lz77 {
		if copies := findCopies(syms, opts.distanceMultiplier); copies != nil {
			s := encodeStream(numContexts, copies, &lz77Length)
			if s.n < best.n {
				best, s = s, best
			}
			s.release()
		}
	}
	return best
}

// bufPool keeps buffers of T for reuse. The encoder takes the buffers of
// the symbols, items and tokens of a stream from pools and puts them
// back once it has planned or written the stream, so that comparing
// many candidates allocates them about once rather than for each.
type bufPool[T any] struct{ p sync.Pool }

// get returns an empty buffer of at least n elements of capacity.
func (b *bufPool[T]) get(n int) []T {
	var s []T
	if v, ok := b.p.Get().(*[]T); ok {
		s = (*v)[:0]
	}
	return slices.Grow(s, n)
}

// put returns s to the pool; the caller does not use it again.
func (b *bufPool[T]) put(s []T) {
	if cap(s) != 0 {
		b.p.Put(&s)
	}
}

var (
	symbolBufs bufPool[entropySymbol]
	itemBufs   bufPool[lz77Item]
	tokenBufs  bufPool[streamToken]
	int32Bufs  bufPool[int32]
	uint16Bufs bufPool[uint16]
	uint32Bufs bufPool[uint32]
	binBufs    bufPool[valueBins]
)

// entropyPlan is an entropy-coded stream as the encoder chose to code
// it: what precedes its tokens, the items whose tokens it codes and how
// it codes them, the prefix codes or the ANS tables of its clusters, and
// its size in bits, counted without writing it.
type entropyPlan struct {
	head *bitWriter
	// items are the symbols or copies of the stream, coded in the
	// clusters that contextMap gives their contexts with the
	// configurations of the clusters, and with the LZ77 parameters lz.
	items      []lz77Item
	contextMap []uint8
	configs    []hybridUint
	lz         lz77Params
	prefix     []prefixEncoding
	ans        *ansTables
	n          uint64
}

// release returns the buffers of the items and of the ANS tables to
// their pools, once the plan is no longer used.
func (p *entropyPlan) release() {
	itemBufs.put(p.items)
	p.items = nil
	p.releaseTables()
}

// releaseTables returns the buffer of the ANS tables to its pool.
func (p *entropyPlan) releaseTables() {
	if p.ans != nil {
		p.ans.release()
	}
}

// write writes the stream.
func (p *entropyPlan) write(w *bitWriter) {
	w.append(p.head)
	tokens := p.tokens()
	if p.ans != nil {
		p.ans.write(w, tokens)
	} else {
		writePrefixTokens(w, p.prefix, tokens)
	}
	tokenBufs.put(tokens)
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

// chooseHybridUint returns the index in hybridUintConfigs of the
// configuration that codes the values of bins in the fewest bits, by the
// entropy of their tokens and their raw bits, among those whose tokens
// are below limit, or 0, that of hybridUint{}, for bins of no values.
// limit is at least 32, so that the configuration of split exponent 0,
// whose tokens are the positions of the leading bits, always qualifies.
func chooseHybridUint(bins *valueBins, limit uint32) int {
	var nonZero []int
	total := uint64(0)
	for b, n := range bins {
		if n != 0 {
			nonZero = append(nonZero, b)
			total += uint64(n)
		}
	}
	best, bestCost := 0, math.Inf(1)
	if len(nonZero) == 0 {
		return best
	}

	// A configuration of split exponent s codes each value below 2^s, a
	// bin of its own, as itself, in no raw bits, and the others as
	// tokens from 2^s. The sum of n log2 n over the tokens below 2^s,
	// added in their order as entropyBits adds them, the number of them
	// that occur and the largest are the same for every configuration
	// of the split exponent, and are counted once for each.
	var lowSum [maxSplitExponent + 1]float64
	var lowUsed, lowMax, upper [maxSplitExponent + 1]int
	sum, used, k := 0.0, 0, 0
	for split := range maxSplitExponent + 1 {
		for k < len(nonZero) && nonZero[k] < 1<<split {
			sum += nLog2n(bins[nonZero[k]])
			used++
			k++
		}
		lowSum[split], lowUsed[split], upper[split] = sum, used, k
		lowMax[split] = -1
		if k > 0 {
			lowMax[split] = nonZero[k-1]
		}
	}
	totalBits := float64(total) * math.Log2(float64(total))

	var hist [maxTokens]uint32
	codes := hybridBinCodes()
	for i, c := range hybridUintConfigs {
		split := c.splitExponent
		if lowMax[split] >= int(limit) {
			continue
		}
		raw, ok := uint64(0), true
		maxToken := uint32(1)<<split - 1
		for _, b := range nonZero[upper[split]:] {
			bc := codes[i][b]
			token := uint32(bc.token)
			if token >= limit {
				ok = false
				break
			}
			hist[token] += bins[b]
			maxToken = max(maxToken, token)
			raw += uint64(bins[b]) * uint64(bc.nbits)
		}
		if ok {
			// entropyBits and histogramOverhead of the histogram of
			// the tokens, continued from the tokens below 2^s.
			sum, used := lowSum[split], lowUsed[split]
			for _, n := range hist[1<<split : maxToken+1] {
				if n != 0 {
					sum += nLog2n(n)
					used++
				}
			}
			if cost := (totalBits - sum) + float64(raw) + (16 + 5*float64(used)); cost < bestCost {
				best, bestCost = i, cost
			}
		}
		clear(hist[1<<split : maxToken+1])
	}
	return best
}

// addSymbolBins counts the value of each of syms in the bins of its
// context, which it allocates for a context of none so far.
func addSymbolBins(bins []*valueBins, syms []entropySymbol) {
	for _, s := range syms {
		b := bins[s.ctx]
		if b == nil {
			b = new(valueBins)
			bins[s.ctx] = b
		}
		b[valueBin(s.value)]++
	}
}

// binCode is the token of the values of a bin in a configuration, and
// the number of their raw bits.
type binCode struct {
	token uint16
	nbits uint8
}

// hybridBinCodes returns the code of each bin in each configuration of
// hybridUintConfigs, by which chooseHybridUint compares them without
// splitting a value for each.
var hybridBinCodes = sync.OnceValue(func() [][numValueBins]binCode {
	codes := make([][numValueBins]binCode, len(hybridUintConfigs))
	for i, c := range hybridUintConfigs {
		for b := range numValueBins {
			token, nbits, _ := c.encode(binValue(b))
			codes[i][b] = binCode{uint16(token), uint8(nbits)}
		}
	}
	return codes
})

// entropyBits returns the Shannon entropy of the counts of hist, in bits:
// what an ideal code of hist takes to code what it counts.
func entropyBits(hist []uint32) float64 {
	total, sum := 0.0, 0.0
	for _, n := range hist {
		if n != 0 {
			total += float64(n)
			sum += nLog2n(n)
		}
	}
	if total == 0 {
		return 0
	}
	return total*math.Log2(total) - sum
}

// nLog2n returns n log2 n, looked up in nLog2nTable for a small n. The
// conversion keeps the product from being fused with the sum it is
// added to, so that every count adds what the table holds for it.
func nLog2n(n uint32) float64 {
	if n < nLog2nSize {
		return nLog2nTable()[n]
	}
	f := float64(n)
	return float64(f * math.Log2(f))
}

// nLog2nSize bounds the counts whose n log2 n nLog2nTable holds.
const nLog2nSize = 1 << 14

// nLog2nTable returns n log2 n for each count n below nLog2nSize, as
// entropyBits would compute it, which it looks up instead.
var nLog2nTable = sync.OnceValue(func() *[nLog2nSize]float64 {
	var t [nLog2nSize]float64
	for n := 1; n < nLog2nSize; n++ {
		f := float64(n)
		t[n] = f * math.Log2(f)
	}
	return &t
})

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
// Tokens are below maxTokens, which a uint16 holds with room to spare,
// so that a token is 8 bytes.
type streamToken struct {
	cluster uint8
	nbits   uint8
	token   uint16
	raw     uint32
}

// encodeStream returns the plan of items, the symbols of a stream of
// numContexts contexts, with its entropy code. When length is not nil,
// items holds LZ77 copies whose lengths length codes, and their
// distances are coded in a context after the others. The plan refers to
// items, which the caller keeps until it no longer uses the plan.
func encodeStream(numContexts int, items []lz77Item, length *hybridUint) *entropyPlan {
	nc := numContexts
	if length != nil {
		nc++
	}
	distCtx := uint32(numContexts)

	// The bin of the value of each item, the values of each context, the
	// distances in theirs, and the tokens of the lengths of the copies in
	// the context of each, as length codes them, with their raw bits.
	// The bins of a context are cleared when it is first seen.
	s := &streamCounts{items: items, length: length}
	s.itemBins = uint16Bufs.get(len(items))
	defer uint16Bufs.put(s.itemBins)
	slab := binBufs.get(nc)[:nc]
	defer binBufs.put(slab)
	s.bins = make([]*valueBins, nc)
	count := func(ctx, v uint32) {
		if s.bins[ctx] == nil {
			s.bins[ctx] = &slab[ctx]
			clear(s.bins[ctx][:])
		}
		b := valueBin(v)
		s.bins[ctx][b]++
		s.itemBins = append(s.itemBins, uint16(b))
	}
	maxLengthToken := uint32(0)
	for _, it := range items {
		if it.length == 0 {
			count(it.ctx, it.value)
			continue
		}
		if s.lengths == nil {
			s.lengths = make([][lz77LengthTokens]uint32, numContexts)
		}
		t, n, _ := length.encode(it.length - lz77MinCopy)
		s.lengths[it.ctx][t]++
		s.lengthBits += uint64(n)
		maxLengthToken = max(maxLengthToken, t)
		count(distCtx, it.value)
	}

	// Literal tokens stay below the copies, which stay below maxTokens.
	s.limit = uint32(maxTokens)
	if length != nil {
		s.limit -= maxLengthToken + 1
	}

	// The contexts are grouped as groupContexts groups them, into one
	// group and then twice as many each time, up to one for each context,
	// for as long as the stream gets smaller.
	maxGroups := min(numContexts, maxClusters-(nc-numContexts))
	// The plans of the groupings not chosen share the items with the one
	// chosen, and return only their ANS tables.
	var best *entropyPlan
	for k := 1; ; k *= 2 {
		k = min(k, maxGroups)
		contextMap, numClusters := groupContexts(numContexts, k, length != nil)
		p := s.encodeGrouped(contextMap, numClusters)
		if best != nil && p.n >= best.n {
			p.releaseTables()
			break
		}
		if best != nil {
			best.releaseTables()
		}
		best = p
		if k == maxGroups {
			break
		}
	}
	return best
}

// lz77LengthTokens bounds the tokens of the lengths of copies as
// lz77Length codes them, up to lz77MaxCopy.
const lz77LengthTokens = 32

// streamCounts are the items of a stream as encodeStream counts them:
// the bin of the value of each item, the values of each context, a nil
// bins for a context of none, and, for a stream with LZ77 copies, which
// length codes, the tokens of their lengths in the context of each copy
// and their raw bits; and the bound of the literal tokens.
type streamCounts struct {
	items      []lz77Item
	itemBins   []uint16
	bins       []*valueBins
	length     *hybridUint
	lengths    [][lz77LengthTokens]uint32
	lengthBits uint64
	limit      uint32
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

// encodeGrouped returns the plan of the items with the context map
// contextMap of numClusters clusters, as encodeStream describes. Each
// cluster takes the configuration that codes its values best. The
// histograms of the tokens of each cluster and their raw bits are
// counted from the bins of the contexts, which a configuration codes as
// it codes every value of the bin, and the size of the tokens with ANS
// from the states that coding them goes through, so that no token is
// made or written for a grouping that is not chosen.
func (s *streamCounts) encodeGrouped(contextMap []uint8, numClusters int) *entropyPlan {
	nc := len(contextMap)
	configs := make([]hybridUint, numClusters)
	codes := make([]*[numValueBins]binCode, numClusters)
	clusterHists := make([][]uint32, numClusters)
	flat := make([]uint32, numClusters*maxTokens)
	merged := new(valueBins)
	rawBits := s.lengthBits
	for c := range configs {
		clusterHists[c] = flat[c*maxTokens : (c+1)*maxTokens]
		clear(merged[:])
		for ctx, cl := range contextMap {
			if int(cl) == c && s.bins[ctx] != nil {
				for b, n := range s.bins[ctx] {
					merged[b] += n
				}
			}
		}
		i := chooseHybridUint(merged, s.limit)
		configs[c], codes[c] = hybridUintConfigs[i], &hybridBinCodes()[i]
		h := clusterHists[c]
		for b, n := range merged {
			if n != 0 {
				bc := codes[c][b]
				h[bc.token] += n
				rawBits += uint64(n) * uint64(bc.nbits)
			}
		}
	}

	// The smallest LZ77 minSymbol above every literal, those of the
	// clusters other than that of the distances, and the tokens of the
	// lengths above it.
	var lz lz77Params
	if s.length != nil {
		maxLiteral := uint32(0)
		for _, h := range clusterHists[:numClusters-1] {
			maxLiteral = max(maxLiteral, uint32(alphabetSize(h)))
		}
		lz = lz77Params{enabled: true, minSymbol: max(maxLiteral, 8), minLength: lz77MinCopy, length: *s.length}
		for ctx, ls := range s.lengths {
			h := clusterHists[contextMap[ctx]]
			for t, n := range ls {
				if n != 0 {
					h[lz.minSymbol+uint32(t)] += n
				}
			}
		}
	}

	// The entropy code (Section 8.2.2): the LZ77 parameters, the context
	// map, and then prefix codes or ANS distributions, whichever makes
	// the stream smaller, counted exactly without writing the tokens.
	w := new(bitWriter)
	w.bool(lz.enabled)
	if lz.enabled {
		w.u32(lz77MinSymbolDist, lz.minSymbol)
		w.u32(lz77MinLengthDist, lz.minLength)
		w.hybridUint(lz.length, 8)
	}
	if nc > 1 {
		// The context of the distances and its cluster follow those
		// that groupContexts groups.
		lz77 := 0
		if s.length != nil {
			lz77 = 1
		}
		w.append(groupedContextMap(nc-lz77, numClusters-lz77, s.length != nil))
	}
	p := &entropyPlan{items: s.items, contextMap: contextMap, configs: configs, lz: lz}
	prefix := new(bitWriter)
	prefixCodes := writePrefixCodes(prefix, configs, clusterHists)
	prefixBits := prefix.n + prefixTokenBits(prefixCodes, clusterHists)
	ans := new(bitWriter)
	counts, logAlphaSize := writeANSCodes(ans, configs, clusterHists)
	used := make([]bool, numClusters)
	for c, h := range clusterHists {
		used[c] = slices.ContainsFunc(h, func(n uint32) bool { return n != 0 })
	}
	tables := newANSTables(counts, logAlphaSize, used)
	if ansBits := ans.n + tables.itemBits(s, contextMap, codes, lz.minSymbol); ansBits < prefixBits {
		w.append(ans)
		p.head, p.ans, p.n = w, tables, w.n+ansBits-ans.n+rawBits
		return p
	}
	tables.release()
	w.append(prefix)
	p.head, p.prefix, p.n = w, prefixCodes, w.n+prefixBits-prefix.n+rawBits
	return p
}

// tokens returns the tokens of the items of the plan, and their raw
// bits, in a buffer of tokenBufs.
func (p *entropyPlan) tokens() []streamToken {
	tokens := tokenBufs.get(len(p.items))
	distCtx := len(p.contextMap) - 1
	for _, it := range p.items {
		cl := p.contextMap[it.ctx]
		if it.length == 0 {
			t, n, raw := p.configs[cl].encode(it.value)
			tokens = append(tokens, streamToken{cl, uint8(n), uint16(t), raw})
			continue
		}
		t, n, raw := p.lz.length.encode(it.length - lz77MinCopy)
		tokens = append(tokens, streamToken{cl, uint8(n), uint16(p.lz.minSymbol + t), raw})
		dcl := p.contextMap[distCtx]
		t, n, raw = p.configs[dcl].encode(it.value)
		tokens = append(tokens, streamToken{dcl, uint8(n), uint16(t), raw})
	}
	return tokens
}

// groupedContextMap returns the signalling of the context map that
// groupContexts returns for numContexts contexts in k groups, as
// writeContextMap writes it. It depends on nothing else, so the
// signalling of each is written once and kept.
func groupedContextMap(numContexts, k int, lz77 bool) *bitWriter {
	key := groupedContextMapKey{numContexts, k, lz77}
	if w, ok := groupedContextMaps.Load(key); ok {
		return w.(*bitWriter)
	}
	m, numClusters := groupContexts(numContexts, k, lz77)
	w := new(bitWriter)
	writeContextMap(w, m, numClusters)
	groupedContextMaps.Store(key, w)
	return w
}

// groupedContextMapKey is what groupedContextMap is given.
type groupedContextMapKey struct {
	numContexts, k int
	lz77           bool
}

// groupedContextMaps holds the signalling of each context map that
// groupedContextMap has written, by its groupedContextMapKey: at most
// one for each number of contexts and of groups, which maxClusters and
// the contexts of the streams that the encoder writes bound.
var groupedContextMaps sync.Map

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
		configs[c] = hybridUintConfigs[chooseHybridUint(&merged[c], maxTokens)]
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
		head.append(groupedContextMap(len(contextMap), numClusters, false))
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
		tokens[i] = streamToken{cl, uint8(n), uint16(t), raw}
	}
	if c.prefix != nil {
		writePrefixTokens(w, c.prefix, tokens)
	} else {
		writeANSTokens(w, c.counts, c.logAlphaSize, tokens)
	}
	return true
}
