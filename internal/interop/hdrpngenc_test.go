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
	"fmt"
	"image"
	"image/draw"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/hdrpng"
)

// hdrpngPixFmt returns the FFmpeg rawvideo pixel format of the samples of
// m, as hdrpng.Decode returns them, which FFmpeg's png decoder also
// decodes the file to.
func hdrpngPixFmt(tb testing.TB, m image.Image) string {
	tb.Helper()
	switch m.(type) {
	case *image.Gray:
		return "gray"
	case *image.Gray16:
		return "gray16be"
	case *image.RGBA:
		return "rgb24"
	case *image.NRGBA:
		return "rgba"
	case *image.RGBA64:
		return "rgb48be"
	case *image.NRGBA64:
		return "rgba64be"
	}
	tb.Fatalf("no pixel format for %T", m)
	return ""
}

// TestHDRPNGEncodeToFFmpeg checks the files that hdrpng.Encode writes
// against FFmpeg's png decoder, for the corpus images as greyscale and
// truecolour, at 8 and 16 bits, and with each colour description of
// hdrColors and a cLLI chunk: FFmpeg must decode the samples that
// hdrpng.Decode returns, and the file that FFmpeg writes from what it
// read must carry the same cICP or sRGB chunk and light levels, as
// TestHDRPNGFromFFmpeg checks the other way.
func TestHDRPNGEncodeToFFmpeg(t *testing.T) {
	clli := &hdrpng.ContentLightLevel{MaxCLL: 1000 * 10000, MaxFALL: 400 * 10000}
	for _, c := range hdrpngImages(t) {
		b := c.Image.Bounds()
		for name, dst := range map[string]draw.Image{
			"gray": image.NewGray(b), "gray16": image.NewGray16(b),
			"nrgba": image.NewNRGBA(b), "nrgba64": image.NewNRGBA64(b),
		} {
			draw.Draw(dst, b, c.Image, b.Min, draw.Src)
			for _, hc := range hdrColors {
				t.Run(c.Name+"/"+name+"/"+hc.name, func(t *testing.T) {
					m := &hdrpng.Image{Pixels: dst, Color: hdrpng.Color{CICP: hc.cicp}}
					if hc.srgb {
						ri := hdrpng.Perceptual
						m.Color.SRGB = &ri
					} else {
						m.Color.ContentLightLevel = clli
					}
					checkFFmpegReads(t, m)
				})
			}
		}
	}
}

// checkFFmpegReads writes m with hdrpng.Encode and checks that FFmpeg
// decodes the samples that hdrpng.Decode returns, and writes back the
// cICP, sRGB and cLLI chunks of m from what it read.
func checkFFmpegReads(t *testing.T, m *hdrpng.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := hdrpng.Encode(&buf, m, nil); err != nil {
		t.Fatal(err)
	}
	got, err := hdrpng.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, dir, "in.png", buf.Bytes())
	pixFmt := hdrpngPixFmt(t, got.Pixels)
	ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "in.png", "-f", "rawvideo", "-pix_fmt", pixFmt, "dec.raw")
	if !bytes.Equal(readFile(t, filepath.Join(dir, "dec.raw")), rawFrame(got.Pixels, pixFmt)) {
		t.Errorf("FFmpeg decodes other samples than hdrpng.Decode's %T", got.Pixels)
	}
	ffmpeg.run(t, dir, "-hide_banner", "-loglevel", "error", "-i", "in.png", "-frames:v", "1", "out.png")
	out, err := hdrpng.Decode(bytes.NewReader(readFile(t, filepath.Join(dir, "out.png"))))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Color.CICP, m.Color.CICP) || (out.Color.SRGB != nil) != (m.Color.SRGB != nil) ||
		!reflect.DeepEqual(out.Color.ContentLightLevel, m.Color.ContentLightLevel) {
		t.Errorf("FFmpeg read cICP %+v, sRGB %v and cLLI %+v, want %+v, %v and %+v",
			out.Color.CICP, out.Color.SRGB, out.Color.ContentLightLevel, m.Color.CICP, m.Color.SRGB, m.Color.ContentLightLevel)
	}
}

