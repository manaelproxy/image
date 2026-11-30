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
//
// The transposes of the DCT and of the ADST8 and ADST16 networks are
// unrolled into a function for each length in forward_gen.go, which
// TestForwardGenerated writes from the networks of
// transform_ref_test.go: each step becomes an assignment with its
// constants, the permutations become the naming of the values, and what
// a 64-point transform does not code is left out. Each function
// computes what applying the steps one by one computes, rounding for
// rounding.

// forwardHeadroom is the number of bits the input of the forward
// transforms is scaled up by, so that the rounding of their steps is
// small against the rounding of the coefficients.
const forwardHeadroom = 8

// maxForwardInput is the largest magnitude of a residual sample that
// forwardTransform takes, beyond what any bit depth produces; it clips
// larger ones, so that no int64 overflows.
const maxForwardInput = 1<<16 - 1

// round2Signed is Round2Signed of Section 4.7, which rounds halves away
// from zero, for n > 0: x >> 63 takes 1 from a negative x, so that its
// half rounds down.
func round2Signed(x int64, n uint) int64 {
	return (x + 1<<(n-1) + x>>63) >> n
}

// forwardGainBits is the precision of forwardGains.
const forwardGainBits = 20

// forwardGains holds, for each 1D transform kind and length 1 << n, the
// factor in units of 2^-forwardGainBits by which the forward 1D
// transform scales the output k of the transpose of the inverse: N / 2
// over the squared norm of the basis function k of the inverse
// transform, its output for the unit input k, so that the inverse of
// the forward 1D transform of x is N / 2 times x up to the small
// differences between the basis functions that remain. The norms are
// computed from the inverse transforms in integers, at a scale of 2^24.
// There are gains for the outputs that a transform codes, the first 32
// of a 64-point one.
var forwardGains = buildForwardGains()

