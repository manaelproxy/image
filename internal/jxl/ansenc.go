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
	"slices"
	"sync"
)

// ANS distributions and rANS coding of the encoder (Sneyers et al. 2025,
// Sections 8.1.3 and 8.2.2), which readANSDistribution and
// symbolDecoder.token read.

// writeANSCodes writes the choice of ANS and the size of its alphabets,
// the configuration of each cluster and the distribution of each
// cluster, chosen for hists, its histogram of tokens, and returns the
// distributions and the size of the alphabets.
func writeANSCodes(w *bitWriter, configs []hybridUint, hists [][]uint32) ([][]int32, uint32) {
	size := 0
	for _, h := range hists {
		size = max(size, alphabetSize(h))
	}
	logAlphaSize := uint32(max(5, bits.Len(uint(max(size, 1)-1))))
	w.bool(false)
	w.u(2, uint64(logAlphaSize-5))
	for _, c := range configs {
		// A configuration whose tokens are all below 2^logAlphaSize and
		// whose split exponent is not is one in which every value is its
		// own token, which this one codes the same.
		if c.splitExponent >= logAlphaSize {
			c = hybridUint{splitExponent: logAlphaSize}
		}
		w.hybridUint(c, logAlphaSize)
	}
	counts := make([][]int32, len(hists))
	for i, h := range hists {
		var d *bitWriter
		counts[i], d = chooseANSDistribution(h)
		w.append(d)
	}
	return counts, logAlphaSize
}

// ansTables are the distributions of the clusters of a stream coded
// with ANS and, for each cluster that codes a token, the slots of its
// tokens in its alias table, by which the encoder codes them.
type ansTables struct {
	counts [][]int32
	// tokens[c][t] is the count of token t in cluster c and where its
	// slots start in slots[c]: slots[c][tokens[c][t].start+o] is the slot
	// of offset o of the token in the alias table of the cluster, the
	// inverse of aliasTable.lookup.
	tokens [][]ansToken
	slots  [][]uint16
	// slab holds the slots of every cluster, from uint16Bufs.
	slab []uint16
}

// release returns the slots to their pool, once the tables are no longer
// used.
func (a *ansTables) release() {
	uint16Bufs.put(a.slab)
	a.slab, a.slots = nil, nil
}

// ansToken is the count of a token in its distribution, where its
// slots start, and the reciprocal of the count, ⌈2^64 / count⌉, or 0 for
// a count of 1, by which a state is divided by the count with a
// multiplication: for a state x below 2^32, the high 64 bits of x times
// the reciprocal are ⌊x / count⌋, since the reciprocal exceeds
// 2^64 / count by less than 1, which adds less than 2^-32 to x / count,
// less than the 1 / count by which its fraction stays below 1.
type ansToken struct {
	count, start uint32
	recip        uint64
}

// newANSTables returns the tables of the distributions counts, of
// alphabets of 2^logAlphaSize tokens, for the clusters that used marks.
func newANSTables(counts [][]int32, logAlphaSize uint32, used []bool) *ansTables {
	a := &ansTables{counts: counts, tokens: make([][]ansToken, len(counts)), slots: make([][]uint16, len(counts))}
	n := 0
	for _, u := range used {
		if u {
			n++
		}
	}
	a.slab = uint16Bufs.get(n * ansTabSize)[:n*ansTabSize]
	slab := a.slab
	for c, cs := range counts {
		if !used[c] {
			continue
		}
		table := newAliasTable(cs, logAlphaSize)
		tokens := make([]ansToken, len(table.counts))
		start := uint32(0)
		for t, n := range table.counts {
			tokens[t] = ansToken{count: uint32(n), start: start}
			if n > 1 {
				tokens[t].recip = math.MaxUint64/uint64(n) + 1
			}
			start += uint32(n)
		}
		// The slots of each bucket, as table.lookup gives them: those
		// before its cutoff are the bucket's own token's, and the rest
		// its alias's.
		s := slab[:ansTabSize:ansTabSize]
		slab = slab[ansTabSize:]
		size := uint32(1) << table.logBucketSize
		for i, b := range table.buckets {
			x := uint32(i) << table.logBucketSize
			for pos := range b.cutoff {
				s[tokens[i].start+pos] = uint16(x + pos)
			}
			at := tokens[b.alias].start + b.offset
			for pos := b.cutoff; pos < size; pos++ {
				s[at+pos] = uint16(x + pos)
			}
		}
		a.tokens[c], a.slots[c] = tokens, s
	}
	return a
}

