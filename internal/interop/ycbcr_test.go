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
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// ycbcrFormats are the formats that the tests convert to, each matrix
// coefficient that ycbcr.FromImage supports in both ranges.
var ycbcrFormats = func() []ycbcr.Format {
	var fs []ycbcr.Format
	for _, mc := range []uint8{ycbcr.BT709, ycbcr.BT470BG, ycbcr.BT601, ycbcr.BT2020NCL} {
		fs = append(fs, ycbcr.Format{MatrixCoefficients: mc, FullRange: true}, ycbcr.Format{MatrixCoefficients: mc})
	}
	return fs
}()

func rangeName(full bool) string {
	if full {
		return "full"
	}
	return "limited"
}

// TestYCbCrAvifenc converts the corpus with ycbcr.FromImage and compares
// the planes with those that avifenc makes from the same PNG with the
// same matrix coefficients and range, losslessly coded so that avifdec
// returns them as avifenc made them.
func TestYCbCrAvifenc(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, f := range ycbcrFormats {
			t.Run(fmt.Sprintf("%s/mc%d-%s", c.Name, f.MatrixCoefficients, rangeName(f.FullRange)), func(t *testing.T) {
				got, _, err := ycbcr.FromImage(c.Image, f)
				if err != nil {
					t.Fatal(err)
				}
				if got == c.Image {
					// The image holds the samples already; avifenc would
					// convert them to RGB and back.
					return
				}
				yuv := "420"
				if _, ok := got.(*image.Gray); ok {
					yuv = "400"
				}
				want := avifdecDecodeY4M(t, avifencEncode(t, c.Image, "-q", "100", "--qalpha", "100", "-s", "10", "-y", yuv,
					"--cicp", fmt.Sprintf("1/13/%d", f.MatrixCoefficients), "-r", rangeName(f.FullRange)))
				if d := planeDistance(got, want); d > maxYCbCrDistance {
					t.Errorf("against avifenc: %d at most, want %d", d, maxYCbCrDistance)
				}
			})
		}
	}
}

// maxYCbCrDistance is how far a sample of ycbcr.FromImage may be from
// avifenc's. With libavif 1.4.2, the BT.709 and BT.2020 samples of the
// corpus are at most 1 apart, and few of them at all, where the exact
// value is near a half. The BT.601 samples, which libavif converts with
// libyuv in fixed point, differ by 1 in up to half of the samples, and
// in a few chroma samples by 2.
const maxYCbCrDistance = 2

// planeDistance returns the largest absolute difference between the
// samples of got and want, both *image.YCbCr with 4:2:0 subsampling or
// both *image.Gray, which must be of the same size.
func planeDistance(got, want image.Image) int {
	var g, w [][]uint8
	var gs, ws []int
	var dims [][2]int
	b := got.Bounds()
	switch m := got.(type) {
	case *image.YCbCr:
		n := want.(*image.YCbCr)
		r := m.Rect
		g = [][]uint8{m.Y[m.YOffset(r.Min.X, r.Min.Y):], m.Cb[m.COffset(r.Min.X, r.Min.Y):], m.Cr[m.COffset(r.Min.X, r.Min.Y):]}
		w = [][]uint8{n.Y, n.Cb, n.Cr}
		gs, ws = []int{m.YStride, m.CStride, m.CStride}, []int{n.YStride, n.CStride, n.CStride}
		cw, ch := (b.Dx()+1)/2, (b.Dy()+1)/2
		dims = [][2]int{{b.Dx(), b.Dy()}, {cw, ch}, {cw, ch}}
	case *image.Gray:
		n := want.(*image.Gray)
		g, w = [][]uint8{m.Pix[m.PixOffset(b.Min.X, b.Min.Y):]}, [][]uint8{n.Pix}
		gs, ws = []int{m.Stride}, []int{n.Stride}
		dims = [][2]int{{b.Dx(), b.Dy()}}
	}
	if b.Size() != want.Bounds().Size() {
		return 256
	}
	d := 0
	for p := range g {
		for y := range dims[p][1] {
			for x := range dims[p][0] {
				d = max(d, absDiffInt(int(g[p][y*gs[p]+x]), int(w[p][y*ws[p]+x])))
			}
		}
	}
	return d
}

