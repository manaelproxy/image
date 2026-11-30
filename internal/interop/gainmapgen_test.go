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
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
)

// uhdrOffset is the offset that libultrahdr adds to both renditions, in
// cd/m², when it computes a gain (kSdrOffset and kHdrOffset in
// gainmapmath.h, used by computeGain in gainmapmath.cpp), as a sample
// relative to its SDR white of 203 cd/m². gainmap.Generate is given it as
// both offsets, so that the two compute the same gains.
const uhdrOffset = 1e-7 / 203

// toFloat16 returns the IEEE 754 half-precision value nearest to v ≥ 0,
// found by bisection over the finite half floats with float16, so that it
// rounds as the decoder reads.
func toFloat16(v float32) uint16 {
	lo, hi := uint16(0), uint16(0x7bff)
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if float16(mid) <= v {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < 0x7bff && float16(lo+1)-v < v-float16(lo) {
		lo++
	}
	return lo
}

// uhdrLinearSDR is libultrahdr's linear version of an 8-bit sRGB sample:
// the entry of its 1024-entry table nearest to the sample (srgbInvOetfLUT
// in gainmapmath.cpp). gainmap.Generate is given the SDR rendition
// linearised this way, so that the comparison leaves out the table, which
// differs from the exact curve by up to a few percent in the shadows.
func uhdrLinearSDR(v uint8) float32 {
	i := int(float32(v)/255*1023 + 0.5)
	return float32(hdrcolor.SRGBToLinear(float64(i) / 1023))
}

// generatePair returns the inputs of TestGainMapGenerateUltrahdrApp for
// one image: the SDR rendition as raw RGBA8888 for ultrahdr_app and as the
// linear image gainmap.Generate takes, and an HDR rendition as raw RGBA
// half floats and as an image of the same values. The HDR rendition is
// the SDR one times a gain that brightens the highlights up to 16 times
// and darkens some darker colours, different for each channel when multi
// is set, so that the gains span both sides of 1.0.
func generatePair(m *image.RGBA, multi bool) (sdrRaw []byte, sdr *hdrcolor.Image, hdrRaw []byte, hdr *hdrcolor.Image) {
	b := m.Rect
	w, h := b.Dx(), b.Dy()
	sdr = hdrcolor.NewImage(image.Rect(0, 0, w, h), hdrcolor.BT709)
	hdr = hdrcolor.NewImage(image.Rect(0, 0, w, h), hdrcolor.BT709)
	sdrRaw = make([]byte, 4*w*h)
	hdrRaw = make([]byte, 8*w*h)
	for y := range h {
		for x := range w {
			p := m.Pix[m.PixOffset(b.Min.X+x, b.Min.Y+y):]
			i := 3 * (y*w + x)
			var s [3]float64
			for c := range 3 {
				sdrRaw[4*(y*w+x)+c] = p[c]
				sdr.Pix[i+c] = uhdrLinearSDR(p[c])
				s[c] = float64(sdr.Pix[i+c])
			}
			sdrRaw[4*(y*w+x)+3] = 0xff
			yy := 0.2126*s[0] + 0.7152*s[1] + 0.0722*s[2]
			mn := min(s[0], s[1], s[2])
			for c := range 3 {
				l := yy*yy*(3+math.Sin(float64(x)/5+float64(y)/7)) - 1.5*mn*(1-yy)
				if multi {
					l += 0.25 * yy * float64(c)
				}
				v := toFloat16(float32(max((s[c]+uhdrOffset)*math.Exp2(l)-uhdrOffset, 0)))
				hdr.Pix[i+c] = float16(v)
				binary.LittleEndian.PutUint16(hdrRaw[8*(y*w+x)+2*c:], v)
			}
			binary.LittleEndian.PutUint16(hdrRaw[8*(y*w+x)+6:], 0x3c00) // alpha 1.0
		}
	}
	return sdrRaw, sdr, hdrRaw, hdr
}

// gainMapJPEG returns the JPEG that follows the primary image of an Ultra
// HDR file, the gain map, by walking the primary image's markers to its
// end of image, ITU-T T.81, Annex B.
func gainMapJPEG(tb testing.TB, b []byte) []byte {
	tb.Helper()
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		tb.Fatal("Ultra HDR file does not start with SOI")
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xff {
			tb.Fatalf("no marker at offset %d", i)
		}
		m := b[i+1]
		switch {
		case m == 0xff:
			i++ // fill byte
			continue
		case m == 0xd9: // EOI
			rest := b[i+2:]
			if len(rest) < 2 || rest[0] != 0xff || rest[1] != 0xd8 {
				tb.Fatal("no JPEG after the primary image")
			}
			return rest
		case m >= 0xd0 && m <= 0xd7 || m == 0x01:
			i += 2
			continue
		}
		i += 2 + (int(b[i+2])<<8 | int(b[i+3]))
		if m == 0xda { // SOS: skip the entropy-coded segment
			for i+1 < len(b) && (b[i] != 0xff || b[i+1] == 0 || b[i+1] >= 0xd0 && b[i+1] <= 0xd7) {
				i++
			}
		}
	}
	tb.Fatal("primary image has no EOI")
	return nil
}

