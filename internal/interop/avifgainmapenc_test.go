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
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"math"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/png"
	"manael.org/x/image/ultrahdr"
)

// gainMapEncCorpus returns the opaque corpus images that the gain map
// encoding tests take, at least 8 pixels wide and high and at most 256 ×
// 192, converted to *image.RGBA at the origin.
func gainMapEncCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if !imagetest.Opaque(c.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 256*192 {
			continue
		}
		m := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(m, m.Rect, c.Image, b.Min, draw.Src)
		cs = append(cs, imagetest.Case{Name: c.Name, Image: m})
	}
	return cs
}

// TestAVIFEncodeGainMap checks the files that avif.EncodeGainMap writes
// from the gain map that avif.GenerateGainMap makes, single- and
// multi-channel, for each opaque corpus image and an HDR rendition that
// generatePair makes from it, at quality 95 for both images:
//
//   - avifdec, which does not apply a gain map, must decode the primary
//     image as the SDR rendition: the Y′CbCr planes of the *image.YCbCr
//     that avif.Decode returns, exactly, since the AV1 specification
//     defines the decoded samples bit for bit, and the colour description
//     that GenerateGainMap gives it;
//   - avifgainmaputil must read the gain map and its metadata as
//     avif.DecodeGainMap returns them, and tonemap must apply it as
//     GainMapImage.HDR does, as checkAVIFGainMap checks;
//   - the HDR rendition that GainMapImage.HDR reconstructs must be within
//     encMeanStops of the HDR rendition it was generated from, on average.
//     The errors are logged.
func TestAVIFEncodeGainMap(t *testing.T) {
	avifgainmaputil.resolve(t)
	for _, c := range gainMapEncCorpus() {
		sdr := c.Image.(*image.RGBA)
		for _, multi := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/multi=%v", c.Name, multi), func(t *testing.T) {
				_, _, _, target := generatePair(sdr, multi)
				hdr := &avif.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: avif.BT709}
				o := avif.DefaultGainMapOptions()
				o.MultiChannel = multi
				m, err := avif.GenerateGainMap(sdr, hdr, &o)
				if err != nil {
					t.Fatal(err)
				}
				var buf bytes.Buffer
				if err := avif.EncodeGainMap(&buf, m, &avif.Options{Quality: 95, GainMapQuality: 95}); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()

				base, err := avif.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if d := planeDistance(base, avifdecDecodeY4M(t, data)); d != 0 {
					t.Errorf("avifdec's primary image: %d from avif.Decode's planes, want 0", d)
				}
				if info := avifdecColorInfo(t, data); info.cicp != m.Color.CICP || info.icc != 0 {
					t.Errorf("avifdec --info reports %+v and an ICC profile of %d bytes, want %+v and none", info.cicp, info.icc, m.Color.CICP)
				}

				checkAVIFGainMap(t, data)

				d, err := avif.DecodeGainMap(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				got, err := d.HDR(math.Inf(1))
				if err != nil {
					t.Fatal(err)
				}
				mean, worst := hdrStops(got.Pix, target.Pix, d.Metadata.OffsetHDR[0])
				t.Logf("HDR rendition: %.4f stops on average, %.3f at worst", mean, worst)
				if mean > encMeanStops {
					t.Errorf("HDR rendition: %.4f stops on average, %.3f at worst, from the one it was generated from", mean, worst)
				}
			})
		}
	}
}