// encode codes token of cluster cl from state x, as writeANSTokens
// describes, and returns the state after it and the number of bits, 0 or
// 16, taken out of x before, which are the low bits of x. The state
// stays below 2^32: it is below the count of the token times 2^20 when
// the token is coded, which leaves it below 2^32 after.
func (a *ansTables) encode(x uint32, cl uint8, token uint16) (uint32, uint32) {
	at := a.tokens[cl][token]
	// 16 if x >> 20, below 2^12, is at least the count, at most 2^12,
	// from the sign of their difference, without a branch on it.
	shift := uint32(int32(at.count)-1-int32(x>>20)) >> 31 << 4
	x >>= shift
	q := x
	if at.recip != 0 {
		hi, _ := bits.Mul64(uint64(x), at.recip)
		q = uint32(hi)
	}
	return q<<ansLogTabSize + uint32(a.slots[cl][at.start+x-q*at.count]), shift
}

// itemBits returns the bits that the tokens of the items of s take
// coded with the tables, without their raw bits: the final state and
// the words taken out of the state. The tokens are those of each item in
// the cluster contextMap gives its context, of which codes gives the
// token of each bin, and for a copy those of its length, from minSymbol,
// in that cluster and then of its distance in the cluster of the last
// context.
func (a *ansTables) itemBits(s *streamCounts, contextMap []uint8, codes []*[numValueBins]binCode, minSymbol uint32) uint64 {
	x, out, shift := uint32(ansFinalState), uint64(32), uint32(0)
	items, itemBins := s.items, s.itemBins[:len(s.items)]
	if s.length == nil {
		for i := len(items) - 1; i >= 0; i-- {
			cl := contextMap[items[i].ctx]
			x, shift = a.encode(x, cl, codes[cl][itemBins[i]].token)
			out += uint64(shift)
		}
		return out
	}
	dcl := contextMap[len(contextMap)-1]
	for i := len(items) - 1; i >= 0; i-- {
		it := &items[i]
		cl := contextMap[it.ctx]
		if it.length == 0 {
			x, shift = a.encode(x, cl, codes[cl][itemBins[i]].token)
			out += uint64(shift)
			continue
		}
		x, shift = a.encode(x, dcl, codes[dcl][itemBins[i]].token)
		out += uint64(shift)
		t, _, _ := s.length.encode(it.length - lz77MinCopy)
		x, shift = a.encode(x, cl, uint16(minSymbol+t))
		out += uint64(shift)
	}
	return out
}

// write writes tokens coded with the tables, as writeANSTokens
// describes.
func (a *ansTables) write(w *bitWriter, tokens []streamToken) {
	// The word taken out of the state before each token is coded, or -1.
	words := make([]int32, len(tokens))
	x := uint32(ansFinalState)
	for i := len(tokens) - 1; i >= 0; i-- {
		t := tokens[i]
		low := int32(x & 0xffff)
		var shift uint32
		x, shift = a.encode(x, t.cluster, t.token)
		words[i] = -1
		if shift != 0 {
			words[i] = low
		}
	}
	w.u(32, uint64(x))
	for i, t := range tokens {
		if words[i] >= 0 {
			w.u(16, uint64(words[i]))
		}
		w.u(uint(t.nbits), uint64(t.raw))
	}
}

