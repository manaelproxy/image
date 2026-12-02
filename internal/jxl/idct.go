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

import "math"

// The inverse transforms of the varblocks of a VarDCT frame (Sneyers et
// al. 2025, Section 6.1; TransformToPixels in libjxl's
// lib/jxl/dec_transforms-inl.h). The DCTs take the coefficients of a
// varblock in the matrix of its coefficient order, of 8·min(W, H) rows
// and 8·max(W, H) columns for a varblock of W × H blocks: the rows are
// the frequencies across the shorter side, those across the columns
// when the varblock is as tall as it is wide or taller, and the columns
// those across the longer side. The other transforms of an 8 × 8 block
// take their coefficients from the 8 × 8 matrix as each describes.

// maxDCTSize is the size of the largest DCT, of a varblock of 256 × 256
// pixels.
const maxDCTSize = 256

// idctMultipliers holds, for each size n of a DCT from 2 to maxDCTSize,
// from index n/2 − 1, the n/2 factors 1 / (2 cos((2i + 1)π / 2n)) by
// which the inverse DCT of n divides the sums of its odd coefficients.
var idctMultipliers = func() []float32 {
	m := make([]float32, maxDCTSize-1)
	for n := 2; n <= maxDCTSize; n *= 2 {
		for i := range n / 2 {
			m[n/2-1+i] = float32(1 / (2 * math.Cos(float64(2*i+1)*math.Pi/float64(2*n))))
		}
	}
	return m
}()

// dct3 computes in place, from the n values of v, n a power of 2 up to
// maxDCTSize, v[i] = Σ_k v[k] cos((2i + 1)kπ / 2n), with s, of at least
// 2n values, as scratch. It splits the sum into those of the even and
// of the odd k, each a sum of n/2 terms of the same form, the second
// after adding each odd value to the one before it, divided by
// 2 cos((2i + 1)π / 2n) (B. G. Lee, "A new algorithm to compute the
// discrete cosine transform", 1984).
func dct3(v, s []float32) {
	n := len(v)
	if n == 1 {
		return
	}
	h := n / 2
	e, o := s[:h], s[h:n]
	e[0], o[0] = v[0], v[1]
	for j := 1; j < h; j++ {
		e[j] = v[2*j]
		o[j] = v[2*j+1] + v[2*j-1]
	}
	dct3(e, s[n:])
	dct3(o, s[n:])
	m := idctMultipliers[h-1 : n-1]
	for i := range h {
		t := o[i] * m[i]
		v[i] = e[i] + t
		v[n-1-i] = e[i] - t
	}
}

// idct1D computes in place the inverse DCT of the n coefficients of v,
// n a power of 2 up to maxDCTSize, with s, of at least 2n values, as
// scratch: v[i] = v[0] + √2 Σ_{k≥1} v[k] cos((2i + 1)kπ / 2n), the
// inverse of the DCT whose first coefficient is the mean of the samples
// (IDCT1D in libjxl's lib/jxl/dct_for_test.h).
func idct1D(v, s []float32) {
	for k := 1; k < len(v); k++ {
		v[k] *= math.Sqrt2
	}
	dct3(v, s)
}

// idctScratch returns the scratch that idct2D needs for a varblock of
// rows × cols pixels.
func idctScratch(rows, cols int) int { return rows*cols + 3*max(rows, cols) }

// idct2D writes to out, stride to a row, the rows × cols pixels of the
// inverse DCT of the coefficients c, rows and cols powers of 2 up to
// maxDCTSize, in the matrix of min(rows, cols) rows and max(rows, cols)
// columns whose rows are the frequencies across the shorter side, across
// the columns if rows ≥ cols (ComputeScaledIDCT in libjxl's
// lib/jxl/dct-inl.h). It needs idctScratch(rows, cols) values of scratch
// in s.
func idct2D(c []float32, rows, cols int, out []float32, stride int, s []float32) {
	small, large := min(rows, cols), max(rows, cols)
	t := s[:rows*cols]
	v := s[rows*cols : rows*cols+large]
	sc := s[rows*cols+large:]
	// Each row of c along the longer side, and then each column of the
	// result along the shorter.
	for a := range small {
		copy(v, c[a*large:(a+1)*large])
		idct1D(v, sc)
		copy(t[a*large:], v)
	}
	v = v[:small]
	for p := range large {
		for a := range small {
			v[a] = t[a*large+p]
		}
		idct1D(v, sc)
		if rows < cols {
			for q, x := range v {
				out[q*stride+p] = x
			}
		} else {
			copy(out[p*stride:p*stride+small], v)
		}
	}
}

