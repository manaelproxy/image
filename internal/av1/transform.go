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

import "slices"

// transformRowShift is Transform_Row_Shift of Section 7.13.3.
var transformRowShift = [txSizes]uint{
	0, 1, 2, 2, 2, 0, 0, 1, 1,
	1, 1, 1, 1, 1, 1, 2, 2, 2, 2,
}

// A txType is a transform type, DCT_DCT to H_FLIPADST of Section 3. The
// first half of a name is the transform of the columns, the second that
// of the rows.
type txType uint8

const (
	dctDCT           txType = iota // DCT_DCT
	adstDCT                        // ADST_DCT
	dctADST                        // DCT_ADST
	adstADST                       // ADST_ADST
	flipADSTDCT                    // FLIPADST_DCT
	dctFlipADST                    // DCT_FLIPADST
	flipADSTFlipADST               // FLIPADST_FLIPADST
	adstFlipADST                   // ADST_FLIPADST
	flipADSTADST                   // FLIPADST_ADST
	idtx                           // IDTX
	vDCT                           // V_DCT
	hDCT                           // H_DCT
	vADST                          // V_ADST
	hADST                          // H_ADST
	vFlipADST                      // V_FLIPADST
	hFlipADST                      // H_FLIPADST

	txTypes // TX_TYPES
)

// A tx1D is the 1D transform that a transform type applies to the
// columns or the rows of a block.
type tx1D uint8

const (
	tx1DCT      tx1D = iota // DCT
	tx1ADST                 // ADST
	tx1FlipADST             // FLIPADST: the ADST, its output reversed
	tx1Identity             // identity
)

// txTypeKinds is the 1D transform of the columns and of the rows of each
// transform type, as the lists of Section 7.13.3 sort them; a FLIPADST
// is the ADST there, and flipUD and flipLR of Section 7.12.3 reverse it.
var txTypeKinds = [txTypes][2]tx1D{
	dctDCT:           {tx1DCT, tx1DCT},
	adstDCT:          {tx1ADST, tx1DCT},
	dctADST:          {tx1DCT, tx1ADST},
	adstADST:         {tx1ADST, tx1ADST},
	flipADSTDCT:      {tx1FlipADST, tx1DCT},
	dctFlipADST:      {tx1DCT, tx1FlipADST},
	flipADSTFlipADST: {tx1FlipADST, tx1FlipADST},
	adstFlipADST:     {tx1ADST, tx1FlipADST},
	flipADSTADST:     {tx1FlipADST, tx1ADST},
	idtx:             {tx1Identity, tx1Identity},
	vDCT:             {tx1DCT, tx1Identity},
	hDCT:             {tx1Identity, tx1DCT},
	vADST:            {tx1ADST, tx1Identity},
	hADST:            {tx1Identity, tx1ADST},
	vFlipADST:        {tx1FlipADST, tx1Identity},
	hFlipADST:        {tx1Identity, tx1FlipADST},
}

// maxLog2 is the largest base 2 logarithm of a length that a 1D
// transform is defined for in Section 7.13.2: 64 points for the DCT, 16
// for the ADST and 32 for the identity. The smallest is 4 for all.
func (k tx1D) maxLog2() int {
	switch k {
	case tx1DCT:
		return 6
	case tx1Identity:
		return 5
	}
	return 4
}

// validTransform reports whether the 1D transforms of typ are defined
// for the width and height of txSz, so that the transform processes
// can apply typ at txSz. The transform sets of Section 6.10.19 allow
// fewer types, which the syntax that reads a type checks.
func validTransform(txSz txSize, typ txType) bool {
	if txSz >= txSizes || typ >= txTypes {
		return false
	}
	k := txTypeKinds[typ]
	return int(txHeightLog2[txSz]) <= k[0].maxLog2() && int(txWidthLog2[txSz]) <= k[1].maxLog2()
}

// clip3 is Clip3 of Section 4.7.
func clip3(lo, hi, x int64) int64 {
	return max(lo, min(hi, x))
}