// writeANSTokens writes tokens with the distributions counts of their
// clusters. rANS decodes in the reverse of the order it codes in, so the
// tokens are coded from the last, starting from the state that the
// decoder must end in, and the state they end in is written first. The
// decoder reads 16 bits into its state, when it falls below 2^16, after
// it decodes a token and before the raw bits of the token; the encoder
// takes them out before coding the token, when the state is too large
// to code it in 32 bits.
//
// The decoder fixes when 16 bits are read, so the encoder takes them out
// exactly when the decoder will read them: when the state is at least
// the count of the token times 2^20, which a single comparison decides;
// see PATENTS.md.
func writeANSTokens(w *bitWriter, counts [][]int32, logAlphaSize uint32, tokens []streamToken) {
	used := make([]bool, len(counts))
	for _, t := range tokens {
		used[t.cluster] = true
	}
	a := newANSTables(counts, logAlphaSize, used)
	a.write(w, tokens)
	a.release()
}

// chooseANSDistribution returns the distribution for hist, a count of at
// least one for each token it counts, summing to 2^12, as the decoder
// reads it, and a writer of its signalling. Of the forms of Section
// 8.2.2 that can code hist, a single token, two tokens, a flat
// distribution and the general form at each shift, it takes the one in
// which the distribution and the tokens of hist take the fewest bits.
func chooseANSDistribution(hist []uint32) ([]int32, *bitWriter) {
	size := alphabetSize(hist)
	var used []int
	for t, n := range hist[:size] {
		if n != 0 {
			used = append(used, t)
		}
	}
	if len(used) <= 1 {
		t := slicesFirstOr0(used)
		w := new(bitWriter)
		w.bool(true)
		w.u(1, 0)
		w.u8(uint32(t))
		counts := make([]int32, t+1)
		counts[t] = ansTabSize
		return counts, w
	}

	// The candidates in the general form are counted, not written, and
	// the one chosen is written at the end, at its shift, or bestShift
	// is -1 for one written already.
	var best []int32
	var bestW *bitWriter
	bestShift := -1
	bestCost := math.Inf(1)
	log2 := log2Counts()
	cost := func(counts []int32, bits uint64) (float64, bool) {
		cost := float64(bits)
		for t, n := range hist[:size] {
			if n != 0 {
				if t >= len(counts) || counts[t] <= 0 {
					return 0, false
				}
				cost += float64(n) * (ansLogTabSize - log2[counts[t]])
			}
		}
		return cost, true
	}
	try := func(counts []int32, w *bitWriter) {
		if c, ok := cost(counts, w.n); ok && c < bestCost {
			best, bestW, bestShift, bestCost = counts, w, -1, c
		}
	}
	counter := &bitWriter{countOnly: true}
	tryGeneral := func(counts []int32, shift int) {
		counter.n = 0
		if !generalANS(counter, counts, shift) {
			return
		}
		if c, ok := cost(counts, counter.n); ok && c < bestCost {
			best, bestW, bestShift, bestCost = counts, nil, shift, c
		}
	}

	if len(used) == 2 {
		h0, h1 := float64(hist[used[0]]), float64(hist[used[1]])
		c0 := int32(min(max(math.Round(ansTabSize*h0/(h0+h1)), 1), ansTabSize-1))
		counts := make([]int32, used[1]+1)
		counts[used[0]], counts[used[1]] = c0, ansTabSize-c0
		w := new(bitWriter)
		w.bool(true)
		w.u(1, 1)
		w.u8(uint32(used[0]))
		w.u8(uint32(used[1]))
		w.u(ansLogTabSize, uint64(c0))
		try(counts, w)
	}

	// A flat distribution of the tokens up to the last (CreateFlatHistogram
	// in lib/jxl/ans_common.h, which readANSDistribution follows).
	flat := make([]int32, size)
	for i := range flat {
		flat[i] = ansTabSize / int32(size)
		if int32(i) < ansTabSize%int32(size) {
			flat[i]++
		}
	}
	w := new(bitWriter)
	w.bool(false)
	w.bool(true)
	w.u8(uint32(size - 1))
	try(flat, w)

	q := newANSQuantizer(hist[:size])
	for shift := 0; shift <= ansLogTabSize+1; shift++ {
		tryGeneral(q.quantize(shift), shift)
	}
	tryGeneral(exactANSCounts(hist[:size]), ansLogTabSize+1)
	if bestShift >= 0 {
		bestW = new(bitWriter)
		generalANS(bestW, best, bestShift)
	}
	return best, bestW
}