// readUltrahdrConfig parses the metadata that ultrahdr_app writes with -f,
// boosts as linear values, into the log2 form of gainmap.Metadata.
func readUltrahdrConfig(tb testing.TB, b []byte) gainmap.Metadata {
	tb.Helper()
	var md gainmap.Metadata
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		var v [3]float64
		for c := range 3 {
			s := f[1]
			if len(f) == 4 {
				s = f[1+c]
			}
			x, err := strconv.ParseFloat(s, 64)
			if err != nil {
				tb.Fatalf("metadata line %q: %v", sc.Text(), err)
			}
			v[c] = x
		}
		switch f[0] {
		case "--maxContentBoost":
			for c := range 3 {
				md.GainMapMax[c] = math.Log2(v[c])
			}
		case "--minContentBoost":
			for c := range 3 {
				md.GainMapMin[c] = math.Log2(v[c])
			}
		case "--gamma":
			md.Gamma = v
		case "--offsetSdr":
			md.OffsetSDR = v
		case "--offsetHdr":
			md.OffsetHDR = v
		case "--hdrCapacityMin":
			md.HDRCapacityMin = math.Log2(v[0])
		case "--hdrCapacityMax":
			md.HDRCapacityMax = math.Log2(v[0])
		}
	}
	return md
}

// ultrahdrGenerate encodes an Ultra HDR JPEG from raw SDR and HDR
// renditions with ultrahdr_app, which generates the gain map with
// libultrahdr's best-quality preset, and returns the gain map, decoded with
// image/jpeg, and the metadata that ultrahdr_app reads back from the file.
func ultrahdrGenerate(tb testing.TB, sdrRaw, hdrRaw []byte, w, h int, multi bool, gamma float64) (image.Image, gainmap.Metadata) {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "sdr.raw", sdrRaw)
	writeFile(tb, dir, "hdr.raw", hdrRaw)
	m := "0"
	if multi {
		m = "1"
	}
	ultrahdrApp.run(tb, dir, "-m", "0", "-y", "sdr.raw", "-b", "3", "-c", "0",
		"-p", "hdr.raw", "-a", "4", "-t", "0", "-C", "0",
		"-w", strconv.Itoa(w), "-h", strconv.Itoa(h),
		"-q", "100", "-Q", "100", "-s", "1", "-M", m, "-G", strconv.FormatFloat(gamma, 'g', -1, 64),
		"-D", "1", "-z", "uhdr.jpg")
	ultrahdrApp.run(tb, dir, "-m", "1", "-j", "uhdr.jpg", "-f", "meta.cfg", "-o", "0", "-O", "4", "-z", "out.raw")
	md := readUltrahdrConfig(tb, readFile(tb, filepath.Join(dir, "meta.cfg")))
	gm, err := jpeg.Decode(bytes.NewReader(gainMapJPEG(tb, readFile(tb, filepath.Join(dir, "uhdr.jpg")))))
	if err != nil {
		tb.Fatalf("gain map: %v", err)
	}
	return gm, md
}

// The tolerances of TestGainMapGenerateUltrahdrApp.
const (
	// uhdrRangeTol is how far libultrahdr's GainMapMin and GainMapMax
	// may be from gainmap.Generate's, in log2: libultrahdr computes the
	// gains in float32, from luminance coefficients rounded to six
	// digits (kSrgbR and the others in gainmapmath.h), and ultrahdr_app
	// prints the boosts with six significant digits.
	uhdrRangeTol = 1e-4
	// uhdrJPEGTol and uhdrJPEGTolRGB are how many code values the JPEG
	// at quality 100 in which ultrahdr_app stores the gain map moves a
	// sample, single- and multi-channel. Quality 100 still rounds each
	// DCT coefficient to an integer, and image/jpeg's inverse DCT
	// differs from libjpeg-turbo's by a code value here and there (see
	// uhdrMapTol), which together move a sample by up to 2. A
	// multi-channel gain map is also converted to YCbCr and back, with
	// Y, Cb and Cr each rounded and each moved by the DCT, and blue,
	// which is Y + 1.772(Cb − 128), sums those errors to up to 4 code
	// values.
	uhdrJPEGTol    = 2
	uhdrJPEGTolRGB = 4
)

