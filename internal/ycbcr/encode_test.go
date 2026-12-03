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

package ycbcr

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

var formats = func() []Format {
	var fs []Format
	for _, mc := range []uint8{BT709, BT470BG, BT601, BT2020NCL} {
		fs = append(fs, Format{mc, true}, Format{mc, false})
	}
	return fs
}()

// reference evaluates equations 45 to 47 and 30 to 32 or 36 to 38 of
// H.273, Section 8.3, in floating point for straight colour values from
// 0 to 1, for chroma averaged over the pixels given, with BitDepthY and
// BitDepthC bitDepth. It returns the unrounded Y of the first pixel, and
// Cb and Cr.
func reference(f Format, px [][3]float64, bitDepth int) (y, cb, cr float64) {
	kr, kb, _ := coefficients(f.MatrixCoefficients)
	KR, KB := float64(kr)/kDen, float64(kb)/kDen
	var pb, pr float64
	for i, p := range px {
		ey := KR*p[0] + (1-KR-KB)*p[1] + KB*p[2]
		if i == 0 {
			y = ey
		}
		pb += 0.5 * (p[2] - ey) / (1 - KB)
		pr += 0.5 * (p[0] - ey) / (1 - KR)
	}
	pb /= float64(len(px))
	pr /= float64(len(px))
	if f.FullRange {
		m, half := math.Exp2(float64(bitDepth))-1, math.Exp2(float64(bitDepth-1))
		return m * y, m*pb + half, m*pr + half
	}
	s := math.Exp2(float64(bitDepth - 8))
	return s * (219*y + 16), s * (224*pb + 128), s * (224*pr + 128)
}

// matches reports whether the sample got of bitDepth bits is
// Clip1(Round(want)), allowing either neighbour when want is so near a
// half that floating point cannot decide it.
func matches(got uint16, want float64, bitDepth int) bool {
	r := math.Min(math.Floor(want+0.5), math.Exp2(float64(bitDepth))-1)
	if float64(got) == r {
		return true
	}
	return math.Abs(want-math.Floor(want)-0.5) < 1e-6 && math.Abs(float64(got)-want) <= 0.5+1e-6
}

func straightAt(m image.Image, x, y int) [3]float64 {
	c := color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64)
	if n, ok := m.(*image.NRGBA); ok {
		c8 := n.NRGBAAt(x, y)
		return [3]float64{float64(c8.R) / 255, float64(c8.G) / 255, float64(c8.B) / 255}
	}
	return [3]float64{float64(c.R) / 0xffff, float64(c.G) / 0xffff, float64(c.B) / 0xffff}
}

// TestFromImageCorpus checks every sample that FromImage produces for
// the corpus against the equations of H.273, in every format, and the
// alpha plane against the image's alpha.
func TestFromImageCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if testing.Short() && c.Kind == imagetest.Photo {
			continue
		}
		for _, f := range formats {
			t.Run(fmt.Sprintf("%s/mc%d-full%t", c.Name, f.MatrixCoefficients, f.FullRange), func(t *testing.T) {
				m := c.Image
				got, alpha, err := FromImage(m, f)
				if err != nil {
					t.Fatal(err)
				}
				// An image returned as it is holds its samples already;
				// TestFromImagePassThrough checks which are.
				if got != m {
					checkSamples(t, m, f, got)
				}
				var a *Planes
				if alpha != nil {
					a = widen(alpha)
				}
				checkAlpha(t, m, a, 8)
			})
		}
	}
}

