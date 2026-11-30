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
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
)

// targetGain returns the log2 gain that syntheticHDR gives channel c of a
// pixel with linear SDR samples s at (x, y). It brightens the highlights
// by up to 16 times, more in some places than others, and darkens some
// darker colours. The darkening is at most 2^(-1.5·m) for a pixel whose
// least channel is m, which is never below o/(m + o), so the HDR samples
// (s + o)·gain - o are never negative.
func targetGain(s [3]float64, lum [3]float64, x, y, c int, multi bool) float64 {
	yy := lum[0]*s[0] + lum[1]*s[1] + lum[2]*s[2]
	m := min(s[0], s[1], s[2])
	l := yy*yy*(2+1+math.Sin(float64(x)/5+float64(y)/7)) - 1.5*m*(1-yy)
	if multi {
		l += 0.25 * yy * float64(c)
	}
	return l
}

// syntheticHDR returns an HDR rendition of sdr, HDR = (SDR + o)·gain - o
// channel by channel with the gains of targetGain, rounded to float32. For
// a single-channel gain map every channel of a pixel has the same gain,
// so that the luminance has it too and a gain map can reproduce the HDR
// rendition up to its quantisation.
func syntheticHDR(sdr *hdrcolor.Image, o float64, multi bool) *hdrcolor.Image {
	hdr := hdrcolor.NewImage(sdr.Rect, sdr.Primaries)
	lum := sdr.Primaries.Luminance()
	w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
	for y := range h {
		for x := range w {
			i := sdr.PixOffset(sdr.Rect.Min.X+x, sdr.Rect.Min.Y+y)
			s := [3]float64{float64(sdr.Pix[i]), float64(sdr.Pix[i+1]), float64(sdr.Pix[i+2])}
			for c := range 3 {
				g := math.Exp2(targetGain(s, lum, x, y, c, multi))
				hdr.Pix[hdr.PixOffset(hdr.Rect.Min.X+x, hdr.Rect.Min.Y+y)+c] = float32(max((s[c]+o)*g-o, 0))
			}
		}
	}
	return hdr
}

// referenceGenerate is Ultra HDR v1.1, "Gain map generation", written out
// for a gain map of the base image's size, step by step as the
// specification lists it, in float64, with the choices of min and max
// content boost that Generate documents. It returns the encoded recovery
// values, ch per pixel, and the range of each channel.
func referenceGenerate(sdr, hdr *hdrcolor.Image, o *Options) (enc []float64, lo, hi [3]float64) {
	ch := 1
	if o.MultiChannel {
		ch = 3
	}
	lum := sdr.Primaries.Luminance()
	w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
	logGains := make([]float64, 0, w*h*ch)
	for y := range h {
		for x := range w {
			i := 3 * (y*w + x)
			var ysdr, yhdr [3]float64
			for c := range 3 {
				ysdr[c] = float64(sdr.Pix[i+c])
				yhdr[c] = max(float64(hdr.Pix[i+c]), 0)
			}
			if ch == 1 {
				ysdr[0] = lum[0]*ysdr[0] + lum[1]*ysdr[1] + lum[2]*ysdr[2]
				yhdr[0] = lum[0]*yhdr[0] + lum[1]*yhdr[1] + lum[2]*yhdr[2]
			}
			for c := range ch {
				pixelGain := (yhdr[c] + o.OffsetHDR) / (ysdr[c] + o.OffsetSDR)
				logGains = append(logGains, math.Log2(pixelGain))
			}
		}
	}
	for c := range 3 {
		lo[c], hi[c] = 0, 0
	}
	for k, g := range logGains {
		c := k % ch
		lo[c], hi[c] = min(lo[c], g), max(hi[c], g)
	}
	for c := ch; c < 3; c++ {
		lo[c], hi[c] = lo[0], hi[0]
	}
	enc = make([]float64, len(logGains))
	for k, g := range logGains {
		c := k % ch
		mapMinLog2, mapMaxLog2 := lo[c], hi[c]
		logRecovery := (g - mapMinLog2) / (mapMaxLog2 - mapMinLog2)
		clampedRecovery := math.Min(math.Max(logRecovery, 0.0), 1.0)
		recovery := math.Pow(clampedRecovery, o.Gamma)
		enc[k] = recovery*255.0 + 0.5 // floor is taken by the caller
	}
	return enc, lo, hi
}

