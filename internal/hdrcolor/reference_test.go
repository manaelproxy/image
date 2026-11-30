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
	"slices"
	"strings"
	"testing"
)

// TestPQReference checks the PQ transfer function against values of the
// formula of ITU-R BT.2100, Table 4, computed independently to 50 digits
// with Python's decimal module. They agree with the PQ signals that
// Report ITU-R BT.2408 quotes, 58% for 203 cd/m² and 75% for 1000 cd/m².
func TestPQReference(t *testing.T) {
	for _, tt := range []struct{ fd, e float64 }{
		{0.1, 0.062336865662695881810824956058780321799412655216146},
		{1, 0.14994573210017977456667179988937139096797778880427},
		{100, 0.50807842151739485506512812884152771112624439721184},
		{203, 0.58068888104160783796468311638913260825925117993805},
		{1000, 0.75182709624704177314306023051117206578756674286127},
		{4000, 0.90257239331094049310893611994957474143355618804852},
		{10000, 1},
	} {
		if got := LuminanceToPQ(tt.fd); !near(got, tt.e, 1e-14) {
			t.Errorf("LuminanceToPQ(%g) = %.17g, want %.17g", tt.fd, got, tt.e)
		}
		if got := PQToLuminance(tt.e); !near(got, tt.fd, tt.fd*1e-12) {
			t.Errorf("PQToLuminance(%.17g) = %.17g, want %g", tt.e, got, tt.fd)
		}
	}
}

// TestHLGReference checks the HLG OETF against values of the formula of
// ITU-R BT.2100, Table 5, computed independently to 50 digits.
func TestHLGReference(t *testing.T) {
	for _, tt := range []struct{ e, v float64 }{
		{0, 0},
		{1.0 / 12, 0.5},
		{0.25, 0.73854926759538937095067929682348636044242892654928},
		{0.5, 0.87164347087417718295709534226935415719092923776951},
		{1, 0.99999999506613058251361104468789043487776499439345},
	} {
		if got := HLGOETF(tt.e); !near(got, tt.v, 1e-14) {
			t.Errorf("HLGOETF(%g) = %.17g, want %.17g", tt.e, got, tt.v)
		}
		if got := HLGInverseOETF(tt.v); !near(got, tt.e, 1e-13) {
			t.Errorf("HLGInverseOETF(%.17g) = %.17g, want %g", tt.v, got, tt.e)
		}
	}
}

