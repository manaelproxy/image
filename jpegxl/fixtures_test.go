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
	"image"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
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
