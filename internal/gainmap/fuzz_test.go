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

package gainmap

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"testing"
)

// fuzzMaxSide bounds the images the fuzz target builds, so that each input
// runs quickly.
const fuzzMaxSide = 64

// FuzzApply feeds Apply arbitrary metadata, dimensions, display boosts and
// pixels, the values that the Ultra HDR decoder takes from an untrusted
// file. It checks that Apply returns one of its documented errors or a
// result of the base image's size whose samples are all finite, and that a
// weight of 0 leaves the base image as it is but for the offsets.
func FuzzApply(f *testing.F) {
	seed := func(md Metadata, w, h, mw, mh uint8, channels uint8, boost float64, pix []byte) {
		var b []byte
		for c := range 3 {
			for _, v := range []float64{md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c]} {
				b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
			}
		}
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(md.HDRCapacityMin))
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(md.HDRCapacityMax))
		f.Add(b, md.BaseRenditionIsHDR, w, h, mw, mh, channels, boost, pix)
	}
	pix := make([]byte, 256)
	for i := range pix {
		pix[i] = byte(i * 37)
	}
	seed(specExample(), 16, 12, 4, 3, 1, 8, pix)
	seed(specExample(), 17, 13, 5, 4, 3, math.Inf(1), pix)
	seed(Uniform(2), 8, 8, 8, 8, 1, 1, pix)
	hdr := Uniform(3)
	hdr.BaseRenditionIsHDR = true
	seed(hdr, 5, 9, 2, 3, 3, 2, pix)
	seed(Uniform(1000), 4, 4, 1, 1, 1, math.Inf(1), pix)
	bad := Uniform(2)
	bad.Gamma[1] = 0
	seed(bad, 4, 4, 4, 4, 1, 2, pix)
	seed(Uniform(2), 4, 4, 9, 9, 1, 2, pix)
	seed(Uniform(2), 40, 10, 10, 10, 1, 2, pix)

	f.Fuzz(func(t *testing.T, mdBytes []byte, baseHDR bool, w8, h8, mw8, mh8, channels uint8, boost float64, pix []byte) {
		var md Metadata
		next := func() float64 {
			if len(mdBytes) < 8 {
				return 1
			}
			v := math.Float64frombits(binary.LittleEndian.Uint64(mdBytes))
			mdBytes = mdBytes[8:]
			return v
		}
		for c := range 3 {
			md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c] = next(), next(), next(), next(), next()
		}
		md.HDRCapacityMin, md.HDRCapacityMax = next(), next()
		md.BaseRenditionIsHDR = baseHDR

		w, h := int(w8)%fuzzMaxSide+1, int(h8)%fuzzMaxSide+1
		mw, mh := int(mw8)%fuzzMaxSide+1, int(mh8)%fuzzMaxSide+1
		byteAt := func(i int) byte {
			if len(pix) == 0 {
				return 0
			}
			return pix[i%len(pix)]
		}
		base := NewImage(image.Rect(3, -2, 3+w, h-2), BT709)
		for i := range base.Pix {
			// Linear samples from 0 to about 4, so that the base is
			// sometimes brighter than SDR white, as an HDR base is.
			base.Pix[i] = float32(byteAt(i)) / 64
		}
		var gm image.Image
		if channels%2 == 0 {
			g := image.NewGray(image.Rect(0, 0, mw, mh))
			for i := range g.Pix {
				g.Pix[i] = byteAt(i + 7)
			}
			gm = g
		} else {
			g := image.NewNRGBA(image.Rect(-1, 5, mw-1, mh+5))
			for i := range g.Pix {
				g.Pix[i] = byteAt(i + 11)
			}
			gm = g
		}

		got, err := Apply(base, gm, &md, boost)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			// The other error Apply returns is for a max display boost
			// below 1 or NaN.
			if !errors.As(err, &fe) && !errors.As(err, &ue) && boost >= 1 {
				t.Fatalf("Apply: undocumented error %v", err)
			}
			return
		}
		if got.Rect != base.Rect || len(got.Pix) != len(base.Pix) {
			t.Fatalf("result bounds %v with %d samples, want %v", got.Rect, len(got.Pix), base.Rect)
		}
		for i, v := range got.Pix {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("sample %d is %g", i, v)
			}
		}
		weight, err := md.Weight(boost)
		if err != nil {
			t.Fatalf("Apply succeeded but Weight failed: %v", err)
		}
		if weight == 0 {
			for i, v := range got.Pix {
				c := i % 3
				if want := float32(float64(base.Pix[i]) + md.OffsetSDR[c] - md.OffsetHDR[c]); v != want {
					t.Fatalf("weight 0: sample %d = %g, want %g", i, v, want)
				}
			}
		}
	})
}
