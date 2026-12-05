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
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
	"manael.org/x/image/png"
)

// writeHDRInputPNG writes the HDR rendition that generatePair makes from
// m with multi set, a gain different for each channel, brightened by one
// stop, so that most images reach above SDR white, to dir/name as the
// 16-bit PNG of PQ that png.LinearImage.PQImage encodes with
// hdrcolor.ReferenceWhite, in the primaries p, to which it is converted
// from those of BT.709. avifgainmaputil combine reads it, with its cICP
// chunk, as the alternate image of the SDR one that writeInputPNG writes
// from m.
func writeHDRInputPNG(tb testing.TB, dir, name string, m image.Image, p png.Primaries) string {
	tb.Helper()
	b := m.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, m, b.Min, draw.Src)
	_, _, _, hdr := generatePair(rgba, true)
	for i := range hdr.Pix {
		hdr.Pix[i] *= 2
	}
	if p == png.BT2100 {
		if err := hdrcolor.ConvertPrimaries(hdr, hdrcolor.BT2100); err != nil {
			tb.Fatal(err)
		}
	}
	return writePQPNG(tb, dir, name, hdr, p)
}

// writePQPNG writes hdr, linear light in the primaries p, to dir/name as
// the 16-bit PNG of PQ that png.LinearImage.PQImage encodes with
// hdrcolor.ReferenceWhite, with its cICP chunk.
func writePQPNG(tb testing.TB, dir, name string, hdr *hdrcolor.Image, p png.Primaries) string {
	tb.Helper()
	lin := &png.LinearImage{Pix: hdr.Pix, Stride: hdr.Stride, Rect: hdr.Rect, Primaries: p}
	pq, _, err := lin.PQImage(hdrcolor.ReferenceWhite)
	if err != nil {
		tb.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.EncodeHDR(&buf, pq, nil); err != nil {
		tb.Fatal(err)
	}
	return writeFile(tb, dir, name, buf.Bytes())
}

// avifGainMapVariants are the avifgainmaputil combine settings that
// TestAVIFDecodeGainMap writes the corpus with: gain maps in 4:2:0,
// monochrome and 4:4:4, the default of combine, of the size of the base
// image and downscaled, at 8, 10 and 12 bits, and from an HDR rendition in
// the primaries of BT.2100, for which libavif applies the gain map in the
// colour space of the alternate rendition. The base image is 8-bit 4:2:0.
var avifGainMapVariants = []struct {
	name      string
	primaries png.Primaries
	args      []string
}{
	{"420", png.BT709, []string{"--yuv-gain-map", "420"}},
	{"400", png.BT709, []string{"--yuv-gain-map", "400"}},
	{"420-downscaled", png.BT709, []string{"--yuv-gain-map", "420", "--downscaling", "2"}},
	{"400-downscaled-10bit", png.BT709, []string{"--yuv-gain-map", "400", "--downscaling", "3", "--depth-gain-map", "10"}},
	{"444", png.BT709, []string{"--yuv-gain-map", "444"}},
	{"444-downscaled-12bit", png.BT709, []string{"--yuv-gain-map", "444", "--downscaling", "2", "--depth-gain-map", "12"}},
	{"bt2100-420", png.BT2100, []string{"--yuv-gain-map", "420"}},
	{"bt2100-444-10bit", png.BT2100, []string{"--yuv-gain-map", "444", "--depth-gain-map", "10"}},
}

// TestAVIFDecodeGainMap writes each opaque corpus image with
// avifgainmaputil combine, from the image and the HDR rendition that
// writeHDRInputPNG makes of it, in each of avifGainMapVariants, and as a
// grid of two tiles where MIAF allows one, and checks each file as
// checkAVIFGainMap does.
func TestAVIFDecodeGainMap(t *testing.T) {
	avifgainmaputil.resolve(t)
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if !imagetest.Opaque(c.Image) || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		variants := avifGainMapVariants
		if b.Dx() >= 128 && b.Dx()%4 == 0 && b.Dy() >= 64 && b.Dy()%2 == 0 {
			variants = append(variants[:len(variants):len(variants)], struct {
				name      string
				primaries png.Primaries
				args      []string
			}{"grid", png.BT709, []string{"--yuv-gain-map", "420", "--grid", "2x1"}})
		}
		for _, v := range variants {
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				dir := t.TempDir()
				writeInputPNG(t, dir, "sdr.png", c.Image)
				writeHDRInputPNG(t, dir, "hdr.png", c.Image, v.primaries)
				args := append([]string{"combine", "sdr.png", "hdr.png", "out.avif", "-s", "10", "-q", "75", "--qgain-map", "75", "-d", "8", "-y", "420"}, v.args...)
				avifgainmaputil.run(t, dir, args...)
				checkAVIFGainMap(t, readFile(t, filepath.Join(dir, "out.avif")))
			})
		}
	}
}