// mapSample returns channel c of the gain map at (x, y).
func mapSample(gm image.Image, x, y, c int) uint8 {
	switch m := gm.(type) {
	case *image.Gray:
		return m.Pix[m.PixOffset(x, y)]
	case *image.NRGBA:
		return m.Pix[m.PixOffset(x, y)+c]
	}
	panic(fmt.Sprintf("gain map of type %T", gm))
}

// generateCases are the options the numerical tests run with.
func generateCases() []struct {
	name string
	o    Options
} {
	def := DefaultOptions()
	full := def
	full.Scale = 1
	multi := full
	multi.MultiChannel = true
	gamma := full
	gamma.Gamma = 2.2
	gammaMulti := multi
	gammaMulti.Gamma = 0.5
	offsets := multi
	offsets.OffsetSDR, offsets.OffsetHDR = 0.1, 1.0/256
	return []struct {
		name string
		o    Options
	}{
		{"single", full},
		{"multi", multi},
		{"gamma-2.2", gamma},
		{"multi-gamma-0.5", gammaMulti},
		{"multi-offsets", offsets},
	}
}

// opaqueCorpus returns the opaque images of the corpus no larger than
// 256 × 192, for tests that run Generate on each.
func opaqueCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if imagetest.Opaque(c.Image) && b.Dx()*b.Dy() <= 256*192 {
			cs = append(cs, c)
		}
	}
	return cs
}

// TestGenerateFormula checks Generate against the formulas, for gain maps
// of the size of the base image. An encoded value may differ from the
// reference by one only where the reference lies within 1e-9 of a
// rounding boundary, where the order of float64 operations decides it.
func TestGenerateFormula(t *testing.T) {
	for _, cs := range opaqueCorpus() {
		for _, p := range []hdrcolor.Primaries{hdrcolor.BT709, hdrcolor.DisplayP3} {
			sdr := baseImage(t, cs.Image, p)
			for _, gc := range generateCases() {
				t.Run(fmt.Sprintf("%s/%v/%s", cs.Name, p, gc.name), func(t *testing.T) {
					o := gc.o
					hdr := syntheticHDR(sdr, o.OffsetSDR, o.MultiChannel)
					gm, md, err := Generate(sdr, hdr, &o)
					if err != nil {
						t.Fatal(err)
					}
					if err := md.Validate(); err != nil {
						t.Fatalf("metadata: %v", err)
					}
					enc, lo, hi := referenceGenerate(sdr, hdr, &o)
					for c := range 3 {
						if !near(md.GainMapMin[c], lo[c], 1e-12) || !near(md.GainMapMax[c], hi[c], 1e-12) {
							t.Errorf("channel %d: range [%g, %g], want [%g, %g]", c, md.GainMapMin[c], md.GainMapMax[c], lo[c], hi[c])
						}
						if md.Gamma[c] != o.Gamma || md.OffsetSDR[c] != o.OffsetSDR || md.OffsetHDR[c] != o.OffsetHDR {
							t.Errorf("channel %d: gamma %g, offsets %g and %g, want %g, %g and %g", c,
								md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c], o.Gamma, o.OffsetSDR, o.OffsetHDR)
						}
					}
					want := max(md.GainMapMax[0], md.GainMapMax[1], md.GainMapMax[2], minHDRCapacity)
					if md.HDRCapacityMin != 0 || md.HDRCapacityMax != want {
						t.Errorf("HDR capacity [%g, %g], want [0, %g]", md.HDRCapacityMin, md.HDRCapacityMax, want)
					}
					if md.BaseRenditionIsHDR {
						t.Error("BaseRenditionIsHDR is set")
					}
					w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
					if b := gm.Bounds(); b != image.Rect(0, 0, w, h) {
						t.Fatalf("gain map bounds %v, want %dx%d", b, w, h)
					}
					ch := len(enc) / (w * h)
					for k, e := range enc {
						px, c := k/ch, k%ch
						got := float64(mapSample(gm, px%w, px/w, c))
						want := math.Floor(e)
						if got != want && !(math.Abs(got-want) == 1 && math.Abs(e-math.Round(e)) < 1e-9) {
							t.Fatalf("(%d, %d) channel %d: encoded %v, want %v (%.12g)", px%w, px/w, c, got, want, e-0.5)
						}
					}
				})
			}
		}
	}
}