// The tolerances of TestAVIFEncodeGainMapConvert.
const (
	// avifConvertPSNR is the least PSNR of the base image and the gain
	// map of an AVIF file converted from an Ultra HDR JPEG file, at
	// quality 95, against those that image/jpeg decodes from the JPEG
	// file, to catch gross errors such as a colour description that the
	// conversion changes. convert decodes the JPEG images with
	// libjpeg-turbo, which differs from image/jpeg as sdrPSNRFloor
	// describes, and comes closest to it, at 35.6 dB, on the base image
	// of an illustration; EncodeGainMap reaches 44 dB.
	avifConvertPSNR = 35
	// avifConvertStops bounds how much further from the HDR rendition of
	// the JPEG file, on average, the HDR rendition of the file that
	// avif.EncodeGainMap converts it to is than that of the file that
	// avifgainmaputil convert does, in stops of luminance. The two
	// encoders compress differently; EncodeGainMap is at most 0.005
	// stops further, and closer on some images.
	avifConvertStops = 0.02
	// avifConvertMetadataTol bounds the difference of the metadata of the
	// two files, relative to the value or absolute below 1: libavif
	// converts the decimal values of the hdrgm XMP to fractions,
	// avif.EncodeGainMap the values that ultrahdr.DecodeAll reads from
	// the fractions of the ISO 21496-1 metadata, and both come to the
	// same fractions within the last bit of a float64.
	avifConvertMetadataTol = 1e-9
)

// ultrahdrToAVIF returns the AVIF gain map image that holds what
// ultrahdr.DecodeAll returns for an Ultra HDR file, as avifgainmaputil
// convert converts it: the base image in sRGB with the primaries of the
// file, BT.709 when it names none, and the alternate rendition in those
// primaries with the transfer characteristics of PQ, with the gain map
// applied in the colour space of the base image, as Ultra HDR applies it.
func ultrahdrToAVIF(u *ultrahdr.Image) *avif.GainMapImage {
	cp := map[ultrahdr.Primaries]uint16{ultrahdr.BT709: 1, ultrahdr.DisplayP3: 12, ultrahdr.BT2100: 9}[u.Primaries]
	if cp == 0 {
		cp = 1
	}
	m := &avif.GainMapImage{
		Base:      u.Base,
		Color:     avif.Color{CICP: avif.CICP{ColorPrimaries: cp, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true}, ICCProfile: u.ICCProfile},
		Exif:      u.Exif,
		XMP:       u.XMP,
		GainMap:   u.GainMap,
		Alternate: avif.Color{CICP: avif.CICP{ColorPrimaries: cp, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	}
	if md := u.Metadata; md != nil {
		m.Metadata = &avif.GainMapMetadata{
			GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
			OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
			HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
			UseBaseColorSpace: true,
		}
	}
	return m
}

// TestAVIFEncodeGainMapConvert converts Ultra HDR JPEG files to AVIF with
// ultrahdr.DecodeAll and avif.EncodeGainMap, as ultrahdrToAVIF does, and
// with avifgainmaputil convert, at quality 95 for both images, and
// compares the two as checkAVIFConvert does. The JPEG files are those
// that ultrahdr.EncodeAll writes, with the hdrgm XMP that convert reads,
// from the gain map that ultrahdr.GenerateGainMap makes, single- and
// multi-channel, for each opaque corpus image and an HDR rendition that
// generatePair makes from it. The file that EncodeGainMap writes is then
// checked as checkAVIFGainMap checks it.
//
// convert reads the hdrgm XMP with libxml2, which the prebuilt
// avifgainmaputil of the libavif release is built without, so the test
// is skipped with it; TestAVIFEncodeGainMapConvertFixture compares with a
// file that convert wrote instead.
func TestAVIFEncodeGainMapConvert(t *testing.T) {
	avifgainmaputil.resolve(t)
	for _, c := range gainMapEncCorpus() {
		sdr := c.Image.(*image.RGBA)
		for _, multi := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/multi=%v", c.Name, multi), func(t *testing.T) {
				_, _, _, target := generatePair(sdr, multi)
				hdr := &ultrahdr.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: ultrahdr.BT709}
				o := ultrahdr.DefaultGainMapOptions()
				o.MultiChannel = multi
				um, err := ultrahdr.GenerateGainMap(sdr, hdr, &o)
				if err != nil {
					t.Fatal(err)
				}
				var jpg bytes.Buffer
				if err := ultrahdr.EncodeAll(&jpg, um, &ultrahdr.Options{Quality: 95, GainMapQuality: 95}); err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				writeFile(t, dir, "in.jpg", jpg.Bytes())
				if _, err := avifgainmaputil.tryRun(t, dir, "convert", "in.jpg", "out.avif", "-q", "95", "--qgain-map", "95", "-y", "420", "-d", "8", "-s", "6"); err != nil {
					if strings.Contains(err.Error(), "not built with libxml2") {
						t.Skipf("avifgainmaputil cannot convert JPEG files: %v", err)
					}
					t.Fatal(err)
				}
				ours := checkAVIFConvert(t, jpg.Bytes(), readFile(t, filepath.Join(dir, "out.avif")), 95, false)
				checkAVIFGainMap(t, ours)
			})
		}
	}
}

