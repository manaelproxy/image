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

//go:build interop

package interop

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
)

// gainMapCases are the metadata TestGainMapUltrahdrApp applies, each with
// the channels of the gain map it is used with. Every value is a short
// binary fraction, so that the rational numbers in which libultrahdr
// stores ISO 21496-1 metadata hold it exactly.
var gainMapCases = []struct {
	name     string
	channels int
	md       gainmap.Metadata
}{
	{"default", 1, gainmap.Uniform(2.5)},
	{"gamma-darkening", 1, func() gainmap.Metadata {
		md := gainmap.Uniform(3)
		md.GainMapMin = [3]float64{-0.5, -0.5, -0.5}
		md.Gamma = [3]float64{2, 2, 2}
		md.OffsetHDR = [3]float64{1.0 / 32, 1.0 / 32, 1.0 / 32}
		md.HDRCapacityMin = 0.5
		return md
	}()},
	{"multi-channel", 3, gainmap.Uniform(2)},
	{"per-channel", 3, func() gainmap.Metadata {
		md := gainmap.Uniform(3)
		md.GainMapMin = [3]float64{-0.5, 0, -0.25}
		md.GainMapMax = [3]float64{2, 3, 2.5}
		md.Gamma = [3]float64{1, 2, 0.5}
		md.OffsetSDR = [3]float64{0, 1.0 / 64, 1.0 / 32}
		md.OffsetHDR = [3]float64{1.0 / 64, 0, 1.0 / 16}
		return md
	}()},
}

// ultrahdrConfig writes metadata in the form ultrahdr_app reads with -f:
// boosts as linear values, not as their logarithms.
func ultrahdrConfig(md *gainmap.Metadata) []byte {
	var b bytes.Buffer
	triple := func(name string, f func(c int) float64) {
		fmt.Fprintf(&b, "--%s %.9g %.9g %.9g\n", name, f(0), f(1), f(2))
	}
	triple("maxContentBoost", func(c int) float64 { return math.Exp2(md.GainMapMax[c]) })
	triple("minContentBoost", func(c int) float64 { return math.Exp2(md.GainMapMin[c]) })
	triple("gamma", func(c int) float64 { return md.Gamma[c] })
	triple("offsetSdr", func(c int) float64 { return md.OffsetSDR[c] })
	triple("offsetHdr", func(c int) float64 { return md.OffsetHDR[c] })
	fmt.Fprintf(&b, "--hdrCapacityMin %.9g\n", math.Exp2(md.HDRCapacityMin))
	fmt.Fprintf(&b, "--hdrCapacityMax %.9g\n", math.Exp2(md.HDRCapacityMax))
	fmt.Fprintf(&b, "--useBaseColorSpace 1\n")
	return b.Bytes()
}

// encodeJPEG encodes m with image/jpeg at quality 100, as a grayscale JPEG
// for an *image.Gray and a 4:2:0 one otherwise.
func encodeJPEG(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: 100}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// shrink returns m averaged down to w × h, box-filtering the area each
// output pixel covers, as a gain map is downsampled for storage.
func shrink(m image.Image, w, h int, gray bool) image.Image {
	b := m.Bounds()
	var out draw.Image
	if gray {
		out = image.NewGray(image.Rect(0, 0, w, h))
	} else {
		out = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	for y := range h {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var r, g, bl, n uint32
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					c := color.RGBAModel.Convert(m.At(b.Min.X+xx, b.Min.Y+yy)).(color.RGBA)
					r, g, bl, n = r+uint32(c.R), g+uint32(c.G), bl+uint32(c.B), n+1
				}
			}
			c := color.RGBA{uint8((r + n/2) / n), uint8((g + n/2) / n), uint8((bl + n/2) / n), 255}
			out.Set(x, y, c)
		}
	}
	return out
}

// colourMap returns a multi-channel gain map of w × h: the luma of m,
// shrunk, with constant chroma. Its red, green and blue samples differ,
// by about +31, -6 and -50 code values from the luma, but the chroma is
// the same everywhere, so that libjpeg-turbo's interpolation of chroma and
// image/jpeg's replication of it give the same result.
func colourMap(m image.Image, w, h int) *image.YCbCr {
	gray := shrink(m, w, h, true).(*image.Gray)
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		copy(out.Y[y*out.YStride:y*out.YStride+w], gray.Pix[y*gray.Stride:])
	}
	for i := range out.Cb {
		out.Cb[i], out.Cr[i] = 100, 150
	}
	return out
}