// recoveryError returns the largest error, in log2 of the gain, that
// storing a recovery value in 8 bits causes for a gain map of range
// [lo, hi] and gamma gamma: the rounding moves the recovery value by at
// most 1/510, and the gain by that much of the range after the gamma is
// undone. pow(r, 1/gamma) changes the most for a change of 1/510 at r = 0
// when gamma ≥ 1, and at r = 1 when gamma < 1.
func recoveryError(lo, hi, gamma float64) float64 {
	const q = 1.0 / 510
	if gamma >= 1 {
		return (hi - lo) * math.Pow(q, 1/gamma)
	}
	return (hi - lo) * (1 - math.Pow(1-q, 1/gamma))
}

// TestGenerateRoundTrip generates a gain map of the base image's size and
// applies it at full weight, and checks that each sample of the HDR
// rendition comes back within recoveryError of its gain, which the
// package documentation states.
func TestGenerateRoundTrip(t *testing.T) {
	worst := map[string]float64{}
	for _, cs := range opaqueCorpus() {
		sdr := baseImage(t, cs.Image, hdrcolor.DisplayP3)
		for _, gc := range generateCases() {
			o := gc.o
			// The single-channel cases have equal offsets, so that the
			// gain of the luminance is that of every channel.
			hdr := syntheticHDR(sdr, o.OffsetSDR, o.MultiChannel)
			gm, md, err := Generate(sdr, hdr, &o)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Apply(sdr, gm, md, math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			for i := range got.Pix {
				c := i % 3
				tol := recoveryError(md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c])
				want := float64(hdr.Pix[i]) + md.OffsetHDR[c]
				d := math.Abs(math.Log2((float64(got.Pix[i]) + md.OffsetHDR[c]) / want))
				if d > tol+1e-5 {
					t.Fatalf("%s/%s: sample %d = %g, want %g: log2 error %g, more than %g",
						cs.Name, gc.name, i, got.Pix[i], hdr.Pix[i], d, tol)
				}
				worst[gc.name] = max(worst[gc.name], d/max(tol, 1e-12))
			}
		}
	}
	for name, v := range worst {
		t.Logf("%s: largest error %.3g of the bound", name, v)
	}
}

// TestBoxTaps checks the area weights: every base pixel has a total
// weight of m, every gain map pixel n, and a weight is never negative.
func TestBoxTaps(t *testing.T) {
	for _, d := range [][2]int{{1, 1}, {7, 7}, {8, 2}, {9, 3}, {10, 3}, {37, 10}, {100, 1}, {13, 12}} {
		n, m := d[0], d[1]
		perMap := make([]float64, m)
		for x, tp := range boxTaps(n, m) {
			if tp.w0 < 0 || tp.w1 < 0 || tp.w0+tp.w1 != float64(m) {
				t.Fatalf("n=%d m=%d: base pixel %d has weights %g and %g", n, m, x, tp.w0, tp.w1)
			}
			perMap[tp.i] += tp.w0
			if tp.w1 != 0 {
				perMap[tp.i+1] += tp.w1
			}
		}
		for i, v := range perMap {
			if v != float64(n) {
				t.Errorf("n=%d m=%d: gain map pixel %d has weight %g, want %d", n, m, i, v, n)
			}
		}
	}
}

// overlap returns the length of the overlap of [a0, a1) and [b0, b1).
func overlap(a0, a1, b0, b1 float64) float64 { return max(min(a1, b1)-max(a0, b0), 0) }