// TestAVIFEncodeGainMapConvertFixture converts uhdr-xmp.jpg, which
// THIRD_PARTY.md describes and the test writes again, to AVIF with
// ultrahdr.DecodeAll and avif.EncodeGainMap, without its ICC profile, at
// quality 60 for both images, and compares the file with
// avif/testdata/gainmap-ultrahdr.avif, which avifgainmaputil convert
// wrote from it with --ignore-profile at the same qualities, as
// checkAVIFConvert does, so that the conversion is compared with convert
// wherever the tests run.
func TestAVIFEncodeGainMapConvertFixture(t *testing.T) {
	src, err := ultrahdr.DecodeAll(bytes.NewReader(readFile(t, filepath.Join("..", "..", "ultrahdr", "testdata", "single-channel.jpg"))))
	if err != nil {
		t.Fatal(err)
	}
	var jpg bytes.Buffer
	if err := ultrahdr.EncodeAll(&jpg, src, &ultrahdr.Options{Quality: 90, GainMapQuality: 90}); err != nil {
		t.Fatal(err)
	}
	const want = "6dba4e4e754c0c856fc134931edbcfb3113155e29a2b2758f3308de33e6d554e"
	if got := fmt.Sprintf("%x", sha256.Sum256(jpg.Bytes())); got != want {
		t.Fatalf("uhdr-xmp.jpg of SHA-256 %s, want %s", got, want)
	}
	theirs := readFile(t, filepath.Join("..", "..", "avif", "testdata", "gainmap-ultrahdr.avif"))
	checkAVIFConvert(t, jpg.Bytes(), theirs, 60, true)
}