// TestToPlanesCorpus checks every sample that ToPlanes produces for the
// corpus and for its 16-bit versions, at 8 and 10 bits in every format,
// against the equations of H.273, and the alpha plane against the
// image's alpha. At 8 bits the samples must be those of FromImage, but
// for an image that FromImage returns as it is.
func TestToPlanesCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if testing.Short() && c.Kind == imagetest.Photo {
			continue
		}
		for _, deep := range []bool{false, true} {
			m := c.Image
			if deep {
				m = imagetest.Deep(m)
			}
			for _, f := range formats {
				for _, depth := range []int{8, 10} {
					t.Run(fmt.Sprintf("%s/deep%t/mc%d-full%t/%d-bit", c.Name, deep, f.MatrixCoefficients, f.FullRange, depth), func(t *testing.T) {
						p, alpha, err := ToPlanes(m, f, depth)
						if err != nil {
							t.Fatal(err)
						}
						if p.BitDepth != depth {
							t.Fatalf("%d-bit planes, want %d", p.BitDepth, depth)
						}
						checkPlanes(t, m, f, p)
						checkAlpha(t, m, alpha, depth)
						if depth != 8 {
							return
						}
						want, _, err := FromImage(m, f)
						if err != nil {
							t.Fatal(err)
						}
						// An image that FromImage returns as it is holds
						// samples that image/color made.
						if want == m {
							return
						}
						if w := widen(want); !samePlanes(p, w) {
							t.Error("8-bit samples differ from those of FromImage")
						}
					})
				}
			}
		}
	}
}

// widen returns the samples of an *image.YCbCr with 4:2:0 subsampling or
// an *image.Gray as 8-bit planes.
func widen(m image.Image) *Planes {
	w16 := func(s []uint8) []uint16 {
		d := make([]uint16, len(s))
		for i, v := range s {
			d[i] = uint16(v)
		}
		return d
	}
	b := m.Bounds()
	p := &Planes{Width: b.Dx(), Height: b.Dy(), BitDepth: 8, SubsamplingX: true, SubsamplingY: true}
	switch m := m.(type) {
	case *image.YCbCr:
		p.Y, p.YStride = w16(m.Y[m.YOffset(b.Min.X, b.Min.Y):]), m.YStride
		p.Cb, p.Cr, p.CStride = w16(m.Cb[m.COffset(b.Min.X, b.Min.Y):]), w16(m.Cr[m.COffset(b.Min.X, b.Min.Y):]), m.CStride
	case *image.Gray:
		p.Monochrome, p.Y, p.YStride = true, w16(m.Pix[m.PixOffset(b.Min.X, b.Min.Y):]), m.Stride
	default:
		panic(fmt.Sprintf("widen of %T", m))
	}
	return p
}

// samePlanes reports whether a and b, whose strides may differ, hold the
// same samples.
func samePlanes(a, b *Planes) bool {
	if a.Width != b.Width || a.Height != b.Height || a.Monochrome != b.Monochrome {
		return false
	}
	same := func(p, q []uint16, ps, qs, w, h int) bool {
		for y := range h {
			if !slices.Equal(p[y*ps:y*ps+w], q[y*qs:y*qs+w]) {
				return false
			}
		}
		return true
	}
	if !same(a.Y, b.Y, a.YStride, b.YStride, a.Width, a.Height) {
		return false
	}
	cw, ch := (a.Width+1)/2, (a.Height+1)/2
	return a.Monochrome || same(a.Cb, b.Cb, a.CStride, b.CStride, cw, ch) && same(a.Cr, b.Cr, a.CStride, b.CStride, cw, ch)
}

// checkSamples checks the samples of an image that FromImage returns as
// checkPlanes checks planes.
func checkSamples(t *testing.T, m image.Image, f Format, got image.Image) {
	t.Helper()
	switch got.(type) {
	case *image.Gray, *image.YCbCr:
	default:
		t.Fatalf("%T, want *image.Gray or *image.YCbCr", got)
	}
	if yc, ok := got.(*image.YCbCr); ok && yc.SubsampleRatio != image.YCbCrSubsampleRatio420 {
		t.Fatalf("%v, want 4:2:0", yc.SubsampleRatio)
	}
	checkPlanes(t, m, f, widen(got))
}