// checkAVIFGainMap checks what avif.DecodeGainMap returns for data, a
// file with a gain map that the package applies, against avifgainmaputil:
//
//   - The base image is the image that avif.Decode returns.
//   - The gain map is the image that ycbcr.ToHDRImage converts the planes
//     to that avifgainmaputil extractgainmap writes as Y4M, as
//     avif.DecodeHDR would read them as the primary image.
//   - The metadata is that which avifgainmaputil printmetadata prints.
//   - GainMapImage.HDR, at half the headroom of the alternate rendition
//     and in full, lies within the bounds of checkAVIFGainMapHDR of what
//     avifgainmaputil tonemap writes.
func checkAVIFGainMap(t *testing.T, data []byte) {
	t.Helper()
	g, err := avif.DecodeGainMap(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeGainMap: %v", err)
	}
	base, err := avif.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := sameImage(g.Base, base); err != nil {
		t.Errorf("base image against Decode: %v", err)
	}

	dir := t.TempDir()
	writeFile(t, dir, "in.avif", data)
	if g.GainMapError != nil || g.GainMap == nil {
		// libavif writes an alternate headroom of 0, the base headroom,
		// when the HDR rendition is nowhere brighter than SDR white, and
		// then never applies the gain map (avifGetGainMapWeight in
		// src/gainmap.c); its metadata is invalid here.
		out := string(avifgainmaputil.run(t, dir, "printmetadata", "in.avif"))
		var fe avif.FormatError
		if !errors.As(g.GainMapError, &fe) || g.GainMap != nil || g.Metadata != nil || !avifSameHeadrooms(t, out) {
			t.Fatalf("GainMapError %v with gain map %T, want a gain map or the FormatError for the headrooms of:\n%s", g.GainMapError, g.GainMap, out)
		}
		t.Logf("no gain map: %v", g.GainMapError)
		return
	}
	avifgainmaputil.run(t, dir, "extractgainmap", "in.avif", "gainmap.y4m")
	if err := sameImage(g.GainMap, gainMapPlanesToImage(t, data, readFile(t, filepath.Join(dir, "gainmap.y4m")))); err != nil {
		t.Errorf("gain map against extractgainmap: %v", err)
	}

	checkAVIFGainMapMetadata(t, g.Metadata, string(avifgainmaputil.run(t, dir, "printmetadata", "in.avif")))

	md := g.Metadata
	for _, h := range []struct {
		name     string
		headroom float64 // the headroom given to tonemap
		boost    float64 // the max display boost given to HDR
	}{
		{"half", math.Round(md.HDRCapacityMax*8) / 16, math.Exp2(math.Round(md.HDRCapacityMax*8) / 16)},
		{"full", math.Ceil(md.HDRCapacityMax) + 1, math.Inf(1)},
	} {
		t.Run(h.name, func(t *testing.T) {
			got, err := g.HDR(h.boost)
			if err != nil {
				t.Fatalf("HDR: %v", err)
			}
			cp := map[avif.Primaries]int{avif.BT709: 1, avif.DisplayP3: 12, avif.BT2100: 9}[got.Primaries]
			out := fmt.Sprintf("tonemap-%s.y4m", h.name)
			avifgainmaputil.run(t, dir, "tonemap", "in.avif", out, "--headroom", strconv.FormatFloat(h.headroom, 'g', -1, 64),
				"--cicp-output", fmt.Sprintf("%d/16/0", cp), "-y", "444", "-d", "12")
			checkAVIFGainMapHDR(t, g, got, h.boost, readY4MRGB12(t, readFile(t, filepath.Join(dir, out))))
		})
	}
}

