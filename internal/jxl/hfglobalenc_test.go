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

package jxl

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// checkEncodedHF decodes the HF coefficients of the frame fr of
// codestream cs, of headers h, that writeVarDCTFrame wrote from the XYB
// samples xyb with the quantiser q and quantisation quant, checks that
// they are those that quantizeHF gives, exactly, and returns the colour
// channels that ReconstructColor reconstructs.
func checkEncodedHF(t *testing.T, cs []byte, h *Headers, fr *Frame, xyb *[3]Plane, q quantizer, quant int32) [3]Plane {
	t.Helper()
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	hf, err := DecodeHF(cs, h, fr, lf)
	if err != nil {
		t.Fatal(err)
	}
	var tables [numQuantTables]quantEncoding
	qf, err := quantizeHF(xyb, &fr.Dimensions, frameDequantizer(&fr.Header, q, &tables), q.lfSteps(&defaultLFFactors), quant)
	if err != nil {
		t.Fatal(err)
	}
	want := qf.groups
	if len(hf.Groups) != len(want) {
		t.Fatalf("%d groups, want %d", len(hf.Groups), len(want))
	}
	for i := range want {
		g, w := &hf.Groups[i], &want[i]
		if g.X0 != w.X0 || g.Y0 != w.Y0 || g.Width != w.Width || g.Height != w.Height || !slices.Equal(g.Varblocks, w.Varblocks) {
			t.Fatalf("group %d at %d, %d of %d × %d blocks, want at %d, %d of %d × %d", i, g.X0, g.Y0, g.Width, g.Height, w.X0, w.Y0, w.Width, w.Height)
		}
		for c := range w.Coeffs {
			for k, v := range w.Coeffs[c] {
				if g.Coeffs[c][k] != v {
					t.Fatalf("group %d, channel %d: coefficient %d is %d, want %d", i, c, k, g.Coeffs[c][k], v)
				}
			}
		}
	}
	rgb, err := ReconstructColor(h, fr, lf, hf)
	if err != nil {
		t.Fatal(err)
	}
	return rgb
}

// hfQuantizers are the quantisers with which the tests encode frames: a
// fine one, a coarse one, the finest that can be coded, and the coarsest,
// which quantises every coefficient to 0.
//
// tolerance bounds the difference between a sample of linear RGB, with 1
// the white of an intensity target of 255, and the sample reconstructed
// from the frame, for the fine quantisers. It is the largest difference
// found in the synthetic images and the corpus, about 0.017 and 0.004,
// rounded up by half: each coefficient is rounded to the nearest step,
// and the decoder moves those of ±1 and the others towards 0 by its quant
// biases, so a pixel of a block may take a part of each step, which is
// widest for the high frequencies of B; the adaptive smoothing of the LF
// image moves the means of the blocks, and the cube of the inverse XYB
// transform makes the differences larger in bright pixels. The coarse
// quantisers are not checked for a difference.
var hfQuantizers = []struct {
	q         quantizer
	quant     int32
	tolerance float64
}{
	{quantizer{globalScale: 65536, quantLF: 64}, 64, 0.025},
	{quantizer{globalScale: 5000, quantLF: 20}, 7, 0},
	{quantizer{globalScale: 65536, quantLF: 64}, 256, 0.006},
	{quantizer{globalScale: 1, quantLF: 1}, 1, 0},
}

// checkHFRoundTrip converts the linear RGB rgb to XYB, encodes it with
// writeVarDCTFrame and the quantiser q, quantisation quant, and checks it
// with checkEncodedHF and checkEncodedLF and, if tolerance is not 0, that
// each sample is reconstructed within it. It returns the number of
// varblocks of each transform type.
func checkHFRoundTrip(t *testing.T, rgb *[3]Plane, q quantizer, quant int32, tolerance float64) map[TransformType]int {
	t.Helper()
	var xyb [3]Plane
	for c := range xyb {
		xyb[c] = Plane{Width: rgb[c].Width, Height: rgb[c].Height, Pix: slices.Clone(rgb[c].Pix)}
	}
	linearToXYB(&xyb, 255)
	cs, h, fr, err := encodeVarDCTFrame(t, &xyb, q, quant)
	if err != nil {
		t.Fatal(err)
	}
	checkEncodedLF(t, cs, h, fr, &xyb, q, quant)
	got := checkEncodedHF(t, cs, h, fr, &xyb, q, quant)
	var largest float64
	for c := range got {
		for i, v := range got[c].Pix {
			d := math.Abs(float64(v - rgb[c].Pix[i]))
			if tolerance != 0 && !(d <= tolerance) {
				t.Fatalf("channel %d, pixel %d, %d: %g, want %g within %g", c, i%got[c].Width, i/got[c].Width, v, rgb[c].Pix[i], tolerance)
			}
			largest = max(largest, d)
		}
	}
	types := make(map[TransformType]int)
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range lf.Groups {
		for _, v := range g.Varblocks {
			types[v.Type]++
		}
	}
	t.Logf("%d bytes, largest difference %.3g, varblocks %v", len(cs), largest, types)
	return types
}

