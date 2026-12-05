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

package jpegxl

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/png"
)

// readFixture returns the file name under testdata.
func readFixture(tb testing.TB, name string) []byte {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatal(err)
	}
	return data
}

// odd17x13 returns the odd-17x13 image of the corpus, from which the
// fixtures under testdata were written.
func odd17x13(tb testing.TB) image.Image {
	tb.Helper()
	for _, c := range imagetest.Corpus() {
		if c.Name == "odd-17x13" {
			return c.Image
		}
	}
	tb.Fatal("no odd-17x13 in the corpus")
	return nil
}

// bt2100 returns the colour encoding of BT.2100 primaries and transfer
// function tf that cjxl writes for a PNG file of that cICP chunk, of
// intensity target target.
func bt2100(tf TransferFunction, target float32) Color {
	return Color{
		ColorSpace:       ColorSpaceRGB,
		WhitePoint:       WhitePointD65,
		ColorPrimaries:   ColorPrimariesBT2100,
		TransferFunction: tf,
		RenderingIntent:  RenderingIntentRelative,
		ToneMapping:      ToneMapping{IntensityTarget: target},
	}
}

// srgbColor is the colour encoding that cjxl writes for a PFM file.
var srgbColor = Color{
	ColorSpace:       ColorSpaceRGB,
	WhitePoint:       WhitePointD65,
	ColorPrimaries:   ColorPrimariesSRGB,
	TransferFunction: TransferFunctionSRGB,
	RenderingIntent:  RenderingIntentPerceptual,
	ToneMapping:      ToneMapping{IntensityTarget: 255},
}