// gainMapPlanesToImage converts the planes of the gain map of data that
// extractgainmap writes as Y4M as avif.DecodeGainMap does: by
// ycbcr.ToHDRImage, with the colour description that ycbcr.Describe
// chooses from the sequence header of the gain map image and its 'colr'
// property.
func gainMapPlanesToImage(tb testing.TB, data, y4m []byte) image.Image {
	tb.Helper()
	f, err := heif.Read(bytes.NewReader(data), heif.WithGainMap)
	if err != nil {
		tb.Fatal(err)
	}
	if f.GainMap == nil {
		tb.Fatalf("heif.Read found no gain map: %v", f.GainMapError)
	}
	m := &f.GainMap.Image
	cc := sequenceHeader(tb, itemData(m)).ColorConfig
	var colr *ycbcr.Description
	if n := m.Color; n != nil {
		colr = &ycbcr.Description{ColourPrimaries: n.ColourPrimaries, TransferCharacteristics: n.TransferCharacteristics, MatrixCoefficients: n.MatrixCoefficients, FullRange: n.FullRange}
	}
	d := ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	gm, err := ycbcr.ToHDRImage(readY4MPlanes(tb, y4m), d, nil, false)
	if err != nil {
		tb.Fatal(err)
	}
	return gm
}

// fractionRE matches a value that printmetadata prints, as the fraction
// that the file stores.
var fractionRE = regexp.MustCompile(`\(as fraction: (-?\d+)/(\d+)\)`)

// checkAVIFGainMapMetadata checks md against the output of printmetadata.
// libavif 1.4.2 prints the red value of each per-channel field three
// times (FormatFractions in apps/avifgainmaputil/printmetadata_command.cc
// passes it the array, not each element), so only the red channel is
// compared; GainMapImage.HDR, which checkAVIFGainMapHDR compares with
// tonemap, uses the others.
func checkAVIFGainMapMetadata(t *testing.T, md *avif.GainMapMetadata, out string) {
	t.Helper()
	want := map[string]float64{
		"Base headroom":      md.HDRCapacityMin,
		"Alternate headroom": md.HDRCapacityMax,
		"Gain Map Min":       md.GainMapMin[0],
		"Gain Map Max":       md.GainMapMax[0],
		"Base Offset":        md.OffsetSDR[0],
		"Alternate Offset":   md.OffsetHDR[0],
		"Gain Map Gamma":     md.Gamma[0],
	}
	seen := 0
	for line := range strings.Lines(out) {
		label, rest, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "* "), ":")
		if !ok {
			continue
		}
		if label == "Use Base Color Space" {
			seen++
			if got := strings.TrimSpace(rest) == "True"; got != md.UseBaseColorSpace {
				t.Errorf("UseBaseColorSpace %t, printmetadata %q", md.UseBaseColorSpace, strings.TrimSpace(rest))
			}
			continue
		}
		v, ok := want[label]
		if !ok {
			continue
		}
		m := fractionRE.FindStringSubmatch(rest)
		if m == nil {
			t.Fatalf("printmetadata line %q has no fraction", line)
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		d, _ := strconv.ParseUint(m[2], 10, 64)
		seen++
		if lib := float64(n) / float64(d); lib != v {
			t.Errorf("%s %g, printmetadata %g (%s/%s)", label, v, lib, m[1], m[2])
		}
	}
	if seen != len(want)+1 {
		t.Errorf("printmetadata printed %d of the %d values compared:\n%s", seen, len(want)+1, out)
	}
}

// avifSameHeadrooms reports whether printmetadata printed the same base
// and alternate headroom.
func avifSameHeadrooms(tb testing.TB, out string) bool {
	tb.Helper()
	var headrooms []string
	for line := range strings.Lines(out) {
		if strings.Contains(line, "headroom:") {
			m := fractionRE.FindStringSubmatch(line)
			if m == nil {
				tb.Fatalf("printmetadata line %q has no fraction", line)
			}
			n, _ := strconv.ParseInt(m[1], 10, 64)
			d, _ := strconv.ParseUint(m[2], 10, 64)
			headrooms = append(headrooms, strconv.FormatFloat(float64(n)/float64(d), 'g', -1, 64))
		}
	}
	return len(headrooms) == 2 && headrooms[0] == headrooms[1]
}

