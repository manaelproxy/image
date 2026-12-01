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

package gainmap

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// reference is the Display formula of Ultra HDR v1.1, "Use the gain map to
// create the adapted HDR rendition", written out for one sample in
// float64, step by step as the specification lists it.
func reference(sdr, encodedRecovery float64, md *Metadata, c int, maxDisplayBoost float64) float64 {
	recovery := encodedRecovery / 255.0
	logRecovery := math.Pow(recovery, 1.0/md.Gamma[c])
	unclamped := (math.Log2(maxDisplayBoost) - md.HDRCapacityMin) / (md.HDRCapacityMax - md.HDRCapacityMin)
	weight := math.Min(math.Max(unclamped, 0), 1)
	if md.BaseRenditionIsHDR {
		weight = 1 - weight
	}
	logBoost := md.GainMapMin[c]*(1.0-logRecovery) + md.GainMapMax[c]*logRecovery
	return (sdr+md.OffsetSDR[c])*math.Exp2(logBoost*weight) - md.OffsetHDR[c]
}

// baseImage returns the linear version of a corpus image.
func baseImage(t testing.TB, m image.Image, p hdrcolor.Primaries) *hdrcolor.Image {
	t.Helper()
	b, err := hdrcolor.FromSRGB(m, p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// grayMap returns a gain map of the same size as b whose values vary over
// the whole range.
func grayMap(b image.Rectangle) *image.Gray {
	g := image.NewGray(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g.SetGray(x, y, color.Gray{uint8((7*x + 3*y*y) % 256)})
		}
	}
	return g
}

// TestApplyFormula checks Apply against the formula, for gain maps of the
// size of the base image, which are sampled at their own pixels.
func TestApplyFormula(t *testing.T) {
	perChannel := Uniform(2.5)
	perChannel.GainMapMin = [3]float64{-1, -0.5, 0}
	perChannel.GainMapMax = [3]float64{3, 2.5, 1.5}
	perChannel.Gamma = [3]float64{1, 2.2, 0.5}
	perChannel.OffsetSDR = [3]float64{0, 1.0 / 64, 0.1}
	perChannel.OffsetHDR = [3]float64{1.0 / 32, 0, 0.05}
	perChannel.HDRCapacityMin, perChannel.HDRCapacityMax = 0.5, 3
	hdrBase := specExample()
	hdrBase.BaseRenditionIsHDR = true
	gamma := Uniform(3)
	gamma.Gamma = [3]float64{2.2, 2.2, 2.2}

	metadata := map[string]Metadata{
		"spec example": specExample(),
		"gamma":        gamma,
		"per-channel":  perChannel,
		"HDR base":     hdrBase,
	}
	boosts := []float64{1, 1.5, 2, 4, 8, 26.15, math.Inf(1)}
	for _, cs := range imagetest.Corpus() {
		if cs.Image.Bounds().Dx()*cs.Image.Bounds().Dy() > 128*128 {
			continue
		}
		base := baseImage(t, cs.Image, hdrcolor.DisplayP3)
		b := cs.Image.Bounds()
		single := grayMap(b)
		multi := image.NewNRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				multi.SetNRGBA(x, y, color.NRGBA{uint8(5 * x), uint8(255 - 3*y), uint8(x * y), 255})
			}
		}
		for mdName, md := range metadata {
			for _, gm := range []image.Image{single, multi} {
				for _, boost := range boosts {
					name := cs.Name + "/" + mdName
					got, err := Apply(base, gm, &md, boost)
					if err != nil {
						t.Fatalf("%s: Apply: %v", name, err)
					}
					if got.Rect != base.Rect || got.Primaries != hdrcolor.DisplayP3 {
						t.Fatalf("%s: bounds %v, primaries %v", name, got.Rect, got.Primaries)
					}
					for y := b.Min.Y; y < b.Max.Y; y++ {
						for x := b.Min.X; x < b.Max.X; x++ {
							i := got.PixOffset(x, y)
							for c := range 3 {
								var enc float64
								if g, ok := gm.(*image.Gray); ok {
									enc = float64(g.GrayAt(x, y).Y)
								} else {
									nc := gm.(*image.NRGBA).NRGBAAt(x, y)
									enc = float64([3]uint8{nc.R, nc.G, nc.B}[c])
								}
								want := reference(float64(base.Pix[i+c]), enc, &md, c, boost)
								if v := float64(got.Pix[i+c]); !near(v, want, 1e-6*math.Abs(want)+1e-7) {
									t.Fatalf("%s, boost %g, %T: sample %d at (%d, %d) = %.9g, want %.9g",
										name, boost, gm, c, x, y, v, want)
								}
							}
						}
					}
				}
			}
		}
	}
}

