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
	"image"
	"testing"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
)

// webpDecoders are the Go WebP decoders checked against dwebp.
// golang.org/x/image/webp is a control: it is independent of this module,
// so a failure that it shares with this module's decoder points at the test
// rather than at the decoder.
var webpDecoders = []decoder{
	{name: "x-image-webp", decode: xwebp.Decode},
	// manael.org/x/image/webp.Decode is added here once it exists.
}

// webpEncoder is an encoder whose output dwebp decodes.
type webpEncoder struct {
	name     string
	lossless bool
	// opaqueOnly marks an encoder that codes colour only, which is checked
	// on the opaque images of the corpus.
	opaqueOnly bool
	encode     func(testing.TB, image.Image) []byte
}

// encodeVP8WebP encodes m with the internal/vp8 encoder at quality and
// wraps the frame in the simple lossy file format, RFC 9649, Section 2.5,
// until manael.org/x/image/webp.Encode exists. The encoder codes colour
// only.
func encodeVP8WebP(tb testing.TB, m image.Image, quality int) []byte {
	tb.Helper()
	frame, err := vp8.Encode(m, quality)
	if err != nil {
		tb.Fatal(err)
	}
	var buf bytes.Buffer
	chunk := riff.Chunk{ID: riff.FourCC{'V', 'P', '8', ' '}, Data: [][]byte{frame}}
	if err := riff.WriteForm(&buf, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{chunk}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// webpEncoders are the encoders whose output is checked. cwebp is a control
// that shows the thresholds are reachable, and the stored VP8L fixture
// checks the lossless path until manael.org/x/image/webp.Encode exists, as
// the internal/vp8 encoder does the lossy one.
var webpEncoders = []webpEncoder{
	{name: "stored-vp8l-fixture", lossless: true, encode: func(tb testing.TB, m image.Image) []byte {
		var buf bytes.Buffer
		if err := encodeStoredWebP(&buf, m); err != nil {
			tb.Fatal(err)
		}
		return buf.Bytes()
	}},
	{name: "cwebp-q75", encode: func(tb testing.TB, m image.Image) []byte {
		return cwebpEncode(tb, m, "-q", "75")
	}},
	{name: "vp8-q75", opaqueOnly: true, encode: func(tb testing.TB, m image.Image) []byte {
		return encodeVP8WebP(tb, m, 75)
	}},
}

// The lowest quality accepted from a lossy encoder at quality 75. The
// floors catch gross errors, not weak compression, which is the
// benchmarks' job. PSNR is the main check: swapped or lost chroma and
// pixels displaced by two columns each fall below 22 dB on several corpus
// images, while cwebp's lowest is about 24.6 dB, on illustrations whose
// 1-pixel chroma detail 4:2:0 subsampling cannot keep. SSIM, at about 0.89
// for cwebp on the grainy photos, adds a loose check on structure.
const (
	minLossyPSNR = 22
	minLossySSIM = 0.80
)

// checkLossyQuality checks decoded, a lossy encoding of src, against the
// floors above.
func checkLossyQuality(t *testing.T, src, decoded image.Image) {
	t.Helper()
	psnr, err := imagetest.PSNR(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if psnr < minLossyPSNR {
		t.Errorf("PSNR %.2f dB, want at least %d dB", psnr, minLossyPSNR)
	}
	ssim, err := imagetest.SSIM(src, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if ssim < minLossySSIM {
		t.Errorf("SSIM %.4f, want at least %.2f", ssim, minLossySSIM)
	}
}

func TestReferenceVersions(t *testing.T) {
	for _, rt := range []*refTool{cwebp, dwebp, avifenc, avifdec} {
		t.Run(rt.name, func(t *testing.T) {
			t.Logf("%s", rt.resolve(t))
		})
	}
}

func TestParseVersion(t *testing.T) {
	for out, want := range map[string]string{
		"1.6.0\n":                       "1.6.0",
		"1.6.0\nlibsharpyuv: 0.4.2\n":   "1.6.0",
		"WebP Decoder version: 1.6.0\n": "1.6.0",
		"Version: 1.4.2 (dav1d [dec]:1.5.1, aom [enc/dec]:v3.12.1)\nlibyuv : available (1909)\n": "1.4.2",
		"no version": "",
	} {
		if got := parseVersion([]byte(out)); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

// TestWebPDecodeReference decodes cwebp output with each Go decoder and
// compares it with dwebp's. Lossless pixels must be identical, and must
// equal the source, since cwebp is given -exact. Lossy output is compared
// as Y, U and V planes, which RFC 6386 defines exactly, and as alpha, which
// cwebp codes losslessly by default; RGB is not compared, because the
// conversion from YUV is not part of the format.
func TestWebPDecodeReference(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Run("lossless", func(t *testing.T) {
				data := cwebpEncode(t, c.Image, "-lossless", "-exact")
				ref := dwebpDecode(t, data)
				if d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Fatalf("dwebp output against the source: %v %v", d, err)
				}
				for _, dec := range webpDecoders {
					got, err := decodeSafely(dec, data)
					if err != nil {
						t.Errorf("%s: %v", dec.name, err)
						continue
					}
					if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("%s against dwebp: %v %v", dec.name, d, err)
					}
				}
			})
			t.Run("lossy", func(t *testing.T) {
				data := cwebpEncode(t, c.Image, "-q", "75")
				b := c.Image.Bounds()
				refYUV := dwebpDecodeYUV(t, data, b.Dx(), b.Dy())
				refRGBA := dwebpDecode(t, data)
				for _, dec := range webpDecoders {
					got, err := decodeSafely(dec, data)
					if err != nil {
						t.Errorf("%s: %v", dec.name, err)
						continue
					}
					checkLossyPlanes(t, dec.name, got, refYUV, refRGBA)
				}
			})
		})
	}
}

// checkLossyPlanes compares a Go decoder's lossy output, which must be
// *image.YCbCr or *image.NYCbCrA, with dwebp's planes and alpha.
func checkLossyPlanes(t *testing.T, name string, got image.Image, refYUV *image.YCbCr, refRGBA image.Image) {
	t.Helper()
	var ycc *image.YCbCr
	switch m := got.(type) {
	case *image.YCbCr:
		ycc = m
	case *image.NYCbCrA:
		ycc = &m.YCbCr
	default:
		t.Errorf("%s returned %T, want *image.YCbCr or *image.NYCbCrA", name, got)
		return
	}
	if err := imagetest.CompareYCbCr(ycc, refYUV); err != nil {
		t.Errorf("%s planes against dwebp: %v", name, err)
	}
	d, err := imagetest.Compare(got, refRGBA, imagetest.CompareOptions{})
	if err != nil {
		t.Errorf("%s: %v", name, err)
	} else if d.MaxDelta[3] != 0 {
		t.Errorf("%s alpha against dwebp differs by up to %d", name, d.MaxDelta[3])
	}
}

// TestWebPEncode decodes the output of each encoder with dwebp and with
// each Go decoder. Lossless output must reproduce the source, except for
// colour under alpha 0. Lossy output must pass checkLossyQuality, keep
// alpha exactly, and decode to the same planes in every decoder.
func TestWebPEncode(t *testing.T) {
	for _, enc := range webpEncoders {
		t.Run(enc.name, func(t *testing.T) {
			for _, c := range imagetest.Corpus() {
				t.Run(c.Name, func(t *testing.T) {
					if enc.opaqueOnly && !imagetest.Opaque(c.Image) {
						t.Skip("the encoder codes colour only")
					}
					data := enc.encode(t, c.Image)
					ref := dwebpDecode(t, data)
					d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true})
					if err != nil {
						t.Fatal(err)
					}
					if enc.lossless {
						if d.Mismatched != 0 {
							t.Errorf("dwebp output against the source: %v", d)
						}
						for _, dec := range webpDecoders {
							got, err := decodeSafely(dec, data)
							if err != nil {
								t.Errorf("%s: %v", dec.name, err)
							} else if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
								t.Errorf("%s against dwebp: %v %v", dec.name, d, err)
							}
						}
						return
					}

					if d.MaxDelta[3] != 0 {
						t.Errorf("alpha differs from the source by up to %d", d.MaxDelta[3])
					}
					checkLossyQuality(t, c.Image, ref)
					b := c.Image.Bounds()
					refYUV := dwebpDecodeYUV(t, data, b.Dx(), b.Dy())
					for _, dec := range webpDecoders {
						got, err := decodeSafely(dec, data)
						if err != nil {
							t.Errorf("%s: %v", dec.name, err)
							continue
						}
						checkLossyPlanes(t, dec.name, got, refYUV, ref)
					}
				})
			}
		})
	}
}

// TestWebPMalformed feeds truncated and corrupted reference files to each
// Go decoder, which must return, with or without an error, and not panic.
func TestWebPMalformed(t *testing.T) {
	var src image.Image
	var alpha image.Image
	for _, c := range imagetest.Corpus() {
		switch c.Name {
		case "photo-rgba":
			src = c.Image
		case "alpha-binary":
			alpha = c.Image
		}
	}
	inputs := map[string][]byte{
		"lossy":          cwebpEncode(t, src, "-q", "75"),
		"lossy-alpha":    cwebpEncode(t, alpha, "-q", "75"),
		"lossless":       cwebpEncode(t, src, "-lossless"),
		"lossless-alpha": cwebpEncode(t, alpha, "-lossless"),
	}
	for name, data := range inputs {
		t.Run(name, func(t *testing.T) {
			variants := append(imagetest.Truncations(data), imagetest.Mutations(data, 1, 200)...)
			for _, dec := range webpDecoders {
				for i, v := range variants {
					if _, err := decodeSafely(dec, v); isFault(err) {
						t.Errorf("%s, variant %d (%d bytes): %v", dec.name, i, len(v), err)
					}
				}
			}
		})
	}
}
