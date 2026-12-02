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
	"image/draw"
	"image/jpeg"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/ultrahdr"
)

// hdrStops returns how far the HDR rendition got is from want, in stops:
// the mean and the greatest |log2(Y + offset) - log2(Y' + offset)| over the
// pixels, Y being the BT.709 luminance. The luminance is compared rather
// than each channel, because a single-channel gain map gives every channel
// the gain of the luminance, which the offsets shift in a dark channel.
func hdrStops(got, want []float32, offset float64) (mean, worst float64) {
	lum := func(p []float32, i int) float64 {
		return 0.2126*float64(p[i]) + 0.7152*float64(p[i+1]) + 0.0722*float64(p[i+2])
	}
	var sum float64
	for i := 0; i < len(want); i += 3 {
		e := math.Abs(math.Log2(max(lum(got, i), 0)+offset) - math.Log2(max(lum(want, i), 0)+offset))
		sum += e
		worst = max(worst, e)
	}
	return sum / float64(len(want)/3), worst
}

// ultrahdrDecodeHDR decodes an Ultra HDR file with ultrahdr_app to linear
// half floats at full weight, as ultrahdrApply does.
func ultrahdrDecodeHDR(tb testing.TB, file []byte, w, h int) []float32 {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jpg", file)
	ultrahdrApp.run(tb, dir, "-m", "1", "-j", "in.jpg", "-o", "0", "-O", "4", "-z", "out.raw")
	raw := readFile(tb, filepath.Join(dir, "out.raw"))
	if len(raw) != 8*w*h {
		tb.Fatalf("ultrahdr_app wrote %d bytes, want %d", len(raw), 8*w*h)
	}
	out := make([]float32, 3*w*h)
	for i := range w * h {
		for c := range 3 {
			out[3*i+c] = float16(binary.LittleEndian.Uint16(raw[8*i+2*c:]))
		}
	}
	return out
}