// TestGenerateScaled checks gain maps smaller than the base image against
// a direct computation of the averages: gain map pixel (i, j) of an
// mw × mh gain map covers the base image from (i·w/mw, j·h/mh) to
// ((i+1)·w/mw, (j+1)·h/mh), and each base pixel counts with the area it
// shares with that rectangle.
func TestGenerateScaled(t *testing.T) {
	for _, cs := range opaqueCorpus() {
		sdr := baseImage(t, cs.Image, hdrcolor.BT709)
		w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
		for _, scale := range []int{2, 3, 4, 16, 1000} {
			for _, multi := range []bool{false, true} {
				name := fmt.Sprintf("%s/1:%d/multi=%v", cs.Name, scale, multi)
				o := DefaultOptions()
				o.Scale, o.MultiChannel = scale, multi
				hdr := syntheticHDR(sdr, o.OffsetSDR, multi)
				gm, md, err := Generate(sdr, hdr, &o)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				mw, mh := (w+scale-1)/scale, (h+scale-1)/scale
				if b := gm.Bounds(); b != image.Rect(0, 0, mw, mh) {
					t.Fatalf("%s: gain map bounds %v, want %dx%d", name, b, mw, mh)
				}
				if err := CheckDimensions(w, h, mw, mh); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if err := md.Validate(); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				lum := sdr.Primaries.Luminance()
				ch := 1
				if multi {
					ch = 3
				}
				fx, fy := float64(w)/float64(mw), float64(h)/float64(mh)
				for j := range mh {
					for i := range mw {
						var accS, accH [3]float64
						for y := int(float64(j) * fy); y < h && float64(y) < float64(j+1)*fy; y++ {
							wy := overlap(float64(y), float64(y+1), float64(j)*fy, float64(j+1)*fy)
							for x := int(float64(i) * fx); x < w && float64(x) < float64(i+1)*fx; x++ {
								a := wy * overlap(float64(x), float64(x+1), float64(i)*fx, float64(i+1)*fx)
								s0, s1, s2 := sdr.RGB(sdr.Rect.Min.X+x, sdr.Rect.Min.Y+y)
								h0, h1, h2 := hdr.RGB(hdr.Rect.Min.X+x, hdr.Rect.Min.Y+y)
								s := [3]float64{float64(s0), float64(s1), float64(s2)}
								hv := [3]float64{float64(h0), float64(h1), float64(h2)}
								if !multi {
									s[0] = lum[0]*s[0] + lum[1]*s[1] + lum[2]*s[2]
									hv[0] = lum[0]*hv[0] + lum[1]*hv[1] + lum[2]*hv[2]
								}
								for c := range ch {
									accS[c] += a * s[c]
									accH[c] += a * hv[c]
								}
							}
						}
						for c := range ch {
							area := fx * fy
							g := math.Log2((accH[c]/area + o.OffsetHDR) / (accS[c]/area + o.OffsetSDR))
							e := (g-md.GainMapMin[c])/(md.GainMapMax[c]-md.GainMapMin[c])*255 + 0.5
							got := float64(mapSample(gm, i, j, c))
							if want := math.Floor(e); got != want && !(math.Abs(got-want) == 1 && math.Abs(e-math.Round(e)) < 1e-6) {
								t.Fatalf("%s: (%d, %d) channel %d: encoded %v, want %v (%.9g)", name, i, j, c, got, want, e-0.5)
							}
						}
					}
				}
			}
		}
	}
}