// TestDecodeHDRFixtures decodes the HDR and high bit depth files under
// testdata, which cjxl wrote from the odd-17x13 image of the corpus, with
// DecodeHDR, and checks their samples, colour encoding and conversion to
// linear light, that DecodeHDRConfig reports what DecodeHDR returns, and
// that Decode rejects them.
func TestDecodeHDRFixtures(t *testing.T) {
	src := odd17x13(t)
	b := src.Bounds()
	// sample returns the 8-bit sample c of src at (x, y).
	sample := func(x, y, c int) uint32 {
		r, g, bl, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return [3]uint32{r, g, bl}[c] >> 8
	}
	for _, tc := range []struct {
		name      string
		color     Color
		float     bool
		decodeErr string
		p         Primaries
		tf        Transfer
		// check checks the samples of the image at (x, y) against those
		// given to cjxl.
		check func(t *testing.T, m image.Image, x, y int)
	}{
		{
			name: "hdr-pq-lossless.jxl", color: bt2100(TransferFunctionPQ, 10000),
			decodeErr: "PQ or HLG transfer function", p: BT2100, tf: TransferPQ,
			check: func(t *testing.T, m image.Image, x, y int) {
				c := m.(*image.RGBA64).RGBA64At(x, y)
				for i, v := range []uint16{c.R, c.G, c.B} {
					if want := uint16(sample(x, y, i) * 0x101); v != want {
						t.Fatalf("(%d, %d) channel %d: %d, want %d", x, y, i, v, want)
					}
				}
			},
		},
		{
			name: "hdr-hlg-lossless.jxl", color: bt2100(TransferFunctionHLG, 1000),
			decodeErr: "PQ or HLG transfer function", p: BT2100, tf: TransferHLG,
			check: func(t *testing.T, m image.Image, x, y int) {
				c := m.(*image.RGBA64).RGBA64At(x, y)
				for i, v := range []uint16{c.R, c.G, c.B} {
					if want := uint16(sample(x, y, i) * 0x101); v != want {
						t.Fatalf("(%d, %d) channel %d: %d, want %d", x, y, i, v, want)
					}
				}
			},
		},
		{
			// An XYB image, converted to the PQ signal, which cjxl -d 1
			// keeps within 0.031 of that given to it in these small
			// images.
			name: "hdr-pq-lossy.jxl", color: bt2100(TransferFunctionPQ, 10000),
			decodeErr: "PQ or HLG transfer function", p: BT2100, tf: TransferPQ,
			check: func(t *testing.T, m image.Image, x, y int) {
				checkNear(t, m, x, y, sample, 0.04)
			},
		},
		{
			name: "hdr-hlg-lossy.jxl", color: bt2100(TransferFunctionHLG, 1000),
			decodeErr: "PQ or HLG transfer function", p: BT2100, tf: TransferHLG,
			check: func(t *testing.T, m image.Image, x, y int) {
				checkNear(t, m, x, y, sample, 0.04)
			},
		},
		{
			name: "hdr-float-lossless.jxl", color: srgbColor, float: true,
			decodeErr: "floating-point colour samples", p: BT709, tf: TransferSRGB,
			check: func(t *testing.T, m image.Image, x, y int) {
				f := m.(*FloatImage)
				r, g, bl, a := f.FloatAt(x, y)
				for i, v := range []float32{r, g, bl} {
					if want := float32(sample(x, y, i)) / 255 * 4; v != want {
						t.Fatalf("(%d, %d) channel %d: %v, want %v", x, y, i, v, want)
					}
				}
				if a != 1 {
					t.Fatalf("(%d, %d) alpha %v, want 1", x, y, a)
				}
			},
		},
		{
			name: "hdr-float-lossy.jxl", color: srgbColor, float: true,
			decodeErr: "floating-point colour samples", p: BT709, tf: TransferSRGB,
			check: func(t *testing.T, m image.Image, x, y int) {
				r, g, bl, _ := m.(*FloatImage).FloatAt(x, y)
				for i, v := range []float32{r, g, bl} {
					// cjxl -d 1 keeps each sample of the image within 0.2.
					if want := float32(sample(x, y, i)) / 255 * 4; math.Abs(float64(v-want)) > 0.2 {
						t.Fatalf("(%d, %d) channel %d: %v, want about %v", x, y, i, v, want)
					}
				}
			},
		},
		{
			name: "hdr-int24.jxl", color: srgbColor, float: true,
			decodeErr: "colour samples of 24 bits", p: BT709, tf: TransferSRGB,
			check: func(t *testing.T, m image.Image, x, y int) {
				r, g, bl, _ := m.(*FloatImage).FloatAt(x, y)
				for i, v := range []float32{r, g, bl} {
					// cjxl rounds the samples to multiples of 1/(2^24 − 1)
					// without clamping them to [0, 1], and the integers
					// of a Modular frame are not clamped to the bit depth
					// either, so samples above 1 survive.
					want := float64(sample(x, y, i)) / 255 * 4
					if math.Abs(float64(v)-want) > 4.0/(1<<24) {
						t.Fatalf("(%d, %d) channel %d: %v, want %v", x, y, i, v, want)
					}
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readFixture(t, tc.name)
			if _, err := Decode(bytes.NewReader(data)); err != UnsupportedError(tc.decodeErr) {
				t.Errorf("Decode returned %v, want an UnsupportedError for %s", err, tc.decodeErr)
			}
			m, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m.Color, tc.color) {
				t.Errorf("Color = %+v, want %+v", m.Color, tc.color)
			}
			if _, ok := m.Pixels.(*FloatImage); ok != tc.float {
				t.Fatalf("Pixels is a %T", m.Pixels)
			}
			if m.Pixels.Bounds() != image.Rect(0, 0, b.Dx(), b.Dy()) {
				t.Fatalf("bounds %v", m.Pixels.Bounds())
			}
			for y := range b.Dy() {
				for x := range b.Dx() {
					tc.check(t, m.Pixels, x, y)
				}
			}

			c, err := DecodeHDRConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want := HDRConfig{
				Config: image.Config{ColorModel: m.Pixels.ColorModel(), Width: b.Dx(), Height: b.Dy()},
				Float:  tc.float,
				Color:  m.Color,
				// The fixtures are of one frame.
				FramePixels: b.Dx() * b.Dy(),
			}
			if !reflect.DeepEqual(c, want) {
				t.Errorf("DecodeHDRConfig = %+v, want %+v", c, want)
			}

			p, tf, err := m.Color.Space()
			if err != nil || p != tc.p || tf != tc.tf {
				t.Fatalf("Space = %v, %v, %v, want %v, %v", p, tf, err, tc.p, tc.tf)
			}
			l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
			if err != nil {
				t.Fatal(err)
			}
			checkLinear(t, m, l, tc.tf)
		})
	}
}