// readY4MRGB12 returns the samples of the 12-bit 4:4:4 Y4M frame that
// tonemap writes with the identity matrix, --cicp-output P/16/0, whose
// planes are green, blue and red (ITU-T H.273, Table 4, MatrixCoefficients
// 0), as red, green and blue code values for each pixel in turn.
func readY4MRGB12(tb testing.TB, raw []byte) []uint16 {
	tb.Helper()
	header, rest, ok := bytes.Cut(raw, []byte("\n"))
	frame, pix, ok2 := bytes.Cut(rest, []byte("\n"))
	if !ok || !ok2 || !bytes.HasPrefix(header, []byte("YUV4MPEG2 ")) || !bytes.HasPrefix(frame, []byte("FRAME")) {
		tb.Fatalf("tonemap wrote no Y4M frame: %q", raw[:min(len(raw), 80)])
	}
	var w, h int
	for _, f := range strings.Fields(string(header))[1:] {
		var err error
		switch {
		case f[0] == 'W':
			w, err = strconv.Atoi(f[1:])
		case f[0] == 'H':
			h, err = strconv.Atoi(f[1:])
		case f[0] == 'C' && f != "C444p12":
			tb.Fatalf("Y4M colour space %s, want C444p12", f)
		}
		if err != nil {
			tb.Fatalf("Y4M header %q: %v", header, err)
		}
	}
	n := w * h
	if len(pix) != 3*2*n {
		tb.Fatalf("Y4M frame of %d bytes, want %d for %dx%d", len(pix), 6*n, w, h)
	}
	rgb := make([]uint16, 3*n)
	for i := range n {
		at := func(plane int) uint16 { return uint16(pix[2*(plane*n+i)]) | uint16(pix[2*(plane*n+i)+1])<<8 }
		rgb[3*i], rgb[3*i+1], rgb[3*i+2] = at(2), at(0), at(1)
	}
	return rgb
}

// The tolerances of checkAVIFGainMapHDR, from how libavif computes and
// stores its result (avifRGBImageApplyGainMap in src/gainmap.c).
const (
	// avifGainBaseTol covers libavif's conversion of the base image to
	// 8-bit RGB, through libyuv's fixed-point arithmetic, against
	// image.YCbCr's, in code values; the chroma that libyuv interpolates
	// is covered by the chroma samples around the pixel.
	avifGainBaseTol = 1.5
	// avifGainMapTol covers the same for the gain map image, which
	// libavif converts to RGB of its bit depth before taking a recovery
	// value from it, while gainmap.Apply converts *image.YCbCr without
	// rounding, as a recovery value.
	avifGainMapTol = 1.5 / 255
	// avifGainRelTol covers libavif's float32 arithmetic, proportional to
	// the result.
	avifGainRelTol = 1e-4
	// avifGainPQTol is the rounding of the result to 12-bit PQ, half a
	// code value, and float32 rounding in libavif's PQ curve, as a
	// fraction of the PQ signal.
	avifGainPQTol = 0.5/4095 + 1e-5
)