// TestGenerateUniform checks renditions whose gain is the same
// everywhere: every gain map sample, at every scale, is then the gain's
// encoding, and applying the gain map gives back the HDR rendition.
func TestGenerateUniform(t *testing.T) {
	sdr := baseImage(t, imagetest.Corpus()[0].Image, hdrcolor.BT709)
	for _, gain := range []float64{1, 0.5, 4} {
		for _, scale := range []int{1, 4, 7} {
			// An OffsetHDR of OffsetSDR·gain makes HDR = SDR·gain,
			// which is never negative.
			o := DefaultOptions()
			o.Scale, o.OffsetHDR = scale, o.OffsetSDR*gain
			hdr := hdrcolor.NewImage(sdr.Rect, sdr.Primaries)
			for i, v := range sdr.Pix {
				hdr.Pix[i] = float32((float64(v)+o.OffsetSDR)*gain - o.OffsetHDR)
			}
			gm, md, err := Generate(sdr, hdr, &o)
			if err != nil {
				t.Fatal(err)
			}
			wantMin, wantMax := min(math.Log2(gain), 0), max(math.Log2(gain), 0)
			if !near(md.GainMapMin[0], wantMin, 1e-6) || !near(md.GainMapMax[0], wantMax, 1e-6) {
				t.Errorf("gain %g, 1:%d: range [%g, %g], want [%g, %g]", gain, scale, md.GainMapMin[0], md.GainMapMax[0], wantMin, wantMax)
			}
			var want uint8
			if gain > 1 {
				want = 255
			}
			g := gm.(*image.Gray)
			for i, v := range g.Pix {
				if v != want {
					t.Fatalf("gain %g, 1:%d: gain map sample %d = %d, want %d", gain, scale, i, v, want)
				}
			}
			if gain == 1 && md.HDRCapacityMax != minHDRCapacity {
				t.Errorf("gain 1: HDRCapacityMax %g, want %g", md.HDRCapacityMax, minHDRCapacity)
			}
			got, err := Apply(sdr, gm, md, math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			for i := range got.Pix {
				if !near(float64(got.Pix[i]), float64(hdr.Pix[i]), 1e-5*(float64(hdr.Pix[i])+o.OffsetHDR)) {
					t.Fatalf("gain %g, 1:%d: sample %d = %g, want %g", gain, scale, i, got.Pix[i], hdr.Pix[i])
				}
			}
		}
	}
}

// TestGenerateExtremes checks the cases that the specification leaves to
// the implementation: a black SDR pixel without an offset, a black HDR
// pixel without an offset, and gains beyond the limit.
func TestGenerateExtremes(t *testing.T) {
	r := image.Rect(0, 0, 4, 1)
	sdr := hdrcolor.NewImage(r, hdrcolor.BT709)
	hdr := hdrcolor.NewImage(r, hdrcolor.BT709)
	// Pixel 0: both black. 1: SDR black, HDR not. 2: HDR black, SDR
	// not. 3: HDR 2^20 times brighter.
	set := func(m *hdrcolor.Image, x int, v float32) { m.SetRGB(x, 0, v, v, v) }
	set(hdr, 1, 1)
	set(sdr, 2, 0.5)
	set(sdr, 3, 1.0/64)
	set(hdr, 3, 1<<14)
	o := Options{Scale: 1, Gamma: 1}
	gm, md, err := Generate(sdr, hdr, &o)
	if err != nil {
		t.Fatal(err)
	}
	if err := md.Validate(); err != nil {
		t.Fatal(err)
	}
	if md.GainMapMin[0] != 0 || md.GainMapMax[0] != log2GainLimit || md.HDRCapacityMax != log2GainLimit {
		t.Errorf("range [%g, %g], HDRCapacityMax %g, want [0, %d] and %d",
			md.GainMapMin[0], md.GainMapMax[0], md.HDRCapacityMax, log2GainLimit, log2GainLimit)
	}
	// A pixel without a defined gain is a gain of 1, here recovery 0,
	// as is a gain of 0, the least the gain map can hold.
	if got := gm.(*image.Gray).Pix; got[0] != 0 || got[1] != 0 || got[2] != 0 || got[3] != 255 {
		t.Errorf("gain map %v, want [0 0 0 255]", got)
	}
	if _, err := Apply(sdr, gm, md, math.Inf(1)); err != nil {
		t.Errorf("Apply: %v", err)
	}

	// A black HDR rendition with no offset has no finite gain at all.
	clear(hdr.Pix)
	gm, md, err = Generate(sdr, hdr, &o)
	if err != nil {
		t.Fatal(err)
	}
	if err := md.Validate(); err != nil {
		t.Fatal(err)
	}
	if md.GainMapMin[0] != 0 || md.GainMapMax[0] != 0 {
		t.Errorf("black HDR: range [%g, %g], want [0, 0]", md.GainMapMin[0], md.GainMapMax[0])
	}
	if got := gm.(*image.Gray).Pix; !bytesEqual(got, make([]byte, len(got))) {
		t.Errorf("black HDR: gain map %v, want zeros", got)
	}
}

// TestGenerateErrors checks that invalid renditions and options are
// reported.
func TestGenerateErrors(t *testing.T) {
	r := image.Rect(0, 0, 4, 3)
	good := func() *hdrcolor.Image {
		m := hdrcolor.NewImage(r, hdrcolor.BT709)
		for i := range m.Pix {
			m.Pix[i] = 0.5
		}
		return m
	}
	with := func(f func(m *hdrcolor.Image)) *hdrcolor.Image { m := good(); f(m); return m }
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, tc := range []struct {
		name     string
		sdr, hdr *hdrcolor.Image
		o        Options
		want     string
	}{
		{"nil SDR", nil, good(), DefaultOptions(), "nil image"},
		{"nil HDR", good(), nil, DefaultOptions(), "nil image"},
		{"empty", hdrcolor.NewImage(image.Rectangle{}, hdrcolor.BT709), good(), DefaultOptions(), "empty image"},
		{"short Pix", with(func(m *hdrcolor.Image) { m.Pix = m.Pix[:5] }), good(), DefaultOptions(), "cannot hold"},
		{"size", good(), hdrcolor.NewImage(image.Rect(0, 0, 4, 4), hdrcolor.BT709), DefaultOptions(), "does not have the size"},
		{"primaries", good(), with(func(m *hdrcolor.Image) { m.Primaries = hdrcolor.BT2100 }), DefaultOptions(), "primaries"},
		{"SDR above 1", with(func(m *hdrcolor.Image) { m.Pix[7] = 1.0001 }), good(), DefaultOptions(), "not in [0, 1]"},
		{"SDR negative", with(func(m *hdrcolor.Image) { m.Pix[7] = -1e-9 }), good(), DefaultOptions(), "not in [0, 1]"},
		{"SDR NaN", with(func(m *hdrcolor.Image) { m.Pix[0] = nan }), good(), DefaultOptions(), "not in [0, 1]"},
		{"HDR NaN", good(), with(func(m *hdrcolor.Image) { m.Pix[35] = nan }), DefaultOptions(), "not finite"},
		{"HDR Inf", good(), with(func(m *hdrcolor.Image) { m.Pix[2] = -inf }), DefaultOptions(), "not finite"},
		{"scale", good(), good(), Options{Scale: 0, Gamma: 1}, "scale"},
		{"gamma 0", good(), good(), Options{Scale: 1}, "gamma"},
		{"gamma NaN", good(), good(), Options{Scale: 1, Gamma: math.NaN()}, "gamma"},
		{"gamma Inf", good(), good(), Options{Scale: 1, Gamma: math.Inf(1)}, "gamma"},
		{"offset negative", good(), good(), Options{Scale: 1, Gamma: 1, OffsetSDR: -1}, "offsets"},
		{"offset NaN", good(), good(), Options{Scale: 1, Gamma: 1, OffsetHDR: math.NaN()}, "offsets"},
		{"offset Inf", good(), good(), Options{Scale: 1, Gamma: 1, OffsetHDR: math.Inf(1)}, "offsets"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.o
			_, _, err := Generate(tc.sdr, tc.hdr, &o)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Generate: %v, want an error containing %q", err, tc.want)
			}
		})
	}
	// A negative HDR sample, outside the gamut, counts as 0.
	hdr := with(func(m *hdrcolor.Image) { m.Pix[4] = -3 })
	if _, _, err := Generate(good(), hdr, nil); err != nil {
		t.Errorf("negative HDR sample: %v", err)
	}
}