// checkLinear checks that l is the conversion of m.Pixels, of transfer
// function tf, to linear light, with ReferenceWhite and DefaultHLGPeak:
// that of internal/hdrcolor for the types of image/color, and the
// transfer function applied to each sample, unclamped, for a FloatImage.
func checkLinear(t *testing.T, m *HDRImage, l *LinearImage, tf Transfer) {
	t.Helper()
	p, _, _ := m.Color.Space()
	r := m.Pixels.Bounds()
	if l.Rect != r || l.Primaries != p {
		t.Fatalf("Linear returned %v of %v, want %v of %v", l.Rect, l.Primaries, r, p)
	}
	var ref *hdrcolor.Image
	var err error
	switch tf {
	case TransferSRGB:
		ref, err = hdrcolor.FromSRGB(m.Pixels, hdrcolor.Primaries(p))
	case TransferPQ:
		ref, err = hdrcolor.FromPQ(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite)
	case TransferHLG:
		ref, err = hdrcolor.FromHLG(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite, DefaultHLGPeak)
	}
	if err != nil {
		t.Fatal(err)
	}
	f, float := m.Pixels.(*FloatImage)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			var want [3]float64
			if float {
				for c, v := range f.straight(x, y) {
					want[c] = v
					if tf == TransferSRGB {
						want[c] = hdrcolor.SRGBToLinear(v)
					}
				}
			} else {
				wr, wg, wb := ref.RGB(x, y)
				want = [3]float64{float64(wr), float64(wg), float64(wb)}
			}
			gr, gg, gb := l.RGB(x, y)
			for c, g := range []float32{gr, gg, gb} {
				if d := math.Abs(float64(g) - want[c]); d > 1e-6*math.Abs(want[c])+1e-7 {
					t.Fatalf("(%d, %d) channel %d: %v, want %v", x, y, c, g, want[c])
				}
			}
		}
	}
}

// checkNear checks that the samples of m, an *image.RGBA64, at (x, y)
// are within tol of those given to cjxl, of which sample returns the
// 8-bit ones.
func checkNear(t *testing.T, m image.Image, x, y int, sample func(x, y, c int) uint32, tol float64) {
	t.Helper()
	c := m.(*image.RGBA64).RGBA64At(x, y)
	for i, v := range []uint16{c.R, c.G, c.B} {
		if want := float64(sample(x, y, i)) / 255; math.Abs(float64(v)/0xffff-want) > tol {
			t.Fatalf("(%d, %d) channel %d: %v, want about %v", x, y, i, float64(v)/0xffff, want)
		}
	}
	if c.A != 0xffff {
		t.Fatalf("(%d, %d) alpha %d, want opaque", x, y, c.A)
	}
}

// TestDecodeHDRMalformed checks that every prefix of the HDR files under
// testdata, and each with a byte inverted, returns from DecodeHDR and
// DecodeHDRConfig an error of the kinds that they document, and that
// DecodeHDR returns one for every prefix.
func TestDecodeHDRMalformed(t *testing.T) {
	for _, name := range []string{"hdr-pq-lossless.jxl", "hdr-pq-lossy.jxl", "hdr-hlg-lossy.jxl", "hdr-float-lossless.jxl", "hdr-float-lossy.jxl", "hdr-int24.jxl"} {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			for n := range len(data) {
				for _, d := range [][]byte{data[:n], flip(data, n)} {
					_, err := DecodeHDR(bytes.NewReader(d))
					if err != nil && !documented(err) {
						t.Fatalf("DecodeHDR of %d bytes: %v", n, err)
					}
					if _, err := DecodeHDRConfig(bytes.NewReader(d)); err != nil && !documented(err) {
						t.Fatalf("DecodeHDRConfig of %d bytes: %v", n, err)
					}
				}
				if _, err := DecodeHDR(bytes.NewReader(data[:n])); err == nil {
					t.Fatalf("DecodeHDR of the first %d bytes of %d returned no error", n, len(data))
				}
			}
		})
	}
}

// animationFixtures are the animations under testdata that cjxl wrote of
// anim17x13, losslessly and lossily, and the most that a colour sample of
// a frame that DecodeAll returns may differ from the canvas of the APNG
// file, of 8 bits: none for the lossless file, and for the lossy one the
// error of cjxl's distance 1 on it, at most 6 in each.
var animationFixtures = []struct {
	name      string
	tolerance int
}{
	{"anim-lossless.jxl", 0},
	{"anim-lossy.jxl", 6},
}