// TestGainMapGenerateUltrahdrApp checks gainmap.Generate against
// libultrahdr's gain map generation, for gain maps of the size of the base
// image, single- and multi-channel, at a gamma of 1 and 2. Each opaque
// corpus image is the SDR rendition, and an HDR rendition is made from it
// by generatePair.
//
// libultrahdr's best-quality preset chooses the range as gainmap.Generate
// does, from the least and greatest gain of the gain map, per channel for
// a multi-channel gain map, but does not widen it to include a gain of
// 1.0, as the specification's limits on the min and max content boost
// require. So gainmap.Generate's range must be libultrahdr's widened to
// include 0, within uhdrRangeTol, and each gain map sample is compared as
// the gain it stands for: gainmap.Generate's sample, give or take the half
// code value of its rounding, is converted to a log2 gain with its own
// metadata and encoded with libultrahdr's, which must give libultrahdr's
// sample within its own rounding and uhdrJPEGTol. Where the ranges are the
// same, that is a difference of at most uhdrJPEGTol + 1 code values.
//
// libultrahdr's offsets are 1e-7 cd/m², which gainmap.Generate is given
// as uhdrOffset. Its HDR capacity is the luminance range of the HDR
// transfer function, 10000/203 for linear input, not that of the content,
// so it is not compared.
//
// A smaller gain map is not compared: libultrahdr makes it from the
// average of the encoded SDR samples over a block, dropping the pixels of
// the base image past the last whole block (samplePixels in
// gainmapmath.cpp and generateGainMap in jpegr.cpp), while gainmap.Generate
// averages linear light over the area of each gain map pixel, which covers
// the whole base image.
func TestGainMapGenerateUltrahdrApp(t *testing.T) {
	ultrahdrApp.resolve(t)
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if !imagetest.Opaque(cs.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		w, h := b.Dx(), b.Dy()
		opaque := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(opaque, opaque.Rect, cs.Image, b.Min, draw.Src)
		for _, multi := range []bool{false, true} {
			sdrRaw, sdr, hdrRaw, hdr := generatePair(opaque, multi)
			for _, gamma := range []float64{1, 2} {
				t.Run(fmt.Sprintf("%s/multi=%v/gamma=%g", cs.Name, multi, gamma), func(t *testing.T) {
					o := gainmap.Options{Scale: 1, MultiChannel: multi, Gamma: gamma, OffsetSDR: uhdrOffset, OffsetHDR: uhdrOffset}
					got, md, err := gainmap.Generate(sdr, hdr, &o)
					if err != nil {
						t.Fatal(err)
					}
					want, wantMD := ultrahdrGenerate(t, sdrRaw, hdrRaw, w, h, multi, gamma)
					for c := range 3 {
						if math.Abs(md.GainMapMin[c]-min(wantMD.GainMapMin[c], 0)) > uhdrRangeTol ||
							math.Abs(md.GainMapMax[c]-max(wantMD.GainMapMax[c], 0)) > uhdrRangeTol {
							t.Errorf("channel %d: range [%.6g, %.6g], libultrahdr [%.6g, %.6g]", c,
								md.GainMapMin[c], md.GainMapMax[c], wantMD.GainMapMin[c], wantMD.GainMapMax[c])
						}
						if wantMD.Gamma[c] != gamma {
							t.Errorf("channel %d: libultrahdr gamma %g, want %g", c, wantMD.Gamma[c], gamma)
						}
					}
					compareGainMaps(t, got, md, want, &wantMD, multi)
				})
			}
		}
	}
}