// The inverse DCT of Section 7.13.2.3 and the inverse ADST8 and ADST16
// of Sections 7.13.2.7 and 7.13.2.8 are written out in inverse_gen.go,
// one function for each length, from the lists of their butterfly steps
// B and H of Section 7.13.2.1 that transform_ref_test.go holds, in the
// order the specification invokes them. Each step is an assignment
// with its cosine and sine as constants, and the permutations of
// Sections 7.13.2.2, 7.13.2.4 and 7.13.2.5 only choose which value each
// step reads and each output is. H clamps its results to the range
// [lo, hi] of 1 << r values that the functions are given. Section
// 7.13.2.1 requires a conformant stream to keep what B stores within r
// bits as well, which they do not check: a stream that breaks it
// decodes to what the arithmetic gives.
//
// They compute in int64. Given inputs within the r bits that
// inverseTransform clips them to, for any r up to the 20 of a bit
// depth of 12, no value they compute exceeds an int32, as a test of the
// generated code bounds, so they give what the same steps give in the
// int32 arithmetic that the specification describes.

// inverse1D applies the inverse 1D transform kind to the first 1 << n
// elements of t, with the intermediate clamping range r. A FLIPADST is
// the ADST, since inverseTransform flips the residual instead. The DCT
// of 64 points reads only t[:32], the coefficients that a 64-point
// transform codes, and takes the others as zero. The calls are direct,
// so that t does not escape.
func inverse1D(t *[64]int64, kind tx1D, n int, r uint) {
	lo, hi := -int64(1)<<(r-1), int64(1)<<(r-1)-1
	switch kind {
	case tx1DCT:
		switch n {
		case 2:
			inverseDCT4(t, lo, hi)
		case 3:
			inverseDCT8(t, lo, hi)
		case 4:
			inverseDCT16(t, lo, hi)
		case 5:
			inverseDCT32(t, lo, hi)
		default:
			inverseDCT64(t, lo, hi)
		}
	case tx1ADST, tx1FlipADST:
		switch n {
		case 2:
			inverseADST4(t)
		case 3:
			inverseADST8(t, lo, hi)
		default:
			inverseADST16(t, lo, hi)
		}
	default:
		switch n {
		case 2:
			inverseIdentity4(t)
		case 3:
			inverseIdentity8(t)
		case 4:
			inverseIdentity16(t)
		default:
			inverseIdentity32(t)
		}
	}
}

// Constants of the inverse ADST4 process, Section 7.13.2.6.
const (
	sinpi19 = 1321 // SINPI_1_9
	sinpi29 = 2482 // SINPI_2_9
	sinpi39 = 3344 // SINPI_3_9
	sinpi49 = 3803 // SINPI_4_9
)

// inverseADST4 is the inverse ADST4 process of Section 7.13.2.6.
func inverseADST4(t *[64]int64) {
	t0, t1, t2, t3 := t[0], t[1], t[2], t[3]
	s0 := sinpi19*t0 + sinpi49*t2 + sinpi29*t3
	s1 := sinpi29*t0 - sinpi19*t2 - sinpi49*t3
	s3 := sinpi39 * t1
	s2 := sinpi39 * (t0 - t2 + t3)
	t[0] = (s0 + s3 + 2048) >> 12
	t[1] = (s1 + s3 + 2048) >> 12
	t[2] = (s2 + 2048) >> 12
	t[3] = (s0 + s1 - s3 + 2048) >> 12
}

// The inverse identity transform process of Section 7.13.2.15 for each
// length, with the processes of Sections 7.13.2.11 to 7.13.2.14.

func inverseIdentity4(t *[64]int64) {
	for i, x := range t[:4] {
		t[i] = (x*5793 + 2048) >> 12
	}
}

func inverseIdentity8(t *[64]int64) {
	for i, x := range t[:8] {
		t[i] = x * 2
	}
}

func inverseIdentity16(t *[64]int64) {
	for i, x := range t[:16] {
		t[i] = (x*11586 + 2048) >> 12
	}
}

func inverseIdentity32(t *[64]int64) {
	for i, x := range t[:32] {
		t[i] = x * 4
	}
}