// stamped17x13 returns the image of the corpus that the fixtures of
// patches under testdata were encoded from, as THIRD_PARTY.md describes
// it: 64 × 48 opaque white pixels onto which the two squares of 8 × 8
// pixels at the top left of odd-17x13, side by side, are stamped in turn,
// 6 pixels apart, which cjxl codes with patches.
func stamped17x13(tb testing.TB) *image.NRGBA {
	tb.Helper()
	src := odd17x13(tb)
	m := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	draw.Draw(m, m.Rect, image.White, image.Point{}, draw.Src)
	i := 0
	for y := 6; y+8 <= 42; y += 14 {
		for x := 6; x+8 <= 58; x += 14 {
			draw.Draw(m, image.Rect(x, y, x+8, y+8), src, image.Pt(i%2*8, 0), draw.Src)
			i++
		}
	}
	return m
}

// patchFixtures are the fixtures under testdata whose last frame draws
// patches from a reference-only frame, which cjxl wrote from the image
// of stamped17x13, and the most that a sample decoded of each may differ
// from that image.
var patchFixtures = []struct {
	name      string
	tolerance int
}{
	{"patches-lossless.jxl", 0},
	{"patches-lossy.jxl", 6},
}

// TestDecodePatchFixtures decodes the fixtures of patchFixtures, which
// must decode, with Decode and DecodeAll, to the image that cjxl coded,
// within their tolerance, and checks that every prefix of each, and each
// with a byte inverted, returns from every decoding function an error of
// the kinds that they document, or an image.
func TestDecodePatchFixtures(t *testing.T) {
	want := stamped17x13(t)
	for _, fx := range patchFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			m, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if len(a.Frames) != 1 || !reflect.DeepEqual(a.Frames[0].Image, m) {
				t.Fatal("DecodeAll returned another image than Decode")
			}
			if m.Bounds() != want.Rect {
				t.Fatalf("decoded %v, want %v", m.Bounds(), want.Rect)
			}
			worst := 0
			for y := range want.Rect.Dy() {
				for x := range want.Rect.Dx() {
					g := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
					w := want.NRGBAAt(x, y)
					for _, d := range []int{int(g.R) - int(w.R), int(g.G) - int(w.G), int(g.B) - int(w.B), int(g.A) - int(w.A)} {
						worst = max(worst, d, -d)
					}
				}
			}
			if worst > fx.tolerance {
				t.Errorf("a sample differs by %d, more than %d", worst, fx.tolerance)
			}
			for n := range len(data) {
				for _, d := range [][]byte{data[:n], flip(data, n)} {
					for fn, err := range decodeErrors(d) {
						if err != nil && !documented(err) {
							t.Fatalf("%s of %d bytes: %v", fn, n, err)
						}
					}
				}
			}
		})
	}
}

// anim17x13 returns the APNG animation of the odd-17x13 image of the
// corpus that the animations under testdata were encoded from, as
// THIRD_PARTY.md describes it, and the indices of its frames that are
// displayed once cjxl has made a frame of no duration a layer of the
// next.
func anim17x13(tb testing.TB) (*png.Animation, []int) {
	tb.Helper()
	src := odd17x13(tb)
	// frame returns the w × h pixels of src from (sx, sy) at (x, y) on
	// the canvas, of alpha a(px, py), or opaque when a is nil.
	frame := func(sx, sy, w, h, x, y int, a func(px, py int) uint8) *image.NRGBA {
		m := image.NewNRGBA(image.Rect(x, y, x+w, y+h))
		for py := range h {
			for px := range w {
				c := color.NRGBAModel.Convert(src.At(sx+px, sy+py)).(color.NRGBA)
				if a != nil {
					c.A = a(px, py)
				}
				m.SetNRGBA(x+px, y+py, c)
			}
		}
		return m
	}
	a := &png.Animation{Config: image.Config{Width: 17, Height: 13}, DefaultIsFrame: true}
	a.Frames = []png.Frame{
		{Image: frame(0, 0, 17, 13, 0, 0, nil), DelayNum: 100, DelayDen: 1000, Blend: png.BlendSource},
		{Image: frame(2, 2, 8, 6, 8, 6, func(int, int) uint8 { return 128 }), DelayDen: 1000, Blend: png.BlendOver},
		{Image: frame(5, 3, 9, 7, 0, 0, func(px, _ int) uint8 { return uint8(px * 30) }), DelayNum: 50, DelayDen: 1000, Blend: png.BlendOver, Dispose: png.DisposalBackground},
		{Image: frame(0, 0, 5, 5, 12, 8, nil), DelayNum: 30, DelayDen: 1000, Blend: png.BlendSource},
	}
	return a, []int{0, 2, 3}
}

