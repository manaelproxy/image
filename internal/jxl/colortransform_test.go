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

import (
	"math"
	"testing"
)

// forwardXYB converts linear sRGB to XYB by the equations of Sneyers et
// al. 2025, Section 4.2.1, in float64.
func forwardXYB(r, g, b float64) [3]float64 {
	const bias = 0.00379307325527544933
	l := 0.3*r + 0.622*g + 0.078*b + bias
	m := 0.23*r + 0.692*g + 0.078*b + bias
	s := 0.2434227*r + 0.2047674*g + 0.5518099*b + bias
	lg, mg, sg := math.Cbrt(l)-math.Cbrt(bias), math.Cbrt(m)-math.Cbrt(bias), math.Cbrt(s)-math.Cbrt(bias)
	return [3]float64{(lg - mg) / 2, (lg + mg) / 2, sg}
}

// TestXYBToLinear converts the XYB of linear sRGB colours, by the
// forward equations of the article, back with the default inverse, at
// the default intensity target and at 1000 nits, where 1 is the white of
// 1000 nits and the colours of 255 nits scale by 255/1000; and with a
// custom inverse of a matrix and biases of its own.
func TestXYBToLinear(t *testing.T) {
	colours := [][3]float64{{0, 0, 0}, {1, 1, 1}, {1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {0.2, 0.5, 0.8}, {0.01, 0.002, 0.3}}
	for _, target := range []float32{255, 1000} {
		var p [3]Plane
		for c := range p {
			p[c] = Plane{Width: len(colours), Height: 1, Pix: make([]float32, len(colours))}
		}
		for i, rgb := range colours {
			xyb := forwardXYB(rgb[0], rgb[1], rgb[2])
			for c := range p {
				p[c].Pix[i] = float32(xyb[c])
			}
		}
		xybToLinear(&p, &defaultOpsinInverse, target)
		for i, rgb := range colours {
			for c := range p {
				want := rgb[c] * 255 / float64(target)
				if got := float64(p[c].Pix[i]); math.Abs(got-want) > 2e-4 {
					t.Errorf("intensity target %g, colour %v: channel %d is %g, want %g", target, rgb, c, got, want)
				}
			}
		}
	}

	// A custom inverse: the identity matrix and biases of −1/8, whose
	// cube root is −1/2.
	m := &OpsinInverseMatrix{Matrix: [3][3]float32{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}, Biases: [3]float32{-0.125, -0.125, -0.125}}
	var p [3]Plane
	for c, v := range []float32{0.25, 0.5, 1} { // X, Y and B
		p[c] = Plane{Width: 1, Height: 1, Pix: []float32{v}}
	}
	xybToLinear(&p, m, 255)
	// Y + X + 1/2, Y − X + 1/2 and B + 1/2, cubed, less 1/8.
	for c, want := range []float32{1.25*1.25*1.25 - 0.125, 0.75*0.75*0.75 - 0.125, 1.5*1.5*1.5 - 0.125} {
		if got := p[c].Pix[0]; math.Abs(float64(got-want)) > 1e-6 {
			t.Errorf("custom inverse, channel %d: %g, want %g", c, got, want)
		}
	}
}

// TestYCbCrToRGB checks the conversion of YCbCr against the equations of
// JFIF (ITU-T T.871, Clause 7) with Y offset by 128/255: grey for Cb and
// Cr of 0, and a colour of each.
func TestYCbCrToRGB(t *testing.T) {
	ycc := [][3]float64{{0, 0, 0}, {0.25, -0.5, 0}, {0, 0, 0.3}, {-0.1, 0.2, -0.3}} // Y, Cb, Cr
	var p [3]Plane
	for c := range p {
		p[c] = Plane{Width: len(ycc), Height: 1, Pix: make([]float32, len(ycc))}
	}
	for i, v := range ycc {
		p[0].Pix[i], p[1].Pix[i], p[2].Pix[i] = float32(v[1]), float32(v[0]), float32(v[2])
	}
	ycbcrToRGB(&p)
	for i, v := range ycc {
		y, cb, cr := v[0]+128.0/255, v[1], v[2]
		want := [3]float64{y + 1.402*cr, y - 0.344136*cb - 0.714136*cr, y + 1.772*cb}
		for c := range p {
			if got := float64(p[c].Pix[i]); math.Abs(got-want[c]) > 1e-5 {
				t.Errorf("YCbCr %v: channel %d is %g, want %g", v, c, got, want[c])
			}
		}
	}
}

// TestUpsampleChroma upsamples 3 × 2 samples across, to 5 and to 6
// samples, and 2 × 3 down, to 5 rows: each new sample is three quarters
// of the sample it comes from and a quarter of the next one on its side,
// the sample itself at the edges.
func TestUpsampleChroma(t *testing.T) {
	p := Plane{Width: 3, Height: 2, Pix: []float32{0, 4, 8, 16, 32, 0}}
	for _, n := range []int{5, 6} {
		got := upsampleChroma(p, true, n)
		want := [][]float32{
			{0, 1, 3, 5, 7, 8},
			{16, 20, 28, 24, 8, 0},
		}
		if got.Width != n || got.Height != 2 {
			t.Fatalf("%d across: %d × %d", n, got.Width, got.Height)
		}
		for y := range 2 {
			for x := range n {
				if got.Pix[y*n+x] != want[y][x] {
					t.Errorf("%d across: sample %d, %d is %g, want %g", n, x, y, got.Pix[y*n+x], want[y][x])
				}
			}
		}
	}

	v := Plane{Width: 2, Height: 3, Pix: []float32{0, 8, 4, 0, 8, 16}}
	got := upsampleChroma(v, false, 5)
	want := []float32{
		0, 8,
		1, 6,
		3, 2,
		5, 4,
		7, 12,
	}
	if got.Width != 2 || got.Height != 5 {
		t.Fatalf("down: %d × %d", got.Width, got.Height)
	}
	for i, w := range want {
		if got.Pix[i] != w {
			t.Errorf("down: sample %d, %d is %g, want %g", i%2, i/2, got.Pix[i], w)
		}
	}
}
