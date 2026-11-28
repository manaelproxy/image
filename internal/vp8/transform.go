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

package vp8

// RFC 6386 specifies only the inverse transforms, which every decoder
// must compute exactly; the forward transforms are the encoder's choice.
// Both forward transforms here are integer approximations of the exact
// inverses of the specified ones, so the output does not depend on the
// floating-point behaviour of the platform.

// Coefficients of the forward DCT basis in 1.14 fixed point: the rows of
// sqrt(2) times the orthonormal 4-point DCT-II matrix are
// cos(k(2n+1)pi/8) for k > 0 and sqrt(2)/2 for k = 0.
const (
	fdctA = 11585 // round(2^14 * sqrt(2)/2)
	fdctB = 15137 // round(2^14 * cos(pi/8))
	fdctC = 6270  // round(2^14 * cos(3pi/8))
)

// fdct computes the forward DCT of the 4x4 residual in, raster order, into
// out. The inverse DCT of RFC 6386, Section 14.4, scales the unitary
// transform so that each coefficient is about twice the unitary one
// (Section 14.4: "every dequantized coefficient has roughly double the
// size of the corresponding unitary coefficient"), so out is 2 C in C^T,
// C being the orthonormal DCT-II, computed as (sqrt(2) C) in (sqrt(2) C)^T.
// out[4k+l] holds vertical frequency k and horizontal frequency l, the
// layout the inverse transform reads.
func fdct(in *[16]int32, out *[16]int32) {
	var tmp [16]int32
	// Horizontal pass, keeping 4 fractional bits. |in| <= 255, so the sums
	// stay below 2^24.
	for r := 0; r < 4; r++ {
		x0, x1, x2, x3 := in[4*r], in[4*r+1], in[4*r+2], in[4*r+3]
		s03, d03 := x0+x3, x0-x3
		s12, d12 := x1+x2, x1-x2
		tmp[4*r+0] = (fdctA*(s03+s12) + 1<<9) >> 10
		tmp[4*r+1] = (fdctB*d03 + fdctC*d12 + 1<<9) >> 10
		tmp[4*r+2] = (fdctA*(s03-s12) + 1<<9) >> 10
		tmp[4*r+3] = (fdctC*d03 - fdctB*d12 + 1<<9) >> 10
	}
	// Vertical pass: 14 + 4 fractional bits are removed with rounding.
	for c := 0; c < 4; c++ {
		x0, x1, x2, x3 := tmp[c], tmp[4+c], tmp[8+c], tmp[12+c]
		s03, d03 := x0+x3, x0-x3
		s12, d12 := x1+x2, x1-x2
		out[c] = (fdctA*(s03+s12) + 1<<17) >> 18
		out[4+c] = (fdctB*d03 + fdctC*d12 + 1<<17) >> 18
		out[8+c] = (fdctA*(s03-s12) + 1<<17) >> 18
		out[12+c] = (fdctC*d03 - fdctB*d12 + 1<<17) >> 18
	}
}

// Multipliers of the inverse DCT, RFC 6386, Section 14.4: sqrt(2) cos(pi/8)
// - 1 and sqrt(2) sin(pi/8) in 16-bit fixed point.
const (
	cospi8sqrt2minus1 = 20091
	sinpi8sqrt2       = 35468
)

