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

package av1

import "math"

// The specification defines no forward transform. Each one here starts
// from the transpose of the inverse transform of Section 7.13.2: the
// steps of the inverse run in reverse order, a rotation B by the
// opposite angle with its exchange first, the Hadamard steps H and the
// permutations transposed, without the clamping, which only bounds a
// conformant stream. An inverse 1D transform of length N is close to
// sqrt(N / 2) times an orthonormal one, so its transpose is close to
// N / 2 times its inverse; the rounding of the constants to 1 / 4096
// leaves each of its basis functions a gain that differs from that by
// up to 7e-4, which forwardGains corrects. forwardTransform then scales
// the 2D result to undo the shifts of Section 7.13.3.

// forwardHeadroom is the number of bits the input of the forward
// transforms is scaled up by, so that the rounding of their steps is
// small against the rounding of the coefficients.
const forwardHeadroom = 8

// maxForwardInput is the largest magnitude of a residual sample that
// forwardTransform takes, beyond what any bit depth produces; it clips
// larger ones, so that no int64 overflows.
const maxForwardInput = 1<<16 - 1

// round2Signed is Round2Signed of Section 4.7, which rounds halves away
// from zero.
func round2Signed(x int64, n uint) int64 {
	if x < 0 {
		return -round2Int64(-x, n)
	}
	return round2Int64(x, n)
}

// forwardNetwork applies the transpose of the steps of net to t.
func forwardNetwork(net txNetwork, t []int64) {
	for k := len(net) - 1; k >= 0; k-- {
		op := net[k]
		a, b := int(op.a), int(op.b)
		if op.hadamard {
			// H(a, b, 0) and H(b, a, 0) are both symmetric.
			if op.flip {
				a, b = b, a
			}
			x, y := t[a], t[b]
			t[a], t[b] = x+y, x-y
			continue
		}
		if op.flip {
			t[a], t[b] = t[b], t[a]
		}
		ta, tb := t[a], t[b]
		c, s := int64(op.cos), int64(op.sin)
		t[a] = round2Signed(ta*c+tb*s, 12)
		t[b] = round2Signed(tb*c-ta*s, 12)
	}
}

// permuteTranspose sets t[perm[i]] to t[i], negated for odd i if
// negateOdd is set: the transpose of permute.
func permuteTranspose(t []int64, perm []uint8, negateOdd bool) {
	var c [64]int64
	copy(c[:], t)
	for i, p := range perm {
		v := c[i]
		if negateOdd && i&1 != 0 {
			v = -v
		}
		t[p] = v
	}
}

// forwardADST4 is the transpose of the inverse ADST4 process of Section
// 7.13.2.6, whose output is
//
//	x0 = SINPI_1_9 T0 + SINPI_3_9 T1 + SINPI_4_9 T2 + SINPI_2_9 T3
//	x1 = SINPI_2_9 T0 + SINPI_3_9 T1 - SINPI_1_9 T2 - SINPI_4_9 T3
//	x2 = SINPI_3_9 T0                - SINPI_3_9 T2 + SINPI_3_9 T3
//	x3 = SINPI_4_9 T0 - SINPI_3_9 T1 + SINPI_2_9 T2 - SINPI_1_9 T3
//
// before Round2( x, 12 ), since SINPI_1_9 + SINPI_2_9 = SINPI_4_9.
func forwardADST4(t []int64) {
	x0, x1, x2, x3 := t[0], t[1], t[2], t[3]
	t[0] = round2Signed(sinpi19*x0+sinpi29*x1+sinpi39*x2+sinpi49*x3, 12)
	t[1] = round2Signed(sinpi39*(x0+x1-x3), 12)
	t[2] = round2Signed(sinpi49*x0-sinpi19*x1-sinpi39*x2+sinpi29*x3, 12)
	t[3] = round2Signed(sinpi29*x0-sinpi49*x1+sinpi39*x2-sinpi19*x3, 12)
}

// transpose1D applies the transpose of the inverse 1D transform kind to
// t, of length 1 << n.
func transpose1D(t []int64, kind tx1D, n int) {
	switch kind {
	case tx1DCT:
		forwardNetwork(dctNetworks[n], t)
		permuteTranspose(t, dctPerm[n], false)
	case tx1ADST, tx1FlipADST:
		if n == 2 {
			forwardADST4(t)
			return
		}
		permuteTranspose(t, adstOutPerm[n], true)
		forwardNetwork(adstNetworks[n], t)
		permuteTranspose(t, adstInPerm[n], false)
	default:
		// Each identity transform scales by a constant, its own
		// transpose.
		for i, x := range t {
			switch n {
			case 2:
				x = round2Signed(x*5793, 12)
			case 3:
				x *= 2
			case 4:
				x = round2Signed(x*11586, 12)
			default:
				x *= 4
			}
			t[i] = x
		}
	}
}

// forwardGainBits is the precision of forwardGains.
const forwardGainBits = 20

// forwardGains holds, for each 1D transform kind and length 1 << n, the
// factor in units of 2^-forwardGainBits by which forward1D scales the
// output k of transpose1D: N / 2 over the squared norm of the basis
// function k of the inverse transform, its output for the unit input k,
// so that inverse1D(forward1D(x)) is N / 2 times x up to the small
// differences between the basis functions that remain. The norms are
// computed from the inverse transforms in integers, at a scale of 2^24.
var forwardGains = buildForwardGains()