// checkAVIFGainMapHDR checks got, which g.HDR returned for boost, against
// lib, the code values of what tonemap wrote for the same weight as 12-bit
// PQ in the same primaries.
//
// The two cannot agree exactly, so each sample of both must lie in an
// interval that the formula of Ultra HDR v1.1, "Use the gain map to
// create the adapted HDR rendition", gives for the values that either
// could have read:
//
//   - The base image. libavif converts it to RGB with chroma that libyuv
//     interpolates, image.YCbCr with the chroma sample of the pixel, so
//     the base sample is bounded by those that the luma sample of the
//     pixel and the chroma samples around it give, widened by
//     avifGainBaseTol.
//   - The gain map. libavif scales a smaller gain map to the size of the
//     base image with libyuv, gainmap.Apply samples it bilinearly at pixel
//     centres; both combine the gain map samples around the pixel, so the
//     recovery value is bounded by those that the samples within one of
//     either position give, and their chroma as above, widened by
//     avifGainMapTol. A gain map of the size of the base image is not
//     scaled, so its range is that of the sample itself.
//   - The primaries. Where the gain map is applied in the colour space of
//     the alternate rendition, the bounds of the base sample are
//     converted to it by interval arithmetic.
//
// The result is monotonic in the base sample and in the recovery value, so
// the bounds of the interval are the formula at the ends of those ranges,
// widened by avifGainRelTol, and those of the 12-bit PQ of libavif's
// result by avifGainPQTol as well. The largest difference, in PQ code
// values, is logged.
func checkAVIFGainMapHDR(t *testing.T, g *avif.GainMapImage, got *avif.LinearImage, boost float64, lib []uint16) {
	t.Helper()
	b := g.Base.Bounds()
	w, h := b.Dx(), b.Dy()
	if got.Rect.Dx() != w || got.Rect.Dy() != h || len(lib) != 3*w*h {
		t.Fatalf("HDR of %v and tonemap of %d samples, want %dx%d", got.Rect, len(lib), w, h)
	}
	md := g.Metadata
	weight := 1.0
	if !math.IsInf(boost, 1) {
		weight = min(max((math.Log2(boost)-md.HDRCapacityMin)/(md.HDRCapacityMax-md.HDRCapacityMin), 0), 1)
	}
	basePrimaries, _, err := g.Color.Space()
	if err != nil {
		t.Fatal(err)
	}
	conv := primariesMatrix(t, basePrimaries, got.Primaries)
	gb := g.GainMap.Bounds()
	mw, mh := gb.Dx(), gb.Dy()
	// span returns the gain map samples along one axis that either
	// filter can combine for pixel i of n, with m samples.
	span := func(i, n, m int) (int, int) {
		if m == n {
			return i, i
		}
		u := (float64(i)+0.5)*float64(m)/float64(n) - 0.5
		return max(int(math.Floor(u))-1, 0), min(int(math.Ceil(u))+1, m-1)
	}
	pq := func(v float64) float64 {
		return hdrcolor.LuminanceToPQ(min(max(v, 0)*hdrcolor.ReferenceWhite, 10000))
	}
	worst := 0.0
	var wx, wy, wc int
	failures := 0
	for y := range h {
		my0, my1 := span(y, h, mh)
		for x := range w {
			mx0, mx1 := span(x, w, mw)
			blo, bhi := codeRange(g.Base, b.Min.X+x, b.Min.Y+y, b.Min.X+x, b.Min.Y+y)
			var linLo, linHi [3]float64
			for c := range 3 {
				linLo[c] = hdrcolor.SRGBToLinear(max(blo[c]-avifGainBaseTol, 0) / 255)
				linHi[c] = hdrcolor.SRGBToLinear(min(bhi[c]+avifGainBaseTol, 255) / 255)
			}
			linLo, linHi = conv.apply(linLo, linHi)
			rlo, rhi := codeRange(g.GainMap, gb.Min.X+mx0, gb.Min.Y+my0, gb.Min.X+mx1, gb.Min.Y+my1)
			gr, gg, gbl := got.RGB(got.Rect.Min.X+x, got.Rect.Min.Y+y)
			ours := [3]float64{float64(gr), float64(gg), float64(gbl)}
			for c := range 3 {
				mc := c
				if rlo[1] < 0 { // single channel
					mc = 0
				}
				scale := codeScale(g.GainMap)
				r0 := min(max(rlo[mc]/scale-avifGainMapTol, 0), 1)
				r1 := min(max(rhi[mc]/scale+avifGainMapTol, 0), 1)
				f := func(base, r float64) float64 {
					l := math.Pow(r, 1/md.Gamma[c])
					return (base+md.OffsetSDR[c])*math.Exp2(weight*(md.GainMapMin[c]*(1-l)+md.GainMapMax[c]*l)) - md.OffsetHDR[c]
				}
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, bv := range []float64{linLo[c], linHi[c]} {
					for _, rv := range []float64{r0, r1} {
						v := f(bv, rv)
						lo, hi = min(lo, v), max(hi, v)
					}
				}
				lo -= avifGainRelTol * math.Abs(lo)
				hi += avifGainRelTol * math.Abs(hi)
				if ours[c] < lo || ours[c] > hi {
					t.Fatalf("(%d, %d) channel %d: HDR %g outside its own bounds [%g, %g]", x, y, c, ours[c], lo, hi)
				}
				v := float64(lib[3*(y*w+x)+c]) / 4095
				if v < pq(lo)-avifGainPQTol || v > pq(hi)+avifGainPQTol {
					if failures++; failures <= 5 {
						t.Errorf("(%d, %d) channel %d: tonemap PQ %g, HDR %g, bounds [%g, %g]", x, y, c, v, pq(ours[c]), pq(lo), pq(hi))
					}
				}
				if d := math.Abs(v-pq(ours[c])) * 4095; d > worst {
					worst, wx, wy, wc = d, x, y, c
				}
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d samples outside their bounds", failures)
	}
	t.Logf("largest difference from tonemap: %.3g 12-bit PQ code values, at (%d, %d) channel %d", worst, wx, wy, wc)
}

// codeScale returns the largest code value of the samples of m, as
// codeRange returns them.
func codeScale(m image.Image) float64 {
	if _, ok := m.(*image.Gray16); ok {
		return 65535
	}
	if _, ok := m.(*image.RGBA64); ok {
		return 65535
	}
	return 255
}

// codeRange returns the least and greatest red, green and blue code values
// that the pixels of m in the rectangle from (x0, y0) to (x1, y1)
// inclusive can convert to, whatever the chroma samples they are given
// from those around them. For an *image.YCbCr, which the base image and
// 8-bit colour gain maps are, they are those of the conversion of JFIF,
// ITU-T T.871, Section 7, from the extremes of the luma samples in the
// rectangle and of the chroma samples within one of it. For a
// single-channel image the green bounds are -1, and the red ones those of
// its samples.
func codeRange(m image.Image, x0, y0, x1, y1 int) (lo, hi [3]float64) {
	lo = [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi = [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	b := m.Bounds()
	switch m := m.(type) {
	case *image.Gray:
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				v := float64(m.GrayAt(x, y).Y)
				lo[0], hi[0] = min(lo[0], v), max(hi[0], v)
			}
		}
		lo[1] = -1
	case *image.Gray16:
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				v := float64(m.Gray16At(x, y).Y)
				lo[0], hi[0] = min(lo[0], v), max(hi[0], v)
			}
		}
		lo[1] = -1
	case *image.YCbCr:
		ylo, yhi := math.Inf(1), math.Inf(-1)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				v := float64(m.Y[m.YOffset(x, y)])
				ylo, yhi = min(ylo, v), max(yhi, v)
			}
		}
		cblo, cbhi, crlo, crhi := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for y := max(y0-2, b.Min.Y); y <= min(y1+2, b.Max.Y-1); y++ {
			for x := max(x0-2, b.Min.X); x <= min(x1+2, b.Max.X-1); x++ {
				i := m.COffset(x, y)
				cb, cr := float64(m.Cb[i])-128, float64(m.Cr[i])-128
				cblo, cbhi, crlo, crhi = min(cblo, cb), max(cbhi, cb), min(crlo, cr), max(crhi, cr)
			}
		}
		lo = [3]float64{ylo + 1.402*crlo, ylo - 0.344136*cbhi - 0.714136*crhi, ylo + 1.772*cblo}
		hi = [3]float64{yhi + 1.402*crhi, yhi - 0.344136*cblo - 0.714136*crlo, yhi + 1.772*cbhi}
		for c := range 3 {
			lo[c], hi[c] = min(max(lo[c], 0), 255), min(max(hi[c], 0), 255)
		}
	default:
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				r, g, bl, _ := m.At(x, y).RGBA()
				for c, v := range [3]uint32{r, g, bl} {
					f := float64(v) / 257
					lo[c], hi[c] = min(lo[c], f), max(hi[c], f)
				}
			}
		}
	}
	return lo, hi
}