// ultrahdrDecodeSDR decodes the primary image of a file with ultrahdr_app,
// which decodes it with libjpeg-turbo, an ordinary JPEG decoder, as RGBA.
func ultrahdrDecodeSDR(tb testing.TB, file []byte, w, h int) *image.RGBA {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.jpg", file)
	ultrahdrApp.run(tb, dir, "-m", "1", "-j", "in.jpg", "-o", "3", "-O", "3", "-z", "out.raw")
	raw := readFile(tb, filepath.Join(dir, "out.raw"))
	if len(raw) != 4*w*h {
		tb.Fatalf("ultrahdr_app wrote %d bytes, want %d", len(raw), 4*w*h)
	}
	return &image.RGBA{Pix: raw, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
}

// The tolerances of TestUltraHDREncodeUltrahdrApp.
const (
	// sdrPSNRFloor is the least PSNR of libjpeg-turbo's decoding of the
	// primary image against image/jpeg's: they differ by the rounding of
	// their inverse DCTs and the upsampling of chroma, which image/jpeg
	// replicates and libjpeg-turbo interpolates, by a few code values at
	// edges of colour.
	sdrPSNRFloor = 35
	// encMeanStops bounds the mean error of the HDR rendition
	// reconstructed from the file, in stops of luminance, against the HDR
	// rendition it was generated from, to catch gross errors rather than
	// measure quality. The error comes from the compression of both
	// images and from the resolution of the gain map, a quarter of the
	// base image's in each direction, which cannot follow the gain within
	// its pixels. It is largest on the illustrations, whose hard edges
	// generatePair's gain follows from pixel to pixel: 0.15 stops for
	// Image.HDR and 0.33 for libultrahdr, whose inverse distance
	// weighting follows them less closely than bilinear sampling. It is
	// below 0.05 on the other images. The greatest error, logged, reaches
	// the range of the gain map at those edges, so it is not bounded.
	encMeanStops = 0.5
)

// TestUltraHDREncodeUltrahdrApp checks the files that ultrahdr.EncodeAll
// writes with libultrahdr, the independent implementation. Each opaque
// corpus image is the SDR rendition, and generatePair makes an HDR
// rendition from it, single- and multi-channel; ultrahdr.GenerateGainMap
// makes the gain map with its default scale, and EncodeAll writes the file
// at quality 95 for both images. Then:
//
//   - ultrahdr_app must read it as an Ultra HDR file, reporting the
//     metadata that ultrahdr.DecodeAll returns, which libultrahdr reads
//     from the ISO 21496-1 metadata;
//   - its decoding of the primary image with libjpeg-turbo must match
//     image/jpeg's within sdrPSNRFloor, so that an ordinary JPEG decoder
//     shows the SDR rendition;
//   - for a single-channel gain map, its HDR rendition must be the one
//     that the specification's formula gives for the gain map that
//     DecodeAll returns, within the tolerances of TestGainMapUltrahdrApp,
//     which checkAgainstUltrahdr applies to libultrahdr's own linear base;
//     a multi-channel gain map has chroma that varies, which libjpeg-turbo
//     and image/jpeg upsample differently, as TestGainMapUltrahdrApp
//     explains, so it is compared with the HDR rendition only, as below;
//   - both its HDR rendition and that of Image.HDR must be within
//     encMeanStops of the HDR rendition the file was generated from, on
//     average. The errors are logged.
func TestUltraHDREncodeUltrahdrApp(t *testing.T) {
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
			t.Run(fmt.Sprintf("%s/multi=%v", cs.Name, multi), func(t *testing.T) {
				_, _, _, target := generatePair(opaque, multi)
				hdr := &ultrahdr.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: ultrahdr.BT709}
				o := ultrahdr.DefaultGainMapOptions()
				o.MultiChannel = multi
				m, err := ultrahdr.GenerateGainMap(opaque, hdr, &o)
				if err != nil {
					t.Fatal(err)
				}
				var buf bytes.Buffer
				if err := ultrahdr.EncodeAll(&buf, m, &ultrahdr.Options{Quality: 95, GainMapQuality: 95}); err != nil {
					t.Fatal(err)
				}
				file := buf.Bytes()
				d, err := ultrahdr.DecodeAll(bytes.NewReader(file))
				if err != nil {
					t.Fatal(err)
				}
				if d.GainMap == nil {
					t.Fatalf("no gain map: %v", d.GainMapError)
				}
				probed := ultrahdrProbe(t, file)
				checkMetadata(t, d.Metadata, &probed, probeTol)

				sdr := ultrahdrDecodeSDR(t, file, w, h)
				if psnr, err := imagetest.PSNR(d.Base, sdr); err != nil || psnr < sdrPSNRFloor {
					t.Errorf("libjpeg-turbo's primary image is at %.1f dB from image/jpeg's (%v)", psnr, err)
				}

				want := ultrahdrDecodeHDR(t, file, w, h)
				md := gainmap.Metadata{
					GainMapMin: d.Metadata.GainMapMin, GainMapMax: d.Metadata.GainMapMax, Gamma: d.Metadata.Gamma,
					OffsetSDR: d.Metadata.OffsetSDR, OffsetHDR: d.Metadata.OffsetHDR,
					HDRCapacityMin: d.Metadata.HDRCapacityMin, HDRCapacityMax: d.Metadata.HDRCapacityMax,
				}
				if !multi {
					primary := file[:len(file)-len(gainMapJPEG(t, file))]
					base := ultrahdrBase(t, primary, w, h)
					applied, err := gainmap.Apply(base, d.GainMap, &md, math.Inf(1))
					if err != nil {
						t.Fatal(err)
					}
					checkAgainstUltrahdr(t, base, applied, d.GainMap, &md, want, false)
				}

				ours, err := d.HDR(math.Inf(1))
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range []struct {
					name string
					pix  []float32
				}{{"libultrahdr", want}, {"Image.HDR", ours.Pix}} {
					mean, worst := hdrStops(r.pix, target.Pix, md.OffsetHDR[0])
					t.Logf("%s: %.4f stops on average, %.3f at worst", r.name, mean, worst)
					if mean > encMeanStops {
						t.Errorf("%s: %.4f stops on average, %.3f at worst, from the HDR rendition", r.name, mean, worst)
					}
				}
			})
		}
	}
}

