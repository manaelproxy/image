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

package vp8l

import (
	"bytes"
	"testing"

	xvp8l "golang.org/x/image/vp8l"

	"manael.org/x/image/internal/imagetest"
)

// TestDecodeCorpus encodes every corpus image, decodes the bitstream with
// Decode and with golang.org/x/image/vp8l, an independent control, and
// requires both to return the source pixels exactly.
func TestDecodeCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			data, err := Encode(c.Image)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			got, err := Decode(data)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if d, err := imagetest.Compare(got, c.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
				t.Fatalf("Decode against the source: %v %v", d, err)
			}
			ctl, err := xvp8l.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("golang.org/x/image/vp8l: %v", err)
			}
			if d, err := imagetest.Compare(got, ctl, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
				t.Fatalf("Decode against golang.org/x/image/vp8l: %v %v", d, err)
			}
		})
	}
}
