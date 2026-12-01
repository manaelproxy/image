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
	"image/color"
	"math"
	"testing"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestSRGBTransfer(t *testing.T) {
	tests := []struct{ v, l float64 }{
		{0, 0},
		{0.04045, 0.04045 / 12.92},
		{0.5, 0.21404114048223255},
		{1, 1},
		{-0.5, -0.21404114048223255},
	}
	for _, tt := range tests {
		if got := SRGBToLinear(tt.v); !near(got, tt.l, 1e-15) {
			t.Errorf("SRGBToLinear(%g) = %.17g, want %.17g", tt.v, got, tt.l)
		}
		// The pieces of LinearToSRGB meet 5e-8 away from those of
		// SRGBToLinear, so the inverse is checked to 1e-7.
		if got := LinearToSRGB(tt.l); !near(got, tt.v, 1e-7) {
			t.Errorf("LinearToSRGB(%g) = %.17g, want %.17g", tt.l, got, tt.v)
		}
	}
	// The two pieces nearly meet at the breakpoint.
	if lo, hi := 0.04045/12.92, math.Pow((0.04045+0.055)/1.055, 2.4); !near(lo, hi, 1e-7) {
		t.Errorf("the pieces differ by %g at the breakpoint", lo-hi)
	}
	for i := range 1001 {
		v := float64(i)/500 - 0.5 // [-0.5, 1.5]
		if got := LinearToSRGB(SRGBToLinear(v)); !near(got, v, 1e-12) {
			t.Fatalf("round trip of %g = %.17g", v, got)
		}
	}
}

// TestSRGBTable checks the bound that srgbSegments documents.
func TestSRGBTable(t *testing.T) {
	_, tab := srgbTables()
	worst := 0.0
	for i := range 1 << 16 {
		v := float64(i) / 0xffff
		worst = max(worst, math.Abs(float64(srgbToLinearUnit(tab, v))-SRGBToLinear(v)))
	}
	// The interpolation error is below 3e-8, and the result is rounded
	// to a float32, which adds at most 6e-8 near 1.0.
	if worst > 9e-8 {
		t.Fatalf("worst error %g", worst)
	}
}

func TestPQ(t *testing.T) {
	if got := PQToLuminance(0); got != 0 {
		t.Errorf("PQToLuminance(0) = %g", got)
	}
	if got := PQToLuminance(1); !near(got, 10000, 1e-9) {
		t.Errorf("PQToLuminance(1) = %g", got)
	}
	// ITU-R BT.2408 places HDR Reference White, 203 cd/m², at a PQ
	// signal of 58%.
	if got := LuminanceToPQ(203); !near(got, 0.58, 0.005) {
		t.Errorf("LuminanceToPQ(203) = %g, want about 0.58", got)
	}
	for _, fd := range []float64{0.001, 0.1, 1, 100, 203, 1000, 4000, 10000} {
		if got := PQToLuminance(LuminanceToPQ(fd)); !near(got, fd, fd*1e-9) {
			t.Errorf("round trip of %g cd/m² = %.17g", fd, got)
		}
	}
	if got := LuminanceToPQ(20000); got != 1 {
		t.Errorf("LuminanceToPQ(20000) = %g, want 1", got)
	}
	// A luminance of 0 is a signal of c1^m2, about 7.3e-7, not 0.
	if got, want := LuminanceToPQ(-1), math.Pow(pqC1, pqM2); got != want {
		t.Errorf("LuminanceToPQ(-1) = %g, want %g", got, want)
	}
}

func TestHLG(t *testing.T) {
	if got := HLGOETF(1.0 / 12); !near(got, 0.5, 1e-15) {
		t.Errorf("HLGOETF(1/12) = %g", got)
	}
	if got := HLGOETF(1); !near(got, 1, 1e-6) {
		t.Errorf("HLGOETF(1) = %g", got)
	}
	// The logarithmic piece meets the square root at 1/12, in value.
	if lo, hi := math.Sqrt(3.0/12), hlgA*math.Log(12.0/12-hlgB)+hlgC; !near(lo, hi, 1e-8) {
		t.Errorf("the pieces differ by %g at 1/12", lo-hi)
	}
	for i := range 1001 {
		e := float64(i) / 1000
		if got := HLGInverseOETF(HLGOETF(e)); !near(got, e, 1e-12) {
			t.Fatalf("round trip of %g = %.17g", e, got)
		}
	}
	lum := BT2100.Luminance()
	if g := hlgGamma(1000); g != 1.2 {
		t.Errorf("hlgGamma(1000) = %g", g)
	}
	// ITU-R BT.2408 places HDR Reference White at an HLG signal of 75%,
	// which a 1000 cd/m² display shows at 203 cd/m².
	e := HLGInverseOETF(0.75)
	fd := hlgOOTF([3]float64{e, e, e}, lum, 1000)
	if !near(fd[0], 203, 1) {
		t.Errorf("75%% HLG shows at %g cd/m², want about 203", fd[0])
	}
	for _, c := range [][3]float64{{0.1, 0.5, 0.9}, {1, 0, 0}, {0.26, 0.26, 0.26}, {0, 0, 0.001}} {
		for _, peak := range []float64{400, 1000, 2000} {
			got := hlgInverseOOTF(hlgOOTF(c, lum, peak), lum, peak)
			for i := range 3 {
				if !near(got[i], c[i], 1e-12) {
					t.Fatalf("OOTF round trip of %v at %g cd/m² = %v", c, peak, got)
				}
			}
		}
	}
}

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

