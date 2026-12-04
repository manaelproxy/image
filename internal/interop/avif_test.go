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
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/imagetest"
)

// avifDecoders are the Go AVIF decoders checked against avifdec, and
// compared by the benchmarks. There is no independent pure Go AVIF
// decoder to act as a control, so avif.Decode is the only one. The AV1
// specification defines the decoded planes exactly, so its output is
// compared with avifdec's planes converted by ycbcr.ToImage, as
// TestWebPDecodeReference compares the VP8 decoder's with dwebp's.
var avifDecoders = []decoder{
	{name: "avif", decode: avif.Decode},
}

// TestAVIFReference round-trips the corpus through avifenc and avifdec, and
// decodes avifenc's output with each Go decoder. Lossless output must
// reproduce the source, except for colour under alpha 0, and lossy output
// must pass checkLossyQuality. avifenc codes lossless output in 4:4:4
// with the identity matrix, which only the AV1 High profile codes, and
// lossy output in 4:2:0; each Go decoder must decode both to avifdec's
// planes converted by ycbcr.ToImage, which for lossless output is the
// source itself.
func TestAVIFReference(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Run("lossless", func(t *testing.T) {
				data := avifencEncode(t, c.Image, "--lossless", "-s", "8")
				ref := avifdecDecode(t, data)
				if d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true}); err != nil || d.Mismatched != 0 {
					t.Fatalf("avifdec output against the source: %v %v", d, err)
				}
				want := avifdecToImage(t, data)
				if d, err := imagetest.Compare(want, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true}); err != nil || d.Mismatched != 0 {
					t.Fatalf("avifdec's planes converted by ycbcr.ToImage against the source: %v %v", d, err)
				}
				for _, dec := range avifDecoders {
					got, err := decodeSafely(dec, data)
					if err != nil {
						t.Errorf("%s: %v", dec.name, err)
					} else if err := sameImage(got, want); err != nil {
						t.Errorf("%s against avifdec: %v", dec.name, err)
					}
				}
			})
			t.Run("lossy", func(t *testing.T) {
				data := avifencEncode(t, c.Image, "-q", "75", "-s", "8", "-y", "420")
				checkLossyQuality(t, c.Image, avifdecDecode(t, data))
				want := avifdecToImage(t, data)
				for _, dec := range avifDecoders {
					got, err := decodeSafely(dec, data)
					if err != nil {
						t.Errorf("%s: %v", dec.name, err)
					} else if err := sameImage(got, want); err != nil {
						t.Errorf("%s against avifdec: %v", dec.name, err)
					}
				}
			})
		})
	}
}