// checkAVIFConvert converts jpg, an Ultra HDR JPEG file, to AVIF with
// ultrahdr.DecodeAll and avif.EncodeGainMap at quality for both images,
// as ultrahdrToAVIF does and without the ICC profile if ignoreProfile,
// and returns the file. avif.DecodeGainMap must read it and theirs, the
// file that avifgainmaputil convert wrote from jpg at the same quality,
// with
//
//   - the colour primaries and transfer characteristics of the base
//     image and of the alternate rendition that convert writes;
//   - the metadata that convert writes, within avifConvertMetadataTol;
//   - a base image and a gain map with a PSNR of at least
//     avifConvertPSNR against those of the JPEG file;
//   - an HDR rendition that GainMapImage.HDR reconstructs no further than
//     avifConvertStops more, on average, from that of the JPEG file than
//     that of convert's file.
func checkAVIFConvert(t *testing.T, jpg, theirs []byte, quality int, ignoreProfile bool) []byte {
	t.Helper()
	u, err := ultrahdr.DecodeAll(bytes.NewReader(jpg))
	if err != nil || u.GainMap == nil {
		t.Fatalf("DecodeAll: %v, %v", err, u.GainMapError)
	}
	want, err := u.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	m := ultrahdrToAVIF(u)
	if ignoreProfile {
		m.Color.ICCProfile = nil
	}
	var buf bytes.Buffer
	if err := avif.EncodeGainMap(&buf, m, &avif.Options{Quality: quality, GainMapQuality: quality}); err != nil {
		t.Fatal(err)
	}
	ours := buf.Bytes()

	var meanStops [2]float64
	var d [2]*avif.GainMapImage
	for i, data := range [][]byte{ours, theirs} {
		name := []string{"EncodeGainMap", "convert"}[i]
		g, err := avif.DecodeGainMap(bytes.NewReader(data))
		if err != nil || g.GainMap == nil {
			t.Fatalf("%s: DecodeGainMap: %v, %v", name, err, g.GainMapError)
		}
		d[i] = g
		if psnr, err := imagetest.PSNR(u.Base, g.Base); err != nil || psnr < avifConvertPSNR {
			t.Errorf("%s: base image at %.1f dB from the JPEG file's (%v)", name, psnr, err)
		}
		if psnr, err := imagetest.PSNR(u.GainMap, g.GainMap); err != nil || psnr < avifConvertPSNR {
			t.Errorf("%s: gain map at %.1f dB from the JPEG file's (%v)", name, psnr, err)
		}
		got, err := g.HDR(math.Inf(1))
		if err != nil {
			t.Fatal(err)
		}
		var worst float64
		meanStops[i], worst = hdrStops(got.Pix, want.Pix, u.Metadata.OffsetHDR[0])
		t.Logf("%s: %d bytes, HDR rendition %.4f stops from the JPEG file's on average, %.3f at worst", name, len(data), meanStops[i], worst)
	}
	if meanStops[0] > meanStops[1]+avifConvertStops {
		t.Errorf("HDR rendition %.4f stops from the JPEG file's on average, convert's %.4f", meanStops[0], meanStops[1])
	}
	if !sameCICP(d[0].Color.CICP, d[1].Color.CICP) || !sameCICP(d[0].Alternate.CICP, d[1].Alternate.CICP) {
		t.Errorf("colour descriptions %+v and %+v, convert's %+v and %+v", d[0].Color.CICP, d[0].Alternate.CICP, d[1].Color.CICP, d[1].Alternate.CICP)
	}
	checkConvertMetadata(t, d[0].Metadata, d[1].Metadata)
	return ours
}

// sameCICP reports whether a and b describe the same colour primaries and
// transfer characteristics. The matrix coefficients and range describe the
// coding of the samples, which each encoder chooses.
func sameCICP(a, b avif.CICP) bool {
	return a.ColorPrimaries == b.ColorPrimaries && a.TransferCharacteristics == b.TransferCharacteristics
}

// checkConvertMetadata checks the metadata of the file that EncodeGainMap
// writes against that of the file convert writes, within
// avifConvertMetadataTol.
func checkConvertMetadata(t *testing.T, got, want *avif.GainMapMetadata) {
	t.Helper()
	close := func(a, b float64) bool { return math.Abs(a-b) <= avifConvertMetadataTol*max(1, math.Abs(b)) }
	ok := got.UseBaseColorSpace == want.UseBaseColorSpace && close(got.HDRCapacityMin, want.HDRCapacityMin) && close(got.HDRCapacityMax, want.HDRCapacityMax)
	for c := range 3 {
		ok = ok && close(got.GainMapMin[c], want.GainMapMin[c]) && close(got.GainMapMax[c], want.GainMapMax[c]) &&
			close(got.Gamma[c], want.Gamma[c]) && close(got.OffsetSDR[c], want.OffsetSDR[c]) && close(got.OffsetHDR[c], want.OffsetHDR[c])
	}
	if !ok {
		t.Errorf("metadata %+v, convert's %+v", got, want)
	}
}