// ultrahdrTestXMP is an XMP packet with properties of several kinds, in
// an xpacket wrapper, which EncodeAll merges into the packet of the
// primary image of a file with a gain map.
const ultrahdrTestXMP = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/"
    xmp:CreatorTool="manael.org/x/image">
   <dc:title>
    <rdf:Alt>
     <rdf:li xml:lang="x-default">An Ultra HDR title</rdf:li>
    </rdf:Alt>
   </dc:title>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`

// jpegXMP returns the payload of the first APP1 segment of the XMP
// namespace in the JPEG image of file, after the namespace, or nil. It
// reads the marker segments before the first scan, as EncodeAll writes
// them, without fill bytes.
func jpegXMP(tb testing.TB, file []byte) []byte {
	tb.Helper()
	const ns = "http://ns.adobe.com/xap/1.0/\x00"
	for i := 2; i+4 <= len(file) && file[i] == 0xff && file[i+1] != 0xda; {
		n := int(file[i+2])<<8 | int(file[i+3])
		payload := file[i+4 : i+2+n]
		if file[i+1] == 0xe1 && bytes.HasPrefix(payload, []byte(ns)) {
			return payload[len(ns):]
		}
		i += 2 + n
	}
	return nil
}

// TestUltraHDREncodeMetadata encodes an opaque corpus image with
// ultrahdr.EncodeAll, with a gain map that ultrahdr.GenerateGainMap makes
// and without one, and with Exif, XMP and both. ultrahdr_app must still
// read a file with a gain map as an Ultra HDR file, reporting the metadata
// that ultrahdr.DecodeAll returns, and decode its primary image; it reads
// no file without a gain map. cwebp, which reads every file with libjpeg,
// as an ordinary JPEG file, must read the Exif
// byte for byte and the XMP packet that the file holds, as webpmux
// extracts them from the WebP file that it writes: for a file without a
// gain map the XMP as given, and for one with a gain map the packet merged
// with the container's, which holds the caller's values. ultrahdr.DecodeAll
// must return the Exif as given, and the XMP as given or, with a gain
// map, the caller's values without the container's properties.
func TestUltraHDREncodeMetadata(t *testing.T) {
	ultrahdrApp.resolve(t)
	var c imagetest.Case
	for _, cs := range imagetest.Corpus() {
		b := cs.Image.Bounds()
		if imagetest.Opaque(cs.Image) && b.Dx() >= 8 && b.Dy() >= 8 && b.Dx()*b.Dy() <= 256*192 {
			c = cs
			break
		}
	}
	b := c.Image.Bounds()
	w, h := b.Dx(), b.Dy()
	opaque := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(opaque, opaque.Rect, c.Image, b.Min, draw.Src)
	_, _, _, target := generatePair(opaque, false)
	hdr := &ultrahdr.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: ultrahdr.BT709}
	for _, gainMap := range []bool{false, true} {
		for _, mc := range []struct {
			name      string
			exif, xmp []byte
		}{
			{"exif", webpTestExif, nil},
			{"xmp", nil, []byte(ultrahdrTestXMP)},
			{"all", webpTestExif, []byte(ultrahdrTestXMP)},
		} {
			t.Run(fmt.Sprintf("%s/gain-map=%t/%s", c.Name, gainMap, mc.name), func(t *testing.T) {
				m := &ultrahdr.Image{Base: opaque}
				if gainMap {
					var err error
					if m, err = ultrahdr.GenerateGainMap(opaque, hdr, nil); err != nil {
						t.Fatal(err)
					}
				}
				m.Exif, m.XMP = mc.exif, mc.xmp
				var buf bytes.Buffer
				if err := ultrahdr.EncodeAll(&buf, m, &ultrahdr.Options{Quality: 95, GainMapQuality: 95}); err != nil {
					t.Fatal(err)
				}
				file := buf.Bytes()
				d, err := ultrahdr.DecodeAll(bytes.NewReader(file))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(d.Exif, mc.exif) {
					t.Errorf("DecodeAll returned Exif %q, want %q", d.Exif, mc.exif)
				}
				switch {
				case !gainMap && !bytes.Equal(d.XMP, mc.xmp):
					t.Errorf("DecodeAll returned XMP %q, want it as given", d.XMP)
				case gainMap && len(mc.xmp) != 0:
					for _, v := range []string{`="manael.org/x/image"`, ">An Ultra HDR title<"} {
						if !bytes.Contains(d.XMP, []byte(v)) {
							t.Errorf("DecodeAll returned XMP without %s:\n%s", v, d.XMP)
						}
					}
					if bytes.Contains(d.XMP, []byte("hdrgm:")) || bytes.Contains(d.XMP, []byte("Container:")) {
						t.Errorf("DecodeAll returned XMP with the container's properties:\n%s", d.XMP)
					}
				}
				if gainMap {
					if d.GainMap == nil {
						t.Fatalf("no gain map: %v", d.GainMapError)
					}
					probed := ultrahdrProbe(t, file)
					checkMetadata(t, d.Metadata, &probed, probeTol)
					sdr := ultrahdrDecodeSDR(t, file, w, h)
					if psnr, err := imagetest.PSNR(d.Base, sdr); err != nil || psnr < sdrPSNRFloor {
						t.Errorf("libjpeg-turbo's primary image is at %.1f dB from image/jpeg's (%v)", psnr, err)
					}
				}

				xmp := jpegXMP(t, file)
				switch {
				case len(mc.xmp) == 0 && !gainMap:
					xmp = nil
				case !gainMap && !bytes.Equal(xmp, mc.xmp):
					t.Errorf("XMP %q, want it as given", xmp)
				case gainMap && len(mc.xmp) != 0:
					for _, v := range []string{`hdrgm:Version="1.0"`, "Container:Directory", `="manael.org/x/image"`, ">An Ultra HDR title<"} {
						if !bytes.Contains(xmp, []byte(v)) {
							t.Errorf("merged XMP has no %s:\n%s", v, xmp)
						}
					}
				}
				dir := t.TempDir()
				writeFile(t, dir, "in.jpg", file)
				cwebp.run(t, dir, "-quiet", "-metadata", "exif,xmp", "-o", "out.webp", "--", "in.jpg")
				checkWebPMuxMetadata(t, readFile(t, filepath.Join(dir, "out.webp")), nil, mc.exif, xmp)
			})
		}
	}
}

// BenchmarkUltraHDREncode measures ultrahdr.GenerateGainMap followed by
// ultrahdr.EncodeAll, and ultrahdr_app encoding the same SDR and HDR
// renditions, on the opaque images of the benchmark corpus, with an HDR
// rendition from generatePair. Both write a single-channel gain map of a
// quarter of the base image's width and height. Besides the metrics of
// imagetest.ReportCompression for the primary image, which image/jpeg
// decodes, it reports the error of the HDR rendition that Image.HDR
// reconstructs at full weight from the file, in stops of luminance as
// hdrStops measures it: "stops-mean" and "stops-max". The time of
// ultrahdr_app includes starting its process and reading and writing
// files.
func BenchmarkUltraHDREncode(b *testing.B) {
	type enc struct {
		name   string
		encode func(b *testing.B, sdr *image.RGBA, sdrRaw, hdrRaw []byte, hdr *ultrahdr.LinearImage) func() []byte
	}
	ours := func(o *ultrahdr.Options) func(*testing.B, *image.RGBA, []byte, []byte, *ultrahdr.LinearImage) func() []byte {
		return func(b *testing.B, sdr *image.RGBA, _, _ []byte, hdr *ultrahdr.LinearImage) func() []byte {
			var buf bytes.Buffer
			return func() []byte {
				m, err := ultrahdr.GenerateGainMap(sdr, hdr, nil)
				if err != nil {
					b.Fatal(err)
				}
				buf.Reset()
				if err := ultrahdr.EncodeAll(&buf, m, o); err != nil {
					b.Fatal(err)
				}
				return buf.Bytes()
			}
		}
	}
	tool := func(q, gq string) func(*testing.B, *image.RGBA, []byte, []byte, *ultrahdr.LinearImage) func() []byte {
		return func(b *testing.B, sdr *image.RGBA, sdrRaw, hdrRaw []byte, _ *ultrahdr.LinearImage) func() []byte {
			dir := b.TempDir()
			writeFile(b, dir, "sdr.raw", sdrRaw)
			writeFile(b, dir, "hdr.raw", hdrRaw)
			w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
			return func() []byte {
				ultrahdrApp.run(b, dir, "-m", "0", "-y", "sdr.raw", "-b", "3", "-c", "0",
					"-p", "hdr.raw", "-a", "4", "-t", "0", "-C", "0",
					"-w", strconv.Itoa(w), "-h", strconv.Itoa(h),
					"-q", q, "-Q", gq, "-s", "4", "-M", "0", "-z", "uhdr.jpg")
				return readFile(b, filepath.Join(dir, "uhdr.jpg"))
			}
		}
	}
	encs := []enc{
		{"ultrahdr", ours(nil)},
		{"ultrahdr-q90", ours(&ultrahdr.Options{Quality: 90, GainMapQuality: 90})},
		{"ultrahdr_app-q75-Q85", tool("75", "85")},
		{"ultrahdr_app-q90-Q90", tool("90", "90")},
	}
	for _, e := range encs {
		for _, c := range benchCorpus() {
			if !imagetest.Opaque(c.Image) {
				continue
			}
			b.Run(e.name+"/"+c.Name, func(b *testing.B) {
				if strings.HasPrefix(e.name, "ultrahdr_app") {
					ultrahdrApp.resolve(b)
				}
				bb := c.Image.Bounds()
				w, h := bb.Dx(), bb.Dy()
				sdr := image.NewRGBA(image.Rect(0, 0, w, h))
				draw.Draw(sdr, sdr.Rect, c.Image, bb.Min, draw.Src)
				sdrRaw, _, hdrRaw, target := generatePair(sdr, false)
				hdr := &ultrahdr.LinearImage{Pix: target.Pix, Stride: target.Stride, Rect: target.Rect, Primaries: ultrahdr.BT709}
				encode := e.encode(b, sdr, sdrRaw, hdrRaw, hdr)
				var data []byte
				b.ReportAllocs()
				for b.Loop() {
					data = encode()
				}
				data = bytes.Clone(data)
				base, err := jpeg.Decode(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				imagetest.ReportCompression(b, sdr, len(data), base)
				d, err := ultrahdr.DecodeAll(bytes.NewReader(data))
				if err != nil || d.GainMap == nil {
					b.Fatalf("DecodeAll: %v %v", err, d.GainMapError)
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
