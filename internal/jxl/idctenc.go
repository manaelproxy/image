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

// The forward transforms of the varblocks that the VarDCT encoder writes,
// the inverses of the DCTs that idct.go applies (Sneyers et al. 2025,
// Section 6.1): the plain separable DCT of the pixels of a varblock,
// whose first coefficient is their mean, laid out in the matrix of its
// coefficient order, and the LF samples of its blocks, from which the
// decoder derives its lowest frequencies (Section 6.2).

// dct2 computes in place, from the n values of v, n a power of 2 up to
// maxDCTSize, v[k] = Σ_i v[i] cos((2i + 1)kπ / 2n), with s, of at least 2n
// values, as scratch: the transpose of dct3, which it inverts up to the
// scaling of idct1D. It splits the samples into the sums of each with
// its mirror image, whose DCT of n/2 gives the even k, and their
// differences, divided by 2 cos((2i + 1)π / 2n), whose DCT of n/2 gives
// the odd k as the sums of neighbours (B. G. Lee, "A new algorithm to
// compute the discrete cosine transform", 1984).
func dct2(v, s []float32) {
	n := len(v)
	switch n {
	case 1:
		return
	case 2:
		a, b := v[0], v[1]
		v[0], v[1] = a+b, (a-b)*idctMultipliers[0]
		return
	case 4:
		// The steps below for n = 4 and 2, unrolled.
		m2, m4 := idctMultipliers[0], idctMultipliers[1:3]
		e0, e1 := v[0]+v[3], v[1]+v[2]
		o0, o1 := (v[0]-v[3])*m4[0], (v[1]-v[2])*m4[1]
		odd := (o0 - o1) * m2
		v[0], v[1], v[2], v[3] = e0+e1, o0+o1+odd, (e0-e1)*m2, odd
		return
	}
	h := n / 2
	e, o := s[:h], s[h:n]
	m := idctMultipliers[h-1 : n-1]
	for i := range h {
		a, b := v[i], v[n-1-i]
		e[i] = a + b
		o[i] = (a - b) * m[i]
	}
	dct2(e, s[n:])
	dct2(o, s[n:])
	for j := range h - 1 {
		v[2*j] = e[j]
		v[2*j+1] = o[j] + o[j+1]
	}
	v[n-2] = e[h-1]
	v[n-1] = o[h-1]
}

// fdct1D computes in place the DCT of the n samples of v, n a power of 2
// up to maxDCTSize, whose first coefficient is their mean, the inverse of
// idct1D: v[0] = (1/n) Σ_i v[i], and v[k] = (√2 / n) Σ_i v[i] cos((2i +
// 1)kπ / 2n) for k ≥ 1. It needs 2n values of scratch in s.
func fdct1D(v, s []float32) {
	dct2(v, s)
	n := float32(len(v))
	v[0] /= n
	m := math.Sqrt2 / n
	for k := 1; k < len(v); k++ {
		v[k] *= m
	}
}

// fdctScratch returns the scratch that forwardDCT needs for a varblock of
// rows × cols pixels.
func fdctScratch(rows, cols int) int { return rows*cols + 3*max(rows, cols) }

// forwardDCT writes to out the DCT of the rows × cols pixels of p whose
// top left pixel is at x0, y0, rows and cols powers of 2 up to
// maxDCTSize, the inverse of idct2D, as rowDCTs and columnDCTs give it.
// It needs fdctScratch(rows, cols) values of scratch in s.
func forwardDCT(p *Plane, x0, y0, rows, cols int, out, s []float32) {
	t := s[:rows*cols]
	rowDCTs(p, x0, y0, rows, cols, cols, t, s[rows*cols:])
	columnDCTs(t, cols, rows, cols, out, s[rows*cols:])
}

