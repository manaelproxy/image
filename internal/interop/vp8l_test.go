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

package interop

import (
	"bytes"
	"testing"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/imagetest"
)

// TestStoredWebP checks the fixture encoder over the whole corpus with the
// WebP decoder of golang.org/x/image, which was written independently of
// this module, without any reference tool.
func TestStoredWebP(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := encodeStoredWebP(&buf, c.Image); err != nil {
				t.Fatalf("encodeStoredWebP: %v", err)
			}
			got, err := xwebp.Decode(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			d, err := imagetest.Compare(got, c.Image, imagetest.CompareOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if d.Mismatched != 0 {
				t.Errorf("decoded image: %v", d)
			}
		})
	}
}