func TestFromSRGB(t *testing.T) {
	b := image.Rect(1, 2, 6, 5)
	nrgba := image.NewNRGBA(b)
	gray := image.NewGray(b)
	ycc := image.NewYCbCr(b, image.YCbCrSubsampleRatio444)
	rgba64 := image.NewRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			v := uint8(40*x + 13*y)
			nrgba.SetNRGBA(x, y, color.NRGBA{v, v / 2, 255 - v, 7})
			gray.SetGray(x, y, color.Gray{v})
			i := ycc.YOffset(x, y)
			ycc.Y[i], ycc.Cb[i], ycc.Cr[i] = v, 128, 128
			rgba64.SetRGBA64(x, y, color.RGBA64{uint16(v) * 257, uint16(v/2) * 257, uint16(255-v) * 257, 0xffff})
		}
	}
	check := func(name string, src image.Image, want func(x, y int) [3]float64, tol float64) {
		t.Helper()
		m, err := FromSRGB(src, BT709)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Rect != b || m.Primaries != BT709 {
			t.Fatalf("%s: bounds %v, primaries %v", name, m.Rect, m.Primaries)
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bb := m.RGB(x, y)
				w := want(x, y)
				if !near(float64(r), w[0], tol) || !near(float64(g), w[1], tol) || !near(float64(bb), w[2], tol) {
					t.Fatalf("%s at (%d, %d) = %v %v %v, want %v", name, x, y, r, g, bb, w)
				}
			}
		}
	}
	lin := func(v uint8) float64 { return SRGBToLinear(float64(v) / 255) }
	ref := func(x, y int) [3]float64 {
		v := uint8(40*x + 13*y)
		return [3]float64{lin(v), lin(v / 2), lin(255 - v)}
	}
	grayRef := func(x, y int) [3]float64 {
		v := lin(uint8(40*x + 13*y))
		return [3]float64{v, v, v}
	}
	check("NRGBA", nrgba, ref, 6e-8)
	check("RGBA64", rgba64, ref, 1e-7)
	check("Gray", gray, grayRef, 6e-8)
	check("YCbCr", ycc, grayRef, 1e-7)

	if _, err := FromSRGB(image.NewGray(image.Rect(0, 0, 0, 3)), BT709); err == nil {
		t.Error("FromSRGB of an empty image succeeded")
	}
	if _, err := FromSRGB(gray, 9); err == nil {
		t.Error("FromSRGB with unknown primaries succeeded")
	}
}

// TestYCbCrToRGB checks the JFIF conversion on the primaries of YCbCr.
func TestYCbCrToRGB(t *testing.T) {
	for _, tt := range []struct {
		y, cb, cr uint8
		r, g, b   float64
	}{
		{0, 128, 128, 0, 0, 0},
		{255, 128, 128, 1, 1, 1},
		{76, 85, 255, 1, 0, 0},  // red: Y = 0.299·255, Cr = 255
		{29, 255, 107, 0, 0, 1}, // blue: Y = 0.114·255, Cb = 255
		{150, 44, 21, 0, 1, 0},  // green
	} {
		r, g, b := YCbCrToRGB(tt.y, tt.cb, tt.cr)
		if !near(r, tt.r, 0.01) || !near(g, tt.g, 0.01) || !near(b, tt.b, 0.01) {
			t.Errorf("YCbCrToRGB(%d, %d, %d) = %g %g %g, want %g %g %g", tt.y, tt.cb, tt.cr, r, g, b, tt.r, tt.g, tt.b)
		}
	}
}