// rowDCTs writes to out, width to a row, the DCT of fdct1D of each n
// pixels of each of the rows × width pixels of p whose top left pixel is
// at x0, y0, n a power of 2 that divides width: the frequencies of the
// pixels from x0 + jn of a row are at jn of the row of out. Pixels beyond
// the edge of p, which the blocks of a frame cover when its size is not
// a multiple of 8, repeat its last column and row. It needs 3n values of
// scratch in s.
func rowDCTs(p *Plane, x0, y0, rows, width, n int, out, s []float32) {
	for y := range rows {
		row := p.Pix[min(y0+y, p.Height-1)*p.Width:]
		o := out[y*width : (y+1)*width]
		for x := range o {
			o[x] = row[min(x0+x, p.Width-1)]
		}
		for j := 0; j < width; j += n {
			fdct1D(o[j:j+n], s)
		}
	}
}

// columnDCTs writes to out the DCT of a block of rows × cols pixels whose
// rows rowDCTs transformed to t, stride to a row: the DCT of fdct1D of
// each of its columns, in the matrix of min(rows, cols) rows and
// max(rows, cols) columns whose rows are the frequencies across the
// shorter side, across the columns if rows ≥ cols, so that out[0] is the
// mean of the pixels. It needs 3·rows values of scratch in s.
func columnDCTs(t []float32, stride, rows, cols int, out, s []float32) {
	v, sc := s[:rows], s[rows:]
	for fx := range cols {
		for y := range rows {
			v[y] = t[y*stride+fx]
		}
		fdct1D(v, sc)
		if rows < cols {
			for fy, c := range v {
				out[fy*cols+fx] = c
			}
		} else {
			copy(out[fx*rows:(fx+1)*rows], v)
		}
	}
}

// lfInverseBases holds, for each number n = 2^l of blocks of a side of a
// varblock, 1 to 32, at index l, the n × n values by which
// lowestFrequenciesToLF multiplies frequency f of the side for the LF
// sample of block j, at j·n + f: the inverse of the matrix of lfBases,
// the inverse DCT of idct1D, 1 for f = 0 and √2 cos((2j + 1)fπ / 2n) for
// f > 0, divided by the factor 8 sin(fπ / 16n) / sin(fπ / 2n) by which
// lfBases scales frequency f.
var lfInverseBases = func() [6][]float32 {
	var b [6][]float32
	for l := range b {
		n := 1 << l
		b[l] = make([]float32, n*n)
		for j := range n {
			for f := range n {
				v := 1.0
				if f > 0 {
					a := float64(f) * math.Pi
					v = math.Sqrt2 * math.Cos(float64(2*j+1)*a/float64(2*n)) /
						(8 * math.Sin(a/float64(16*n)) / math.Sin(a/float64(2*n)))
				}
				b[l][j*n+f] = float32(v)
			}
		}
	}
	return b
}()

// lowestFrequenciesToLF writes to lf, stride to a row, the LF samples of
// the blocks of a varblock of type t from its coefficients c, in the
// matrix of its coefficient order: those from which lowestFrequencies
// derives the lowest frequencies of c, one for each block, as the
// decoder derives them (Sneyers et al. 2025, Section 6.2). A varblock of
// one block has its lowest frequency, the mean of its pixels, as its
// sample; the samples of a larger one are the means of its blocks in
// the image of its lowest frequencies alone.
func lowestFrequenciesToLF(t TransformType, c, lf []float32, stride int) {
	bw, bh := t.Blocks()
	if bw == 1 && bh == 1 {
		lf[0] = c[0]
		return
	}
	cols := 8 * max(bw, bh)
	at := func(fx, fy int) float32 {
		if bh < bw {
			return c[fy*cols+fx]
		}
		return c[fx*cols+fy]
	}
	ky, kx := lfInverseBasis(bh), lfInverseBasis(bw)
	for j := range bh {
		for i := range bw {
			var sum float32
			for fy := range bh {
				var row float32
				for fx := range bw {
					row += at(fx, fy) * kx[i*bw+fx]
				}
				sum += row * ky[j*bh+fy]
			}
			lf[j*stride+i] = sum
		}
	}
}

// lfInverseBasis returns the values of lfInverseBases for a side of n
// blocks.
func lfInverseBasis(n int) []float32 {
	l := 0
	for 1<<l < n {
		l++
	}
	return lfInverseBases[l]
}