// rgbMatrix is the conversion of linear RGB from one set of primaries to
// another, column by column.
type rgbMatrix [3][3]float64

// primariesMatrix returns the conversion from the primaries from to to,
// as hdrcolor.ConvertPrimaries converts an image of the three unit
// vectors.
func primariesMatrix(tb testing.TB, from, to avif.Primaries) rgbMatrix {
	tb.Helper()
	m := hdrcolor.NewImage(image.Rect(0, 0, 3, 1), hdrcolor.Primaries(from))
	m.SetRGB(0, 0, 1, 0, 0)
	m.SetRGB(1, 0, 0, 1, 0)
	m.SetRGB(2, 0, 0, 0, 1)
	if from != to {
		if err := hdrcolor.ConvertPrimaries(m, hdrcolor.Primaries(to)); err != nil {
			tb.Fatal(err)
		}
	}
	var a rgbMatrix
	for k := range 3 {
		r, g, b := m.RGB(k, 0)
		a[k] = [3]float64{float64(r), float64(g), float64(b)}
	}
	return a
}

// apply returns the bounds of the converted values of each value within
// lo and hi.
func (a rgbMatrix) apply(lo, hi [3]float64) (outLo, outHi [3]float64) {
	for c := range 3 {
		for k := range 3 {
			v := a[k][c]
			if v >= 0 {
				outLo[c] += v * lo[k]
				outHi[c] += v * hi[k]
			} else {
				outLo[c] += v * hi[k]
				outHi[c] += v * lo[k]
			}
		}
	}
	return outLo, outHi
}
