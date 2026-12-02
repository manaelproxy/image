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
	"image/color"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/webp"
)

// webpDecoders are the Go WebP decoders checked against dwebp, and
// compared by the benchmarks. golang.org/x/image/webp is a control: it is
// independent of this module, so a failure that it shares with this
// module's decoder points at the test rather than at the decoder.
var webpDecoders = []decoder{
	{name: "x-image-webp", decode: xwebp.Decode},
	{name: "webp", decode: webp.Decode},
}

// webpEncoder is an encoder whose output dwebp decodes.
type webpEncoder struct {
	name     string
	lossless bool
	// exact requires lossless output to keep the colour of fully
	// transparent pixels too.
	exact  bool
	encode func(testing.TB, image.Image) []byte
}

// encodeWebP encodes m with manael.org/x/image/webp.Encode and o.
func encodeWebP(tb testing.TB, m image.Image, o *webp.Options) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := webp.Encode(&buf, m, o); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// webpEncoders are the encoders whose output is checked. cwebp is a control
// that shows the thresholds are reachable, and the stored VP8L fixture
// checks the harness with a trivial bitstream.
var webpEncoders = []webpEncoder{
	{name: "webp-lossless", lossless: true, exact: true, encode: func(tb testing.TB, m image.Image) []byte {
		return encodeWebP(tb, m, &webp.Options{Lossless: true})
	}},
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
	{name: "webp-q75", encode: func(tb testing.TB, m image.Image) []byte {
		return encodeWebP(tb, m, &webp.Options{Quality: 75})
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
	for _, rt := range []*refTool{cwebp, dwebp, img2webp, webpmux, animDump, avifenc, avifdec, cjxl, djxl, jxlinfo} {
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
		"[no output file specified]   [0 frames, 0 bytes].\nWebP Encoder version: 1.6.0\nWebP Mux version: 1.6.0\n": "1.6.0",
		"Version: 1.4.2 (dav1d [dec]:1.5.1, aom [enc/dec]:v3.12.1)\nlibyuv : available (1909)\n":                    "1.4.2",
		"cjxl v0.13.0 5a7da83 [_AVX2_,SSE4,SSE2] {Clang 21.1.8}\nCopyright (c) the JPEG XL Project\n":               "0.13.0",
		"no version": "",
	} {
		if got := parseVersion([]byte(out)); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

// TestWebPDecodeReference decodes cwebp output with each Go decoder,
// lossless output also with the VP8L decoder and lossy output with the VP8
// and ALPH decoders, and compares it with dwebp's. Lossless pixels must be
// identical, and must equal the source, since cwebp is given -exact.
// Lossy output is compared as Y, U and V planes, which RFC 6386 defines
// exactly, and as alpha, which cwebp codes losslessly by default; RGB is
// not compared, because the conversion from YUV is not part of the format.
func TestWebPDecodeReference(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Run("lossless", func(t *testing.T) {
				data := cwebpEncode(t, c.Image, "-lossless", "-exact")
				ref := dwebpDecode(t, data)
				if d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Fatalf("dwebp output against the source: %v %v", d, err)
				}
				for _, dec := range losslessDecoders {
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
				for _, dec := range lossyDecoders {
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
// each Go decoder. Lossless output must reproduce the source, including
// colour under alpha 0 when the encoder is exact. Lossy output must pass
// checkLossyQuality, keep alpha exactly, and decode to the same planes in
// every decoder.
func TestWebPEncode(t *testing.T) {
	for _, enc := range webpEncoders {
		t.Run(enc.name, func(t *testing.T) {
			for _, c := range imagetest.Corpus() {
				t.Run(c.Name, func(t *testing.T) {
					data := enc.encode(t, c.Image)
					ref := dwebpDecode(t, data)
					d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: !enc.exact})
					if err != nil {
						t.Fatal(err)
					}
					if enc.lossless {
						if d.Mismatched != 0 {
							t.Errorf("dwebp output against the source: %v", d)
						}
						for _, dec := range losslessDecoders {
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

// TestVP8LEncodeEdgeCases decodes, with dwebp and each Go decoder, VP8L
// output for images that exercise the encoder's special cases beyond the
// corpus: every pixel bundling width of the color indexing transform with
// partly filled bundles, the smallest images, a single symbol in each
// prefix code, copies of the maximum length, and colour under alpha 0.
func TestVP8LEncodeEdgeCases(t *testing.T) {
	cases := map[string]image.Image{}
	for _, n := range []int{1, 2, 3, 4, 5, 16, 17, 256, 257} {
		for _, w := range []int{1, 7, 9} {
			m := image.NewNRGBA(image.Rect(0, 0, w, 13))
			for y := range 13 {
				for x := range w {
					k := (x*7 + y*13 + x*y) % n
					m.SetNRGBA(x, y, color.NRGBA{uint8(k * 37), uint8(k * 91), uint8(k * 53), uint8(255 - k%2*200)})
				}
			}
			cases[fmt.Sprintf("colors%d-width%d", n, w)] = m
		}
	}
	solid := image.NewNRGBA(image.Rect(0, 0, 4500, 3))
	for i := range solid.Pix {
		solid.Pix[i] = 0x80
	}
	cases["solid-long-runs"] = solid
	hidden := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := 0; i < len(hidden.Pix); i += 4 {
		hidden.Pix[i], hidden.Pix[i+1], hidden.Pix[i+2] = uint8(i), uint8(i/3), uint8(i/7)
	}
	cases["hidden-color"] = hidden

	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			data := encodeWebP(t, m, &webp.Options{Lossless: true})
			ref := dwebpDecode(t, data)
			if d, err := imagetest.Compare(ref, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
				t.Fatalf("dwebp output against the source: %v %v", d, err)
			}
			for _, dec := range losslessDecoders {
				got, err := decodeSafely(dec, data)
				if err != nil {
					t.Errorf("%s: %v", dec.name, err)
				} else if d, err := imagetest.Compare(got, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("%s against the source: %v %v", dec.name, d, err)
				}
			}
		})
	}
}

// alphaDisc returns a 96 × 64 image with an opaque disc of colour c on a
// background with alpha 0 whose colour is hidden(x, y).
func alphaDisc(c color.NRGBA, hidden func(x, y int) color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			if (x-48)*(x-48)+(y-32)*(y-32) < 25*25 {
				m.SetNRGBA(x, y, c)
			} else {
				h := hidden(x, y)
				h.A = 0
				m.SetNRGBA(x, y, h)
			}
		}
	}
	return m
}

// minAlphaEdgePSNR is the PSNR at quality 75 that the internal/vp8 encoder
// must reach on the edge of a flat disc over a transparent background, as
// dwebp decodes it, chroma interpolation included: over the visible pixels
// within 2 pixels of a hidden one (see edgePSNR). Colour from the hidden
// side of the edge shows there as a fringe: unless the chroma samples on
// that side take the disc's colour, the fringe holds the edge to about 32
// dB at every quantizer index. Without it the edge is about as good as the
// inside of the disc, 43 dB at quality 75 and at least 40 dB at the
// quantizer indices around it. The PSNR of the whole image is no measure
// of the fringe, since the error of quantizing the flat colour alone moves
// it between about 44 and 58 dB from one quantizer index to the next.
const minAlphaEdgePSNR = 38

// edgePSNR returns the PSNR of got against m over the pixels of m that
// are not hidden but lie within 2 pixels, horizontally and vertically, of
// one that is.
func edgePSNR(m *image.NRGBA, got image.Image) float64 {
	b := m.Bounds()
	hidden := func(x, y int) bool { return image.Pt(x, y).In(b) && m.NRGBAAt(x, y).A == 0 }
	var sum float64
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if hidden(x, y) {
				continue
			}
			edge := false
			for dy := -2; dy <= 2 && !edge; dy++ {
				for dx := -2; dx <= 2 && !edge; dx++ {
					edge = hidden(x+dx, y+dy)
				}
			}
			if !edge {
				continue
			}
			r0, g0, b0, _ := m.At(x, y).RGBA()
			r1, g1, b1, _ := got.At(x, y).RGBA()
			for _, d := range [3]float64{float64(r0>>8) - float64(r1>>8), float64(g0>>8) - float64(g1>>8), float64(b0>>8) - float64(b1>>8)} {
				sum += d * d
			}
			n += 3
		}
	}
	if sum == 0 {
		return math.Inf(1)
	}
	return 10 * math.Log10(255*255*float64(n)/sum)
}

// TestVP8AlphaEdgeCases decodes, with dwebp and each Go decoder, lossy
// output with alpha for images beyond the corpus: sizes at which the raw
// alpha values are smaller than any compressed stream, all 256 alpha
// values, a single translucent value, and flat discs over a transparent
// background in three hidden colours. Alpha must be kept exactly, and the
// edges of the discs must reach minAlphaEdgePSNR.
func TestVP8AlphaEdgeCases(t *testing.T) {
	gradient := func(w, h int, alpha func(x, y int) uint8) *image.NRGBA {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				m.SetNRGBA(x, y, color.NRGBA{uint8(9 * x), uint8(5 * y), 0x80, alpha(x, y)})
			}
		}
		return m
	}
	cases := map[string]image.Image{
		"1x1-raw":     gradient(1, 1, func(int, int) uint8 { return 0x80 }),
		"2x2-raw":     gradient(2, 2, func(x, y int) uint8 { return uint8(85 * (2*y + x)) }),
		"all-values":  gradient(64, 4, func(x, y int) uint8 { return uint8(64*y + x) }),
		"translucent": gradient(33, 17, func(int, int) uint8 { return 0x40 }),
		"tall":        gradient(1, 300, func(_, y int) uint8 { return uint8(y) }),
	}
	discs := map[string]*image.NRGBA{
		"disc-on-black": alphaDisc(color.NRGBA{230, 20, 40, 0xff}, func(int, int) color.NRGBA { return color.NRGBA{} }),
		"disc-on-white": alphaDisc(color.NRGBA{230, 20, 40, 0xff}, func(int, int) color.NRGBA { return color.NRGBA{0xff, 0xff, 0xff, 0} }),
		"disc-on-noise": alphaDisc(color.NRGBA{20, 60, 220, 0xff}, func(x, y int) color.NRGBA {
			return color.NRGBA{uint8(x * 37), uint8(y * 91), uint8(x * y), 0}
		}),
	}
	for name, m := range discs {
		cases[name] = m
	}

	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			data := encodeWebP(t, m, &webp.Options{Quality: 75})
			ref := dwebpDecode(t, data)
			d, err := imagetest.Compare(ref, m, imagetest.CompareOptions{IgnoreHiddenColor: true})
			if err != nil {
				t.Fatal(err)
			}
			if d.MaxDelta[3] != 0 {
				t.Errorf("alpha differs from the source by up to %d", d.MaxDelta[3])
			}
			if disc, ok := discs[name]; ok {
				psnr, err := imagetest.PSNR(m, ref)
				if err != nil {
					t.Fatal(err)
				}
				edge := edgePSNR(disc, ref)
				t.Logf("%d bytes, PSNR %.2f dB, %.2f dB on the edge", len(data), psnr, edge)
				if edge < minAlphaEdgePSNR {
					t.Errorf("PSNR %.2f dB on the edge, want at least %d dB", edge, minAlphaEdgePSNR)
				}
			}
			b := m.Bounds()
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
}

// Metadata that the WebP metadata tests write: an ICC profile of odd
// length, which webpmux does not parse, so that its chunk is padded,
// big-endian Exif of a TIFF header and an empty IFD, and an XMP packet.
var (
	webpTestICCProfile = []byte("an ICC profile, which is not parsed")
	webpTestExif       = []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")
	webpTestXMP        = []byte(`<?xpacket begin="\ufeff" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`)
)

// webpMetadataCases are the sets of metadata that the WebP encoders are
// checked with: each item alone, and all of them.
var webpMetadataCases = []struct {
	name           string
	icc, exif, xmp []byte
}{
	{"icc", webpTestICCProfile, nil, nil},
	{"exif", nil, webpTestExif, nil},
	{"xmp", nil, nil, webpTestXMP},
	{"all", webpTestICCProfile, webpTestExif, webpTestXMP},
}

// checkWebPMuxMetadata checks that webpmux reads from data each of icc,
// exif and xmp byte for byte, and finds none of those that are empty.
func checkWebPMuxMetadata(t *testing.T, data, icc, exif, xmp []byte) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "in.webp", data)
	for _, item := range []struct {
		what string
		want []byte
	}{{"icc", icc}, {"exif", exif}, {"xmp", xmp}} {
		out := item.what + ".bin"
		_, err := webpmux.tryRun(t, dir, "-get", item.what, "in.webp", "-o", out)
		if len(item.want) == 0 {
			if err == nil || !strings.Contains(err.Error(), "WEBP_MUX_NOT_FOUND") {
				t.Errorf("webpmux -get %s of a file without it: %v", item.what, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("webpmux -get %s: %v", item.what, err)
		} else if got := readFile(t, filepath.Join(dir, out)); !bytes.Equal(got, item.want) {
			t.Errorf("webpmux -get %s returned %q, want %q", item.what, got, item.want)
		}
	}
}

// TestWebPEncodeMetadata encodes an opaque and a translucent corpus image
// with webp.Encode, lossily and losslessly, and the first sequence with
// webp.EncodeAll, with each set of metadata. webpmux must read back each
// item byte for byte. dwebp and golang.org/x/image/webp must decode a
// still file to the image that they decode from the file without
// metadata, and anim_dump an animation to the canvases that it assembles
// from the file without metadata.
func TestWebPEncodeMetadata(t *testing.T) {
	var images []imagetest.Case
	for _, opaque := range []bool{true, false} {
		for _, c := range imagetest.Corpus() {
			if imagetest.Opaque(c.Image) == opaque {
				images = append(images, c)
				break
			}
		}
	}
	stillOptions := []struct {
		name string
		o    webp.Options
	}{{"lossless", webp.Options{Lossless: true}}, {"q75", webp.Options{Quality: 75}}}
	for _, c := range images {
		for _, enc := range stillOptions {
			plain := encodeWebP(t, c.Image, &enc.o)
			for _, mc := range webpMetadataCases {
				t.Run(c.Name+"/"+enc.name+"/"+mc.name, func(t *testing.T) {
					o := enc.o
					o.ICCProfile, o.Exif, o.XMP = mc.icc, mc.exif, mc.xmp
					data := encodeWebP(t, c.Image, &o)
					checkWebPMuxMetadata(t, data, mc.icc, mc.exif, mc.xmp)
					if d, err := imagetest.Compare(dwebpDecode(t, data), dwebpDecode(t, plain), imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("dwebp decoded the file differently from the one without metadata: %v %v", d, err)
					}
					want, err := xwebp.Decode(bytes.NewReader(plain))
					if err != nil {
						t.Fatalf("x/image/webp, the file without metadata: %v", err)
					}
					got, err := decodeSafely(webpDecoders[0], data)
					if err != nil {
						t.Errorf("x/image/webp: %v", err)
					} else if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("x/image/webp decoded the file differently from the one without metadata: %v %v", d, err)
					}
				})
			}
		}
	}

	s := imagetest.Sequences()[0]
	for _, enc := range webpAnimEncoders {
		a := sequenceAnimation(&s)
		var buf bytes.Buffer
		if err := webp.EncodeAll(&buf, a, enc.o); err != nil {
			t.Fatal(err)
		}
		want := animDumpDecode(t, buf.Bytes())
		for _, mc := range webpMetadataCases {
			t.Run(s.Name+"/animation/"+enc.name+"/"+mc.name, func(t *testing.T) {
				a.ICCProfile, a.Exif, a.XMP = mc.icc, mc.exif, mc.xmp
				var buf bytes.Buffer
				if err := webp.EncodeAll(&buf, a, enc.o); err != nil {
					t.Fatal(err)
				}
				checkWebPMuxMetadata(t, buf.Bytes(), mc.icc, mc.exif, mc.xmp)
				got := animDumpDecode(t, buf.Bytes())
				if len(got) != len(want) {
					t.Fatalf("anim_dump assembled %d canvases, want %d", len(got), len(want))
				}
				for i := range want {
					if d, err := imagetest.Compare(got[i], want[i], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("canvas %d differs from the one without metadata: %v %v", i, d, err)
					}
				}
			})
		}
	}
}

// webpmuxSetMetadata returns data with the ICC profile, Exif and XMP that
// webpmux sets in it, each of those that is not empty.
func webpmuxSetMetadata(tb testing.TB, data, icc, exif, xmp []byte) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "0.webp", data)
	in := "0.webp"
	for i, item := range []struct {
		what string
		data []byte
	}{{"icc", icc}, {"exif", exif}, {"xmp", xmp}} {
		if len(item.data) == 0 {
			continue
		}
		writeFile(tb, dir, item.what+".bin", item.data)
		out := strconv.Itoa(i+1) + ".webp"
		webpmux.run(tb, dir, "-set", item.what, item.what+".bin", in, "-o", out)
		in = out
	}
	return readFile(tb, filepath.Join(dir, in))
}

// TestWebPDecodeMetadata sets each set of metadata with webpmux in still
// files that cwebp encodes, lossily and losslessly, with and without
// alpha, and in an animation that img2webp encodes, and also Exif with
// the "Exif\0\0" identifier before it. webp.DecodeAll must return each
// item byte for byte, the Exif without the identifier, and the frames
// that it decodes from the file without metadata.
func TestWebPDecodeMetadata(t *testing.T) {
	cases := append([]struct {
		name           string
		icc, exif, xmp []byte
	}{}, webpMetadataCases...)
	cases = append(cases, struct {
		name           string
		icc, exif, xmp []byte
	}{"exif-identifier", nil, append([]byte("Exif\x00\x00"), webpTestExif...), nil})

	type file struct {
		name string
		data []byte
	}
	var files []file
	for _, opaque := range []bool{true, false} {
		for _, c := range imagetest.Corpus() {
			if imagetest.Opaque(c.Image) != opaque {
				continue
			}
			files = append(files,
				file{c.Name + "/lossless", cwebpEncode(t, c.Image, "-lossless", "-exact")},
				file{c.Name + "/q75", cwebpEncode(t, c.Image, "-q", "75")})
			break
		}
	}
	s := imagetest.Sequences()[0]
	files = append(files, file{s.Name + "/animation", img2webpEncode(t, &s)})

	for _, f := range files {
		want, err := webp.DecodeAll(bytes.NewReader(f.data))
		if err != nil {
			t.Fatalf("%s: DecodeAll of the file without metadata: %v", f.name, err)
		}
		if want.ICCProfile != nil || want.Exif != nil || want.XMP != nil {
			t.Fatalf("%s: DecodeAll returned metadata from a file without it", f.name)
		}
		for _, mc := range cases {
			t.Run(f.name+"/"+mc.name, func(t *testing.T) {
				data := webpmuxSetMetadata(t, f.data, mc.icc, mc.exif, mc.xmp)
				got, err := webp.DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("DecodeAll: %v", err)
				}
				wantExif := bytes.TrimPrefix(mc.exif, []byte("Exif\x00\x00"))
				for _, item := range []struct {
					what      string
					got, want []byte
				}{{"ICC profile", got.ICCProfile, mc.icc}, {"Exif", got.Exif, wantExif}, {"XMP", got.XMP, mc.xmp}} {
					if !bytes.Equal(item.got, item.want) {
						t.Errorf("%s = %q, want %q", item.what, item.got, item.want)
					}
				}
				if len(got.Frames) != len(want.Frames) {
					t.Fatalf("%d frames, want %d", len(got.Frames), len(want.Frames))
				}
				for i := range want.Frames {
					g, w := got.Frames[i], want.Frames[i]
					if g.Duration != w.Duration || g.Blend != w.Blend || g.Dispose != w.Dispose {
						t.Errorf("frame %d: %v %d %d, want %v %d %d", i, g.Duration, g.Blend, g.Dispose, w.Duration, w.Blend, w.Dispose)
					}
					if d, err := imagetest.Compare(g.Image, w.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("frame %d differs from the file without metadata: %v %v", i, d, err)
					}
				}
			})
		}
	}
}