// log2Counts returns log2 of each count of an ANS distribution, from 1
// to 2^12, as math.Log2 gives it, for chooseANSDistribution to look up.
var log2Counts = sync.OnceValue(func() *[ansTabSize + 1]float64 {
	var t [ansTabSize + 1]float64
	for c := 1; c <= ansTabSize; c++ {
		t[c] = math.Log2(float64(c))
	}
	return &t
})

// slicesFirstOr0 returns the first element of s, or 0 if it is empty.
func slicesFirstOr0(s []int) int {
	if len(s) == 0 {
		return 0
	}
	return s[0]
}

// ansPrecision returns the number of bits after the leading one that the
// general form gives of a count of 2^l to 2^(l+1)-1 at shift
// (GetPopulationCountPrecision in lib/jxl/ans_common.h, as
// readANSDistribution reads them).
func ansPrecision(l, shift int) int {
	if shift == 0 || l == 0 {
		return 0
	}
	return max(min(l, shift-(ansLogTabSize-l)>>1), 0)
}

// quantizeANS returns counts for hist, each the nearest that the general
// form gives at shift to the share of 2^12 that hist gives the token,
// and at least 1, except for the count that the form omits, the first
// of the largest, which takes what the others leave. Whether the result
// can be written is for writeGeneralANS to check.
func quantizeANS(hist []uint32, shift int) []int32 {
	return newANSQuantizer(hist).quantize(shift)
}

// ansQuantizer is a histogram as quantizeANS quantizes it at each shift:
// the share of 2^12 of each token, 0 for a token it does not count, and
// the logarithm of the share, which do not depend on the shift.
type ansQuantizer struct {
	ideal []float64
	log   []int
}

// newANSQuantizer returns the quantizer of hist.
func newANSQuantizer(hist []uint32) *ansQuantizer {
	total := 0.0
	for _, n := range hist {
		total += float64(n)
	}
	q := &ansQuantizer{ideal: make([]float64, len(hist)), log: make([]int, len(hist))}
	for t, n := range hist {
		if n != 0 {
			q.ideal[t] = max(float64(n)*ansTabSize/total, 1)
			q.log[t] = int(math.Floor(math.Log2(q.ideal[t])))
		}
	}
	return q
}

// quantize returns the counts of quantizeANS at shift.
func (aq *ansQuantizer) quantize(shift int) []int32 {
	counts := make([]int32, len(aq.ideal))
	for t, ideal := range aq.ideal {
		if ideal == 0 {
			continue
		}
		l := aq.log[t]
		step := float64(int32(1) << (l - ansPrecision(l, shift)))
		q := float64(int32(1)<<l) + math.Round((ideal-float64(int32(1)<<l))/step)*step
		counts[t] = int32(min(q, ansTabSize-1))
	}
	omit := omittedCount(counts)
	sum := int32(0)
	for t, c := range counts {
		if t != omit {
			sum += c
		}
	}
	counts[omit] = ansTabSize - sum
	return counts
}