// checkPlanes checks that p holds the samples of m in format f at its
// bit depth: a monochrome plane of luma exactly for an image of a
// greyscale colour model, and otherwise 4:2:0 planes, every sample of
// which is that of the equations of H.273.
func checkPlanes(t *testing.T, m image.Image, f Format, p *Planes) {
	t.Helper()
	b := m.Bounds()
	if p.Width != b.Dx() || p.Height != b.Dy() || !p.SubsamplingX || !p.SubsamplingY {
		t.Fatalf("planes of %dx%d, subsampled %v, %v; want 4:2:0 or monochrome of %v", p.Width, p.Height, p.SubsamplingX, p.SubsamplingY, b)
	}
	if model := m.ColorModel(); p.Monochrome != (model == color.GrayModel || model == color.Gray16Model) {
		t.Fatalf("monochrome %v for colour model %v", p.Monochrome, model)
	}
	depth := p.BitDepth
	errs := 0
	for y := 0; y < b.Dy(); y += 2 {
		for x := 0; x < b.Dx(); x += 2 {
			var px [][3]float64
			var at []image.Point
			for _, d := range []image.Point{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
				if x+d.X < b.Dx() && y+d.Y < b.Dy() {
					px = append(px, straightAt(m, b.Min.X+x+d.X, b.Min.Y+y+d.Y))
					at = append(at, image.Pt(x+d.X, y+d.Y))
				}
			}
			for i, q := range at {
				wy, _, _ := reference(f, px[i:i+1], depth)
				if gy := p.Y[q.Y*p.YStride+q.X]; !matches(gy, wy, depth) && errs < 5 {
					errs++
					t.Errorf("Y at %v = %d, want %.4f", q, gy, wy)
				}
			}
			if p.Monochrome {
				continue
			}
			_, wcb, wcr := reference(f, px, depth)
			ci := y/2*p.CStride + x/2
			if !matches(p.Cb[ci], wcb, depth) || !matches(p.Cr[ci], wcr, depth) {
				if errs < 5 {
					errs++
					t.Errorf("Cb, Cr at (%d, %d) = %d, %d, want %.4f, %.4f", x, y, p.Cb[ci], p.Cr[ci], wcb, wcr)
				}
			}
		}
	}
}

// checkAlpha checks that alpha is nil for an opaque image m and
// otherwise a monochrome plane of bitDepth bits holding m's alpha
// rounded to bitDepth bits.
func checkAlpha(t *testing.T, m image.Image, alpha *Planes, bitDepth int) {
	t.Helper()
	b := m.Bounds()
	maxV := uint32(1)<<bitDepth - 1
	translucent := false
	for y := range b.Dy() {
		for x := range b.Dx() {
			_, _, _, a := m.At(b.Min.X+x, b.Min.Y+y).RGBA()
			translucent = translucent || (a*maxV+0x7fff)/0xffff != maxV
		}
	}
	if translucent != (alpha != nil) {
		t.Fatalf("alpha plane present %t for an image whose alpha is not all %d %t", alpha != nil, maxV, translucent)
	}
	if alpha == nil {
		return
	}
	if !alpha.Monochrome || alpha.BitDepth != bitDepth || alpha.Width != b.Dx() || alpha.Height != b.Dy() {
		t.Fatalf("alpha plane monochrome %v, %d bits, %dx%d", alpha.Monochrome, alpha.BitDepth, alpha.Width, alpha.Height)
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			_, _, _, a := m.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if want, got := (a*maxV+0x7fff)/0xffff, alpha.Y[y*alpha.YStride+x]; uint32(got) != want {
				t.Fatalf("alpha at (%d, %d) = %d, want %d", x, y, got, want)
			}
		}
	}
}