// TestReferenceWhite checks that a sample of 1.0 is ReferenceWhite in
// both HDR signals: the PQ signal of 203 cd/m², and an HLG signal near the
// 75% at which BT.2408, Table 1, places Reference White on a 1000 cd/m²
// display, and that both come back as 1.0.
func TestReferenceWhite(t *testing.T) {
	if ReferenceWhite != 203 {
		t.Fatalf("ReferenceWhite = %g, want 203", ReferenceWhite)
	}
	m := NewImage(image.Rect(0, 0, 1, 1), BT2100)
	copy(m.Pix, []float32{1, 1, 1})
	pq, _, err := m.PQ(ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pq.RGBA64At(0, 0).G, uint16(LuminanceToPQ(203)*0xffff+0.5); got != want {
		t.Errorf("PQ of SDR white = %d, want %d", got, want)
	}
	hlg, _, err := m.HLG(ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got := float64(hlg.RGBA64At(0, 0).G) / 0xffff; !near(got, 0.75, 0.005) {
		t.Errorf("HLG of SDR white = %g, want about 0.75", got)
	}
	for name, f := range map[string]func() (*Image, error){
		"FromPQ":  func() (*Image, error) { return FromPQ(pq, BT2100, ReferenceWhite) },
		"FromHLG": func() (*Image, error) { return FromHLG(hlg, BT2100, ReferenceWhite, 1000) },
	} {
		back, err := f()
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range back.Pix {
			if !near(float64(v), 1, 2e-4) {
				t.Errorf("%s of SDR white = %v, want 1.0", name, back.Pix)
				break
			}
		}
	}
}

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

// TestNonFinite checks that a NaN or infinite sample is an error for every
// function that reads samples, and that the functions that change samples
// in place leave the image as it was.
func TestNonFinite(t *testing.T) {
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		m := NewImage(image.Rect(-1, 2, 2, 4), DisplayP3)
		for i := range m.Pix {
			m.Pix[i] = float32(i) / 8
		}
		m.Pix[len(m.Pix)-2] = bad
		orig := slices.Clone(m.Pix)
		check := func(name string, err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), "(1, 3) is not finite") {
				t.Errorf("%s with %g: %v, want an error at (1, 3)", name, bad, err)
			}
			if !slices.EqualFunc(m.Pix, orig, func(a, b float32) bool { return math.Float32bits(a) == math.Float32bits(b) }) {
				t.Fatalf("%s with %g changed the image", name, bad)
			}
		}
		check("ConvertPrimaries", ConvertPrimaries(m, BT2100))
		check("ConvertPrimaries to its own primaries", ConvertPrimaries(m, DisplayP3))
		check("ToneMap", ToneMap(m, 4))
		_, _, err := m.SRGB()
		check("SRGB", err)
		_, _, err = m.PQ(ReferenceWhite)
		check("PQ", err)
		_, _, err = m.HLG(ReferenceWhite, 1000)
		check("HLG", err)
	}

	// A finite sample that the conversion takes beyond float32 is an
	// error too, and leaves the image as it was.
	m := NewImage(image.Rect(0, 0, 2, 1), BT2100)
	copy(m.Pix, []float32{0.5, 0.5, 0.5, math.MaxFloat32, 0, 0})
	orig := slices.Clone(m.Pix)
	if err := ConvertPrimaries(m, BT709); err == nil || !slices.Equal(m.Pix, orig) || m.Primaries != BT2100 {
		t.Errorf("ConvertPrimaries of the greatest float32 red: %v, image %v", err, m.Pix)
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

// TestAlpha checks that the conversions take the colour of a pixel
// without its alpha, the stored one of a non-premultiplied image and the
// one divided out of a premultiplied image, and that the encoded images
// are opaque.
func TestAlpha(t *testing.T) {
	b := image.Rect(0, 0, 3, 1)
	straight := image.NewNRGBA(b)
	straight64 := image.NewNRGBA64(b)
	premul := image.NewRGBA64(b)
	generic := image.NewPaletted(b, color.Palette{color.NRGBA{200, 100, 50, 0xff}, color.NRGBA{200, 100, 50, 0x80}, color.NRGBA{200, 100, 50, 0}})
	opaque := image.NewNRGBA(b)
	for x, c := range []color.NRGBA{{200, 100, 50, 0xff}, {200, 100, 50, 0x80}, {200, 100, 50, 0}} {
		straight.SetNRGBA(x, 0, c)
		c64 := color.NRGBA64{uint16(c.R) * 257, uint16(c.G) * 257, uint16(c.B) * 257, uint16(c.A) * 257}
		straight64.SetNRGBA64(x, 0, c64)
		premul.Set(x, 0, c64)
		generic.SetColorIndex(x, 0, uint8(x))
		c.A = 0xff
		opaque.SetNRGBA(x, 0, c)
	}
	want, err := FromSRGB(opaque, BT709)
	if err != nil {
		t.Fatal(err)
	}
	premultiplied := map[string]bool{"RGBA64": true, "Paletted": true}
	for name, src := range map[string]image.Image{"NRGBA": straight, "NRGBA64": straight64, "RGBA64": premul, "Paletted": generic} {
		got, err := FromSRGB(src, BT709)
		if err != nil {
			t.Fatal(err)
		}
		for x := range 3 {
			gr, gg, gb := got.RGB(x, 0)
			wr, wg, wb := want.RGB(x, 0)
			if premultiplied[name] && x == 2 {
				// A transparent premultiplied pixel has no colour left.
				wr, wg, wb = 0, 0, 0
			}
			// 16-bit premultiplication by 0x8080 loses up to a unit.
			if !near(float64(gr), float64(wr), 1e-4) || !near(float64(gg), float64(wg), 1e-4) || !near(float64(gb), float64(wb), 1e-4) {
				t.Errorf("%s pixel %d = %g %g %g, want %g %g %g", name, x, gr, gg, gb, wr, wg, wb)
			}
		}
	}
	pq, err := FromPQ(straight, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	pqOpaque, err := FromPQ(opaque, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pq.Pix, pqOpaque.Pix) {
		t.Errorf("FromPQ of a translucent image = %v, want %v", pq.Pix, pqOpaque.Pix)
	}
	hlg, err := FromHLG(straight64, BT2100, ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	hlgOpaque, err := FromHLG(opaque, BT2100, ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(hlg.Pix, hlgOpaque.Pix) {
		t.Errorf("FromHLG of a translucent image = %v, want %v", hlg.Pix, hlgOpaque.Pix)
	}
	for name, enc := range map[string]func() (*image.RGBA64, int, error){
		"SRGB": want.SRGB,
		"PQ":   func() (*image.RGBA64, int, error) { return want.PQ(ReferenceWhite) },
		"HLG":  func() (*image.RGBA64, int, error) { return want.HLG(ReferenceWhite, 1000) },
	} {
		out, _, err := enc()
		if err != nil {
			t.Fatal(err)
		}
		if !out.Opaque() {
			t.Errorf("%s returned a translucent image", name)
		}
	}
}

// TestAllocs checks that the functions that work in place allocate
// nothing, and that the conversions allocate only their result.
func TestAllocs(t *testing.T) {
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
	if n := testing.AllocsPerRun(10, func() {
		if err := ToneMap(m, 2); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("ToneMap made %g allocations", n)
	}
	src := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	if _, err := FromSRGB(src, BT709); err != nil { // builds the tables once
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(10, func() {
		if _, err := FromSRGB(src, BT709); err != nil {
			t.Fatal(err)
		}
	}); n > 2 {
		t.Errorf("FromSRGB made %g allocations, want its Image and samples", n)
	}
	if n := testing.AllocsPerRun(10, func() {
		if _, _, err := m.SRGB(); err != nil {
			t.Fatal(err)
		}
	}); n > 2 {
		t.Errorf("SRGB made %g allocations, want its image and samples", n)
	}
}