// compareGainMaps checks every sample of gain map got, with metadata md,
// against the sample of gain map want, with metadata wantMD, as
// TestGainMapGenerateUltrahdrApp describes, and logs the largest
// difference in code values.
func compareGainMaps(t *testing.T, got image.Image, md *gainmap.Metadata, want image.Image, wantMD *gainmap.Metadata, multi bool) {
	t.Helper()
	b := got.Bounds()
	if want.Bounds().Size() != b.Size() {
		t.Fatalf("gain map %v, libultrahdr %v", b, want.Bounds())
	}
	ch, tol := 1, float64(uhdrJPEGTol)
	if multi {
		ch, tol = 3, uhdrJPEGTolRGB
	}
	// toGain converts a code value of gainmap.Generate's to a log2
	// gain, and toCode a log2 gain to libultrahdr's code value before
	// rounding, Ultra HDR v1.1, "Gain map generation".
	toGain := func(v float64, c int) float64 {
		r := math.Pow(min(max(v/255, 0), 1), 1/md.Gamma[c])
		return md.GainMapMin[c] + r*(md.GainMapMax[c]-md.GainMapMin[c])
	}
	toCode := func(g float64, c int) float64 {
		r := (g - wantMD.GainMapMin[c]) / (wantMD.GainMapMax[c] - wantMD.GainMapMin[c])
		return 255 * math.Pow(min(max(r, 0), 1), wantMD.Gamma[c])
	}
	var worst [3]int
	failures := 0
	for y := range b.Dy() {
		for x := range b.Dx() {
			g := color.NRGBAModel.Convert(got.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			gs := [3]float64{float64(g.R), float64(g.G), float64(g.B)}
			for c := range ch {
				var ws float64
				switch m := want.(type) {
				case *image.Gray:
					ws = float64(m.GrayAt(m.Rect.Min.X+x, m.Rect.Min.Y+y).Y)
				case *image.YCbCr:
					ws = math.Round(255 * recoveryAt(m, x, y, c))
				default:
					t.Fatalf("libultrahdr gain map of type %T", want)
				}
				lo := toCode(toGain(gs[c]-0.5, c), c) - 0.5 - tol
				hi := toCode(toGain(gs[c]+0.5, c), c) + 0.5 + tol
				if ws < lo || ws > hi {
					if failures++; failures <= 5 {
						t.Errorf("(%d, %d) channel %d: %v, libultrahdr %v, which must lie in [%.4g, %.4g]", x, y, c, gs[c], ws, lo, hi)
					}
				}
				worst[c] = max(worst[c], int(math.Abs(ws-math.Round(toCode(toGain(gs[c], c), c)))))
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d samples outside their bounds", failures)
	}
	t.Logf("largest difference from libultrahdr in its code values, by channel: %v", worst[:ch])
}

// TestGainMapGenerateApplyUltrahdrApp checks that libultrahdr applies a
// gain map that gainmap.Generate makes with DefaultOptions as
// gainmap.Apply does, so that the metadata it chooses, offsets of 1/64, a
// range that includes 0 and an HDR capacity from the content, mean the
// same to both. The gain map is a quarter of the base image's size and
// single-channel: image/jpeg stores a colour image with subsampled chroma,
// which libjpeg-turbo and image/jpeg upsample differently, as
// TestGainMapUltrahdrApp explains. The base is libultrahdr's linear
// version of the base JPEG, from ultrahdrBase, and the HDR rendition is
// made from it by generatePair's formula; the comparison is that of
// TestGainMapUltrahdrApp.
func TestGainMapGenerateApplyUltrahdrApp(t *testing.T) {
	ultrahdrApp.resolve(t)
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if !imagetest.Opaque(cs.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		t.Run(cs.Name, func(t *testing.T) {
			w, h := b.Dx(), b.Dy()
			opaque := image.NewRGBA(image.Rect(0, 0, w, h))
			draw.Draw(opaque, opaque.Rect, cs.Image, b.Min, draw.Src)
			baseJPEG := encodeJPEG(t, opaque)
			base := ultrahdrBase(t, baseJPEG, w, h)
			hdr := hdrcolor.NewImage(base.Rect, base.Primaries)
			for y := range h {
				for x := range w {
					i := 3 * (y*w + x)
					s := [3]float64{float64(base.Pix[i]), float64(base.Pix[i+1]), float64(base.Pix[i+2])}
					yy := 0.2126*s[0] + 0.7152*s[1] + 0.0722*s[2]
					mn := min(s[0], s[1], s[2])
					l := yy*yy*(3+math.Sin(float64(x)/5+float64(y)/7)) - 1.5*mn*(1-yy)
					for c := range 3 {
						hdr.Pix[i+c] = float32((s[c]+gainmap.DefaultOffset)*math.Exp2(l) - gainmap.DefaultOffset)
					}
				}
			}
			gm, md, err := gainmap.Generate(base, hdr, nil)
			if err != nil {
				t.Fatal(err)
			}
			mapJPEG := encodeJPEG(t, gm)
			decoded, err := jpeg.Decode(bytes.NewReader(mapJPEG))
			if err != nil {
				t.Fatal(err)
			}
			got, err := gainmap.Apply(base, decoded, md, math.Inf(1))
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			want := ultrahdrApply(t, baseJPEG, mapJPEG, md, w, h)
			checkAgainstUltrahdr(t, base, got, decoded, md, want, false)
		})
	}
}
