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
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// jxlVarDCTCases are the options of cjxl for the lossy VarDCT frames
// that the tests decode: distances from 0.5 to 6, efforts from 3 to 9,
// and the HF coefficients in several passes. Patches, which the package
// does not decode yet, are turned off.
var jxlVarDCTCases = []struct {
	name string
	opts []string
}{
	{"d1", []string{"-d", "1"}},
	{"d0.5", []string{"-d", "0.5"}},
	{"d3", []string{"-d", "3"}},
	{"d6", []string{"-d", "6"}},
	{"e3", []string{"-d", "1", "-e", "3"}},
	{"e9", []string{"-d", "1", "-e", "9"}},
	{"progressive-ac", []string{"-d", "1", "--progressive_ac"}},
}

// jxlVarDCTImages returns the corpus images and a photograph of 2,400 ×
// 64 pixels, three copies of the top of the photograph of the corpus
// side by side, so that its frame has two LF groups across.
func jxlVarDCTImages() []imagetest.Case {
	cs := imagetest.Corpus()
	castle := cs[0].Image
	b := castle.Bounds()
	wide := image.NewNRGBA(image.Rect(0, 0, 2400, 64))
	for x := 0; x < 2400; x += b.Dx() {
		draw.Draw(wide, image.Rect(x, 0, x+b.Dx(), 64), castle, b.Min, draw.Src)
	}
	return append(cs, imagetest.Case{Name: "photo-wide", Image: wide})
}

// TestJXLVarDCTLFCjxl decodes the LF of the lossy VarDCT frames that
// cjxl writes from the corpus images with jxl.DecodeLF: the LF image of
// each block must be the mean of the source image over the block,
// converted to XYB, within the tolerances of checkLFImage, and the
// varblocks must cover each block once.
func TestJXLVarDCTLFCjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			// A greyscale image as a greyscale PNG file, which cjxl codes
			// with a greyscale colour encoding.
			in := jxlModularInput(t, c.Image, false)
			src, err := png.Decode(bytes.NewReader(in))
			if err != nil {
				t.Fatal(err)
			}
			want := blockXYB(src)
			for _, vc := range jxlVarDCTCases {
				t.Run(vc.name, func(t *testing.T) {
					data := cjxlEncode(t, t.TempDir(), in, append([]string{"--patches=0"}, vc.opts...)...)
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					if fr.Header.Encoding != jxl.VarDCT {
						t.Fatalf("cjxl wrote a frame of encoding %d", fr.Header.Encoding)
					}
					lf, err := jxl.DecodeLF(p.codestream, p.headers, fr)
					if err != nil {
						t.Fatal(err)
					}
					if err := checkVarblocks(lf, fr); err != nil {
						t.Error(err)
					}
					checkLFImage(t, lf, want)
				})
			}
		})
	}
}

// blockMeans holds, for each 8×8 block of an image, the mean of its
// pixels in XYB, or NaN for a block with a pixel that is not opaque,
// whose colour the encoder may change.
type blockMeans struct {
	blocksX, blocksY int
	xyb              [3][]float64
}

// blockXYB returns the means of m over each 8×8 block, with its last
// column and row repeated up to a multiple of 8, as libjxl's encoder
// pads an image (PadImageToBlockMultipleInPlace in
// lib/jxl/enc_xyb.cc).
func blockXYB(m image.Image) *blockMeans {
	b := m.Bounds()
	bm := &blockMeans{blocksX: (b.Dx() + 7) / 8, blocksY: (b.Dy() + 7) / 8}
	n := bm.blocksX * bm.blocksY
	for c := range bm.xyb {
		bm.xyb[c] = make([]float64, n)
	}
	for by := range bm.blocksY {
		for bx := range bm.blocksX {
			var sum [3]float64
			opaque := true
			for y := by * 8; y < by*8+8; y++ {
				for x := bx * 8; x < bx*8+8; x++ {
					p := color.NRGBAModel.Convert(m.At(b.Min.X+min(x, b.Dx()-1), b.Min.Y+min(y, b.Dy()-1))).(color.NRGBA)
					if p.A != 0xff {
						opaque = false
					}
					v := toXYB(p)
					for c := range sum {
						sum[c] += v[c]
					}
				}
			}
			for c := range sum {
				bm.xyb[c][by*bm.blocksX+bx] = sum[c] / 64
				if !opaque {
					bm.xyb[c][by*bm.blocksX+bx] = math.NaN()
				}
			}
		}
	}
	return bm
}

// toXYB converts an sRGB colour to XYB, as libjxl's encoder does for an
// image whose intensity target is 255 nits (LinearRGBRowToXYB and
// OpsinAbsorbance in lib/jxl/enc_xyb.cc, with the constants of
// lib/jxl/cms/opsin_params.h): linear RGB is mixed by the absorbance
// matrix, offset by the bias, and taken to the cube root, less that of
// the bias; X is half the difference of the first two, Y half their
// sum, and B the third.
func toXYB(p color.NRGBA) [3]float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	r, g, b := lin(p.R), lin(p.G), lin(p.B)
	const bias = 0.0037930732552754493
	m := [3][3]float64{
		{0.30, 1 - 0.078 - 0.30, 0.078},
		{0.23, 1 - 0.078 - 0.23, 0.078},
		{0.24342268924547819, 0.20476744424496821, 1 - 0.24342268924547819 - 0.20476744424496821},
	}
	var mixed [3]float64
	for i := range mixed {
		v := m[i][0]*r + m[i][1]*g + m[i][2]*b + bias
		mixed[i] = math.Cbrt(max(v, 0)) - math.Cbrt(bias)
	}
	return [3]float64{(mixed[0] - mixed[1]) / 2, (mixed[0] + mixed[1]) / 2, mixed[2]}
}