// TestApplySpecNote checks the example in the note of "Use the gain map to
// create the adapted HDR rendition": with a max content boost of 4.0, a min
// content boost of 0.5 and a max display boost of 2.0, the maximum
// attenuation is 0.7071, and 0.5 at a max display boost of 4.0 or more.
func TestApplySpecNote(t *testing.T) {
	md := Uniform(2) // log2 4.0
	for c := range 3 {
		md.GainMapMin[c] = -1 // log2 0.5
		md.OffsetSDR[c], md.OffsetHDR[c] = 0, 0
	}
	// The tip of "HDR Gain map metadata": HDRCapacityMax = GainMapMax and
	// HDRCapacityMin = max(GainMapMin, 0).
	md.HDRCapacityMin, md.HDRCapacityMax = 0, 2
	base := hdrcolor.NewImage(image.Rect(0, 0, 1, 1), hdrcolor.BT709)
	base.SetRGB(0, 0, 0.5, 0.5, 0.5)
	darkest := image.NewGray(image.Rect(0, 0, 1, 1)) // recovery 0: min content boost
	for _, tt := range []struct{ boost, attenuation float64 }{
		{2, 0.7071},
		{4, 0.5},
		{8, 0.5},
		{1, 1},
	} {
		got, err := Apply(base, darkest, &md, tt.boost)
		if err != nil {
			t.Fatal(err)
		}
		if r, _, _ := got.RGB(0, 0); !near(float64(r)/0.5, tt.attenuation, 5e-5) {
			t.Errorf("max display boost %g: attenuation %g, want %g", tt.boost, float64(r)/0.5, tt.attenuation)
		}
	}
}

// TestApplyWeightZero checks that a weight of 0, a display boost at or below
// HDRCapacityMin, leaves the base image as it is but for the offsets.
func TestApplyWeightZero(t *testing.T) {
	md := specExample()
	md.HDRCapacityMin = 1
	md.OffsetHDR = [3]float64{0.25, 0.25, 0.25}
	cs := imagetest.Corpus()[1]
	base := baseImage(t, cs.Image, hdrcolor.BT709)
	got, err := Apply(base, grayMap(cs.Image.Bounds()), &md, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range got.Pix {
		if want := float32(float64(base.Pix[i]) + 1.0/64 - 0.25); v != want {
			t.Fatalf("sample %d = %g, want %g", i, v, want)
		}
	}
}

func TestTaps(t *testing.T) {
	// The same size: every pixel samples its own.
	for x, tp := range taps(17, 17) {
		if tp.i0 != x || tp.f != 0 {
			t.Fatalf("taps(17, 17)[%d] = %+v", x, tp)
		}
	}
	// A quarter: u = (x + 0.5)/4 - 0.5.
	want := []tap{{0, 1, 0}, {0, 1, 0}, {0, 1, 0.125}, {0, 1, 0.375}, {0, 1, 0.625}, {0, 1, 0.875}, {1, 2, 0.125}}
	got := taps(12, 3)
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("taps(12, 3)[%d] = %+v, want %+v", i, got[i], w)
		}
	}
	if last := got[11]; last != (tap{2, 2, 0}) {
		t.Fatalf("taps(12, 3)[11] = %+v", last)
	}
	// One gain map pixel covers the whole axis.
	for _, tp := range taps(9, 1) {
		if tp != (tap{0, 0, 0}) {
			t.Fatalf("taps(9, 1) = %+v", tp)
		}
	}
}