// float16 converts an IEEE 754 half-precision value.
func float16(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	frac := uint32(h) & 0x3ff
	switch exp {
	case 0:
		v := float32(frac) / 1024 / 16384 // subnormal: frac · 2^-24
		if sign != 0 {
			v = -v
		}
		return v
	case 31:
		return math.Float32frombits(sign | 0xff<<23 | frac<<13)
	}
	return math.Float32frombits(sign | (exp+112)<<23 | frac<<13)
}

// ultrahdrApply assembles an Ultra HDR JPEG from a base JPEG, a gain map
// JPEG and metadata with ultrahdr_app, and decodes it again to linear RGB
// half floats, which ultrahdr_app produces at a display boost of
// HDRCapacityMax, a weight of 1.
func ultrahdrApply(tb testing.TB, baseJPEG, mapJPEG []byte, md *gainmap.Metadata, w, h int) []float32 {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "base.jpg", baseJPEG)
	writeFile(tb, dir, "map.jpg", mapJPEG)
	writeFile(tb, dir, "meta.cfg", ultrahdrConfig(md))
	ultrahdrApp.run(tb, dir, "-m", "0", "-i", "base.jpg", "-g", "map.jpg", "-f", "meta.cfg", "-z", "uhdr.jpg")
	ultrahdrApp.run(tb, dir, "-m", "1", "-j", "uhdr.jpg", "-o", "0", "-O", "4", "-z", "out.raw")
	raw := readFile(tb, filepath.Join(dir, "out.raw"))
	if len(raw) != 8*w*h {
		tb.Fatalf("ultrahdr_app wrote %d bytes, want %d for %dx%d half-float RGBA", len(raw), 8*w*h, w, h)
	}
	out := make([]float32, 3*w*h)
	for i := range w * h {
		for c := range 3 {
			out[3*i+c] = float16(binary.LittleEndian.Uint16(raw[8*i+2*c:]))
		}
	}
	return out
}

// ultrahdrBase returns libultrahdr's linear version of a base JPEG: the
// result of applying a gain map of zeros with GainMapMin 0 and no offsets,
// whose gain is exactly 1. gainmap.Apply is given this base, so that the
// comparison leaves out what is not gain map application: libjpeg-turbo's
// inverse DCT, which differs from image/jpeg's by a code value here and
// there, and the 1024-entry table that libultrahdr converts the base from
// sRGB with (USE_SRGB_INVOETF_LUT in gainmapmath.h). It costs the base a
// rounding to half floats, which uhdrRelTol covers.
func ultrahdrBase(tb testing.TB, baseJPEG []byte, w, h int) *hdrcolor.Image {
	tb.Helper()
	md := gainmap.Uniform(1)
	md.OffsetSDR, md.OffsetHDR = [3]float64{}, [3]float64{}
	zeros := encodeJPEG(tb, image.NewGray(image.Rect(0, 0, w, h)))
	lin := ultrahdrApply(tb, baseJPEG, zeros, &md, w, h)
	base := hdrcolor.NewImage(image.Rect(0, 0, w, h), hdrcolor.BT709)
	copy(base.Pix, lin)
	return base
}