// lfTolerance bounds, for each of X, Y and B, the mean and the largest
// absolute difference between the LF image and the means of the source
// image over the opaque blocks. The encoder quantises the LF image, and
// sharpens the image against the Gabor-like filter of the decoder and
// derives the LF of a varblock larger than 8×8 from its lowest
// frequencies, which move the LF of a block from its mean near edges:
// over the cases of TestJXLVarDCTLFCjxl, the means reach 0.0002 for X
// and 0.0075 for Y and B, at distance 6, and the largest 0.0012 and
// 0.07. Y and B range over about 0 to 0.85 and X over ±0.03, so a
// decoder that read a field or a channel wrongly, or applied the colour
// correlation wrongly, is off by far more.
var lfTolerance = [3]struct{ mean, max float64 }{
	{0.0005, 0.005},
	{0.01, 0.1},
	{0.01, 0.1},
}

// checkLFImage compares the LF image of lf with the means of the source
// image want.
func checkLFImage(t *testing.T, lf *jxl.LF, want *blockMeans) {
	t.Helper()
	var sum, worst [3]float64
	n := 0
	for gi := range lf.Groups {
		g := &lf.Groups[gi]
		for y := range g.Height {
			for x := range g.Width {
				bx, by := g.X0+x, g.Y0+y
				if bx >= want.blocksX || by >= want.blocksY {
					continue
				}
				w := by*want.blocksX + bx
				if math.IsNaN(want.xyb[0][w]) {
					continue
				}
				n++
				for c := range 3 {
					d := math.Abs(float64(g.LF[c].Pix[y*g.LF[c].Width+x]) - want.xyb[c][w])
					sum[c] += d
					worst[c] = max(worst[c], d)
				}
			}
		}
	}
	if n == 0 {
		return
	}
	for c := range 3 {
		mean := sum[c] / float64(n)
		t.Logf("channel %d: mean difference %.5f, largest %.5f over %d blocks", c, mean, worst[c], n)
		if mean > lfTolerance[c].mean || worst[c] > lfTolerance[c].max {
			t.Errorf("channel %d: mean difference %.5f, largest %.5f over %d blocks", c, mean, worst[c], n)
		}
	}
}

// checkVarblocks checks that the varblocks of each LF group of lf cover
// each of its blocks once, and that the LF groups cover frame fr.
func checkVarblocks(lf *jxl.LF, fr *jxl.Frame) error {
	d := &fr.Dimensions
	if uint64(len(lf.Groups)) != d.NumLFGroups() {
		return fmt.Errorf("%d LF groups, want %d", len(lf.Groups), d.NumLFGroups())
	}
	blocks := 0
	for i := range lf.Groups {
		g := &lf.Groups[i]
		blocks += g.Width * g.Height
		covered := make([]int, g.Width*g.Height)
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			for y := v.Y - g.Y0; y < v.Y-g.Y0+bh; y++ {
				for x := v.X - g.X0; x < v.X-g.X0+bw; x++ {
					if x < 0 || y < 0 || x >= g.Width || y >= g.Height {
						return fmt.Errorf("LF group %d: varblock %+v outside it", i, v)
					}
					covered[y*g.Width+x]++
				}
			}
		}
		for j, k := range covered {
			if k != 1 {
				return fmt.Errorf("LF group %d: block %d covered %d times", i, j, k)
			}
		}
	}
	if blocks != int(d.BlocksX)*int(d.BlocksY) {
		return fmt.Errorf("LF groups of %d blocks, want %d", blocks, d.BlocksX*d.BlocksY)
	}
	return nil
}

// TestJXLVarDCTLFMalformed decodes the LF of truncated and corrupted
// copies of lossy files that cjxl writes, which must return a documented
// error, or decode with every block covered once, and not panic; a
// truncated copy must return io.ErrUnexpectedEOF.
func TestJXLVarDCTLFMalformed(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			data := cjxlEncode(t, t.TempDir(), inputPNG(t, c.Image), "-d", "1", "--patches=0")
			p, err := parseJXL(data)
			if err != nil {
				t.Fatal(err)
			}
			check := func(cs []byte, truncated bool) {
				h, err := jxl.ParseHeaders(cs, p.level)
				var fr *jxl.Frame
				if err == nil {
					fr, err = jxl.ParseFrame(cs, h.Len, h, p.level)
				}
				var lf *jxl.LF
				if err == nil && fr.Header.Encoding == jxl.VarDCT {
					lf, err = jxl.DecodeLF(cs, h, fr)
				}
				var fe jxl.FormatError
				var ue jxl.UnsupportedError
				switch {
				case errors.Is(err, io.ErrUnexpectedEOF):
				case truncated:
					t.Errorf("%d bytes: returned %v", len(cs), err)
				case err == nil:
					if lf != nil {
						if err := checkVarblocks(lf, fr); err != nil {
							t.Error(err)
						}
					}
				case errors.As(err, &fe), errors.As(err, &ue):
				default:
					t.Errorf("returned %v", err)
				}
			}
			for _, cs := range imagetest.Truncations(p.codestream) {
				check(cs, true)
			}
			for _, cs := range imagetest.Mutations(p.codestream, 1, 300) {
				check(cs, false)
			}
		})
	}
}