// inverseWHT is the inverse Walsh-Hadamard transform process of Section
// 7.13.2.10.
func inverseWHT(t []int64, shift uint) {
	a := t[0] >> shift
	c := t[1] >> shift
	d := t[2] >> shift
	b := t[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	t[0], t[1], t[2], t[3] = a, b, c, d
}

func isNonzero(v int32) bool { return v != 0 }

// txFlips returns flipUD and flipLR of Section 7.12.3 for typ.
func txFlips(typ txType) (flipUD, flipLR bool) {
	k := txTypeKinds[typ]
	return k[0] == tx1FlipADST, k[1] == tx1FlipADST
}

// inverseTransform is the 2D inverse transform process of Section
// 7.13.3 with the flips of step 3 of Section 7.12.3. It reads the
// coefficients from dequant, Min(32, h) rows of Min(32, w) as Quant
// holds them, and writes the residual to the h rows of w samples of
// residual, each where step 3 of Section 7.12.3 adds it to the
// prediction. lossless selects the Walsh-Hadamard transform, which only
// TX_4X4 uses.
//
// The coefficients are clipped first to the range of step 1f of Section
// 7.12.3, which they are in already when the reconstruct process
// derives them; with them in it, none of the arithmetic overflows an
// int32, for any coefficients and any bitDepth up to 12, so computing
// it in int64 gives what int32 arithmetic gives.
//
// It panics if typ is not valid at txSz, if lossless is set at a size
// other than TX_4X4, or if dequant or residual is too short.
func inverseTransform(residual, dequant []int32, txSz txSize, typ txType, bitDepth int, lossless bool) {
	var x [64 * 64]int64
	inverseTransformScratch(&x, residual, dequant, txSz, typ, bitDepth, lossless)
}

// inverseTransformScratch is inverseTransform with x as scratch space,
// which the decoder and the encoder pass so that the space is not
// cleared on every call.
func inverseTransformScratch(x *[64 * 64]int64, residual, dequant []int32, txSz txSize, typ txType, bitDepth int, lossless bool) {
	if !validTransform(txSz, typ) || lossless && txSz != tx4x4 {
		panic("av1: invalid transform")
	}
	log2W, log2H := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
	w, h := 1<<log2W, 1<<log2H
	tw, th := min(w, 32), min(h, 32)
	residual = residual[:w*h]
	dequant = dequant[:tw*th]
	rowShift, colShift := transformRowShift[txSz], uint(4)
	if lossless {
		rowShift, colShift = 0, 0
	}
	// Round2( v, n ) is (v + bias) >> n, with a bias of 0 for an n of 0.
	rowBias, colBias := int64(1)<<rowShift>>1, int64(1)<<colShift>>1
	rowClampRange := uint(bitDepth + 8)
	colClampRange := uint(max(bitDepth+6, 16))
	colLo, colHi := -int64(1)<<(colClampRange-1), int64(1)<<(colClampRange-1)-1
	maxCoeff := int64(1) << (7 + bitDepth)
	rect := log2W-log2H == 1 || log2H-log2W == 1
	kinds := txTypeKinds[typ]

	// The output of row i goes to x[64 j + i], so that column j is
	// transformed in place at x[64 j:]. The rows beyond th, which only
	// a height of 64 has, are zero, and the 64-point DCT does not read
	// them.
	var row [64]int64
	for i := range th {
		in := dequant[i*tw : (i+1)*tw]
		if !slices.ContainsFunc(in, isNonzero) {
			// Every 1D transform maps zeros to zeros.
			for j := range w {
				x[j*64+i] = 0
			}
			continue
		}
		for j, v := range in {
			row[j] = clip3(-maxCoeff, maxCoeff-1, int64(v))
		}
		clear(row[tw:w])
		if rect {
			for j, v := range row[:tw] {
				row[j] = (v*2896 + 2048) >> 12
			}
		}
		if lossless {
			inverseWHT(row[:4], 2)
		} else {
			inverse1D(&row, kinds[1], log2W, rowClampRange)
		}
		for j, v := range row[:w] {
			x[j*64+i] = clip3(colLo, colHi, (v+rowBias)>>rowShift)
		}
	}

	// Column j is written to the residual where the flips put it.
	flipUD, flipLR := txFlips(typ)
	start, step := 0, w
	if flipUD {
		start, step = (h-1)*w, -w
	}
	for j := range w {
		col := (*[64]int64)(x[j*64:])
		if lossless {
			inverseWHT(col[:4], 0)
		} else {
			inverse1D(col, kinds[0], log2H, colClampRange)
		}
		k := start + j
		if flipLR {
			k = start + w - 1 - j
		}
		for _, v := range col[:h] {
			residual[k] = int32((v + colBias) >> colShift)
			k += step
		}
	}
}
