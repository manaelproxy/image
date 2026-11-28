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

package imagetest

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestCompare(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range a.Pix {
		a.Pix[i] = uint8(i * 10)
	}
	t.Run("identical across types and offsets", func(t *testing.T) {
		b := image.NewNRGBA(image.Rect(10, 20, 13, 22))
		copy(b.Pix, a.Pix)
		d, err := Compare(a, b, CompareOptions{})
		if err != nil || d.Mismatched != 0 {
			t.Errorf("Compare = %v, %v; want identical", d, err)
		}
	})
	t.Run("differences", func(t *testing.T) {
		b := image.NewNRGBA(a.Rect)
		copy(b.Pix, a.Pix)
		b.SetNRGBA(1, 0, color.NRGBA{R: b.Pix[4] + 3, G: b.Pix[5], B: b.Pix[6], A: b.Pix[7]})
		b.SetNRGBA(2, 1, color.NRGBA{R: b.Pix[20], G: b.Pix[21], B: b.Pix[22], A: b.Pix[23] - 7})
		d, err := Compare(a, b, CompareOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := Diff{Mismatched: 2, First: image.Pt(1, 0), MaxDelta: [4]int{3, 0, 0, 7}}
		if d != want {
			t.Errorf("Compare = %+v, want %+v", d, want)
		}
	})
	t.Run("hidden colour", func(t *testing.T) {
		x := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		y := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		x.SetNRGBA(0, 0, color.NRGBA{R: 200})
		if d, _ := Compare(x, y, CompareOptions{}); d.Mismatched != 1 {
			t.Errorf("hidden colour counted %d pixels, want 1", d.Mismatched)
		}
		if d, _ := Compare(x, y, CompareOptions{IgnoreHiddenColor: true}); d.Mismatched != 0 {
			t.Errorf("hidden colour ignored: %v, want identical", d)
		}
	})
	t.Run("size mismatch", func(t *testing.T) {
		if _, err := Compare(a, image.NewNRGBA(image.Rect(0, 0, 2, 3)), CompareOptions{}); err == nil {
			t.Error("Compare of different sizes succeeded")
		}
	})
}

func TestCompareYCbCr(t *testing.T) {
	a := image.NewYCbCr(image.Rect(0, 0, 5, 3), image.YCbCrSubsampleRatio420)
	for i := range a.Y {
		a.Y[i] = uint8(i)
	}
	for i := range a.Cb {
		a.Cb[i], a.Cr[i] = uint8(i+50), uint8(i+100)
	}
	// The same samples in a larger buffer at an offset.
	big := image.NewYCbCr(image.Rect(0, 0, 9, 7), image.YCbCrSubsampleRatio420)
	b := big.SubImage(image.Rect(4, 2, 9, 5)).(*image.YCbCr)
	for y := 0; y < 3; y++ {
		for x := 0; x < 5; x++ {
			b.Y[b.YOffset(4+x, 2+y)] = a.Y[a.YOffset(x, y)]
			b.Cb[b.COffset(4+x, 2+y)] = a.Cb[a.COffset(x, y)]
			b.Cr[b.COffset(4+x, 2+y)] = a.Cr[a.COffset(x, y)]
		}
	}
	if err := CompareYCbCr(a, b); err != nil {
		t.Errorf("CompareYCbCr: %v", err)
	}
	b.Cr[b.COffset(8, 4)]++
	if err := CompareYCbCr(a, b); err == nil {
		t.Error("CompareYCbCr missed a Cr difference")
	}
	c := image.NewYCbCr(a.Rect, image.YCbCrSubsampleRatio444)
	if err := CompareYCbCr(a, c); err == nil {
		t.Error("CompareYCbCr missed a subsampling difference")
	}
}

func TestPSNR(t *testing.T) {
	a := image.NewGray(image.Rect(0, 0, 4, 4))
	b := image.NewGray(image.Rect(0, 0, 4, 4))
	if p, err := PSNR(a, b); err != nil || !math.IsInf(p, 1) {
		t.Errorf("PSNR of identical images = %v, %v; want +Inf", p, err)
	}
	// Every sample off by 1: MSE 1, PSNR 20·log10(255).
	for i := range b.Pix {
		b.Pix[i] = 1
	}
	p, err := PSNR(a, b)
	if want := 20 * math.Log10(255); err != nil || math.Abs(p-want) > 1e-9 {
		t.Errorf("PSNR = %v, %v; want %v", p, err, want)
	}

	// Colour under alpha 0 does not count.
	x := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	y := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	x.SetNRGBA(0, 0, color.NRGBA{R: 255})
	if p, _ := PSNR(x, y); !math.IsInf(p, 1) {
		t.Errorf("PSNR with hidden colour = %v, want +Inf", p)
	}
}

func TestSSIM(t *testing.T) {
	c := Corpus()[0].Image
	if s, err := SSIM(c, c); err != nil || math.Abs(s-1) > 1e-9 {
		t.Errorf("SSIM of an image with itself = %v, %v; want 1", s, err)
	}

	// Noise lowers SSIM more than a small uniform shift, which only moves
	// the means.
	b := c.Bounds()
	shifted := image.NewNRGBA(b)
	noisy := image.NewNRGBA(b)
	r := newRNG(1)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			o := color.NRGBAModel.Convert(c.At(x, y)).(color.NRGBA)
			s := o
			s.R, s.G, s.B = clamp8(int32(o.R)+4), clamp8(int32(o.G)+4), clamp8(int32(o.B)+4)
			shifted.SetNRGBA(x, y, s)
			n := o
			d := int32(r.intn(41)) - 20
			n.R, n.G, n.B = clamp8(int32(o.R)+d), clamp8(int32(o.G)+d), clamp8(int32(o.B)+d)
			noisy.SetNRGBA(x, y, n)
		}
	}
	sShift, _ := SSIM(c, shifted)
	sNoise, _ := SSIM(c, noisy)
	if !(sNoise < sShift && sShift < 1 && sShift > 0.99) {
		t.Errorf("SSIM shifted = %v, noisy = %v; want noisy < shifted < 1 and shifted > 0.99", sShift, sNoise)
	}

	// Images smaller than the window have a score.
	one := image.NewGray(image.Rect(0, 0, 1, 1))
	if s, err := SSIM(one, one); err != nil || math.Abs(s-1) > 1e-9 {
		t.Errorf("SSIM of 1x1 = %v, %v; want 1", s, err)
	}
	if _, err := SSIM(one, c); err == nil {
		t.Error("SSIM of different sizes succeeded")
	}
}