// exactANSCounts returns counts for hist that sum to 2^12, at least 1
// for each token it counts, by the largest remainders of their shares,
// which the general form gives exactly at the largest shift.
func exactANSCounts(hist []uint32) []int32 {
	total := 0.0
	for _, n := range hist {
		total += float64(n)
	}
	counts := make([]int32, len(hist))
	rem := make([]float64, len(hist))
	sum := int32(0)
	for t, n := range hist {
		if n != 0 {
			ideal := float64(n) * ansTabSize / total
			counts[t] = max(int32(ideal), 1)
			rem[t] = ideal - float64(counts[t])
			sum += counts[t]
		}
	}
	order := make([]int, 0, len(hist))
	for t, n := range hist {
		if n != 0 {
			order = append(order, t)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case rem[a] > rem[b]:
			return -1
		case rem[a] < rem[b]:
			return 1
		}
		return 0
	})
	for i := 0; sum < ansTabSize; i++ {
		counts[order[i%len(order)]]++
		sum++
	}
	for sum > ansTabSize {
		// Counts raised to 1 took more than 2^12: take from the largest.
		t := 0
		for i, c := range counts {
			if c > counts[t] {
				t = i
			}
		}
		counts[t]--
		sum--
	}
	return counts
}

// omittedCount returns the count that the general form omits: the first
// of those of the largest logarithm.
func omittedCount(counts []int32) int {
	omit, best := 0, -2
	for t, c := range counts {
		l := -1
		if c > 0 {
			l = bits.Len32(uint32(c)) - 1
		}
		if l > best {
			omit, best = t, l
		}
	}
	return omit
}

// writeGeneralANS writes counts in the general form at shift, and
// returns nil if they cannot be: if they do not sum to 2^12, or a count
// that is not omitted is not one the form gives at shift. The logarithm
// of each count plus 1 is coded in logCountCode, with a run of 4 or more
// counts equal to the one before, not after the omitted count, as a
// repetition.
func writeGeneralANS(counts []int32, shift int) *bitWriter {
	w := new(bitWriter)
	if !generalANS(w, counts, shift) {
		return nil
	}
	return w
}

// generalANS writes counts in the general form at shift to w, as
// writeGeneralANS does, and returns false, having written nothing, if
// they cannot be.
func generalANS(w *bitWriter, counts []int32, shift int) bool {
	length := max(len(counts), 3)
	if len(counts) < length {
		counts = append(slices.Clone(counts), make([]int32, length-len(counts))...)
	}
	omit := omittedCount(counts)
	sum := int32(0)
	for t, c := range counts {
		if c < 0 || c >= ansTabSize {
			return false
		}
		sum += c
		if t != omit && c > 0 {
			l := bits.Len32(uint32(c)) - 1
			if c&(1<<(l-ansPrecision(l, shift))-1) != 0 {
				return false
			}
		}
	}
	if sum != ansTabSize || counts[omit] <= 0 {
		return false
	}

	w.bool(false)
	w.bool(false)
	// shift + 1, from 1 to 14, as the number of its bits after the
	// leading one, in unary up to 3, and those bits.
	logBits := bits.Len(uint(shift+1)) - 1
	for range logBits {
		w.bool(true)
	}
	if logBits < 3 {
		w.bool(false)
	}
	w.u(uint(logBits), uint64(shift+1-1<<logBits))
	w.u8(uint32(length - 3))

	// The counts are of the tokens of an alphabet of at most 2^8.
	var inRun [maxTokens]bool
	for i := 0; i < length; {
		run := 0
		if i > 0 && i-1 != omit {
			for i+run < length && i+run != omit && counts[i+run] == counts[i-1] && run < 4+255 {
				run++
			}
		}
		if run >= 4 {
			c := logCountCode[ansLogTabSize+1]
			w.u(uint(c.length), uint64(c.bits))
			w.u8(uint32(run - 4))
			for k := i; k < i+run; k++ {
				inRun[k] = true
			}
			i += run
			continue
		}
		l := -1
		if counts[i] > 0 {
			l = bits.Len32(uint32(counts[i])) - 1
		}
		c := logCountCode[l+1]
		w.u(uint(c.length), uint64(c.bits))
		i++
	}
	for t, c := range counts {
		if inRun[t] || t == omit || c <= 0 {
			continue
		}
		l := bits.Len32(uint32(c)) - 1
		if n := ansPrecision(l, shift); n > 0 {
			w.u(uint(n), uint64(c-1<<l)>>(l-n))
		}
	}
	return true
}
