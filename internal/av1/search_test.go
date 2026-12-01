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

package av1

import (
	"image"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestEncodeFlat checks that the search codes a flat image, which DC_PRED
// predicts exactly, with one skipped block per superblock.
func TestEncodeFlat(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 128, 64), image.YCbCrSubsampleRatio420)
	for _, s := range [][]uint8{img.Y, img.Cb, img.Cr} {
		for i := range s {
			s[i] = 128
		}
	}
	e := checkRoundTrip(t, img, encodeParams{baseQIdx: testBaseQIdx})
	f := decodeEncoded(t, e, nil)
	for i, sz := range f.miSizes {
		if sz != block64x64 || !f.skips[i] {
			t.Fatalf("mode info unit %d: block size %d, skip %v; want 64 × 64 and skipped", i, sz, f.skips[i])
		}
	}
}

// TestRDChooserCost checks that the search's choices cost less, by the
// squared error of the reconstruction plus λ times the bits written,
// than those of predChooser, which splits every block to 8 × 8 and
// weighs no bits, over the photographs of the corpus at several
// quantizer indices.
func TestRDChooserCost(t *testing.T) {
	skipUnderRace(t)
	for _, c := range imagetest.Corpus() {
		if c.Kind != imagetest.Photo || c.Image.Bounds().Dx() > 300 {
			continue
		}
		img := toYCbCr420(c.Image)
		for _, q := range []uint8{40, 120, 200} {
			cost := func(p encodeParams) float64 {
				e, err := encode(img, p)
				if err != nil {
					t.Fatal(err)
				}
				var sse int
				for p := range 3 {
					sse += planeSSE(img, e.Reconstruction.(*image.YCbCr), p)
				}
				src, _ := newSource(img)
				f := newFrameState(encoderSequence(src), encoderFrameHeader(encoderSequence(src), q, 0, 0, superresNum))
				lambda := float64(newRDChooser(src, f).lambda) / 65536 * costScale
				return float64(sse) + lambda*float64(8*len(e.Data))
			}
			rd := cost(encodeParams{baseQIdx: q})
			pred := cost(encodeParams{baseQIdx: q, choose: func(src *source) blockChooser { return &predChooser{src: src, target: block8x8} }})
			if rd >= pred {
				t.Errorf("%s at base_q_idx %d: cost %.0f, not below the %.0f of predChooser", c.Name, q, rd, pred)
			}
		}
	}
}
