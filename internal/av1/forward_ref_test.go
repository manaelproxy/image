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

// refForwardTransform is forwardTransform in its plain form, the one
// that forward_gen.go unrolls: it applies the transposed steps of the
// inverse networks one by one, interpreting each, and scales by the
// gains in a second pass, as the comments of forward.go describe.
// TestForwardTransformReference checks that forwardTransform gives the
// same coefficients for every input, so that unrolling it leaves what
// the encoder writes unchanged, and TestTranspose1D checks that
// refTranspose1D is the transpose of the inverse.

// refForwardHeadroom is forwardHeadroom.
const refForwardHeadroom = 8

// refMaxForwardInput is maxForwardInput.
const refMaxForwardInput = 1<<16 - 1

// refRound2Signed is Round2Signed of Section 4.7, which rounds halves away
// from zero.
func refRound2Signed(x int64, n uint) int64 {
	if x < 0 {
		return -round2Int64(-x, n)
	}
	return round2Int64(x, n)
}

// refForwardNetwork applies the transpose of the steps of net to t.
func refForwardNetwork(net txNetwork, t []int64) {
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
		t[a] = refRound2Signed(ta*c+tb*s, 12)
		t[b] = refRound2Signed(tb*c-ta*s, 12)
	}
}

// refPermuteTranspose sets t[perm[i]] to t[i], negated for odd i if
// negateOdd is set: the transpose of permute.
func refPermuteTranspose(t []int64, perm []uint8, negateOdd bool) {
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

// refForwardADST4 is the transpose of the inverse ADST4 process of Section
// 7.13.2.6, whose output is
//
//	x0 = SINPI_1_9 T0 + SINPI_3_9 T1 + SINPI_4_9 T2 + SINPI_2_9 T3
//	x1 = SINPI_2_9 T0 + SINPI_3_9 T1 - SINPI_1_9 T2 - SINPI_4_9 T3
//	x2 = SINPI_3_9 T0                - SINPI_3_9 T2 + SINPI_3_9 T3
//	x3 = SINPI_4_9 T0 - SINPI_3_9 T1 + SINPI_2_9 T2 - SINPI_1_9 T3
//
// before Round2( x, 12 ), since SINPI_1_9 + SINPI_2_9 = SINPI_4_9.
func refForwardADST4(t []int64) {
	x0, x1, x2, x3 := t[0], t[1], t[2], t[3]
	t[0] = refRound2Signed(sinpi19*x0+sinpi29*x1+sinpi39*x2+sinpi49*x3, 12)
	t[1] = refRound2Signed(sinpi39*(x0+x1-x3), 12)
	t[2] = refRound2Signed(sinpi49*x0-sinpi19*x1-sinpi39*x2+sinpi29*x3, 12)
	t[3] = refRound2Signed(sinpi29*x0-sinpi49*x1+sinpi39*x2-sinpi19*x3, 12)
}

// refTranspose1D applies the transpose of the inverse 1D transform kind to
// t, of length 1 << n.
func refTranspose1D(t []int64, kind tx1D, n int) {
	switch kind {
	case tx1DCT:
		refForwardNetwork(dctNetworks[n], t)
		refPermuteTranspose(t, dctPerm[n], false)
	case tx1ADST, tx1FlipADST:
		if n == 2 {
			refForwardADST4(t)
			return
		}
		refPermuteTranspose(t, adstOutPerm[n], true)
		refForwardNetwork(adstNetworks[n], t)
		refPermuteTranspose(t, adstInPerm[n], false)
	default:
		// Each identity transform scales by a constant, its own
		// transpose.
		for i, x := range t {
			switch n {
			case 2:
				x = refRound2Signed(x*5793, 12)
			case 3:
				x *= 2
			case 4:
				x = refRound2Signed(x*11586, 12)
			default:
				x *= 4
			}
			t[i] = x
		}
	}
}

// refForwardGainBits is forwardGainBits.
const refForwardGainBits = 20

// refForwardGains is forwardGains.
var refForwardGains = refBuildForwardGains()

func refBuildForwardGains() (gains [4][7][]int64) {
	const scale = 24
	for kind := tx1DCT; kind <= tx1Identity; kind++ {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			gains[kind][n] = make([]int64, size)
			for k := range size {
				var t [64]int64
				t[k] = 1 << scale
				refInverse1D(t[:size], kind, n, 62)
				var norm int64
				for _, v := range t[:size] {
					norm += v * v
				}
				d := norm >> refForwardGainBits
				gains[kind][n][k] = (int64(size/2)<<(2*scale) + d/2) / d
			}
		}
	}
	return gains
}

// refForward1D applies the forward 1D transform kind to t, of length 1 << n:
// refTranspose1D, with the gains of refForwardGains.
func refForward1D(t []int64, kind tx1D, n int) {
	refTranspose1D(t, kind, n)
	for k, g := range refForwardGains[kind][n] {
		t[k] = refRound2Signed(t[k]*g, refForwardGainBits)
	}
}

// refForwardWHT is forwardWHT.
func refForwardWHT(t []int64, shift uint) {
	a1 := t[0] + t[1]
	d2 := t[3] - t[2]
	e := (a1 - d2) >> 1
	b0 := e - t[1]
	c0 := e - t[2]
	a0 := a1 - c0
	d0 := d2 + b0
	t[0], t[1], t[2], t[3] = a0<<shift, c0<<shift, d0<<shift, b0<<shift
}

// refForwardTransform is forwardTransform, the steps applied one by one.
func refForwardTransform(coeffs, residual []int32, txSz txSize, typ txType, lossless bool) {
	var x [64 * 64]int64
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
			x[i*w+j] = clip3(-refMaxForwardInput, refMaxForwardInput, int64(residual[yy*w+xx]))
		}
	}

	var t [64]int64
	for j := range w {
		col := t[:h]
		for i := range col {
			col[i] = x[i*w+j]
		}
		if lossless {
			refForwardWHT(col, 0)
		} else {
			for i := range col {
				col[i] <<= refForwardHeadroom
			}
			refForward1D(col, kinds[0], log2H)
		}
		for i, v := range col[:th] {
			x[i*w+j] = v
		}
	}

	// The inverse transform scales by 2^-(rowShift + 4) and, at a 2:1
	// size, by 2896 / 4096. refForward1D scales by w / 2 and h / 2 times
	// the inverses of the inverse 1D transforms, and the input was
	// scaled by 1 << refForwardHeadroom.
	shift := uint(refForwardHeadroom + log2W - 1 + log2H - 1 - 4 - int(transformRowShift[txSz]))
	rect := log2W-log2H == 1 || log2H-log2W == 1
	for i := range th {
		row := t[:w]
		copy(row, x[i*w:(i+1)*w])
		if lossless {
			refForwardWHT(row, 2)
		} else {
			refForward1D(row, kinds[1], log2W)
		}
		for j, v := range row[:tw] {
			switch {
			case lossless:
			case rect:
				v = refDivRoundSigned(v*4096, 2896<<shift)
			default:
				v = refRound2Signed(v, shift)
			}
			coeffs[i*tw+j] = int32(clip3(math.MinInt32, math.MaxInt32, v))
		}
	}
}

// refDivRoundSigned returns x / d, for d > 0, rounded to the nearest
// integer with halves away from zero.
func refDivRoundSigned(x, d int64) int64 {
	if x < 0 {
		return -((-x + d/2) / d)
	}
	return (x + d/2) / d
}
