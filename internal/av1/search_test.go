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
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestProbCost checks the cost of a probability against −log2 at every
// probability a CDF can give, and that it never grows with the
// probability.
func TestProbCost(t *testing.T) {
	for _, tc := range []struct{ p, cost uint32 }{{32768, 0}, {16384, costScale}, {8192, 2 * costScale}, {1, 15 * costScale}} {
		if got := probCost(tc.p); got != tc.cost {
			t.Errorf("probCost(%d) = %d, want %d", tc.p, got, tc.cost)
		}
	}
	prev := uint32(math.MaxUint32)
	for p := uint32(1); p <= 32768; p++ {
		got := probCost(p)
		want := -math.Log2(float64(p)/32768) * costScale
		// The leading 8 bits leave out up to log2(1 + 1/128) of a bit.
		if d := float64(got) - want; d < -0.5 || d > math.Log2(1+1.0/128)*costScale+0.5 {
			t.Fatalf("probCost(%d) = %d, want about %.2f", p, got, want)
		}
		if got > prev {
			t.Fatalf("probCost(%d) = %d, more than %d for %d", p, got, prev, p-1)
		}
		prev = got
	}
}

// TestSymbolCostEncoder checks that the costs of a run of symbols add up
// to about the length the symbol encoder codes them in, for CDFs that do
// not adapt.
func TestSymbolCostEncoder(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	cdfs := [][]uint16{
		defaultCDFs.skip[0][:],
		defaultCDFs.intraFrameYMode[0][0][:],
		defaultCDFs.angleDelta[3][:],
		defaultCDFs.partitionW64[1][:],
		defaultCoeffCDFs[2].coeffBase[1][0][5][:],
	}
	for _, cdf := range cdfs {
		var e symbolEncoder
		e.init(true)
		var cost uint64
		n := len(cdf) - 1
		for range 20000 {
			// Draw symbols with the distribution of the CDF, so that the
			// cost is the entropy the coder approaches.
			u := uint16(r.IntN(32768))
			v := 0
			for v < n-1 && cdf[v] <= u {
				v++
			}
			cost += uint64(symbolCost(cdf, v))
			e.writeSymbol(v, cdf)
		}
		got := float64(8 * len(e.finish()))
		want := float64(cost) / costScale
		if math.Abs(got-want) > 0.01*want+32 {
			t.Errorf("CDF %v: %.0f bits coded, %.0f estimated", cdf, got, want)
		}
	}
}

// TestBaseQIdxForQuality checks the quantizer index at the ends of the
// range of quality, out of it, and at every knot, and that it never
// grows with quality.
func TestBaseQIdxForQuality(t *testing.T) {
	for _, tc := range []struct {
		quality  int
		baseQIdx uint8
	}{{-5, 255}, {0, 255}, {1, 255}, {100, 0}, {101, 0}} {
		if got := baseQIdxForQuality(tc.quality); got != tc.baseQIdx {
			t.Errorf("quality %d: base_q_idx %d, want %d", tc.quality, got, tc.baseQIdx)
		}
	}
	for _, k := range qualityKnots {
		if got := baseQIdxForQuality(k.quality); int(got) != k.baseQIdx {
			t.Errorf("quality %d: base_q_idx %d, want the knot's %d", k.quality, got, k.baseQIdx)
		}
	}
	for q := MinQuality + 1; q <= MaxQuality; q++ {
		if a, b := baseQIdxForQuality(q-1), baseQIdxForQuality(q); b > a {
			t.Errorf("quality %d: base_q_idx %d, above %d at quality %d", q, b, a, q-1)
		}
	}
}

// TestEncodeQualitySetting checks that Encode at a higher quality gives
// a larger frame closer to the image, and at MaxQuality reproduces it.
func TestEncodeQualitySetting(t *testing.T) {
	skipUnderRace(t)
	var img *image.YCbCr
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			img = toYCbCr420(c.Image)
		}
	}
	prevSize, prevPSNR := 0, 0.0
	for _, q := range []int{1, 25, 50, DefaultQuality, 90} {
		e, err := Encode(img, &Options{Quality: q})
		if err != nil {
			t.Fatal(err)
		}
		psnr := planesPSNR(img, e.Reconstruction)
		t.Logf("quality %d: %d bytes, %.2f dB", q, len(e.Data), psnr)
		if len(e.Data) <= prevSize || psnr <= prevPSNR {
			t.Errorf("quality %d: %d bytes and %.2f dB, not above %d bytes and %.2f dB of the lower quality", q, len(e.Data), psnr, prevSize, prevPSNR)
		}
		prevSize, prevPSNR = len(e.Data), psnr
	}
	e, err := Encode(img, &Options{Quality: MaxQuality})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.Reconstruction, img) {
		t.Error("reconstruction at MaxQuality differs from the image")
	}
	def, err := Encode(img, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := Encode(img, &Options{Quality: DefaultQuality}); string(def.Data) != string(want.Data) {
		t.Error("nil Options do not encode at DefaultQuality")
	}
}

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
