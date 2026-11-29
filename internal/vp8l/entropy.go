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

package vp8l

import (
	"math"
	"math/bits"
	"slices"
	"sync"
)

// The transform choices compare candidates by the number of bits an
// ideal entropy coder would take for the values they produce: a value that
// occurs h times among T takes log2(T/h) bits, so a histogram h of T values
// takes T·log2(T) − Σ h·log2(h) bits in all. The prefix codes of Section
// 3.7 come close to that for each channel of the coded image, so the
// estimate follows the coded size more closely than the magnitudes of the
// values do. It ignores backward references and the color cache, which are
// chosen later from the transformed image.

// log2TableBits is the number of bits of the counts whose base-2
// logarithm is tabulated. A larger count is shifted right until it fits,
// which is exact in its exponent and leaves an error below
// 1 / (2^(log2TableBits-1) · ln 2), less than a thousandth of a bit, in
// the rest.
const (
	log2TableBits = 12
	log2TableSize = 1 << log2TableBits
)

var log2Table = sync.OnceValue(func() []float64 {
	t := make([]float64, log2TableSize)
	for x := 1; x < len(t); x++ {
		t[x] = math.Log2(float64(x))
	}
	return t
})

// log2Count returns log2(x) for a count x of at least 1.
func log2Count(t []float64, x uint32) float64 {
	if x < log2TableSize {
		return t[x]
	}
	shift := bits.Len32(x) - log2TableBits
	return float64(shift) + t[x>>shift]
}

// entropyBits returns the number of bits an ideal entropy coder takes for
// the values counted by h.
//
// It sums n·(log2(T) − log2(n)) over the counts rather than subtracting
// Σ n·log2(n) from T·log2(T): each term is then at least 0, and exactly 0
// for a histogram of one value. The difference of the two large products
// is not, where a multiply and add are fused, as Go allows on arm64, and
// the comparisons of the transform choices would then see a constant
// channel as cheaper or dearer than leaving it alone.
func entropyBits(h []uint32) float64 {
	t := log2Table()
	var total uint32
	for _, n := range h {
		total += n
	}
	if total == 0 {
		return 0
	}
	lt := log2Count(t, total)
	sum := 0.0
	for _, n := range h {
		if n > 0 {
			sum += float64(n) * (lt - log2Count(t, n))
		}
	}
	return sum
}

// symbolModel is the histogram of the values of one alphabet chosen so
// far, kept with the base-2 logarithm of each count. Coding v takes
// log2(T) − log2(counts[v]) bits by the histogram, where T is its total,
// so candidates that each add as many values are compared by the sum of
// log2(counts[v]) over the values they add: the larger the sum, the fewer
// the bits. A candidate's own values are not counted while it is
// compared, which makes little difference once the histogram holds more
// values than one block.
//
// Every count starts from a prior of at least 1, so that a value not seen
// yet has a finite cost.
type symbolModel struct {
	counts []uint32
	log2   []float64
	prior  []uint32
}

// newSymbolModel returns a model of an alphabet of len(prior) values whose
// counts start at prior.
func newSymbolModel(prior []uint32) *symbolModel {
	t := log2Table()
	m := &symbolModel{counts: slices.Clone(prior), log2: make([]float64, len(prior)), prior: prior}
	for v, n := range prior {
		m.log2[v] = log2Count(t, n)
	}
	return m
}

// add counts the value v.
func (m *symbolModel) add(t []float64, v int) {
	m.counts[v]++
	m.log2[v] = log2Count(t, m.counts[v])
}

// bits returns the entropyBits of the values added, without the prior.
func (m *symbolModel) bits() float64 {
	h := make([]uint32, len(m.counts))
	for v, n := range m.counts {
		h[v] = n - m.prior[v]
	}
	return entropyBits(h)
}

// uniformPrior returns a prior of 1 for each of n values.
func uniformPrior(n int) []uint32 {
	p := make([]uint32, n)
	for v := range p {
		p[v] = 1
	}
	return p
}

// priorBits shapes the prior of a residual histogram: before any pixel is
// counted, a residual of magnitude m, read as a signed 8-bit value, is
// taken to have occurred 1 << (priorBits - m) times, and once for m of
// priorBits or more.
//
// Without it, a value no block has produced yet costs the same however
// large it is, so the first blocks can settle on a prediction that
// reproduces the pixels themselves, for example mode 0 on a dark image,
// and the blocks after them follow, because their residuals are then the
// values seen before. The prior expresses that a prediction is expected
// to leave small residuals; it is a few dozen pixels' worth of counts,
// which the counts of the image soon outweigh.
const priorBits = 4

// residualPrior returns the prior of priorBits for the 256 values of a
// channel.
func residualPrior() []uint32 {
	p := make([]uint32, 256)
	for v := range p {
		m := abs(int(int8(v)))
		p[v] = 1
		if m < priorBits {
			p[v] = 1 << (priorBits - m)
		}
	}
	return p
}

// channelBits returns the entropyBits of each channel of argb, indexed by
// codeGreen, codeRed, codeBlue and codeAlpha.
func channelBits(argb []uint32) [4]float64 {
	var h [4][256]uint32
	for _, p := range argb {
		h[codeGreen][green(p)]++
		h[codeRed][red(p)]++
		h[codeBlue][blue(p)]++
		h[codeAlpha][alpha(p)]++
	}
	var bits [4]float64
	for c := range h {
		bits[c] = entropyBits(h[c][:])
	}
	return bits
}

// pixelModels holds a symbolModel for each channel of the pixels chosen so
// far, indexed by codeGreen, codeRed, codeBlue and codeAlpha.
type pixelModels [4]*symbolModel

// newPixelModels returns models whose counts start at the residual prior.
func newPixelModels() pixelModels {
	prior := residualPrior()
	var m pixelModels
	for c := range m {
		m[c] = newSymbolModel(prior)
	}
	return m
}

// add counts the channels of p.
func (m pixelModels) add(t []float64, p uint32) {
	m[codeGreen].add(t, int(green(p)))
	m[codeRed].add(t, int(red(p)))
	m[codeBlue].add(t, int(blue(p)))
	m[codeAlpha].add(t, int(alpha(p)))
}

// bits returns the bits of the channels, summed.
func (m pixelModels) bits() float64 {
	n := 0.0
	for _, c := range m {
		n += c.bits()
	}
	return n
}