// TestApplyResampled checks bilinear sampling through the output: with a
// gamma of 1, no offsets and a base of 1.0, log2 of the result is
// GainMapMax times the interpolated recovery value.
func TestApplyResampled(t *testing.T) {
	md := Uniform(4)
	md.OffsetSDR, md.OffsetHDR = [3]float64{}, [3]float64{}
	base := hdrcolor.NewImage(image.Rect(0, 0, 8, 6), hdrcolor.BT709)
	for i := range base.Pix {
		base.Pix[i] = 1
	}
	gm := image.NewGray(image.Rect(10, 20, 14, 23)) // 4x3, bounds not at the origin
	for y := range 3 {
		for x := range 4 {
			gm.SetGray(10+x, 20+y, color.Gray{uint8(10*x + 80*y)})
		}
	}
	got, err := Apply(base, gm, &md, math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	xt, yt := taps(8, 4), taps(6, 3)
	for y := range 6 {
		for x := range 8 {
			at := func(i, j int) float64 { return float64(gm.GrayAt(10+i, 20+j).Y) / 255 }
			tx, ty := xt[x], yt[y]
			r := (1-ty.f)*((1-tx.f)*at(tx.i0, ty.i0)+tx.f*at(tx.i1, ty.i0)) +
				ty.f*((1-tx.f)*at(tx.i0, ty.i1)+tx.f*at(tx.i1, ty.i1))
			v, _, _ := got.RGB(x, y)
			if rr := math.Log2(float64(v)) / 4; !near(rr, r, 1e-6) {
				t.Errorf("(%d, %d): recovery %g, want %g", x, y, rr, r)
			}
		}
	}
	// The corners take the corner samples, and the centre of a 2x2 block
	// of the base image lies exactly between gain map samples.
	if v, _, _ := got.RGB(0, 0); !near(float64(v), 1, 1e-6) {
		t.Errorf("corner = %g", v)
	}
	if v, _, _ := got.RGB(7, 5); !near(math.Log2(float64(v))/4, (30+160)/255.0, 1e-6) {
		t.Errorf("opposite corner = %g", v)
	}
}

// TestApplyInputs checks that the kinds of gain map image give the same
// result for the same values.
func TestApplyInputs(t *testing.T) {
	b := image.Rect(0, 0, 9, 7)
	base := baseImage(t, imagetest.Corpus()[1].Image.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(b), hdrcolor.BT709)
	md := specExample()
	g8 := grayMap(b)
	g16 := image.NewGray16(b)
	ycc := image.NewYCbCr(b, image.YCbCrSubsampleRatio420)
	nrgba := image.NewNRGBA(b)
	rgba := image.NewRGBA(b)
	for y := range 7 {
		for x := range 9 {
			v := g8.GrayAt(x, y).Y
			g16.SetGray16(x, y, color.Gray16{uint16(v) * 257})
			ycc.Y[ycc.YOffset(x, y)] = v
			nrgba.SetNRGBA(x, y, color.NRGBA{v, v, v, 255})
			rgba.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	for i := range ycc.Cb {
		ycc.Cb[i], ycc.Cr[i] = 128, 128
	}
	want, err := Apply(base, g8, &md, 8)
	if err != nil {
		t.Fatal(err)
	}
	for _, gm := range []image.Image{g16, ycc, nrgba, rgba} {
		got, err := Apply(base, gm, &md, 8)
		if err != nil {
			t.Fatalf("%T: %v", gm, err)
		}
		for i := range want.Pix {
			if !near(float64(got.Pix[i]), float64(want.Pix[i]), 1e-6*math.Abs(float64(want.Pix[i]))) {
				t.Fatalf("%T: sample %d = %g, want %g", gm, i, got.Pix[i], want.Pix[i])
			}
		}
	}
}

func TestCheckDimensions(t *testing.T) {
	ok := [][4]int{
		{1920, 1080, 1920, 1080},
		{1920, 1080, 480, 270}, // the tip of "Gain map generation"
		{17, 13, 5, 4},         // a quarter, rounded up
		{17, 13, 4, 3},         // a quarter, rounded down
		{1, 37, 1, 10},
		{100, 100, 1, 1},
		{4000, 3000, 1000, 749},
	}
	for _, d := range ok {
		if err := CheckDimensions(d[0], d[1], d[2], d[3]); err != nil {
			t.Errorf("%v: %v", d, err)
		}
	}
	var fe FormatError
	for _, d := range [][4]int{{100, 100, 100, 50}, {1920, 1080, 480, 480}, {64, 48, 16, 4}, {4000, 3000, 1000, 747}} {
		if err := CheckDimensions(d[0], d[1], d[2], d[3]); !errors.As(err, &fe) {
			t.Errorf("%v: %v, want a FormatError", d, err)
		}
	}
	var ue UnsupportedError
	for _, d := range [][4]int{{100, 100, 101, 101}, {100, 100, 100, 101}, {10, 10, 20, 20}} {
		if err := CheckDimensions(d[0], d[1], d[2], d[3]); !errors.As(err, &ue) {
			t.Errorf("%v: %v, want an UnsupportedError", d, err)
		}
	}
}

func TestApplyErrors(t *testing.T) {
	md := Uniform(2)
	base := hdrcolor.NewImage(image.Rect(0, 0, 4, 4), hdrcolor.BT709)
	gm := image.NewGray(image.Rect(0, 0, 4, 4))
	var fe FormatError
	var ue UnsupportedError

	if _, err := Apply(base, gm, nil, 2); err == nil {
		t.Error("nil metadata: no error")
	}
	bad := md
	bad.Gamma[1] = 0
	if _, err := Apply(base, gm, &bad, 2); !errors.As(err, &fe) {
		t.Errorf("invalid metadata: %v", err)
	}
	if _, err := Apply(base, gm, &md, 0.5); err == nil {
		t.Error("boost below 1: no error")
	}
	if _, err := Apply(base, nil, &md, 2); !errors.As(err, &fe) {
		t.Errorf("nil gain map: %v", err)
	}
	if _, err := Apply(base, image.NewGray(image.Rect(0, 0, 0, 4)), &md, 2); !errors.As(err, &fe) {
		t.Errorf("empty gain map: %v", err)
	}
	if _, err := Apply(base, image.NewGray(image.Rect(0, 0, 4, 1)), &md, 2); !errors.As(err, &fe) {
		t.Errorf("wrong aspect ratio: %v", err)
	}
	if _, err := Apply(base, image.NewGray(image.Rect(0, 0, 8, 8)), &md, 2); !errors.As(err, &ue) {
		t.Errorf("larger gain map: %v", err)
	}
	for name, b := range map[string]*hdrcolor.Image{
		"nil base":          nil,
		"empty base":        hdrcolor.NewImage(image.Rect(0, 0, 0, 0), hdrcolor.BT709),
		"unknown primaries": {Pix: make([]float32, 48), Stride: 12, Rect: image.Rect(0, 0, 4, 4)},
		"short Pix":         {Pix: make([]float32, 47), Stride: 12, Rect: image.Rect(0, 0, 4, 4), Primaries: hdrcolor.BT709},
		"short stride":      {Pix: make([]float32, 48), Stride: 11, Rect: image.Rect(0, 0, 4, 4), Primaries: hdrcolor.BT709},
	} {
		if _, err := Apply(b, gm, &md, 2); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	// A valid GainMapMax so large that the gain overflows a float32.
	huge := Uniform(1000)
	full := image.NewGray(image.Rect(0, 0, 4, 4))
	for i := range full.Pix {
		full.Pix[i] = 255
	}
	base.SetRGB(1, 1, 0.5, 0.5, 0.5)
	if _, err := Apply(base, full, &huge, math.Inf(1)); !errors.As(err, &ue) {
		t.Errorf("overflow: %v, want an UnsupportedError", err)
	}
	nan := hdrcolor.NewImage(image.Rect(0, 0, 4, 4), hdrcolor.BT709)
	nan.SetRGB(2, 3, 0, float32(math.NaN()), 0)
	if _, err := Apply(nan, gm, &md, 2); err == nil || errors.As(err, &ue) {
		t.Errorf("NaN base sample: %v, want an error about the base", err)
	}
}

func BenchmarkApply(b *testing.B) {
	cs := imagetest.Corpus()[0] // the photograph
	base := baseImage(b, cs.Image, hdrcolor.DisplayP3)
	r := cs.Image.Bounds()
	md := specExample()
	for _, bc := range []struct {
		name string
		gm   image.Image
	}{
		{"full-size", grayMap(r)},
		{"quarter", grayMap(image.Rect(0, 0, (r.Dx()+3)/4, (r.Dy()+3)/4))},
		{"quarter-rgb", image.NewNRGBA(image.Rect(0, 0, (r.Dx()+3)/4, (r.Dy()+3)/4))},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Apply(base, bc.gm, &md, 8); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// hugeImages returns images too large for the recovery values of 4 bytes
// per sample that Apply allocates where an int has the size it has here.
// An image.Rectangle is an image.Image without pixels, so none is
// allocated. The second exists only where an int is 32 bits, where it is a
// size that image/jpeg decodes: 1.2 GB as a colour image.
func hugeImages() []image.Image {
	m := []image.Image{image.Rect(0, 0, 1<<30, 1<<30)}
	if math.MaxInt == math.MaxInt32 {
		m = append(m, image.Rect(0, 0, 20000, 20000))
	}
	return m
}

// TestHugeImage checks that newRecovery returns an UnsupportedError of
// this package, rather than panic or return the error of hdrcolor, for a
// gain map too large for an int to count the bytes of its recovery
// values.
func TestHugeImage(t *testing.T) {
	for _, m := range hugeImages() {
		t.Run(m.Bounds().String(), func(t *testing.T) {
			var ue UnsupportedError
			if _, err := newRecovery(m); !errors.As(err, &ue) {
				t.Errorf("newRecovery: got %v, want an UnsupportedError", err)
			}
		})
	}
}