// transformToPixels writes to out, stride to a row, the pixels of a
// varblock of type t from its dequantised coefficients c, which it
// overwrites, with s as scratch, of idctScratch of the varblock's pixels
// and at least idctScratch(8, 8) (TransformToPixels in libjxl's
// lib/jxl/dec_transforms-inl.h).
func transformToPixels(t TransformType, c, out []float32, stride int, s []float32) {
	switch t {
	case Identity:
		identityToPixels(c, out, stride)
	case DCT2:
		dct2ToPixels(c, out, stride)
	case DCT4:
		dct4ToPixels(c, out, stride, s)
	case DCT4x8:
		dct4x8ToPixels(c, out, stride, s, false)
	case DCT8x4:
		dct4x8ToPixels(c, out, stride, s, true)
	case AFV0, AFV1, AFV2, AFV3:
		afvToPixels(int(t-AFV0), c, out, stride, s)
	default:
		bx, by := t.Blocks()
		idct2D(c, 8*by, 8*bx, out, stride, s)
	}
}

// subDCs returns the lowest frequencies of the four 4 × 4 parts of an 8 ×
// 8 block from the four lowest frequencies of the block, c00, c01, c10
// and c11, the first index down the matrix of the coefficients and the
// second across: their sums and differences, as a 2 × 2 transform of the
// four.
func subDCs(c00, c01, c10, c11 float32) [4]float32 {
	return [4]float32{
		c00 + c01 + c10 + c11,
		c00 + c01 - c10 - c11,
		c00 - c01 + c10 - c11,
		c00 - c01 - c10 + c11,
	}
}

// identityToPixels writes the pixels of an IDENTITY block, the Hornuss
// transform, from its coefficients c (the IDENTITY case of
// TransformToPixels in libjxl's lib/jxl/dec_transforms-inl.h, and
// Sneyers et al. 2025, Section 6.1). Each 4 × 4 part codes its pixels as
// differences from the pixel at 1, 1 of it, which the coefficients at
// even or odd rows and columns, as the part is, hold; the lowest
// frequencies of the block give the mean of each part, from which that
// pixel is the mean less a sixteenth of the sum of the differences. The
// difference of the pixel at 0, 0 of a part is that at 1, 1 of the
// coefficients of the part, and its 0, 0 the lowest frequency.
func identityToPixels(c, out []float32, stride int) {
	dcs := subDCs(c[0], c[1], c[8], c[9])
	for y := range 2 {
		for x := range 2 {
			at := func(iy, ix int) float32 { return c[(y+iy*2)*8+x+ix*2] }
			var sum float32
			for iy := range 4 {
				for ix := range 4 {
					if ix != 0 || iy != 0 {
						sum += at(iy, ix)
					}
				}
			}
			p := out[4*y*stride+4*x:]
			mid := dcs[y*2+x] - sum*(1.0/16)
			for iy := range 4 {
				for ix := range 4 {
					p[iy*stride+ix] = at(iy, ix) + mid
				}
			}
			p[stride+1] = mid
			p[0] = at(1, 1) + mid
		}
	}
}

// dct2ToPixels writes the pixels of a DCT2 block from its coefficients c,
// which it overwrites (the DCT2X2 case of TransformToPixels and
// IDCT2TopBlock in libjxl's lib/jxl/dec_transforms-inl.h): three levels
// of 2 × 2 transforms, each of which takes four coefficients of the
// top-left 2, 4 and then 8 square of the matrix, those at the same
// position in each of its quadrants, and writes their sums and
// differences to a 2 × 2 square of it.
func dct2ToPixels(c, out []float32, stride int) {
	var t [64]float32
	for size := 2; size <= 8; size *= 2 {
		h := size / 2
		for y := range h {
			for x := range h {
				r := subDCs(c[y*8+x], c[y*8+h+x], c[(y+h)*8+x], c[(y+h)*8+h+x])
				t[2*y*8+2*x] = r[0]
				t[2*y*8+2*x+1] = r[1]
				t[(2*y+1)*8+2*x] = r[2]
				t[(2*y+1)*8+2*x+1] = r[3]
			}
		}
		for y := range size {
			copy(c[y*8:y*8+size], t[y*8:y*8+size])
		}
	}
	for y := range 8 {
		copy(out[y*stride:y*stride+8], c[y*8:y*8+8])
	}
}

