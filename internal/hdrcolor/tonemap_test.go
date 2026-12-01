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

package hdrcolor

import (
	"image"
	"math"
	"slices"
	"testing"
)

func TestToneMap(t *testing.T) {
	const h = 4.0
	lum := BT709.Luminance()
	luma := func(r, g, b float64) float64 { return lum[0]*r + lum[1]*g + lum[2]*b }
	pixels := [][3]float64{
		{0, 0, 0},       // black
		{1, 1, 1},       // SDR white
		{h, h, h},       // the peak, which becomes SDR white
		{16, 16, 16},    // above the peak
		{8, 0, 0},       // a saturated red whose luminance is below the peak
		{2, 1, -0.5},    // outside the gamut
		{-1, -2, -3},    // nothing positive
		{0.5, -0.1, -1}, // luminance below 0
	}
	m := NewImage(image.Rect(0, 0, len(pixels), 1), BT709)
	for x, p := range pixels {
		m.SetRGB(x, 0, float32(p[0]), float32(p[1]), float32(p[2]))
	}
	if err := ToneMap(m, h); err != nil {
		t.Fatal(err)
	}
	// Y' = Y·(1 + Y/h²)/(1 + Y), and every channel is scaled by Y'/Y.
	f := func(v float64) float64 { return v * (1 + v/(h*h)) / (1 + v) }
	for x, p := range pixels {
		want := p
		if y := luma(p[0], p[1], p[2]); y > 0 {
			for c := range 3 {
				want[c] = p[c] * f(y) / y
			}
		}
		r, g, b := m.RGB(x, 0)
		for c, v := range []float32{r, g, b} {
			if !near(float64(v), want[c], 1e-6*max(1, math.Abs(want[c]))) {
				t.Errorf("pixel %v = %g %g %g, want %v", p, r, g, b, want)
				break
			}
		}
	}
	if r, _, _ := m.RGB(1, 0); !near(float64(r), 17.0/32, 1e-7) {
		t.Errorf("SDR white maps to %g, want 17/32", r)
	}
	if r, g, b := m.RGB(2, 0); !near(float64(r), 1, 1e-6) || !near(float64(g), 1, 1e-6) || !near(float64(b), 1, 1e-6) {
		t.Errorf("the peak maps to %g %g %g, want 1", r, g, b)
	}
	if r, _, _ := m.RGB(3, 0); r <= 1 {
		t.Errorf("a highlight above the peak maps to %g, not above 1", r)
	}
	if r, _, _ := m.RGB(4, 0); r <= 1 {
		t.Errorf("a saturated red maps to %g, which ToneMap should leave above 1 for SRGB to clip", r)
	}

	// The curve is increasing, so tones keep their order.
	prev := -1.0
	for i := range 1000 {
		v := float64(i) / 100
		if got := f(v); got <= prev {
			t.Fatalf("the curve decreases at %g", v)
		} else {
			prev = got
		}
	}

	// A headroom of 1 changes nothing.
	one := NewImage(image.Rect(0, 0, 2, 1), DisplayP3)
	copy(one.Pix, []float32{0.25, 3, -1, 0.5, 0.5, 0.5})
	orig := slices.Clone(one.Pix)
	if err := ToneMap(one, 1); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(one.Pix, orig) {
		t.Errorf("ToneMap with headroom 1 changed %v to %v", orig, one.Pix)
	}
}

// TestSDRPath checks the SDR rendition of an HDR image, as the package
// documentation gives it: ToneMap, ConvertPrimaries and SRGB. A pixel at
// the peak becomes SDR white, and an HDR image whose colours are in the
// gamut of the SDR primaries is not clipped.
func TestSDRPath(t *testing.T) {
	const peak = 1000.0
	m := NewImage(image.Rect(0, 0, 3, 1), BT2100)
	h := peak / ReferenceWhite
	copy(m.Pix, []float32{
		float32(h), float32(h), float32(h),
		1, 1, 1,
		0.18, 0.18, 0.18,
	})
	if err := ToneMap(m, h); err != nil {
		t.Fatal(err)
	}
	if err := ConvertPrimaries(m, BT709); err != nil {
		t.Fatal(err)
	}
	sdr, n, err := m.SRGB()
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("SRGB clipped %d samples, want 0", n)
	}
	if c := sdr.RGBA64At(0, 0); c.R < 0xfffe || c.G < 0xfffe || c.B < 0xfffe {
		t.Errorf("the peak is %v, want white", c)
	}
	if a, b := sdr.RGBA64At(1, 0).G, sdr.RGBA64At(2, 0).G; a <= b || a == 0xffff {
		t.Errorf("SDR white is %d and 18%% grey %d", a, b)
	}
}

// TestToneMapAllocs checks that ToneMap, which works in place, allocates
// nothing.
func TestToneMapAllocs(t *testing.T) {
	m := NewImage(image.Rect(0, 0, 64, 64), BT709)
	for i := range m.Pix {
		m.Pix[i] = float32(i%5) / 2
	}
	if n := testing.AllocsPerRun(10, func() {
		if err := ToneMap(m, 2); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("ToneMap made %g allocations", n)
	}
}
