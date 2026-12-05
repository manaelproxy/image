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
	"testing"
)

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

// TestNYCbCrA checks that the conversions take the colour of an
// *image.NYCbCrA, which is not premultiplied, as that of its
// *image.YCbCr, whatever its alpha, transparent pixels included.
func TestNYCbCrA(t *testing.T) {
	m := image.NewNYCbCrA(image.Rect(1, 2, 4, 4), image.YCbCrSubsampleRatio420)
	for i := range m.Y {
		m.Y[i] = uint8(40 + 60*i)
	}
	for i := range m.Cb {
		m.Cb[i], m.Cr[i] = uint8(90+50*i), uint8(200-70*i)
	}
	for i := range m.A {
		m.A[i] = []uint8{0xff, 0x80, 0, 1}[i%4]
	}
	for name, f := range map[string]func(image.Image) (*Image, error){
		"FromSRGB": func(m image.Image) (*Image, error) { return FromSRGB(m, BT709) },
		"FromPQ":   func(m image.Image) (*Image, error) { return FromPQ(m, BT2100, ReferenceWhite) },
		"FromHLG":  func(m image.Image) (*Image, error) { return FromHLG(m, BT2100, ReferenceWhite, 1000) },
	} {
		got, err := f(m)
		if err != nil {
			t.Fatal(err)
		}
		want, err := f(&m.YCbCr)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Pix, want.Pix) || got.Rect != want.Rect {
			t.Errorf("%s of an *image.NYCbCrA = %v, want %v", name, got.Pix, want.Pix)
		}
	}
}

// TestConvertAllocs checks that the conversions allocate only their
// result.
func TestConvertAllocs(t *testing.T) {
	m := NewImage(image.Rect(0, 0, 64, 64), BT709)
	for i := range m.Pix {
		m.Pix[i] = float32(i%5) / 2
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

// TestFromFunc checks that FromFunc converts the samples of a 16-bit image
// as FromSRGB, FromPQ and FromHLG convert the image, and that it keeps
// linear and sRGB samples outside [0, 1].
func TestFromFunc(t *testing.T) {
	r := image.Rect(1, 2, 9, 7)
	src := image.NewNRGBA64(r)
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 37)
	}
	rgb := func(x, y int) [3]float64 {
		c := src.NRGBA64At(x, y)
		return [3]float64{float64(c.R) / 0xffff, float64(c.G) / 0xffff, float64(c.B) / 0xffff}
	}
	for _, tc := range []struct {
		name string
		tf   Transfer
		want func() (*Image, error)
	}{
		{"sRGB", SRGB, func() (*Image, error) { return FromSRGB(src, DisplayP3) }},
		{"PQ", PQ, func() (*Image, error) { return FromPQ(src, DisplayP3, ReferenceWhite) }},
		{"HLG", HLG, func() (*Image, error) { return FromHLG(src, DisplayP3, ReferenceWhite, 600) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := tc.want()
			if err != nil {
				t.Fatal(err)
			}
			got, err := FromFunc(r, DisplayP3, tc.tf, ReferenceWhite, 600, rgb)
			if err != nil {
				t.Fatal(err)
			}
			if got.Rect != want.Rect || got.Primaries != want.Primaries || len(got.Pix) != len(want.Pix) {
				t.Fatalf("got %v %v of %d samples, want %v %v of %d", got.Rect, got.Primaries, len(got.Pix), want.Rect, want.Primaries, len(want.Pix))
			}
			for i, w := range want.Pix {
				// FromSRGB interpolates in a table, within 3e-8.
				if v := got.Pix[i]; !near(float64(v), float64(w), 1e-6*math.Abs(float64(w))+1e-7) {
					t.Fatalf("sample %d: %g, want %g", i, v, w)
				}
			}
		})
	}

	t.Run("out of range", func(t *testing.T) {
		in := [3]float64{-0.5, 2, 0.25}
		r := image.Rect(0, 0, 1, 1)
		at := func(x, y int) [3]float64 { return in }
		lin, err := FromFunc(r, BT709, Linear, ReferenceWhite, 1000, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := lin.Pix; got[0] != -0.5 || got[1] != 2 || got[2] != 0.25 {
			t.Errorf("linear: %v, want %v", got, in)
		}
		s, err := FromFunc(r, BT709, SRGB, ReferenceWhite, 1000, at)
		if err != nil {
			t.Fatal(err)
		}
		for c, v := range in {
			if w := float32(SRGBToLinear(v)); s.Pix[c] != w {
				t.Errorf("sRGB channel %d: %g, want %g", c, s.Pix[c], w)
			}
		}
	})

	t.Run("errors", func(t *testing.T) {
		at := func(x, y int) [3]float64 { return [3]float64{} }
		r := image.Rect(0, 0, 1, 1)
		for _, tc := range []struct {
			name        string
			r           image.Rectangle
			p           Primaries
			tf          Transfer
			white, peak float64
		}{
			{"empty", image.Rectangle{}, BT709, Linear, 100, 1000},
			{"primaries", r, 0, Linear, 100, 1000},
			{"transfer", r, BT709, 0, 100, 1000},
			{"transfer past HLG", r, BT709, HLG + 1, 100, 1000},
			{"white", r, BT709, Linear, 0, 1000},
			{"peak", r, BT709, Linear, 100, math.NaN()},
		} {
			if _, err := FromFunc(tc.r, tc.p, tc.tf, tc.white, tc.peak, at); err == nil {
				t.Errorf("%s: no error", tc.name)
			}
		}
	})
}
