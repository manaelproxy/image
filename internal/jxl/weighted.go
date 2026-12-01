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

import "math/bits"

// The self-correcting predictor (Sneyers et al. 2025, Section 5.2.4)
// predicts a sample from four sub-predictors, each weighted by how small
// its errors were at the samples around it, and corrects them by the
// errors of the prediction there. It works on samples scaled by 8, and
// its integer arithmetic is that of weighted::State in libjxl's
// lib/jxl/modular/encoding/context_predict.h, which a decoder must
// follow bit for bit, including where 64-bit products wrap and 64-bit
// errors are kept in 32 bits.

// wpExtraBits is the number of bits by which the predictor scales the
// samples, and wpRound what it adds before it scales them back
// (kPredExtraBits and kPredictionRound).
const (
	wpExtraBits = 3
	wpRound     = 1<<wpExtraBits>>1 - 1
)

// wpHeader holds the parameters of the self-correcting predictor that a
// Modular stream gives in its group header (weighted::Header in
// lib/jxl/modular/encoding/context_predict.h): the factors by which the
// sub-predictors 1 to 3 correct their prediction, and the largest weight
// of each sub-predictor, of which a quarter of a bit is the unit.
type wpHeader struct {
	p1C, p2C                     int64
	p3Ca, p3Cb, p3Cc, p3Cd, p3Ce int64
	w                            [4]uint32
}

// defaultWPHeader is the header of the all_default bit.
var defaultWPHeader = wpHeader{p1C: 16, p2C: 10, p3Ca: 7, p3Cb: 7, p3Cc: 7, w: [4]uint32{13, 12, 12, 12}}

// readWPHeader reads the parameters of the self-correcting predictor: an
// all_default bit, or 5 bits for each factor and 4 for each weight.
func readWPHeader(r *bitReader) wpHeader {
	if r.bool() {
		return defaultWPHeader
	}
	var h wpHeader
	for _, p := range []*int64{&h.p1C, &h.p2C, &h.p3Ca, &h.p3Cb, &h.p3Cc, &h.p3Cd, &h.p3Ce} {
		*p = int64(r.u(5))
	}
	for i := range h.w {
		h.w[i] = r.u(4)
	}
	return h
}

// wpDivisors approximates division by 1 to 64 as a multiplication by
// 2^24 / (i + 1) and a shift, as the predictor divides.
var wpDivisors = func() (t [64]uint32) {
	for i := range t {
		t[i] = (1 << 24) / uint32(i+1)
	}
	return t
}()

// wpState is the state of the self-correcting predictor in one channel:
// the errors of each sub-predictor and of the prediction in the row
// above and the current one, of which each takes xsize + 2 entries and
// which alternate between the two halves of the slices.
type wpState struct {
	h          *wpHeader
	xsize      int
	prediction [4]int64
	// pred is the prediction of the current sample, scaled, before it is
	// rounded.
	pred       int64
	predErrors [4][]uint32
	errors     []int32
}

func newWPState(h *wpHeader, xsize int) *wpState {
	s := &wpState{h: h, xsize: xsize, errors: make([]int32, 2*(xsize+2))}
	for i := range s.predErrors {
		s.predErrors[i] = make([]uint32, 2*(xsize+2))
	}
	return s
}

// rows returns where the errors of row y and of the row above start.
func (s *wpState) rows(y int) (cur, prev int) {
	if y&1 != 0 {
		return 0, s.xsize + 2
	}
	return s.xsize + 2, 0
}

// errorWeight approximates 4 + maxWeight·2^24 / (x + 1).
func errorWeight(x uint64, maxWeight uint32) uint32 {
	shift := max(bits.Len64(x+1)-1-5, 0)
	return 4 + maxWeight*wpDivisors[x>>shift]>>shift
}

// weightedAverage approximates the average of p weighted by w, whose sum
// is at least 16: the weights are scaled to sum to 16 to 31 and the sum
// divided by a multiplication.
func weightedAverage(p *[4]int64, w [4]uint32) int64 {
	sum := w[0] + w[1] + w[2] + w[3]
	shift := bits.Len32(sum) - 1 - 4
	sum = 0
	for i := range w {
		w[i] >>= shift
		sum += w[i]
	}
	total := int64(sum>>1) - 1
	for i := range p {
		total += p[i] * int64(w[i])
	}
	return total * int64(wpDivisors[sum-1]) >> 24
}

// predict returns the prediction of the sample at x, y from its
// neighbours n, w, ne, nw and nn, unscaled, and the error of the
// prediction around it of largest magnitude, which is property 15.
func (s *wpState) predict(x, y int, n, w, ne, nw, nn int64) (prediction int64, maxError int32) {
	cur, prev := s.rows(y)
	posN := prev + x
	posNE, posNW := posN, posN
	if x < s.xsize-1 {
		posNE++
	}
	if x > 0 {
		posNW--
	}
	// The errors at posN and posNW also hold those of W and WW, which
	// update added to them.
	var weights [4]uint32
	for i, e := range s.predErrors {
		weights[i] = errorWeight(uint64(e[posN]+e[posNE]+e[posNW]), s.h.w[i])
	}
	n, w, ne, nw, nn = n<<wpExtraBits, w<<wpExtraBits, ne<<wpExtraBits, nw<<wpExtraBits, nn<<wpExtraBits

	var teW int64
	if x > 0 {
		teW = int64(s.errors[cur+x-1])
	}
	teN, teNW, teNE := int64(s.errors[posN]), int64(s.errors[posNW]), int64(s.errors[posNE])
	m := teW
	for _, e := range [...]int64{teN, teNW, teNE} {
		if abs64(e) > abs64(m) {
			m = e
		}
	}
	maxError = int32(m)

	sumWN := teN + teW
	h := s.h
	s.prediction[0] = w + ne - n
	s.prediction[1] = n - ((sumWN + teNE) * h.p1C >> 5)
	s.prediction[2] = w - ((sumWN + teNW) * h.p2C >> 5)
	s.prediction[3] = n - ((teNW*h.p3Ca + teN*h.p3Cb + teNE*h.p3Cc + (nn-n)*h.p3Cd + (nw-w)*h.p3Ce) >> 5)
	s.pred = weightedAverage(&s.prediction, weights)

	// Unless the errors at N, W and NW have the same sign, the prediction
	// is clamped to the range of W, N and NE.
	if (teN^teW)|(teN^teNW) <= 0 {
		s.pred = min(max(s.pred, min(w, n, ne)), max(w, n, ne))
	}
	return (s.pred + wpRound) >> wpExtraBits, maxError
}

// update records the errors of the prediction of the sample at x, y,
// which was v. The error of each sub-predictor is also added to that
// at NE, where it counts for the samples E and EE of the next row.
func (s *wpState) update(v int32, x, y int) {
	cur, prev := s.rows(y)
	val := int64(v) << wpExtraBits
	s.errors[cur+x] = int32(s.pred - val)
	for i := range s.predErrors {
		e := uint32((abs64(s.prediction[i]-val) + wpRound) >> wpExtraBits)
		s.predErrors[i][cur+x] = e
		s.predErrors[i][prev+x+1] += e
	}
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
