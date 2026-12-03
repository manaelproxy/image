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
	"image/color"
	"math"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// jxlLinear returns the linear R, G and B of m, decoded from sRGB, with
// the colour of pixels that are not opaque unpremultiplied.
func jxlLinear(m image.Image) [3]jxl.Plane {
	b := m.Bounds()
	var p [3]jxl.Plane
	for c := range p {
		p[c] = jxl.Plane{Width: b.Dx(), Height: b.Dy(), Pix: make([]float32, b.Dx()*b.Dy())}
	}
	linear := func(v uint16) float32 {
		s := float64(v) / 0xffff
		if s <= 0.04045 {
			return float32(s / 12.92)
		}
		return float32(math.Pow((s+0.055)/1.055, 2.4))
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			n := color.NRGBA64Model.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
			i := y*b.Dx() + x
			p[0].Pix[i], p[1].Pix[i], p[2].Pix[i] = linear(n.R), linear(n.G), linear(n.B)
		}
	}
	return p
}

// jxlVarDCTEncodeQuantizers are the global scale, the LF quantisation and
// the quantisation of the varblocks with which the tests encode frames:
// fine and coarse.
var jxlVarDCTEncodeQuantizers = []struct {
	name                 string
	globalScale, quantLF uint32
	quant                int32
}{
	{"fine", 65536, 64, 64},
	{"coarse", 5000, 20, 7},
}

// TestJXLVarDCTEncodeDjxl encodes the corpus images, and one two LF groups
// wide, as XYB VarDCT frames with jxl.EncodeVarDCT, and checks that djxl
// decodes each to the same linear sRGB as jxl.ReconstructColor, within
// the tolerance of TestJXLVarDCTColorCjxl.
func TestJXLVarDCTEncodeDjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			rgb := jxlLinear(c.Image)
			for _, qc := range jxlVarDCTEncodeQuantizers {
				t.Run(qc.name, func(t *testing.T) {
					data, err := jxl.EncodeVarDCT(&rgb, qc.globalScale, qc.quantLF, qc.quant)
					if err != nil {
						t.Fatal(err)
					}
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					got, err := reconstructColor(p, fr)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("%d bytes", len(data))
					checkColor(t, got, djxlColor(t, data, "--color_space=RGB_D65_SRG_Rel_Lin"), 1e-4)
				})
			}
		})
	}
}

// jxlLossyPSNR gives, for each quality at which TestJXLEncodeLossyImageDjxl
// encodes images, the least PSNR of the colour that djxl must decode from
// each, those of the unit tests of jxl.EncodeLossyImage: 1 to 2 dB below
// the least that the encoder reaches on the corpus, set by the sharp
// edges of the illustrations and of the binary alpha mask, which ring
// with no filter and every varblock a DCT8 of the same quantisation, the
// more so with the dead zone of the HF quantisation.
var jxlLossyPSNR = []struct {
	quality int
	psnr    float64
}{
	{1, 15},
	{10, 18},
	{50, 23},
	{75, 26},
	{90, 29},
	{100, 38},
}

// TestJXLEncodeLossyImageDjxl encodes the corpus images, the 16-bit
// images of jxlDeepImages, jxlLargeImage, which spans several LF groups,
// and a part of it at odd bounds with alpha, with jxl.EncodeLossyImage at
// each quality of jxlLossyPSNR. jxlinfo must read each file as the Go
// packages read it, and djxl must decode the alpha that
// jxl.EncodeImage would code exactly and the colour that it would code
// within the PSNR given for the quality, its samples clamped to the range
// of the image. alpha-transparent, whose colour, under alpha 0
// everywhere, is noise, is not held to the PSNR.
func TestJXLEncodeLossyImageDjxl(t *testing.T) {
	large := jxlLargeImage(t).(*image.NRGBA)
	b := large.Rect
	withAlpha := image.NewNRGBA(b)
	for y := range b.Dy() {
		for x := range b.Dx() {
			v := large.NRGBAAt(x, y)
			v.A = uint8(255 - (x*3+y*5)%97)
			withAlpha.SetNRGBA(x, y, v)
		}
	}
	cases := append(imagetest.Corpus(), jxlDeepImages()...)
	cases = append(cases,
		imagetest.Case{Name: "large-2049x1187", Image: large},
		imagetest.Case{Name: "alpha-part-1029x517", Image: withAlpha.SubImage(image.Rect(3, 1, 3+1029, 1+517))},
	)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			want, bits, associated := jxlImageWant(c.Image)
			r := c.Image.Bounds()
			numColor := len(want)
			alpha := !imagetest.Opaque(c.Image)
			if alpha {
				numColor--
			}
			for _, q := range jxlLossyPSNR {
				var buf bytes.Buffer
				if err := jxl.EncodeLossyImage(&buf, c.Image, &jxl.LossyOptions{Quality: q.quality}); err != nil {
					t.Fatalf("quality %d: %v", q.quality, err)
				}
				p, _, err := checkJXLInfo(t, buf.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				m := &p.headers.Metadata
				if !m.XYBEncoded || m.BitDepth.BitsPerSample != bits {
					t.Errorf("quality %d: XYB %v, %d bits, want %d", q.quality, m.XYBEncoded, m.BitDepth.BitsPerSample, bits)
				}
				if alpha && m.ExtraChannels[0].AlphaAssociated != associated {
					t.Errorf("quality %d: alpha associated %v, want %v", q.quality, m.ExtraChannels[0].AlphaAssociated, associated)
				}
				npy := djxlNPY(t, buf.Bytes())
				if npy.width != r.Dx() || npy.height != r.Dy() || npy.channels != len(want) {
					t.Fatalf("quality %d: djxl decodes %d×%d of %d channels, want %d×%d of %d", q.quality, npy.width, npy.height, npy.channels, r.Dx(), r.Dy(), len(want))
				}
				if alpha {
					for j, v := range want[numColor] {
						if got := jxlToInt(npy.pix[j*npy.channels+numColor], bits); got != v {
							t.Fatalf("quality %d: djxl decodes alpha %d at (%d, %d), want %d", q.quality, got, j%r.Dx(), j/r.Dx(), v)
						}
					}
				}
				top := float64(uint32(1)<<bits - 1)
				var sum float64
				for i, pix := range want[:numColor] {
					for j, v := range pix {
						d := min(max(float64(npy.pix[j*npy.channels+i]), 0), 1) - float64(v)/top
						sum += d * d
					}
				}
				psnr := math.Inf(1)
				if sum != 0 {
					psnr = 10 * math.Log10(float64(numColor*len(want[0]))/sum)
				}
				t.Logf("quality %d: %d bytes, %.2f dB", q.quality, buf.Len(), psnr)
				if psnr < q.psnr && !strings.HasPrefix(c.Name, "alpha-transparent") {
					t.Errorf("quality %d: PSNR %.2f dB, want at least %g", q.quality, psnr, q.psnr)
				}
			}
		})
	}
}