func TestEncode(t *testing.T) {
	m := NewImage(image.Rect(0, 0, 4, 1), BT709)
	copy(m.Pix, []float32{
		-0.1, 0.5, 1.5, // two samples out of SDR range
		0, 0, 0,
		1, 1, 1,
		0.2140411, 0.2140411, 0.2140411,
	})
	sdr, n, err := m.SRGB()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("SRGB clipped %d samples, want 2", n)
	}
	if c := sdr.RGBA64At(0, 0); c.R != 0 || c.B != 0xffff || c.A != 0xffff {
		t.Errorf("clipped pixel = %v", c)
	}
	if c := sdr.RGBA64At(3, 0); !near(float64(c.R), 0x7fff, 1) {
		t.Errorf("SRGB of linear 0.214 = %v, want half", c)
	}

	hdr := NewImage(image.Rect(0, 0, 3, 1), BT2100)
	copy(hdr.Pix, []float32{
		1, 1, 1, // reference white
		60, 0, -1, // 12180 cd/m² is above PQ, and -1 below
		math.MaxFloat32, 0, 0, // the greatest float32
	})
	pq, n, err := hdr.PQ(ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("PQ clipped %d samples, want 3", n)
	}
	if c := pq.RGBA64At(0, 0); !near(float64(c.G)/0xffff, LuminanceToPQ(203), 1.0/0xffff) {
		t.Errorf("PQ of reference white = %v", c)
	}
	if c := pq.RGBA64At(1, 0); c.R != 0xffff || c.B != 0 {
		t.Errorf("PQ of out-of-range pixel = %v", c)
	}
	hlg, n, err := hdr.HLG(ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("HLG clipped %d samples, want 3", n)
	}
	if c := hlg.RGBA64At(0, 0); !near(float64(c.G)/0xffff, 0.75, 0.002) {
		t.Errorf("HLG of reference white = %g, want about 0.75", float64(c.G)/0xffff)
	}
	for _, nits := range []float64{0, 0.5, -1, math.NaN(), math.Inf(1), 2e7} {
		if _, _, err := hdr.PQ(nits); err == nil {
			t.Errorf("PQ(%g) succeeded", nits)
		}
		if _, _, err := hdr.HLG(ReferenceWhite, nits); err == nil {
			t.Errorf("HLG(203, %g) succeeded", nits)
		}
	}
}

// TestHDRRoundTrip checks that FromPQ and FromHLG invert Image.PQ and
// Image.HLG to the precision of 16-bit samples.
func TestHDRRoundTrip(t *testing.T) {
	m := NewImage(image.Rect(0, 0, 8, 8), BT2100)
	for i := range m.Pix {
		// Up to twice reference white, which keeps saturated colours
		// within the range of the HLG OETF on a 1000 cd/m² display.
		m.Pix[i] = float32(i%11) * 0.2
	}
	pq, n, err := m.PQ(ReferenceWhite)
	if err != nil || n != 0 {
		t.Fatalf("PQ: %d clipped, %v", n, err)
	}
	back, err := FromPQ(pq, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	for i := range m.Pix {
		if v, w := float64(back.Pix[i]), float64(m.Pix[i]); !near(v, w, 2e-4*w+1e-5) {
			t.Fatalf("PQ round trip of sample %d: %g, want %g", i, v, w)
		}
	}
	hlg, n, err := m.HLG(ReferenceWhite, 1000)
	if err != nil || n != 0 {
		t.Fatalf("HLG: %d clipped, %v", n, err)
	}
	back, err = FromHLG(hlg, BT2100, ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i := range m.Pix {
		if v, w := float64(back.Pix[i]), float64(m.Pix[i]); !near(v, w, 2e-4*w+1e-4) {
			t.Fatalf("HLG round trip of sample %d: %g, want %g", i, v, w)
		}
	}
}

// TestStraight checks that the colour that straight takes from each type
// that image/png returns is the one color.NRGBA64Model gives.
func TestStraight(t *testing.T) {
	r := image.Rect(0, 0, 3, 2)
	rgba64 := image.NewRGBA64(r)
	gray16 := image.NewGray16(r)
	for i, c := range []color.RGBA64{{0x1234, 0x5678, 0x9abc, 0xffff}, {0, 0xffff, 0x8000, 0xffff}, {0x1000, 0x2000, 0x3000, 0x8000}, {}, {0xffff, 0xffff, 0xffff, 0xffff}, {1, 2, 3, 4}} {
		rgba64.SetRGBA64(i%3, i/3, c)
		gray16.SetGray16(i%3, i/3, color.Gray16{c.G})
	}
	for _, m := range []image.Image{rgba64, gray16} {
		for y := range 2 {
			for x := range 3 {
				want := color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64)
				if got := straight(m, x, y); got != want {
					t.Errorf("%T at (%d, %d): straight is %v, want %v", m, x, y, got, want)
				}
			}
		}
	}
}
