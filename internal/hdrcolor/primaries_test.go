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
	"strings"
	"testing"
)

func TestPrimaries(t *testing.T) {
	// The luminance coefficients derived from the chromaticities agree
	// with those ITU-R BT.709-6 and BT.2100 state to four decimals.
	for _, tt := range []struct {
		p    Primaries
		want [3]float64
	}{
		{BT709, [3]float64{0.2126, 0.7152, 0.0722}},
		{BT2100, [3]float64{0.2627, 0.6780, 0.0593}},
	} {
		got := tt.p.Luminance()
		for i := range 3 {
			if !near(got[i], tt.want[i], 5e-5) {
				t.Errorf("%v luminance = %v, want %v", tt.p, got, tt.want)
			}
		}
	}
	// libultrahdr's tables (gainmapmath.cpp), to the six decimals it
	// prints them with.
	libultrahdr := []struct {
		from, to Primaries
		m        [9]float64
	}{
		{BT709, DisplayP3, [9]float64{0.822462, 0.177537, 0.000001, 0.033194, 0.966807, -0.000001, 0.017083, 0.072398, 0.91052}},
		{BT709, BT2100, [9]float64{0.627404, 0.329282, 0.043314, 0.069097, 0.919541, 0.011362, 0.016392, 0.088013, 0.895595}},
		{DisplayP3, BT709, [9]float64{1.22494, -0.22494, 0, -0.042057, 1.042057, 0, -0.019638, -0.078636, 1.098274}},
		{DisplayP3, BT2100, [9]float64{0.753833, 0.198597, 0.04757, 0.045744, 0.941777, 0.012479, -0.00121, 0.017601, 0.983608}},
		{BT2100, BT709, [9]float64{1.660491, -0.587641, -0.07285, -0.124551, 1.1329, -0.008349, -0.018151, -0.100579, 1.11873}},
		{BT2100, DisplayP3, [9]float64{1.343578, -0.282179, -0.061399, -0.065298, 1.075788, -0.01049, 0.002822, -0.019598, 1.016777}},
	}
	for _, tt := range libultrahdr {
		got := conversion(tt.from, tt.to)
		for i := range 9 {
			if !near(got[i/3][i%3], tt.m[i], 2e-6) {
				t.Errorf("%v to %v = %v, libultrahdr %v", tt.from, tt.to, got, tt.m)
				break
			}
		}
	}
	ps := []Primaries{BT709, DisplayP3, BT2100}
	for _, from := range ps {
		for _, to := range ps {
			white := conversion(from, to).apply([3]float64{1, 1, 1})
			for i := range 3 {
				if !near(white[i], 1, 1e-12) {
					t.Errorf("%v to %v maps white to %v", from, to, white)
				}
			}
		}
	}
}

func TestConvertPrimaries(t *testing.T) {
	m := NewImage(image.Rect(2, 3, 5, 5), DisplayP3)
	for i := range m.Pix {
		m.Pix[i] = float32(i%7) / 3
	}
	orig := append([]float32(nil), m.Pix...)
	if err := ConvertPrimaries(m, BT709); err != nil {
		t.Fatal(err)
	}
	if m.Primaries != BT709 {
		t.Fatalf("Primaries = %v", m.Primaries)
	}
	negative := false
	for _, v := range m.Pix {
		negative = negative || v < 0
	}
	if !negative {
		t.Error("converting saturated P3 to BT.709 kept every sample in gamut")
	}
	if err := ConvertPrimaries(m, DisplayP3); err != nil {
		t.Fatal(err)
	}
	for i := range orig {
		if !near(float64(m.Pix[i]), float64(orig[i]), 1e-6) {
			t.Fatalf("round trip changed sample %d from %g to %g", i, orig[i], m.Pix[i])
		}
	}
	if err := ConvertPrimaries(m, 0); err == nil {
		t.Error("ConvertPrimaries to unknown primaries succeeded")
	}
	if err := ConvertPrimaries(&Image{Rect: image.Rect(0, 0, 2, 2), Primaries: BT709}, BT2100); err == nil {
		t.Error("ConvertPrimaries of an image without samples succeeded")
	}
}

// TestUnsupportedPrimaries checks that primaries other than the named ones
// are rejected by every function that takes them.
func TestUnsupportedPrimaries(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 2, 2))
	for _, p := range []Primaries{0, BT2100 + 1, 255} {
		if p.Valid() {
			t.Errorf("%v is valid", p)
		}
		if got := p.String(); !strings.HasPrefix(got, "Primaries(") {
			t.Errorf("String of %d = %q", uint8(p), got)
		}
		m := NewImage(image.Rect(0, 0, 2, 2), p)
		errs := map[string]error{
			"Check":                 m.Check(),
			"ToneMap":               ToneMap(m, 2),
			"ConvertPrimaries from": ConvertPrimaries(m, BT709),
			"ConvertPrimaries to":   ConvertPrimaries(NewImage(image.Rect(0, 0, 2, 2), BT709), p),
		}
		_, errs["FromSRGB"] = FromSRGB(src, p)
		_, errs["FromPQ"] = FromPQ(src, p, ReferenceWhite)
		_, errs["FromHLG"] = FromHLG(src, p, ReferenceWhite, 1000)
		_, _, errs["SRGB"] = m.SRGB()
		_, _, errs["PQ"] = m.PQ(ReferenceWhite)
		_, _, errs["HLG"] = m.HLG(ReferenceWhite, 1000)
		for name, err := range errs {
			if err == nil || !strings.Contains(err.Error(), "unknown primaries") {
				t.Errorf("%s with primaries %d: %v, want unknown primaries", name, uint8(p), err)
			}
		}
	}
	m := NewImage(image.Rect(0, 0, 1, 1), BT709)
	for _, h := range []float64{0, 0.5, math.NaN(), math.Inf(1), 2e7} {
		if err := ToneMap(m, h); err == nil {
			t.Errorf("ToneMap with headroom %g succeeded", h)
		}
	}
}

// TestConvertPrimariesAllocs checks that ConvertPrimaries, which works in
// place, allocates nothing.
func TestConvertPrimariesAllocs(t *testing.T) {
	m := NewImage(image.Rect(0, 0, 64, 64), BT709)
	for i := range m.Pix {
		m.Pix[i] = float32(i%5) / 2
	}
	p := []Primaries{DisplayP3, BT2100, BT709}
	i := 0
	if n := testing.AllocsPerRun(10, func() {
		if err := ConvertPrimaries(m, p[i%3]); err != nil {
			t.Fatal(err)
		}
		i++
	}); n != 0 {
		t.Errorf("ConvertPrimaries made %g allocations", n)
	}
}