// dct4ToPixels writes the pixels of a DCT4 block from its coefficients c:
// four DCTs of 4 × 4, each of a quadrant of the block, whose
// coefficients are those at even or odd rows and columns, as the
// quadrant is, and whose lowest frequency subDCs gives (the DCT4X4 case
// of TransformToPixels in libjxl's lib/jxl/dec_transforms-inl.h).
func dct4ToPixels(c, out []float32, stride int, s []float32) {
	dcs := subDCs(c[0], c[1], c[8], c[9])
	var b [16]float32
	for y := range 2 {
		for x := range 2 {
			for iy := range 4 {
				for ix := range 4 {
					b[iy*4+ix] = c[(y+iy*2)*8+x+ix*2]
				}
			}
			b[0] = dcs[y*2+x]
			idct2D(b[:], 4, 4, out[4*y*stride+4*x:], stride, s)
		}
	}
}

// dct4x8ToPixels writes the pixels of a DCT4x8 block, or of a DCT8x4 if
// tall is true, from its coefficients c: two DCTs of 4 rows and 8
// columns, the top and bottom halves of the block, or of 8 rows and 4,
// its left and right halves, whose coefficients are those of the even
// or odd rows of the matrix, as the half is, and whose lowest
// frequencies are the sum and difference of those of the first two rows
// (the DCT4X8 and DCT8X4 cases of TransformToPixels in libjxl's
// lib/jxl/dec_transforms-inl.h).
func dct4x8ToPixels(c, out []float32, stride int, s []float32, tall bool) {
	dcs := [2]float32{c[0] + c[8], c[0] - c[8]}
	var b [32]float32
	for i := range 2 {
		for iy := range 4 {
			copy(b[iy*8:iy*8+8], c[(i+iy*2)*8:(i+iy*2)*8+8])
		}
		b[0] = dcs[i]
		if tall {
			idct2D(b[:], 8, 4, out[4*i:], stride, s)
		} else {
			idct2D(b[:], 4, 8, out[4*i*stride:], stride, s)
		}
	}
}

