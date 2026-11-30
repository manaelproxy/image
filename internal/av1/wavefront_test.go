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
	"bytes"
	"image"
	"reflect"
	"testing"
)

// TestEncodeWorkers checks that the encoder writes the same bytes, and
// reconstructs the same frame, in three goroutines as in one, over the
// corpus: in 4:2:0 at three quantizers, lossless among them, in
// monochrome, and with four tiles. The generated images have up to three
// rows of four superblocks, which two goroutines search, and the
// photograph, which is checked in 4:2:0 at testBaseQIdx alone to save
// time, nine rows of twelve, so that each of the three searches several. Under the race detector, the other
// tests of the encoder already run its goroutines over the corpus, so the
// test takes the first image at one quantizer, to stay in the package's
// time.
func TestEncodeWorkers(t *testing.T) {
	type variant struct {
		name string
		img  func(image.Image) image.Image
		p    encodeParams
	}
	yuv := func(m image.Image) image.Image { return toYCbCr420(m) }
	gray := func(m image.Image) image.Image { return toGray(m) }
	variants := []variant{
		{"420", yuv, encodeParams{baseQIdx: testBaseQIdx}},
		{"400", gray, encodeParams{baseQIdx: testBaseQIdx}},
		{"tiles", yuv, encodeParams{baseQIdx: testBaseQIdx, tileColsLog2: 1, tileRowsLog2: 1}},
	}
	if !raceEnabled {
		variants = append(variants,
			variant{"lossless", yuv, encodeParams{}},
			variant{"q220", yuv, encodeParams{baseQIdx: 220}},
		)
	}
	corpus := encoderCorpus()
	if raceEnabled {
		corpus = corpus[:1]
	}
	for _, c := range corpus {
		for i, v := range variants {
			if b := c.Image.Bounds(); i > 0 && b.Dx()*b.Dy() >= largeImage {
				continue
			}
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				img := v.img(c.Image)
				p := v.p
				p.workers = 1
				want, err := encode(img, p)
				if err != nil {
					t.Fatal(err)
				}
				p.workers = 3
				got, err := encode(img, p)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got.Data, want.Data) {
					t.Errorf("three goroutines write %d bytes that differ from the %d of one", len(got.Data), len(want.Data))
				}
				if !reflect.DeepEqual(got.Reconstruction, want.Reconstruction) {
					t.Error("three goroutines reconstruct a frame that differs from that of one")
				}
			})
		}
	}
}