// TestFromImageValues checks samples worked out by hand from H.273.
func TestFromImageValues(t *testing.T) {
	for _, tc := range []struct {
		name      string
		f         Format
		c         color.NRGBA
		y, cb, cr uint8
	}{
		{"white full", Format{BT601, true}, color.NRGBA{255, 255, 255, 255}, 255, 128, 128},
		{"black full", Format{BT709, true}, color.NRGBA{0, 0, 0, 255}, 0, 128, 128},
		{"white limited", Format{BT2020NCL, false}, color.NRGBA{255, 255, 255, 255}, 235, 128, 128},
		{"black limited", Format{BT601, false}, color.NRGBA{0, 0, 0, 255}, 16, 128, 128},
		// Y = Round(255 × 0.299) = 76; E′PR = 0.5, and Cr = 255.5
		// rounds to 256, which Clip1C clips.
		{"red BT.601 full", Format{BT601, true}, color.NRGBA{255, 0, 0, 255}, 76, 85, 255},
		// Y = Round(219 × 0.299 + 16) = 81, Cr = 224 × 0.5 + 128 = 240,
		// Cb = Round(224 × 0.5 × −0.299 / 0.886 + 128) = 90.
		{"red BT.601 limited", Format{BT601, false}, color.NRGBA{255, 0, 0, 255}, 81, 90, 240},
		// Y = Round(255 × 0.0722) = 18.
		{"blue BT.709 full", Format{BT709, true}, color.NRGBA{0, 0, 255, 255}, 18, 255, 116},
		// Y = Round(219 × 0.678 + 16) = 164, Cb = Round(224 × 0.5 ×
		// −0.678 / 0.9407 + 128) = 47, Cr = Round(224 × 0.5 × −0.678 /
		// 0.7373 + 128) = 25.
		{"green BT.2020 limited", Format{BT2020NCL, false}, color.NRGBA{0, 255, 0, 255}, 164, 47, 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := image.NewNRGBA(image.Rect(0, 0, 2, 2))
			for i := range 4 {
				m.Set(i%2, i/2, tc.c)
			}
			got, alpha, err := FromImage(m, tc.f)
			if err != nil {
				t.Fatal(err)
			}
			yc := got.(*image.YCbCr)
			if yc.Y[0] != tc.y || yc.Cb[0] != tc.cb || yc.Cr[0] != tc.cr || alpha != nil {
				t.Errorf("Y, Cb, Cr = %d, %d, %d, alpha %v; want %d, %d, %d, none", yc.Y[0], yc.Cb[0], yc.Cr[0], alpha, tc.y, tc.cb, tc.cr)
			}
		})
	}
}

// TestFromImageJFIF checks that image/color's Y′CbCr, which FromImage
// passes through as BT.601 full range, agrees with the conversion of
// the same colours to that format within the rounding of image/color's
// fixed-point arithmetic.
func TestFromImageJFIF(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 37 % 251)
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	got, _, err := FromImage(m, Format{BT601, true})
	if err != nil {
		t.Fatal(err)
	}
	yc := got.(*image.YCbCr)
	for y := range 64 {
		for x := range 64 {
			c := m.NRGBAAt(x, y)
			wy, _, _ := color.RGBToYCbCr(c.R, c.G, c.B)
			if d := int(yc.Y[yc.YOffset(x, y)]) - int(wy); d < -1 || d > 1 {
				t.Fatalf("Y at (%d, %d) = %d, image/color %d", x, y, yc.Y[yc.YOffset(x, y)], wy)
			}
		}
	}
}

