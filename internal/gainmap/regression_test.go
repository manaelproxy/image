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

// The Go compiler may fuse x*y + z into one fused multiply-add, which
// rounds once instead of twice, on arm64, on amd64 from GOAMD64=v3 and
// elsewhere, so the last bits of the results depend on the architecture.
// The hash is pinned where nothing is fused, on amd64 below v3 and on 386,
// the platforms on which the CI tests run without the race detector.

//go:build (amd64 && !amd64.v3) || 386

package gainmap

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"image"
	"math"
	"slices"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// regressionHash is the SHA-256 of every result that TestRegression
// writes. It pins the results of the gain map and colour code, so that
// moving or restructuring it shows in this test whether any sample
// changed. A deliberate change to a result updates it. The other tests
// check the results against the formulas within a tolerance, on every
// architecture.
const regressionHash = "ab085a8a95ae918cbed6f3f5b48572f5d38151cd00d4a6ff86fe346eb4d7bd51"

// TestRegression runs the first images of the corpus through the conversions, Generate and
// Apply, and checks the hash of every sample they produce against
// regressionHash.
func TestRegression(t *testing.T) {
	h := sha256.New()
	f32 := func(s []float32) {
		for _, v := range s {
			h.Write(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
		}
	}
	f64 := func(s ...float64) {
		for _, v := range s {
			h.Write(binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)))
		}
	}
	cs := opaqueCorpus()
	for _, cs := range cs[:min(len(cs), 4)] {
		base := baseImage(t, cs.Image, hdrcolor.DisplayP3)
		f32(base.Pix)
		for _, gc := range generateCases() {
			hdr := syntheticHDR(base, gc.o.OffsetHDR, gc.o.MultiChannel)
			gm, md, err := Generate(base, hdr, &gc.o)
			if err != nil {
				t.Fatalf("%s/%s: %v", cs.Name, gc.name, err)
			}
			writeImage(h, gm)
			f64(md.GainMapMin[:]...)
			f64(md.GainMapMax[:]...)
			f64(md.Gamma[:]...)
			f64(md.OffsetSDR[:]...)
			f64(md.OffsetHDR[:]...)
			f64(md.HDRCapacityMin, md.HDRCapacityMax)
			for _, boost := range []float64{1.5, math.Inf(1)} {
				out, err := Apply(base, gm, md, boost)
				if err != nil {
					t.Fatalf("%s/%s: %v", cs.Name, gc.name, err)
				}
				f32(out.Pix)
				sdr, n, err := out.SRGB()
				if err != nil {
					t.Fatal(err)
				}
				writeImage(h, sdr)
				f64(float64(n))
				conv := &hdrcolor.Image{Pix: slices.Clone(out.Pix), Stride: out.Stride, Rect: out.Rect, Primaries: out.Primaries}
				if err := hdrcolor.ConvertPrimaries(conv, hdrcolor.BT2100); err != nil {
					t.Fatal(err)
				}
				f32(conv.Pix)
				pq, n, err := conv.PQ(hdrcolor.ReferenceWhite)
				if err != nil {
					t.Fatal(err)
				}
				writeImage(h, pq)
				f64(float64(n))
				hlg, n, err := conv.HLG(hdrcolor.ReferenceWhite, 1000)
				if err != nil {
					t.Fatal(err)
				}
				writeImage(h, hlg)
				f64(float64(n))
				back, err := hdrcolor.FromPQ(pq, hdrcolor.BT2100, hdrcolor.ReferenceWhite)
				if err != nil {
					t.Fatal(err)
				}
				f32(back.Pix)
				back, err = hdrcolor.FromHLG(hlg, hdrcolor.BT2100, hdrcolor.ReferenceWhite, 1000)
				if err != nil {
					t.Fatal(err)
				}
				f32(back.Pix)
			}
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != regressionHash {
		t.Errorf("hash of the results = %s, want %s", got, regressionHash)
	}
}

// writeImage writes the samples of an image of a type that Generate or
// the conversions return.
func writeImage(h hash.Hash, m image.Image) {
	switch m := m.(type) {
	case *image.Gray:
		h.Write(m.Pix)
	case *image.NRGBA:
		h.Write(m.Pix)
	case *image.RGBA64:
		h.Write(m.Pix)
	default:
		panic("unexpected image type")
	}
}
