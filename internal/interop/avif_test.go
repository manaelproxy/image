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

	"manael.org/x/image/internal/imagetest"
)

// avifDecoders are the Go AVIF decoders checked against avifdec. There is
// no independent pure Go AVIF decoder to act as a control, so the list is
// empty until manael.org/x/image/avif.Decode exists. Its lossy output is
// then compared with avifdec's as decoded planes, which the AV1
// specification defines exactly, as TestWebPDecodeReference does for VP8.
var avifDecoders []decoder

// TestAVIFReference round-trips the corpus through avifenc and avifdec, and
// decodes avifenc's output with each Go decoder. Lossless output must
// reproduce the source, except for colour under alpha 0, and lossy output
// must pass checkLossyQuality.
func TestAVIFReference(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Run("lossless", func(t *testing.T) {
				data := avifencEncode(t, c.Image, "--lossless", "-s", "8")
				ref := avifdecDecode(t, data)
				if d, err := imagetest.Compare(ref, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true}); err != nil || d.Mismatched != 0 {
					t.Fatalf("avifdec output against the source: %v %v", d, err)
				}
				for _, dec := range avifDecoders {
					got, err := decodeSafely(dec, data)
					if err != nil {
						t.Errorf("%s: %v", dec.name, err)
					} else if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("%s against avifdec: %v %v", dec.name, d, err)
					}
				}
			})
			t.Run("lossy", func(t *testing.T) {
				data := avifencEncode(t, c.Image, "-q", "75", "-s", "8")
				checkLossyQuality(t, c.Image, avifdecDecode(t, data))
				for _, dec := range avifDecoders {
					if _, err := decodeSafely(dec, data); err != nil {
						t.Errorf("%s: %v", dec.name, err)
					}
				}
			})
		})
	}
}