// TestDecodeAllAnimationFixtures decodes the animations under testdata
// with DecodeAll, which must return the displayed frames of the APNG
// file that cjxl encoded, each an image of its own, its canvas once the
// frame is drawn, within the tolerance of animationFixtures where the
// canvas is not transparent and with its alpha exactly, of the durations
// of the APNG frames, the frame of no duration being a layer of the
// next, and played without end, as cjxl writes every animation.
// DecodeAllConfig must report the frames, and every frame that cjxl
// coded in FramePixels; Decode, DecodeConfig, DecodeHDR and
// DecodeHDRConfig must return the UnsupportedError of an animation.
func TestDecodeAllAnimationFixtures(t *testing.T) {
	src, shown := anim17x13(t)
	var canvases []*image.NRGBA
	for _, c := range src.Canvases() {
		m := image.NewNRGBA(c.Bounds())
		draw.Draw(m, m.Rect, c, image.Point{}, draw.Src)
		canvases = append(canvases, m)
	}
	for _, fx := range animationFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want := image.Config{ColorModel: color.NRGBAModel, Width: 17, Height: 13}
			if a.Config != want || a.LoopCount != 0 || len(a.Frames) != len(shown) || a.ICCProfile != nil || a.Exif != nil || a.XMP != nil {
				t.Fatalf("DecodeAll returned %+v", a)
			}
			ac, err := DecodeAllConfig(bytes.NewReader(data))
			// cjxl codes 5 frames, each of which takes the pixels of the
			// image: the layer of no duration, and one that clears the
			// canvas where the APNG frame is disposed of.
			if err != nil || ac != (AnimationConfig{Config: want, Frames: len(shown), FramePixels: 5 * 17 * 13}) {
				t.Errorf("DecodeAllConfig = %+v, %v", ac, err)
			}
			for i, f := range a.Frames {
				fr := &src.Frames[shown[i]]
				if f.Duration != fr.Duration() {
					t.Errorf("frame %d of duration %v, want %v", i, f.Duration, fr.Duration())
				}
				m, ok := f.Image.(*image.NRGBA)
				if !ok || m.Rect != image.Rect(0, 0, 17, 13) {
					t.Fatalf("frame %d is a %T of %v", i, f.Image, f.Image.Bounds())
				}
				if i > 0 && &m.Pix[0] == &a.Frames[i-1].Image.(*image.NRGBA).Pix[0] {
					t.Errorf("frame %d shares its samples with frame %d", i, i-1)
				}
				ref := canvases[shown[i]]
				for j := 0; j < len(m.Pix); j += 4 {
					got, want := m.Pix[j:j+4], ref.Pix[j:j+4]
					for k := range 4 {
						d := int(got[k]) - int(want[k])
						if k == 3 && d != 0 || k < 3 && want[3] != 0 && (d < -fx.tolerance || d > fx.tolerance) {
							t.Fatalf("frame %d, pixel %d: %v, want %v", i, j/4, got, want)
						}
					}
				}
			}
			for fn, err := range decodeErrors(data) {
				if fn == "DecodeAll" || fn == "DecodeAllConfig" {
					continue
				}
				if err != UnsupportedError("animation") {
					t.Errorf("%s returned %v, want the UnsupportedError of an animation", fn, err)
				}
			}
		})
	}
}

