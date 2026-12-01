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

// ANS distributions (Sneyers et al. 2025, Section 8.2.2) and the alias
// tables that decode them (Section 8.1.3).

// readANSDistributions reads the distributions of n clusters and returns
// their alias tables, for alphabets of at most 2^logAlphaSize tokens
// (DecodeANSCodes in lib/jxl/dec_ans.cc).
func readANSDistributions(r *bitReader, n int, logAlphaSize uint32) []aliasTable {
	tables := make([]aliasTable, n)
	for i := range tables {
		counts := readANSDistribution(r)
		if r.err != nil {
			return nil
		}
		// The alphabet is checked before the trailing zeros are dropped,
		// as libjxl checks it.
		if len(counts) > 1<<logAlphaSize {
			r.invalid("ANS distribution of %d tokens for an alphabet of %d", len(counts), 1<<logAlphaSize)
			return nil
		}
		tables[i] = newAliasTable(counts, logAlphaSize)
	}
	return tables
}

// logCountCode is the fixed prefix code of the logarithms of the counts
// of a distribution: entry k gives, for the symbol k, which is a
// logarithm plus 1 or 13 for a repetition, its length and its bits in the
// order they are read, first in the low bit (the static table of
// ReadHistogram in lib/jxl/dec_ans.cc).
var logCountCode = [14]struct{ length, bits uint8 }{
	{5, 0b10001}, {4, 0b1011}, {4, 0b1111}, {4, 0b0011}, {4, 0b1001},
	{4, 0b0111}, {3, 0b100}, {3, 0b010}, {3, 0b101}, {3, 0b110},
	{3, 0b000}, {6, 0b100001}, {7, 0b0000001}, {7, 0b1000001},
}

// logCountTable decodes logCountCode from the next 7 bits: each entry
// is a symbol and its length.
var logCountTable = func() (t [128][2]uint8) {
	for s, c := range logCountCode {
		for i := uint32(c.bits); i < 128; i += 1 << c.length {
			t[i] = [2]uint8{uint8(s), c.length}
		}
	}
	return t
}()

// readANSDistribution reads one distribution, a count for each token
// that sums to 2^12 (Section 8.2.2; ReadHistogram in lib/jxl/dec_ans.cc,
// whose checks it makes).
func readANSDistribution(r *bitReader) []int32 {
	if r.bool() {
		// One or two tokens, the first of a 12-bit count when two.
		n := r.u(1) + 1
		s0 := r.u8()
		if n == 1 {
			counts := make([]int32, s0+1)
			counts[s0] = ansTabSize
			return counts
		}
		s1 := r.u8()
		if r.err == nil && s0 == s1 {
			r.invalid("ANS distribution of the same token twice")
			return nil
		}
		counts := make([]int32, max(s0, s1)+1)
		counts[s0] = int32(r.u(ansLogTabSize))
		counts[s1] = ansTabSize - counts[s0]
		return counts
	}
	if r.bool() {
		// A flat distribution of 1 to 256 tokens, with the larger counts
		// first (CreateFlatHistogram in lib/jxl/ans_common.h).
		n := int32(r.u8()) + 1
		counts := make([]int32, n)
		for i := range counts {
			counts[i] = ansTabSize / n
			if int32(i) < ansTabSize%n {
				counts[i]++
			}
		}
		return counts
	}

	// The general case. shift is 0 to 13, coded as a number of bits up to
	// 3, unary, and then that many bits; it sets how many bits of each
	// count are given.
	logBits := uint(0)
	for logBits < 3 && r.bool() {
		logBits++
	}
	shift := (r.u(logBits) | 1<<logBits) - 1
	if r.err == nil && shift > ansLogTabSize+1 {
		r.invalid("ANS distribution shift %d", shift)
		return nil
	}
	length := int(r.u8()) + 3
	if r.err != nil {
		return nil
	}

	// The logarithm of each count plus 1, 0 for a zero count, or 13 for a
	// run of 4 + U8() counts equal to the one before it. The largest
	// count, the first of the largest logarithm, is not given: it is what
	// the others leave of 2^12.
	logCounts := make([]int32, length)
	runs := make([]int32, length)
	omitLog, omitPos := int32(-1), -1
	for i := 0; i < length; i++ {
		e := logCountTable[r.peek(7)]
		r.skip(uint64(e[1]))
		logCounts[i] = int32(e[0]) - 1
		if logCounts[i] == ansLogTabSize {
			run := int(r.u8())
			runs[i] = int32(run) + 5
			i += run + 3
			continue
		}
		if logCounts[i] > omitLog {
			omitLog, omitPos = logCounts[i], i
		}
	}
	if r.err != nil {
		return nil
	}
	if omitPos < 0 || omitPos+1 < length && logCounts[omitPos+1] == ansLogTabSize {
		r.invalid("ANS distribution without a count to omit")
		return nil
	}

	counts := make([]int32, length)
	total := int32(0)
	prev, left := int32(0), int32(0)
	for i := range counts {
		if runs[i] != 0 {
			left = runs[i] - 1
			if i > 0 {
				prev = counts[i-1]
			} else {
				prev = 0
			}
		}
		if left > 0 {
			counts[i] = prev
			left--
		} else {
			l := logCounts[i]
			switch {
			case i == omitPos || l < 0:
				continue
			case shift == 0 || l == 0:
				counts[i] = 1 << l
			default:
				// The count has l+1 bits, the first a 1 and as many of the
				// others as the precision allows given
				// (GetPopulationCountPrecision in lib/jxl/ans_common.h).
				n := max(min(l, int32(shift)-(ansLogTabSize-l)>>1), 0)
				counts[i] = 1<<l + int32(r.u(uint(n)))<<(l-n)
			}
		}
		total += counts[i]
	}
	if r.err != nil {
		return nil
	}
	counts[omitPos] = ansTabSize - total
	if counts[omitPos] <= 0 {
		r.invalid("ANS distribution whose counts exceed 2^12")
		return nil
	}
	return counts
}