// TestFromImagePassThrough checks which images FromImage returns as they
// are.
func TestFromImagePassThrough(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 5, 3), image.YCbCrSubsampleRatio420)
	for i := range ycc.Y {
		ycc.Y[i] = uint8(i * 11)
	}
	for _, f := range []Format{{BT601, true}, {BT470BG, true}} {
		if got, a, err := FromImage(ycc, f); err != nil || got != ycc || a != nil {
			t.Errorf("4:2:0 in %+v: %p %v %v, want the image itself", f, got, a, err)
		}
	}
	for name, m := range map[string]image.Image{
		"BT.709":      ycc,
		"odd origin":  ycc.SubImage(image.Rect(1, 0, 5, 3)),
		"4:4:4":       image.NewYCbCr(image.Rect(0, 0, 5, 3), image.YCbCrSubsampleRatio444),
		"limited 601": ycc,
	} {
		f := Format{BT601, true}
		switch name {
		case "BT.709":
			f.MatrixCoefficients = BT709
		case "limited 601":
			f.FullRange = false
		}
		got, _, err := FromImage(m, f)
		if err != nil {
			t.Fatal(err)
		}
		if got == m {
			t.Errorf("%s: returned as it is", name)
		}
		checkSamples(t, m, f, got)
	}

	nycca := image.NewNYCbCrA(image.Rect(2, 4, 7, 7), image.YCbCrSubsampleRatio420)
	for i := range nycca.A {
		nycca.A[i] = 255
	}
	if got, a, err := FromImage(nycca, Format{BT601, true}); err != nil || got != &nycca.YCbCr || a != nil {
		t.Errorf("opaque NYCbCrA: %p %v %v, want its YCbCr and no alpha", got, a, err)
	}
	nycca.A[nycca.AOffset(6, 6)] = 7
	got, a, err := FromImage(nycca, Format{BT601, true})
	if err != nil || got != &nycca.YCbCr || a == nil || a.Bounds() != nycca.Rect || a.GrayAt(6, 6).Y != 7 || a.GrayAt(2, 4).Y != 255 {
		t.Errorf("translucent NYCbCrA: %p %v %v, want its YCbCr and its alpha", got, a, err)
	}

	gray := image.NewGray(image.Rect(0, 0, 3, 1))
	gray.Pix = []uint8{0, 128, 255}
	if got, a, err := FromImage(gray, Format{BT709, true}); err != nil || got != gray || a != nil {
		t.Errorf("full-range Gray: %p %v %v, want the image itself", got, a, err)
	}
	g16 := image.NewGray16(image.Rect(0, 0, 3, 1))
	for i, v := range []uint16{0, 0x8000, 0xffff} {
		g16.SetGray16(i, 0, color.Gray16{Y: v})
	}
	for _, tc := range []struct {
		m    image.Image
		f    Format
		want []uint8
	}{
		{gray, Format{BT709, false}, []uint8{16, 126, 235}},
		{g16, Format{BT709, true}, []uint8{0, 128, 255}},
		{g16, Format{BT2020NCL, false}, []uint8{16, 126, 235}},
	} {
		got, a, err := FromImage(tc.m, tc.f)
		if err != nil {
			t.Fatal(err)
		}
		if g, ok := got.(*image.Gray); !ok || a != nil || string(g.Pix) != string(tc.want) {
			t.Errorf("%T in %+v: %v, want *image.Gray %v", tc.m, tc.f, got, tc.want)
		}
	}
}

// TestFromImageAlpha checks straight alpha from straight and
// premultiplied images.
func TestFromImageAlpha(t *testing.T) {
	n := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	n.SetNRGBA(0, 0, color.NRGBA{200, 100, 50, 0})
	n.SetNRGBA(1, 0, color.NRGBA{200, 100, 50, 255})
	got, a, err := FromImage(n, Format{BT601, true})
	if err != nil || a == nil || string(a.Pix) != "\x00\xff" {
		t.Fatalf("NRGBA: alpha %v, %v", a, err)
	}
	// The colour of a transparent pixel of a straight image is kept.
	if yc := got.(*image.YCbCr); yc.Y[0] != yc.Y[1] {
		t.Errorf("NRGBA: Y %d and %d, want the same for the same colour", yc.Y[0], yc.Y[1])
	}

	r := image.NewRGBA(image.Rect(0, 0, 2, 1))
	r.SetRGBA(0, 0, color.RGBA{100, 50, 25, 128})
	r.SetRGBA(1, 0, color.RGBA{0, 0, 0, 0})
	got, a, err = FromImage(r, Format{BT601, true})
	if err != nil || a == nil || string(a.Pix) != "\x80\x00" {
		t.Fatalf("RGBA: alpha %v, %v", a, err)
	}
	n64 := image.NewNRGBA64(r.Rect)
	for x := range 2 {
		c := color.NRGBA64Model.Convert(r.At(x, 0)).(color.NRGBA64)
		c.A = 0xffff
		n64.SetNRGBA64(x, 0, c)
	}
	want, _, _ := FromImage(n64, Format{BT601, true})
	if g, w := got.(*image.YCbCr), want.(*image.YCbCr); string(g.Y) != string(w.Y) {
		t.Errorf("RGBA: Y %v, want %v, that of the colour divided by alpha", g.Y, w.Y)
	}

	if _, a, _ := FromImage(image.NewRGBA(image.Rect(0, 0, 0, 0)), Format{BT601, true}); a != nil {
		t.Errorf("empty RGBA: alpha %v, want none", a)
	}
}