func absDiffInt(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// TestYCbCrEncodeAvifdec writes the corpus as AVIF files with
// ycbcr.FromImage, av1.Encode and heif.Write, losslessly, with the colour
// description of the conversion in both the sequence header and the
// 'colr' box, and an alpha image for an image that is not opaque. avifdec
// must return the planes that FromImage made, the image's alpha exactly,
// and the colour that it returns for the file avifenc makes from the
// same image in the same format, as near as the two conversions agree.
func TestYCbCrEncodeAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, f := range []ycbcr.Format{{MatrixCoefficients: ycbcr.BT601, FullRange: true}, {MatrixCoefficients: ycbcr.BT709}, {MatrixCoefficients: ycbcr.BT2020NCL}} {
			t.Run(fmt.Sprintf("%s/mc%d-%s", c.Name, f.MatrixCoefficients, rangeName(f.FullRange)), func(t *testing.T) {
				planes, alpha, err := ycbcr.FromImage(c.Image, f)
				if err != nil {
					t.Fatal(err)
				}
				col := &av1.Color{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: f.MatrixCoefficients, FullRange: f.FullRange}
				e, err := av1.Encode(planes, &av1.Options{Quality: av1.MaxQuality, Color: col})
				if err != nil {
					t.Fatal(err)
				}
				file := &heif.File{Primary: av1Item(t, e)}
				file.Primary.Color = &heif.NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: uint16(f.MatrixCoefficients), FullRange: f.FullRange}
				if alpha != nil {
					ea, err := av1.Encode(alpha, &av1.Options{Quality: av1.MaxQuality})
					if err != nil {
						t.Fatal(err)
					}
					a := av1Item(t, ea)
					file.Alpha = &a
				}
				var buf bytes.Buffer
				if err := heif.Write(&buf, file); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()

				if d := planeDistance(planes, avifdecDecodeY4M(t, data)); d != 0 {
					t.Errorf("avifdec planes: %d from FromImage's, want 0", d)
				}
				got := avifdecDecode(t, data)
				yuv := "420"
				if _, ok := planes.(*image.Gray); ok {
					yuv = "400"
				}
				// An image that FromImage returns as it is holds samples
				// that image/color converts to RGB by the same equations,
				// so avifdec's RGB is compared with the image's own.
				want := c.Image
				if planes != c.Image {
					want = avifdecDecode(t, avifencEncode(t, c.Image, "-q", "100", "--qalpha", "100", "-s", "10", "-y", yuv,
						"--cicp", fmt.Sprintf("1/13/%d", f.MatrixCoefficients), "-r", rangeName(f.FullRange)))
				}
				b := c.Image.Bounds()
				gb, wb := got.Bounds(), want.Bounds()
				if gb.Size() != b.Size() || wb.Size() != b.Size() {
					t.Fatalf("avifdec sizes %v and %v, want %v", gb, wb, b)
				}
				maxRGB := 0
				for y := range b.Dy() {
					for x := range b.Dx() {
						_, _, _, sa := c.Image.At(b.Min.X+x, b.Min.Y+y).RGBA()
						gr, gg, gbl, ga := nrgba8(got.At(gb.Min.X+x, gb.Min.Y+y))
						wr, wg, wbl, _ := nrgba8(want.At(wb.Min.X+x, wb.Min.Y+y))
						if ga != int(sa>>8) {
							t.Fatalf("alpha at (%d, %d) = %d, want %d", x, y, ga, sa>>8)
						}
						if ga != 0 {
							maxRGB = max(maxRGB, absDiffInt(gr, wr), absDiffInt(gg, wg), absDiffInt(gbl, wbl))
						}
					}
				}
				if maxRGB > maxYCbCrRGBDistance {
					t.Errorf("RGB %d from avifenc's file at most, want %d", maxRGB, maxYCbCrRGBDistance)
				}
			})
		}
	}
}

// maxYCbCrRGBDistance is how far avifdec's RGB for a file written with
// ycbcr.FromImage may be from its RGB for avifenc's file: the samples
// differ by up to maxYCbCrDistance, which the conversion back to RGB
// magnifies.
const maxYCbCrRGBDistance = 4

func nrgba8(c interface{ RGBA() (r, g, b, a uint32) }) (r, g, b, a int) {
	cr, cg, cb, ca := c.RGBA()
	if ca == 0 {
		return 0, 0, 0, 0
	}
	return int((cr*0xffff/ca + 0x80) >> 8), int((cg*0xffff/ca + 0x80) >> 8), int((cb*0xffff/ca + 0x80) >> 8), int(ca >> 8)
}