// TestDecodeAllAnimationMalformed checks that every prefix of the
// animations under testdata, and each with a byte inverted, returns from
// every decoding function an error of the kinds that they document, or
// an image, and that DecodeAll and DecodeAllConfig return
// io.ErrUnexpectedEOF for every prefix.
func TestDecodeAllAnimationMalformed(t *testing.T) {
	for _, fx := range animationFixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			for n := range len(data) {
				for _, d := range [][]byte{data[:n], flip(data, n)} {
					for fn, err := range decodeErrors(d) {
						if err != nil && !documented(err) {
							t.Fatalf("%s of %d bytes: %v", fn, n, err)
						}
					}
				}
				if _, err := DecodeAll(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
					t.Fatalf("DecodeAll of the first %d bytes of %d returned %v", n, len(data), err)
				}
				if _, err := DecodeAllConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
					t.Fatalf("DecodeAllConfig of the first %d bytes of %d returned %v", n, len(data), err)
				}
			}
		})
	}
}

// animationFrames returns the lossless animation under testdata with
// copies of its fourth frame, a layer of 18 bytes that clears the canvas,
// after it, so that its codestream holds n frames, and the number of
// them that are displayed, which the copies do not change.
func animationFrames(tb testing.TB, n int) ([]byte, int) {
	tb.Helper()
	data := readFixture(tb, "anim-lossless.jxl")
	h, err := jxl.ParseHeaders(data, 5)
	if err != nil {
		tb.Fatal(err)
	}
	var offsets []int
	for off := h.Len; ; {
		fr, err := jxl.ParseFrame(data, off, h, 5)
		if err != nil {
			tb.Fatal(err)
		}
		offsets = append(offsets, off, fr.End)
		if fr.Header.IsLast {
			break
		}
		off = fr.End
	}
	if len(offsets) != 10 {
		tb.Fatalf("%d frames", len(offsets)/2)
	}
	layer := data[offsets[6]:offsets[7]]
	out := slices.Clone(data[:offsets[7]])
	for range n - 5 {
		out = append(out, layer...)
	}
	return append(out, data[offsets[8]:]...), 3
}

// TestDecodeAllAnimationLimits checks the limits of an animation:
// DecodeAll and DecodeAllConfig take 65536 frames and return the
// UnsupportedError of more, which DecodeAllConfig finds without decoding
// a frame; a loop count beyond what an int of 32 bits holds, which the
// animation header codes up to 2^32 − 1, is returned on a platform of
// 64 bits and is an UnsupportedError on one of 32.
func TestDecodeAllAnimationLimits(t *testing.T) {
	data, shown := animationFrames(t, 65536)
	if ac, err := DecodeAllConfig(bytes.NewReader(data)); err != nil || ac.Frames != shown || ac.FramePixels != 65536*17*13 {
		t.Errorf("DecodeAllConfig of 65536 frames = %+v, %v", ac, err)
	}
	if !raceEnabled {
		if a, err := DecodeAll(bytes.NewReader(data)); err != nil || len(a.Frames) != shown {
			t.Errorf("DecodeAll of 65536 frames returned %v", err)
		}
	}
	data, _ = animationFrames(t, 65537)
	want := UnsupportedError("more than 65536 frames")
	if _, err := DecodeAllConfig(bytes.NewReader(data)); err != want {
		t.Errorf("DecodeAllConfig of 65537 frames returned %v", err)
	}
	if _, err := DecodeAll(bytes.NewReader(data)); err != want {
		t.Errorf("DecodeAll of 65537 frames returned %v", err)
	}

	for _, loops := range []uint32{1<<31 - 1, 1 << 31, 1<<32 - 1} {
		data, err := jxl.RewriteHeaders(readFixture(t, "anim-lossless.jxl"), 5, func(h *jxl.Headers) {
			h.Metadata.Animation.NumLoops = loops
		})
		if err != nil {
			t.Fatal(err)
		}
		a, err := DecodeAll(bytes.NewReader(data))
		_, cerr := DecodeAllConfig(bytes.NewReader(data))
		if uint64(loops) > math.MaxInt {
			want := UnsupportedError(fmt.Sprintf("loop count %d, more than an int holds", loops))
			if err != want || cerr != want {
				t.Errorf("loop count %d: DecodeAll returned %v, DecodeAllConfig %v", loops, err, cerr)
			}
			continue
		}
		if err != nil || cerr != nil || a.LoopCount != int(loops) {
			t.Errorf("loop count %d: DecodeAll returned %v, DecodeAllConfig %v", loops, err, cerr)
		}
	}
}