func TestFromImageErrors(t *testing.T) {
	ok := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for _, tc := range []struct {
		name string
		m    image.Image
		f    Format
	}{
		{"nil", nil, Format{BT601, true}},
		{"identity", ok, Format{0, true}},
		{"unspecified", ok, Format{2, true}},
		{"YCgCo", ok, Format{8, true}},
		{"constant luminance", ok, Format{10, true}},
		{"ICtCp", ok, Format{14, true}},
		{"too wide", &image.NRGBA{Rect: image.Rect(0, 0, MaxSize+1, 1)}, Format{BT601, true}},
		{"too high", &image.Gray{Rect: image.Rect(0, 0, 1, MaxSize+1)}, Format{BT601, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := FromImage(tc.m, tc.f)
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Errorf("error %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestToPlanesValues checks 10-bit samples worked out by hand from
// H.273, from 16-bit colour, which ToPlanes rounds once.
func TestToPlanesValues(t *testing.T) {
	for _, tc := range []struct {
		name      string
		f         Format
		c         color.NRGBA64
		y, cb, cr uint16
	}{
		{"white full", Format{BT601, true}, color.NRGBA64{0xffff, 0xffff, 0xffff, 0xffff}, 1023, 512, 512},
		{"black limited", Format{BT709, false}, color.NRGBA64{0, 0, 0, 0xffff}, 64, 512, 512},
		{"white limited", Format{BT2020NCL, false}, color.NRGBA64{0xffff, 0xffff, 0xffff, 0xffff}, 940, 512, 512},
		// Y = Round(1023 × 0.299) = 306; E′PR = 0.5, and Cr = 1023.5
		// rounds to 1024, which Clip1C clips; Cb = Round(1023 × 0.5 ×
		// −0.299 / 0.886 + 512) = 339.
		{"red BT.601 full", Format{BT601, true}, color.NRGBA64{0xffff, 0, 0, 0xffff}, 306, 339, 1023},
		// Y = Round(4 × (219 × 0.299 + 16)) = 326, Cr = 4 × (224 × 0.5 +
		// 128) = 960, Cb = Round(4 × (224 × 0.5 × −0.299 / 0.886 + 128))
		// = 361.
		{"red BT.601 limited", Format{BT601, false}, color.NRGBA64{0xffff, 0, 0, 0xffff}, 326, 361, 960},
		// E′Y = 0x8000 / 0xffff, so Y = Round(1023 × 0.500008) = 512,
		// where a conversion through 8 bits would give Round(255 ×
		// 0.500008) = 128, which scales to 128 × 1023 / 255 = 513.5.
		{"grey half full", Format{BT709, true}, color.NRGBA64{0x8000, 0x8000, 0x8000, 0xffff}, 512, 512, 512},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := image.NewNRGBA64(image.Rect(0, 0, 2, 2))
			for i := range 4 {
				m.SetNRGBA64(i%2, i/2, tc.c)
			}
			p, alpha, err := ToPlanes(m, tc.f, 10)
			if err != nil {
				t.Fatal(err)
			}
			if p.Y[0] != tc.y || p.Cb[0] != tc.cb || p.Cr[0] != tc.cr || alpha != nil {
				t.Errorf("Y, Cb, Cr = %d, %d, %d, alpha %v; want %d, %d, %d, none", p.Y[0], p.Cb[0], p.Cr[0], alpha, tc.y, tc.cb, tc.cr)
			}
		})
	}
}

// TestToPlanesAlpha checks 10-bit alpha from straight and premultiplied
// 16-bit images, and that alpha that rounds to the maximum gives no
// alpha plane.
func TestToPlanesAlpha(t *testing.T) {
	n := image.NewNRGBA64(image.Rect(0, 0, 3, 1))
	n.SetNRGBA64(0, 0, color.NRGBA64{0xc000, 0x4000, 0x2000, 0})
	n.SetNRGBA64(1, 0, color.NRGBA64{0xc000, 0x4000, 0x2000, 0x8000})
	n.SetNRGBA64(2, 0, color.NRGBA64{0xc000, 0x4000, 0x2000, 0xffe0})
	p, a, err := ToPlanes(n, Format{BT601, true}, 10)
	// 0x8000 × 1023 / 0xffff = 511.508 rounds to 512, and 0xffe0 to
	// 1022.52, which rounds to 1023.
	if err != nil || a == nil || !slices.Equal(a.Y, []uint16{0, 512, 1023}) {
		t.Fatalf("NRGBA64: alpha %v, %v", a, err)
	}
	// The colour of a straight image is kept whatever its alpha.
	if p.Y[0] != p.Y[1] || p.Y[1] != p.Y[2] {
		t.Errorf("NRGBA64: Y %v, want the same for the same colour", p.Y)
	}

	r := image.NewRGBA64(image.Rect(0, 0, 2, 1))
	r.SetRGBA64(0, 0, color.RGBA64{0x3000, 0x1000, 0x800, 0x8000})
	r.SetRGBA64(1, 0, color.RGBA64{0x3000, 0x1000, 0x800, 0x8000})
	p, a, err = ToPlanes(r, Format{BT601, true}, 10)
	if err != nil || a == nil || !slices.Equal(a.Y, []uint16{512, 512}) {
		t.Fatalf("RGBA64: alpha %v, %v", a, err)
	}
	s := image.NewNRGBA64(r.Rect)
	for x := range 2 {
		c := color.NRGBA64Model.Convert(r.At(x, 0)).(color.NRGBA64)
		c.A = 0xffff
		s.SetNRGBA64(x, 0, c)
	}
	want, _, _ := ToPlanes(s, Format{BT601, true}, 10)
	if !samePlanes(p, want) {
		t.Errorf("RGBA64: Y %v, want %v, that of the colour divided by alpha", p.Y, want.Y)
	}

	n.SetNRGBA64(0, 0, color.NRGBA64{A: 0xffe0})
	n.SetNRGBA64(1, 0, color.NRGBA64{A: 0xffff})
	if _, a, err := ToPlanes(n, Format{BT601, true}, 10); err != nil || a != nil {
		t.Errorf("NRGBA64 of alpha that rounds to 1023: alpha %v, %v; want none", a, err)
	}
	if _, a, err := ToPlanes(n, Format{BT601, true}, 8); err != nil || a != nil {
		t.Errorf("NRGBA64 of alpha that rounds to 255: alpha %v, %v; want none", a, err)
	}

	g := image.NewGray16(image.Rect(0, 0, 2, 1))
	g.SetGray16(1, 0, color.Gray16{Y: 0xffff})
	p, a, err = ToPlanes(g, Format{BT601, true}, 10)
	if err != nil || a != nil || !p.Monochrome || !slices.Equal(p.Y, []uint16{0, 1023}) {
		t.Errorf("Gray16: %+v, alpha %v, %v; want monochrome 0, 1023 and no alpha", p, a, err)
	}
}

func TestToPlanesErrors(t *testing.T) {
	ok := image.NewNRGBA64(image.Rect(0, 0, 2, 2))
	for _, tc := range []struct {
		name  string
		m     image.Image
		f     Format
		depth int
	}{
		{"nil", nil, Format{BT601, true}, 10},
		{"12-bit", ok, Format{BT601, true}, 12},
		{"16-bit", ok, Format{BT601, true}, 16},
		{"0-bit", ok, Format{BT601, true}, 0},
		{"identity", ok, Format{0, true}, 10},
		{"too wide", &image.NRGBA64{Rect: image.Rect(0, 0, MaxSize+1, 1)}, Format{BT601, true}, 10},
		{"too high", &image.Gray16{Rect: image.Rect(0, 0, 1, MaxSize+1)}, Format{BT601, true}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ToPlanes(tc.m, tc.f, tc.depth)
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Errorf("error %v, want an UnsupportedError", err)
			}
		})
	}
}