func buildForwardGains() (gains [4][7][]int64) {
	const scale = 24
	for kind := tx1DCT; kind <= tx1Identity; kind++ {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			gains[kind][n] = make([]int64, size)
			for k := range size {
				var t [64]int64
				t[k] = 1 << scale
				inverse1D(t[:size], kind, n, 62)
				var norm int64
				for _, v := range t[:size] {
					norm += v * v
				}
				d := norm >> forwardGainBits
				gains[kind][n][k] = (int64(size/2)<<(2*scale) + d/2) / d
			}
		}
	}
	return gains
}

// forward1D applies the forward 1D transform kind to t, of length 1 << n:
// transpose1D, with the gains of forwardGains.
func forward1D(t []int64, kind tx1D, n int) {
	transpose1D(t, kind, n)
	for k, g := range forwardGains[kind][n] {
		t[k] = round2Signed(t[k]*g, forwardGainBits)
	}
}

// forwardWHT inverts the inverse Walsh-Hadamard transform process of
// Section 7.13.2.10 exactly, by undoing its steps in reverse order: it
// returns the T that the process maps to t, each a multiple of
// 1 << shift.
func forwardWHT(t []int64, shift uint) {
	a1 := t[0] + t[1]
	d2 := t[3] - t[2]
	e := (a1 - d2) >> 1
	b0 := e - t[1]
	c0 := e - t[2]
	a0 := a1 - c0
	d0 := d2 + b0
	t[0], t[1], t[2], t[3] = a0<<shift, c0<<shift, d0<<shift, b0<<shift
}

// forwardTransform computes the coefficients of the residual for
// inverseTransform: it reads the h rows of w samples of residual, laid
// out as inverseTransform writes them, and writes Min(32, h) rows of
// Min(32, w) coefficients to coeffs, the lowest frequencies, which are
// all that a 64-point transform codes.
//
// inverseTransform maps the coefficients back to the residual up to the
// rounding of the coefficients and of the inverse transform, if the
// residual is within the 64-point transform's lowest frequencies, for a
// residual whose samples are below 1 << bitDepth in magnitude. When
// lossless is set it does so exactly, for the Walsh-Hadamard transform.
// Samples beyond maxForwardInput are clipped to it, and a coefficient
// outside the range of an int32 saturates.
//
// It panics if typ is not valid at txSz, if lossless is set at a size
// other than TX_4X4, or if residual or coeffs is too short.
func forwardTransform(coeffs, residual []int32, txSz txSize, typ txType, lossless bool) {
	var x [64 * 64]int64
	forwardTransformScratch(&x, coeffs, residual, txSz, typ, lossless)
}

// forwardTransformScratch is forwardTransform with x as scratch space,
// which the encoder passes so that the space is not cleared on every
// call.
func forwardTransformScratch(x *[64 * 64]int64, coeffs, residual []int32, txSz txSize, typ txType, lossless bool) {
	if !validTransform(txSz, typ) || lossless && txSz != tx4x4 {
		panic("av1: invalid transform")
	}
	log2W, log2H := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
	w, h := 1<<log2W, 1<<log2H
	tw, th := min(w, 32), min(h, 32)
	residual = residual[:w*h]
	coeffs = coeffs[:tw*th]
	kinds := txTypeKinds[typ]
	flipUD, flipLR := txFlips(typ)

	for i := range h {
		yy := i
		if flipUD {
			yy = h - 1 - i
		}
		for j := range w {
			xx := j
			if flipLR {
				xx = w - 1 - j
			}
			x[i*w+j] = clip3(-maxForwardInput, maxForwardInput, int64(residual[yy*w+xx]))
		}
	}

	var t [64]int64
	for j := range w {
		col := t[:h]
		for i := range col {
			col[i] = x[i*w+j]
		}
		if lossless {
			forwardWHT(col, 0)
		} else {
			for i := range col {
				col[i] <<= forwardHeadroom
			}
			forward1D(col, kinds[0], log2H)
		}
		for i, v := range col[:th] {
			x[i*w+j] = v
		}
	}

	// The inverse transform scales by 2^-(rowShift + 4) and, at a 2:1
	// size, by 2896 / 4096. forward1D scales by w / 2 and h / 2 times
	// the inverses of the inverse 1D transforms, and the input was
	// scaled by 1 << forwardHeadroom.
	shift := uint(forwardHeadroom + log2W - 1 + log2H - 1 - 4 - int(transformRowShift[txSz]))
	rect := log2W-log2H == 1 || log2H-log2W == 1
	for i := range th {
		row := t[:w]
		copy(row, x[i*w:(i+1)*w])
		if lossless {
			forwardWHT(row, 2)
		} else {
			forward1D(row, kinds[1], log2W)
		}
		for j, v := range row[:tw] {
			switch {
			case lossless:
			case rect:
				v = divRoundSigned(v*4096, 2896<<shift)
			default:
				v = round2Signed(v, shift)
			}
			coeffs[i*tw+j] = int32(clip3(math.MinInt32, math.MaxInt32, v))
		}
	}
}

// divRoundSigned returns x / d, for d > 0, rounded to the nearest
// integer with halves away from zero.
func divRoundSigned(x, d int64) int64 {
	if x < 0 {
		return -((-x + d/2) / d)
	}
	return (x + d/2) / d
}