func buildForwardGains() (gains [4][7][]int64) {
	const scale = 24
	for kind := tx1DCT; kind <= tx1Identity; kind++ {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			gains[kind][n] = make([]int64, min(size, 32))
			for k := range gains[kind][n] {
				var t [64]int64
				t[k] = 1 << scale
				inverse1D(&t, kind, n, 62)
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

// forwardGain returns Round2Signed(x g, forwardGainBits), x scaled by a
// gain of forwardGains.
func forwardGain(x, g int64) int64 {
	return round2Signed(x*g, forwardGainBits)
}

// forward1D applies the forward 1D transform kind to the first 1 << n
// elements of t: the transpose of the inverse 1D transform, with the
// gains of forwardGains. A FLIPADST is the ADST, since forwardTransform
// reverses the residual instead. The calls are direct, so that t does
// not escape.
func forward1D(t *[64]int64, kind tx1D, n int) {
	switch kind {
	case tx1DCT:
		switch n {
		case 2:
			forwardDCT4(t)
		case 3:
			forwardDCT8(t)
		case 4:
			forwardDCT16(t)
		case 5:
			forwardDCT32(t)
		default:
			forwardDCT64(t)
		}
	case tx1ADST, tx1FlipADST:
		switch n {
		case 2:
			forwardADST4(t)
		case 3:
			forwardADST8(t)
		default:
			forwardADST16(t)
		}
	default:
		switch n {
		case 2:
			forwardIdentity4(t)
		case 3:
			forwardIdentity8(t)
		case 4:
			forwardIdentity16(t)
		default:
			forwardIdentity32(t)
		}
	}
}

// forwardADST4 is the forward 1D transform for the ADST of 4 points:
// the transpose of the inverse ADST4 process of Section 7.13.2.6, whose
// output is
//
//	x0 = SINPI_1_9 T0 + SINPI_3_9 T1 + SINPI_4_9 T2 + SINPI_2_9 T3
//	x1 = SINPI_2_9 T0 + SINPI_3_9 T1 - SINPI_1_9 T2 - SINPI_4_9 T3
//	x2 = SINPI_3_9 T0                - SINPI_3_9 T2 + SINPI_3_9 T3
//	x3 = SINPI_4_9 T0 - SINPI_3_9 T1 + SINPI_2_9 T2 - SINPI_1_9 T3
//
// before Round2( x, 12 ), since SINPI_1_9 + SINPI_2_9 = SINPI_4_9.
func forwardADST4(t *[64]int64) {
	g := forwardGains[tx1ADST][2][:4]
	x0, x1, x2, x3 := t[0], t[1], t[2], t[3]
	t[0] = forwardGain(round2Signed(sinpi19*x0+sinpi29*x1+sinpi39*x2+sinpi49*x3, 12), g[0])
	t[1] = forwardGain(round2Signed(sinpi39*(x0+x1-x3), 12), g[1])
	t[2] = forwardGain(round2Signed(sinpi49*x0-sinpi19*x1-sinpi39*x2+sinpi29*x3, 12), g[2])
	t[3] = forwardGain(round2Signed(sinpi29*x0-sinpi49*x1+sinpi39*x2-sinpi19*x3, 12), g[3])
}

// The forward 1D transforms for the identity. Each inverse identity
// transform of Sections 7.13.2.11 to 7.13.2.14 scales by a constant,
// its own transpose.

func forwardIdentity4(t *[64]int64) {
	for i, g := range forwardGains[tx1Identity][2][:4] {
		t[i] = forwardGain(round2Signed(t[i]*5793, 12), g)
	}
}

func forwardIdentity8(t *[64]int64) {
	for i, g := range forwardGains[tx1Identity][3][:8] {
		t[i] = forwardGain(t[i]*2, g)
	}
}

func forwardIdentity16(t *[64]int64) {
	for i, g := range forwardGains[tx1Identity][4][:16] {
		t[i] = forwardGain(round2Signed(t[i]*11586, 12), g)
	}
}

func forwardIdentity32(t *[64]int64) {
	for i, g := range forwardGains[tx1Identity][5][:32] {
		t[i] = forwardGain(t[i]*4, g)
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
	if lossless {
		forwardLossless(coeffs, residual, typ)
		return
	}
	kinds := txTypeKinds[typ]
	flipUD, flipLR := txFlips(typ)

	// Column j is transformed in place at x[64 j:], from column j of
	// the residual as the flips of Section 7.12.3 reorder it.
	start, step := 0, w
	if flipUD {
		start, step = (h-1)*w, -w
	}
	for j := range w {
		col := (*[64]int64)(x[j*64:])
		k := start + j
		if flipLR {
			k = start + w - 1 - j
		}
		for i := range h {
			col[i] = clip3(-maxForwardInput, maxForwardInput, int64(residual[k])) << forwardHeadroom
			k += step
		}
		forward1D(col, kinds[0], log2H)
	}

	// The inverse transform scales by 2^-(rowShift + 4) and, at a 2:1
	// size, by 2896 / 4096. The forward 1D transforms scale by w / 2 and
	// h / 2 times the inverses of the inverse 1D transforms, and the
	// input was scaled by 1 << forwardHeadroom.
	shift := uint(forwardHeadroom + log2W - 1 + log2H - 1 - 4 - int(transformRowShift[txSz]))
	rect := log2W-log2H == 1 || log2H-log2W == 1
	var row [64]int64
	for i := range th {
		for j := range w {
			row[j] = x[j*64+i]
		}
		forward1D(&row, kinds[1], log2W)
		out := coeffs[i*tw : (i+1)*tw]
		if rect {
			for j := range out {
				out[j] = saturate32(divRect(row[j], shift))
			}
		} else {
			for j := range out {
				out[j] = saturate32(round2Signed(row[j], shift))
			}
		}
	}
}

// forwardLossless is forwardTransformScratch for a lossless TX_4X4,
// with the Walsh-Hadamard transform.
func forwardLossless(coeffs, residual []int32, typ txType) {
	flipUD, flipLR := txFlips(typ)
	var x [16]int64
	for i := range 4 {
		yy := i
		if flipUD {
			yy = 3 - i
		}
		for j := range 4 {
			xx := j
			if flipLR {
				xx = 3 - j
			}
			x[i*4+j] = clip3(-maxForwardInput, maxForwardInput, int64(residual[yy*4+xx]))
		}
	}
	var t [4]int64
	for j := range 4 {
		for i := range 4 {
			t[i] = x[i*4+j]
		}
		forwardWHT(t[:], 0)
		for i := range 4 {
			x[i*4+j] = t[i]
		}
	}
	for i := range 4 {
		row := x[i*4 : i*4+4]
		forwardWHT(row, 2)
		for j, v := range row {
			coeffs[i*4+j] = saturate32(v)
		}
	}
}

// divRect returns x 4096 / (2896 << shift), rounded to the nearest
// integer with halves away from zero: it undoes the scaling of a 2:1
// transform by 2896 / 4096 and the shift. Since 2896 is 181 << 4, it
// divides by 1 << (shift + 4) first, rounding down, which leaves the
// quotient by 181 as it is, so that the compiler divides by a constant.
func divRect(x int64, shift uint) int64 {
	s := x >> 63
	a := uint64((x ^ s) - s)
	q := int64((a<<12 + 181<<(shift+3)) >> (shift + 4) / 181)
	return (q ^ s) - s
}

// saturate32 returns x clipped to the range of an int32.
func saturate32(x int64) int32 {
	return int32(clip3(math.MinInt32, math.MaxInt32, x))
}