// The tolerances of TestGainMapUltrahdrApp, from how libultrahdr computes
// and stores its result; gainmapmath.h names the tables.
const (
	// uhdrLinearMax is the largest linear value libultrahdr writes,
	// 10000/203 (kMaxPixelFloatHdrLinear), where it clips.
	uhdrLinearMax = 10000.0 / 203
	// uhdrRelTol covers what is proportional to the gained base,
	// (base + OffsetSDR)·gain: the 1024-entry table that libultrahdr
	// takes the gain from (USE_APPLY_GAIN_LUT), which rounds the log
	// recovery value to 1/2046 and so the log boost to a 2046th of
	// the range from GainMapMin to GainMapMax, below 0.0011 in the gain
	// for these cases, and the rounding of the base and the result to
	// half floats, 2^-11 relative each. It is applied before OffsetHDR
	// is subtracted, because the subtraction can leave a result much
	// smaller than the error.
	uhdrRelTol = 2e-3
	// uhdrAbsTol covers the spacing of half floats near 0, 2^-24, and
	// float32 rounding in libultrahdr's arithmetic.
	uhdrAbsTol = 1e-6
	// uhdrMapTol is the difference between libjpeg-turbo's and
	// image/jpeg's decoding of a gain map sample, as a recovery value:
	// a code value from the inverse DCT, and for a multi-channel map
	// half a code value more from libjpeg-turbo's rounding of RGB to
	// integers, which gainmap.Apply does not do. colourMap keeps the
	// chroma constant, because libjpeg-turbo interpolates it and
	// image/jpeg replicates it, which differed by up to 4.5 code values
	// on a photograph.
	uhdrMapTol = 1.5 / 255
)

// TestGainMapUltrahdrApp checks gainmap.Apply against libultrahdr. Each
// corpus image is the base, and a gain map is made from its own luma or
// colour, at the base's size and at a quarter of it. Both go through
// ultrahdr_app as JPEGs, which this test decodes with image/jpeg for
// gainmap.Apply.
//
// The two cannot agree exactly, so each sample of libultrahdr's result
// must lie in an interval that gainmap.Apply's formula gives:
//
//   - Resampling. libultrahdr samples the gain map with Shepard's
//     inverse distance weighting at u = x·m/n, gainmap.Apply bilinearly
//     at pixel centres; the specification allows either. Both take a
//     convex combination of the gain map samples around the pixel, so
//     the recovery value is bounded by the least and greatest sample
//     within one sample of either position, widened by uhdrMapTol.
//   - The base. Both apply the gain map to libultrahdr's own linear
//     base, from ultrahdrBase.
//   - The result. It may differ by uhdrRelTol of itself, and both are
//     clipped to [0, uhdrLinearMax], as libultrahdr clips.
//
// The gain is monotonic in the recovery value and the result in the base,
// so the bounds of the interval are the formula at the ends of those
// ranges. For a single-channel gain map of the base's size the recovery
// range is the sample itself, so the check is close. The largest relative
// difference is logged.
func TestGainMapUltrahdrApp(t *testing.T) {
	ultrahdrApp.resolve(t)
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if !imagetest.Opaque(cs.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		w, h := b.Dx(), b.Dy()
		opaque := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(opaque, opaque.Rect, cs.Image, b.Min, draw.Src)
		baseJPEG := encodeJPEG(t, opaque)
		base := ultrahdrBase(t, baseJPEG, w, h)
		for _, gc := range gainMapCases {
			for _, scale := range []int{1, 4} {
				mw, mh := (w+scale-1)/scale, (h+scale-1)/scale
				name := fmt.Sprintf("%s/%s/1:%d", cs.Name, gc.name, scale)
				t.Run(name, func(t *testing.T) {
					src := shrink(opaque, mw, mh, true)
					if gc.channels == 3 {
						src = colourMap(opaque, mw, mh)
					}
					mapJPEG := encodeJPEG(t, src)
					gm, err := jpeg.Decode(bytes.NewReader(mapJPEG))
					if err != nil {
						t.Fatal(err)
					}
					md := gc.md
					got, err := gainmap.Apply(base, gm, &md, math.Inf(1))
					if err != nil {
						t.Fatalf("Apply: %v", err)
					}
					want := ultrahdrApply(t, baseJPEG, mapJPEG, &md, w, h)
					checkAgainstUltrahdr(t, base, got, gm, &md, want, scale == 1)
				})
			}
		}
	}
}