// idct computes the inverse DCT of RFC 6386, Section 14.4, from the
// dequantized coefficients in into the residual out, both in raster order.
// It must match the decoder's exactly, since the encoder predicts from its
// output.
func idct(in *[16]int32, out *[16]int32) {
	var tmp [16]int32
	// Vertical pass: column i of in to column i of tmp.
	for i := 0; i < 4; i++ {
		i0, i4, i8, i12 := in[i], in[4+i], in[8+i], in[12+i]
		a1 := i0 + i8
		b1 := i0 - i8
		c1 := (i4 * sinpi8sqrt2 >> 16) - (i12 + (i12 * cospi8sqrt2minus1 >> 16))
		d1 := (i4 + (i4 * cospi8sqrt2minus1 >> 16)) + (i12 * sinpi8sqrt2 >> 16)
		tmp[i] = int32(int16(a1 + d1))
		tmp[12+i] = int32(int16(a1 - d1))
		tmp[4+i] = int32(int16(b1 + c1))
		tmp[8+i] = int32(int16(b1 - c1))
	}
	// Horizontal pass, with the final rounding shift.
	for r := 0; r < 4; r++ {
		i0, i1, i2, i3 := tmp[4*r], tmp[4*r+1], tmp[4*r+2], tmp[4*r+3]
		a1 := i0 + i2
		b1 := i0 - i2
		c1 := (i1 * sinpi8sqrt2 >> 16) - (i3 + (i3 * cospi8sqrt2minus1 >> 16))
		d1 := (i1 + (i1 * cospi8sqrt2minus1 >> 16)) + (i3 * sinpi8sqrt2 >> 16)
		out[4*r] = int32(int16((a1 + d1 + 4) >> 3))
		out[4*r+3] = int32(int16((a1 - d1 + 4) >> 3))
		out[4*r+1] = int32(int16((b1 + c1 + 4) >> 3))
		out[4*r+2] = int32(int16((b1 - c1 + 4) >> 3))
	}
}

// fwht computes the forward Walsh-Hadamard transform of the 16 luma DC
// coefficients of a macroblock, raster order, into the Y2 block. The
// inverse of RFC 6386, Section 14.3, is (G X G + 3) >> 3 for the symmetric
// matrix G with G G = 4 I, so the forward transform is G in G / 2.
func fwht(in *[16]int32, out *[16]int32) {
	var tmp [16]int32
	for r := 0; r < 4; r++ {
		x0, x1, x2, x3 := in[4*r], in[4*r+1], in[4*r+2], in[4*r+3]
		a, b := x0+x3, x1+x2
		c, d := x1-x2, x0-x3
		tmp[4*r+0] = a + b
		tmp[4*r+1] = c + d
		tmp[4*r+2] = a - b
		tmp[4*r+3] = d - c
	}
	for c := 0; c < 4; c++ {
		x0, x1, x2, x3 := tmp[c], tmp[4+c], tmp[8+c], tmp[12+c]
		a, b := x0+x3, x1+x2
		cc, d := x1-x2, x0-x3
		out[c] = halve(a + b)
		out[4+c] = halve(cc + d)
		out[8+c] = halve(a - b)
		out[12+c] = halve(d - cc)
	}
}

// halve divides v by 2, rounding halves away from zero.
func halve(v int32) int32 {
	if v < 0 {
		return -((1 - v) >> 1)
	}
	return (v + 1) >> 1
}

// iwht computes the inverse WHT of RFC 6386, Section 14.3, from the
// dequantized Y2 block in into the 16 luma DC coefficients out, raster
// order.
func iwht(in *[16]int32, out *[16]int32) {
	var tmp [16]int32
	for i := 0; i < 4; i++ {
		i0, i4, i8, i12 := in[i], in[4+i], in[8+i], in[12+i]
		a1 := i0 + i12
		b1 := i4 + i8
		c1 := i4 - i8
		d1 := i0 - i12
		tmp[i] = int32(int16(a1 + b1))
		tmp[4+i] = int32(int16(c1 + d1))
		tmp[8+i] = int32(int16(a1 - b1))
		tmp[12+i] = int32(int16(d1 - c1))
	}
	for r := 0; r < 4; r++ {
		i0, i1, i2, i3 := tmp[4*r], tmp[4*r+1], tmp[4*r+2], tmp[4*r+3]
		a1 := i0 + i3
		b1 := i1 + i2
		c1 := i1 - i2
		d1 := i0 - i3
		out[4*r] = int32(int16((a1 + b1 + 3) >> 3))
		out[4*r+1] = int32(int16((c1 + d1 + 3) >> 3))
		out[4*r+2] = int32(int16((a1 - b1 + 3) >> 3))
		out[4*r+3] = int32(int16((d1 - c1 + 3) >> 3))
	}
}