// TestHDRPNGEncodeLinear checks the HDR images that LinearImage.PQImage
// and HLGImage make, in each of their primaries, from the linear
// rendition of a corpus image brightened beyond SDR white, against
// FFmpeg as TestHDRPNGEncodeToFFmpeg does.
func TestHDRPNGEncodeLinear(t *testing.T) {
	for _, c := range hdrpngImages(t) {
		b := c.Image.Bounds()
		src := image.NewNRGBA(b)
		draw.Draw(src, b, c.Image, b.Min, draw.Src)
		for _, p := range []hdrpng.Primaries{hdrpng.BT709, hdrpng.DisplayP3, hdrpng.BT2100} {
			for _, tf := range []hdrpng.Transfer{hdrpng.TransferPQ, hdrpng.TransferHLG} {
				t.Run(c.Name+"/"+p.String()+"/"+tf.String(), func(t *testing.T) {
					sdr := &hdrpng.Image{Pixels: src}
					l, err := sdr.Linear(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
					if err != nil {
						t.Fatal(err)
					}
					for i := range l.Pix {
						l.Pix[i] *= 4
					}
					if err := l.ConvertPrimaries(p); err != nil {
						t.Fatal(err)
					}
					var m *hdrpng.Image
					if tf == hdrpng.TransferPQ {
						m, _, err = l.PQImage(hdrpng.ReferenceWhite)
					} else {
						m, _, err = l.HLGImage(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
					}
					if err != nil {
						t.Fatal(err)
					}
					checkFFmpegReads(t, m)
				})
			}
		}
	}
}

// TestHDRPNGEncodeMetadata encodes the corpus images as greyscale and
// truecolour with alpha, at 8 and 16 bits, without colour chunks and with
// a PQ cICP chunk, and with each set of metadata of webpMetadataCases,
// the ICC profile named "ICC profile". FFmpeg must read the ICC profile
// byte for byte when there is no cICP chunk; with one, it takes the cICP
// chunk in precedence, as PNG Third Edition, Section 4.3, Table 1, has
// it, and drops the profile. cwebp, which reads the file with libpng, must
// read the Exif and XMP, as webpmux extracts them from the WebP file that
// it writes; libpng checks the header of an ICC profile, which the test
// profile does not have, so cwebp is not given it. FFmpeg must decode the
// samples that hdrpng.Decode returns and read back the colour chunks, as
// checkFFmpegReads checks.
func TestHDRPNGEncodeMetadata(t *testing.T) {
	pq := &hdrpng.CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}
	for _, c := range hdrpngImages(t) {
		b := c.Image.Bounds()
		for name, dst := range map[string]draw.Image{
			"gray": image.NewGray(b), "gray16": image.NewGray16(b),
			"nrgba": image.NewNRGBA(b), "nrgba64": image.NewNRGBA64(b),
		} {
			draw.Draw(dst, b, c.Image, b.Min, draw.Src)
			for _, cicp := range []*hdrpng.CICP{nil, pq} {
				for _, mc := range webpMetadataCases {
					t.Run(fmt.Sprintf("%s/%s/cicp=%v/%s", c.Name, name, cicp != nil, mc.name), func(t *testing.T) {
						m := &hdrpng.Image{Pixels: dst, Color: hdrpng.Color{CICP: cicp}, Exif: mc.exif, XMP: mc.xmp}
						if mc.icc != nil {
							m.Color.ICCProfileName, m.Color.ICCProfile = "ICC profile", mc.icc
						}
						var buf bytes.Buffer
						if err := hdrpng.Encode(&buf, m, nil); err != nil {
							t.Fatal(err)
						}
						data := buf.Bytes()
						if got := ffmpegICCProfile(t, data, "image2"); cicp == nil && !bytes.Equal(got, mc.icc) {
							t.Errorf("FFmpeg read the ICC profile %q, want %q", got, mc.icc)
						}
						dir := t.TempDir()
						writeFile(t, dir, "in.png", data)
						cwebp.run(t, dir, "-quiet", "-lossless", "-metadata", "exif,xmp", "-o", "out.webp", "--", "in.png")
						checkWebPMuxMetadata(t, readFile(t, filepath.Join(dir, "out.webp")), nil, mc.exif, mc.xmp)
						checkFFmpegReads(t, m)
					})
				}
			}
		}
	}
}