// aliasTable maps the 2^12 slots of a distribution to its tokens, in the
// way of the alias method (Section 8.1.3; AliasTable in
// lib/jxl/ans_common.h). The slots are split into 2^logAlphaSize
// buckets of equal size, one for each token. A bucket holds the slots of
// its own token up to its cutoff and those of one other token, its
// alias, after it.
type aliasTable struct {
	logBucketSize uint32
	buckets       []aliasBucket
	counts        []int32
}

type aliasBucket struct {
	cutoff uint32
	alias  uint32
	// offset is the number of slots of the alias in buckets before this
	// one, less the cutoff, so that a position in the bucket at or after
	// the cutoff plus it is the offset of the slot among the alias's.
	offset uint32
}

// newAliasTable builds the alias table of counts, which sum to 2^12, for
// an alphabet of 2^logAlphaSize tokens. Which slot goes to which token is
// part of the format, so the table is built as InitAliasTable in
// lib/jxl/ans_common.cc builds it: buckets with more slots than they
// hold give the excess, from the end of their slots, to buckets with
// fewer, each taken from the top of a stack of each kind.
func newAliasTable(counts []int32, logAlphaSize uint32) aliasTable {
	for len(counts) > 0 && counts[len(counts)-1] == 0 {
		counts = counts[:len(counts)-1]
	}
	if len(counts) == 0 {
		counts = []int32{ansTabSize}
	}
	n := 1 << logAlphaSize
	size := int32(ansTabSize >> logAlphaSize)
	t := aliasTable{logBucketSize: ansLogTabSize - logAlphaSize, buckets: make([]aliasBucket, n), counts: counts}

	// A token that takes every slot leaves the state as it is: each
	// bucket is all alias, and the offset of a slot is its position.
	for s, c := range counts {
		if c == ansTabSize {
			for i := range t.buckets {
				t.buckets[i] = aliasBucket{alias: uint32(s), offset: uint32(int32(i) * size)}
			}
			return t
		}
	}

	cutoffs := make([]int32, n)
	var over, under []int
	for i := range cutoffs {
		if i < len(counts) {
			cutoffs[i] = counts[i]
		}
		switch {
		case cutoffs[i] > size:
			over = append(over, i)
		case cutoffs[i] < size:
			under = append(under, i)
		}
	}
	for len(over) > 0 {
		o := over[len(over)-1]
		over = over[:len(over)-1]
		u := under[len(under)-1]
		under = under[:len(under)-1]
		cutoffs[o] -= size - cutoffs[u]
		t.buckets[u].alias = uint32(o)
		t.buckets[u].offset = uint32(cutoffs[o])
		switch {
		case cutoffs[o] < size:
			under = append(under, o)
		case cutoffs[o] > size:
			over = append(over, o)
		}
	}
	for i := range t.buckets {
		b := &t.buckets[i]
		if cutoffs[i] == size {
			*b = aliasBucket{alias: uint32(i)}
		} else {
			b.offset -= uint32(cutoffs[i])
			b.cutoff = uint32(cutoffs[i])
		}
	}
	return t
}

// lookup returns the token of slot x, the offset of the slot among the
// token's and the token's count (AliasTable::Lookup in
// lib/jxl/ans_common.h).
func (t *aliasTable) lookup(x uint32) (token, offset, count uint32) {
	b := &t.buckets[x>>t.logBucketSize]
	pos := x & (1<<t.logBucketSize - 1)
	if pos < b.cutoff {
		token, offset = x>>t.logBucketSize, pos
	} else {
		token, offset = b.alias, b.offset+pos
	}
	if int(token) < len(t.counts) {
		count = uint32(t.counts[token])
	}
	return token, offset, count
}