// TestGenerateBounds checks that the renditions' bounds need not start at
// the origin, nor be the same, as long as their sizes are.
func TestGenerateBounds(t *testing.T) {
	cs := imagetest.Corpus()[1]
	sdr := baseImage(t, cs.Image, hdrcolor.BT709)
	hdr := syntheticHDR(sdr, DefaultOffset, false)
	want, wantMD, err := Generate(sdr, hdr, nil)
	if err != nil {
		t.Fatal(err)
	}
	moved := *hdr
	moved.Rect = hdr.Rect.Add(image.Pt(-7, 13))
	sub := hdrcolor.NewImage(sdr.Rect.Add(image.Pt(3, 2)).Inset(-1), sdr.Primaries)
	for y := range sdr.Rect.Dy() {
		for x := range sdr.Rect.Dx() {
			r, g, b := sdr.RGB(sdr.Rect.Min.X+x, sdr.Rect.Min.Y+y)
			sub.SetRGB(sub.Rect.Min.X+1+x, sub.Rect.Min.Y+1+y, r, g, b)
		}
	}
	inner := *sub
	inner.Rect = sub.Rect.Inset(1)
	inner.Pix = sub.Pix[sub.PixOffset(inner.Rect.Min.X, inner.Rect.Min.Y):]
	got, gotMD, err := Generate(&inner, &moved, nil)
	if err != nil {
		t.Fatal(err)
	}
	if *gotMD != *wantMD {
		t.Errorf("metadata %+v, want %+v", gotMD, wantMD)
	}
	if !bytesEqual(got.(*image.Gray).Pix, want.(*image.Gray).Pix) {
		t.Error("gain maps differ")
	}
}

func bytesEqual(a, b []byte) bool { return string(a) == string(b) }

func BenchmarkGenerate(b *testing.B) {
	cs := imagetest.Corpus()[0] // the photograph
	sdr := baseImage(b, cs.Image, hdrcolor.DisplayP3)
	hdr := syntheticHDR(sdr, DefaultOffset, true)
	for _, bc := range []struct {
		name  string
		scale int
		multi bool
	}{
		{"full-size", 1, false},
		{"quarter", 4, false},
		{"quarter-rgb", 4, true},
	} {
		b.Run(bc.name, func(b *testing.B) {
			o := DefaultOptions()
			o.Scale, o.MultiChannel = bc.scale, bc.multi
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := Generate(sdr, hdr, &o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
