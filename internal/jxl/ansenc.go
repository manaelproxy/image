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
)

// ANS distributions and rANS coding of the encoder (Sneyers et al. 2025,
// Sections 8.1.3 and 8.2.2), which readANSDistribution and
// symbolDecoder.token read.

// writeANSStream writes, to a new writer, what follows the context map
// of a stream coded with ANS: the choice of ANS and the size of its
// alphabets, the configuration of each cluster, the distribution of each
// cluster, chosen for hists, its histogram of tokens, and the tokens,
// coded from the last to the first.
func writeANSStream(configs []hybridUint, hists [][]uint32, tokens []streamToken) *bitWriter {
	w := new(bitWriter)
	counts, logAlphaSize := writeANSCodes(w, configs, hists)
	writeANSTokens(w, counts, logAlphaSize, tokens)
	return w
}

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
	// slots[c][start[c][t]+o] is the slot of offset o of token t in the
	// alias table of cluster c, the inverse of aliasTable.lookup.
	slots := make([][]uint16, len(counts))
	starts := make([][]uint32, len(counts))
	used := make([]bool, len(counts))
	for _, t := range tokens {
		used[t.cluster] = true
	}
	for c, cs := range counts {
		if !used[c] {
			continue
		}
		table := newAliasTable(cs, logAlphaSize)
		start := make([]uint32, len(table.counts)+1)
		for t, n := range table.counts {
			start[t+1] = start[t] + uint32(n)
		}
		s := make([]uint16, ansTabSize)
		for x := range uint32(ansTabSize) {
			t, o, _ := table.lookup(x)
			s[start[t]+o] = uint16(x)
		}
		slots[c], starts[c] = s, start
	}
	x := uint64(ansFinalState)
	words := make([]int32, len(tokens))
	for i := len(tokens) - 1; i >= 0; i-- {
		t := &tokens[i]
		f := uint64(counts[t.cluster][t.token])
		words[i] = -1
		if x >= f<<20 {
			words[i] = int32(x & 0xffff)
			x >>= 16
		}
		x = (x/f)<<ansLogTabSize + uint64(slots[t.cluster][starts[t.cluster][t.token]+uint32(x%f)])
	}
	w.u(32, x)
	for i, t := range tokens {
		if words[i] >= 0 {
			w.u(16, uint64(words[i]))
		}
		w.u(uint(t.nbits), uint64(t.raw))
	}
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

	var best []int32
	var bestW *bitWriter
	bestCost := math.Inf(1)
	try := func(counts []int32, w *bitWriter) {
		if w == nil {
			return
		}
		cost := float64(w.n)
		for t, n := range hist[:size] {
			if n != 0 {
				if t >= len(counts) || counts[t] <= 0 {
					return
				}
				cost += float64(n) * (ansLogTabSize - math.Log2(float64(counts[t])))
			}
		}
		if cost < bestCost {
			best, bestW, bestCost = counts, w, cost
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

	for shift := 0; shift <= ansLogTabSize+1; shift++ {
		counts := quantizeANS(hist[:size], shift)
		try(counts, writeGeneralANS(counts, shift))
	}
	exact := exactANSCounts(hist[:size])
	try(exact, writeGeneralANS(exact, ansLogTabSize+1))
	return best, bestW
}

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
	total := 0.0
	for _, n := range hist {
		total += float64(n)
	}
	counts := make([]int32, len(hist))
	for t, n := range hist {
		if n == 0 {
			continue
		}
		ideal := max(float64(n)*ansTabSize/total, 1)
		l := int(math.Floor(math.Log2(ideal)))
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
	length := max(len(counts), 3)
	counts = append(slices.Clone(counts), make([]int32, length-len(counts))...)
	omit := omittedCount(counts)
	sum := int32(0)
	for t, c := range counts {
		if c < 0 || c >= ansTabSize {
			return nil
		}
		sum += c
		if t != omit && c > 0 {
			l := bits.Len32(uint32(c)) - 1
			if c&(1<<(l-ansPrecision(l, shift))-1) != 0 {
				return nil
			}
		}
	}
	if sum != ansTabSize || counts[omit] <= 0 {
		return nil
	}

	w := new(bitWriter)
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

	inRun := make([]bool, length)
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
	return w
}