// TestEncodeHF encodes frames of one group and of several, of odd sizes,
// with the quantisers of hfQuantizers, and decodes them back.
func TestEncodeHF(t *testing.T) {
	sizes := [][2]int{{1, 1}, {13, 7}, {64, 64}, {300, 260}, {517, 9}}
	for _, size := range sizes {
		for k, qc := range hfQuantizers {
			t.Run(fmt.Sprintf("%dx%d/%d", size[0], size[1], k), func(t *testing.T) {
				rgb := randomLinear(size[0], size[1], uint64(size[0]*size[1]+k))
				checkHFRoundTrip(t, &rgb, qc.q, qc.quant, qc.tolerance)
			})
		}
	}
}

// linearCorpusImage returns the linear R, G and B of corpus image m,
// decoded from sRGB, with the colour of pixels that are not opaque
// unpremultiplied.
func linearCorpusImage(m image.Image) [3]Plane {
	b := m.Bounds()
	var p [3]Plane
	for c := range p {
		p[c] = Plane{Width: b.Dx(), Height: b.Dy(), Pix: make([]float32, b.Dx()*b.Dy())}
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

// TestEncodeHFCorpus encodes the corpus images with the fine quantisers
// of hfQuantizers and decodes them back, and checks that the encoder
// writes varblocks of every type that it chooses from.
func TestEncodeHFCorpus(t *testing.T) {
	types := make(map[TransformType]int)
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			rgb := linearCorpusImage(c.Image)
			for _, qc := range hfQuantizers {
				if qc.tolerance != 0 {
					for tt, n := range checkHFRoundTrip(t, &rgb, qc.q, qc.quant, qc.tolerance) {
						types[tt] += n
					}
				}
			}
		})
	}
	for _, tt := range encoderTypes {
		if types[tt] == 0 {
			t.Errorf("no varblock of type %d", tt)
		}
	}
}

// TestEncodeHFErrors checks that writeVarDCTFrame rejects quantisations
// that cannot be coded and HF coefficients that the quantiser takes
// beyond maxHFCoefficient or that are not finite.
func TestEncodeHFErrors(t *testing.T) {
	xyb := randomXYB(16, 8, 1)
	q := quantizer{globalScale: 65536, quantLF: 64}
	for _, quant := range []int32{0, -1, maxQuant + 1} {
		if _, _, _, err := encodeVarDCTFrame(t, &xyb, q, quant); err == nil {
			t.Errorf("quantisation %d: no error", quant)
		}
	}
	if _, _, _, err := encodeVarDCTFrame(t, &xyb, quantizer{}, 1); !errors.Is(err, errQuantizer) {
		t.Errorf("zero global scale: error %v, want %v", err, errQuantizer)
	}
	// Samples that alternate keep the mean of their block, and so the LF
	// image, in range, but not the HF coefficients; a sample that is not
	// finite makes them not finite.
	for _, v := range []float32{float32(math.NaN()), float32(math.Inf(1)), 1e30} {
		bad := randomXYB(16, 8, 1)
		for i := range 8 {
			bad[0].Pix[i] = v * float32(1-2*(i&1))
		}
		if _, _, _, err := encodeVarDCTFrame(t, &bad, q, 256); !errors.Is(err, errHFRange) {
			t.Errorf("X samples ±%g: error %v, want %v", v, err, errHFRange)
		}
	}
}