// afvBasis is the basis of the transform of the corner of an AFV block:
// the 16 pixels of 4 × 4, row by row, of each of its 16 coefficients,
// orthonormal, of which the first is flat and the second and fifth
// separate the three pixels of the corner, at 0, 0, 0, 1 and 1, 0, from
// the rest (k4x4AFVBasis of AFVIDCT4x4 in libjxl's
// lib/jxl/dec_transforms-inl.h).
var afvBasis = [16][16]float32{
	{0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25, 0.25},
	{0.876902929799142, 0.2206518106944235, -0.10140050393753763, -0.1014005039375375, 0.2206518106944236, -0.10140050393753777, -0.10140050393753772, -0.10140050393753763, -0.10140050393753758, -0.10140050393753769, -0.1014005039375375, -0.10140050393753768, -0.10140050393753768, -0.10140050393753759, -0.10140050393753763, -0.10140050393753741},
	{0, 0, 0.40670075830260755, 0.44444816619734445, 0, 0, 0.19574399372042936, 0.2929100136981264, -0.40670075830260716, -0.19574399372042872, 0, 0.11379074460448091, -0.44444816619734384, -0.29291001369812636, -0.1137907446044814, 0},
	{0, 0, -0.21255748058288748, 0.3085497062849767, 0, 0.4706702258572536, -0.1621205195722993, 0, -0.21255748058287047, -0.16212051957228327, -0.47067022585725277, -0.1464291867126764, 0.3085497062849487, 0, -0.14642918671266536, 0.4251149611657548},
	{0, -0.7071067811865474, 0, 0, 0.7071067811865476, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	{-0.4105377591765233, 0.6235485373547691, -0.06435071657946274, -0.06435071657946266, 0.6235485373547694, -0.06435071657946284, -0.0643507165794628, -0.06435071657946274, -0.06435071657946272, -0.06435071657946279, -0.06435071657946266, -0.06435071657946277, -0.06435071657946277, -0.06435071657946273, -0.06435071657946274, -0.0643507165794626},
	{0, 0, -0.4517556589999482, 0.15854503551840063, 0, -0.04038515160822202, 0.0074182263792423875, 0.39351034269210167, -0.45175565899994635, 0.007418226379244351, 0.1107416575309343, 0.08298163094882051, 0.15854503551839705, 0.3935103426921022, 0.0829816309488214, -0.45175565899994796},
	{0, 0, -0.304684750724869, 0.5112616136591823, 0, 0, -0.290480129728998, -0.06578701549142804, 0.304684750724884, 0.2904801297290076, 0, -0.23889773523344604, -0.5112616136592012, 0.06578701549142545, 0.23889773523345467, 0},
	{0, 0, 0.3017929516615495, 0.25792362796341184, 0, 0.16272340142866204, 0.09520022653475037, 0, 0.3017929516615503, 0.09520022653475055, -0.16272340142866173, -0.35312385449816297, 0.25792362796341295, 0, -0.3531238544981624, -0.6035859033230976},
	{0, 0, 0.40824829046386274, 0, 0, 0, 0, -0.4082482904638628, -0.4082482904638635, 0, 0, -0.40824829046386296, 0, 0.4082482904638634, 0.408248290463863, 0},
	{0, 0, 0.1747866975480809, 0.0812611176717539, 0, 0, -0.3675398009862027, -0.307882213957909, -0.17478669754808135, 0.3675398009862011, 0, 0.4826689115059883, -0.08126111767175039, 0.30788221395790305, -0.48266891150598584, 0},
	{0, 0, -0.21105601049335784, 0.18567180916109802, 0, 0, 0.49215859013738733, -0.38525013709251915, 0.21105601049335806, -0.49215859013738905, 0, 0.17419412659916217, -0.18567180916109904, 0.3852501370925211, -0.1741941265991621, 0},
	{0, 0, -0.14266084808807264, -0.3416446842253372, 0, 0.7367497537172237, 0.24627107722075148, -0.08574019035519306, -0.14266084808807344, 0.24627107722075137, 0.14883399227113567, -0.04768680350229251, -0.3416446842253373, -0.08574019035519267, -0.047686803502292804, -0.14266084808807242},
	{0, 0, -0.13813540350758585, 0.3302282550303788, 0, 0.08755115000587084, -0.07946706605909573, -0.4613374887461511, -0.13813540350758294, -0.07946706605910261, 0.49724647109535086, 0.12538059448563663, 0.3302282550303805, -0.4613374887461554, 0.12538059448564315, -0.13813540350758452},
	{0, 0, -0.17437602599651067, 0.0702790691196284, 0, -0.2921026642334881, 0.3623817333531167, 0, -0.1743760259965108, 0.36238173335311646, 0.29210266423348785, -0.4326608024727445, 0.07027906911962818, 0, -0.4326608024727457, 0.34875205199302267},
	{0, 0, 0.11354987314994337, -0.07417504595810355, 0, 0.19402893032594343, -0.435190496523228, 0.21918684838857466, 0.11354987314994257, -0.4351904965232251, 0.5550443808910661, -0.25468277124066463, -0.07417504595810233, 0.2191868483885728, -0.25468277124066413, 0.1135498731499429},
}

// afvToPixels writes the pixels of the AFV block of the given kind, 0 to
// 3, from its coefficients c (Sneyers et al. 2025, Section 6.1;
// AFVTransformToPixels in libjxl's lib/jxl/dec_transforms-inl.h). The
// block splits into a DCT of 4 rows and 8 columns, the half of the block
// away from the corner of the kind, whose bit 0 says right and bit 1
// bottom; a DCT of 4 × 4, the quadrant next to the corner in its half;
// and the corner's own quadrant, mirrored for the corner to be at the top
// left, in afvBasis. Their coefficients are those of the odd rows of the
// matrix, of the odd columns of the even rows, and of the even rows and
// columns, and their lowest frequencies come from the three lowest of
// the matrix.
func afvToPixels(kind int, c, out []float32, stride int, s []float32) {
	ax, ay := kind&1, kind/2
	dcs := [3]float32{(c[0] + c[8] + c[1]) * 4, c[0] + c[8] - c[1], c[0] - c[8]}

	var in, b [16]float32
	for iy := range 4 {
		for ix := range 4 {
			in[iy*4+ix] = c[iy*2*8+ix*2]
		}
	}
	in[0] = dcs[0]
	for j, v := range in {
		for i := range b {
			b[i] += v * afvBasis[j][i]
		}
	}
	for iy := range 4 {
		sy := iy
		if ay == 1 {
			sy = 3 - iy
		}
		for ix := range 4 {
			sx := ix
			if ax == 1 {
				sx = 3 - ix
			}
			out[(iy+ay*4)*stride+ax*4+ix] = b[sy*4+sx]
		}
	}

	for iy := range 4 {
		for ix := range 4 {
			b[iy*4+ix] = c[iy*2*8+ix*2+1]
		}
	}
	b[0] = dcs[1]
	idct2D(b[:], 4, 4, out[ay*4*stride+(1-ax)*4:], stride, s)

	var h [32]float32
	for iy := range 4 {
		copy(h[iy*8:iy*8+8], c[(1+iy*2)*8:(1+iy*2)*8+8])
	}
	h[0] = dcs[2]
	idct2D(h[:], 4, 8, out[(1-ay)*4*stride:], stride, s)
}