// BenchmarkAVIFEncodeGainMap compares avif.GenerateGainMap and
// avif.EncodeGainMap with avifgainmaputil combine, which takes the
// renditions as PNG files, on the opaque images of the benchmark corpus,
// with an HDR rendition from generatePair brightened by one stop, as
// writeHDRInputPNG brightens it, since combine writes a gain map that is
// never applied for an HDR rendition nowhere brighter than SDR white, as
// checkAVIFGainMap describes, which the dark images would otherwise be.
// combine still writes such a gain map for two of the darkest images,
// whose results it then skips.
// Both write a single-channel
// 8-bit gain map of a quarter of the base image's width and height, and an
// 8-bit 4:2:0 base image, combine at its default speed on GOMAXPROCS
// threads, as avifBenchEncoders runs avifenc. Besides the metrics of
// imagetest.ReportCompression for the primary image, which avif.Decode
// decodes, it reports the error of the HDR rendition that
// GainMapImage.HDR reconstructs at full weight from the file, in stops of
// luminance as hdrStops measures it: "stops-mean" and "stops-max". The
// time of combine includes starting its process and reading and writing
// files.
func BenchmarkAVIFEncodeGainMap(b *testing.B) {
	type enc struct {
		name   string
		encode func(b *testing.B, sdr *image.RGBA, target *hdrcolor.Image) func() []byte
	}
	ours := func(o *avif.Options) func(*testing.B, *image.RGBA, *hdrcolor.Image) func() []byte {
		return func(b *testing.B, sdr *image.RGBA, target *hdrcolor.Image) func() []byte {
			hdr := &avif.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: avif.BT709}
			var buf bytes.Buffer
			return func() []byte {
				m, err := avif.GenerateGainMap(sdr, hdr, nil)
				if err != nil {
					b.Fatal(err)
				}
				buf.Reset()
				if err := avif.EncodeGainMap(&buf, m, o); err != nil {
					b.Fatal(err)
				}
				return buf.Bytes()
			}
		}
	}
	tool := func(q string) func(*testing.B, *image.RGBA, *hdrcolor.Image) func() []byte {
		return func(b *testing.B, sdr *image.RGBA, target *hdrcolor.Image) func() []byte {
			dir := b.TempDir()
			writeInputPNG(b, dir, "sdr.png", sdr)
			writePQPNG(b, dir, "hdr.png", target, png.BT709)
			threads := strconv.Itoa(runtime.GOMAXPROCS(0))
			return func() []byte {
				avifgainmaputil.run(b, dir, "combine", "sdr.png", "hdr.png", "out.avif", "-q", q, "--qgain-map", q,
					"-y", "420", "-d", "8", "--yuv-gain-map", "400", "--depth-gain-map", "8", "--downscaling", "4", "-s", "6", "-j", threads)
				return readFile(b, filepath.Join(dir, "out.avif"))
			}
		}
	}
	encs := []enc{
		{"avif-q75", ours(nil)},
		{"avif-q90", ours(&avif.Options{Quality: 90, GainMapQuality: 90})},
		{"avifgainmaputil-q75", tool("75")},
		{"avifgainmaputil-q90", tool("90")},
	}
	for _, e := range encs {
		for _, c := range benchCorpus() {
			if !imagetest.Opaque(c.Image) {
				continue
			}
			b.Run(e.name+"/"+c.Name, func(b *testing.B) {
				if strings.HasPrefix(e.name, "avifgainmaputil") {
					avifgainmaputil.resolve(b)
				}
				bb := c.Image.Bounds()
				sdr := image.NewRGBA(image.Rect(0, 0, bb.Dx(), bb.Dy()))
				draw.Draw(sdr, sdr.Rect, c.Image, bb.Min, draw.Src)
				_, _, _, target := generatePair(sdr, false)
				for i := range target.Pix {
					target.Pix[i] *= 2
				}
				encode := e.encode(b, sdr, target)
				var data []byte
				b.ReportAllocs()
				for b.Loop() {
					data = encode()
				}
				data = bytes.Clone(data)
				base, err := avif.Decode(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				imagetest.ReportCompression(b, sdr, len(data), base)
				d, err := avif.DecodeGainMap(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				if d.GainMap == nil {
					if !strings.HasPrefix(e.name, "avifgainmaputil") {
						b.Fatalf("no gain map: %v", d.GainMapError)
					}
					b.Skipf("combine wrote a gain map that is never applied: %v", d.GainMapError)
				}
				got, err := d.HDR(math.Inf(1))
				if err != nil {
					b.Fatal(err)
				}
				mean, worst := hdrStops(got.Pix, target.Pix, gainmap.DefaultOffset)
				b.ReportMetric(mean, "stops-mean")
				b.ReportMetric(worst, "stops-max")
			})
		}
	}
}