// recoveryAt returns gain map channel c at (x, y) as a recovery value.
func recoveryAt(gm image.Image, x, y, c int) float64 {
	b := gm.Bounds()
	switch m := gm.(type) {
	case *image.Gray:
		return float64(m.GrayAt(b.Min.X+x, b.Min.Y+y).Y) / 255
	case *image.YCbCr:
		yc := m.YCbCrAt(b.Min.X+x, b.Min.Y+y)
		v := (float64(yc.Y) + [3]float64{1.402 * (float64(yc.Cr) - 128),
			-0.344136*(float64(yc.Cb)-128) - 0.714136*(float64(yc.Cr)-128),
			1.772 * (float64(yc.Cb) - 128)}[c]) / 255
		return min(max(v, 0), 1)
	}
	panic(fmt.Sprintf("gain map of type %T", gm))
}

// applyOne is the formula of Ultra HDR v1.1, "Use the gain map to create
// the adapted HDR rendition", at a weight of 1, for one sample, with the
// gain scaled by k.
func applyOne(md *gainmap.Metadata, c int, base, recovery, k float64) float64 {
	lr := math.Pow(min(max(recovery, 0), 1), 1/md.Gamma[c])
	return (base+md.OffsetSDR[c])*math.Exp2(md.GainMapMin[c]*(1-lr)+md.GainMapMax[c]*lr)*k - md.OffsetHDR[c]
}

func checkAgainstUltrahdr(t *testing.T, base, got *hdrcolor.Image, gm image.Image, md *gainmap.Metadata, want []float32, exact bool) {
	t.Helper()
	w, h := base.Rect.Dx(), base.Rect.Dy()
	mb := gm.Bounds()
	mw, mh := mb.Dx(), mb.Dy()
	clip := func(v float64) float64 { return min(max(v, 0), uhdrLinearMax) }
	// The range of gain map samples either filter can combine along one
	// axis, at libultrahdr's position i·m/n with n/m from the width for
	// both axes (map_scale_factor in jpegr.cpp), and at the pixel centre.
	span := func(i, n, m, nx, mx int) (int, int) {
		u1 := float64(i) * float64(mx) / float64(nx)
		u2 := (float64(i)+0.5)*float64(m)/float64(n) - 0.5
		lo := int(math.Floor(min(u1, u2)))
		hi := int(math.Ceil(max(u1, u2))) + 1
		return max(lo, 0), min(hi, m-1)
	}
	worst := 0.0
	var wx, wy, wc int
	var wlib, wours float64
	failures := 0
	for y := range h {
		y0, y1 := span(y, h, mh, w, mw)
		for x := range w {
			x0, x1 := span(x, w, mw, w, mw)
			i := 3 * (y*w + x)
			for c := range 3 {
				mc := 0
				if _, gray := gm.(*image.Gray); !gray {
					mc = c
				}
				var rlo, rhi float64
				if exact {
					rlo = recoveryAt(gm, x, y, mc)
					rhi = rlo
				} else {
					rlo, rhi = 1, 0
					for yy := y0; yy <= y1; yy++ {
						for xx := x0; xx <= x1; xx++ {
							r := recoveryAt(gm, xx, yy, mc)
							rlo, rhi = min(rlo, r), max(rhi, r)
						}
					}
				}
				s := float64(base.Pix[i+c])
				lo := clip(applyOne(md, c, s, rlo-uhdrMapTol, 1-uhdrRelTol) - uhdrAbsTol)
				hi := clip(applyOne(md, c, s, rhi+uhdrMapTol, 1+uhdrRelTol) + uhdrAbsTol)
				lib := float64(want[i+c])
				ours := clip(float64(got.Pix[i+c]))
				if ours < lo || ours > hi {
					t.Fatalf("(%d, %d) channel %d: gainmap.Apply %g outside its own bounds [%g, %g]", x, y, c, ours, lo, hi)
				}
				if lib < lo || lib > hi {
					if failures++; failures <= 5 {
						t.Errorf("(%d, %d) channel %d: libultrahdr %g, gainmap.Apply %g, bounds [%g, %g]", x, y, c, lib, ours, lo, hi)
					}
				}
				if d := math.Abs(lib-ours) / max(ours, 1.0/64); d > worst {
					worst, wx, wy, wc, wlib, wours = d, x, y, c, lib, ours
				}
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d samples outside their bounds", failures)
	}
	t.Logf("largest difference from libultrahdr: %.3g relative, at (%d, %d) channel %d: %g against %g", worst, wx, wy, wc, wlib, wours)
}
